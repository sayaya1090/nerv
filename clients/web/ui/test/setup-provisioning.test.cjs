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

test('CASE-NERV-330: wizard step models separate sequential core, fork hub, dynamic fork branches, and join review', () => {
  const src = read('shell-ui/src/main/webapp/js/25-setup-provisioning.js');
  const m = src.match(/const PROVISION_FORK_MODULES = \[[\s\S]*?function buildProvisionGuideTourSteps\(mode, scope, currentStepId, toggles = \{\}\) \{[\s\S]*?\n  \}/);
  assert.ok(m, 'wizard state helpers and buildProvisionGuideTourSteps must exist');

  const ctx = vm.createContext({});
  vm.runInContext(`${m[0]}\n__api = { getProvisionSteps, createProvisionWizardState, syncProvisionWizardSteps, stepProvisionWizard, validateProvisionStep, buildProvisionGuideTourSteps, resolveProvisionModuleForSelector };`, ctx);
  const { getProvisionSteps, createProvisionWizardState, stepProvisionWizard, validateProvisionStep, buildProvisionGuideTourSteps } = ctx.__api;

  const allSel = { repo: true, connector: true, endpoint: true, vault: true, seats: true, stages: true };
  const initSteps = Array.from(getProvisionSteps('initial', allSel), s => s.id);
  assert.deepEqual(initSteps, ['agent', 'node', 'workspace', 'modules', 'repo', 'connector', 'endpoint', 'vault', 'seats', 'stages', 'review']);

  const wsSteps = Array.from(getProvisionSteps('workspace', { repo: true, connector: true }), s => s.id);
  assert.deepEqual(wsSteps, ['workspace', 'modules', 'repo', 'connector', 'review']);

  const st = createProvisionWizardState('workspace', { repo: true, connector: true });
  assert.equal(st.index, 0);
  stepProvisionWizard(st, 'next');
  assert.equal(st.steps[st.index].id, 'modules');
  stepProvisionWizard(st, 'next');
  assert.equal(st.steps[st.index].id, 'repo');
  stepProvisionWizard(st, 'next');
  assert.equal(st.steps[st.index].id, 'connector');
  stepProvisionWizard(st, 'drop');
  assert.equal(st.skipped.connector, true);
  assert.equal(st.selectedModules.connector, false);
  assert.equal(st.steps[st.index].id, 'review');
  stepProvisionWizard(st, 'prev');
  assert.equal(st.steps[st.index].id, 'repo');
  stepProvisionWizard(st, 'goto', 'review');
  assert.equal(st.steps[st.index].id, 'review');

  const singleStepTour = buildProvisionGuideTourSteps('initial', 'step', 'workspace', { enableRepo: true });
  assert.ok(singleStepTour.length >= 2 && singleStepTour.every(t => t.stepId === 'workspace'), 'step tour must target only that step');

  const fullTour = buildProvisionGuideTourSteps('initial', 'all', 'agent', { enableRepo: true, enableSeat: true });
  assert.ok(fullTour.length >= 10, 'full initial tour must span across all active wizard steps');
  assert.ok(fullTour.some(t => t.stepId === 'review'), 'full tour must include final review step');

  // CASE-NERV-333 / CASE-NERV-352: validateProvisionStep blocks missing required fields and respects separated workspace/repo/endpoint/vault steps.
  assert.equal(validateProvisionStep('agent', {}, {}, true).valid, false, 'agent step requires bootstrap harness');
  assert.equal(validateProvisionStep('agent', { 'prov-bootstrap-harness': 'codex' }, {}, true).valid, true);

  assert.equal(validateProvisionStep('node', { 'prov-tier': 'hybrid-zones' }, { enableAdmin: false }, true).valid, true);
  assert.equal(validateProvisionStep('node', { 'prov-tier': 'hybrid-zones', 'prov-admin-user': 'admin', 'prov-admin-pass': '1234' }, { enableAdmin: true }, true).valid, false, 'short password must be blocked when enableAdmin is ON');
  assert.equal(validateProvisionStep('node', { 'prov-tier': 'hybrid-zones', 'prov-admin-user': 'admin', 'prov-admin-pass': '12345678' }, { enableAdmin: true }, true).valid, true);

  assert.equal(validateProvisionStep('workspace', {}, {}, false).valid, false, 'workspace_id is always required');
  assert.equal(validateProvisionStep('workspace', { 'prov-ws-id': 'Bad Space' }, {}, false).valid, false, 'invalid workspace_id format must be blocked');
  assert.equal(validateProvisionStep('workspace', { 'prov-ws-id': 'my-ws' }, {}, false).valid, true, 'workspace step passes with valid workspace_id alone');
  assert.equal(validateProvisionStep('modules', {}, {}, false).valid, true, 'modules fork hub is always valid even with 0 selections');

  assert.equal(validateProvisionStep('repo', {}, { enableRepo: true }, false).valid, false, 'repo fields required when repo module is selected');
  assert.equal(validateProvisionStep('repo', { 'prov-repo-id': 'app', 'prov-repo-path': '/tmp/app' }, { enableRepo: true }, false).valid, true);
  assert.equal(validateProvisionStep('repo', {}, { enableRepo: false }, false).valid, true, 'repo OFF passes with empty fields');

  assert.equal(validateProvisionStep('connector', {}, { enableConnector: false }, false).valid, true, 'connector OFF passes with empty fields');
  assert.equal(validateProvisionStep('connector', { 'prov-conn-name': 'gh' }, { enableConnector: true }, false).valid, false, 'connector ON requires both name and repo');
  assert.equal(validateProvisionStep('connector', { 'prov-conn-name': 'gh', 'prov-conn-repo': 'org/app' }, { enableConnector: true }, false).valid, true);

  assert.equal(validateProvisionStep('vault', {}, { enableVault: true }, false).valid, false, 'vault ON requires name and path');
  assert.equal(validateProvisionStep('vault', { 'prov-vault-name': 'docs', 'prov-vault-path': '~/vault' }, { enableVault: true }, false).valid, true);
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

test('CASE-NERV-342 / CASE-NERV-350: /workspaces/new keeps concise current-step guide aside without sticky scope card', () => {
  const js = read('shell-ui/src/main/webapp/js/25-setup-provisioning.js');
  assert.match(js, /contextPane\.id\s*=\s*"provision-context-pane"/, 'provisioning wizard must render #provision-context-pane');
  assert.match(js, /asideStepCard\.id\s*=\s*"provision-aside-step"/, 'context pane must render dynamic current-step guide card');
  assert.doesNotMatch(js, /provision-aside-scope/, 'persistent workspace scope card must be removed from context pane');
  assert.match(js, /syncContextAside\(cur\);/, 'syncWizardView must refresh contextual step guide on step changes');

  const css = read('shell-ui/src/main/webapp/console.css');
  assert.match(css, /\.provision-split\s*\{[^}]*display:\s*grid;[^}]*grid-template-columns:/s, '.provision-split must use a 2-column grid on desktop');
  assert.doesNotMatch(css, /\.provision-context-pane\s*\{[^}]*position:\s*sticky;/s, '.provision-context-pane must not use position: sticky');
  assert.match(css, /@media\s*\(max-width:\s*960px\)\s*\{[\s\S]*?\.provision-split\s*\{[^}]*grid-template-columns:\s*minmax\(0,\s*1fr\);/s, '.provision-split must stack cleanly on narrow/mobile viewports');

  const ko = JSON.parse(read('shell-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('shell-ui/src/main/i18n/language.en.json'));
  assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort());
  for (const key of [
    'setup.aside.stepEyebrow',
    'setup.aside.tipLabel',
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
  const provMatch = provJs.match(/const PROVISION_FORK_MODULES = \[[\s\S]*?function buildProvisionGuideTourSteps\(mode, scope, currentStepId, toggles = \{\}\) \{[\s\S]*?\n  \}/);
  assert.ok(provMatch, 'buildProvisionGuideTourSteps must exist');
  const provCtx = vm.createContext({});
  vm.runInContext(`${provMatch[0]}\n__build = buildProvisionGuideTourSteps;`, provCtx);

  // Step tour starts with full-section overview, then moves to individual components
  const wsStepTour = provCtx.__build('workspace', 'step', 'workspace', { enableRepo: true });
  assert.equal(wsStepTour[0].overview, true, 'provisioning step tour must start with an overview step');
  assert.equal(wsStepTour[0].selector, '.provision-section[data-section="workspace"]');
  assert.ok(wsStepTour.some((s) => s.selector === '#prov-ws-name' && s.msgKey === 'setup.tour.repo.wsName'), 'optional workspace display name must be covered in tour');

  // Full tour starts with overall shell overview
  const fullWsTour = provCtx.__build('workspace', 'all', 'workspace', { enableRepo: true });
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

test('CASE-NERV-352: sequential core + fork hub dynamic steps, 0-selection straight-to-review, mid-step drop, and agent auto-fill fork inclusion', () => {
  const src = read('shell-ui/src/main/webapp/js/25-setup-provisioning.js');
  const m = src.match(/const PROVISION_FORK_MODULES = \[[\s\S]*?function buildProvisionGuideTourSteps\(mode, scope, currentStepId, toggles = \{\}\) \{[\s\S]*?\n  \}/);
  assert.ok(m, 'fork wizard helpers must exist');

  const ctx = vm.createContext({});
  vm.runInContext(`${m[0]}\n__api = { PROVISION_FORK_MODULES, getProvisionSteps, createProvisionWizardState, syncProvisionWizardSteps, stepProvisionWizard, resolveProvisionModuleForSelector };`, ctx);
  const { PROVISION_FORK_MODULES, getProvisionSteps, createProvisionWizardState, syncProvisionWizardSteps, stepProvisionWizard, resolveProvisionModuleForSelector } = ctx.__api;

  // 1. Six independent fork modules
  assert.deepEqual(Array.from(PROVISION_FORK_MODULES, x => x.id), ['repo', 'connector', 'endpoint', 'vault', 'seats', 'stages']);

  // 2. 0 selected modules goes straight from modules -> review
  const zeroSteps = getProvisionSteps('workspace', {});
  assert.deepEqual(Array.from(zeroSteps, s => s.id), ['workspace', 'modules', 'review']);
  const zeroState = createProvisionWizardState('workspace', {});
  stepProvisionWizard(zeroState, 'next'); // -> modules
  stepProvisionWizard(zeroState, 'next'); // -> review directly
  assert.equal(zeroState.steps[zeroState.index].id, 'review');

  // 3. Selected modules carry forkIndex / forkTotal (1/N .. N/N) and mid-step drop removes module without validation lock
  const multiState = createProvisionWizardState('workspace', { repo: true, vault: true, stages: true });
  assert.deepEqual(Array.from(multiState.steps, s => s.id), ['workspace', 'modules', 'repo', 'vault', 'stages', 'review']);
  assert.equal(multiState.steps[2].forkIndex, 1);
  assert.equal(multiState.steps[2].forkTotal, 3);
  assert.equal(multiState.steps[3].forkIndex, 2);
  stepProvisionWizard(multiState, 'goto', 'vault');
  stepProvisionWizard(multiState, 'drop');
  assert.equal(multiState.selectedModules.vault, false);
  assert.equal(multiState.skipped.vault, true);
  assert.deepEqual(Array.from(multiState.steps, s => s.id), ['workspace', 'modules', 'repo', 'stages', 'review']);
  assert.equal(multiState.steps[multiState.index].id, 'stages', 'dropping vault must immediately advance to next selected fork step');

  // 4. Re-enabling a module dynamically inserts it back into the fork group
  syncProvisionWizardSteps(multiState, { repo: true, connector: true, stages: true }, 'stages');
  assert.deepEqual(Array.from(multiState.steps, s => s.id), ['workspace', 'modules', 'repo', 'connector', 'stages', 'review']);
  assert.equal(multiState.steps[multiState.index].id, 'stages');

  // 5. Selector-to-module mapping for nerv_ui_guide(type: "fill") auto-fork inclusion
  assert.deepEqual(JSON.parse(JSON.stringify(resolveProvisionModuleForSelector('#prov-mod-connector'))), { stepId: 'modules', moduleId: 'connector', autoEnable: false });
  assert.deepEqual(JSON.parse(JSON.stringify(resolveProvisionModuleForSelector('#prov-conn-repo'))), { stepId: 'connector', moduleId: 'connector', autoEnable: true });
  assert.deepEqual(JSON.parse(JSON.stringify(resolveProvisionModuleForSelector('#prov-vault-path'))), { stepId: 'vault', moduleId: 'vault', autoEnable: true });
  assert.deepEqual(JSON.parse(JSON.stringify(resolveProvisionModuleForSelector('#prov-ws-desc'))), { stepId: 'workspace', moduleId: '', autoEnable: false });

  // 6. Auto-fill bridge + draft inclusion + grouped stepper CSS
  assert.match(src, /window\.__nervProvisionBridge\s*=\s*\{/, 'openProvisioningModal must expose __nervProvisionBridge for nerv_ui_guide fill');
  assert.match(src, /setForkModuleSelected\("endpoint",\s*true/, 'applyDraftToForm must auto-select endpoint fork module when present in draft');
  assert.match(src, /setForkModuleSelected\("vault",\s*true/, 'applyDraftToForm must auto-select vault fork module when present in draft');

  const guideJs = read('shell-ui/src/main/webapp/js/40-ui-guide-and-modals.js');
  assert.match(guideJs, /window\.__nervProvisionBridge\.prepareForSelector\(selector\)/, 'prepareFillContext must invoke provisioning bridge for #prov-* selectors');

  const css = read('shell-ui/src/main/webapp/console.css');
  assert.match(css, /\.provision-stepper-group\.is-fork-group\s*\{/, 'console.css must style the dynamic fork branch group in stepper');
  assert.match(css, /\.provision-modules-grid\s*\{/, 'console.css must style the fork hub module cards grid');

  // 7. KO/EN i18n symmetry for fork hub cards, drop button, and stepper labels
  const ko = JSON.parse(read('shell-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('shell-ui/src/main/i18n/language.en.json'));
  assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort());
  for (const modId of ['repo', 'connector', 'endpoint', 'vault', 'seats', 'stages']) {
    for (const suffix of ['summary', 'whenOn', 'whenOff']) {
      const k = `setup.mod.${modId}.${suffix}`;
      assert.ok(ko[k] && en[k], `missing symmetric fork guide key ${k}`);
    }
  }
  for (const k of ['setup.wizard.dropModule', 'setup.wizard.notIncludedLater', 'setup.wizard.forkTag', 'setup.wizard.joinTag', 'setup.wizard.forkCount']) {
    assert.ok(ko[k] && en[k], `missing symmetric fork stepper/drop key ${k}`);
  }
});

test('CASE-NERV-353: provisioning wizard persists provisioning_harness and reuses saved agent on /workspaces/new', () => {
  const provJs = read('shell-ui/src/main/webapp/js/25-setup-provisioning.js');
  assert.match(provJs, /provisioning_harness:\s*String\(fields\["prov-bootstrap-harness"\]\?\.value \|\| selectedHarness \|\| ""\)\.trim\(\)/, 'collectPlan must submit provisioning_harness for persistence');
  assert.match(provJs, /disc\?\.provisioning_agent\?\.provisioning_harness/, 'loadDiscovery must read persisted provisioning_agent from /api/setup/discover');
  assert.match(provJs, /activateSetupDockBridge\("workspace"\)/, '/workspaces/new must reuse persisted provisioning agent in #agent-dock');
  assert.match(provJs, /refreshDockSeats\(\{incremental:\s*true\}\)/, 'deactivateSetupDockBridge must restore normal console dock seats');

  const dockJs = read('shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js');
  assert.match(dockJs, /bridge\.mode === "workspace"/, 'syncSetupDockDisplay must tailor welcome text for workspace provisioning reuse');
});

test('CASE-NERV-363: /setup supports standalone vs join_cluster start mode, invite payload parsing, and non-workspace join flow', () => {
  const src = read('shell-ui/src/main/webapp/js/25-setup-provisioning.js');
  const m = src.match(/const PROVISION_FORK_MODULES = \[[\s\S]*?function buildProvisionGuideTourSteps\(mode, scope, currentStepId, toggles = \{\}, startMode = "standalone"\) \{[\s\S]*?\n  \}/);
  assert.ok(m, 'provisioning helpers with startMode must exist');

  const ctx = vm.createContext({ Buffer });
  vm.runInContext(`${m[0]}\n__api = { parsePeerInvitePayload, getProvisionSteps, createProvisionWizardState, syncProvisionWizardSteps, validateProvisionStep, buildProvisionGuideTourSteps };`, ctx);
  const { parsePeerInvitePayload, getProvisionSteps, createProvisionWizardState, syncProvisionWizardSteps, validateProvisionStep, buildProvisionGuideTourSteps } = ctx.__api;

  // 1. Standalone vs Join Cluster step sequences
  const standaloneSteps = Array.from(getProvisionSteps('initial', { repo: true, connector: true }, 'standalone'), s => s.id);
  assert.deepEqual(standaloneSteps, ['agent', 'node', 'workspace', 'modules', 'repo', 'connector', 'review']);

  const joinSteps = Array.from(getProvisionSteps('initial', { repo: true, connector: true, seats: true, vault: true }, 'join_cluster'), s => s.id);
  assert.deepEqual(joinSteps, ['agent', 'node', 'join_cluster', 'modules', 'repo', 'seats', 'review']);

  // 2. Dynamic switching between standalone and join_cluster on node step
  const st = createProvisionWizardState('initial', { repo: true, seats: true }, 'standalone');
  syncProvisionWizardSteps(st, { repo: true, seats: true }, 'node', 'join_cluster');
  assert.equal(st.startMode, 'join_cluster');
  assert.deepEqual(Array.from(st.steps, s => s.id), ['agent', 'node', 'join_cluster', 'modules', 'repo', 'seats', 'review']);

  // 3. Invite key (nerv-peer-v1:...) and JSON payload parsing
  const sampleBundle = { v: 1, node_id: 'hub-node', url: 'https://hub.internal:9443', cert_sha256: 'a'.repeat(64), zone: 'secure', project: 'ws-team', pairing_token: 'ptok_abc123' };
  const b64url = Buffer.from(JSON.stringify(sampleBundle), 'utf8').toString('base64').replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
  const parsedKey = parsePeerInvitePayload('nerv-peer-v1:' + b64url);
  assert.equal(parsedKey.ok, true);
  assert.equal(parsedKey.bundle.url, 'https://hub.internal:9443');
  assert.equal(parsedKey.bundle.project, 'ws-team');
  assert.equal(parsedKey.bundle.pairing_token, 'ptok_abc123');

  const parsedJson = parsePeerInvitePayload(JSON.stringify(sampleBundle));
  assert.equal(parsedJson.ok, true);
  assert.equal(parsedJson.bundle.node_id, 'hub-node');
  assert.equal(parsePeerInvitePayload('invalid-string').ok, false);

  // 4. join_cluster step validation
  assert.equal(validateProvisionStep('join_cluster', {}, {}, true).valid, false);
  assert.equal(validateProvisionStep('join_cluster', { 'prov-join-invite': 'nerv-peer-v1:' + b64url }, {}, true).valid, true);
  assert.equal(validateProvisionStep('join_cluster', { 'prov-join-url': 'https://hub.internal:9443', 'prov-join-project': 'ws-team', 'prov-join-token': 'ptok_123' }, {}, true).valid, true);

  // 5. Tour steps & UI wiring & CSS
  const joinTour = buildProvisionGuideTourSteps('initial', 'step', 'join_cluster', {}, 'join_cluster');
  assert.equal(joinTour[0].overview, true);
  assert.equal(joinTour[0].selector, '.provision-section[data-section="join_cluster"]');
  assert.match(src, /prov-start-mode-join/, 'openProvisioningModal must render Join Cluster start mode card');
  assert.match(src, /join_peer:\s*\{/, 'collectPlan must attach join_peer payload in join_cluster mode');

  const css = read('shell-ui/src/main/webapp/console.css');
  assert.match(css, /\.provision-start-mode-grid\s*\{/, 'console.css must style .provision-start-mode-grid');

  // 6. KO/EN i18n symmetry
  const ko = JSON.parse(read('shell-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('shell-ui/src/main/i18n/language.en.json'));
  assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort());
  for (const k of ['setup.startMode.standalone.title', 'setup.startMode.join.title', 'setup.sec.joinCluster.title', 'setup.field.joinInvite', 'setup.join.publishSeats']) {
    assert.ok(ko[k] && en[k], `missing symmetric join_cluster i18n key ${k}`);
  }
});

test('CASE-NERV-363: /setup supports standalone vs join_cluster start mode, invite payload parsing, and non-workspace join flow', () => {
  const src = read('shell-ui/src/main/webapp/js/25-setup-provisioning.js');
  const m = src.match(/const PROVISION_FORK_MODULES = \[[\s\S]*?function buildProvisionGuideTourSteps\(mode, scope, currentStepId, toggles = \{\}, startMode = "standalone"\) \{[\s\S]*?\n  \}/);
  assert.ok(m, 'provisioning helpers with startMode must exist');

  const ctx = vm.createContext({ Buffer });
  vm.runInContext(`${m[0]}\n__api = { parsePeerInvitePayload, getProvisionSteps, createProvisionWizardState, syncProvisionWizardSteps, validateProvisionStep, buildProvisionGuideTourSteps };`, ctx);
  const { parsePeerInvitePayload, getProvisionSteps, createProvisionWizardState, syncProvisionWizardSteps, validateProvisionStep, buildProvisionGuideTourSteps } = ctx.__api;

  // 1. Standalone vs Join Cluster step sequences
  const standaloneSteps = Array.from(getProvisionSteps('initial', { repo: true, connector: true }, 'standalone'), s => s.id);
  assert.deepEqual(standaloneSteps, ['agent', 'node', 'workspace', 'modules', 'repo', 'connector', 'review']);

  const joinSteps = Array.from(getProvisionSteps('initial', { repo: true, connector: true, seats: true, vault: true }, 'join_cluster'), s => s.id);
  assert.deepEqual(joinSteps, ['agent', 'node', 'join_cluster', 'modules', 'repo', 'seats', 'review']);

  // 2. Dynamic switching between standalone and join_cluster on node step
  const st = createProvisionWizardState('initial', { repo: true, seats: true }, 'standalone');
  syncProvisionWizardSteps(st, { repo: true, seats: true }, 'node', 'join_cluster');
  assert.equal(st.startMode, 'join_cluster');
  assert.deepEqual(Array.from(st.steps, s => s.id), ['agent', 'node', 'join_cluster', 'modules', 'repo', 'seats', 'review']);

  // 3. Invite key (nerv-peer-v1:...) and JSON payload parsing
  const sampleBundle = { v: 1, node_id: 'hub-node', url: 'https://hub.internal:9443', cert_sha256: 'a'.repeat(64), zone: 'secure', project: 'ws-team', pairing_token: 'ptok_abc123' };
  const b64url = Buffer.from(JSON.stringify(sampleBundle), 'utf8').toString('base64').replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
  const parsedKey = parsePeerInvitePayload('nerv-peer-v1:' + b64url);
  assert.equal(parsedKey.ok, true);
  assert.equal(parsedKey.bundle.url, 'https://hub.internal:9443');
  assert.equal(parsedKey.bundle.project, 'ws-team');
  assert.equal(parsedKey.bundle.pairing_token, 'ptok_abc123');

  const parsedJson = parsePeerInvitePayload(JSON.stringify(sampleBundle));
  assert.equal(parsedJson.ok, true);
  assert.equal(parsedJson.bundle.node_id, 'hub-node');
  assert.equal(parsePeerInvitePayload('invalid-string').ok, false);

  // 4. join_cluster step validation
  assert.equal(validateProvisionStep('join_cluster', {}, {}, true).valid, false);
  assert.equal(validateProvisionStep('join_cluster', { 'prov-join-invite': 'nerv-peer-v1:' + b64url }, {}, true).valid, true);
  assert.equal(validateProvisionStep('join_cluster', { 'prov-join-url': 'https://hub.internal:9443', 'prov-join-project': 'ws-team', 'prov-join-token': 'ptok_123' }, {}, true).valid, true);

  // 5. Tour steps & UI wiring & CSS
  const joinTour = buildProvisionGuideTourSteps('initial', 'step', 'join_cluster', {}, 'join_cluster');
  assert.equal(joinTour[0].overview, true);
  assert.equal(joinTour[0].selector, '.provision-section[data-section="join_cluster"]');
  assert.match(src, /prov-start-mode-join/, 'openProvisioningModal must render Join Cluster start mode card');
  assert.match(src, /join_peer:\s*\{/, 'collectPlan must attach join_peer payload in join_cluster mode');

  const css = read('shell-ui/src/main/webapp/console.css');
  assert.match(css, /\.provision-start-mode-grid\s*\{/, 'console.css must style .provision-start-mode-grid');

  // 6. KO/EN i18n symmetry
  const ko = JSON.parse(read('shell-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('shell-ui/src/main/i18n/language.en.json'));
  assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort());
  for (const k of ['setup.startMode.standalone.title', 'setup.startMode.join.title', 'setup.sec.joinCluster.title', 'setup.field.joinInvite', 'setup.join.publishSeats']) {
    assert.ok(ko[k] && en[k], `missing symmetric join_cluster i18n key ${k}`);
  }
});
