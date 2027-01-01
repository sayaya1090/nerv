"""Exercise the same filter used by Actions, including real merge-base diffs."""
import json
import os
import runpy
import subprocess
import tempfile
import unittest
from pathlib import Path

SCRIPT = Path(__file__).with_name("ci-scope.py").resolve()
scope = runpy.run_path(str(SCRIPT))
SUITES = scope["SUITES"]
ALL = set(SUITES)
SDK = ALL - {"darwin"}


class Scope(unittest.TestCase):
    def test_browser_scope(self):
        runner = runpy.run_path(str(SCRIPT.with_name("ci-e2e.py")))
        command = json.loads((SCRIPT.parents[1] / scope["PACKAGE"]).read_text())["scripts"]["test:e2e"]
        extras = set(runner["EXTRAS"])
        core = set(runner["select"](command, set()))
        self.assertTrue(extras.isdisjoint(core))
        self.assertEqual(core | extras, {part.strip().split()[1] for part in command.split("&&")})
        self.assertIn("settings-open-codex-managed-browser.cjs", core)
        self.assertIn("dashboard-release-filter-1537-browser.cjs", core)
        self.assertIn("new.cjs", runner["select"](command + " && node new.cjs", set()))
        self.assertIsNone(runner["select"](command + " && npm test", set()))
        for name in extras:
            self.assertIn(name, runner["select"](command, {name}))
        area = lambda *paths: scope["ui_areas"]([scope["UI"] + p for p in paths])
        self.assertEqual(area("cost-ui/src/x.java", "cases-ui/src/y.java"), "cases cost")
        self.assertEqual(area("shell-ui/src/main/webapp/console.js", "shell-ui/src/main/webapp/js/16-work.js"), "work")
        for path in ("test/demo-page.cjs", "shell-ui/src/main/webapp/console.js", "test/package.json", "shared/x"):
            self.assertEqual(area(path), "all")
        cost = runner["select"](command, {"cost"})
        self.assertIn("cost-grid-cold-start-browser.cjs", cost)
        self.assertNotIn("companion-order-banner-layout-browser.cjs", cost)

    def test_paths(self):
        cases = {
            "docs/readme.md": set(),
            "internal/app/a.go": set(),
            "internal/adapter/delegate/sandbox.go": {"darwin"},
            "clients/web/ui/test/a.cjs": set(),
            "sdk/agentruntime/session.go": set(),
            "examples/ext-org-coupling/main.go.tmpl": {"plugin", "analysis"},
            "examples/ext-org-analysis/qa.sh": {"analysis"},
            "scripts/testdata/org-coupling/releases.json": {"host"},
            "internal/app/org_analysis.go": {"analysis"},
            "internal/app/org_coupling.go": {"analysis", "host"},
            "sdk/organalysis/contract.go": {"analysis", "host"},
            "internal/adapter/web/package_services.go": {"services"},
            "sdk/testdata/services/standalone.py": {"services"},
            "internal/adapter/pluginruntime/worker.go": {"analysis", "host", "services"},
            "cmd/nerv-plugin/main.go": SDK,
            "sdk/pluginmanifest/manifest.go": SDK,
            "go.sum": ALL,
            ".github/workflows/ci.yml": ALL,
        }
        for path, expected in cases.items():
            result = scope["select"]([path], lambda _: True)
            self.assertEqual({key for key in SUITES if result[key]}, expected, path)
        self.assertEqual(scope["select"](["go.sum"], None)["go_packages"], "./...")
        self.assertTrue(scope["select"](["docs/readme.md"], None)["docs_only"])
        for path in ("scripts/verify-package-isolation.py", "scripts/verify-document-package.py"):
            self.assertTrue(scope["select"]([path], None)["ui"])

    def test_committed_changes(self):
        with tempfile.TemporaryDirectory() as tmp:
            def git(*args):
                return subprocess.check_output(["git", *args], cwd=tmp, text=True).strip()

            def commit(code, tests, version="1"):
                for path, text in [(scope["SERVER"], code), (scope["PACKAGE"], json.dumps({
                        "scripts": {"test:e2e": tests}, "devDependencies": {"playwright": version}}))]:
                    file = Path(tmp, path)
                    file.parent.mkdir(parents=True, exist_ok=True)
                    file.write_text(text)
                git("add", ".")
                git("-c", "user.name=CI", "-c", "user.email=ci@example.invalid", "commit", "-qm", "test")
                return git("rev-parse", "HEAD")

            git("init", "-q")
            base = commit("package web\n", "node plugin-ui.cjs")
            def run(rev):
                output = Path(tmp, "outputs")
                output.unlink(missing_ok=True)
                subprocess.run(["python3", str(SCRIPT)], cwd=tmp, check=True, capture_output=True,
                               env=dict(os.environ, BASE_SHA=rev, GITHUB_OUTPUT=str(output)))
                return dict(line.split("=", 1) for line in output.read_text().splitlines())

            tests = "node plugin-ui.cjs && node settings-open-codex-managed-browser.cjs"
            wiring = 'package web\nif cfg.StateDir != "" {\n svc.WithManagedCodex(delegate.NewManagedCodex(cfg.StateDir))\n}\n'
            auth = commit(wiring, tests)
            result = run(base)
            self.assertEqual(result["go_packages"], "./internal/adapter/web")
            self.assertEqual(result["ui"], "true")
            for flag in SUITES:
                self.assertEqual(result[flag], "false")
            shared = commit(wiring + "svc.SetPluginGuideProvider(s)\n", tests)
            self.assertEqual(run(auth)["host"], "true")
            commit(wiring + "svc.SetPluginGuideProvider(s)\n", tests, "2")
            self.assertEqual(run(shared)["analysis"], "true")
            commit("package web\n", tests)
            self.assertEqual(run(auth)["analysis"], "false")
            commit("package web\nfoo()\n", tests)
            self.assertEqual(run(auth)["analysis"], "true")
            commit(wiring, tests + " && node plugin-modes.cjs")
            self.assertEqual(run(auth)["analysis"], "true")
            with self.assertRaises(subprocess.CalledProcessError):
                run("missing-base")


if __name__ == "__main__":
    unittest.main()
