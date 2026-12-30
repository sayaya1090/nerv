"""Offline reproduction using only the CLI binary, Go and Node outside the checkout."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parents[1]


def verify(root, browser):
    tool = root / "nerv-plugin"
    subprocess.run(["go", "build", "-trimpath", "-o", tool, "./cmd/nerv-plugin"], cwd=ROOT, check=True)
    env = {key: os.environ[key] for key in ("PATH", "TMPDIR", "SystemRoot") if key in os.environ}
    env.update(HOME=str(root), GOCACHE=str(root / "cache"), GOPATH=str(root / "go"),
               GOWORK="off", GOPROXY="off", GOTOOLCHAIN="local", GOENV="off")

    def run(*args, **kwargs):
        return subprocess.run(args, env=env, cwd=root, check=True, **kwargs)

    run(tool, "init", "example", "ext-demo")
    for op in ("validate", "test", "pack"):
        run(tool, op, "example")
    run(tool, "inspect", "example/dist")
    dist = root / "example/dist"
    artifact = dist / "artifact.bin"
    manifest = json.loads((dist / "manifest.json").read_bytes())
    if hashlib.sha256(artifact.read_bytes()).hexdigest() != manifest["artifact_sha256"]:
        raise RuntimeError("artifact hash mismatch")
    with zipfile.ZipFile(artifact) as archive:
        (root / "server.wasm").write_bytes(archive.read("ext-demo@1.0.0/server.wasm"))
        frame = archive.read("ext-demo@1.0.0/frame.html")
        if b"nerv:init" not in frame or b"ext-demo@1.0.0" not in frame:
            raise RuntimeError("missing frame SDK")
    if browser:
        page = root / "frame.html"
        page.write_bytes(frame)
        subprocess.run(["node", ROOT / "clients/web/ui/test/plugin-sdk-frame.cjs", page], check=True)
    # Only run our freshly scaffolded fixture. Node WASI is not an isolation boundary.
    req = {"contract_version": 1, "id": "ext-demo", "version": "1.0.0", "operation": "read",
           "grants": ["workspace.read"], "workspace": {"id": "qa", "name": "Demo"}}
    result = run("node", "-e", """
const {WASI} = require("node:wasi");
const wasi = new WASI({version:"preview1", args:[], env:{}, preopens:{}});
const mod = new WebAssembly.Module(require("node:fs").readFileSync("server.wasm"));
const code = wasi.start(new WebAssembly.Instance(mod, wasi.getImportObject()));
process.exitCode = code;
""", input=json.dumps(req).encode(), stdout=subprocess.PIPE)
    if json.loads(result.stdout) != {"contract_version": 1, "data": req["workspace"]}:
        raise RuntimeError("unexpected WASI projection")
    print("PASS standalone WASI", result.stdout.decode())


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--browser", action="store_true")
    args = parser.parse_args()
    with tempfile.TemporaryDirectory() as directory:
        verify(Path(directory), args.browser)
