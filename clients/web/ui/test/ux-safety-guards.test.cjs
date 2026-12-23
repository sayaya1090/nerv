'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { readModuleJava } = require('./_java_module_reader.cjs');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-476: Danger confirm tone, 2-step guard, peer delete confirm, Undo snackbar, dirty form guard, open-zone/PROD cues, and button busy state', () => {
  const indexHtml = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/index.html'), 'utf8');
  const navJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/05-core-routing-nav.js'), 'utf8');
  const wsJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/10-workspace-and-releases.js'), 'utf8');
  const baseCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/00-base-and-shell.css'), 'utf8');
  const relCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/30-releases.css'), 'utf8');
  const relJava = readModuleJava(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/Releases.java');

  // 1. Danger confirm tone & 2-step guard + deletePeer confirm
  assert.match(indexHtml, /id="confirm-guard"/, 'index.html must include #confirm-guard container');
  assert.match(indexHtml, /id="confirm-guard-check"/, 'index.html must include #confirm-guard-check checkbox');
  assert.match(navJs, /DANGER_WARN_ICON/, 'openConfirm must switch icon for danger tone');
  assert.match(navJs, /opts\.tone === "danger"/, 'openConfirm must support danger tone');
  assert.match(navJs, /requireGuard:\s*true/, 'high-risk actions must enable 2-step confirmation guard');
  assert.match(wsJs, /kind:\s*"delete_peer"/, 'deletePeer must route through danger confirm dialog');
  assert.match(baseCss, /#apply\.is-danger/, 'CSS must style danger confirm apply button');

  // 2. Undo snackbar on single-item archive actions
  assert.match(wsJs, /archiveCase[\s\S]*?shell\.undo[\s\S]*?archiveCase\(cid,\s*false\)/, 'archiveCase must expose Undo snackbar action');
  assert.match(wsJs, /archiveRelease[\s\S]*?shell\.undo[\s\S]*?archiveRelease\(rid,\s*false\)/, 'archiveRelease must expose Undo snackbar action');

  // 3. Dirty Form Guard (beforeunload + in-app navigation guard)
  assert.match(navJs, /window\.addEventListener\("beforeunload"/, 'shell must register beforeunload dirty form guard');
  assert.match(navJs, /kind:\s*"leave_dirty"/, 'go() must prompt before discarding dirty form edits');
  assert.match(wsJs, /action\.kind==="leave_dirty"/, 'submitDecision must handle leave_dirty confirmation');
  assert.match(
    navJs,
    /async function postManagerAction[\s\S]*?clearFormDirty\(\);[\s\S]*?submitting = true;[\s\S]*?await request\(/,
    'postManagerAction must clearFormDirty() synchronously before await request() so post-submit Host.go() is not blocked'
  );

  // 4. Open-zone amber toolbar accent, PROD stage badge, and button busy state
  assert.match(navJs, /classList\.toggle\("is-open-zone",\s*zone === "open"\)/, 'drawMenu must toggle .is-open-zone on toolbar');
  assert.match(baseCss, /header\.toolbar\.is-open-zone/, 'CSS must style open-zone amber toolbar accent');
  assert.match(relJava, /is-prod-stage/, 'ReleaseDetailCard must mark PROD stages with .is-prod-stage');
  assert.match(relJava, /rel-prod-badge/, 'ReleaseDetailCard must render .rel-prod-badge');
  assert.match(relCss, /\.rel-prod-badge/, 'releases CSS must style .rel-prod-badge');
  assert.match(navJs, /busyBtn\.classList\.add\("is-busy"\)/, 'postManagerAction must mark clicked button .is-busy');
  assert.match(baseCss, /\.is-busy::after/, 'CSS must render inline spinner on .is-busy buttons');
});

test('CASE-NERV-496: Generalized DOM-context Dirty Form Guard replaces route regex and covers inline forms without search/filter false positives', () => {
  const navJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/05-core-routing-nav.js'), 'utf8');
  const wsJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/10-workspace-and-releases.js'), 'utf8');

  // 1. No hardcoded route whitelist regex remains
  assert.doesNotMatch(navJs, /DIRTY_FORM_ROUTE_RE/, 'DIRTY_FORM_ROUTE_RE hardcoded route regex must be removed');
  assert.doesNotMatch(navJs, /isDirtyFormRoute/, 'isDirtyFormRoute must be removed');

  // 2. DOM container & ignore selectors + workspace switch guard + reset/toggle cleanup
  assert.match(navJs, /DIRTY_FORM_CONTAINER_SELECTOR/, 'must define DOM form container selector');
  assert.match(navJs, /\[data-dirty-guard='true'\]/, 'must support data-dirty-guard="true" convention');
  assert.match(navJs, /\[data-dirty-ignore\]/, 'must support data-dirty-ignore convention');
  assert.match(navJs, /\.new-case-panel/, 'must cover /cases inline new case panel');
  assert.match(navJs, /#routine-editor-form/, 'must cover /agents inline routine editor form');
  assert.match(navJs, /function isDirtyGuardTarget\(/, 'must define isDirtyGuardTarget helper');
  assert.match(navJs, /function hasActiveDirtyForm\(/, 'must define hasActiveDirtyForm helper');
  assert.match(navJs, /targetWorkspace:\s*nextWS/, 'workspace switch must guard dirty form edits');
  assert.match(wsJs, /action\.targetWorkspace/, 'submitDecision must resume workspace switch after leave_dirty confirm');

  // 3. Behavioral verification of isDirtyGuardTarget extracted from 05-core-routing-nav.js
  const startIdx = navJs.indexOf('const DIRTY_FORM_CONTAINER_SELECTOR');
  const endIdx = navJs.indexOf('function hasActiveDirtyForm()');
  assert.ok(startIdx > 0 && endIdx > startIdx, 'must locate dirty guard predicate block');
  const fnBody = navJs.slice(startIdx, endIdx) + '\nreturn { isFilterOrSearchInput, isDirtyGuardTarget };';
  const { isDirtyGuardTarget } = new Function(fnBody)();

  function makeEl({ id = '', type = 'text', matchesSet = [], ancestors = [] }) {
    return {
      nodeType: 1,
      id,
      type,
      matches(sel) {
        return matchesSet.some(m => sel.includes(m));
      },
      closest(sel) {
        return ancestors.some(a => sel.includes(a)) ? {} : null;
      }
    };
  }

  // Positive cases: inline /cases form, /agents routine form, /releases/new, /settings, custom data-dirty-guard
  assert.equal(isDirtyGuardTarget(makeEl({ id: 'new-case-goal', matchesSet: ['md-outlined-text-field'], ancestors: ['#nerv-view', '.new-case-panel', '.form-panel'] })), true);
  assert.equal(isDirtyGuardTarget(makeEl({ id: 'routine-name', matchesSet: ['md-outlined-text-field'], ancestors: ['#nerv-view', '#routine-editor-form'] })), true);
  assert.equal(isDirtyGuardTarget(makeEl({ id: 'new-rel-title', matchesSet: ['md-outlined-text-field'], ancestors: ['#nerv-view', '.new-release-panel'] })), true);
  assert.equal(isDirtyGuardTarget(makeEl({ id: 'ws-name', matchesSet: ['md-outlined-text-field'], ancestors: ['#nerv-view', '.user-form-grid'] })), true);
  assert.equal(isDirtyGuardTarget(makeEl({ id: 'custom-field', matchesSet: ['input'], ancestors: ['#nerv-view', "[data-dirty-guard='true']"] })), true);

  // Negative cases: search/filter inputs, archived search, data-dirty-ignore, dock, outside form container
  assert.equal(isDirtyGuardTarget(makeEl({ id: 'archive-case-search', matchesSet: ['md-outlined-text-field'], ancestors: ['#nerv-view', '.archived-cases-panel', '.form-panel'] })), false);
  assert.equal(isDirtyGuardTarget(makeEl({ id: 'agents-filter', matchesSet: ['input'], ancestors: ['#nerv-view', '.agents-filter-bar'] })), false);
  assert.equal(isDirtyGuardTarget(makeEl({ id: 'ignored-input', matchesSet: ['input'], ancestors: ['#nerv-view', '.form-panel', '[data-dirty-ignore]'] })), false);
  assert.equal(isDirtyGuardTarget(makeEl({ id: 'dock-input', matchesSet: ['textarea'], ancestors: ['#dock'] })), false);
  assert.equal(isDirtyGuardTarget(makeEl({ id: 'plain-toggle', matchesSet: ['input'], ancestors: ['#nerv-view'] })), false);
});

test('CASE-NERV-498: PROD badge excludes post-prod and waits for deployable/inFlight state, and duplicate open-PR merge CTA is removed from top bar', () => {
  const detailCardJava = fs.readFileSync(
    path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseDetailCard.java'),
    'utf8'
  );
  const prPanelJava = fs.readFileSync(
    path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePRAndCIPanel.java'),
    'utf8'
  );

  // 1. PROD stage excludes post_release / post-prod and only shows when deployable or inFlight
  assert.match(detailCardJava, /"post_release"\.equalsIgnoreCase\(stageEnv\)/, 'isPostRelease must exclude post_release env');
  assert.match(detailCardJava, /cardStage\.toLowerCase\(\)\.contains\("post-prod"\)/, 'isPostRelease must exclude post-prod stage names');
  assert.doesNotMatch(detailCardJava, /cardStage\.toLowerCase\(\)\.contains\("prod"\)/, 'isProdStage must not naively match any stage containing prod');
  assert.match(detailCardJava, /boolean showProdCue = isProdStage && \(canDeploy \|\| inFlight\);/, 'PROD cue must only render when deployable or inFlight');

  // 2. Duplicate open-PR batch merge CTA removed from top bar while PR panel keeps batch merge
  assert.doesNotMatch(detailCardJava, /releases\.cta\.mergeOpenPRs/, 'top CTA bar must not duplicate open PR batch merge');
  assert.match(prPanelJava, /Host\.mergeReleasePRs\(relId,\s*0,/, 'ReleasePRAndCIPanel must retain PR batch merge button');
});
