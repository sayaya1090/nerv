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
    # Integration needs both providers. Standalone plugin checks above stay independent.
    mkdir "$COUPLING_RELEASES/analysis"
    for v in 1.0.0 1.1.0; do
      sh "$src/../ext-org-analysis/verify.sh" "$COUPLING_RELEASES/analysis/$v" "$v"
    done
    cd "$src/../.."
    go test -trimpath -buildvcs=false -c -tags coupling_integration -o "$COUPLING_RELEASES/core.test" ./internal/adapter/web
    cd "$COUPLING_RELEASES"
    shasum -a 256 core.test 1.*/dist/* analysis/1.*/dist/* > SHA256SUMS
    shasum -a 256 SHA256SUMS
    cat SHA256SUMS
    sh "$src/../ext-org-analysis/qa.sh" "$COUPLING_RELEASES"
    ;;
  *)
    echo "usage: $0 plugin PROJECT VERSION | integration RELEASES" >&2
    exit 2
    ;;
esac
