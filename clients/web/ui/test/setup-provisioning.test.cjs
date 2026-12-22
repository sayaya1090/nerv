'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const uiRoot = path.resolve(__dirname, '..');
const read = (rel) => fs.readFileSync(path.join(uiRoot, rel), 'utf8');

test('CASE-NERV-321: initial mode expands all inline guides by default while workspace mode hides them until ? toggle', () => {
  const src = read('shell-ui/src/main/webapp/js/25-setup-provisioning.js');
  const m = src.match(/const PROVISION_GUIDE_SECTIONS = \[[\s\S]*?function createProvisionGuideVisibility\(mode\) \{[\s\S]*?\n  \}/);
  assert.ok(m, 'PROVISION_GUIDE_SECTIONS and createProvisionGuideVisibility must exist');

  const ctx = vm.createContext({});
  vm.runInContext(`${m[0]}\n__out = { sections: PROVISION_GUIDE_SECTIONS, createVis: createProvisionGuideVisibility };`, ctx);
  const { sections, createVis } = ctx.__out;

  assert.ok(sections.length >= 6, 'must cover all 6 provisioning sections');

  const initialVis = createVis('initial');
  for (const s of sections) {
    assert.equal(initialVis[s.id], true, `initial mode must show inline guide for ${s.id} by default`);
  }

  const workspaceVis = createVis('workspace');
  for (const s of sections) {
    assert.equal(workspaceVis[s.id], false, `workspace mode must hide inline guide for ${s.id} by default`);
  }
});

test('CASE-NERV-321: shell-ui wires /setup auto-open, workspace wizard button, and ? help buttons', () => {
  const consoleJs = read('shell-ui/src/main/webapp/console.js');
  assert.match(consoleJs, /options\.setup_required && typeof openProvisioningModal === "function"/, 'boot must auto-open initial setup when setup_required=true');
  assert.match(consoleJs, /open-workspace-provision-btn/, 'workspace settings must expose interactive provisioning wizard button');
  assert.match(consoleJs, /go\("\/workspaces\/new"\)/, 'workspace settings button must navigate to /workspaces/new');
  assert.match(consoleJs, /function provisionModeForPath\(/, 'router must define provisionModeForPath');
  assert.match(consoleJs, /function syncProvisionRoute\(/, 'router must define syncProvisionRoute for popstate and go()');
  assert.match(consoleJs, /provision-help-icon/, 'each provisioning section must render a ? help button');
  assert.match(consoleJs, /provision-toggle-all-help/, 'header must render a ? toggle-all help button');

  const css = read('shell-ui/src/main/webapp/console.css');
  assert.match(css, /\.provision-split\s*\{/, 'split-view layout CSS must be assembled into console.css');
  assert.match(css, /\.provision-guide-card\s*\{/, 'inline guide card CSS must be assembled into console.css');
});

test('CASE-NERV-321: provisionModeForPath maps /workspaces/new and /setup and ignores other routes', () => {
  const src = read('shell-ui/src/main/webapp/js/00-core-routing-api.js');
  const m = src.match(/function provisionModeForPath\(rawPath\)\s*\{[\s\S]*?\n  \}/);
  assert.ok(m, 'provisionModeForPath must exist in 00-core-routing-api.js');
  const ctx = vm.createContext({});
  vm.runInContext(`${m[0]}\n__fn = provisionModeForPath;`, ctx);
  assert.equal(ctx.__fn('/workspaces/new'), 'workspace');
  assert.equal(ctx.__fn('/workspaces/new/'), 'workspace');
  assert.equal(ctx.__fn('/setup'), 'initial');
  assert.equal(ctx.__fn('/settings'), '');
  assert.equal(ctx.__fn('/cases'), '');
});

test('CASE-NERV-321: shell-ui KO/EN i18n keys for setup provisioning are symmetric', () => {
  const ko = JSON.parse(read('shell-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('shell-ui/src/main/i18n/language.en.json'));
  assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort());
  for (const key of [
    'setup.initialTitle',
    'setup.workspaceTitle',
    'setup.guide.whatLabel',
    'setup.guide.defineLabel',
    'setup.guide.workflowLabel',
    'setup.sec.node.what',
    'setup.sec.repo.what',
    'setup.sec.connector.what',
    'setup.sec.endpoint.what',
    'setup.sec.seats.what',
    'setup.sec.stages.what',
    'setup.wizard.step.review',
    'setup.wizard.startStepTour',
    'setup.wizard.showAssistant',
    'setup.tour.repo.ws',
    'setup.tour.review.apply',
  ]) {
    assert.ok(ko[key] && en[key], `missing symmetric i18n key ${key}`);
  }
});

test('CASE-NERV-330: wizard step models separate initial (8 steps incl. agent) vs workspace (6 steps) and support next/prev/skip/goto', () => {
  const src = read('shell-ui/src/main/webapp/js/25-setup-provisioning.js');
  const m = src.match(/const PROVISION_GUIDE_SECTIONS = \[[\s\S]*?function buildProvisionGuideTourSteps\(mode, scope, currentStepId, toggles = \{\}\) \{[\s\S]*?\n  \}/);
  assert.ok(m, 'wizard state helpers and buildProvisionGuideTourSteps must exist');

  const ctx = vm.createContext({});
  vm.runInContext(`${m[0]}\n__api = { getProvisionSteps, createProvisionWizardState, stepProvisionWizard, validateProvisionStep, buildProvisionGuideTourSteps };`, ctx);
  const { getProvisionSteps, createProvisionWizardState, stepProvisionWizard, validateProvisionStep, buildProvisionGuideTourSteps } = ctx.__api;

  const initSteps = Array.from(getProvisionSteps('initial'), s => s.id);
  assert.deepEqual(initSteps, ['agent', 'node', 'repo', 'connector', 'endpoint', 'seats', 'stages', 'review']);

  const wsSteps = Array.from(getProvisionSteps('workspace'), s => s.id);
  assert.deepEqual(wsSteps, ['repo', 'connector', 'endpoint', 'seats', 'stages', 'review']);

  const st = createProvisionWizardState('workspace');
  assert.equal(st.index, 0);
  stepProvisionWizard(st, 'next');
  assert.equal(st.steps[st.index].id, 'connector');
  stepProvisionWizard(st, 'skip');
  assert.equal(st.skipped.connector, true);
  assert.equal(st.steps[st.index].id, 'endpoint');
  stepProvisionWizard(st, 'prev');
  assert.equal(st.steps[st.index].id, 'connector');
  stepProvisionWizard(st, 'goto', 'review');
  assert.equal(st.steps[st.index].id, 'review');

  const singleStepTour = buildProvisionGuideTourSteps('initial', 'step', 'repo', { enableRepo: true });
  assert.ok(singleStepTour.length >= 2 && singleStepTour.every(t => t.stepId === 'repo'), 'step tour must target only that step');

  const fullTour = buildProvisionGuideTourSteps('initial', 'all', 'agent', { enableRepo: true });
  assert.ok(fullTour.length >= 10, 'full initial tour must span across all wizard steps');
  assert.ok(fullTour.some(t => t.stepId === 'review'), 'full tour must include final review step');

  // CASE-NERV-333: validateProvisionStep blocks missing required fields and respects opt-in toggles.
  assert.equal(validateProvisionStep('agent', {}, {}, true).valid, false, 'agent step requires bootstrap harness');
  assert.equal(validateProvisionStep('agent', { 'prov-bootstrap-harness': 'codex' }, {}, true).valid, true);

  assert.equal(validateProvisionStep('node', { 'prov-tier': 'hybrid-zones' }, { enableAdmin: false }, true).valid, true);
  assert.equal(validateProvisionStep('node', { 'prov-tier': 'hybrid-zones', 'prov-admin-user': 'admin', 'prov-admin-pass': '1234' }, { enableAdmin: true }, true).valid, false, 'short password must be blocked when enableAdmin is ON');
  assert.equal(validateProvisionStep('node', { 'prov-tier': 'hybrid-zones', 'prov-admin-user': 'admin', 'prov-admin-pass': '12345678' }, { enableAdmin: true }, true).valid, true);

  assert.equal(validateProvisionStep('repo', {}, { enableRepo: false }, false).valid, false, 'workspace_id is always required');
  assert.equal(validateProvisionStep('repo', { 'prov-ws-id': 'Bad Space' }, { enableRepo: false }, false).valid, false, 'invalid workspace_id format must be blocked');
  assert.equal(validateProvisionStep('repo', { 'prov-ws-id': 'my-ws' }, { enableRepo: true }, false).valid, false, 'repo fields required when enableRepo is ON');
  assert.equal(validateProvisionStep('repo', { 'prov-ws-id': 'my-ws', 'prov-repo-id': 'app', 'prov-repo-path': '/tmp/app' }, { enableRepo: true }, false).valid, true);

  assert.equal(validateProvisionStep('connector', {}, { enableConnector: false }, false).valid, true, 'connector OFF passes with empty fields');
  assert.equal(validateProvisionStep('connector', { 'prov-conn-name': 'gh' }, { enableConnector: true }, false).valid, false, 'connector ON requires both name and repo');
  assert.equal(validateProvisionStep('connector', { 'prov-conn-name': 'gh', 'prov-conn-repo': 'org/app' }, { enableConnector: true }, false).valid, true);
});

test('CASE-NERV-333: dynamic step numbering, unified Agent Dock (no duplicate chat), clean guide buttons, and z-index layering', () => {
  const ko = JSON.parse(read('shell-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('shell-ui/src/main/i18n/language.en.json'));
  for (const id of ['agent', 'node', 'repo', 'connector', 'endpoint', 'seats', 'stages']) {
    const key = `setup.sec.${id}.title`;
    assert.doesNotMatch(ko[key], /^\d+\.\s/, `${key} (ko) must not hardcode a leading step number`);
    assert.doesNotMatch(en[key], /^\d+\.\s/, `${key} (en) must not hardcode a leading step number`);
  }

  const js = read('shell-ui/src/main/webapp/js/25-setup-provisioning.js');
  assert.match(js, /h\.textContent\s*=\s*`\$\{stepIndex \+ 1\}\.\s*\$\{t\(stepMeta\.titleKey/, 'step cards must render dynamic 1-based numbering');
  assert.doesNotMatch(js, /provision-chat-pane/, 'duplicate inline chat pane must be removed in favor of existing #agent-dock');
  assert.doesNotMatch(js, /provision-step-tour-link/, 'duplicate banner tour button must be removed');
  assert.doesNotMatch(js, /allHelpBtn\.textContent\s*=\s*"\?\s*"/, 'top full-help button must not have redundant ? prefix');
  assert.match(js, /allHelpBtn\.onclick\s*=\s*\(\)\s*=>\s*runProvisionGuideTour\("all"/, 'top button must launch full NERV UI Guide tour');
  assert.match(js, /helpBtn\.onclick\s*=\s*\(\)\s*=>\s*runProvisionGuideTour\("step",\s*stepMeta\.id\)/, 'step ? button must launch step NERV UI Guide tour');
  assert.match(js, /await showGuideOverlay\(el,\s*\{[\s\S]*?style:\s*"spotlight"/, 'runProvisionGuideTour must invoke showGuideOverlay spotlight');
  assert.match(js, /setupDockBridge\s*=\s*\{/, 'initial setup must bridge into existing #agent-dock');

  const dockCss = read('shell-ui/src/main/webapp/css/40-agent-dock.css');
  const provCss = read('shell-ui/src/main/webapp/css/55-setup-provisioning.css');
  const dockZ = Number((dockCss.match(/\.agent-dock\s*\{[^}]*z-index:\s*(\d+)/s) || [])[1] || 0);
  const guideZ = Number((dockCss.match(/\.guide-overlay-root\s*\{[^}]*z-index:\s*(\d+)/s) || [])[1] || 0);
  const provZ = Number((provCss.match(/\.provision-overlay\s*\{[^}]*z-index:\s*(\d+)/s) || [])[1] || 0);
  assert.ok(provZ < dockZ, `provision-overlay z-index (${provZ}) must sit below .agent-dock z-index (${dockZ}) so live dock stays accessible`);
  assert.ok(guideZ > dockZ && guideZ > provZ, `guide-overlay-root z-index (${guideZ}) must be above both dock (${dockZ}) and provision-overlay (${provZ})`);
});

test('CASE-NERV-342: /workspaces/new renders rich contextual workspace guide aside and balanced 2-column compact layout', () => {
  const js = read('shell-ui/src/main/webapp/js/25-setup-provisioning.js');
  assert.match(js, /contextPane\.id\s*=\s*"provision-context-pane"/, 'provisioning wizard must render #provision-context-pane');
  assert.match(js, /asideStepCard\.id\s*=\s*"provision-aside-step"/, 'context pane must render dynamic current-step guide card');
  assert.match(js, /asideScopeCard\.id\s*=\s*"provision-aside-scope"/, 'context pane must render workspace isolation scope card');
  assert.match(js, /syncContextAside\(cur\);/, 'syncWizardView must refresh contextual step guide on step changes');

  const css = read('shell-ui/src/main/webapp/console.css');
  assert.match(css, /\.provision-split\s*\{[^}]*display:\s*grid;[^}]*grid-template-columns:/s, '.provision-split must use a 2-column grid on desktop');
  assert.match(css, /\.provision-context-pane\s*\{[^}]*position:\s*sticky;/s, '.provision-context-pane must stay sticky alongside the form on desktop');
  assert.match(css, /@media\s*\(max-width:\s*960px\)\s*\{[\s\S]*?\.provision-split\s*\{[^}]*grid-template-columns:\s*minmax\(0,\s*1fr\);/s, '.provision-split must stack cleanly on narrow/mobile viewports');

  const ko = JSON.parse(read('shell-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('shell-ui/src/main/i18n/language.en.json'));
  assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort());
  for (const key of [
    'setup.aside.stepEyebrow',
    'setup.aside.scopeTitle',
    'setup.aside.scope.reposTitle',
    'setup.aside.scope.seatsTitle',
    'setup.aside.scope.connsTitle',
    'setup.aside.scope.flowTitle',
    'setup.aside.pattern.title',
    'setup.aside.pattern.desc',
    'setup.aside.tip.repo',
    'setup.aside.tip.connector',
    'setup.aside.tip.seats',
    'setup.aside.tip.stages',
    'setup.aside.tip.review',
  ]) {
    assert.ok(ko[key] && en[key], `missing symmetric workspace guide i18n key ${key}`);
  }
});

test('CASE-NERV-343: help (?) tours start with full-section overview step across all screens and clarify optional filled vs blank behavior', () => {
  const provJs = read('shell-ui/src/main/webapp/js/25-setup-provisioning.js');
  const provMatch = provJs.match(/const PROVISION_GUIDE_SECTIONS = \[[\s\S]*?function buildProvisionGuideTourSteps\(mode, scope, currentStepId, toggles = \{\}\) \{[\s\S]*?\n  \}/);
  assert.ok(provMatch, 'buildProvisionGuideTourSteps must exist');
  const provCtx = vm.createContext({});
  vm.runInContext(`${provMatch[0]}\n__build = buildProvisionGuideTourSteps;`, provCtx);

  // Step tour starts with full-section overview, then moves to individual components
  const repoStepTour = provCtx.__build('workspace', 'step', 'repo', { enableRepo: true });
  assert.equal(repoStepTour[0].overview, true, 'provisioning step tour must start with an overview step');
  assert.equal(repoStepTour[0].selector, '.provision-section[data-section="repo"]');
  assert.ok(repoStepTour.some((s) => s.selector === '#prov-ws-name' && s.msgKey === 'setup.tour.repo.wsName'), 'optional workspace display name must be covered in tour');

  // Full tour starts with overall shell overview
  const fullWsTour = provCtx.__build('workspace', 'all', 'repo', { enableRepo: true });
  assert.equal(fullWsTour[0].overview, true);
  assert.equal(fullWsTour[0].selector, '.provision-shell');
  assert.equal(fullWsTour[0].msgKey, 'setup.tour.all.overviewWorkspace');

  // Shell-wide screen help tour covers all 9 console screens with Step 1 = #nerv-view overview
  const guideJs = read('shell-ui/src/main/webapp/js/40-ui-guide-and-modals.js');
  const screenMatch = guideJs.match(/function buildScreenHelpTourSteps\(sectionId\)\s*\{[\s\S]*?\n  \}/);
  assert.ok(screenMatch, 'buildScreenHelpTourSteps must exist in 40-ui-guide-and-modals.js');
  const screenCtx = vm.createContext({});
  vm.runInContext(`${screenMatch[0]}\n__screen = buildScreenHelpTourSteps;`, screenCtx);

  for (const screenId of ['inbox', 'cases', 'releases', 'hub', 'seats', 'agents', 'cost', 'settings', 'projects']) {
    const steps = screenCtx.__screen(screenId);
    assert.ok(steps.length >= 2, `${screenId} help tour must have overview + detail steps`);
    assert.equal(steps[0].overview, true, `${screenId} help tour step 1 must be overview`);
    assert.equal(steps[0].selector, '#nerv-view', `${screenId} help tour step 1 must spotlight #nerv-view`);
    assert.equal(steps[0].msgKey, `shell.help.${screenId}.overview`);
  }

  // Viewport clamping & overview positioning in showGuideOverlay
  assert.match(guideJs, /card\.style\.maxHeight\s*=\s*`\$\{Math\.max\(180,\s*vh - margin \* 2\)\}px`;/, 'showGuideOverlay must constrain coachmark max-height inside viewport');
  assert.match(guideJs, /const spansViewport = Boolean\(opts\.overview\)/, 'showGuideOverlay must handle full-section overview targets safely');

  // Shell header wires #page-help-tour button
  const indexHtml = read('shell-ui/src/main/webapp/index.html');
  assert.match(indexHtml, /id="page-help-tour"/, 'index.html must include #page-help-tour button in page heading');

  // KO/EN i18n symmetry & optional filled-vs-blank wording
  const ko = JSON.parse(read('shell-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('shell-ui/src/main/i18n/language.en.json'));
  assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort());
  for (const k of ['setup.tour.repo.wsName', 'setup.tour.connector.toggle', 'setup.tour.seats.inst']) {
    assert.match(ko[k], /비워둘 시|끄기/, `${k} (ko) must explain blank/off fallback behavior`);
    assert.match(en[k], /When blank|When off/i, `${k} (en) must explain blank/off fallback behavior`);
  }
});

test('CASE-NERV-340: /settings places interactive workspace provisioning button in workspace panel header with responsive layout', () => {
  const settingsJava = read('settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java');
  assert.match(settingsJava, /headerActions\.id\s*=\s*"workspace-head-actions"/, 'Settings.java must create #workspace-head-actions in workspace panel header');
  assert.match(settingsJava, /headerActions\.className\s*=\s*"access-head-actions workspace-head-actions"/, 'Settings.java must style workspace header actions consistently with access-head-actions');

  const authJs = read('shell-ui/src/main/webapp/js/20-settings-auth.js');
  assert.match(authJs, /provBtn\.className\s*=\s*"workspace-provision-btn"/, 'provisioning button must carry workspace-provision-btn class');
  assert.match(authJs, /\$\("workspace-head-actions"\)/, 'provisioning button must mount into #workspace-head-actions');
  assert.match(authJs, /headActions\.append\(provBtn\)/, 'provisioning button must append into header actions container');

  const css = read('shell-ui/src/main/webapp/console.css');
  assert.match(css, /\.workspace-config-panel\s*>\s*\.panel-head\s*\{[^}]*align-items:\s*center;/s, 'workspace panel header must vertically align title and action button');
  assert.match(css, /\.workspace-head-actions\s*\{[^}]*margin-left:\s*auto;/s, 'workspace header actions must right-align on desktop');
  assert.match(css, /@media\s*\(max-width:\s*640px\)\s*\{[\s\S]*?\.workspace-config-panel\s*>\s*\.panel-head\s*\{[^}]*flex-direction:\s*column;/s, 'workspace panel header must stack cleanly on mobile viewports');
  assert.match(css, /@media\s*\(max-width:\s*640px\)\s*\{[\s\S]*?\.workspace-head-actions\s*>\s*\.workspace-provision-btn\s*\{[^}]*width:\s*100%;/s, 'provisioning button must span cleanly without overflow on mobile');
});

test('CASE-NERV-341: md-outlined-text-field supporting-text wraps cleanly without horizontal overflow and hints stay concise', () => {
  const settingsCss = read('shell-ui/src/main/webapp/css/20-settings-and-mobile-deck.css');
  assert.doesNotMatch(
    settingsCss,
    /md-outlined-text-field:not\(\[type="textarea"\]\)\s*\{[^}]*white-space:\s*nowrap;/s,
    'md-outlined-text-field host must not inherit white-space: nowrap into supporting-text'
  );
  assert.match(
    settingsCss,
    /md-outlined-select,\s*md-filled-select,\s*md-outlined-text-field\s*\{[^}]*max-width:\s*100%;[^}]*min-width:\s*0;/s,
    'md-outlined-text-field must enforce max-width: 100% and min-width: 0'
  );

  const guardsJs = read('shell-ui/src/main/webapp/js/10-workspace-and-releases.js');
  assert.match(
    guardsJs,
    /\.supporting-text\s*\{[^}]*white-space:\s*normal !important;[^}]*overflow-wrap:\s*anywhere !important;/s,
    'Shadow DOM fieldLabelCSS must allow .supporting-text to wrap inside field bounds'
  );
  assert.match(
    guardsJs,
    /\.label\.resting,\s*\.label\.floating\s*\{[^}]*white-space:\s*nowrap !important;/s,
    'Shadow DOM fieldLabelCSS must keep resting/floating labels single-line'
  );

  const provJs = read('shell-ui/src/main/webapp/js/25-setup-provisioning.js');
  assert.match(provJs, /if \(optsField\.placeholder\) el\.setAttribute\("placeholder", optsField\.placeholder\);/, 'addText must support placeholder attribute');
  assert.match(provJs, /placeholder:\s*"commerce-api"/, 'workspace ID example must be in placeholder');
  assert.match(provJs, /placeholder:\s*t\("setup\.ph\.wsName"/, 'workspace display name example must be in placeholder');

  const ko = JSON.parse(read('shell-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('shell-ui/src/main/i18n/language.en.json'));
  for (const [k, v] of Object.entries(ko)) {
    if (!k.startsWith('setup.hint.')) continue;
    assert.ok(v.length <= 55, `${k} (ko) supporting-text should stay concise (<=55 chars), got ${v.length}: ${v}`);
    assert.doesNotMatch(v, /\(예:/, `${k} (ko) should move examples to placeholder instead of supporting-text`);
  }
  for (const [k, v] of Object.entries(en)) {
    if (!k.startsWith('setup.hint.')) continue;
    assert.ok(v.length <= 65, `${k} (en) supporting-text should stay concise (<=65 chars), got ${v.length}: ${v}`);
    assert.doesNotMatch(v, /\(e\.g\./, `${k} (en) should move examples to placeholder instead of supporting-text`);
  }
});

test('CASE-NERV-351: expanded #rail floats above .provision-overlay.is-workspace and below .agent-dock', () => {
  const shellCss = read('shell-ui/src/main/webapp/css/00-base-and-shell.css');
  const provCss = read('shell-ui/src/main/webapp/css/55-setup-provisioning.css');
  const dockCss = read('shell-ui/src/main/webapp/css/40-agent-dock.css');

  const overlayZ = Number(provCss.match(/\.provision-overlay\s*\{[^}]*z-index:\s*(\d+)/s)?.[1] || 0);
  const scrimZ = Number(shellCss.match(/body\[nav="open"\]\s+#scrim\s*\{[^}]*z-index:\s*(\d+)/s)?.[1] || 0);
  const railZ = Number(shellCss.match(/body\[nav="open"\]\s+#rail\s*\{[^}]*z-index:\s*(\d+)/s)?.[1] || 0);
  const dockZ = Number(dockCss.match(/\.agent-dock\s*\{[^}]*z-index:\s*(\d+)/s)?.[1] || 0);

  assert.ok(overlayZ > 0 && scrimZ > 0 && railZ > 0 && dockZ > 0, `expected positive z-indices, got overlay=${overlayZ}, scrim=${scrimZ}, rail=${railZ}, dock=${dockZ}`);
  assert.ok(overlayZ < scrimZ && scrimZ < railZ && railZ < dockZ, `z-index layering must satisfy overlay(${overlayZ}) < open scrim(${scrimZ}) < open rail(${railZ}) < dock(${dockZ})`);

  const core = read('shell-ui/src/main/webapp/js/00-core-routing-api.js');
  assert.match(core, /if \(existing && existing\.dataset\.mode === "workspace"\)\s*\{[\s\S]*?existing\.remove\(\);/, 'navigating away from /workspaces/new must cleanly remove #nerv-provision-overlay');
});
