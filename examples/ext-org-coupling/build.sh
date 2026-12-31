#!/bin/sh
# Build a new standalone SDK project. Never overwrite a previous release.
set -eu
src=$(CDPATH= cd -- "$(dirname "$0")" && pwd)
cli=${NERV_PLUGIN_CLI:-nerv-plugin}
dest=${1:?new project directory required}
version=${2:?version required}
"$cli" init "$dest" ext-org-coupling
cp "$src/main.go.tmpl" "$dest/main.go"
cp "$src/main_test.go.tmpl" "$dest/main_test.go"
cp "$src/ui.js" "$src/ui.test.cjs" "$dest/"
node -e '
const fs = require("node:fs");
const [path, version] = process.argv.slice(1);
const manifest = JSON.parse(fs.readFileSync(path));
manifest.version = version;
if (process.env.COUPLING_SOURCE || process.env.COUPLING_KEY_ID) {
  if (!process.env.COUPLING_SOURCE || !process.env.COUPLING_KEY_ID) throw Error("source and key ID required together");
  manifest.source = process.env.COUPLING_SOURCE;
  manifest.key_id = process.env.COUPLING_KEY_ID;
}
manifest.permissions.push("org.coupling.read");
fs.writeFileSync(path, JSON.stringify(manifest));
' "$dest/manifest.json" "$version"
# Check actual execution. A test runner may exit zero with no tests or only skips.
(
  cd "$dest"
  export GOWORK=off GOTOOLCHAIN=local GOPROXY=off CGO_ENABLED=0 GOFLAGS=
  go test -count=1 -v ./... >go-test.log || { cat go-test.log >&2; exit 1; }
  cat go-test.log
  for name in TestEmpty TestAsymmetricCoChange TestOrderAndWitnesses TestInvalidProjection TestDenseProjectionLimit; do
    grep -q "^--- PASS: $name " go-test.log || { echo "missing test: $name" >&2; exit 1; }
  done
  if grep -q "^--- SKIP:" go-test.log; then exit 1; fi
  node --test --test-reporter=tap ui.test.cjs >ui-test.log || { cat ui-test.log >&2; exit 1; }
  cat ui-test.log
  grep -Eq '^# pass ([3-9]|[1-9][0-9]+)$' ui-test.log
  grep -q '^# skipped 0$' ui-test.log
  grep -q '^# todo 0$' ui-test.log
  grep -q '^# cancelled 0$' ui-test.log
)
"$cli" pack "$dest"
"$cli" inspect "$dest/dist"
