#!/usr/bin/env python3
"""Exercise a trusted local commit's self-deploy script without touching installed services."""
import argparse
import hashlib
import http.client
import json
import os
import platform
import re
import shlex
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
    command = [binary, "-addr", f"127.0.0.1:{port}", "-disable-delegates"]
    if binary.name == "magi-nerv-web":
        command = [binary, "run-foreground"]
    proc = sp.Popen(command,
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


def verify_pages(job, commit, sha, stopped, observed):
    """Correlate operator-exported GitHub REST responses without credentials."""
    def timestamp(value):
        return datetime.strptime(value, "%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=timezone.utc)

    run = job["run_id"]
    require(job["html_url"] == f"https://github.com/sayaya1090/nerv/actions/runs/{run}/job/{job['id']}"
            and job["head_sha"] == sha and job["workflow_name"] == "console-demo-pages"
            and job["status"] == "completed" and job["conclusion"] == "success"
            and job["runner_name"] and {"self-hosted", "nerv-local"} <= set(job["labels"]),
            "unexpected demo job or runner")
    publish = [step for step in job["steps"]
               if step["name"] == "Publish to sayaya1090/nerv-demo (gh-pages)"]
    require(len(publish) == 1 and publish[0]["conclusion"] == "success", "missing successful publish")
    step = publish[0]
    revision = commit["sha"]
    require(re.fullmatch("[0-9a-f]{40}", revision)
            and commit["html_url"] == f"https://github.com/sayaya1090/nerv-demo/commit/{revision}"
            and commit["commit"]["message"] == f"Deploy console demo from sayaya1090/nerv@{sha[:7]}",
            "unexpected demo commit")
    require(stopped <= timestamp(job["started_at"]) <= timestamp(step["started_at"])
            <= timestamp(commit["commit"]["committer"]["date"]) <= timestamp(step["completed_at"])
            <= timestamp(job["completed_at"]) <= observed, "publish outside isolated outage")
    record("pages_evidence_matched", sha=sha, actions_run_id=run, job_id=job["id"],
           runner=job["runner_name"], labels=job["labels"], demo_commit=revision,
           job_start=job["started_at"], job_end=job["completed_at"],
           publish_start=step["started_at"], publish_end=step["completed_at"])


def wait_for_pages(directory, sha, port, stopped):
    record("awaiting_pages_evidence", sha=sha, timeout_seconds=1800)
    deadline = time.monotonic() + 1800
    paths = [directory / name for name in ("job.json", "commit.json")]
    while not all(path.is_file() for path in paths):
        check_down(port)
        require(time.monotonic() < deadline, "timed out waiting for Pages evidence")
        time.sleep(1)
    job, commit = (json.loads(path.read_text()) for path in paths)
    check_down(port)
    verify_pages(job, commit, sha, stopped, datetime.now(timezone.utc))


def browser_preflight(env, home, chrome_bin):
    if chrome_bin is None:
        chrome_bin = next((Path(name) for name in (
            "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
            "/usr/bin/google-chrome", "/usr/bin/chromium", "/usr/bin/chromium-browser"
        ) if Path(name).is_file()), None)
    require(chrome_bin and chrome_bin.is_absolute() and chrome_bin.is_file()
            and os.access(chrome_bin, os.X_OK), "expected a reviewed Chromium executable (--chrome-bin)")
    tmp = home / "c"
    if platform.system() == "Darwin":
        # Leave space for Chromium's random subdirectory and SingletonSocket.
        require(len(os.fsencode(tmp)) <= 60, "use a shorter private --tmp-root for Chromium sockets")
    tmp.mkdir(mode=0o700)
    env.update(CHROME_BIN=str(chrome_bin), NERV_CHROME_PATH=str(chrome_bin),
               MAC_CHROMIUM_TMPDIR=str(tmp))
    try:
        result = sp.run(["node", ROOT / "clients/web/ui/test/drill-chromium.cjs"],
                        cwd=home, env=env, timeout=25, capture_output=True, text=True)
    except sp.TimeoutExpired:
        raise RuntimeError("Chromium preflight timed out") from None
    if result.returncode:
        reason = next((line for line in result.stderr.splitlines()
                       if re.fullmatch(r"Chrome [a-zA-Z ()0-9]+", line)), "Chromium unavailable")
        raise RuntimeError("DevTools preflight failed: " + reason)
    record("devtools_ready", document="loopback", dom_marker=True)


def drill(home, sha, version, pages_evidence=None, offline=None, evidence_dir=None, chrome_bin=None):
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
    browser_preflight(env, home, chrome_bin)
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
    stopped = datetime.now(timezone.utc)
    record("stopped", pid=previous.pid, exit_code=previous.returncode, port=port,
           stopped_at=stopped.isoformat())
    if pages_evidence is not None:
        wait_for_pages(pages_evidence, sha, port, stopped)

    # Simulate the manager inside the isolated home. Never inspect a live unit.
    manager = home / ("launchctl" if platform.system() == "Darwin" else "systemctl")
    manager.write_text("""#!/bin/sh
case "$1 $2" in
  "print "*) echo "$2 = {"; printf '\\tprogram = %s\\n\\targuments = {\\n\\t\\t%s\\n\\t\\trun-foreground\\n\\t}\\n}\\n' "$HOME/bin/magi-nerv-web" "$HOME/bin/magi-nerv-web" ;;
  "--user show") echo "Id=nerv.service"; echo "LoadState=loaded"; echo "ExecStart={ path=$HOME/bin/nerv-web ; }" ;;
  *) exit 1 ;;
esac
""")
    manager.chmod(0o700)
    receipt = home / "receipt.json"
    deploy_env = dict(env, PATH=str(home) + os.pathsep + env["PATH"], NERV_RELEASE_ID=run_id, NERV_MILESTONE_ID="out-of-band-deploy",
                      NERV_VERSION=version, NERV_CANDIDATE_SHA=sha, NERV_REPO_DIR=str(repo),
                      NERV_BIN_DIR=str(bins), NERV_SELF_DEPLOY_DIR=str(home / "deploy"),
                      NERV_RECEIPT_PATH=str(receipt), NERV_FORCE_UI_BUILD="1",
                      NERV_HEALTH_URL=f"http://127.0.0.1:{port}/healthz", NERV_HEALTH_TIMEOUT="120",
                      NERV_RESTART_CMD='touch "$HOME/restart"')
    entry = web
    if platform.system() == "Darwin":
        wrapper = bins / "magi-nerv-web"
        wrapper.write_text(f'#!/bin/sh\n[ "$1" = run-foreground ] || exit 1\nexec {shlex.quote(str(web))} \\\n  -addr 127.0.0.1:{port} -disable-delegates\n')
        wrapper.chmod(0o700)
        entry = wrapper
        deploy_env.update(NERV_SERVICE_LABEL="io.nerv.magi-nerv-web",
                          NERV_LAUNCHD_WRAPPER_SHA256=digest(wrapper))
    # Trust only the pair built and health-checked above, before the deployment.
    guard = ["bash", "scripts/nerv-self-deploy.sh"]
    capture = sp.check_output(guard + ["prepare-baseline"], cwd=repo, text=True,
                              env=dict(deploy_env, NERV_INSTALLED_CLI_SHA256=before["nerv"],
                                       NERV_INSTALLED_WEB_SHA256=before["nerv-web"]))
    manifest = capture.strip().split("backup_manifest_sha256=")[-1]
    require(re.fullmatch("[a-f0-9]{64}", manifest), "missing baseline receipt")
    sp.run(guard + ["check-baseline"], cwd=repo, check=True, stdout=sp.DEVNULL,
           env=dict(deploy_env, NERV_BACKUP_MANIFEST_SHA256=manifest))
    record("baseline_verified", backup_manifest_sha256=manifest)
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
            if offline:
                def down():
                    require(previous.poll() is not None, "baseline server running")
                    check_down(port)

                offline.collect(ui / "build/demo", down, run_id, port, stopped.isoformat(), before, binaries)
                record("offline_transport", run_id=run_id, runner=offline.raw["container"],
                       events=offline.raw["transport"], samples=offline.raw["samples"])
            with server(entry, port, home, env) as current:
                require(deploy.wait(timeout=15) == 0, "self-deploy failed")
                result = json.loads(receipt.read_text())
                verify_receipt(result, sha, run_id, version)
                asset = ui / "build/console/console.js"
                require(get(port, "/console.js") == asset.read_bytes(), "embedded console mismatch")
                record("healthy", pid=current.pid, console_sha256=digest(asset))
                healthy = datetime.now(timezone.utc).isoformat()
        finally:
            if deploy.poll() is None:
                os.killpg(deploy.pid, signal.SIGTERM)
                deploy.wait(timeout=10)
            if deploy.returncode:
                for path in (home / "deploy.log", home / "deploy/self-deploy.last.log"):
                    if path.exists():
                        print(path.read_text(errors="replace")[-1800:], file=sys.stderr)
    # Exercise recovery only inside the disposable bin directory.
    check_down(port)
    sp.run(["bash", "scripts/nerv-self-deploy.sh", "check-recovery"], cwd=repo,
           env=dict(deploy_env, NERV_BACKUP_MANIFEST_SHA256=result["backup_manifest_sha256"]),
           check=True, stdout=sp.DEVNULL)
    record("backup_verified", backup_manifest_sha256=result["backup_manifest_sha256"])
    sp.run([sys.executable, "-I", "scripts/self_deploy_guard.py", "restore", binaries[0],
            deploy_env.get("NERV_SERVICE_LABEL", ""), "nerv.service", run_id, sha,
            result["backup_manifest_sha256"]], cwd=repo, env=deploy_env, check=True, stdout=sp.DEVNULL)
    for binary in binaries:
        require(digest(binary) == before[binary.name] and os.access(binary, os.X_OK),
                "restored binary mismatch")
    with server(entry, port, home, env) as restored:
        require(get(port, "/") == marker_content, "restored console mismatch")
        record("backup_restored", pid=restored.pid, hashes=before)
    if offline:
        offline.save(evidence_dir, binaries, healthy, result)
        record("offline_call_verified", run_id=run_id, sha=sha, github_publish=False)
    record("local_drill_passed", run_id=run_id, sha=sha,
           pages_evidence_matched=pages_evidence is not None)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("sha", help="full SHA of a trusted local commit")
    parser.add_argument("version")
    parser.add_argument("--chrome-bin", type=Path, help="absolute path to reviewed Chromium executable")
    parser.add_argument("--tmp-root", type=Path, help="short private parent for the isolated drill")
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--pages-evidence", type=Path,
                        help="wait up to 30 min while stopped for exported job.json and commit.json")
    mode.add_argument("--publication-hashes", action="store_true", help="print candidate hashes only")
    mode.add_argument("--offline-overview", type=Path, help="fresh secure release overview JSON")
    parser.add_argument("--runner-image", help="preloaded trusted image ID (sha256:...)")
    output = parser.add_mutually_exclusive_group()
    output.add_argument("--evidence-dir", type=Path)
    output.add_argument("--replay", type=Path, help="verify existing drill directory without execution")
    args = parser.parse_args()
    if args.pages_evidence is not None and (not args.pages_evidence.is_dir()
                                            or any(args.pages_evidence.iterdir())):
        parser.error("expected an empty evidence directory")
    if not re.fullmatch("[0-9a-f]{40}", args.sha) or not re.fullmatch("v[0-9]+[.][0-9]+[.][0-9]+", args.version):
        parser.error("expected full SHA and vX.Y.Z")
    offline = None
    if args.offline_overview or args.publication_hashes:
        import offline_publish
        if args.publication_hashes:
            print(json.dumps(offline_publish.candidate(args.sha)[0]))
            sys.exit(0)
        if not args.runner_image or not (args.replay or args.evidence_dir and args.evidence_dir.is_dir()):
            parser.error("offline mode requires --runner-image and --evidence-dir or --replay")
        overview = json.loads(args.offline_overview.read_bytes())
        require(overview["release"]["version"] == args.version, "release version mismatch")
        offline = offline_publish.Offline(overview, args.sha, args.runner_image)
        if args.replay:
            print(json.dumps({"deployment_proof": offline.replay(args.replay)}))
            sys.exit(0)
    elif args.runner_image or args.replay or args.evidence_dir:
        parser.error("offline arguments require --offline-overview")
    with tempfile.TemporaryDirectory(prefix="oob-", dir=args.tmp_root) as tmp:
        drill(Path(tmp).resolve(), args.sha, args.version, args.pages_evidence, offline, args.evidence_dir, args.chrome_bin)
