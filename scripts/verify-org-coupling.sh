#!/bin/sh
# Host-only regression. No plugin checkout, compiler or publisher key required.
set -eu
cd "$(dirname "$0")/.."
mode=build
if [ "${1:-}" = --qa ]; then
  mode=qa
  shift
fi
out=${1:?supply an absolute directory}
case "$out" in /*) ;; *) exit 2 ;; esac
export COUPLING_RELEASES="$out"

bundle_files() {
  printf '%s\n' core.test regular.test
  for version in 1.0.0 1.1.0; do
    printf "$version/dist/%s\n" artifact.bin manifest.json manifest.sig
  done
}

build_bundle() {
  mkdir "$out"
  node <<'JS'
const fs = require('node:fs'), crypto = require('node:crypto');
const {gunzipSync} = require('node:zlib');
const root = 'scripts/testdata/org-coupling';
const {versions} = require('./' + root + '/releases.json');
for (const version of ['1.0.0', '1.1.0']) {
  const {manifest, signature, sha256} = versions[version];
  const artifact = gunzipSync(fs.readFileSync(root + '/' + version + '.bin.gz'), {maxOutputLength: 16 << 20});
  if (crypto.createHash('sha256').update(artifact).digest('hex') !== sha256 ||
      JSON.parse(manifest).artifact_sha256 !== sha256) throw Error('invalid pin ' + version);
  const dir = process.env.COUPLING_RELEASES + '/' + version + '/dist/';
  fs.mkdirSync(dir, {recursive:true});
  fs.writeFileSync(dir + 'artifact.bin', artifact);
  fs.writeFileSync(dir + 'manifest.json', manifest);
  fs.writeFileSync(dir + 'manifest.sig', Buffer.from(signature, 'base64'));
}
JS
  # Exercise the regular WASI worker and its race-instrumented counterpart.
  # Both runs are mandatory and use identical distributions and deadlines.
  # Keep temporary cgo build paths out of Darwin debug information.
  if [ "$(go env GOOS)" = darwin ]; then
    CGO_CFLAGS="$(go env CGO_CFLAGS) -fdebug-compilation-dir=."
    export CGO_CFLAGS
  fi
  go test -trimpath -buildvcs=false -c -tags coupling_integration -o "$out/regular.test" ./internal/adapter/web
  go test -race -trimpath -buildvcs=false -c -tags coupling_integration -o "$out/core.test" ./internal/adapter/web
  # Keep the receipt portable so QA can verify a copy without rebuilding.
  cd "$out"
  bundle_files | xargs shasum -a 256 > SHA256SUMS
}

check_bundle() {
  printf '%s  SHA256SUMS\n' "$expected" | shasum -a 256 -c -
  # Reject a receipt that omits a binary or a distribution file.
  awk 'length($1) != 64 || $0 !~ /^[0-9a-f]+  [^[:space:]]+$/ { exit 1 }' SHA256SUMS
  files=$(cut -c67- SHA256SUMS)
  if [ "$files" != "$(bundle_files)" ]; then
    echo "unexpected QA bundle file list" >&2
    exit 1
  fi
  shasum -a 256 -c SHA256SUMS
}

if [ "$mode" = qa ]; then
  [ "$#" -eq 2 ] || exit 2
  expected=$2
  case "$expected" in *[!0-9a-f]*) exit 2 ;; esac
  [ "${#expected}" -eq 64 ] || exit 2
  cd "$out"
else
  [ "$#" -eq 1 ] || exit 2
  build_bundle
  receipt=$(shasum -a 256 SHA256SUMS)
  expected=${receipt%% *}
  echo "$receipt"
fi
check_bundle
cat SHA256SUMS
failed=0
states="absent active updated rollback failure disabled removed restarted"
for binary in regular.test core.test; do
  log=regular.log
  if [ "$binary" = core.test ]; then log=lifecycle.log; fi
  if [ "$mode" = qa ]; then log="$binary.qa.log"; fi
  echo "Running $binary"
  "./$binary" -test.run '^TestPinnedCouplingLifecycle$' -test.v -test.timeout 3m >"$log" 2>&1 || failed=1
  cat "$log"
  if grep -Eq '^[[:space:]]*--- (SKIP|FAIL):' "$log"; then failed=1; fi
  grep -q '^--- PASS: TestPinnedCouplingLifecycle ' "$log" || failed=1
  for state in $states; do
    if ! grep -q "PASS core state=$state checks=8$" "$log"; then
      echo "$binary missing core regression $state" >&2
      failed=1
    fi
  done
  observed=$(sed -n 's/.*PASS core state=\([^ ]*\) checks=.*/\1/p' "$log" | paste -sd ' ' -)
  if [ "$observed" != "$states" ]; then
    echo "$binary unexpected core state sequence: $observed" >&2
    failed=1
  fi
  # Scope the pair to the injected fault. Earlier and later reads of two
  # must not satisfy this check if the post-rollback read failed.
  if ! awk '
    /PASS core state=rollback checks=8$/ { active=1; next }
    /PASS core state=failure checks=8$/ { active=0; next }
    active && /analysis plugin=ext-org-coupling / {
      if (++n == 1 && /version=1[.]0[.]0 workspace="one" status=503$/) one=1
      if (n == 2 && /version=1[.]0[.]0 workspace="two" status=200$/) two=1
    }
    END { exit !(n == 2 && one && two && !active) }
  ' "$log"; then
    echo "$binary missing failure isolation one=503 two=200" >&2
    failed=1
  else
    echo "$binary PASS failure isolation one=503 two=200"
  fi
  check_bundle
done
echo "$mode exit=$failed"
exit "$failed"
