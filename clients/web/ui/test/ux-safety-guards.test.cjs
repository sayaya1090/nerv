'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { readModuleJava } = require('./_java_module_reader.cjs');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-476: Danger confirm tone, 2-step guard, peer delete confirm, Undo snackbar, dirty form guard, open-zone/PROD cues, and button busy state', () => {
  const indexHtml = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/index.html'), 'utf8');
  const navJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/05-core-routing-nav.js'), 'utf8') + '\n' + fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/08-confirm-and-toast.js'), 'utf8') + '\n' + fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/09-manager-actions.js'), 'utf8');
  const wsJs = ['12-releases-and-peers.js', '15-seats-cases-and-decisions.js'].map(f => fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/' + f), 'utf8')).join('\n');
  const baseCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/01-shell-layout.css'), 'utf8') + '\n' + fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/01b-base-controls.css'), 'utf8');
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
  assert.match(wsJs, /leave_dirty\(action\b/, 'submitDecision must handle leave_dirty confirmation');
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
  const navJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/05-core-routing-nav.js'), 'utf8') + '\n' + fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/06-mobile-context-and-workspace.js'), 'utf8');
  const wsJs = ['12-releases-and-peers.js', '15-seats-cases-and-decisions.js'].map(f => fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/' + f), 'utf8')).join('\n');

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
  assert.match(prPanelJava, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.mergeReleasePRs\(relId,\s*0,/, 'ReleasePRAndCIPanel must retain PR batch merge button');
});

