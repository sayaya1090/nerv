"""Offline contract tests. No container, authentication, network or production effects."""
import json
import os
import subprocess as sp
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import offline_publish as op


class OfflineTest(unittest.TestCase):
    @unittest.skipUnless(os.getenv("NERV_TEST_OFFLINE_IMAGE"), "requires approved local image ID")
    def test_local_transport_in_private_container(self):
        # Synthetic input only. No release, approval, server outage or proof.
        step = b"""cd build/demo
git init -q -b gh-pages
git add index.html
git -c user.name=test -c user.email=test@example.invalid commit -qm fixture
git push -q --force "git@github.com:${DEMO_REPO}.git" gh-pages
"""
        with tempfile.TemporaryDirectory() as tmp:
            site = Path(tmp)
            (site / "index.html").write_text("fixture")
            archive = op.payload(site, "0" * 40, step)
            samples, (cid, info, lines) = op.observe(
                lambda: None, lambda: op.execute(os.environ["NERV_TEST_OFFLINE_IMAGE"], archive))
            self.assertEqual(info["preflight"], "isolation-verified")
            op.validate(samples, lines, op.stamp())
            print("fixture only", cid, info["network"], info["pid"], lines)

    def setUp(self):
        self.sha = "a" * 40
        self.image = "sha256:" + "b" * 64
        self.expected = dict(kind="offline_call", candidate_sha=self.sha,
                             workflow_sha256="c" * 64, publish_run_sha256="d" * 64)
        self.scope = dict(self.expected, reason="local only", approved_at=self.at(0), approved_by="manager")
        self.gate = dict(milestone_id="out-of-band-deploy", mode="agent_auto", publication_scope=self.scope)
        self.overview = dict(release=dict(release_id="REL-test", deployment=dict(candidate_sha=self.sha),
                                          test_schedule=[self.gate]), readiness=dict(publication_kind="offline_call"))
        self.container = dict(Image=self.image, Mounts=[], Config={"User": "65534:65534"},
                              HostConfig=dict(NetworkMode="none", PidMode="private", CapDrop=["ALL"],
                                                                          ReadonlyRootfs=True, Privileged=False))
        self.samples = [self.at(2), self.at(3)]
        self.lines = ["a"*40, "git version 2", "push " + self.at(2, 1) + " " + op.DEST + " gh-pages",
                      "ssh " + self.at(2, 2) + " " + op.COMMAND]

    @staticmethod
    def at(second, ms=0):
        return f"2025-01-01T00:00:{second:02}.{ms:03}Z"

    def test_scope_cannot_silently_fall_back(self):
        with patch.object(op, "candidate", return_value=(self.expected, b"test")):
            for field in self.scope:
                with self.subTest(field=field), self.assertRaises(RuntimeError):
                    self.gate["publication_scope"] = {**self.scope, field: ""}
                    op.scope_for(self.overview, self.sha)
            self.gate["publication_scope"] = self.scope
            self.overview["readiness"]["publication_kind"] = "pages"
            with self.assertRaises(RuntimeError):
                op.scope_for(self.overview, self.sha)

    def test_reject_exposure(self):
        for key, value in dict(NetworkMode="bridge", PidMode="host", Privileged=True,
                               Binds=["/run:/run"], ReadonlyRootfs=False).items():
            with self.subTest(key=key), self.assertRaises(RuntimeError):
                op.isolation(dict(self.container, HostConfig={**self.container["HostConfig"], key: value}), self.image)
        with self.assertRaises(RuntimeError):
            op.isolation(dict(self.container, Mounts=[dict(Type="bind")]), self.image)

    def test_invalid_observations(self):
        for times in ([], self.samples[:1], self.samples[::-1], [self.at(2), self.at(3, 1)],
                      [self.at(2, 1), self.at(3)], [self.at(2), self.at(2, 2)]):
            with self.assertRaises(RuntimeError):
                op.validate(times, self.lines, self.at(4))
        for lines in (self.lines * 2, self.lines[:3], self.lines[:3] + [self.lines[3] + "x"],
                      self.lines[:2] + [self.lines[2].replace("gh-pages", "other"), self.lines[3]]):
            with self.assertRaises(RuntimeError):
                op.validate(self.samples, lines, self.at(4))

    def test_container_checks_before_execution_and_cleans_up(self):
        cid = "e"*64
        calls = []

        def local_cli(args, **opts):
            self.assertEqual(args[3:5], ["--host", "unix:///var/run/docker.sock"])
            self.assertEqual(set(opts["env"]), {"HOME", "PATH"})
            command = args[5]
            calls.append(command)
            if command == "create":
                for flag in ("--network=none", "--pull=never", "--cap-drop=ALL", "--read-only"):
                    self.assertIn(flag, args)
                return cid.encode()
            if command == "inspect":
                return json.dumps([self.container]).encode()
            if command == "start":
                self.assertEqual(opts["input"], b"archive")
                return ("isolation-verified\n" + "\n".join(self.lines)).encode()
            self.assertEqual(args[5:], ["rm", "-f", cid])
            return b""

        with patch.object(op.sp, "check_output", side_effect=local_cli):
            self.assertEqual(op.execute(self.image, b"archive")[2], self.lines)
            self.assertEqual(calls, ["create", "inspect", "start", "rm"])
            calls.clear()
            self.container["HostConfig"]["NetworkMode"] = "host"
            with self.assertRaises(RuntimeError):
                op.execute(self.image, b"archive")
            self.assertEqual(calls, ["create", "inspect", "rm"])

    def test_replay(self):
        with tempfile.TemporaryDirectory() as tmp, patch.object(op, "candidate", return_value=(self.expected, b"test")), \
                patch.object(op, "scripts", return_value={"deploy": "a"*64}):
            job = op.Offline(self.overview, self.sha, self.image)
            run = "drill-" + "f"*32
            root = Path(tmp)
            binaries = [root / "nerv", root / "nerv-web"]
            for b in binaries:
                b.write_bytes(b"before")
            hashes = {b.name: op.digest(b.read_bytes()) for b in binaries}
            job.raw = dict(binding=job.binding, scripts=op.scripts(self.sha), drill_run_id=run,
                           server="server", stopped=self.at(1), baseline=hashes, backup=hashes,
                           replacement={k: "b"*64 for k in hashes}, samples=self.samples,
                           container="1"*64, runner=dict(op.isolation(self.container, self.image),
                                                         preflight="isolation-verified"), transport=self.lines)
            job.save(root, binaries, self.at(4), dict(sha=self.sha, release_id=run, status="passed"))
            proof = job.replay(root / run)
            self.assertNotIn("pages", proof)
            self.assertNotIn("reuse_basis", proof)
            self.assertEqual(proof["offline_call"]["drill_run_id"], run)
            raw = root / run / "raw.json"
            raw.write_text(json.dumps(dict(job.raw, restored={"nerv-web": "x"})))
            with self.assertRaises(RuntimeError):
                job.replay(root / run)

    def test_shell_syntax_and_no_link_transfer(self):
        for script in [op.BOOT, *op.TOOLS.values()]:
            sp.run(["bash", "-n"], input=script.encode(), check=True)
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp)
            (path / "link").symlink_to("missing")
            with self.assertRaises(RuntimeError):
                op.payload(path, self.sha, b"test")
