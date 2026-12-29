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


def smoke():
    base = os.environ["DEMO_BASE"]
    if not re.fullmatch(r"/[a-zA-Z0-9_-][a-zA-Z0-9._-]*", base):
        sys.exit("DEMO_BASE must be a single path segment, e.g. /nerv-demo")
    demo = UI / "build/demo"
    if not (demo / "index.html").is_file():
        sys.exit("Missing build/demo/index.html. Build the static demo first.")
    prepare()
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
        root = UI.parents[2]
        minimal = subprocess.run([sys.executable, "scripts/verify-package-isolation.py"], cwd=root)
        if (root / "internal/port/packages.go").exists() or (root / "internal/adapter/documentapproval").exists():
            subprocess.run([sys.executable, "scripts/verify-document-package.py"], cwd=root, check=True)
        else:
            print("Pre-contract checkout: #1286 and #1289 unavailable, integrated matrix not run.", flush=True)
        minimal.check_returncode()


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