test('CASE-NERV-520: Baseline-snapshot dirty detection detects real value diffs, clears on revert/save, ignores untrusted events and instant prefs', () => {
  const navJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/05-core-routing-nav.js'), 'utf8');
  const apiJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/00-core-api-cache.js'), 'utf8');
  const panelJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/02-core-panel-engine.js'), 'utf8');
  const settingsJava = fs.readFileSync(path.join(uiRoot, 'settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java'), 'utf8');

  // Static wiring checks
  assert.match(apiJs, /method === "POST" \|\| method === "PUT" \|\| method === "PATCH" \|\| method === "DELETE"[\s\S]*?resetFormDirtyBaseline\(\)/, 'request() must reset dirty baseline on successful write requests');
  assert.match(panelJs, /captureFormBaselines\(/, 'commitPanels must capture initial form baselines after mount');
  assert.match(settingsJava, /panel\.setAttribute\("data-dirty-ignore",\s*"true"\)/, 'Settings display preferences panel must set data-dirty-ignore="true"');
  assert.match(navJs, /if\s*\(evt\s*&&\s*evt\.isTrusted === false\)\s*return;/, 'onFormEdit must ignore untrusted programmatic events');

  // Behavioral simulation of the exact baseline-snapshot dirty engine from 05-core-routing-nav.js
  const startIdx = navJs.indexOf('let dirtyBaselineMap = new WeakMap();');
  const endIdx = navJs.indexOf('if (typeof window !== "undefined" && window.addEventListener)');
  assert.ok(startIdx > 0 && endIdx > startIdx, 'must locate baseline-snapshot dirty guard block');

  const listeners = new Map();
  const fakeDoc = {
    body: { classList: { toggle() {} } },
    getElementById() { return null; },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    }
  };
  const dispatch = (type, evt) => {
    for (const fn of (listeners.get(type) || [])) fn(evt);
  };

  const sandboxFn = new Function('document', navJs.slice(startIdx, endIdx) + '\nreturn { captureControlBaseline, hasActiveDirtyForm, resetFormDirtyBaseline, isDirtyGuardTarget };');
  const api = sandboxFn(fakeDoc);

  function makeControl({ id, tagName = 'MD-OUTLINED-TEXT-FIELD', value = '', selected = false, checked = false, matchesSet = ['md-outlined-text-field'], ancestors = ['#nerv-view', '#routine-editor-form'] }) {
    return {
      nodeType: 1,
      isConnected: true,
      id,
      tagName,
      value,
      defaultValue: value,
      selected,
      checked,
      defaultChecked: checked,
      hasAttribute() { return false; },
      getAttribute() { return null; },
      matches(sel) { return matchesSet.some(m => sel.includes(m)); },
      closest(sel) { return ancestors.some(a => sel.includes(a)) ? { open: true } : null; }
    };
  }

  // 1. Edit value -> dirty(true), revert to original value -> clean(false)
  const titleField = makeControl({ id: 'routine-title', value: '원본 제목' });
  api.captureControlBaseline(titleField, false);
  assert.equal(api.hasActiveDirtyForm(), false, 'clean before edits');

  titleField.value = '수정한 제목';
  dispatch('input', { target: titleField, isTrusted: true });
  assert.equal(api.hasActiveDirtyForm(), true, 'dirty after trusted edit');

  titleField.value = '원본 제목';
  dispatch('input', { target: titleField, isTrusted: true });
  assert.equal(api.hasActiveDirtyForm(), false, 'clean again when reverted to original value');

  // 2. Edit + md-switch toggle -> dirty(true), then resetFormDirtyBaseline() (simulating 2xx POST/PUT) -> clean(false)
  const autoMergeSw = makeControl({ id: 'new-case-auto-merge', tagName: 'MD-SWITCH', selected: false, matchesSet: ['md-switch'], ancestors: ['#nerv-view', '.new-case-panel'] });
  api.captureControlBaseline(autoMergeSw, false);
  autoMergeSw.selected = true;
  dispatch('change', { target: autoMergeSw, isTrusted: true });
  assert.equal(api.hasActiveDirtyForm(), true, 'dirty after switch change');

  api.resetFormDirtyBaseline();
  assert.equal(api.hasActiveDirtyForm(), false, 'clean after save re-snapshots current values');

  // 3. Untrusted programmatic event (isTrusted: false) is ignored even on untracked control
  const progField = makeControl({ id: 'prog-select', value: 'initial' });
  progField.value = 'rehydrated-by-gwt';
  dispatch('change', { target: progField, isTrusted: false });
  assert.equal(api.hasActiveDirtyForm(), false, 'untrusted programmatic change must not mark form dirty');

  // 4. Instant-apply preferences (#lang / .prefs-panel / data-dirty-ignore) are ignored
  const langSelect = makeControl({ id: 'lang', tagName: 'MD-OUTLINED-SELECT', value: 'ko', matchesSet: ['md-outlined-select'], ancestors: ['#nerv-view', '.prefs-panel', '.form-panel'] });
  assert.equal(api.isDirtyGuardTarget(langSelect), false, '#lang inside .prefs-panel must be ignored');
  langSelect.value = 'en';
  dispatch('change', { target: langSelect, isTrusted: true });
  assert.equal(api.hasActiveDirtyForm(), false, 'instant preference change must not mark form dirty');
});

