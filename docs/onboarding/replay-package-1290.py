"""Materialize a pinned integration tree without modifying refs or the checkout."""
import os
from pathlib import Path
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[2]
RELEASE = "3ec07558538dad1a060c7668bf78485dfa5651fb"
DOCUMENT = "c2c7327f0b48c195b0093baa0e731809d13c9818"
QA = "4119b3362dc4a0e0e5c10cb60209f1737e37a1dc"
UI = "clients/web/ui"


def git(*args, **kwargs):
    return subprocess.check_output(["git", *args], cwd=ROOT, **kwargs)


def compose(dest, tmp):
    dest.mkdir(parents=True)
    objects = tmp / "objects"
    objects.mkdir()
    env = dict(os.environ, GIT_OBJECT_DIRECTORY=str(objects),
               GIT_ALTERNATE_OBJECT_DIRECTORIES=git("rev-parse", "--path-format=absolute",
                                                     "--git-path", "objects").decode().strip(),
               GIT_INDEX_FILE=str(tmp / "index"))
    # Both changes are required in each of these two overlapping hunks.
    fixes = {
        "internal/adapter/web/feature_settings.go": (
            "!validFeatureOptions(f.ID, v.Selection.Options)", "!f.ValidOptions(v.Selection.Options)"),
        "internal/app/generic_stage.go": (
            '!ResolveCapabilities(snap, map[string]c.Selection{"stages": {Enabled: true, Options: map[string]string{"stage_kind": "generic"}}}).Valid()',
            "policy, ok := stagePolicy(snap.Features); !ok || !policy.CheckGeneric(snap)"),
    }
    merged = subprocess.run(["git", "merge-tree", "--write-tree", "--name-only", RELEASE, DOCUMENT],
                            cwd=ROOT, env=env, stdout=subprocess.PIPE, text=True)
    tree, *paths = merged.stdout.split("\n\n")[0].splitlines()
    if merged.returncode != 1 or set(paths) != set(fixes):
        raise RuntimeError("unexpected merge result: " + merged.stdout)
    archive = tmp / "input.tar"
    git("archive", "-o", archive, tree, env=env)
    subprocess.run(["tar", "-xf", archive, "-C", dest], check=True)
    for name, (before, after) in fixes.items():
        source = git("show", DOCUMENT + ":" + name).decode()
        # Use the merged file outside conflict markers, preserving both parents.
        path = dest / name
        head, conflict = path.read_text().split("<<<<<<< " + RELEASE + "\n")
        _, right = conflict.split("=======\n")
        body, tail = right.split(">>>>>>> " + DOCUMENT + "\n")
        if body.count(before) != 1 or body not in source:
            raise RuntimeError(name)
        path.write_text(head + body.replace(before, after) + tail)
    for name in (
        "clients/web/ui/demo/ci-smoke.py", "clients/web/ui/settings.gradle.kts",
        "clients/web/ui/test/e2e-console-regressions.cjs",
        "clients/web/ui/test/ci-smoke.test.cjs", "clients/web/ui/test/minimal-host.cjs",
        "clients/web/ui/test/package-access.cjs", "cmd/nerv-web/catalog_builtin.go",
        "cmd/nerv-web/catalog_minimal.go", "internal/arch/package_boundary_test.go",
        "internal/arch/testdata/document_matrix_test.go.txt",
        "scripts/verify-package-isolation.py", "scripts/verify-document-package.py",
    ):
        (dest / name).parent.mkdir(parents=True, exist_ok=True)
        (dest / name).write_bytes(git("show", QA + ":" + name))
    # Pin the host patch too, even when replaying from a later merge checkout.
    name = "cmd/nerv-web/main.go"
    base, host = tmp / "base", tmp / "host"
    base.write_bytes(git("show", "be9bb14f50c978d63956e2d4d51d4d73c337ff16:" + name))
    host.write_bytes(git("show", "97e5a530ad0bf168b38865c0c77c947254b9f726:" + name))
    subprocess.run(["git", "merge-file", dest / name, base, host], check=True)
    # A Git tree SHA identifies the entire input, including QA, before any builds.
    git("read-tree", tree, env=env)
    git("--work-tree=" + str(dest), "add", "-f", "--", ".", env=env)
    candidate = git("write-tree", env=env).decode().strip()
    print("Integrated Git tree", candidate, flush=True)
    if candidate != "5ddd644181a5bda9463aad6269a9aee1213f717f":
        raise RuntimeError("QA inputs changed; do not reuse the recorded result")
    subprocess.run(["npm", "ci", "--ignore-scripts", "--no-audit", "--no-fund", "--prefer-offline"],
                   cwd=dest / UI / "test", check=True)


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as directory:
        compose(Path(sys.argv[1]).resolve(), Path(directory))
