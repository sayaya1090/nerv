"""Rebuild the historical QA tree in a new directory. Never used by release CI."""
import hashlib
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[2]
BASE = "be9bb14f50c978d63956e2d4d51d4d73c337ff16"
HOST = "f2f0600dccf8cbf2415e0fc6a0faa0ff27d0fb1d"  # includes document module and standalone fix
POLICY = "f48a2609f79493957fd97dce75dee26b8ec4fb46"
UI = "4235ab0acf40d37501892110d4ad9e409704de5e"


def git(*args):
    return subprocess.check_output(["git", *args], cwd=ROOT)


def edit(path, old, new):
    text = path.read_text()
    if text.count(old) != 1:
        raise ValueError(f"unexpected input in {path}: {old}")
    path.write_text(text.replace(old, new))


def compose(dest):
    dest.mkdir()
    archive = git("archive", HOST, "go.mod", "go.sum", "internal", "cmd", "docs", "clients/web/ui", "scripts")
    subprocess.run(["tar", "-xf", "-", "-C", dest], input=archive, check=True)
    host_changes = set(git("diff", "--name-only", BASE, HOST).decode().splitlines())
    for rev in (POLICY, UI):
        for name in git("diff", "--name-only", BASE, rev).decode().splitlines():
            path = dest / name
            if path.name in ("console.js", "console.css"):
                continue
            data = git("show", rev + ":" + name)
            if name in host_changes and path.name != "01b-ui-extension-registry.js":
                # Keep host ownership and schema checks at the two conflicting hunks.
                with tempfile.TemporaryDirectory() as tmp:
                    base, other = Path(tmp)/"base", Path(tmp)/"other"
                    base.write_bytes(git("show", BASE + ":" + name))
                    other.write_bytes(data)
                    data = git("merge-file", "-p", "--ours", path, base, other)
            path.parent.mkdir(exist_ok=True, parents=True)
            path.write_bytes(data)

    settings = dest / "internal/adapter/web/feature_settings.go"
    edit(settings, "validFeatureOptions(f.ID, v.Selection.Options)", "f.ValidOptions(v.Selection.Options)")
    edit(settings, "store, saved, resources)", "store, saved, legacy, resources)")
    edit(settings, "saved port.SettingsSnapshot, resources port.FeatureInventory",
         "saved port.SettingsSnapshot, legacy map[string]port.FeatureSettings, resources port.FeatureInventory")
    edit(dest / "internal/app/generic_stage.go",
         '!ResolveCapabilities(snap, map[string]c.Selection{"stages": {Enabled: true, Options: map[string]string{"stage_kind": "generic"}}}).Valid()',
         "policy, ok := stagePolicy(snap.Features); !ok || !policy.CheckGeneric(snap)")
    shell = dest / "clients/web/ui/shell-ui"
    edit(shell / "src/main/webapp/js/01b-ui-extension-registry.js",
         'if (f.package && typeof f.package === "object") {',
         'const authenticatedModule = f.package?.bundle_path === "/api/packages/" + f.id + "/bundle.js";\n'
         '          if (!authenticatedModule && f.package && typeof f.package === "object") {')
    assembler = shell / "assemble-assets.mjs"
    edit(assembler, 'import "./guide-actions.mjs";',
         'if (!process.argv.includes("--shell-only")) await import("./guide-actions.mjs");')
    edit(assembler, "const pkgInfo = assembleFeaturePackages();",
         'const pkgInfo = process.argv.includes("--shell-only") ? {count:0,totalCssBytes:0,totalJsBytes:0} : assembleFeaturePackages();')
    for name in (
        "clients/web/ui/demo/ci-smoke.py", "clients/web/ui/settings.gradle.kts",
        "clients/web/ui/test/ci-smoke.test.cjs", "clients/web/ui/test/minimal-host.cjs", "clients/web/ui/test/package-access.cjs",
        "internal/arch/package_boundary_test.go", "internal/arch/testdata/document_matrix_test.go.txt",
        "scripts/verify-package-isolation.py", "scripts/verify-document-package.py",
    ):
        shutil.copy2(ROOT / name, dest / name)
    subprocess.run(["node", assembler], cwd=dest, check=True)
    digest = hashlib.sha256()
    for path in sorted(dest.rglob("*")):
        if path.is_file():
            digest.update(path.relative_to(dest).as_posix().encode() + b"\0")
            digest.update(hashlib.sha256(path.read_bytes()).digest())
    print("QA input SHA-256", digest.hexdigest())
    (dest / ".github").symlink_to(ROOT / ".github", target_is_directory=True)
    (dest / "clients/web/ui/test/node_modules").symlink_to(ROOT / "clients/web/ui/test/node_modules", target_is_directory=True)


if __name__ == "__main__":
    compose(Path(sys.argv[1]).resolve())
