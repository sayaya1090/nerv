#!/bin/bash
set -eo pipefail
out=$(mktemp -d "$RUNNER_TEMP/services.XXXXXX")
trap 'rm -rf "$out"' EXIT
sh sdk/verify-services.sh "$out/fixtures"
