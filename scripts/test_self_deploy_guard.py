"""Exercise the actual shell entry points with temporary files and fake services."""
import json
import os
import shlex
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

    def test_dry_run_receipt_without_system_tmpdir(self):
        # A regular file cannot be used as a temporary directory.
        env = dict(self.env, TMPDIR=str(self.cli), NERV_RELEASE_BRANCH="release/v2",
                   NERV_VERSION="v2's candidate")
        subprocess.run(["bash", SCRIPT, "run", "--dry-run"], cwd=self.root,
                       env=env, check=True, timeout=20)
        record = json.loads(self.receipt.read_text())
        self.assertEqual(record["version"], env["NERV_VERSION"])
        self.assertEqual(record["candidate_sha"], SHA)
        self.assertTrue(record["dry_run"])
        self.assertNotIn("self_deploy", record)
        self.assertFalse(self.marker.exists())
        self.assertEqual(self.current(), self.original)

    def deploy(self):
        self.invoke("run")
        record = json.loads(self.receipt.read_text())
        self.assertEqual(record["status"], "passed")
        self.assertFalse(record["dry_run"])
        self.assertEqual(record["sha"], record["candidate_sha"])
        self.assertEqual(record["self_deploy"], {
            "branch": "main", "fetched": False, "assembled_console": False,
            "pair_restarted": True, "healthz": True,
        })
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

    def test_service_guard_failure_reaches_receipt(self):
        for env, reason in [(dict(DENY="1"), "cannot inspect"),
                            (dict(WRONG=".other"), "service executable mismatch")]:
            self.invoke("run", False, **env)
            result = json.loads(self.receipt.read_text())
            self.assertEqual(result["status"], "failed")
            self.assertIn("recovery blocked: " + reason, result["error"])
            self.assertEqual(result["summary"], result["error"])
            self.assertIn(result["error"], result["log_tail"])
            self.assertNotIn("PRIVATE", self.receipt.read_text())
            self.assertNotIn("Step 1/5", result["log_tail"])
            self.assertFalse(self.marker.exists())

    @unittest.skipUnless(sys.platform == "darwin", "launchd only")
    def test_detached_wrapper_diagnostics(self):
        self.executable(self.root / "launchctl", 'echo "$2 = {"; echo "program = $NERV_BIN_DIR/magi-nerv-web"; echo "}"')
        self.env["NERV_SERVICE_LABEL"] = "io.nerv.magi-nerv-web"
        for pin, reason in [("", "missing reviewed"), ("PRIVATE", "invalid NERV_LAUNCHD_WRAPPER_SHA256 format")]:
            self.invoke("run", False, NERV_LAUNCHD_WRAPPER_SHA256=pin)
            result = json.loads(self.receipt.read_text())
            self.assertIn(reason, result["summary"])
            self.assertIn(result["summary"], result["log_tail"])
            self.assertNotIn("PRIVATE", self.receipt.read_text())
            self.assertEqual(self.current(), self.original)
            self.assertFalse(self.marker.exists())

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

    def test_approval_file_is_private_data_only(self):
        directory = self.root / ".nerv"
        directory.mkdir(mode=0o700)
        approval = directory / "io.nerv.magi-nerv-web.sha256"
        with patch.dict(os.environ, HOME=str(self.root), NERV_LAUNCHD_WRAPPER_SHA256=""):
            self.assertEqual(guard.approved_wrapper_pin(), "")
            approval.write_text("a"*64 + "\n")
            approval.chmod(0o600)
            self.assertEqual(guard.approved_wrapper_pin(), "a"*64)
            with patch.dict(os.environ, NERV_LAUNCHD_WRAPPER_SHA256="b"*64):
                with self.assertRaisesRegex(ValueError, "conflicting"):
                    guard.approved_wrapper_pin()
            approval.chmod(0o644)
            with self.assertRaisesRegex(ValueError, "unsafe"):
                guard.approved_wrapper_pin()
            approval.chmod(0o600)
            approval.write_text("a"*64 + "\ntouch unexpected\n")
            with self.assertRaisesRegex(ValueError, "invalid"):
                guard.approved_wrapper_pin()
            approval.rename(self.root / "other")
            approval.symlink_to(self.root / "other")
            with self.assertRaises(OSError):
                guard.approved_wrapper_pin()

    @unittest.skipUnless(sys.platform == "darwin", "launchd only")
    def test_approval_file_supplies_run_and_check_without_parent_pin(self):
        self.env["NERV_SERVICE_LABEL"] = "io.nerv.magi-nerv-web"
        self.executable(self.root / "launchctl", r"""
case "$1" in
  print)
    wrapper="$NERV_BIN_DIR/magi-nerv-web"
    printf '%s = {\n\tprogram = %s\n\targuments = {\n\t\t%s\n\t\trun-foreground\n\t}\n}\n' "$2" "$wrapper" "$wrapper" ;;
  kickstart) echo restart >> "$HOME/restart" ;;
  *) exit 1 ;;
esac""")
        wrapper = self.bin / "magi-nerv-web"
        self.executable(wrapper, f"exec {shlex.quote(str(self.web))} \\\n  -help")
        approval = self.root / ".nerv/io.nerv.magi-nerv-web.sha256"
        approval.parent.mkdir(mode=0o700)
        self.invoke("check-service", False)
        approval.write_text("a"*64)
        approval.chmod(0o600)
        self.assertIn("digest mismatch", self.invoke("run", False))
        self.assertFalse(self.marker.exists())
        approval.write_text(guard.digest(wrapper) + "\n")
        self.assertIn("verified", self.invoke("check-service"))
        self.deploy()
        self.invoke("check-recovery")
        approval.unlink()
        self.invoke("check-recovery", False)

    def test_launchd_foreground_profile(self):
        label = "io.nerv.magi-nerv-web"
        wrapper = self.bin / "magi-nerv-web"
        self.executable(wrapper, f"exec {shlex.quote(str(self.web))} \\\n  -help")
        pin = guard.digest(wrapper)
        registration = (f"gui/{os.getuid()}/{label} = {{\n\tprogram = {wrapper}\n"
                        f"\targuments = {{\n\t\t{wrapper}\n\t\trun-foreground\n\t}}\n}}\n")
        with patch.object(sys, "platform", "darwin"), patch.object(subprocess, "check_output") as query, \
                patch.dict(os.environ, NERV_LAUNCHD_WRAPPER_SHA256=pin):
            query.return_value = registration
            self.assertIn(pin, guard.service(self.web, label, ""))
            for bad in (registration.replace("run-foreground", "start"),
                        registration.replace(str(wrapper), str(self.web)),
                        registration.replace("run-foreground", "run-foreground\n\t\t-extra")):
                query.return_value = bad
                with self.assertRaises(ValueError):
                    guard.service(self.web, label, "")
            query.return_value = registration
            os.environ["NERV_LAUNCHD_WRAPPER_SHA256"] = ""
            with self.assertRaisesRegex(ValueError, "reviewed"):
                guard.service(self.web, label, "")
            os.environ["NERV_LAUNCHD_WRAPPER_SHA256"] = pin
            wrapper.chmod(0o777)
            with self.assertRaisesRegex(ValueError, "permissions"):
                guard.service(self.web, label, "")
            self.executable(wrapper, "exec /other/nerv-web \\\n  -help")
            with self.assertRaisesRegex(ValueError, "digest"):
                guard.service(self.web, label, "")
            os.environ["NERV_LAUNCHD_WRAPPER_SHA256"] = guard.digest(wrapper)
            with self.assertRaisesRegex(ValueError, "target"):
                guard.service(self.web, label, "")
            wrapper.rename(self.root / "other")
            wrapper.symlink_to(self.root / "other")
            with self.assertRaisesRegex(ValueError, "noncanonical"):
                guard.service(self.web, label, "")

    def test_watcher_persists_only_reviewed_pin(self):
        import plistlib
        self.executable(self.root / "uname", "echo Darwin")
        self.executable(self.root / "launchctl", "exit 0")
        self.env.update(NERV_SERVICE_LABEL="io.nerv.magi-nerv-web", NERV_ARCHIVE_LEGACY_BACKUP="1")
        self.invoke("install", False, NERV_LAUNCHD_WRAPPER_SHA256="bad")
        self.invoke("install", NERV_LAUNCHD_WRAPPER_SHA256="a"*64)
        plist, = (self.root / "Library/LaunchAgents").glob("*.plist")
        env = plistlib.loads(plist.read_bytes())["EnvironmentVariables"]
        self.assertEqual(env["NERV_LAUNCHD_WRAPPER_SHA256"], "a"*64)
        self.assertNotIn("NERV_ARCHIVE_LEGACY_BACKUP", env)

    def test_verified_baseline_preserves_legacy_and_cannot_replace_deployment_receipt(self):
        for path in self.previous:
            path.write_bytes(b"untrusted")
        self.env.update(NERV_INSTALLED_CLI_SHA256=guard.digest(self.cli),
                        NERV_INSTALLED_WEB_SHA256=guard.digest(self.web))
        result = self.invoke("prepare-baseline")
        self.env["NERV_BACKUP_MANIFEST_SHA256"] = result.split("backup_manifest_sha256=")[1].strip()
        saved = self.bin / ("nerv.baseline-" + SHA)
        self.assertEqual(tuple((saved / p.name).read_bytes() for p in self.previous), self.original)
        self.assertEqual([p.read_bytes() for p in self.previous], [b"untrusted"] * 2)
        self.assertIn("verified pre-deployment", self.invoke("check-baseline"))
        self.invoke("prepare-baseline", False)
        self.invoke("check-baseline", False, NERV_RELEASE_ID="other")
        self.invoke("check-baseline", False, NERV_BACKUP_MANIFEST_SHA256="0"*64)
        self.assertIn("missing backup receipt", self.invoke("check-recovery", False))
        (self.bin / "nerv.prev.json").write_bytes((saved / "nerv.prev.json").read_bytes())
        self.assertIn("expected deployment receipt", self.invoke("check-recovery", False))
        (saved / "nerv-web.prev").write_bytes(b"changed")
        self.assertIn("mixed", self.invoke("check-baseline", False))
        self.assertEqual(self.current(), self.original)
        self.assertFalse(self.marker.exists())

    def test_baseline_rejects_unattested_or_mixed_install(self):
        self.invoke("prepare-baseline", False)
        self.env.update(NERV_INSTALLED_CLI_SHA256=guard.digest(self.cli),
                        NERV_INSTALLED_WEB_SHA256="0"*64)
        self.assertIn("approved hashes", self.invoke("prepare-baseline", False))
        self.executable(self.web, 'echo "nerv-web v0 (older, yesterday)"')
        self.env["NERV_INSTALLED_WEB_SHA256"] = guard.digest(self.web)
        self.assertIn("mixed installed", self.invoke("prepare-baseline", False))
        self.assertEqual(set(self.bin.iterdir()), {self.cli, self.web})
        self.assertFalse(self.marker.exists())

    def test_failed_baseline_receipt_write_publishes_nothing(self):
        with patch.dict(os.environ, NERV_INSTALLED_CLI_SHA256=guard.digest(self.cli),
                        NERV_INSTALLED_WEB_SHA256=guard.digest(self.web)), \
                patch.object(guard, "save_record", side_effect=OSError("disk full")):
            with self.assertRaises(OSError):
                guard.baseline("prepare-baseline", [self.cli, self.web], dict(candidate_sha=SHA), "")
        self.assertEqual(set(self.bin.iterdir()), {self.cli, self.web})
        self.assertEqual(self.current(), self.original)

    def test_legacy_archive_before_fresh_backup(self):
        for path in self.previous:
            self.executable(path, 'touch "$HOME/unsafe"')
        legacy = [p.read_bytes() for p in self.previous]
        self.assertIn("missing backup receipt", self.invoke("check-recovery", False))
        self.assertIn("unverified legacy", self.invoke("run", False))
        self.assertEqual(self.current(), self.original)
        self.assertFalse(self.marker.exists())
        self.assertFalse((self.bin / "nerv.prev.json").exists())
        self.assertEqual([p.read_bytes() for p in self.previous], legacy)
        self.env["NERV_ARCHIVE_LEGACY_BACKUP"] = "1"
        self.deploy()
        archive, = self.bin.glob("unverified-*")
        self.assertEqual([(archive / p.name).read_bytes() for p in self.previous], legacy)
        self.invoke("check-recovery")
        self.assertFalse((self.root / "unsafe").exists())

    def test_unsafe_legacy_archive_blocks_swap(self):
        self.previous[0].symlink_to(self.cli)
        self.invoke("run", False, NERV_ARCHIVE_LEGACY_BACKUP="1")
        self.assertFalse(self.marker.exists())
        self.assertTrue(self.previous[0].is_symlink())
        self.assertEqual(self.current(), self.original)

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
        self.assertNotIn("self_deploy", json.loads(self.receipt.read_text()))

    def test_missing_web_never_restores_cli_alone(self):
        self.invoke("run", False, FAIL="1", DAMAGE="1")
        self.assertEqual(self.current(), tuple((self.root / name).read_bytes() for name in ("cli", "web")))
        self.assertFalse(json.loads(self.receipt.read_text())["rolled_back"])
        self.assertEqual(self.marker.read_text(), "restart\n")
