'use strict';

// Consolidated static source/CSS/i18n regression guards for /releases UI.
// Replaces fragmented single-case static files:
//   - release-auto-merge.test.cjs
//   - release-branch-ui.test.cjs
//   - release-copy-controls.test.cjs
//   - release-decisions-decoupled.test.cjs
//   - release-pipeline-mobile-vertical.test.cjs
//   - release-pipeline-multi-active.test.cjs
//   - release-predecessor-propagation.test.cjs
// (Full KO/EN key-set equality is enforced centrally by i18n-integrity.test.cjs.)

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { readAllConsoleCss } = require("./read-all-css.cjs");
const { readModuleJava } = require('./_java_module_reader.cjs');

const uiRoot = path.resolve(__dirname, '..');
const read = (rel) => fs.readFileSync(path.join(uiRoot, rel), 'utf8');
const readJson = (rel) => JSON.parse(read(rel));

test('CASE-NERV-426: /releases/new exposes #new-rel-auto-merge (default ON) and planRelease toast shows auto_merge_result summary', () => {
  const formJava = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePlanForm.java');
  const routingJs = read('shell-ui/src/main/webapp/js/09-manager-actions.js');

  assert.match(formJava, /new-rel-auto-merge/, 'ReleasePlanForm.java should render #new-rel-auto-merge checkbox');
  assert.match(formJava, /auto_merge_prs/, 'ReleasePlanForm.java should send auto_merge_prs in POST /api/releases body');
  assert.match(routingJs, /auto_merge_result/, '09-manager-actions.js planRelease doneNotice should display auto_merge_result summary');

  const ko = readJson('releases-ui/src/main/i18n/language.ko.json');
  const en = readJson('releases-ui/src/main/i18n/language.en.json');
  assert.ok(ko['releases.plan.autoMergePRs'], 'KO i18n missing releases.plan.autoMergePRs');
  assert.ok(en['releases.plan.autoMergePRs'], 'EN i18n missing releases.plan.autoMergePRs');
});

