"""Select required PR checks from the candidate diff. Dispatch runs all checks."""
import json
import os
import re
import subprocess
from fnmatch import fnmatchcase
from pathlib import Path

from ci_checks import affected, discover, matrices
from ci_residue import residue_mode

UI = "clients/web/ui/"
PACKAGE = UI + "test/package.json"
SERVER = "internal/adapter/web/server.go"


def git(*args):
    return subprocess.check_output(["git", *args])


def shared_change(base, path):
    # File creation/deletion always gets the full set of consumers.
    if not all(git("ls-tree", rev, "--", path) for rev in (base, "HEAD")):
        return True
    if path == SERVER:
        # A generic change to shared wiring may affect any host. Ignore only
        # standalone managed-auth registrations, never an unknown hunk.
        def wiring(rev):
            source = git("show", rev + ":" + path)
            return re.sub(rb'(?m)^[ \t]*if cfg\.StateDir != "" \{\n[ \t]*'
                          rb'svc\.WithManagedCodex\(delegate\.NewManagedCodex\(cfg\.StateDir\)\)\n[ \t]*\}\n',
                          b"", source)
        return wiring(base) != wiring("HEAD")
    # The plugin runner consumes Playwright and install hooks, not unrelated E2E entries.
    def inputs(rev):
        data = json.loads(git("show", rev + ":" + path))
        scripts = data.get("scripts", {})
        for key in ("test", "test:e2e"):
            scripts[key] = [cmd.strip() for cmd in scripts.get(key, "").split("&&")
                            if re.search(r"plugin|org[-_]analysis|coupling|sdk", cmd, re.I)]
        return data
    return inputs(base) != inputs("HEAD")


def ui_areas(paths):
    """Unknown inputs and shared resources always get the full browser suite."""
    areas = set()
    for path in paths:
        if not path.startswith(UI):
            if path.startswith(("scripts/", ".github/")):
                return "all"
            continue
        name = path[len(UI):]
        module = name.split("/")[0]
        if module in ("cost-ui", "inbox-ui", "releases-ui", "seats-ui", "settings-ui", "cases-ui"):
            areas.add(module[:-3])
        elif re.fullmatch(r"test/[A-Za-z0-9_.-]+(?:-browser|\.test)\.cjs", name):
            areas.add(name[5:])
        elif name in ("shell-ui/src/main/webapp/console.js", "shell-ui/src/main/webapp/console.css"):
            continue  # Independently checked against sources before assembly.
        elif name.startswith("shell-ui/src/main/webapp/") and name.split("/")[-1] in (
                "16-work.js", "23-work.css", "16-dashboard.js", "15c-dashboard-model.js",
                "23-dashboard.css", "42-ui-guide.js", "07-inbox-drawer.js"):
            areas.add(next(key for key in ("work", "dashboard", "guide", "inbox") if key in name.split("/")[-1]))
        else:
            return "all"
    return " ".join(sorted(areas)) or "all"


def select(paths, shared, previous=None):
    paths = list(paths)
    packages = []
    ui = full = False
    for path in paths:
        def matches(*patterns):
            return any(fnmatchcase(path, pattern) for pattern in patterns)

        # A registered plugin with its own go.mod tests outside the root module.
        if path.startswith("plugins/") and len(Path(path).parts) >= 3:
            plugin = Path(*Path(path).parts[:2])
            if (plugin / "go.mod").is_file() and (plugin / "ci.json").is_file():
                continue
        if matches("go.mod", "go.sum", "internal/*", "cmd/*", "*.go"):
            directory = Path(path).parent
            if matches("go.mod", "go.sum") or not re.fullmatch(r"[a-zA-Z0-9_./-]+", str(directory)) or not any(directory.glob("*.go")):
                full = True
            elif str(directory) not in packages:
                packages.append(str(directory))
        if matches(UI + "*", "scripts/test-ci-scope.py", "scripts/verify-package-isolation.py", "scripts/verify-document-package.py",
                   ".github/workflows/ci.yml", "scripts/ci-scope.py", "scripts/ci_*.py", "scripts/test-ci-staging.py", "scripts/ci-e2e.py", "scripts/ci-restore-checkout.sh"):
            ui = True

    checks = discover()
    relevant = [p for p in paths if p not in (SERVER, PACKAGE) or shared(p)]
    suites = affected(relevant, checks, checks if previous is None else previous) if relevant or not paths else set()
    residue = residue_mode(paths)
    return {"residue": residue, "go": full or bool(packages),
            "go_packages": "./..." if full else " ".join("./" + p for p in packages),
            "ui": ui, "ui_areas": ui_areas(paths), "selected": suites,
            "docs_only": not (full or packages or ui or suites or residue != "none")}


if __name__ == "__main__":
    checks = discover()
    if os.environ.get("GITHUB_EVENT_NAME") == "workflow_dispatch":
        result = {"selected": set(checks), "residue": "full", "ui": True}
    else:
        base = git("merge-base", os.environ["BASE_SHA"], "HEAD").decode().strip()
        paths = git("diff", "--name-only", "--no-renames", "-z", base, "HEAD").split(b"\0")
        result = select((os.fsdecode(p) for p in paths if p), lambda p: shared_change(base, p),
                        discover(Path.cwd(), base))
        if os.environ.get("CHECK_STAGING") == "true":
            try:
                from ci_staging import reuse
                result = reuse(result)
            except Exception as exc:
                print(f"No reusable staging proof ({type(exc).__name__}), running normal checks")
    for group, items in matrices(checks, result.pop("selected")).items():
        result[group] = json.dumps(items, separators=(",", ":"))
        result[group + "_required"] = bool(items)
    with open(os.environ["GITHUB_OUTPUT"], "a") as out:
        for key, value in result.items():
            print(key, json.dumps(value), flush=True)
            print(key, str(value).lower() if isinstance(value, bool) else value, sep="=", file=out)
