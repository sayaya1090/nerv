#!/bin/bash
set -eo pipefail
out=$(mktemp -d "${RUNNER_TEMP}/plugin.XXXXXX")
trap 'rm -rf "$out"' EXIT
mkdir "$out/src"
git archive HEAD go.mod go.sum cmd/nerv-plugin sdk examples/ext-org-coupling | tar -x -C "$out/src"
cd "$out/src"
test ! -e internal
export NERV_PLUGIN_CLI="$out/nerv-plugin"
go build -o "$NERV_PLUGIN_CLI" ./cmd/nerv-plugin
sh examples/ext-org-coupling/ci.sh "$out"