test('CASE-NERV-455 / CASE-NERV-1126: planRelease starts immediate non-blocking progress regardless of auto-merge, deduplicates in-flight plans, and reconciles lost responses', () => {
  const routingJs = read('shell-ui/src/main/webapp/js/09-manager-actions.js');
  const bgOpsJs = read('shell-ui/src/main/webapp/js/08-confirm-and-toast.js');
  const indexHtml = read('shell-ui/src/main/webapp/index.html');
  assert.match(indexHtml, /id="release-plan-progress-banner"/, 'index.html should mount #release-plan-progress-banner');
  assert.match(bgOpsJs, /function renderReleasePlanProgressBanner\(/, '08-confirm-and-toast.js should render #release-plan-progress-banner');
  assert.match(routingJs, /const inFlightReleasePlans = new Map\(\)/, '09-manager-actions.js should deduplicate in-flight release plans');
  assert.match(routingJs, /async function verifyReleasePlanPersisted\(/, '09-manager-actions.js should re-query /api/releases on delayed/lost responses');
  assert.match(routingJs, /startBackgroundOp\(bgOpKey,/, 'planRelease should start unified non-blocking background op immediately');
  assert.match(routingJs, /kind:\s*showMergeProgress \? "merge_release_prs" : "plan_release"/, 'planRelease should subscribe to merge_release_prs operation.progress when auto-merge is active');
  const planReleaseBody = routingJs.match(/function planRelease\(releaseJson, done\) \{[\s\S]*?\n  \}/);
  assert.ok(planReleaseBody, 'planRelease function must exist');
  assert.doesNotMatch(planReleaseBody[0], /submitting\s*=\s*true/, 'planRelease must not lock global submitting');
  assert.doesNotMatch(planReleaseBody[0], /openProgressOnlyConfirm\(/, 'planRelease must stay non-blocking without modal dialog');

  const shellKo = readJson('shell-ui/src/main/i18n/language.ko.json');
  const shellEn = readJson('shell-ui/src/main/i18n/language.en.json');
  for (const k of ['shell.progress.plan_merge_title', 'shell.progress.plan_title', 'shell.progress.plan_saving', 'shell.progress.plan_phase_save', 'shell.progress.plan_phase_merge', 'shell.progress.plan_verifying', 'shell.progress.plan_recovered', 'shell.progress.plan_to_background', 'shell.progress.plan_bg_hint']) {
    assert.ok(shellKo[k], `KO shell-ui i18n missing ${k}`);
    assert.ok(shellEn[k], `EN shell-ui i18n missing ${k}`);
  }
  // CASE-NERV-1457: mobile release progress dialog (<= 720px)
  const drawerCss = read('shell-ui/src/main/webapp/css/18-domain-hubs-and-drawers.css');
  assert.match(indexHtml, /id="release-plan-progress-dialog"[^>]*role="dialog"[^>]*aria-modal="true"/, 'index.html should mount #release-plan-progress-dialog');
  assert.match(bgOpsJs, /function isMobileReleaseDialogViewport\(/, '08-confirm-and-toast.js should gate mobile dialog by <= 720px');
  assert.match(bgOpsJs, /function renderReleasePlanProgressDialog\(/, '08-confirm-and-toast.js should render #release-plan-progress-dialog');
  assert.match(bgOpsJs, /function moveReleasePlanDialogToBackground\(/, '08-confirm-and-toast.js should allow switching mobile dialog to background');
  assert.match(drawerCss, /\.release-plan-progress-dialog\s*\{/, '18-domain-hubs-and-drawers.css should style .release-plan-progress-dialog');
});

test('CASE-NERV-625: ReleasePlanForm wires #new-rel-branch with auto-sync to version and sends release_branch/base_branch', () => {
  const formJava = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePlanForm.java');
  assert.match(formJava, /static String defaultReleaseBranchFor\(String version\)/);
  assert.match(formJava, /"new-rel-branch"/);
  assert.match(formJava, /host\.draftRelBranch\$/);
  assert.match(formJava, /host\.draftRelBranchManual/);
  assert.match(formJava, /host\.draftRelVersion\$\.subscribe/);
  assert.match(formJava, /body\.put\("release_branch"/);
  assert.match(formJava, /body\.put\("base_branch"/);
  assert.match(formJava, /patch\.put\("release_branch"/);
  assert.match(formJava, /patch\.put\("base_branch"/);
});

test('CASE-NERV-625: ReleaseDetailCard displays dedicated release_branch chip or direct base branch badge with symmetric i18n', () => {
  const cardJava = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseDetailCard.java');
  assert.match(cardJava, /str\(r, "release_branch"\)/);
  assert.match(cardJava, /str\(r, "base_branch"\)/);
  assert.match(cardJava, /rel-branch-copy/);
  assert.match(cardJava, /rel-branch-direct/);
  assert.match(cardJava, /releases\.directBranch/);

  const ko = readJson('releases-ui/src/main/i18n/language.ko.json');
  const en = readJson('releases-ui/src/main/i18n/language.en.json');
  for (const key of ['releases.plan.releaseBranch', 'releases.copyReleaseBranchTip', 'releases.directBranch']) {
    assert.ok(ko[key], `missing KO i18n key: ${key}`);
    assert.ok(en[key], `missing EN i18n key: ${key}`);
  }
});

test('CASE-NERV-398: /releases provides one-click copy buttons for candidate SHA and target branch/tag with execCommand fallback', () => {
  const relJava = readModuleJava(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/Releases.java');
  assert.match(relJava, /appendCopyChip\([\s\S]*?"rel-branch-copy"/, 'Releases.java must render .rel-branch-copy chip');
  assert.match(relJava, /appendCopyChip\([\s\S]*?"rel-sha-copy"/, 'Releases.java must render .rel-sha-copy chip');
  assert.match(relJava, /navigator\.clipboard\.writeText/, 'copyToClipboard must use navigator.clipboard.writeText');
  assert.match(relJava, /execCommand\("copy"\)/, 'copyToClipboard must include execCommand("copy") fallback');
  assert.match(relJava, /releases\.copied/, 'copy button must show localized copied feedback');

  const css = readAllConsoleCss(path.resolve(__dirname, ".."));
  assert.match(css, /\.rel-branch-copy/);
  assert.match(css, /\.rel-copy-chip\.is-copied/);

  const ko = readJson('releases-ui/src/main/i18n/language.ko.json');
  const en = readJson('releases-ui/src/main/i18n/language.en.json');
  for (const k of ['releases.copied', 'releases.copyShaTip', 'releases.copyBranchTip']) {
    assert.ok(ko[k] && en[k], `missing symmetric releases i18n key ${k}`);
  }
});

test('CASE-NERV-307: releases-ui removes deploy_case_id input (#new-rel-deploy-case) and case_id coupling', () => {
  const planForm = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePlanForm.java');
  const releasesJava = readModuleJava(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/Releases.java');
  const kanbanJava = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/MilestoneKanban.java');
  const graphJava = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePipelineGraph.java');
  const wsJs = read('shell-ui/src/main/webapp/js/12-releases-and-peers.js');

  assert.doesNotMatch(planForm, /new-rel-deploy-case/);
  assert.doesNotMatch(planForm, /deploy_case_id/);
  assert.doesNotMatch(releasesJava, /new-rel-deploy-case/);
  assert.doesNotMatch(releasesJava, /req-deploy-case/);
  assert.match(releasesJava, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.requestReleaseDeploy\(relId, "", defSha\)/);
  assert.doesNotMatch(kanbanJava, /releases\.s069/);
  assert.match(kanbanJava, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.requestMilestoneWaive\(relId, msId, "", rsn\)/);
  assert.match(graphJava, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.requestReleaseDeploy\(arId, "", reqSha\)/);
  assert.match(wsJs, /\.\.\.\(cleanCase \? \{case_id: cleanCase\} : \{\}\)/);
});

test('CASE-NERV-307: Inbox.java renders release-scoped deploy_approve and milestone_waive cards without case_id', () => {
  const inboxJava = readModuleJava(uiRoot, 'inbox-ui/src/main/java/dev/sayaya/nerv/inbox/Inbox.java');

  assert.match(inboxJava, /String refId = str\(row, "ref_id"\)\.trim\(\)/);
  assert.match(inboxJava, /"deploy_approve"\.equals\(kind\) \|\| "milestone_waive"\.equals\(kind\)/);
  assert.match(inboxJava, /"\?milestone=" \+ URL\.encodeQueryString\(/);
  assert.match(inboxJava, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.go\(relRoute\)/);
});

test('console.css switches release stage dependency graph to vertical column layout on mobile (<=768px)', () => {
  const css = readAllConsoleCss(path.resolve(__dirname, ".."));
  assert.match(
    css,
    /@media \(max-width: 768px\)\s*\{[\s\S]*?\.rel-pipe-wrap\s*\{[^}]*overflow-x:\s*visible;[\s\S]*?\.rel-pipe-columns\s*\{[^}]*flex-direction:\s*column;[\s\S]*?\.rel-pipe-col,\s*\.rel-pipe-plan-col\s*\{[^}]*width:\s*100%;/
  );
});

test('ReleasePipelineGraph draws vertical bottom-to-top edges with right-gutter bypass and redraws on resize', () => {
  const java = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePipelineGraph.java');
  assert.match(java, /boolean verticalViewport = DomGlobal\.window\.innerWidth <= 768;/);
  assert.match(java, /boolean isVertical = verticalViewport \|\| tr\.top >= fr\.bottom - 4;/);
  assert.match(java, /double y1 = \(fr\.bottom - cr\.top\) \+ canvas\.scrollTop;/);
  assert.match(java, /double y2 = \(tr\.top - cr\.top\) \+ canvas\.scrollTop - 4;/);
  assert.match(java, /double gutterX = Math\.max\(rx1, rx2\) \+ 12 \+ \(verticalBypassIdx \* 8\);/);
  assert.match(java, /SubscriptionBag\.forCurrentPage\(\)\.add\(Observable\.fromEvent\(DomGlobal\.window, "resize"\)/);
  assert.match(java, /\.debounceTime\(90\)/);
});

test('CASE-NERV-775: Releases.java prioritizes selected release and unlocked release over upstream-blocked newer release', () => {
  const src = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/Releases.java');
  assert.match(src, /String firstActiveStageForRelease\(JSONObject rel\)/);
  assert.match(src, /!isStageReleased\(rel, tid\)/);
  assert.match(src, /String stageId = firstActiveStageForRelease\(rel\);/);
  assert.match(
    src,
    /JSONObject findFirstPendingForStage\(List<JSONObject> rows, String stageId, Set<String> archivedIds, JSONObject stageProj, String preferredReleaseId\)/
  );
  assert.match(src, /pendingUpstreamStages\(r, stageId, stageProj\)\.isEmpty\(\)/);
});

test('CASE-NERV-775: ReleasePipelineGraph.java passes stageProj and selectedGraphReleaseId to pipeline nodes and top CTA banner', () => {
  const src = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePipelineGraph.java');
  assert.match(
    src,
    /host\.findFirstPendingForStage\(rows, pid, archivedIds, proj, host\.selectedGraphReleaseId\)/
  );
  assert.match(
    src,
    /host\.findFirstPendingForStage\(pRows, pid, archivedIds, proj, host\.selectedGraphReleaseId\)/
  );
  assert.doesNotMatch(src, /host\.selectGraphRelease\(/);
  assert.match(src, /host\.findReleaseRowById\(selRows, scope\)/);
  assert.match(src, /if \(!scope\.isEmpty\(\) && !scope\.equals\(arId\)\) continue;/);
  assert.match(src, /host\.selectedGraphStage,\s*host\.selectedGraphReleaseId,\s*new ArrayList<>\(archivedIds\)/);
});

test('CASE-NERV-793: ReleaseDetailCard and shell-ui wire predecessor_gap banner and one-click mergePredecessorRelease action', () => {
  const detailJava = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseDetailCard.java');
  const hostJava = read('nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java');
  const actionsJs = read('shell-ui/src/main/webapp/js/09-manager-actions.js');
  const bootJs = read('shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js');
  const consoleJs = read('shell-ui/src/main/webapp/console.js');

  assert.match(detailJava, /obj\(row,\s*"predecessor_gap"\)/, 'ReleaseDetailCard must read predecessor_gap from release row');
  assert.match(detailJava, /id\s*=\s*"release-predecessor-gap-banner"/, 'ReleaseDetailCard must render #release-predecessor-gap-banner');
  assert.match(detailJava, /id\s*=\s*"merge-predecessor-release-btn"/, 'ReleaseDetailCard must render #merge-predecessor-release-btn');
  assert.match(detailJava, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.mergePredecessorRelease\(/, 'ReleaseDetailCard button must invoke Host.mergePredecessorRelease');
  assert.match(hostJava, /void mergePredecessorRelease\(/, 'Host.java must declare mergePredecessorRelease bridge method');
  assert.match(actionsJs, /function mergePredecessorRelease\(/, '09-manager-actions.js must implement mergePredecessorRelease');
  assert.match(actionsJs, /\/merge-predecessor"/, 'mergePredecessorRelease must POST to /api/releases/{id}/merge-predecessor');
  assert.match(bootJs, /mergePredecessorRelease/, '50-agent-dock-ui-and-boot.js must export mergePredecessorRelease');
  assert.ok(consoleJs.includes('function mergePredecessorRelease('), 'assembled console.js must include mergePredecessorRelease');
});

test('CASE-447: rapid queueable A->B->A toggles are not dropped as duplicates and stale non-blocking refreshes are discarded', () => {
  const actionsJs = read('shell-ui/src/main/webapp/js/09-manager-actions.js');
  const navJs = read('shell-ui/src/main/webapp/js/05-core-routing-nav.js');

  // 1. Queue deduplication must only compare against the latest queued/active key (preserving A->B->A toggles)
  assert.match(actionsJs, /const lastKey = managerActionQueue\.length > 0\s*\?\s*managerActionQueue\[managerActionQueue\.length - 1\]\.actionKey\s*:\s*activeManagerActionKey;/);
  assert.doesNotMatch(actionsJs, /actionKey === activeManagerActionKey \|\| managerActionQueue\.some\(/);

  // 2. Non-blocking refreshes must carry actionSeq and 05-core-routing-nav.js must discard stale non-blocking refreshes
  assert.match(actionsJs, /let managerActionSeq = 0;/);
  assert.match(actionsJs, /nonBlocking:\s*true,\s*actionSeq:\s*myActionSeq/);
  assert.match(navJs, /const isStaleNonBlocking = \(\) => Boolean\(opts\.nonBlocking\)/);
  assert.match(navJs, /if \(isStaleNonBlocking\(\)\) return;/);
});

test('CASE-NERV-1341: plan issue preflight rechecks input and never writes stale edits', async () => {
  const manager = read('shell-ui/src/main/webapp/js/09-manager-actions.js');
  const updates = read('shell-ui/src/main/webapp/js/12-releases-and-peers.js');
  const field = {isConnected:true, value:'ISS-1, ISS-2'};
  const events = [];
  const patch = JSON.stringify({issues_csv:field.value});
  const ctx = {
    zone:'secure', workspaceID:'ws', epoch:1, $:()=>field,
    request:async(path,opts)=>{
      assert.equal(path,'/api/releases/validate-issues');
      assert.equal(opts.method,'POST');
      assert.deepEqual(JSON.parse(opts.body),{zone:'secure',project_id:'build',issues_csv:'ISS-1, ISS-2'});
      events.push('check');
      if (events.length===1) field.value='ISS-3';
      return {valid:true};
    },
    postManagerAction(path,body,opts) {
      events.push(opts.method);
      assert.equal(body,patch);
      assert.equal(path,'/api/releases/REL-1');
      opts.onResult({});
    },
  };
  require('node:vm').runInNewContext(
    manager.slice(manager.indexOf('  function notifyReleasePlanError'),manager.indexOf('  function planRelease(')) +
    updates.slice(updates.indexOf('  async function updateReleasePlan('),updates.indexOf('  function applyOptimisticMilestonePatch(')),ctx);
  const results = [];
  const submit = () => ctx.updateReleasePlan('REL-1',patch,'build',json=>results.push(JSON.parse(json)));
  await submit();
  assert.deepEqual(events,['check']);
  assert.equal(results[0].ok,false);
  field.value='ISS-1, ISS-2';
  await submit();
  assert.deepEqual(events,['check','check','PATCH']);
  assert.equal(results[1].ok,true);
});