test('CASE-NERV-534: .is-busy spinner uses circular track ring with fixed aspect-ratio and centers cleanly inside MD3 buttons', () => {
  const baseCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/01-shell-layout.css'), 'utf8') + '\n' + fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/01b-base-controls.css'), 'utf8');
  const consoleCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');

  const busyAfterMatch = baseCss.match(/\.is-busy::after\s*\{[^}]*\}/s);
  assert.ok(busyAfterMatch, '01-base-and-shell.css must define .is-busy::after');
  const busyBlock = busyAfterMatch[0];

  assert.match(busyBlock, /box-sizing:\s*border-box;/, '.is-busy::after must set box-sizing: border-box');
  assert.match(busyBlock, /aspect-ratio:\s*1\s*\/\s*1;/, '.is-busy::after must lock 1 / 1 aspect-ratio');
  assert.match(busyBlock, /flex-shrink:\s*0;/, '.is-busy::after must set flex-shrink: 0');
  assert.match(busyBlock, /border:\s*2px solid color-mix\(in srgb,\s*currentColor 22%,\s*transparent\);/, '.is-busy::after must render a full circular track ring');
  assert.match(busyBlock, /border-top-color:\s*currentColor;/, '.is-busy::after must highlight the 90-degree top arc');
  assert.doesNotMatch(busyBlock, /border-top-color:\s*transparent;/, '.is-busy::after must not use horseshoe transparent top cutout');

  assert.match(baseCss, /md-filled-button\.is-busy::after,\s*md-outlined-button\.is-busy::after,\s*md-text-button\.is-busy::after,\s*md-filled-tonal-button\.is-busy::after\s*\{[^}]*position:\s*absolute;[^}]*top:\s*50%;[^}]*left:\s*50%;[^}]*animation:\s*nerv-btn-spin-centered/s, 'MD3 buttons must center .is-busy::after inside the button surface');
  assert.match(baseCss, /@media\s*\(prefers-reduced-motion:\s*reduce\)\s*\{[^}]*\.is-busy::after[^}]*animation:\s*none;/s, 'reduced-motion guard must be preserved');
  assert.ok(consoleCss.includes('nerv-btn-spin-centered'), 'assembled console.css must include nerv-btn-spin-centered');
});

test('CASE-NERV-1449: only managed authentication opts out of resetting the dirty form', async () => {
  const source = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js'), 'utf8');
  const events = [];
  const ctx = {
    manager: true, zone: 'secure',
    request: async path => events.push(path),
    refresh: async () => events.push('refresh'),
    clearFormDirty: () => events.push('clear'),
    t: key => key, showNotice: () => {},
  };
  require('node:vm').runInNewContext(source.slice(source.indexOf('async function apiRequest('),
    source.indexOf('function toggleSchedulerRoutine(')), ctx);
  for (const action of ['login', 'test', 'approve', 'revoke']) {
    await ctx.manageOpenCodex(JSON.stringify({ action }), () => events.push('done'));
    assert.deepEqual(events.splice(0), ['/api/settings/open-codex', 'done'], action);
  }
  for (const action of ['login', 'status', 'test', 'approve', 'refresh', 'revoke']) {
    await ctx.manageOpenAntigravity(JSON.stringify({ action }), () => events.push('done'));
    assert.deepEqual(events.splice(0), ['/api/settings/open-antigravity', 'done'], action);
  }
  await ctx.saveSchedulerRoutine('{}', false, '', () => events.push('done'));
  assert.deepEqual(events.splice(0), ['/api/scheduler/routines', 'refresh', 'clear', 'done']);
  await ctx.apiRequest('POST', '/other', '{}', null, { refresh: false });
  assert.deepEqual(events, ['/other', 'clear']);
});

