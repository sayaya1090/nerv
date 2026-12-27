#!/usr/bin/env python3
"""Exercise a trusted local commit's self-deploy script without touching installed services."""
import argparse
import hashlib
import http.client
import json
import os
import platform
import re
import shutil
import signal
import socket
import subprocess as sp
import sys
import tempfile
import time
import uuid
from contextlib import contextmanager
from datetime import datetime, timezone
from functools import partial
from http.server import HTTPServer, SimpleHTTPRequestHandler
from pathlib import Path
from threading import Thread

ROOT = Path(__file__).resolve().parents[1]


def record(event, **fields):
    print(json.dumps(dict(time=datetime.now(timezone.utc).isoformat(), event=event, **fields)), flush=True)


def require(ok, message):
    if not ok:
        raise RuntimeError(message)


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def get(port, path):
    conn = http.client.HTTPConnection("127.0.0.1", port, timeout=2)
    try:
        conn.request("GET", path)
        response = conn.getresponse()
        require(response.status == 200, f"{path}: HTTP {response.status}")
        return response.read()
    finally:
        conn.close()


@contextmanager
def server(binary, port, home, env):
    proc = sp.Popen([binary, "-addr", f"127.0.0.1:{port}", "-disable-delegates"],
                    cwd=home, env=env, stdout=sp.DEVNULL, stderr=sp.DEVNULL)
    try:
        for _ in range(100):
            require(proc.poll() is None, "isolated server exited")
            try:
                get(port, "/healthz")
                break
            except ConnectionRefusedError:
                time.sleep(.1)
        else:
            raise RuntimeError("isolated server did not start")
        yield proc
    finally:
        proc.terminate()
        try:
            proc.wait(timeout=10)
        except sp.TimeoutExpired:
            proc.kill()
            proc.wait()


def check_down(port):
    with socket.socket() as probe:
        try:
            probe.connect(("127.0.0.1", port))
        except ConnectionRefusedError:
            return
        raise RuntimeError("isolated port is still accepting connections")


def verify_receipt(result, sha, run_id, version):
    require(result["status"] == "passed" and result["sha"] == result["candidate_sha"] == sha
            and result["release_id"] == run_id and result["version"] == version
            and result["milestone_id"] == "out-of-band-deploy" and result["rolled_back"] is False,
            "invalid receipt")


def verify_demo(source, site, version, web_port):
    index = source / "index.html"
    html = index.read_text()
    require(f'data-version="{version}"' in html and '/nerv-demo/demo-mock.js?' in html,
            "invalid demo version or mock URL")
    shutil.copytree(source, site / "nerv-demo")
    handler = partial(SimpleHTTPRequestHandler, directory=str(site))
    with HTTPServer(("127.0.0.1", 0), handler) as httpd:
        worker = Thread(target=httpd.serve_forever, daemon=True)
        worker.start()
        try:
            check_down(web_port)
            for name in ("index.html", "demo-mock.js", "console.js"):
                body = get(httpd.server_port, "/nerv-demo/" + name)
                require(body and body == (source / name).read_bytes(), f"invalid static asset: {name}")
            check_down(web_port)
        finally:
            httpd.shutdown()
            worker.join()
    record("local_demo_served_while_down", index_sha256=digest(index))


