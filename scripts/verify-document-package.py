"""Run the independent release matrix against this checkout or a local commit."""
from pathlib import Path
import json
import os
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]


def verify(root, tmp):
    target = root / "internal/adapter/web"
    # Check the candidate itself, even when the matrix runs from another checkout.
    required_inputs = (
        "internal/adapter/documentapproval/package.go",
        "internal/adapter/documentapproval/bundle.mjs",
        "internal/adapter/web/document_package_test.go",
        "clients/web/ui/test/document-package.cjs",
    )
    missing = [name for name in required_inputs if not (root / name).is_file()]
    if missing:
        sys.exit("BLOCKED: document-approval package missing from candidate. "
                 "Include #1289 before running the integrated matrix. Missing: " + ", ".join(missing))
    subprocess.run(["go", "test", "-count=1", "-v", "./internal/port",
                    "./internal/adapter/store/jsonl", "-run", "^Test(PackageNamespaceIsolation|FeatureSettingsCAS)$"],
                   cwd=root, check=True)
    overlay = tmp / "overlay.json"
    overlay.write_text(json.dumps({"Replace": {
        str(target / "release_matrix_test.go"):
            str(ROOT / "internal/arch/testdata/document_matrix_test.go.txt")
    }}))
    env = dict(os.environ, GOWORK="off", GOFLAGS="", NERV_DOCUMENT_BROWSER="1",
               NERV_MATRIX_UI=str(ROOT / "clients/web/ui/test/package-access.cjs"),
               NODE_PATH=str(ROOT / "clients/web/ui/test/node_modules"))
    tests = "^Test(FeatureSettings|PackageManagement|ReleasePackageMatrix|DocumentPackage|PackageLifecycle|PackageAtomicRegistration|GenericStageDocument|OnboardingV1|OnboardingWithoutOptionalFeatures)$"
    result = subprocess.run(["go", "test", "-overlay", str(overlay), "-count=1", "-json",
                             "./internal/adapter/web", "-run", tests], env=env, cwd=root,
                            stdout=subprocess.PIPE, text=True)
    passed = set()
    for line in result.stdout.splitlines():
        event = json.loads(line)
        if event["Action"] == "pass":
            passed.add(event.get("Test"))
        if event["Action"] == "output":
            print(event["Output"], end="")
    required = {"TestFeatureSettings", "TestPackageManagement/HostScopes",
                "TestPackageManagement/Browser", "TestPackageManagement", "TestReleasePackageMatrix/alone/UI", "TestReleasePackageMatrix/combined/UI",
                "TestDocumentPackage/Browser", "TestReleasePackageMatrix/alone",
                "TestReleasePackageMatrix/combined", "TestOnboardingV1",
                "TestOnboardingWithoutOptionalFeatures", "TestGenericStageDocument",
                "TestPackageLifecycle", "TestPackageAtomicRegistration"}
    if required - passed:
        sys.exit("Missing or failed: " + ", ".join(sorted(required - passed)))
    result.check_returncode()


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as directory:
        tmp = Path(directory)
        root = ROOT
        if len(sys.argv) > 1:
            sha = subprocess.check_output(["git", "rev-parse", "--verify", "--end-of-options",
                                           sys.argv[1] + "^{commit}"], cwd=ROOT, text=True).strip()
            print("candidate", sha, flush=True)
            root = tmp / "candidate"
            root.mkdir()
            archive = tmp / "candidate.tar"
            subprocess.run(["git", "archive", "-o", str(archive), sha, "go.mod", "go.sum",
                            "internal", "docs", "clients/web/ui"], cwd=ROOT, check=True)
            subprocess.run(["tar", "-xf", str(archive), "-C", str(root)], check=True)
        verify(root, tmp)
