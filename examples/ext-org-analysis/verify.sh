#!/bin/sh
set -eu
src=$(CDPATH= cd -- "$(dirname "$0")" && pwd)
cli=${NERV_PLUGIN_CLI:-nerv-plugin}
dest=${1:?new absolute project directory}
version=${2:?version required}
"$cli" init "$dest" ext-org-analysis
for f in "$src"/*.go.tmpl; do cp "$f" "$dest/$(basename "$f" .tmpl)"; done
cp "$src/ui.js" "$src/ui.test.cjs" "$dest/"
cd "$dest"
node -e '
const fs=require("node:fs"), m=require("./manifest.json");
m.version=process.argv[1];
m.permissions.push("org.analysis.read");
fs.writeFileSync("manifest.json",JSON.stringify(m))
' "$version"
export GOWORK=off GOTOOLCHAIN=local GOPROXY=off CGO_ENABLED=0 GOFLAGS=
go test -count=1 -v ./... >go.log || { cat go.log; exit 1; }
cat go.log
for name in TestReaderAdviceRequiresEvidence TestImpact TestConfounders TestDiagnosis TestMissing TestResultWireFormat; do
 grep -q "^--- PASS: $name " go.log
done
if grep -q '^--- SKIP:' go.log; then exit 1; fi
node --test --test-reporter=tap ui.test.cjs >ui.log || { cat ui.log; exit 1; }
cat ui.log
grep -Eq '^# pass ([6-9]|[1-9][0-9]+)$' ui.log
for key in skipped cancelled todo; do grep -Fxq "# $key 0" ui.log; done
"$cli" pack "$dest"
"$cli" inspect "$dest/dist"
unzip -p dist/artifact.bin "ext-org-analysis@$version/frame.html" > frame.html
unzip -p dist/artifact.bin "ext-org-analysis@$version/server.wasm" > server.wasm
node "$src/independent.cjs" "$dest" "$version" > wasi.log || { cat wasi.log; exit 1; }
cat wasi.log
grep -Fxq "PASS required fields $version zero=2 rejected=18" wasi.log
grep -Fxq "PASS diagnosis pairs $version rejected=8" wasi.log
grep -Fxq "PASS independent WASI $version" wasi.log
node "$src/browser.cjs" "$dest" > browser.log || { cat browser.log; exit 1; }
cat browser.log
for w in 360 1440; do for lang in ko en; do grep -q "^PASS $w $lang " browser.log; done; done
shasum -a 256 dist/artifact.bin
