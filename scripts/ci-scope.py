"""Select required PR checks from the candidate diff. Dispatch runs all checks."""
import json
import os
import re
import subprocess
from fnmatch import fnmatchcase
from pathlib import Path

UI = "clients/web/ui/"
PACKAGE = UI + "test/package.json"
SERVER = "internal/adapter/web/server.go"
SUITES = ("plugin", "host", "analysis", "services", "darwin")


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


def residue_mode(paths):
    full = (
        "sdk/*",
        "cmd/nerv-plugin/*",
        "examples/ext-org-coupling/*",
        "examples/ext-org-analysis/*",
        "scripts/testdata/org-coupling/*",
        "scripts/verify-org-coupling.sh",
        "scripts/check-coupling-absent.py",
        "internal/app/testdata/analysis/*",
        "internal/app/connectors.go",
        "internal/app/feature*",
        "internal/app/package*",
        "internal/adapter/pluginruntime/*",
        ".github/workflows/ci.yml",
        "go.mod",
        "go.sum",
        "cmd/nerv-web/*",
        "internal/adapter/features/*",
        "internal/adapter/web/route*",
        "internal/adapter/web/server*",
        "internal/adapter/web/capabilit*",
        "internal/adapter/web/*plugin*",
        "internal/adapter/web/org_*",
        "internal/app/org_*",
        "internal/app/*capabilit*",
        "internal/app/*plugin*",
        "internal/core/capability/*",
        "internal/core/workspace/*",
        "internal/adapter/engine/bootstrap.go",
        "internal/port/feature*",
        "internal/port/*plugin*",
        "internal/port/package*",
        "internal/port/port.go",
        "internal/adapter/web/feature*",
        "internal/adapter/web/external_package*",
        "internal/adapter/web/package*",
        "internal/adapter/web/workspaces*",
        "internal/app/service.go",
        "clients/web/ui/shell-ui/*",
        "clients/web/ui/nerv-bridge/*",
        "clients/web/ui/ui-components/*",
        "clients/web/ui/settings-ui/*",
        "clients/web/ui/demo/*",
        "clients/web/ui/*.gradle.kts",
        "clients/web/ui/test/*plugin*",
        "clients/web/ui/test/*package*",
        "clients/web/ui/test/ci-*",
        "scripts/verify-package-isolation.py",
        "scripts/*residue*",
        "scripts/*org-analysis*",
        ".github/workflows/*residue*",
        ".github/actions/*plugin*",
        "scripts/ci-*.py", "scripts/ci_staging.py", "scripts/test-ci-staging.py", "scripts/ci-restore-checkout.sh", ".github/workflows/ci-*.yml",
    )
    mode = "none"
    for path in paths:
        if path.startswith("sdk/agentruntime/"):
            continue
        if path.startswith((UI + "seats-ui/", UI + "cost-ui/", UI + "cases-ui/", UI + "test/org-")) or path == UI + "test/plugin-residue-shell.cjs":
            mode = "shell"
        elif not path.isascii() or "\n" in path or any(fnmatchcase(path, key) for key in full):
            return "full"
    return mode if paths else "full"


