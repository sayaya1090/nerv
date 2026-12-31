#!/bin/sh
# Run plugin checks independently, or exercise previously built releases together.
set -eu
cd "$(dirname "$0")/../.."
src=examples/ext-org-coupling
case ${1:-} in
  plugin)
    dest=${2:?absolute new project directory required}
    version=${3:?version required}
    sh "$src/build.sh" "$dest" "$version"
    unzip -p "$dest/dist/artifact.bin" "ext-org-coupling@$version/frame.html" > "$dest/frame.html"
    node "$src/browser.cjs" "$dest/frame.html"
    ;;
  integration)
    COUPLING_RELEASES=$(cd "${2:?releases directory required}" && pwd)
    export COUPLING_RELEASES
    go test -c -tags coupling_integration -o "$COUPLING_RELEASES/core.test" ./internal/adapter/web
    cd internal/adapter/web
    log="$COUPLING_RELEASES/lifecycle.log"
    if ! "$COUPLING_RELEASES/core.test" -test.run '^TestCouplingLifecycle$' -test.v >"$log" 2>&1; then
      cat "$log" >&2
      exit 1
    fi
    cat "$log"
    # Go also exits successfully for a missing or skipped test.
    grep -q '^--- PASS: TestCouplingLifecycle ' "$log"
    ;;
  *)
    echo "usage: $0 plugin PROJECT VERSION | integration RELEASES" >&2
    exit 2
    ;;
esac
