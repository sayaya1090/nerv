"""Boot a clean web host on loopback without access to plugin files."""
import os
import socket
import subprocess
import sys
import tempfile
import time
import urllib.request
from pathlib import Path

with tempfile.TemporaryDirectory() as state:
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        addr = "127.0.0.1:%d" % sock.getsockname()[1]
    binary = str(Path(sys.argv[1]).resolve())
    with subprocess.Popen([binary, "-addr", addr, "-state", state, "-disable-delegates"],
                          cwd=state, env={"HOME": state, "PATH": os.environ["PATH"]},
                          stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) as host:
        try:
            for _ in range(100):
                if host.poll() is not None:
                    sys.exit("host exited before health check")
                try:
                    with urllib.request.urlopen("http://" + addr + "/healthz", timeout=1) as response:
                        if response.status != 200:
                            sys.exit("host unhealthy")
                    print("PASS uninstalled nerv-web /healthz 200")
                    break
                except OSError:
                    time.sleep(0.1)
            else:
                sys.exit("no health response from uninstalled host")
        finally:
            host.terminate()
            host.wait(timeout=15)
