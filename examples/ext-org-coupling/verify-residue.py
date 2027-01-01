"""Build a clean host pair and replay the same signed packages in both modes."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import signal
import subprocess
import tempfile
import time

ROOT = Path(__file__).resolve().parents[2]
UI = ROOT / "clients/web/ui"
STATES = "absent coupling analysis both disabled enabled revoked allowed approved removed restart reinstalled reapproved".split()
TESTS = ["TestResidueNegative", "TestPluginResidue"] + [
    f"TestPluginResidue/{state}-{ws}" for state in STATES for ws in ("one", "two")]
SHELL = [f"PASS {name} {lang}" for lang in ("ko", "en") for name in ("hidden-button", "shell")]


def complete(mode, log):
    if re.search(r"--- (SKIP|FAIL):|^(?:SKIP|FAIL|TIMEOUT)\b|panic:|WARNING: DATA RACE", log, re.M):
        return False
    if mode == "shell":
        return [s for s in log.splitlines() if s.startswith("PASS ")] == SHELL
    return (re.findall(r"^=== RUN +([^\s]+)$", log, re.M) == TESTS and
            sorted(re.findall(r"^ *--- PASS: (\S+) ", log, re.M)) == sorted(TESTS) and
            re.findall(r"^ +\S+: browser PASS (\w+)$", log, re.M) == STATES and
            log.rstrip().endswith("\nPASS"))


def self_test():
    host = "".join(f"=== RUN   {t}\n--- PASS: {t} (0s)\n" for t in TESTS)
    host += "".join(f"    test.go:1: browser PASS {s}\n" for s in STATES) + "PASS\n"
    for mode, good in [("host", host), ("shell", "\n".join(SHELL))]:
        if not complete(mode, good):
            raise ValueError("valid log rejected")
        lines = good.splitlines()
        for i in range(len(lines)):
            if complete(mode, "\n".join(lines[:i] + lines[i+1:])):
                raise ValueError("missing " + lines[i])
        for bad in ("", good + "\n" + good, "--- SKIP: x\n" + good, "--- FAIL: x\n" + good):
            if complete(mode, bad):
                raise ValueError("invalid log accepted")


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def inputs():
    names = subprocess.check_output(["git", "ls-files", "-z", "--cached", "--others",
                                     "--exclude-standard"], cwd=ROOT).decode().split("\0")
    return sorted(ROOT / n for n in names if n and (ROOT / n).is_file())


def identity(bundle, shell_only):
    files = [bundle / n for n in ("nerv-web", "normal", "race")]
    files += [bundle / "releases" / d / "dist" / f for d in ("control", "1.0.0", "analysis/1.0.0")
              for f in ("artifact.bin", "manifest.json")]
    demo = UI / "build/demo"
    if not (demo/"index.html").is_file():
        raise SystemExit("Missing console demo")
    if shell_only:
        files = []
    return dict(candidate=subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, text=True).strip(),
                tree=subprocess.check_output(["git", "rev-parse", "HEAD^{tree}"], cwd=ROOT, text=True).strip(),
                source=hashlib.sha256(json.dumps({str(p.relative_to(ROOT)): sha(p) for p in inputs()},
                                                sort_keys=True).encode()).hexdigest(),
                binaries={str(p.relative_to(bundle)): sha(p) for p in files},
                demo={str(p.relative_to(demo)): sha(p) for p in demo.rglob("*") if p.is_file()})


def run(name, args, cwd=ROOT, timeout=240, check=True):
    start = time.monotonic()
    log = report / (name + ".log")
    with log.open("w") as out:
        with subprocess.Popen(args, cwd=cwd, stdout=out, stderr=subprocess.STDOUT,
                              start_new_session=True) as proc:
            try:
                code = proc.wait(timeout)
            except subprocess.TimeoutExpired:
                os.killpg(proc.pid, signal.SIGKILL)
                code = 124
    data = log.read_text(errors="replace")
    ok = code == 0 and (check or complete(name, data))
    line = dict(step=name, exit=code, passed=ok, seconds=round(time.monotonic()-start, 3), sha256=sha(log))
    with (report / "results.jsonl").open("a") as out:
        print(json.dumps(line), file=out)
    print(line, flush=True)
    if not check:
        for row in data.splitlines():
            if any(key in row for key in ("--- ", "browser PASS", "residual ", "executed ext-", "forbidden requests", "PASS shell", "PASS hidden")):
                print(name, row, flush=True)
    if not ok:
        print(data[-1600:], flush=True)
        if check:
            raise SystemExit(code or 1)
    return ok


def build(bundle):
    with tempfile.TemporaryDirectory() as tmp:
        clean = Path(tmp)
        for src in inputs():
            rel = str(src.relative_to(ROOT))
            if not rel.startswith(("cmd/", "internal/", "sdk/", "docs/", "clients/web/ui/packages/")) and rel not in ("go.mod", "go.sum"):
                continue
            if "/testdata/" in rel and rel != "internal/adapter/web/testdata/package-example.mjs":
                continue
            if src.is_symlink() or src.name in ("artifact.bin", "nerv.toml"):
                raise ValueError(rel)
            dst = clean / rel
            dst.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(src, dst)
        run("core", ["go", "build", "-trimpath", "-o", bundle/"nerv-web", "./cmd/nerv-web"], clean)
        run("boot", ["python3", "scripts/check-coupling-absent.py", bundle/"nerv-web"])
        for mode in ("normal", "race"):
            run("build-"+mode, ["go", "test", "-trimpath", "-tags", "coupling_integration", "-c",
                                *(["-race"] if mode == "race" else []), "-o", bundle/mode,
                                "./internal/adapter/web"], clean)
    cli = bundle / "nerv-plugin"
    os.environ["NERV_PLUGIN_CLI"] = str(cli)
    run("cli", ["go", "build", "-o", cli, "./cmd/nerv-plugin"])
    d = bundle / "releases"
    (d / "analysis").mkdir(parents=True)
    run("coupling", ["sh", "examples/ext-org-coupling/verify.sh", "plugin", d/"1.0.0", "1.0.0"])
    run("analysis", ["sh", "examples/ext-org-analysis/verify.sh", d/"analysis/1.0.0", "1.0.0"])
    run("init", [cli, "init", d/"control", "ext-control"])
    run("pack", [cli, "pack", d/"control"])


def build_demo():
    run("console", ["./gradlew", "assembleConsole", "-PciPostBuildChecks", "--no-daemon",
                    "--build-cache", "--console=plain", "--max-workers=2"], UI, timeout=600)
    run("demo", ["node", "demo/build-demo.mjs", "build/console", "build/demo", "/nerv-demo"], UI)


def main():
    global report
    parser = argparse.ArgumentParser()
    parser.add_argument("--qa", type=Path, help="replay an existing bundle without modifying it")
    parser.add_argument("--reuse-demo", action="store_true", help="consume the current CI build/demo artifact")
    parser.add_argument("--shell-only", action="store_true", help="UI-only PR with a prebuilt demo")
    args = parser.parse_args()
    if (args.qa and (args.reuse_demo or args.shell_only)) or (args.shell_only and not args.reuse_demo):
        parser.error("QA requires full replay, shell-only requires a CI demo")
    self_test()
    os.environ.update(GOWORK="off", GOFLAGS="-buildvcs=false", GITHUB_WORKFLOW="ci")
    if not args.qa:
        (ROOT/"dist").mkdir(exist_ok=True)
    bundle = args.qa.resolve() if args.qa else Path(tempfile.mkdtemp(prefix="plugin-residue-", dir=ROOT/"dist"))
    report = Path(tempfile.mkdtemp(prefix="residue-qa-")) if args.qa else bundle / "report"
    print("report", report, flush=True)
    if not args.qa:
        report.mkdir(parents=True)
        source = {str(p):sha(p) for p in inputs()}
        if not args.shell_only:
            build(bundle)
        if not args.reuse_demo:
            build_demo()
        if source != {str(p):sha(p) for p in inputs()}:
            raise SystemExit("source changed during build")
    before = identity(bundle, args.shell_only)
    if os.getenv("GITHUB_ACTIONS") == "true" and before["candidate"] != os.environ["GITHUB_SHA"]:
        raise SystemExit("unexpected checkout")
    print("candidate", before["candidate"], "source", before["source"], "sha256", before["binaries"], flush=True)
    manifest = bundle / "report/identity.json"
    if args.qa:
        if json.loads(manifest.read_text()) != before:
            raise SystemExit("QA input mismatch")
        run("boot", ["python3", "scripts/check-coupling-absent.py", bundle/"nerv-web"])
    (report/"identity.json").write_text(json.dumps(before, indent=2, sort_keys=True))
    os.environ.update(COUPLING_RELEASES=str(bundle/"releases"), RESIDUE_BROWSER=str(ROOT/"examples/ext-org-coupling/plugin-residue.cjs"))
    results = []
    for mode in (() if args.shell_only else ("normal", "race")):
        results.append(run(mode, [bundle/mode, "-test.v", "-test.timeout=4m",
                                   "-test.run=^(TestResidueNegative|TestPluginResidue)$"],
                           cwd=ROOT/"internal/adapter/web", timeout=260, check=False))
    results.append(run("shell", ["node", UI/"test/plugin-residue-shell.cjs"], check=False))
    if before != identity(bundle, args.shell_only):
        raise SystemExit("validation inputs changed")
    expected = []
    if not args.shell_only:
        expected = ["boot"] if args.qa else [
            "core", "boot", "build-normal", "build-race", "cli", "coupling", "analysis", "init", "pack"]
        if not args.qa and not args.reuse_demo:
            expected.extend(["console", "demo"])
        expected.extend(["normal", "race"])
    expected.append("shell")
    records = [json.loads(line) for line in (report/"results.jsonl").read_text().splitlines()]
    if ([r["step"] for r in records] != expected
            or not all(results) or not all(r["passed"] for r in records)):
        raise SystemExit(1)
    verified = "shell" if args.shell_only else "full"
    if os.environ.get("GITHUB_OUTPUT"):
        with open(os.environ["GITHUB_OUTPUT"], "a") as output:
            print(f"verified={verified}", file=output)


if __name__ == "__main__":
    main()
