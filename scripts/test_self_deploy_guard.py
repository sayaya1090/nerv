"""Exercise the actual shell entry points with temporary files and fake services."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

import self_deploy_guard as guard

SCRIPT = Path(__file__).resolve().with_name("nerv-self-deploy.sh")
SHA = "a" * 40


class RecoveryTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory(prefix="pair test ")
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name).resolve()
        self.bin = self.root / "bin"
        self.bin.mkdir()
        self.receipt = self.root / "result.json"
        self.env = dict(HOME=str(self.root), NERV_BIN_DIR=str(self.bin),
                        PATH=str(self.root) + os.pathsep + os.environ["PATH"],
                        NERV_REPO_DIR=str(self.root), NERV_CANDIDATE_SHA=SHA,
                        NERV_RELEASE_ID="REL-test", NERV_VERSION="v2",
                        NERV_RECEIPT_PATH=str(self.receipt),
                        NERV_SERVICE_LABEL="test.web", NERV_SYSTEMD_UNIT="test.service",
                        NERV_BUILD_CMD='cp "$HOME/cli" "$BINARY_NEW"; cp "$HOME/web" "$WEB_BINARY_NEW"')
        self.cli, self.web = self.bin / "nerv", self.bin / "nerv-web"
        self.previous = [self.cli.with_suffix(".prev"), self.web.with_suffix(".prev")]
        self.marker = self.root / "restart"
        for path, new in [(self.cli, "cli"), (self.web, "web")]:
            self.executable(path, f'echo "{path.name} v1 (old, yesterday)"')
            self.executable(self.root / new, f'echo "{path.name} v2 (new, today)"')
        self.original = self.current()
        self.executable(self.root / "git", 'case "$1" in rev-parse) echo "$NERV_CANDIDATE_SHA";; *) exit 1;; esac')
        self.executable(self.root / "curl", "exit 0")
        manager = """
case "$1 $2" in
  "print "*|"--user show")
    [ "$DENY" != 1 ] || { echo PRIVATE >&2; exit 1; }
    web="$NERV_BIN_DIR/nerv-web$WRONG"
    if [ "$1" = print ]; then
      echo "gui/$(id -u)/test.web = {"; echo "program = $web"; echo "}"
    else
      echo "Id=test.service"; echo "LoadState=loaded"; echo "ExecStart={ path=$web ; }"
    fi ;;
  "kickstart -k"|"--user restart")
    echo restart >> "$HOME/restart"
    if [ "$FAIL" = 1 ]; then
      [ "$DAMAGE" != 1 ] || rm "$NERV_BIN_DIR/nerv-web.prev"
      exit 1
    fi ;;
  *) exit 1 ;;
