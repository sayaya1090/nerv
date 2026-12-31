#!/bin/sh
# Replay one isolated bundle, preserving the original CI logs.
set -eu
cd "${1:?bundle directory}"
export COUPLING_RELEASES="$PWD"
receipt=$(shasum -a 256 SHA256SUMS)
expected=${2:?expected SHA256SUMS hash required}
candidate=${3:?expected candidate revision required}
test "${receipt%% *}" = "$expected"
# Verify the exact bundle layout before reading any paths from the receipt.
expected_files=$(printf '%s\n' core.test race.test SOURCE
  for prefix in '' analysis/; do
    for version in 1.0.0 1.1.0; do
      printf '%s%s/dist/%s\n' "$prefix" "$version" artifact.bin "$prefix" "$version" manifest.json
    done
  done)
test "$(cut -c67- SHA256SUMS)" = "$expected_files"
shasum -a 256 -c SHA256SUMS
test "$(wc -l < SOURCE)" -eq 1
grep -Eq '^[0-9a-f]{40} [0-9a-f]{64}$' SOURCE
test "$(cut -d ' ' -f 1 SOURCE)" = "$candidate" || {
  echo "candidate revision mismatch" >&2
  exit 1
}
cat SOURCE
failed=0
states="absent coupling_only active updated rollback failure analysis_only disabled removed restarted"
for binary in core.test race.test; do
  echo "Running $binary"
  log=$(mktemp "$PWD/$binary.XXXXXX")
  "./$binary" -test.run '^TestCouplingLifecycle$' -test.timeout 3m -test.v >"$log" 2>&1 || failed=1
  cat "$log"
  if grep -Eq "^[[:space:]]*--- (SKIP|FAIL):" "$log"; then failed=1; fi
  grep -q '^--- PASS: TestCouplingLifecycle ' "$log" || failed=1
  missing=0
  for state in $states; do
    if ! grep -q "PASS core state=$state checks=8$" "$log"; then
      echo "$binary missing core state $state" >&2
      missing=1
      failed=1
    fi
  done
  # Each transition must occur once and in order on the same host.
  observed=$(sed -n 's/.*PASS core state=\([^ ]*\) checks=.*/\1/p' "$log" | paste -sd ' ' -)
  if [ "$missing" = 0 ] && [ "$observed" != "$states" ]; then
    echo "$binary unexpected core state sequence: $observed" >&2
    failed=1
  fi
  test "$(shasum -a 256 SHA256SUMS)" = "$receipt"
  shasum -a 256 -c SHA256SUMS
done
echo "QA exit=$failed"
exit "$failed"
