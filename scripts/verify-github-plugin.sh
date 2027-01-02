#!/bin/sh
# Run from the repository root. Keep output outside the source snapshot.
set -eu
export GOWORK=off
unset GITHUB_PLUGIN_PHASE
out=$(mktemp -d "${TMPDIR:-/tmp}/github-plugin.XXXXXX")
out=$(cd "$out" && pwd)
echo "$out"
git rev-parse HEAD
python3 -c '
import pathlib, shutil, subprocess, sys
for raw in subprocess.check_output(["git","ls-files","--cached","--others","--exclude-standard","-z"]).split(b"\0"):
    if not raw or raw.startswith((b"plugins/github/", b"internal/adapter/connector/github")):
        continue
    src=pathlib.Path(raw.decode())
    # Exclude workflow metadata from build copies, including nested paths.
    if any(part.strip().lower() == ".github" for part in src.parts):
        continue
    if src.is_symlink():
        raise ValueError(src)
    if src.is_file():
        dest=pathlib.Path(sys.argv[1])/src
        dest.parent.mkdir(parents=True,exist_ok=True)
        shutil.copyfile(src,dest)
' "$out/core"
export GITHUB_PLUGIN_RELEASES="$out/releases"
host(){
  (cd "$out/core/internal/adapter/web" && "$out/core.test" -test.v -test.run '^TestGitHubPluginLifecycle$') >"$out/$1.log" 2>&1 || { cat "$out/$1.log"; exit 1; }
  cat "$out/$1.log"
  grep -q '^--- PASS: TestGitHubPluginLifecycle ' "$out/$1.log"
  if grep -Eq -- '--- (FAIL|SKIP):' "$out/$1.log"; then exit 1; fi
}
(
 cd "$out/core"
 test ! -e .github
 test ! -e plugins/github
 test -z "$(find internal/adapter/connector -name 'github*.go' -print)"
 go build -o "$out/nerv-web" ./cmd/nerv-web
 python3 scripts/check-coupling-absent.py "$out/nerv-web" > "$out/health.log"
 grep -Fx 'PASS uninstalled nerv-web /healthz 200' "$out/health.log"
 go test -c -tags github_integration -o "$out/core.test" ./internal/adapter/web
 # Compile all packages separately from the tests actually run before install.
 go test -count=1 -p 2 -run '^$' ./... > "$out/compile.log" 2>&1 || { cat "$out/compile.log"; exit 1; }
 cat "$out/compile.log"
 grep -q '^ok[[:space:]].*/internal/adapter/connector[[:space:]]' "$out/compile.log"
 go test -race -count=1 -p 1 -parallel 1 -v ./internal/adapter/connector > "$out/isolated.log" 2>&1 || { cat "$out/isolated.log"; exit 1; }
 cases='WebhookLeaseCapacity|WebhookLeaseOwnership|SourceConfigurationScope|BackMergeRequiresCIForExactHead|BackMergeActions|CustomBackMergeAfterRestart|ProjectBackMergePolicy|BackMergeShortPollAndWake|BackMergeWebhookRedelivery'
 go test -race -count=1 -p 1 -parallel 1 -v -run "^Test($cases|.*BackMerge.*)$" \
   ./internal/app >> "$out/isolated.log" 2>&1 || { cat "$out/isolated.log"; exit 1; }
 go test -race -count=1 -p 1 -parallel 1 -v -run '^TestWebhookLeaseUnavailable$' \
   ./internal/adapter/web >> "$out/isolated.log" 2>&1 || { cat "$out/isolated.log"; exit 1; }
 cat "$out/isolated.log"
 grep -q '^--- PASS: TestWebhookLeaseUnavailable ' "$out/isolated.log"
 for name in $(echo "$cases" | tr '|' ' ') GitLabConnectorCreateMergeRequestAndReuse GitLabConnector_OpsAndMergeAndBranchDelete \
   GitLabConnector_FetchRunFailureLogExtractsRedactsAndCaches ConfluenceConnector_SearchPagesCQLAndSameOriginURL \
   PrometheusConnector_QueryInstantAndRangeBoundedAndSafe ConnectorTargetAndSecretGuards JiraGitLabAlertmanagerAndSlack \
   GitLabPaginationAndPrometheusConfig GitLabIssueCommentSyncAndWebhooks; do
   grep -q "^--- PASS: Test$name " "$out/isolated.log"
 done
 for name in ReleaseArtifactsBoundToProviderAttempt StageDispatchReturnsQueryableRun; do
   grep -q "^[[:space:]]*--- PASS: Test$name/gitlab " "$out/isolated.log"
 done
 if grep -Eq -- '--- (FAIL|SKIP):' "$out/isolated.log"; then exit 1; fi
)
shasum -a 256 "$out/core.test" "$out/nerv-web" > "$out/hashes"
export GITHUB_PLUGIN_ISOLATED=1
(export GITHUB_PLUGIN_PHASE=absent; host absent)
grep -q 'PASS missing native settings unchanged and webhooks rejected$' "$out/absent.log"
grep -q 'PASS common absent' "$out/absent.log"
grep -q 'PASS GitLab signed issue and replay absent$' "$out/absent.log"
grep -q 'PASS auth, open and command denied absent$' "$out/absent.log"
grep -q 'PASS native provider absent, GitLab operational absent' "$out/absent.log"
cmp sdk/plugin/ui.js plugins/github/bridge.js
export NODE_PATH="$PWD/clients/web/ui/test/node_modules:${NODE_PATH:-}"
mkdir "$out/plugin"
for src in plugins/github/*.go plugins/github/go.mod plugins/github/*.js plugins/github/*.cjs plugins/github/build.py; do
 test -f "$src" && test ! -L "$src" || exit 1
 cp "$src" "$out/plugin/"
done
(
 cd "$out/plugin"
 export GOPROXY=off GOTOOLCHAIN=local
 go test -race -count=1 -v ./... > "$out/plugin.log" 2>&1 || { cat "$out/plugin.log"; exit 1; }
 cat "$out/plugin.log"
 grep -q '^--- PASS: TestScope ' "$out/plugin.log"
 grep -q '^--- PASS: TestConfigurationBounds ' "$out/plugin.log"
 if grep -Eq -- '--- (FAIL|SKIP):' "$out/plugin.log"; then exit 1; fi
 node --test --test-reporter=tap ui.test.cjs > "$out/ui.log" || { cat "$out/ui.log"; exit 1; }
 cat "$out/ui.log"
 grep -Eq '^# pass ([6-9]|[1-9][0-9]+)$' "$out/ui.log"
 grep -q '^ok [0-9]* - configured repositories distinguish' "$out/ui.log"
 grep -Fxq '# cancelled 0' "$out/ui.log"
 grep -Fxq '# skipped 0' "$out/ui.log"
 grep -Fxq '# todo 0' "$out/ui.log"
 for v in 1.0.0 1.1.0; do
  python3 build.py "$GITHUB_PLUGIN_RELEASES" "$v"
  # Run the exact archive entries, never a loose build intermediate.
  dist="$GITHUB_PLUGIN_RELEASES/$v/dist"
  for name in server.wasm frame.html; do
   unzip -p "$dist/artifact.bin" "ext-github@$v/$name" > "$out/$v-$name"
   cmp "$GITHUB_PLUGIN_RELEASES/$v/$name" "$out/$v-$name"
  done
  node browser.cjs "$out/$v-frame.html" "$out/$v-server.wasm" "$v" > "$out/browser-$v.log"
  cat "$out/browser-$v.log"
  for width in 360 1440; do
   for lang in ko en; do grep -q "^PASS $width $lang " "$out/browser-$v.log"; done
  done
  node host.cjs "$out/$v-server.wasm" "$v" > "$out/$v.log"
  cat "$out/$v.log"
  for op in repository.read issue.read pr.read ci.read configuration.bounds; do grep -Fxq "PASS independent $v $op" "$out/$v.log"; done
 done
)
shasum -a 256 "$GITHUB_PLUGIN_RELEASES"/*/dist/* >> "$out/hashes"
cat "$out/hashes"
export GITHUB_PLUGIN_SHELL=1
host installed
for lang in ko en; do
 for width in 390 1440; do
  grep -q "PASS host 403 $lang $width configured, stale, revoked, detached, focus, notice, navigation" "$out/installed.log"
 done
done
grep -q "PASS scoped configuration removed" "$out/installed.log"
grep -q 'PASS independent workspace versions$' "$out/installed.log"
grep -q 'PASS in-flight approval revoked and restored$' "$out/installed.log"
grep -q 'PASS changed projection denied and restored$' "$out/installed.log"
grep -q 'PASS second workspace survives disable and removal$' "$out/installed.log"
test "$(grep -c 'PASS scoped read-only frame 1.0.0$' "$out/installed.log")" -eq 3
grep -q 'PASS scoped read-only frame 1.1.0$' "$out/installed.log"
for state in absent installed updated rollback failure disabled removed restarted; do
 grep -q "PASS GitLab signed issue and replay $state$" "$out/installed.log"
 grep -q "PASS auth, open and command denied $state$" "$out/installed.log"
 grep -q "PASS common $state$" "$out/installed.log"
 grep -q "PASS native provider absent, GitLab operational $state$" "$out/installed.log"
done
test "$(wc -l < "$out/hashes")" -eq 6
shasum -a 256 -c "$out/hashes"

# These use the native connector and loopback servers, outside the isolated core.
unset GITHUB_PLUGIN_ISOLATED GITHUB_PLUGIN_RELEASES GITHUB_PLUGIN_SHELL
tests='GitHubBackMergeWake|WebhookCaseTriggerHTTP_AutoInvestigateAndRouting|WebSettingsToggleGitHubConnectorWriteAndAutoPR|WebhookLeaseCapacity|WebhookLeaseOwnership|SourceConfigurationPin|SourceConfigurationScope|SignedActionRedelivery|SignedWebhookRedelivery|GitHubConcurrentPRRedelivery|GitHubSequentialPRRedelivery|BackMergeWebhookRedelivery|GitHubConnectorCreatePullRequestAndReuse|GitHubBudgetLostPOST|ReviewRound4_WebhookRetryAfterLedgerFailureAndReopenedIssueBlocksRelease'
tests="$tests|FindPRConnectorAndDeliverCasePR|ReleasePRGateInspectBlockMergeAndUpdateCandidateSHA|MergeReleasePRs_BlocksOnHeadSHADriftAndMergesAfterRepin"
tests="$tests|WebhookLeaseUnavailable|GitHubPRConfirmation|GitHubPRChangeContract|ReleasePRChange"
go test -race -count=1 -p 1 -parallel 1 -v ./internal/adapter/connector > "$out/replay.log" 2>&1 || { cat "$out/replay.log"; exit 1; }
go test -race -count=1 -p 1 -parallel 1 -v -run "^Test($tests)$" \
 ./sdk/pluginmanifest ./internal/app ./internal/adapter/web >> "$out/replay.log" 2>&1 || { cat "$out/replay.log"; exit 1; }
cat "$out/replay.log"
for scenario in 1 26; do
 grep -q "^[[:space:]]*--- PASS: TestReleasePRChange/$scenario " "$out/replay.log"
done
for scenario in pull_request workflow_run check_run check_suite status; do
 grep -q "^[[:space:]]*--- PASS: TestGitHubPRChangeContract/$scenario " "$out/replay.log"
done
for scenario in run custom review synchronize merged closed-unmerged pending wrong-path wrong-event malformed; do
 grep -q "^[[:space:]]*--- PASS: TestGitHubBackMergeWake/$scenario " "$out/replay.log"
done
for name in $(echo "$tests" | tr '|' ' ') GitHubAndJiraConnectorsTaintWebhookHMACSSRFAndNoWriteDown \
 GitHubPaginationFetchesAllPagesAndBlocksCrossOriginLinkSSRF GitHubIssueCommentSyncAndWebhooks \
 GitHubPushGovernanceStatus_ClosesIssueEvenWhenCommentFails GitHubReleaseCloseReadback \
 GitHubDispatchUsesImmutableCandidateTagWhenBranchAdvances GitHubFetchReleaseArtifact \
 BackMergeActorPolicy \
 BackMergeAlternateDispatch \
 BackMergeJobDiagnosis \
 BackMergeNervCIRead \
 BackMergePolicyPreflight \
 BackMergeReadOnly \
 BackMergeRunBinding \
 BackMergeStaticPRJob \
 CustomBackMergeRunBinding \
 FailureExcerptKeepsGoFailureBeforeCleanup \
 GitHubBudgetPOST \
 GitHubBudgetRecovery \
 GitHubBudgetScopeAndLiveHead \
 GitHubConnectorDeleteBranchOnlyAllowsNervPrefixAndIsIdempotent \
 GitHubConnectorOperationsFullSuite \
 GitHubConnector_ETag304ReusesCachedBodyAndNextLink \
 GitHubConnector_FetchOpenItemsWithSkipSkipsCommentAPIAndPersistsCursor \
 GitHubConnector_FetchRunFailureLogExtractsRedactsCachesAndCaps \
 GitHubConnector_FetchRunFailureLogFallsBackToSummaryWhenLogDownloadFails \
 GitHubConnector_IncrementalSinceAndETag304SkipsCommentFetches \
 GitHubConnector_RateLimitBackoffBlocksFollowupGETs \
 GitHubConnector_RetryAfter429Backoff \
 GitHubDependencies \
 ReadReleaseTag \
 ReleaseRangeMarker; do
 grep -q "^--- PASS: Test$name " "$out/replay.log"
done
for name in ReleaseArtifactsBoundToProviderAttempt StageDispatchReturnsQueryableRun; do
 for provider in github gitlab; do
  grep -q "^[[:space:]]*--- PASS: Test$name/$provider " "$out/replay.log"
 done
done
for scenario in null partial paginated oversized multiple wrong-base fork missing-repo wrong-target closed merged trailing; do
 grep -q "^[[:space:]]*--- PASS: TestGitHubPRConfirmation/$scenario " "$out/replay.log"
done
for scenario in visible delayed lost-visible lost-delayed; do
 grep -q "^[[:space:]]*--- PASS: TestGitHubConcurrentPRRedelivery/$scenario " "$out/replay.log"
done
for scenario in created lost malformed timeout server-error unprocessable canceled; do
 grep -q "^[[:space:]]*--- PASS: TestGitHubSequentialPRRedelivery/$scenario " "$out/replay.log"
done
if grep -Eq -- '--- (FAIL|SKIP):' "$out/replay.log"; then exit 1; fi
