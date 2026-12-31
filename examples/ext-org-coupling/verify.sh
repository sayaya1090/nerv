#!/bin/sh
# Run plugin checks independently, or exercise previously built releases together.
set -eu
src=$(CDPATH= cd -- "$(dirname "$0")" && pwd)
case ${1:-} in
  plugin)
    dest=${2:?absolute new project directory required}
    version=${3:?version required}
    sh "$src/build.sh" "$dest" "$version"
    unzip -p "$dest/dist/artifact.bin" "ext-org-coupling@$version/frame.html" > "$dest/frame.html"
    unzip -p "$dest/dist/artifact.bin" "ext-org-coupling@$version/server.wasm" > "$dest/server.wasm"
    log="$dest/browser.log"
    node "$src/browser.cjs" "$dest" >"$log" || { cat "$log" >&2; exit 1; }
    cat "$log"
    grep -Fxq "PASS independent WASI host $version" "$log"
    for width in 360 1440; do
      for lang in ko en; do
        grep -q "^PASS $width $lang " "$log"
      done
    done
    ;;
  integration)
    COUPLING_RELEASES=$(cd "${2:?releases directory required}" && pwd)
    export COUPLING_RELEASES
    cd "$src/../.."
    # Finish both builds before starting any deadline-bound child.
    go test -c -tags coupling_integration -o "$COUPLING_RELEASES/core.test" ./internal/adapter/web
    go test -race -c -tags coupling_integration -o "$COUPLING_RELEASES/race.test" ./internal/adapter/web
    cd "$COUPLING_RELEASES"
    git -C "$src" rev-parse HEAD
    shasum -a 256 core.test race.test 1.0.0/dist/* 1.1.0/dist/* > SHA256SUMS
    cat SHA256SUMS
    failed=0
    for mode in core race; do
      log=lifecycle.log
      if [ "$mode" = race ]; then log=lifecycle-race.log; fi
      echo "Running $mode.test"
      "./$mode.test" -test.run '^TestCouplingLifecycle$' -test.timeout 3m -test.v >"$log" 2>&1 || failed=1
      cat "$log"
      if grep -Eq '^[[:space:]]*--- (SKIP|FAIL):' "$log"; then failed=1; fi
      test "$(grep -c '^--- PASS: TestCouplingLifecycle ' "$log")" -eq 1 || failed=1
      for state in absent active updated rollback failure disabled removed restarted; do
        if [ "$(grep -c "PASS core state=$state checks=8$" "$log")" -ne 1 ]; then
          echo "$mode.test missing or duplicate state $state" >&2
          failed=1
        fi
      done
      shasum -a 256 -c SHA256SUMS
    done
    exit "$failed"
    ;;
  *)
    echo "usage: $0 plugin PROJECT VERSION | integration RELEASES" >&2
    exit 2
    ;;
esac
