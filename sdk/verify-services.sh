#!/bin/sh
# From the repository root. Every phase requires its own positive evidence.
set -eu
mkdir "${1:?new output directory required}"
out=$(cd "$1" && pwd)
export GOWORK=off
git rev-parse HEAD
# The shell may need an unavailable system temp file for a here-document.
python3 -c '
import pathlib, subprocess, sys, shutil
root=pathlib.Path(sys.argv[1])
for raw in subprocess.check_output(["git","ls-files","--cached","--others","--exclude-standard","-z"]).split(b"\0"):
    if not raw or raw.startswith((b".github/", b"sdk/testdata/services/", b"examples/")):
        continue
    src=pathlib.Path(raw.decode())
    if src.is_symlink():
        raise ValueError(src)
    if src.is_file():
        dest=root/src
        dest.parent.mkdir(parents=True,exist_ok=True)
        shutil.copyfile(src,dest)
' "$out/core"
phase(){
    name=$1
    shift
    log="$out/$name.log"
    if ! "$@" >"$log" 2>&1; then cat "$log"; exit 1; fi
    cat "$log"
    test "$(grep -c "^--- PASS: $name " "$log")" -eq 1
    if grep -Eq -- '--- (SKIP|FAIL):' "$log"; then exit 1; fi
}
unset SERVICE_RELEASES
(
    cd "$out/core"
    test ! -e .github
    test ! -e sdk/testdata/services
    go build -trimpath -buildvcs=false -o "$out/nerv-web" ./cmd/nerv-web
    python3 scripts/check-coupling-absent.py "$out/nerv-web" >"$out/health.log"
    grep -Fx 'PASS uninstalled nerv-web /healthz 200' "$out/health.log"
    go test -trimpath -buildvcs=false -c -tags service_integration -o "$out/core.test" ./internal/adapter/web
    shasum -a 256 "$out/core.test" "$out/nerv-web" >"$out/hashes"
    cat "$out/hashes"
    phase TestServiceDeclaration go test -count=1 -run '^TestServiceDeclaration$' -v ./sdk/pluginmanifest
    cd internal/adapter/web
    phase TestServiceSource "$out/core.test" -test.run '^TestServiceSource$' -test.v
    phase TestServiceGraph "$out/core.test" -test.run '^TestServiceGraph$' -test.v
    phase TestServiceAbsent "$out/core.test" -test.run '^TestServiceAbsent$' -test.v
    test "$(grep -c 'PASS service profiles$' "$out/TestServiceGraph.log")" -eq 1
    test "$(grep -c 'PASS common never-installed$' "$out/TestServiceAbsent.log")" -eq 1
)
if [ -z "${NERV_PLUGIN_CLI:-}" ]; then
    export NERV_PLUGIN_CLI="$out/nerv-plugin"
    go build -o "$NERV_PLUGIN_CLI" ./cmd/nerv-plugin
fi
export SERVICE_RELEASES="$out/releases"
mkdir "$SERVICE_RELEASES"
sh sdk/testdata/services/build.sh "$SERVICE_RELEASES"
shasum -a 256 "$SERVICE_RELEASES"/*/dist/artifact.bin "$SERVICE_RELEASES"/*/dist/manifest.json >>"$out/hashes"
cd "$out/core/internal/adapter/web"
phase TestServiceInstalled "$out/core.test" -test.run '^TestServiceInstalled$' -test.v
for phase in installed failure disabled removed restarted; do
    test "$(grep -c "PASS common $phase$" "$out/TestServiceInstalled.log")" -eq 1
done
test "$(grep -c 'PASS signature ' "$out/TestServiceInstalled.log")" -eq 6
for release in ext-sdk@1.0.0 ext-sdk@1.1.0 ext-direct@1.0.0 ext-consumer@1.0.0 ext-writer@1.0.0 ext-reject@1.0.0; do
    test "$(grep -Fc "PASS signature $release " "$out/TestServiceInstalled.log")" -eq 1
done
for marker in "required listener revoked" "subscriber crash isolated" "subscription revoked and restored" \
    "capability.updated and explicit read/command denial" \
    "workspace isolation, disconnect, revocation, invalid requests" \
    "optional missing, required provider retained" \
    "denied, approval_required, single approved write" \
    "upstream error redacted" "stale response denied after rebind"; do
    test "$(grep -Fc "PASS $marker" "$out/TestServiceInstalled.log")" -eq 1
done
test "$(wc -l < "$out/hashes")" -eq 14
shasum -a 256 -c "$out/hashes"
