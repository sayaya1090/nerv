"""Prepare the locked Playwright install and serve the static demo for Chromium."""
import functools
import hashlib
import os
from http.server import SimpleHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
import re
import signal
import subprocess
import sys
import tempfile
import threading

UI = Path(__file__).resolve().parents[1]
TEST = UI / "test"


def prepare():
    digest = hashlib.sha256((TEST / "package-lock.json").read_bytes()).hexdigest()
    stamp = TEST / "node_modules/.nerv-lock.sha256"
    if not stamp.is_file() or stamp.read_text().strip() != digest:
        subprocess.run(["npm", "ci", "--no-audit", "--no-fund", "--prefer-offline"],
                       cwd=TEST, check=True)
        stamp.write_text(digest + "\n")
    probe = ("const {chromium}=require('playwright');"
             "process.exit(require('fs').existsSync(chromium.executablePath()) ? 0 : 1)")
    if subprocess.run(["node", "-e", probe], cwd=TEST).returncode:
        subprocess.run(["npx", "playwright", "install", "chromium"], cwd=TEST, check=True)


def browser_checks():
    # The package isolation matrix separately runs optional-feature-packages.test.cjs.
    files = (TEST / "ci-browser-files.txt").read_text().splitlines()
    if not files or len(files) != len(set(files)):
        sys.exit("Missing or duplicate browser test files")
    chrome = os.getenv("CHROME_BIN") or os.getenv("NERV_CHROME_PATH") or subprocess.check_output(
        ["node", "-p", "require('playwright').chromium.executablePath()"], cwd=TEST, text=True
    ).strip()
    if not Path(chrome).is_file():
        sys.exit("Missing Chromium executable")
    env = dict(os.environ, CHROME_BIN=chrome, NERV_CHROME_PATH=chrome)
    result = subprocess.run(["node", "--test", "--test-timeout=120000", "--test-reporter=tap", *files],
                            cwd=TEST, env=env, stdout=subprocess.PIPE, text=True)
    print(result.stdout, flush=True)
    result.check_returncode()
    lines = result.stdout.splitlines()
    required = ("full-app assembleConsole regression", "CASE-NERV-1336 (Browser)")
    passed = [line for line in lines if line.startswith("ok ")]
    if ("# skipped 0" not in lines or "# todo 0" not in lines or
            any(not any(name in line for line in passed) for name in required)):
        sys.exit("Required post-build browser regression missing or skipped")


def smoke():
    base = os.environ["DEMO_BASE"]
    if not re.fullmatch(r"/[a-zA-Z0-9_-][a-zA-Z0-9._-]*", base):
        sys.exit("DEMO_BASE must be a single path segment, e.g. /nerv-demo")
    demo = UI / "build/demo"
    if not (demo / "index.html").is_file():
        sys.exit("Missing build/demo/index.html. Build the static demo first.")
    prepare()
    if os.environ.get("GITHUB_WORKFLOW") == "ci":
        browser_checks()
    with tempfile.TemporaryDirectory(prefix="nerv-demo-") as site:
        (Path(site) / base[1:]).symlink_to(demo, target_is_directory=True)
        handler = functools.partial(SimpleHTTPRequestHandler, directory=site)
        # The socket is already listening before the browser starts.
        with ThreadingHTTPServer(("127.0.0.1", 0), handler) as server:
            url = f"http://127.0.0.1:{server.server_port}{base}/"
            print(f"Chromium smoke: {url}", flush=True)
            thread = threading.Thread(target=server.serve_forever, args=(0.05,))
            thread.start()
            try:
                subprocess.run(["node", "demo/demo-smoke.cjs", url], cwd=UI, check=True)
            finally:
                server.shutdown()
                thread.join()
    if os.environ.get("GITHUB_WORKFLOW") == "ci":
        package_checks()


def package_checks():
    root = UI.parents[2]
    if os.environ.get("GITHUB_ACTIONS") == "true":
        commit, tree = subprocess.check_output(
            ["git", "rev-parse", "HEAD", "HEAD^{tree}"], cwd=root, text=True
        ).splitlines()
        if commit != os.environ["GITHUB_SHA"]:
            sys.exit("Package QA checkout does not match GITHUB_SHA")
        run = "{GITHUB_SERVER_URL}/{GITHUB_REPOSITORY}/actions/runs/{GITHUB_RUN_ID}/attempts/{GITHUB_RUN_ATTEMPT}".format_map(os.environ)
        print(f"Package QA checkout commit={commit} tree={tree} run={run}", flush=True)
    subprocess.run(["go", "test", "./internal/arch", "-run", "^TestPackageBoundaries$", "-count=1", "-v"],
                   cwd=root, check=True)
    subprocess.run([sys.executable, "scripts/verify-package-isolation.py", "--matrix"], cwd=root, check=True)
    subprocess.run([sys.executable, "scripts/verify-document-package.py"], cwd=root, check=True)
    # UI-only PRs do not schedule the organization host job.
    shell = subprocess.run(["node", "test/plugin-residue-shell.cjs"], cwd=UI,
                           stdout=subprocess.PIPE, text=True, timeout=150)
    print(shell.stdout, flush=True)
    shell.check_returncode()
    expected = [f"PASS {test} {lang}" for lang in ("ko", "en") for test in ("hidden-button", "shell")]
    if [line for line in shell.stdout.splitlines() if line.startswith("PASS ")] != expected:
        sys.exit("Missing plugin residue browser checks")
    print("PASS package QA: boundaries, isolated builds, browser, upgrade and restore, document alone and combined, v1", flush=True)


def cancelled(signum, frame):
    # Unwind the temporary directory and server even on runner cancellation.
    raise SystemExit(128 + signum)


if __name__ == "__main__":
    signal.signal(signal.SIGTERM, cancelled)
    try:
        smoke()
    except subprocess.CalledProcessError as error:
        print(error, file=sys.stderr)
        sys.exit(error.returncode if error.returncode > 0 else 128 - error.returncode)
