#!/bin/sh
# Run plugin checks independently, or exercise previously built releases together.
set -eu
src=$(CDPATH= cd -- "$(dirname "$0")" && pwd)
case ${1:-} in
  plugin)
    dest=${2:?absolute new project directory required}
    version=${3:-$(cat "$src/VERSION")}
    sh "$src/build.sh" "$dest" "$version"
    node "$src/signature.cjs" test "$dest/dist" "$version"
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
    # Preserve the original invocation and verify the same artifact bytes.
    root=${2:?releases directory required}
    sh "$src/../../scripts/verify-org-coupling.sh" "$root/host"
    for v in 1.0.0 1.1.0; do
      cmp "$root/$v/dist/artifact.bin" "$root/host/$v/dist/artifact.bin"
    done
    ;;
  *)
    echo "usage: $0 plugin PROJECT VERSION | integration RELEASES" >&2
    exit 2
    ;;
esac
