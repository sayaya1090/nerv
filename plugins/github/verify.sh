#!/bin/bash
set -euo pipefail
out=$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/github-check.XXXXXX")
trap 'rm -rf "$out"' EXIT
python3 -c 'import runpy; runpy.run_path("clients/web/ui/demo/ci-smoke.py")["prepare"]()'
TMPDIR="$out" sh scripts/verify-github-plugin.sh