test('CASE-306: postManagerAction and apiRequest re-baseline dirty form state after post-mutation refresh', () => {
  const navJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/05-core-routing-nav.js'), 'utf8') + '\n' + fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/08-confirm-and-toast.js'), 'utf8') + '\n' + fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/09-manager-actions.js'), 'utf8');
  const wsJs = ['12-releases-and-peers.js', '15-seats-cases-and-decisions.js'].map(f => fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/' + f), 'utf8')).join('\n');
  assert.match(
    navJs,
    /await refreshResult\(\);\s*if \(current === epoch\) clearFormDirty\(\);/,
    'postManagerAction must re-baseline dirty state after await refresh() completes',
  );
  assert.match(
    navJs,
    /refreshResult\(\)\s*\.then\(\(\) => \{ if \(current === epoch\) clearFormDirty\(\); \}\)/,
    'nonBlockingRefresh must re-baseline dirty state after refresh resolves',
  );
  assert.match(
    wsJs,
    /if \(opts\.refresh !== false\) await refresh\(\);\s*if \(!opts\.preserveDirty && typeof clearFormDirty === "function"\) clearFormDirty\(\);/,
    'apiRequest must re-baseline dirty state after await refresh() completes',
  );

  // Behavioral simulation: user fills an inline form, submits (pre-refresh reset),
  // GWT refresh clears the reused input back to "", then post-refresh clearFormDirty re-baselines it.
  const startIdx = navJs.indexOf('let dirtyBaselineMap = new WeakMap();');
  const endIdx = navJs.indexOf('if (typeof window !== "undefined" && window.addEventListener)');
  const listeners = new Map();
  const fakeDoc = {
    body: { classList: { toggle() {} } },
    getElementById() { return null; },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    }
  };
  const dispatch = (type, evt) => {
    for (const fn of (listeners.get(type) || [])) fn(evt);
  };
  const api = new Function('document', navJs.slice(startIdx, endIdx) + '\nreturn { hasActiveDirtyForm, resetFormDirtyBaseline };')(fakeDoc);
  const bundleId = {
    nodeType: 1,
    isConnected: true,
    id: 'bundle-case-id',
    tagName: 'MD-OUTLINED-TEXT-FIELD',
    value: '',
    defaultValue: '',
    hasAttribute() { return false; },
    getAttribute() { return null; },
    matches(sel) { return sel.includes('md-outlined-text-field'); },
    closest(sel) { return ['#nerv-view', '.form-grid'].some(a => sel.includes(a)) ? { open: true } : null; }
  };
  dispatch('focusin', { target: bundleId, isTrusted: true });
  bundleId.value = 'CASE-BUNDLE-58';
  dispatch('input', { target: bundleId, isTrusted: true });
  assert.equal(api.hasActiveDirtyForm(), true, 'dirty while typing into #bundle-case-id');

  // Pre-refresh clear snapshots "CASE-BUNDLE-58" and clears user-touched tracking;
  // programmatic GWT refresh resetting the reused control to "" must not falsely re-dirty.
  api.resetFormDirtyBaseline();
  bundleId.value = '';
  assert.equal(api.hasActiveDirtyForm(), false, 'programmatic GWT reset after save must not falsely re-dirty');

  // Post-refresh clearFormDirty() re-snapshots "" so navigation (e.g. openCaseSteer) is not blocked.
  api.resetFormDirtyBaseline();
  assert.equal(api.hasActiveDirtyForm(), false, 'clean after post-refresh re-baseline');
});

