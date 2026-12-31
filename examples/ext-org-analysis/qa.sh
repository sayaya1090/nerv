#!/bin/sh
# Replay one isolated bundle, preserving the original CI logs.
set -eu
cd "${1:?bundle directory}"
export COUPLING_RELEASES="$PWD"
receipt=$(shasum -a 256 SHA256SUMS)
expected=${2:-${receipt%% *}}
test "${receipt%% *}" = "$expected"
test "$(wc -l <SHA256SUMS)" -eq 9
shasum -a 256 -c SHA256SUMS
log=$(mktemp "$PWD/lifecycle.XXXXXX")
failed=0
./core.test -test.run '^TestCouplingLifecycle$' -test.timeout 3m -test.v >"$log" 2>&1 || failed=1
cat "$log"
grep -q '^--- PASS: TestCouplingLifecycle ' "$log" || failed=1
for state in absent coupling_only active updated rollback failure analysis_only disabled removed restarted; do
  if ! grep -q "PASS core state=$state checks=8$" "$log"; then
    echo "missing core state $state" >&2
    failed=1
  fi
done
test "$(shasum -a 256 SHA256SUMS)" = "$receipt"
shasum -a 256 -c SHA256SUMS
exit "$failed"