def drill(home, sha, version):
    run_id = "drill-" + uuid.uuid4().hex
    record("start", run_id=run_id, sha=sha, version=version, host=platform.platform(),
           scope="isolated-local", github_publish=False)
    repo, bins = home / "src", home / "bin"
    bins.mkdir()
    # Never inherit a production trigger, receipt, service hook or web configuration.
    env = {k: os.environ[k] for k in ("PATH", "JAVA_HOME", "GRADLE_USER_HOME",
           "GRADLE_RO_DEP_CACHE", "GOCACHE", "GOMODCACHE", "GOROOT") if k in os.environ}
    env.update(HOME=str(home), TMPDIR=str(home),
               JAVA_TOOL_OPTIONS=f'"-Djava.io.tmpdir={home}" -Dorg.gradle.caching=true',
               GIT_CONFIG_NOSYSTEM="1", NO_PROXY="127.0.0.1")
    sp.run(["git", "clone", "-q", "--shared", "--no-checkout", ROOT, repo], env=env, check=True)
    opts = dict(cwd=repo, env=env)
    sp.run(["git", "checkout", "-q", "--detach", sha], check=True, **opts)
    sp.run(["git", "remote", "remove", "origin"], check=True, **opts)
    # Build a distinct baseline with a known embedded asset.
    web = bins / "nerv-web"
    marker = repo / "cmd/nerv-web/console/index.html"
    marker_content = b"drill baseline"
    marker.write_bytes(marker_content)
    binaries = [bins / "nerv", web]
    for binary in binaries:
        sp.run(["go", "build", "-o", binary, "./cmd/" + binary.name], check=True, **opts)
    marker.unlink()
    before = {b.name: digest(b) for b in binaries}
    with socket.socket() as probe:
        probe.bind(("127.0.0.1", 0))
        port = probe.getsockname()[1]
    with server(web, port, home, env) as previous:
        require(get(port, "/") == marker_content, "unexpected baseline")
        record("baseline_healthy", pid=previous.pid, hashes=before)
    check_down(port)
    record("stopped", pid=previous.pid, exit_code=previous.returncode)

    receipt = home / "receipt.json"
    deploy_env = dict(env, NERV_RELEASE_ID=run_id, NERV_MILESTONE_ID="out-of-band-deploy",
                      NERV_VERSION=version, NERV_CANDIDATE_SHA=sha, NERV_REPO_DIR=str(repo),
                      NERV_BIN_DIR=str(bins), NERV_SELF_DEPLOY_DIR=str(home / "deploy"),
                      NERV_RECEIPT_PATH=str(receipt), NERV_FORCE_UI_BUILD="1",
                      NERV_HEALTH_URL=f"http://127.0.0.1:{port}/healthz", NERV_HEALTH_TIMEOUT="120",
                      NERV_RESTART_CMD='touch "$HOME/restart"')
    ui = repo / "clients/web/ui"
    with (home / "deploy.log").open("w") as log:
        deploy = sp.Popen(["bash", "scripts/nerv-self-deploy.sh", "run"], cwd=repo,
                          env=deploy_env, stdout=log, stderr=sp.STDOUT, start_new_session=True)
        try:
            deadline = time.monotonic() + 1800
            while not (home / "restart").exists():
                require(deploy.poll() is None, "deployment exited before restart")
                require(time.monotonic() < deadline, "build exceeded 30 minutes")
                time.sleep(.2)
            check_down(port)
            for binary in binaries:
                require(digest(binary.with_suffix(".prev")) == before[binary.name], "backup mismatch")
                output = sp.check_output([binary, "--version"], text=True, **opts)
                require(sha in output and digest(binary) != before[binary.name], "replacement mismatch")
            record("swapped_while_down", hashes={b.name: digest(b) for b in binaries})
            sp.run(["node", "demo/build-demo.mjs", "build/console", "build/demo", "/nerv-demo", version],
                   cwd=ui, env=env, check=True, timeout=100, stdout=log)
            verify_demo(ui / "build/demo", home / "site", version, port)
            with server(web, port, home, env) as current:
                require(deploy.wait(timeout=15) == 0, "self-deploy failed")
                result = json.loads(receipt.read_text())
                verify_receipt(result, sha, run_id, version)
                asset = ui / "build/console/console.js"
                require(get(port, "/console.js") == asset.read_bytes(), "embedded console mismatch")
                record("healthy", pid=current.pid, console_sha256=digest(asset))
        finally:
            if deploy.poll() is None:
                os.killpg(deploy.pid, signal.SIGTERM)
                deploy.wait(timeout=10)
            if deploy.returncode:
                for path in (home / "deploy.log", home / "deploy/self-deploy.last.log"):
                    if path.exists():
                        print(path.read_text(errors="replace")[-1800:], file=sys.stderr)
    record("local_drill_passed", run_id=run_id, sha=sha)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("sha", help="full SHA of a trusted local commit")
    parser.add_argument("version")
    args = parser.parse_args()
    if not re.fullmatch("[0-9a-f]{40}", args.sha) or not re.fullmatch("v[0-9]+[.][0-9]+[.][0-9]+", args.version):
        parser.error("expected full SHA and vX.Y.Z")
    with tempfile.TemporaryDirectory(prefix="oob-") as tmp:
        drill(Path(tmp).resolve(), args.sha, args.version)
