"""Fast failure checks for the isolated release drill."""
import importlib.util
import socket
import tempfile
import unittest
from pathlib import Path

SPEC = importlib.util.spec_from_file_location("drill", Path(__file__).with_name("verify-out-of-band.py"))
drill = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(drill)


class OutOfBandTest(unittest.TestCase):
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
