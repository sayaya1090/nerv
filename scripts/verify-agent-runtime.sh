#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
export GOWORK=off
out=$(mktemp -d "${TMPDIR:-/tmp}/agent-runtime.XXXXXX")
echo "AgentRuntime verification: $out"
mkdir "$out/host"
cp sdk/agentruntime/*.go "$out/host/"
mkdir "$out/host/bundled"
cp sdk/agentruntime/bundled/README.md "$out/host/bundled/"
(
 cd "$out/host"
 go mod init example.invalid/independent
 go build .
)
for name in codex opencode magi; do
  src="sdk/agentruntime/bundled/$name/runtime.json"
  mkdir "$out/host/bundled/$name"
  cp "$src" "$out/host/bundled/$name/"
  shasum -a 256 "$src"
done
check() {
  log=$1
  shift
  cat "$log"
  if grep -Eq -- '--- (FAIL|SKIP):' "$log"; then exit 1; fi
  for test in "$@"; do
    count=$(grep -Fc -- "--- PASS: $test (" "$log" || :)
    if [ "$count" != 1 ]; then echo "required exactly once: $test" >&2; exit 1; fi
  done
}
(cd "$out/host" && go test -race -count=1 -v .) > "$out/sdk.log" 2>&1 || { cat "$out/sdk.log"; exit 1; }
check "$out/sdk.log" TestRuntimePackage TestRuntimePackage/codex TestRuntimePackage/opencode TestRuntimePackage/magi TestRuntimeStream
go test -race -p 1 -parallel 1 -count=1 -timeout 20m -v -run '^Test(RuntimeSlot|RuntimeSeatsAPI|RuntimeRegistration|RuntimePackageSelection|HarnessStrategyContracts|InjectNativeResumeArgCodexAndOpenCodeFlagOrdering)$' ./internal/adapter/delegate ./internal/adapter/engine ./internal/adapter/web > "$out/host.log" 2>&1 || { cat "$out/host.log"; exit 1; }
check "$out/host.log" TestRuntimeSlot TestRuntimeSlot/codex TestRuntimeSlot/opencode TestRuntimeSlot/magi TestRuntimeRegistration TestRuntimeSeatsAPI TestRuntimePackageSelection TestInjectNativeResumeArgCodexAndOpenCodeFlagOrdering TestHarnessStrategyContracts TestHarnessStrategyContracts/codex TestHarnessStrategyContracts/magi TestHarnessStrategyContracts/opencode TestHarnessStrategyContracts/claude TestHarnessStrategyContracts/agy
states=$(sed -n 's/^.*installed mask=\([0-9][0-9]*\)$/\1/p' "$out/host.log" | paste -sd, -)
if [ "$states" != "0,1,2,4,7,6,0" ]; then
  echo "unexpected runtime selection sequence: $states" >&2
  exit 1
fi
