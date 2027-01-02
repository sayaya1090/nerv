"""Exercise the same filter used by Actions, including real merge-base diffs."""
import json
import os
import runpy
import subprocess
import tempfile
import threading
import unittest
from pathlib import Path
from unittest.mock import patch

SCRIPT = Path(__file__).with_name("ci-scope.py").resolve()
scope = runpy.run_path(str(SCRIPT))
SUITES = scope["discover"]()
ALL = set(SUITES)
# These regression expectations apply only to the original examples. A new
# consumer may legitimately subscribe to any of the same paths.
SDK = {"org-coupling-plugin", "org-coupling-host", "org-analysis-host", "sdk-services"}
EXAMPLES = SDK | {"darwin-sandbox"}


class Scope(unittest.TestCase):
    def test_parallel_browser_failure_preserves_coverage(self):
        runner = runpy.run_path(str(SCRIPT.with_name("ci-e2e.py")))
        command = json.loads((SCRIPT.parents[1] / scope["PACKAGE"]).read_text())["scripts"]["test:e2e"]
        names = runner["select"](command, set(runner["EXTRAS"]))
        self.assertEqual(names, [part.strip().split()[1] for part in command.split("&&")])
        barrier = threading.Barrier(2, timeout=5)
        seen = []
        lock = threading.Lock()

        def execute(cmd, **kwargs):
            with lock:
                seen.append(cmd[1])
                number = len(seen)
            if number <= 2:
                barrier.wait()
            return subprocess.CompletedProcess(cmd, int(number == 1))

        with tempfile.TemporaryDirectory() as root, patch("subprocess.run", execute), patch("builtins.print"):
            with self.assertRaisesRegex(SystemExit, "Failed browser suites"):
                runner["run_suites"](names, 2, Path(root))
        self.assertCountEqual(seen, names)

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
            "internal/adapter/delegate/sandbox.go": {"darwin-sandbox"},
            "clients/web/ui/test/a.cjs": set(),
            "sdk/agentruntime/session.go": set(),
            "examples/ext-org-coupling/main.go.tmpl": {"org-coupling-plugin", "org-analysis-host"},
            "examples/ext-org-analysis/qa.sh": {"org-analysis-host"},
            "scripts/testdata/org-coupling/releases.json": {"org-coupling-host"},
            "internal/app/org_analysis.go": {"org-analysis-host"},
            "internal/app/org_coupling.go": {"org-analysis-host", "org-coupling-host"},
            "sdk/organalysis/contract.go": {"org-analysis-host", "org-coupling-host"},
            "internal/adapter/web/package_services.go": {"sdk-services", "org-analysis-host", "org-coupling-host"},
            "sdk/testdata/services/standalone.py": {"sdk-services"},
            "internal/adapter/pluginruntime/worker.go": {"org-analysis-host", "org-coupling-host", "sdk-services"},
            "cmd/nerv-plugin/main.go": SDK,
            "sdk/pluginmanifest/manifest.go": SDK,
            "go.sum": ALL,
            ".github/workflows/ci.yml": ALL,
        }
        for path, expected in cases.items():
            result = scope["select"]([path], lambda _: True)
            self.assertEqual(result["selected"] & EXAMPLES, expected & ALL & EXAMPLES, path)
        self.assertEqual(scope["select"](["go.sum"], None)["go_packages"], "./...")
        self.assertTrue(scope["select"](["docs/readme.md"], None)["docs_only"])
        for path in ("scripts/verify-package-isolation.py", "scripts/verify-document-package.py"):
            self.assertTrue(scope["select"]([path], None)["ui"])

    def test_go_callers(self):
        def packages(*paths):
            result = scope["select"](paths, lambda _: True)
            self.assertTrue(result["go"])
            return result["go_packages"].split()

        # #1558 changed app behavior without touching TestMagiStatsReport.
        contract = "internal/app/org_impact.go"
        engine = "./internal/adapter/engine"
        self.assertIn(engine, packages(contract))
        self.assertEqual(packages("internal/app/org_impact_test.go"), ["./internal/app"])
        affected = packages("internal/adapter/features/repository/package.go",
                            "internal/adapter/web/packages.go", contract)
        self.assertIn(engine, affected)
        self.assertEqual(affected, sorted(set(affected)))
        self.assertIn(engine, packages("sdk/organalysis/contract.go"))
        self.assertIn("./cmd/nerv-plugin", packages("sdk/plugin/host.go"))
        self.assertIn("./cmd/nerv-plugin", packages("sdk/plugin/ui.js"))
        self.assertEqual(packages("cmd/nerv-plugin/main.go"), ["./cmd/nerv-plugin"])
        for path in ("docs/readme.md", "clients/web/ui/test/dashboard.cjs"):
            result = scope["select"]([path], None)
            self.assertFalse(result["go"])
            self.assertEqual(result["go_packages"], "")

    def test_go_unknown(self):
        def check(path):
            result = scope["select"]([path], None)
            self.assertTrue(result["go"])
            self.assertEqual(result["go_packages"], "./...")

        check("internal/removed/contract.go")
        incomplete = json.dumps(dict(Dir=str(Path.cwd() / "internal/app"),
                                     ImportPath="example.org/internal/app", Incomplete=True))
        for output in ("", "not-json", "{}", "null", incomplete):
            with patch.object(subprocess, "check_output", return_value=output):
                check("internal/app/org_impact.go")
        for error in (FileNotFoundError(), subprocess.CalledProcessError(1, "go"),
                      subprocess.TimeoutExpired("go", 90)):
            with patch.object(subprocess, "check_output", side_effect=error):
                check("internal/app/org_impact.go")

    def test_discovery(self):
        import shutil
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            def add(name, deps):
                folder = root / "plugins" / name
                folder.mkdir(parents=True, exist_ok=True)
                (folder / "verify.sh").write_text("exit 0")
                (folder / "ci.json").write_text(json.dumps({name: dict(
                    paths=["external/" + name + "/*"], script="verify.sh", depends_on=deps)}))
            read = lambda: scope["discover"](root)
            add("first", [])
            add("second", ["first"])
            add("third", ["second"])
            old = read()
            add("other", [])
            new = read()
            affected = scope["affected"]
            self.assertEqual(affected(["plugins/other/ci.json"], new, old), {"other"})
            self.assertEqual(affected(["external/first/x"], new, new), set(old))
            self.assertEqual(affected(["sdk/new-contract/x"], new, new), set(new))
            shutil.rmtree(root / "plugins/first")
            with self.assertRaises(ValueError):
                read()
            add("second", [])
            self.assertEqual(affected(["plugins/first/ci.json"], read(), new), {"second", "third"})
            (root / "plugins/other/ci.json").unlink()
            with self.assertRaises(FileNotFoundError):
                read()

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
            import shutil
            for folder in ("plugins", ".github/checks"):
                if (SCRIPT.parents[1] / folder).exists():
                    shutil.copytree(SCRIPT.parents[1] / folder, Path(tmp) / folder)
            # A real module exercises production, internal-test and external-test edges.
            for path, body in {
                "internal/contract/api.go": "package contract",
                "internal/service/api.go": 'package service\nimport _ "example.org/fixture/internal/contract"',
                "internal/client/api.go": 'package client\nimport _ "example.org/fixture/internal/service"',
                "internal/tests/api_test.go": 'package tests\nimport _ "example.org/fixture/internal/service"',
                "internal/external/api_test.go": 'package external_test\nimport _ "example.org/fixture/internal/client"',
            }.items():
                file = Path(tmp, path)
                file.parent.mkdir(parents=True, exist_ok=True)
                file.write_text(body + "\n")
            Path(tmp, "go.mod").write_text("module example.org/fixture\n\ngo 1.22\n")
            base = commit("package web\n", "node plugin-ui.cjs")
            def run(rev):
                output = Path(tmp, "outputs")
                output.unlink(missing_ok=True)
                subprocess.run(["python3", str(SCRIPT)], cwd=tmp, check=True, capture_output=True,
                               env=dict(os.environ, BASE_SHA=rev, GITHUB_EVENT_NAME="pull_request", CHECK_STAGING="false", GITHUB_OUTPUT=str(output)))
                data = dict(line.split("=", 1) for line in output.read_text().splitlines())
                selected = {item["name"] for g in ("parallel","isolated") for item in json.loads(data[g])}
                return dict(data, **{n: str(n in selected).lower() for n in SUITES})

            Path(tmp, "internal/contract/api.go").write_text("package contract\ntype API interface{}\n")
            changed = commit("package web\n", "node plugin-ui.cjs")
            result = run(base)
            self.assertEqual(result["go"], "true")
            self.assertEqual(result["go_packages"].split(), [
                "./internal/client", "./internal/contract", "./internal/external",
                "./internal/service", "./internal/tests"])
            self.assertEqual(result["ui"], "false")
            base = changed
            tests = "node plugin-ui.cjs && node settings-open-codex-managed-browser.cjs"
            wiring = 'package web\nif cfg.StateDir != "" {\n svc.WithManagedCodex(delegate.NewManagedCodex(cfg.StateDir))\n}\n'
            auth = commit(wiring, tests)
            result = run(base)
            self.assertEqual(result["go_packages"], "./internal/adapter/web")
            self.assertEqual(result["ui"], "true")
            for flag in EXAMPLES & ALL:
                self.assertEqual(result[flag], "false")
            shared = commit(wiring + "svc.SetPluginGuideProvider(s)\n", tests)
            self.assertEqual(run(auth)["sdk-services"], "true")
            commit(wiring + "svc.SetPluginGuideProvider(s)\n", tests, "2")
            if "org-analysis-host" not in ALL:
                return
            self.assertEqual(run(shared)["org-analysis-host"], "true")
            commit("package web\n", tests)
            self.assertEqual(run(auth)["org-analysis-host"], "false")
            commit("package web\nfoo()\n", tests)
            self.assertEqual(run(auth)["org-analysis-host"], "true")
            commit(wiring, tests + " && node plugin-modes.cjs")
            self.assertEqual(run(auth)["org-analysis-host"], "true")
            with self.assertRaises(subprocess.CalledProcessError):
                run("missing-base")


if __name__ == "__main__":
    unittest.main()
