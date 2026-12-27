const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

function readText(rel) {
  return fs.readFileSync(path.join(uiRoot, rel), 'utf8');
}

test('CASE-NERV-594: ui-components provides SubscriptionBag, RxHost, and RxBindings built on dev.sayaya.rx', () => {
  const bagSrc = readText('ui-components/src/main/java/dev/sayaya/nerv/components/SubscriptionBag.java');
  assert.match(bagSrc, /public static SubscriptionBag forCurrentPage\(\)/);
  assert.match(bagSrc, /Host\.onPageCleanup\(bag::unsubscribe\)/);

  const rxHostSrc = readText('ui-components/src/main/java/dev/sayaya/nerv/components/RxHost.java');
  assert.match(rxHostSrc, /Observable\.defer\(/);
  assert.match(rxHostSrc, /public static Observable<String> loadPeers\(\)/);
  assert.match(rxHostSrc, /public static Observable<String> runDoctor\(\)/);
  assert.match(rxHostSrc, /public static Observable<String> searchSeatSessions\(String seatId, String query\)/);
  assert.match(rxHostSrc, /public static Observable<String> inspectEvidence\(String caseId, String decisionId\)/);

  const bindingsSrc = readText('ui-components/src/main/java/dev/sayaya/nerv/components/RxBindings.java');
  assert.match(bindingsSrc, /public static SubscriptionBag bindTextField\(HTMLElement field, BehaviorSubject<String> state\)/);
  assert.match(bindingsSrc, /public static SubscriptionBag bindSelect\(HTMLElement select, BehaviorSubject<String> state\)/);
  assert.match(bindingsSrc, /View\.setFieldValue\(select, initial\);/);
  assert.match(bindingsSrc, /public static SubscriptionBag bindSwitch\(HTMLElement sw, BehaviorSubject<Boolean> state\)/);
  assert.match(bindingsSrc, /public static SubscriptionBag bindFilterChip\(HTMLElement chip, BehaviorSubject<Boolean> state\)/);
  assert.match(bindingsSrc, /public static Observable<String> searchInput\(HTMLElement input, int debounceMs\)/);
});

test('CASE-NERV-594: Live.java and shell-ui expose all WS domain slices, prefs$, session$, and evidenceInvalidations$', () => {
  const liveSrc = readText('ui-components/src/main/java/dev/sayaya/nerv/components/Live.java');
  for (const fn of [
    'streamStatus()',
    'casesSlice()',
    'inboxSlice()',
    'agentsSlice()',
    'releasesSlice()',
    'prefs()',
    'session()',
    'evidenceInvalidations()',
    'onDebounced(',
  ]) {
    assert.ok(liveSrc.includes(fn), `Live.java must expose ${fn}`);
  }

  const coreApiJs = readText('shell-ui/src/main/webapp/js/00-core-api-cache.js');
  const consoleJs = readText('shell-ui/src/main/webapp/console.js');
  for (const key of [
    'window.__nerv_slice_releases',
    'window.__nerv_prefs$',
    'window.__nerv_session$',
    'window.__nerv_evidence_invalidations$',
  ]) {
    assert.ok(coreApiJs.includes(key), `00-core-api-cache.js must publish ${key}`);
    assert.ok(consoleJs.includes(key), `assembled console.js must publish ${key}`);
  }
});

test('CASE-NERV-594: SessionSuggestBox and Carousel use sayaya-rx streams instead of manual debounce/index arrays', () => {
  const suggestSrc = readText('ui-components/src/main/java/dev/sayaya/nerv/components/SessionSuggestBox.java');
  assert.doesNotMatch(suggestSrc, /debounceTimer/, 'SessionSuggestBox must replace manual debounceTimer with sayaya-rx debounceTime');
  assert.doesNotMatch(suggestSrc, /searchSeq/, 'SessionSuggestBox must replace manual searchSeq with sayaya-rx switchMap');
  assert.match(suggestSrc, /\.debounceTime\(160\)/);
  assert.match(suggestSrc, /\.distinctUntilChanged\(\)/);
  assert.match(suggestSrc, /\.switchMap\(/);
  assert.match(suggestSrc, /RxHost\.searchSeatSessions\(/);
  assert.match(suggestSrc, /SubscriptionBag\.forCurrentPage\(\)/);

  const carouselSrc = readText('ui-components/src/main/java/dev/sayaya/nerv/components/Carousel.java');
  assert.match(carouselSrc, /BehaviorSubject<Integer> activeIndex\$/);
  assert.match(carouselSrc, /SubscriptionBag\.forCurrentPage\(\)/);
});

test('CASE-NERV-595: inbox-ui and cases-ui use BehaviorSubject, RxBindings, SubscriptionBag, and combineLatestWith', () => {
  const inboxSrc = readText('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/Inbox.java');
  assert.match(inboxSrc, /Live\.evidenceInvalidations\(\)/);
  assert.match(inboxSrc, /SubscriptionBag\.forCurrentPage\(\)/);

  const cardSrc = readText('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxDecisionCard.java') + '\n' + readText('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxProposalEditor.java');
  assert.match(cardSrc, /BehaviorSubject<String> release\$/);
  assert.match(cardSrc, /BehaviorSubject<Boolean> autoMerge\$/);
  assert.match(cardSrc, /RxBindings\.bindReleaseAutoMergeGuard\(/);
  assert.match(cardSrc, /release\$\.combineLatestWith\(/);

  const createSrc = readText('cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseCreateForm.java');
  assert.match(createSrc, /BehaviorSubject<String> targetRelease\$/);
  assert.match(createSrc, /RxBindings\.bindReleaseAutoMergeGuard\(/);

  const detailSrc = readText('cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseDetailPanel.java') + '\n' + readText('cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseDetailOverviewTab.java');
  assert.match(detailSrc, /BehaviorSubject<String> detailRelease\$/);
  assert.match(detailSrc, /RxBindings\.bindReleaseAutoMergeGuard\(/);

  const filterSrc = readText('cases-ui/src/main/java/dev/sayaya/nerv/cases/IssueFilters.java');
  assert.match(filterSrc, /RxBindings\.searchInput\(searchField, 140\)/);
  assert.match(filterSrc, /BehaviorSubject<Boolean> unassignedOnly\$/);

  const triageSrc = readText('cases-ui/src/main/java/dev/sayaya/nerv/cases/IssueTriagePanel.java');
  assert.match(triageSrc, /BehaviorSubject<String> bulkMode\$/);
  assert.match(triageSrc, /BehaviorSubject<Integer> selectionVersion\$/);

  const casesSrc = readText('cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java');
  assert.match(casesSrc, /RxBindings\.searchInput\(searchField, 140\)/);
});

test('CASE-NERV-596: releases-ui uses BehaviorSubject, RxBindings, and SubscriptionBag across pipeline, plan form, detail card, and stage editor', () => {
  const releasesSrc = readText('releases-ui/src/main/java/dev/sayaya/nerv/releases/Releases.java');
  assert.match(releasesSrc, /BehaviorSubject<String> selectedStage\$/);
  assert.match(releasesSrc, /BehaviorSubject<String> selectedRelease\$/);
  assert.match(releasesSrc, /BehaviorSubject<String> archiveQuery\$/);

  const detailCardSrc = readText('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseDetailCard.java');
  assert.match(detailCardSrc, /RxBindings\.searchInput\(searchField, 140\)/);
  assert.match(detailCardSrc, /host\.archiveQuery\$\.next\(q\)/);

  const graphSrc = readText('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePipelineGraph.java');
  assert.match(graphSrc, /host\.selectGraphStage\(pid\)/);
  assert.match(releasesSrc, /selectedRelease\$\.next\(clean\)/);

  const planFormSrc = readText('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePlanForm.java');
  assert.match(planFormSrc, /SubscriptionBag\.forCurrentPage\(\)/);
  assert.match(planFormSrc, /RxBindings\.bindTextField\(idInput, host\.draftRelId\$\)/);
  assert.match(planFormSrc, /RxBindings\.bindTextField\(verInput, host\.draftRelVersion\$\)/);
  assert.match(planFormSrc, /RxBindings\.bindTextField\(shaInput, host\.draftRelSha\$\)/);

  const projectsSrc = readText('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseProjects.java') + '\n' + readText('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseStageForm.java') + '\n' + readText('releases-ui/src/main/java/dev/sayaya/nerv/releases/StageMilestoneEditor.java');
  assert.match(projectsSrc, /BehaviorSubject<String> rowMode\$/);
  assert.match(projectsSrc, /BehaviorSubject<Integer> projFormTick\$/);
  assert.match(projectsSrc, /Observable\.merge\(Observable\.fromEvent\(el, "change"\), Observable\.fromEvent\(el, "input"\)\)/);
});

test('CASE-NERV-597: seats-ui, agents-ui, hub-ui, settings-ui, and cost-ui use sayaya-rx streams and SubscriptionBag', () => {
  const seatsSrc = readText('seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java');
  assert.match(seatsSrc, /BehaviorSubject<String> provider\$/);
  assert.match(seatsSrc, /BehaviorSubject<String> model\$/);
  assert.match(seatsSrc, /SubscriptionBag\.forCurrentPage\(\)/);

  const agentsSrc = readText('agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java');
  assert.match(agentsSrc, /BehaviorSubject<String> statusFilter\$/);
  assert.match(agentsSrc, /RxBindings\.searchInput\(searchField, 140\)/);

  const hubSrc = readText('hub-ui/src/main/java/dev/sayaya/nerv/hub/Hub.java');
  assert.match(hubSrc, /BehaviorSubject<Integer> filterTick\$/);
  assert.match(hubSrc, /RxBindings\.searchInput\(searchInput, 140\)/);

  const settingsSrc = readText('settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java');
  assert.match(settingsSrc, /BehaviorSubject<String> activeTab\$/);
  assert.match(settingsSrc, /Observable\.fromEvent\(nav, "change"\)/);

  const costSrc = readText('cost-ui/src/main/java/dev/sayaya/nerv/cost/Cost.java');
  assert.match(costSrc, /BehaviorSubject<String> activeWindow\$/);
  assert.match(costSrc, /\.switchMap\(winKey ->/);
  assert.match(costSrc, /RxBindings\.searchInput\(searchField, 140\)/);
});

test('CASE-NERV-599: shell-ui JS unifies route$, refresh/dock-live streams, confirm interval, and palette search with RxJS', () => {
  const coreApiJs = readText('shell-ui/src/main/webapp/js/00-core-api-cache.js');
  const navJs = readText('shell-ui/src/main/webapp/js/05-core-routing-nav.js') + '\n' + readText('shell-ui/src/main/webapp/js/08-confirm-and-toast.js') + '\n' + readText('shell-ui/src/main/webapp/js/09-manager-actions.js');
  const kbJs = readText('shell-ui/src/main/webapp/js/45-keyboard-and-palette.js');
  const consoleJs = readText('shell-ui/src/main/webapp/console.js');
  const liveSrc = readText('ui-components/src/main/java/dev/sayaya/nerv/components/Live.java');

  assert.ok(coreApiJs.includes('window.__nerv_route$'), '00-core-api-cache.js must publish window.__nerv_route$');
  assert.ok(consoleJs.includes('window.__nerv_route$'), 'assembled console.js must publish window.__nerv_route$');
  assert.ok(liveSrc.includes('route()'), 'Live.java must expose route()');

  assert.match(navJs, /refreshRequests\$\s*\.pipe\(rx\.switchMap\(/);
  assert.match(navJs, /dockLiveRefreshRequests\$\s*\.pipe\(rx\.switchMap\(/);
  assert.match(navJs, /confirmProgressSub = rx\.interval\(1000\)\.subscribe\(/);
  assert.match(navJs, /emitRouteState\(/);

  assert.match(kbJs, /window\.__nerv_shortcut_peek\$ = shortcutPeek\$/);
  assert.match(kbJs, /rx\.fromEvent\(input, "input"\)/);
  assert.match(kbJs, /rx\.debounceTime\(60\)/);
});

test('CASE-NERV-614: async Host lookups use RxHost+switchMap, resize/layout debounce use Rx, and WS/dock recovery use RxJS', () => {
  const rxHostSrc = readText('ui-components/src/main/java/dev/sayaya/nerv/components/RxHost.java');
  for (const method of ['loadClusterUpgrade', 'loadOrgImpact', 'loadConnectorCI', 'loadSeatSessionTranscript', 'inspectSeatFolder']) {
    assert.ok(rxHostSrc.includes(method + '('), `RxHost.java must expose ${method}()`);
  }

  const seatFormSrc = readText('seats-ui/src/main/java/dev/sayaya/nerv/seats/SeatEditorForm.java');
  assert.match(seatFormSrc, /\.debounceTime\(250\)\.distinctUntilChanged\(\)\s*\.switchMap\(/);
  assert.match(seatFormSrc, /RxHost\.inspectSeatFolder\(path\)/);

  const seatDetailSrc = readText('seats-ui/src/main/java/dev/sayaya/nerv/seats/SeatDetailPanel.java');
  assert.match(seatDetailSrc, /RxHost\.loadSeatSessionTranscript\(req\[0\], req\[1\]\)/);
  assert.match(seatDetailSrc, /transcriptRequests\$\s*\.switchMap\(/);

  const judgeSrc = readText('seats-ui/src/main/java/dev/sayaya/nerv/seats/JudgeModelsPanel.java');
  assert.match(judgeSrc, /impactReload\$\s*\.switchMap\(ignored -> RxHost\.loadOrgImpact\("", 30\)\)/);

  const doctorSrc = readText('settings-ui/src/main/java/dev/sayaya/nerv/settings/SettingsDoctorPanel.java');
  assert.match(doctorSrc, /doctorReload\$\s*\.switchMap\(ignored -> RxHost\.runDoctor\(\)\)/);

  const peersSrc = readText('settings-ui/src/main/java/dev/sayaya/nerv/settings/SettingsPeersPanel.java');
  assert.match(peersSrc, /peersReload\$\.switchMap\(ignored -> RxHost\.loadPeers\(\)\)/);
  assert.match(peersSrc, /upgradeReload\$\.switchMap\(ignored -> RxHost\.loadClusterUpgrade\(\)\)/);

  const releasesSrc = readText('releases-ui/src/main/java/dev/sayaya/nerv/releases/Releases.java');
  assert.match(releasesSrc, /RxHost\.loadConnectorCI\(\)\.subscribe\(/);

  const inboxCardSrc = readText('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxDecisionCard.java');
  assert.match(inboxCardSrc, /evidenceReq\$\s*\.switchMap\(onReady -> RxHost\.inspectEvidence\(caseId, id\)/);

  const pipeGraphSrc = readText('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePipelineGraph.java');
  assert.match(pipeGraphSrc, /Observable\.fromEvent\(DomGlobal\.window, "resize"\)\s*\.debounceTime\(90\)/);
  assert.ok(!pipeGraphSrc.includes('resizeTimer'), 'ReleasePipelineGraph must not keep manual resizeTimer');

  const shellSrc = readText('shell-ui/src/main/java/dev/sayaya/nerv/shell/Shell.java');
  assert.match(shellSrc, /wideRequests\$\s*\.switchMap\(wide -> Observable\.timer\(250\)/);
  assert.ok(!shellSrc.includes('widePending'), 'Shell.java must not keep manual widePending timeout');

  const navJs = readText('shell-ui/src/main/webapp/js/05-core-routing-nav.js') + '\n' + readText('shell-ui/src/main/webapp/js/08-confirm-and-toast.js') + '\n' + readText('shell-ui/src/main/webapp/js/09-manager-actions.js');
  const dockJs = readText('shell-ui/src/main/webapp/js/30-agent-dock-core.js') + '\n' + readText('shell-ui/src/main/webapp/js/31-agent-dock-sync.js');
  const consoleJs = readText('shell-ui/src/main/webapp/console.js');
  assert.match(navJs, /rx\.timer\(delay\)\.pipe\(rx\.takeUntil\(wsAbort\$\)\)/);
  assert.match(dockJs, /dockRecoveryReq\$\s*\.pipe\(rx\.exhaustMap\(/);
  assert.match(consoleJs, /dockRecoveryReq\$/);

  // Behavioral verification: RxJS switchMap drops stale out-of-order async responses.
  const rxjsPath = path.join(uiRoot, 'shell-ui/src/main/webapp/vendor/rxjs.umd.min.js');
  const rx = require(rxjsPath);
  const req$ = new rx.Subject();
  const pending = {};
  const received = [];
  const sub = req$.pipe(
    rx.switchMap(id => new rx.Observable(obs => {
      pending[id] = val => { obs.next(val); obs.complete(); };
    }))
  ).subscribe(v => received.push(v));

  req$.next('first');
  req$.next('second');
  pending['first']('stale-first');
  pending['second']('fresh-second');
  sub.unsubscribe();
  assert.deepEqual(received, ['fresh-second'], 'switchMap must drop out-of-order stale responses');
});

test('CASE-NERV-615: screens subscribe to Live.* WS slices/prefs/session and ui-components use Rx event streams', () => {
  const casesSrc = readText('cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java');
  assert.match(casesSrc, /Live\.casesSlice\(\)/);
  assert.match(casesSrc, /casesSlice\$\.skip\(1\)\.subscribe\(/);

  const agentsSrc = readText('agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java');
  assert.match(agentsSrc, /Live\.agentsSlice\(\)/);
  assert.match(agentsSrc, /agentsSlice\$\.skip\(1\)\.subscribe\(/);

  const releasesSrc = readText('releases-ui/src/main/java/dev/sayaya/nerv/releases/Releases.java');
  assert.match(releasesSrc, /Live\.releasesSlice\(\)/);
  assert.match(releasesSrc, /releasesSlice\$\.skip\(1\)\.subscribe\(/);

  const inboxSrc = readText('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/Inbox.java');
  assert.match(inboxSrc, /Live\.inboxSlice\(\)/);
  assert.match(inboxSrc, /inboxSlice\$\.skip\(1\)\.subscribe\(/);

  const settingsSrc = readText('settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java');
  assert.match(settingsSrc, /Live\.prefs\(\)/);
  assert.match(settingsSrc, /Live\.session\(\)/);

  const suggestSrc = readText('ui-components/src/main/java/dev/sayaya/nerv/components/SessionSuggestBox.java');
  assert.match(suggestSrc, /BehaviorSubject<Boolean> open\$/);
  assert.match(suggestSrc, /Observable\.fromEvent\(DomGlobal\.document, "mousedown"\)/);
  assert.ok(!suggestSrc.includes('outsideDocListener'), 'SessionSuggestBox must not keep manual outsideDocListener');

  const carouselSrc = readText('ui-components/src/main/java/dev/sayaya/nerv/components/Carousel.java');
  assert.match(carouselSrc, /Observable\.fromEvent\(track, "scroll"\)\.auditTime\(50\)/);
  assert.match(carouselSrc, /Observable\.fromEvent\(DomGlobal\.window, "resize"\)\.debounceTime\(60\)/);

  const flowGraphSrc = readText('ui-components/src/main/java/dev/sayaya/nerv/components/FlowGraph.java');
  assert.match(flowGraphSrc, /Observable\.fromEvent\(DomGlobal\.window, "resize"\)\s*\.debounceTime\(60\)/);
  assert.ok(!flowGraphSrc.includes('resizeHolder'), 'FlowGraph must not keep manual resizeHolder');
});