def select(paths, shared):
    paths = list(paths)
    suites, packages = set(), []
    ui = full = False
    for path in paths:
        def matches(*patterns):
            return any(fnmatchcase(path, pattern) for pattern in patterns)

        if matches("go.mod", "go.sum", "internal/*", "cmd/*", "*.go"):
            directory = Path(path).parent
            if matches("go.mod", "go.sum") or not re.fullmatch(r"[a-zA-Z0-9_./-]+", str(directory)) or not any(directory.glob("*.go")):
                full = True
            elif str(directory) not in packages:
                packages.append(str(directory))
        if matches(UI + "*", "scripts/test-ci-scope.py", "scripts/verify-package-isolation.py", "scripts/verify-document-package.py",
                   ".github/workflows/ci.yml", "scripts/ci-scope.py", "scripts/ci_staging.py", "scripts/test-ci-staging.py", "scripts/ci-e2e.py", "scripts/ci-restore-checkout.sh"):
            ui = True

        if matches(".github/workflows/ci.yml", "scripts/ci-scope.py", "scripts/ci_staging.py", "scripts/test-ci-staging.py", "scripts/ci-restore-checkout.sh",
                   "go.mod", "go.sum"):
            suites.update(SUITES)
        if matches("sdk/plugin/*", "sdk/pluginbundle/*", "sdk/pluginmanifest/*",
                   "sdk/assets.go", "sdk/example/*", "cmd/nerv-plugin/*"):
            suites.update(("plugin", "host", "analysis", "services"))
        if matches("examples/ext-org-coupling/*", ".github/workflows/ci-org-coupling-plugin.yml"):
            suites.update(("plugin", "analysis"))
        if matches("examples/ext-org-analysis/*", ".github/workflows/ci-org-analysis-host.yml",
                   "internal/app/org_analysis*.go", "internal/app/org_impact*.go", "internal/app/testdata/analysis/*",
                   "internal/adapter/web/org_impact*.go", "internal/adapter/web/org_analysis*.go",
                   UI + "test/package-lock.json", UI + "demo/ci-smoke.py") or (path == PACKAGE and shared(path)):
            suites.add("analysis")
        if matches("scripts/testdata/org-coupling/*", "scripts/verify-org-coupling.sh", "scripts/check-coupling-absent.py",
                   ".github/workflows/ci-org-coupling-host.yml"):
            suites.add("host")
        if matches("internal/adapter/delegate/sandbox*.go", "internal/adapter/web/server_test.go",
                   ".github/workflows/ci-darwin-sandbox.yml", "internal/adapter/web/*gateway*.go"):
            suites.add("darwin")
        if matches("internal/app/org_coupling*.go", "internal/app/org_proposals.go", "internal/app/connectors.go",
                   "internal/adapter/web/org_coupling*.go", "internal/adapter/web/org_proposals.go", "sdk/organalysis/*"):
            suites.update(("host", "analysis"))
        if matches("sdk/testdata/services/*", "sdk/verify-services.sh", ".github/workflows/ci-sdk-services.yml",
                   "internal/adapter/web/package_service*.go"):
            suites.add("services")
        elif matches("internal/adapter/pluginruntime/*", "cmd/nerv-web/external_plugins.go",
                     "internal/adapter/web/external_package*.go", "internal/adapter/web/package*.go",
                     "internal/adapter/web/plugin_versions.go", "internal/adapter/web/feature_settings.go",
                     "internal/adapter/web/workspaces.go") or (path == SERVER and shared(path)):
            suites.update(("host", "analysis", "services"))

    residue = residue_mode(paths)
    return {"residue": residue, "go": full or bool(packages),
            "go_packages": "./..." if full else " ".join("./" + p for p in packages),
            "ui": ui, "ui_areas": ui_areas(paths), **{key: key in suites for key in SUITES},
            "docs_only": not (full or packages or ui or suites or residue != "none")}


if __name__ == "__main__":
    base = git("merge-base", os.environ["BASE_SHA"], "HEAD").decode().strip()
    paths = git("diff", "--name-only", "--no-renames", "-z", base, "HEAD").split(b"\0")
    result = select((os.fsdecode(p) for p in paths if p), lambda p: shared_change(base, p))
    if os.environ.get("CHECK_STAGING") == "true":
        try:
            from ci_staging import reuse
            result = reuse(result, SUITES)
        except Exception as exc:
            print(f"No reusable staging proof ({type(exc).__name__}), running normal checks")
    with open(os.environ["GITHUB_OUTPUT"], "a") as out:
        for key, value in result.items():
            print(key, json.dumps(value), flush=True)
            print(key, str(value).lower() if isinstance(value, bool) else value, sep="=", file=out)
