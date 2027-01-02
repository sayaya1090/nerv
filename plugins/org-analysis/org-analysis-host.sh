#!/bin/bash
set -eo pipefail
python3 -c 'import runpy; runpy.run_path("clients/web/ui/demo/ci-smoke.py")["prepare"]()'
out=$(mktemp -d "${RUNNER_TEMP}/org-coupling.XXXXXX")
trap 'rm -rf "$out"' EXIT
export NERV_PLUGIN_CLI="$out/nerv-plugin"
go build -o "$NERV_PLUGIN_CLI" ./cmd/nerv-plugin
script=examples/ext-org-coupling/verify.sh
for version in 1.0.0 1.1.0; do
  sh "$script" plugin "$out/$version" "$version"
done
sh "$script" integration "$out"
