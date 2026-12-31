"""Independent JSON contract example. The v1 NERV host only loads WASI."""
import json
import sys

limit = 256 * 1024
raw = sys.stdin.buffer.read(limit + 1)
if len(raw) > limit:
    sys.exit(1)
try:
    req = json.loads(raw.decode("utf-8"))
    scope = req["workspace"]
    grants = req["grants"]
    if (type(req["contract_version"]) is not int or req["contract_version"] != 1
            or req["id"] != "ext-demo" or req["version"] != "1.0.0"
            or req["operation"] != "read" or not isinstance(grants, list)
            or "workspace.read" not in grants or not isinstance(scope["id"], str)
            or not scope["id"] or not isinstance(scope["name"], str)):
        sys.exit(1)
    data = {"id": scope["id"], "name": scope["name"]}
    reply = json.dumps({"contract_version": 1, "data": data}).encode()
except (ValueError, KeyError, TypeError, RecursionError):
    sys.exit(1)
if len(reply) > limit:
    sys.exit(1)
sys.stdout.buffer.write(reply)