esac
"""
        for name in ("launchctl", "systemctl"):
            self.executable(self.root / name, manager)

    def executable(self, path, body):
        path.write_text("#!/bin/sh\n" + body + "\n")
        path.chmod(0o700)

    def current(self):
        return self.cli.read_bytes(), self.web.read_bytes()

    def invoke(self, action, ok=True, **overrides):
        result = subprocess.run(["bash", SCRIPT, action], cwd=self.root,
                                env=dict(self.env, **overrides), text=True,
                                stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=20)
        self.assertEqual(result.returncode == 0, ok, result.stdout)
        self.assertNotIn("command not found", result.stdout)
        self.assertNotIn("PRIVATE", result.stdout)
        return result.stdout

    def deploy(self):
        self.invoke("run")
        record = json.loads(self.receipt.read_text())
        self.assertEqual(record["status"], "passed")
        self.env["NERV_BACKUP_MANIFEST_SHA256"] = record["backup_manifest_sha256"]
        self.assertEqual(tuple(p.read_bytes() for p in self.previous), self.original)
        self.assertEqual(self.marker.read_text(), "restart\n")
        self.assertNotEqual(self.current(), self.original)
        self.receipt.unlink()  # reconciliation consumes the transient receipt

    def test_service_only_is_read_only(self):
        before = set(self.root.rglob("*"))
        self.assertIn("verified", self.invoke("check-service"))
        self.invoke("check-service", False, DENY="1")
        self.assertEqual(before, set(self.root.rglob("*")))

    def test_service_identity_and_denial_before_swap(self):
        for env in [dict(DENY="1"), dict(WRONG=".other"),
                    dict(NERV_SERVICE_LABEL="wrong", NERV_SYSTEMD_UNIT="wrong.service")]:
            self.invoke("run", False, **env)
            self.assertEqual(self.current(), self.original)
            self.assertFalse(self.marker.exists())
            self.assertFalse(any(p.exists() for p in self.previous))

    def test_manager_domains(self):
        for platform, output in [
            ("darwin", f"gui/{os.getuid()}/test.web = {{\n\tprogram = {self.web}\n}}"),
            ("linux", f"Id=test.service\nLoadState=loaded\nExecStart={{ path={self.web} ; argv[]=web }}")
        ]:
            with patch.object(sys, "platform", platform), patch.object(subprocess, "check_output") as query:
                query.return_value = output
                guard.service(self.web, "test.web", "test.service")
                cmd = query.call_args.args[0]
                if platform == "linux":
                    self.assertEqual(cmd[:3], ["systemctl", "--user", "show"])
                else:
                    self.assertEqual(cmd, ["launchctl", "print", f"gui/{os.getuid()}/test.web"])
                query.return_value = output.replace("gui/", "system/").replace("Id=test", "Id=wrong")
                with self.assertRaises(ValueError):
                    guard.service(self.web, "test.web", "test.service")

    def test_mixed_installed_versions(self):
        self.executable(self.web, 'echo "nerv-web v0 (older, yesterday)"')
        self.assertIn("mixed installed", self.invoke("run", False))
        self.assertFalse(self.marker.exists())

    def test_read_only_check_and_receipt_binding(self):
        self.deploy()
        before = self.current()
        self.assertIn("verified", self.invoke("check-recovery"))
        for env in [dict(NERV_CANDIDATE_SHA="b"*40), dict(NERV_RELEASE_ID="stale"),
                    dict(NERV_BACKUP_MANIFEST_SHA256=""), dict(DENY="1"), dict(WRONG=".other")]:
            self.invoke("check-recovery", False, **env)
        manifest = self.bin / "nerv.prev.json"
        manifest.write_text(manifest.read_text() + " ")
        self.assertIn("stale", self.invoke("check-recovery", False))
        self.assertEqual(self.current(), before)
        self.assertEqual(self.marker.read_text(), "restart\n")
        self.assertFalse(self.receipt.exists())

    def test_next_backup_binds_prior_health_receipt(self):
        self.deploy()
        previous = json.loads((self.bin / "nerv.last-healthy.json").read_text())
        self.assertEqual(previous["status"], "passed")
        self.invoke("run", NERV_RELEASE_ID="REL-next")
        manifest = json.loads((self.bin / "nerv.prev.json").read_text())
        self.assertEqual(manifest["previous_receipt"], previous)
        self.cli.write_bytes(b"unexpected")
        self.assertIn("last healthy", self.invoke("run", False))

    def test_receipt_for_an_older_installation(self):
        self.deploy()
        self.cli.write_bytes(b"later install")
        self.assertIn("installed files differ", self.invoke("check-recovery", False))

    def test_mixed_stale_and_missing(self):
        self.deploy()
        self.previous[0].write_bytes(b"other")
        self.assertIn("mixed", self.invoke("check-recovery", False))
        self.previous[1].write_bytes(b"other")
        self.assertIn("stale", self.invoke("check-recovery", False))
        self.previous[0].unlink()
        self.assertIn("missing", self.invoke("check-recovery", False))

    def test_restart_failure_restores_verified_pair(self):
        self.invoke("run", False, FAIL="1")
        self.assertEqual(self.current(), self.original)
        self.assertTrue(json.loads(self.receipt.read_text())["rolled_back"])

    def test_missing_web_never_restores_cli_alone(self):
        self.invoke("run", False, FAIL="1", DAMAGE="1")
        self.assertEqual(self.current(), tuple((self.root / name).read_bytes() for name in ("cli", "web")))
        self.assertFalse(json.loads(self.receipt.read_text())["rolled_back"])
        self.assertEqual(self.marker.read_text(), "restart\n")
