"""Build one fixture in a fresh directory, then run the same independent host."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import zipfile

here = Path(__file__).resolve().parent
parser = argparse.ArgumentParser()
parser.add_argument("out", type=Path)
parser.add_argument("--sdk", type=Path, help="path to the optional nerv-plugin binary")
args = parser.parse_args()
root = args.out.resolve()
root.mkdir()
env = dict(os.environ, GOWORK="off", GOPROXY="off", GOTOOLCHAIN="local")
identity = "ext-demo@1.0.0"
section = b"\x0bnerv.plugin" + identity.encode()
marker = bytes([0, len(section)]) + section  # Both lengths fit one LEB128 byte here.
dist = root / "demo" / "dist"
artifact = dist / "artifact.bin"
manifest = dist / "manifest.json"
if args.sdk:
    cli = args.sdk.resolve()
    for op, params in [("init", ["demo", "ext-demo"]), ("validate", ["demo"]),
                       ("test", ["demo"]), ("pack", ["demo"]), ("inspect", ["demo/dist"])]:
        subprocess.run([cli, op, *params], cwd=root, env=env, check=True)
else:
    shutil.copyfile(here / "main.go.tmpl", root / "main.go")
    subprocess.run(["go", "build", "-trimpath", "-o", "raw.wasm", "main.go"],
                   cwd=root, env=dict(env, GOOS="wasip1", GOARCH="wasm"), check=True)
    raw = (root / "raw.wasm").read_bytes()
    dist.mkdir(parents=True)
    with zipfile.ZipFile(artifact, "x", compression=zipfile.ZIP_STORED) as bundle:
        bundle.writestr(zipfile.ZipInfo(identity + "/server.wasm"), raw[:8] + marker + raw[8:])
    manifest.write_text(json.dumps(dict(
        contract_version=1, sdk_version="1.0.0", kind="external", id="ext-demo",
        version="1.0.0", source="local", key_id="development", installation="workspace",
        runtime="wasm", data_version=1, extensions=["api.read"], permissions=["workspace.read"],
        artifact_sha256=hashlib.sha256(artifact.read_bytes()).hexdigest())), encoding="utf-8")

meta = json.loads(manifest.read_bytes())
digest = hashlib.sha256(artifact.read_bytes()).hexdigest()
if digest != meta["artifact_sha256"] or meta["id"] + "@" + meta["version"] != identity:
    raise ValueError("artifact or identity mismatch")
with zipfile.ZipFile(artifact) as bundle:
    wasm = bundle.read(identity + "/server.wasm")
if not wasm[8:].startswith(marker):
    raise ValueError("wrong WASM identity")
guest = root / "server.wasm"
guest.write_bytes(wasm)
print(dist, digest, flush=True)
subprocess.run(["node", here / "host.cjs", guest], cwd=root, check=True)
