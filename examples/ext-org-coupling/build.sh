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
manifest.permissions.push("org.coupling.read");
fs.writeFileSync(path, JSON.stringify(manifest));
' "$dest/manifest.json" "$version"
"$cli" test "$dest"
"$cli" pack "$dest"
"$cli" inspect "$dest/dist"
