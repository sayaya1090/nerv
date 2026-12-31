#!/bin/sh
# Run from a copy containing only this directory and a public CLI on PATH.
set -eu
cd "$(dirname "$0")"
out=${1:?absolute output directory}
npm ci --ignore-scripts --no-audit --no-fund
if ! node -e 'process.exit(require("node:fs").existsSync(require("playwright").chromium.executablePath()) ? 0 : 1)'; then
  ./node_modules/.bin/playwright install chromium
fi
current=$(cat VERSION)
for version in 1.0.0 "$current"; do
  sh verify.sh plugin "$out/$version" "$version"
done
