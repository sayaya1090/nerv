#!/bin/bash
set -eo pipefail
out=$(mktemp -d "${RUNNER_TEMP}/host.XXXXXX")
trap 'rm -rf "$out"' EXIT
mkdir "$out/src"
git archive HEAD -- . ':!examples/ext-org-coupling' ':!scripts/testdata/org-coupling' | tar -x -C "$out/src"
cd "$out/src"
test ! -e examples/ext-org-coupling
test ! -e scripts/testdata/org-coupling
go build -o "$out/nerv" ./cmd/nerv
go build -o "$out/nerv-web" ./cmd/nerv-web
python3 scripts/check-coupling-absent.py "$out/nerv-web"
go test -race -count=1 -p 1 -parallel 1 -v -run '^(TestCouplingContract|TestCasesListSlimsArchivedCasesAndPreservesDetailView|TestOrgOptimizationHTTP_InboxIntegrationAndRBAC)$' ./internal/adapter/web >"$out/absent.log" 2>&1 || { cat "$out/absent.log"; exit 1; }
cat "$out/absent.log"
for name in TestCouplingContract TestCasesListSlimsArchivedCasesAndPreservesDetailView TestOrgOptimizationHTTP_InboxIntegrationAndRBAC; do
  grep -q "^--- PASS: $name " "$out/absent.log"
done
git -C "$GITHUB_WORKSPACE" archive HEAD scripts/testdata/org-coupling | tar -x
sh scripts/verify-org-coupling.sh "$out/releases"
