"""Build a local unsigned release without a NERV checkout or CLI."""
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import zipfile

root, version = sys.argv[1:]
if not re.fullmatch(r"(?:0|[1-9][0-9]{0,8})(?:[.](?:0|[1-9][0-9]{0,8})){2}", version):
    raise SystemExit("invalid version")
dest = Path(root).resolve() / version / "dist"
dest.mkdir(parents=True)
wasm = dest.parent / "server.wasm"
subprocess.run(["go", "build", "-trimpath", "-buildvcs=false", "-ldflags",
                "-s -w -X main.version=" + version, "-o", wasm, "."],
               cwd=Path(__file__).parent, check=True,
               env=dict(os.environ, GOOS="wasip1", GOARCH="wasm", CGO_ENABLED="0",
                        GOWORK="off", GOPROXY="off", GOTOOLCHAIN="local"))
identity = "ext-github@" + version
raw = wasm.read_bytes()
section = b"\x0bnerv.plugin" + identity.encode()
wasm.write_bytes(raw[:8] + bytes([0, len(section)]) + section + raw[8:])
bundle = dest / "artifact.bin"
src = Path(__file__).parent
js = (src / "bridge.js").read_text() + "\n" + (src / "ui.js").read_text()
if "</script" in js.lower():
    raise ValueError("unsafe script")
frame = ("<!doctype html><!--" + identity + "--><meta charset=utf-8>"
         "<style>:root{color-scheme:light dark}body{margin:0}</style>"
         '<main aria-live="polite"></main><script>"use strict";\n' + js +
         '\n;connectPlugin(window,document.querySelector("main"),'
         '{id:"ext-github",command:false},messages,mount);</script>')
(dest.parent / "frame.html").write_text(frame)
with zipfile.ZipFile(bundle, "x") as z:
    z.writestr(zipfile.ZipInfo(identity + "/server.wasm"), wasm.read_bytes())
    z.writestr(zipfile.ZipInfo(identity + "/frame.html"), frame.encode())
manifest = dict(contract_version=1, sdk_version="1.0.0", kind="external", id="ext-github",
                version=version, source="local", key_id="development",
                artifact_sha256=hashlib.sha256(bundle.read_bytes()).hexdigest(),
                installation="workspace", runtime="wasm", extensions=["api.read","ui.iframe"],
                permissions=["workspace.read","source.configuration.read"], data_version=1)
(dest / "manifest.json").write_text(json.dumps(manifest))
print(identity, manifest["artifact_sha256"])
