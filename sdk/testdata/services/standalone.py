"""Build a single-operation WASI responder using only Python's standard library."""
import hashlib
import json
import sys
import zipfile
from pathlib import Path


def leb(n):
    # All signed i32.const operands in this module are less than 64.
    return bytes([n]) if n < 128 else bytes([128 | (n & 127)]) + leb(n >> 7)


def field(data):
    return leb(len(data)) + data


def section(number, data):
    return bytes([number]) + field(data)


def module(identity, accepted):
    # The only offered operation is pr.read. The guest returns a fixed
    # delegation intent. It cannot select the target, actor or credentials.
    reply = json.dumps({"contract_version": 1, "data": {
        "delegate": "pr.read", "accepted": accepted}}).encode()
    memory = (8).to_bytes(4, "little") + len(reply).to_bytes(4, "little") + reply
    # _start calls fd_write(stdout, iov=0, count=1, nwritten=1024).
    start = bytes.fromhex("00 4101 4100 4101 418008 1000 1a 0b")
    return (b"\0asm\1\0\0\0"
            + section(0, field(b"nerv.plugin") + identity.encode())
            + section(1, bytes.fromhex("02 60 04 7f7f7f7f 01 7f 60 00 00"))
            + section(2, b"\1" + field(b"wasi_snapshot_preview1") + field(b"fd_write") + b"\0\0")
            + section(3, b"\1\1") + section(5, b"\1\0\1")
            + section(7, b"\2" + field(b"memory") + b"\2\0" + field(b"_start") + b"\0\1")
            + section(10, b"\1" + field(start))
            + section(11, b"\1\0\x41\0\x0b" + field(memory)))


root = Path(sys.argv[1])
out = root / "dist"
out.mkdir(parents=True)
spec = json.loads(Path(__file__).with_name("fixtures.json").read_text())
name = sys.argv[2]
if name in ("ext-consumer","ext-writer"):
    spec = dict(version=1, transport="wasi-json", publish=["pr.changed"],
                requires=[dict(name="SourceControl", min=1, max=1, operations=["issue.comment" if name=="ext-writer" else "pr.read"]),
                          dict(name="Notification", min=1, max=1, optional=True,
                               operations=["delivery.read"])])
identity = name + "@1.0.0"
artifact = out / "artifact.bin"
with zipfile.ZipFile(artifact, "w") as bundle:
    entry = zipfile.ZipInfo(identity + "/server.wasm")
    bundle.writestr(entry, module(identity, name != "ext-reject"))
manifest = dict(id=name, source="local", key_id="development", contract_version=1,
                sdk_version="1.0.0", version="1.0.0", data_version=1, runtime="wasm",
                installation="workspace", kind="external", extensions=["api.read"],
                permissions=["workspace.read"], services=spec,
                artifact_sha256=hashlib.sha256(artifact.read_bytes()).hexdigest())
(out / "manifest.json").write_text(json.dumps(manifest))
