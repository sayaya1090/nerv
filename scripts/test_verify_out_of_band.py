"""Fast failure checks for the isolated release drill."""
import importlib.util
import os
import socket
import tempfile
import unittest
from datetime import datetime, timezone
from pathlib import Path
from unittest.mock import patch

SPEC = importlib.util.spec_from_file_location("drill", Path(__file__).with_name("verify-out-of-band.py"))
drill = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(drill)


class OutOfBandTest(unittest.TestCase):
    def test_preflight_uses_only_selected_browser_before_clone(self):
        with tempfile.TemporaryDirectory() as directory, patch.object(drill, "record"), \
                patch.dict(os.environ, {"CHROME_BIN": "untrusted", "NERV_CHROME_PATH": "other",
                                        "MAC_CHROMIUM_TMPDIR": "/shared", "GITHUB_TOKEN": "secret",
                                        "NERV_RESTART_CMD": "production"}), \
                patch.object(drill.sp, "run") as run:
            home = Path(directory).resolve()
            binary = home / "browser"
            binary.touch(mode=0o700)
            run.return_value = drill.sp.CompletedProcess([], 1, stderr="secret\nChrome launch failed\n")
            with patch.object(drill.platform, "platform", return_value="test"), \
                    patch.object(drill.platform, "system", return_value="Linux"), \
                    self.assertRaisesRegex(RuntimeError, "^DevTools preflight failed: Chrome launch failed$"):
                drill.drill(home, "a" * 40, "v0.0.1", chrome_bin=binary)
            run.assert_called_once()
            env = run.call_args.kwargs["env"]
            self.assertEqual(env["HOME"], str(home))
            self.assertEqual(env["TMPDIR"], str(home))
            self.assertEqual(env["CHROME_BIN"], str(binary))
            self.assertEqual(env["NERV_CHROME_PATH"], str(binary))
            self.assertEqual(env["MAC_CHROMIUM_TMPDIR"], str(home / "c"))
            self.assertEqual((home / "c").stat().st_mode & 0o777, 0o700)
            self.assertNotIn("GITHUB_TOKEN", env)
            self.assertNotIn("NERV_RESTART_CMD", env)

    def test_preflight_reports_renderer_stage_only(self):
        with tempfile.TemporaryDirectory() as directory, patch.object(drill, "record") as record, \
                patch.object(drill.sp, "run") as run, patch.object(drill.platform, "system", return_value="Linux"):
            run.return_value = drill.sp.CompletedProcess([], 1, stderr="private endpoint\nChrome DOM marker timeout\n")
            with self.assertRaisesRegex(RuntimeError, "^DevTools preflight failed: Chrome DOM marker timeout$"):
                drill.browser_preflight({}, Path(directory), Path("/bin/sh"))
            self.assertEqual(run.call_args.kwargs["timeout"], 25)
            record.assert_not_called()

    def test_browser_preflight_rejects_bad_paths(self):
        with tempfile.TemporaryDirectory() as directory:
            home = Path(directory)
            with self.assertRaisesRegex(RuntimeError, "reviewed Chromium"):
                drill.browser_preflight({}, home, Path("relative"))
            with patch.object(drill.platform, "system", return_value="Darwin"), \
                    self.assertRaisesRegex(RuntimeError, "shorter private"):
                drill.browser_preflight({}, home / ("x" * 61), Path("/bin/sh"))

    def test_pages_requires_same_candidate_runner_and_outage(self):
        sha, revision = "a" * 40, "b" * 40
        start = "2026-12-27T23:00:01Z"
        end = "2026-12-27T23:00:05Z"
        step = dict(name="Publish to sayaya1090/nerv-demo (gh-pages)", conclusion="success",
                    started_at=start, completed_at=end)
        job = dict(run_id=42, id=17, head_sha=sha, workflow_name="console-demo-pages",
                   html_url="https://github.com/sayaya1090/nerv/actions/runs/42/job/17",
                   status="completed", conclusion="success", runner_name="runner",
                   labels=["self-hosted", "nerv-local"], steps=[step],
                   started_at=start, completed_at=end)
        commit = dict(sha=revision, html_url=f"https://github.com/sayaya1090/nerv-demo/commit/{revision}",
                      commit=dict(message="Deploy console demo from sayaya1090/nerv@aaaaaaa",
                                  committer=dict(date="2026-12-27T23:00:03Z")))
        stopped = datetime(2026, 12, 27, 23, tzinfo=timezone.utc)
        observed = stopped.replace(second=6)
        with patch.object(drill, "record") as record:
            drill.verify_pages(job, commit, sha, stopped, observed)
            self.assertEqual(record.call_args.kwargs["actions_run_id"], 42)
        for changes in (dict(head_sha=revision), dict(labels=["self-hosted"]), dict(run_id=41),
                        dict(conclusion="failure"), dict(steps=[]),
                        dict(steps=[dict(step, conclusion="skipped")]),
                        dict(started_at="2026-12-27T22:59:59Z"),
                        dict(completed_at="2026-12-27T23:00:07Z")):
            with self.subTest(changes=changes), self.assertRaises(RuntimeError):
                drill.verify_pages(dict(job, **changes), commit, sha, stopped, observed)
        for changes in (dict(message="stale"), dict(committer=dict(date="2026-12-27T22:00:00Z"))):
            with self.subTest(changes=changes), self.assertRaises(RuntimeError):
                drill.verify_pages(job, dict(commit, commit=dict(commit["commit"], **changes)),
                                   sha, stopped, observed)

    def test_missing_pages_evidence_times_out(self):
        with tempfile.TemporaryDirectory() as directory, patch.object(drill, "record"), \
                patch.object(drill.time, "monotonic", side_effect=[0, 1801]), \
                patch.object(drill, "check_down") as probe:
            with self.assertRaisesRegex(RuntimeError, "timed out"):
                drill.wait_for_pages(Path(directory), "a" * 40, 1234, None)
            probe.assert_called_once_with(1234)

    def test_pages_files_cannot_override_live_listener(self):
        with tempfile.TemporaryDirectory() as directory, socket.socket() as listener, \
                patch.object(drill, "record"):
            for name in ("job.json", "commit.json"):
                (Path(directory) / name).write_text("{}")
            listener.bind(("127.0.0.1", 0))
            listener.listen()
            with self.assertRaisesRegex(RuntimeError, "accepting connections"):
                drill.wait_for_pages(Path(directory), "a" * 40, listener.getsockname()[1], None)

    def test_demo_rejects_stale_version(self):
        with tempfile.TemporaryDirectory() as tmp:
            source = Path(tmp)
            (source / "index.html").write_text('<script src="/nerv-demo/demo-mock.js?v=x" data-version="v1.0.0"></script>')
            with self.assertRaisesRegex(RuntimeError, "invalid demo"):
                drill.verify_demo(source, source / "site", "v1.0.1", 0)

    def test_requires_stopped_listener(self):
        with socket.socket() as listener:
            listener.bind(("127.0.0.1", 0))
            port = listener.getsockname()[1]
            listener.listen()
            with self.assertRaisesRegex(RuntimeError, "accepting connections"):
                drill.check_down(port)
        drill.check_down(port)

    def test_receipt_must_prove_this_run_and_candidate(self):
        sha = "a" * 40
        receipt = dict(status="passed", sha=sha, candidate_sha=sha, release_id="drill-test",
                       version="v1.2.3", milestone_id="out-of-band-deploy", rolled_back=False)
        args = (sha, "drill-test", "v1.2.3")
        drill.verify_receipt(receipt, *args)
        for field, value in dict(status="failed", sha=sha[:8], candidate_sha="b" * 40,
                                 release_id="previous", version="v1.2.2",
                                 milestone_id="other", rolled_back=True).items():
            with self.subTest(field=field), self.assertRaisesRegex(RuntimeError, "invalid receipt"):
                drill.verify_receipt({**receipt, field: value}, *args)
