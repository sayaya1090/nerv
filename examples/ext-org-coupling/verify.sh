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
  source)
    cd "$src/../.."
    # Include local changes, including new files not yet staged by the harness.
    python3 -c '
import hashlib
import pathlib
import subprocess

def git(*args):
    return subprocess.check_output(["git", *args])

revision = git("rev-parse", "--verify", "HEAD").decode().strip()
paths = git("ls-files", "-z", "--cached", "--others", "--exclude-standard", "--",
            "go.mod", "go.sum", "internal", "sdk", "cmd/nerv-plugin",
            "examples/ext-org-analysis", "examples/ext-org-coupling")
digest = hashlib.sha256()
for name in sorted(set(paths.split(b"\0")) - {b""}):
    path = pathlib.Path(name.decode())
    if path.is_symlink():
        raise SystemExit("unexpected symlink in source inputs")
    if path.is_file():
        digest.update(name + b"\0" + hashlib.sha256(path.read_bytes()).digest())
print(revision, digest.hexdigest())
'
    ;;
  integration)
    COUPLING_RELEASES=$(cd "${2:?releases directory required}" && pwd)
    export COUPLING_RELEASES
    sh "$src/verify.sh" source > "$COUPLING_RELEASES/SOURCE"
    # Integration needs both providers. Standalone plugin checks above stay independent.
    mkdir "$COUPLING_RELEASES/analysis"
    for v in 1.0.0 1.1.0; do
      sh "$src/../ext-org-analysis/verify.sh" "$COUPLING_RELEASES/analysis/$v" "$v"
    done
    cd "$src/../.."
    # Darwin cgo can record the random go-build directory in debug info
    # even with -trimpath. Keep debug info and normalize its working directory.
    if [ "$(go env GOOS)" = darwin ]; then
      CGO_CFLAGS="$(go env CGO_CFLAGS) -fdebug-compilation-dir=."
      export CGO_CFLAGS
    fi
    go test -trimpath -buildvcs=false -c -tags coupling_integration -o "$COUPLING_RELEASES/core.test" ./internal/adapter/web
    go test -race -trimpath -buildvcs=false -c -tags coupling_integration -o "$COUPLING_RELEASES/race.test" ./internal/adapter/web
    actual=$(sh "$src/verify.sh" source)
    test "$actual" = "$(cat "$COUPLING_RELEASES/SOURCE")"
    cd "$COUPLING_RELEASES"
    cat SOURCE
    shasum -a 256 core.test race.test SOURCE 1.*/dist/* analysis/1.*/dist/* > SHA256SUMS
    receipt=$(shasum -a 256 SHA256SUMS)
    echo "$receipt"
    cat SHA256SUMS
    sh "$src/../ext-org-analysis/qa.sh" "$COUPLING_RELEASES" "${receipt%% *}" "${actual%% *}"
    cd "$src/../.."
    python3 "$src/verify-residue.py"
    ;;
  *)
    echo "usage: $0 plugin PROJECT VERSION | integration RELEASES | source" >&2
    exit 2
    ;;
esac
