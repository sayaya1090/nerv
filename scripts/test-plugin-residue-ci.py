"""Exercise ci.yml's real bash filter and gates without starting WASI or a browser."""
import contextlib
import runpy
import importlib.util
import io
import json
import os
import re
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[1]
CI = (ROOT / ".github/workflows/ci.yml").read_text()
spec = importlib.util.spec_from_file_location("residue", ROOT / "examples/ext-org-coupling/verify-residue.py")
runner = importlib.util.module_from_spec(spec)
sys.dont_write_bytecode = True
spec.loader.exec_module(runner)


def job(name):
    return re.split(r"\n  \S", CI.split("\n  " + name + ":\n")[1])[0]


def bash(name, env, marker="", stub=""):
    block = job(name)
    if marker:
        block = block.split(marker)[1]
    body = block.split("run: |\n")[1].split("\n      - ")[0]
    return subprocess.run(["bash", "-eo", "pipefail", "-c", stub + "\n" + body], cwd=ROOT,
                          env={**os.environ, **env}, capture_output=True, text=True, timeout=5)


class Selection(unittest.TestCase):
    def test_plan(self):
        block = job("plugin-residue")
        self.assertIn("needs.changes.outputs.residue != 'none'", block)
        self.assertIn("github.event_name == 'workflow_dispatch' && 'full'", block)
        self.assertIn("github.event_name == 'workflow_dispatch' || needs.changes.outputs.ui == 'true'", block)
        self.assertIn("verified: ${{ steps.verify.outputs.verified }}", block)
        for gate in ("org-coupling", "pr-gate"):
            self.assertIn("plugin-residue", job(gate).split("steps:")[0])
            self.assertIn("needs.plugin-residue.outputs.verified", job(gate))
        for name in ("pr-ui-test", "console-smoke"):
            self.assertEqual(job(name).count("./gradlew assembleConsole"), 1)
            self.assertIn("name: residue-demo-${{ github.sha }}", job(name))
        self.assertIn("if: needs.changes.outputs.residue != 'none'", job("pr-ui-test"))
        self.assertEqual(CI.count("python3 examples/ext-org-coupling/verify-residue.py"), 1)
        for file in ("clients/web/ui/demo/ci-smoke.py", "clients/web/ui/test/package.json",
                     "examples/ext-org-coupling/verify.sh"):
            self.assertNotIn("residue", (ROOT / file).read_text())
        ui = "clients/web/ui/cost-ui/Cost.java"
        host = "internal/adapter/web/package_execution.go"
        for name, paths, mode, reuse in [
            ("unrelated-ui", "clients/web/ui/releases-ui/Releases.java", "none", True),
            ("unrelated-host", "internal/app/case_retry.go", "none", False),
            ("unrelated-sdk", "sdk/agentruntime/runtime.go", "none", False),
            ("app", "internal/app/package_execution.go", "full", False),
            ("related-ui", ui, "shell", True),
            ("seats", "clients/web/ui/seats-ui/Seats.java", "shell", True),
            ("host", host, "full", False),
            ("mixed", ui + "\n" + host, "full", True),
            ("mixed-reverse", host + "\n" + ui, "full", True),
            ("common", "clients/web/ui/shell-ui/src/main/webapp/console.js", "full", True),
            ("contract", "sdk/organalysis/contract.go", "full", False),
            ("runtime", "internal/adapter/pluginruntime/worker.go", "full", False),
            ("script", "scripts/test-plugin-residue-ci.py", "full", False),
            ("workflow", ".github/workflows/ci.yml", "full", True),
            ("unknown", "", "full", False),
            ("release", None, "full", True),
        ]:
            start = time.monotonic()
            with self.subTest(name=name), tempfile.TemporaryDirectory() as d:
                out = Path(d)/"filter"
                if paths is not None:
                    select = runpy.run_path(str(ROOT/"scripts/ci-scope.py"))["select"]
                    values = select(paths.splitlines(), lambda _: True)
                    self.assertEqual(values["residue"], mode)
                    self.assertEqual(values["ui"], reuse)
                calls = []
                if mode != "none":
                    result = bash("plugin-residue", {"MODE": mode, "REUSE_DEMO": str(reuse).lower()},
                                  "id: verify", 'python3() { printf "%s\\n" "$*"; }')
                    self.assertEqual(result.returncode, 0, result.stderr)
                    command, = result.stdout.splitlines()
                    def fake_run(step, *args, **kwargs):
                        calls.append(step)
                        with (runner.report/"results.jsonl").open("a") as f:
                            print(json.dumps(dict(step=step, passed=True)), file=f)
                        return True
                    output = Path(d)/"verified"
                    with patch.dict(os.environ, GITHUB_OUTPUT=str(output), GITHUB_ACTIONS="false"), \
                            patch.object(sys, "argv", command.split()), patch.object(runner, "ROOT", Path(d)), \
                            patch.object(runner, "inputs", return_value=[]), patch.object(runner, "run", fake_run), \
                            patch.object(runner, "identity", return_value=dict(candidate="fixture", source="", binaries={})), \
                            contextlib.redirect_stdout(io.StringIO()):
                        runner.main()
                    self.assertEqual(output.read_text().strip(), "verified="+mode)
                self.assertEqual(calls.count("console"), int(mode == "full" and not reuse))
                self.assertEqual(calls.count("shell"), int(mode != "none"))
                for binary in ("normal", "race"):
                    self.assertEqual(calls.count(binary), int(mode == "full"))
                print(f"{name} mode={mode} extra_build={calls.count('console')} shell={calls.count('shell')} "
                      f"fixture_ms={(time.monotonic()-start)*1000:.1f}", flush=True)

    def test_block(self):
        runner.self_test()
        with tempfile.TemporaryDirectory() as d, patch.object(runner, "report", Path(d), create=True):
            self.assertFalse(runner.complete("shell", ""))
            for body in ["SKIP browser", "TIMEOUT", "FAIL", "PASS shell ko"]:
                self.assertFalse(runner.complete("shell", body+"\n"+"\n".join(runner.SHELL)))
            with contextlib.redirect_stdout(io.StringIO()):
                self.assertFalse(runner.run("shell", [sys.executable, "-c", "import time; time.sleep(5)"],
                                            timeout=0.1, check=False))
                self.assertFalse(runner.run("shell", [sys.executable, "-c", "raise SystemExit(9)"], check=False))
            self.assertEqual([json.loads(x)["exit"] for x in (Path(d)/"results.jsonl").read_text().splitlines()],
                             [124, 9])
        base = dict(GITHUB_EVENT_NAME="workflow_dispatch", CHANGES_RESULT="success", GO_REQUIRED="false", GO_RESULT="skipped",
                    UI_REQUIRED="true", UI_RESULT="success", COUPLING_REQUIRED="false",
                    COUPLING_RESULT="skipped", PLUGIN="success", HOST="success", ANALYSIS="success")
        for key in ("PLUGIN", "HOST", "ANALYSIS", "DARWIN", "SERVICES"):
            base[key] = "success"
            base[key+"_REQUIRED"] = "true"
            base[key+"_RESULT"] = "success"
        for gate, mode in [("pr-gate", "full"), ("pr-gate", "shell"), ("org-coupling", "full")]:
            for result, receipt in [("success", mode), ("success", ""), ("success", "other"),
                                    ("failure", mode), ("skipped", ""), ("cancelled", ""), ("", "")]:
                env = dict(base, RESIDUE_MODE=mode, RESIDUE_RESULT=result, VERIFIED=receipt)
                self.assertEqual(bash(gate, env).returncode == 0, (result, receipt) == ("success", mode))
        self.assertNotEqual(bash("plugin-residue", {"MODE":"full", "REUSE_DEMO":"true"},
                                 "id: verify", "python3() { return 9; }").returncode, 0)


if __name__ == "__main__":
    unittest.main(verbosity=2)