test('CASE-308: async md-outlined-select upgrade after render/refresh does not falsely trigger dirty form guard, while real user edits still do', () => {
  const navJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/05-core-routing-nav.js'), 'utf8');
  const startIdx = navJs.indexOf('let dirtyBaselineMap = new WeakMap();');
  const endIdx = navJs.indexOf('if (typeof window !== "undefined" && window.addEventListener)');
  assert.ok(startIdx > 0 && endIdx > startIdx, 'must locate dirty guard block');

  const listeners = new Map();
  const fakeDoc = {
    body: { classList: { toggle() {} } },
    getElementById() { return null; },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    }
  };
  const dispatch = (type, evt) => {
    for (const fn of (listeners.get(type) || [])) fn(evt);
  };
  const api = new Function(
    'document',
    navJs.slice(startIdx, endIdx) + '\nreturn { readControlValue, captureControlBaseline, hasActiveDirtyForm, resetFormDirtyBaseline };'
  )(fakeDoc);

  // Simulate freshly-mounted <md-outlined-select id="assign-target-case"> before Lit upgrade:
  // .value is still "" synchronously, while its <md-select-option value="CASE-11" selected> child exists.
  let selectedOptionValue = 'CASE-11';
  const assignSelect = {
    nodeType: 1,
    isConnected: true,
    id: 'assign-target-case',
    tagName: 'MD-OUTLINED-SELECT',
    value: '',
    hasAttribute() { return false; },
    getAttribute() { return null; },
    querySelector(sel) {
      if (sel === 'md-select-option[selected]' && selectedOptionValue !== null) {
        return { value: selectedOptionValue, getAttribute(k) { return k === 'value' ? selectedOptionValue : null; } };
      }
      return null;
    },
    matches(sel) { return sel.includes('md-outlined-select'); },
    closest(sel) { return ['#nerv-view', '.form-panel'].some(a => sel.includes(a)) ? { open: true } : null; }
  };

  assert.equal(api.readControlValue(assignSelect), 'CASE-11', 'readControlValue must fall back to md-select-option[selected] before Lit upgrade');
  api.captureControlBaseline(assignSelect, false);

  // Lit finishes upgrading asynchronously and sets .value = "CASE-11"
  assignSelect.value = 'CASE-11';
  assert.equal(api.hasActiveDirtyForm(), false, 'async Lit upgrade of untouched md-outlined-select must not mark form dirty');

  // Even if another select upgrades to a non-empty value without a selected attribute, untouched controls stay clean
  const lateSelect = {
    nodeType: 1,
    isConnected: true,
    id: 'bundle-case-seat',
    tagName: 'MD-OUTLINED-SELECT',
    value: '',
    hasAttribute() { return false; },
    getAttribute() { return null; },
    querySelector() { return null; },
    matches(sel) { return sel.includes('md-outlined-select'); },
    closest(sel) { return ['#nerv-view', '.form-panel'].some(a => sel.includes(a)) ? { open: true } : null; }
  };
  api.captureControlBaseline(lateSelect, false);
  lateSelect.value = 'orders-api';
  assert.equal(api.hasActiveDirtyForm(), false, 'untouched control updated programmatically must not mark form dirty');

  // Real user interaction on md-outlined-select: trusted pointerdown + synthetic change (isTrusted: false)
  dispatch('pointerdown', { target: assignSelect, isTrusted: true });
  assignSelect.value = 'CASE-BUNDLE-58';
  selectedOptionValue = 'CASE-BUNDLE-58';
  dispatch('change', { target: assignSelect, isTrusted: false });
  assert.equal(api.hasActiveDirtyForm(), true, 'user selection on md-outlined-select must mark form dirty');

  // Reverting back to original value clears dirty state
  assignSelect.value = 'CASE-11';
  selectedOptionValue = 'CASE-11';
  dispatch('change', { target: assignSelect, isTrusted: false });
  assert.equal(api.hasActiveDirtyForm(), false, 'reverting md-outlined-select to original value must clear dirty state');
});

