#!/bin/bash
set -eo pipefail
printf 'runner=%s revision=%s\n' "$RUNNER_NAME" "$(git rev-parse HEAD)"
go version
test "$(uname -s)" = Darwin
# The web gateway test only exercises Seatbelt when this tool is on PATH.
command -v sandbox-exec
log=$(mktemp "$RUNNER_TEMP/seatbelt.XXXXXX")
trap 'rm -f "$log"' EXIT
go test -race -p 1 -parallel 1 -count=1 -timeout 20m -v -run '^(TestDarwinShortTempSeatbelt|TestReviewRound11_LiveStreamOutputClosedCaseCASExternalSandboxVerifierHistoryAndSubpathGateway)$' ./internal/adapter/delegate ./internal/adapter/web | tee "$log"
for test in TestDarwinShortTempSeatbelt TestReviewRound11_LiveStreamOutputClosedCaseCASExternalSandboxVerifierHistoryAndSubpathGateway; do
  grep -q "^--- PASS: $test " "$log"
done
