#!/bin/sh
set -eu
src=$(cd "$(dirname "$0")" && pwd)
out=$1
cli=${NERV_PLUGIN_CLI:?}
for version in 1.0.0 1.1.0; do
  d="$out/$version"
  "$cli" init "$d" ext-sdk
  cp "$src/provider.go.tmpl" "$d/main.go"
  python3 -c '
import json,sys
path,version,spec = sys.argv[1:]
with open(path) as f:
    m=json.load(f)
with open(spec) as f:
    m.update(ui_mode="none",extensions=["api.read"],version=version,services=json.load(f))
m["services"]["provides"][0]["operations"].extend(["issue.comment","ci.read","issue.read","repository.read"])
with open(path,"w") as f:
    json.dump(m,f)
' "$d/manifest.json" "$version" "$src/fixtures.json"
  "$cli" pack "$d"
  "$cli" inspect "$d/dist"
  node "$src/host.cjs" "$d" >"$d/host.log"
  grep -Fx "PASS independent ext-sdk $version" "$d/host.log"
done
for id in ext-direct ext-consumer ext-writer ext-reject; do
  python3 "$src/standalone.py" "$out/$id" "$id"
  "$cli" inspect "$out/$id/dist"
done
node "$src/host.cjs" "$out/ext-direct" >"$out/ext-direct/host.log"
grep -Fx 'PASS independent ext-direct 1.0.0' "$out/ext-direct/host.log"