test('CASE-NERV-1215: kanban .lanes uses responsive 4/2/1-col grid without horizontal scroll and each .lane-body shows 1 active card with zero scroll', () => {
  const kanbanCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/10-graphs-and-matrix.css'), 'utf8');
  const consoleCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');

  const lanesMatch = kanbanCss.match(/\.lanes\s*\{[^}]*\}/s);
  assert.ok(lanesMatch, '10-graphs-and-matrix.css must define .lanes');
  assert.match(lanesMatch[0], /display:\s*grid;/, '.lanes must use CSS Grid');
  assert.match(lanesMatch[0], /grid-template-columns:\s*repeat\(4,\s*minmax\(0,\s*1fr\)\);/, '.lanes must lay out 4 lanes in one row on desktop');
  assert.match(lanesMatch[0], /align-items:\s*stretch;/, '.lanes must stretch lanes in the same row to tallest active card');
  assert.match(lanesMatch[0], /overflow-x:\s*visible;/, '.lanes must not create board-level horizontal scroll');
  assert.match(lanesMatch[0], /overflow-y:\s*visible;/, '.lanes must not create board-level vertical scroll');
  assert.match(kanbanCss, /body\.dock-side-right:not\(\.dock-collapsed\)\s+\.lanes\s*\{[^}]*repeat\(2,\s*minmax\(0,\s*1fr\)\)/s, 'docked agent dock must wrap .lanes to 2 columns');
  assert.match(kanbanCss, /\.lane-carousel-nav\s*\{[^}]*display:\s*inline-flex;[^}]*align-items:\s*center;/s, 'CASE-NERV-1400: .lane-carousel-nav must anchor prev/range/next controls inside .lane-head');
  assert.match(kanbanCss, /\.lane-carousel-stage\s*\{[^}]*grid-template-columns:\s*minmax\(0,\s*1fr\);[^}]*align-items:\s*start;/s, 'CASE-NERV-1400: .lane-carousel-stage must give cards full width with start alignment');
  assert.match(kanbanCss, /@media\s*\(max-width:\s*720px\)\s*\{[^}]*\.lane-carousel-btn\s*\{[^}]*min-height:\s*40px;/s, 'CASE-NERV-1400: mobile .lane-carousel-btn must provide >=40px touch target');

  const laneBodyMatch = kanbanCss.match(/^\.lane-body\s*\{[^}]*\}/ms);
  assert.ok(laneBodyMatch, '10-graphs-and-matrix.css must define .lane-body');
  assert.match(laneBodyMatch[0], /max-height:\s*none;/, '.lane-body must not cap height with nested vertical scroll');
  assert.match(laneBodyMatch[0], /overflow:\s*visible;/, '.lane-body must have zero internal vertical/horizontal scroll');
  assert.ok(consoleCss.includes('.lane-carousel-nav'), 'assembled console.css must include .lane-carousel-nav header controls');
});

test('CASE-NERV-1215: View.kanbanBoard wires single-card LaneCarousel with flanking arrows, keyboard, swipe, and active-card preservation', () => {
  const viewJava = fs.readFileSync(
    path.join(uiRoot, 'ui-components/src/main/java/dev/sayaya/nerv/components/View.java'),
    'utf8'
  );
  const laneCarouselJava = fs.readFileSync(
    path.join(uiRoot, 'ui-components/src/main/java/dev/sayaya/nerv/components/LaneCarousel.java'),
    'utf8'
  );
  assert.doesNotMatch(viewJava, /lanes\.scrollLeft\s*\+=/, 'View.kanbanBoard must not hijack wheel into lanes.scrollLeft');
  assert.match(viewJava, /LaneCarousel\.enhance\(lanesContainer\);/, 'View.finishKanban must wire LaneCarousel');
  assert.match(viewJava, /lane-carousel-nav/, 'View.kanbanLaneWithIcon must place carousel controls in .lane-head via .lane-carousel-nav');
  assert.match(viewJava, /lane-carousel-stage/, 'View.kanbanLaneWithIcon must wrap body with .lane-carousel-stage');
  assert.match(viewJava, /lane-carousel-prev/, 'View.kanbanLaneWithIcon must render prev carousel button');
  assert.match(viewJava, /lane-carousel-next/, 'View.kanbanLaneWithIcon must render next carousel button');
  assert.match(viewJava, /lane-carousel-range/, 'View.kanbanLaneWithIcon must render position indicator');
  assert.match(laneCarouselJava, /savedActiveIndex/, 'LaneCarousel must preserve active card index across live refreshes');
  assert.match(laneCarouselJava, /savedActiveCardKey/, 'LaneCarousel must preserve active card identity across live refreshes');
  assert.match(laneCarouselJava, /ArrowRight/, 'LaneCarousel must support ArrowRight keyboard navigation');
  assert.match(laneCarouselJava, /ArrowLeft/, 'LaneCarousel must support ArrowLeft keyboard navigation');
  assert.match(laneCarouselJava, /touchstart/, 'LaneCarousel must support mobile touch swipe navigation');
  assert.match(laneCarouselJava, /prefers-reduced-motion:\s*reduce/, 'LaneCarousel must respect prefers-reduced-motion');
});
