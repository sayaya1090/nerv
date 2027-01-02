"""Discover check definitions from the candidate and its merge base."""
import json
import re
import subprocess
from fnmatch import fnmatchcase
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
ROOTS = ("plugins", ".github/checks")
COMMON = ("go.mod", "go.sum", ".github/workflows/ci*.yml", "scripts/ci*",
          "scripts/test-ci*", "internal/port/*plugin*", "internal/core/capability/*")


def discover(root=ROOT, rev=None):
    def git(*args):
        return subprocess.check_output(["git", *args], cwd=root)

    if rev:
        files = [Path(p.decode()) for p in git("ls-tree", "-rz", "--name-only", rev, "--", *ROOTS).split(b"\0") if p]
        folders = {root / parent / p.relative_to(parent).parts[0] for parent in ROOTS
                   for p in files if p.is_relative_to(parent) and len(p.relative_to(parent).parts) >= 2}
    else:
        folders = {d for parent in ROOTS for d in (root / parent).glob("*") if d.is_dir()}
    checks = {}
    for folder in sorted(folders):
        path = folder / "ci.json"
        rel = path.relative_to(root).as_posix()
        if not re.fullmatch(r"(plugins|\.github/checks)/[a-z0-9_-]+/ci\.json", rel) or (not rev and (folder.is_symlink() or path.is_symlink())):
            raise ValueError(f"Invalid check path {rel}")
        data = json.loads(git("show", rev + ":" + rel) if rev else path.read_bytes())
        if not isinstance(data, dict) or not data:
            raise ValueError(f"Missing checks in {rel}")
        for name, spec in data.items():
            if (not re.fullmatch(r"[a-z][a-z0-9-]*", name) or name in checks
                    or not isinstance(spec, dict) or set(spec) - {"paths","script","serial","depends_on"}
                    or not isinstance(spec.get("serial", False), bool)
                    or not re.fullmatch(r"[a-zA-Z0-9_-]+\.sh", spec["script"])
                    or any(not isinstance(items, list) or not all(isinstance(x, str) and x for x in items)
                           for items in [spec["paths"], spec.get("depends_on", [])])):
                raise ValueError(f"Invalid or duplicate check {name} in {rel}")
            script = folder / spec["script"]
            if not rev and (not script.is_file() or script.is_symlink()):
                raise ValueError(f"Missing check script {script}")
            checks[name] = dict(paths=[*spec["paths"], str(folder.relative_to(root))+"/*"],
                                script=str(script.relative_to(root)), serial=spec.get("serial", False),
                                deps=set(spec.get("depends_on", [])))
    for name, item in checks.items():
        missing = item["deps"] - checks.keys()
        if missing:
            raise ValueError(f"{name} needs missing checks {missing}")
    return checks


def affected(paths, current, previous):
    if not paths or any(not p.isascii() or "\n" in p or any(fnmatchcase(p, g) for g in COMMON)
                        or (p.startswith("sdk/") and not p.startswith("sdk/agentruntime/")
                            and not any(fnmatchcase(p, g) for item in current.values() for g in item["paths"]))
                        for p in paths):
        return set(current)
    selected = current.keys() ^ previous.keys()
    for catalog in (previous, current):
        for name, item in catalog.items():
            if any(fnmatchcase(p, g) for p in paths for g in item["paths"]):
                selected.add(name)
    while True:
        extra = {n for catalog in (previous, current) for n, item in catalog.items()
                 if item["deps"] & selected} - selected
        if not extra:
            return selected & current.keys()
        selected.update(extra)


def matrices(checks, names):
    return {group: [{"name": n, "script": checks[n]["script"]} for n in sorted(names)
                    if checks[n]["serial"] == serial]
            for group, serial in [("parallel", False), ("isolated", True)]}
