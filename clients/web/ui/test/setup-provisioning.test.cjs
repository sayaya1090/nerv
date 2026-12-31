'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { readAllConsoleCss } = require("./read-all-css.cjs");
const { readModuleJava } = require("./_java_module_reader.cjs");
const vm = require('node:vm');

const uiRoot = path.resolve(__dirname, '..');
const read = (rel) => fs.readFileSync(path.join(uiRoot, rel), 'utf8');

test('CASE-NERV-321 / CASE-NERV-1145: PROVISION_GUIDE_SECTIONS covers all 6 sections and unused createProvisionGuideVisibility is removed', () => {
  const src = ['24-setup-wizard-model.js', '25-setup-wizard-steps.js', '25b-setup-wizard-integrations.js', '26-setup-wizard-review.js'].map(f => read('shell-ui/src/main/webapp/js/' + f)).join('\n');
  const m = src.match(/const PROVISION_GUIDE_SECTIONS = \[[\s\S]*?\n  \];/);
  assert.ok(m, 'PROVISION_GUIDE_SECTIONS must exist');
  assert.doesNotMatch(src, /function createProvisionGuideVisibility\(/, 'unused createProvisionGuideVisibility must be removed');

  const ctx = vm.createContext({});
  vm.runInContext(`${m[0]}\n__out = PROVISION_GUIDE_SECTIONS;`, ctx);
  assert.ok(ctx.__out.length >= 6, 'must cover all 6 provisioning sections');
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

  const css = readAllConsoleCss(path.resolve(__dirname, ".."));
  assert.match(css, /\.provision-split\s*\{/, 'split-view layout CSS must be assembled into console.css');
  assert.match(css, /\.provision-guide-card\s*\{/, 'inline guide card CSS must be assembled into console.css');
});

test('CASE-NERV-321: provisionModeForPath maps /workspaces/new and /setup and ignores other routes', () => {
  const src = read('shell-ui/src/main/webapp/js/05-core-routing-nav.js');
  const m = src.match(/function provisionModeForPath\(rawPath\)\s*\{[\s\S]*?\n  \}/);
  assert.ok(m, 'provisionModeForPath must exist in 05-core-routing-nav.js');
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
  const src = ['24-setup-wizard-model.js', '25-setup-wizard-steps.js', '25b-setup-wizard-integrations.js', '26-setup-wizard-review.js'].map(f => read('shell-ui/src/main/webapp/js/' + f)).join('\n');
  const m = src.match(/const PROVISION_FORK_MODULES = \[[\s\S]*?function buildProvisionGuideTourSteps\(mode, scope, currentStepId, toggles = \{\}\) \{[\s\S]*?\n  \}/);
  assert.ok(m, 'wizard state helpers and buildProvisionGuideTourSteps must exist');

  const ctx = vm.createContext({});
  vm.runInContext(`${m[0]}\n__api = { getProvisionSteps, createProvisionWizardState, syncProvisionWizardSteps, stepProvisionWizard, validateProvisionStep, buildProvisionGuideTourSteps, resolveProvisionModuleForSelector };`, ctx);
  const { getProvisionSteps, createProvisionWizardState, stepProvisionWizard, validateProvisionStep, buildProvisionGuideTourSteps } = ctx.__api;

  const allSel = { repo: true, connector: true, endpoint: true, vault: true, seats: true, stages: true };
  const initSteps = Array.from(getProvisionSteps('initial', allSel), s => s.id);
  assert.deepEqual(initSteps, ['agent', 'node', 'workspace', 'modules', 'repo', 'seats', 'connector', 'stages', 'endpoint', 'vault', 'review']);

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

  const js = ['24-setup-wizard-model.js', '25-setup-wizard-steps.js', '25b-setup-wizard-integrations.js', '26-setup-wizard-review.js'].map(f => read('shell-ui/src/main/webapp/js/' + f)).join('\n');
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
  const js = ['24-setup-wizard-model.js', '25-setup-wizard-steps.js', '25b-setup-wizard-integrations.js', '26-setup-wizard-review.js'].map(f => read('shell-ui/src/main/webapp/js/' + f)).join('\n');
  assert.match(js, /contextPane\.id\s*=\s*"provision-context-pane"/, 'provisioning wizard must render #provision-context-pane');
  assert.match(js, /asideStepCard\.id\s*=\s*"provision-aside-step"/, 'context pane must render dynamic current-step guide card');
  assert.doesNotMatch(js, /provision-aside-scope/, 'persistent workspace scope card must be removed from context pane');
  assert.match(js, /syncContextAside\(cur\);/, 'syncWizardView must refresh contextual step guide on step changes');

  const css = readAllConsoleCss(path.resolve(__dirname, ".."));
  assert.match(css, /\.provision-split\s*\{[^}]*display:\s*grid;[^}]*grid-template-columns:/s, '.provision-split must use a 2-column grid on desktop');
  assert.doesNotMatch(css, /\.provision-context-pane\s*\{[^}]*position:\s*sticky;/s, '.provision-context-pane must not use position: sticky');
  assert.match(css, /@media\s*\(max-width:\s*960px\)\s*\{[\s\S]*?\.provision-split\s*\{[^}]*grid-template-columns:\s*minmax\(0,\s*1fr\);/s, '.provision-split must stack cleanly on narrow/mobile viewports');

  const ko = JSON.parse(read('shell-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('shell-ui/src/main/i18n/language.en.json'));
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
  const provJs = ['24-setup-wizard-model.js', '25-setup-wizard-steps.js', '25b-setup-wizard-integrations.js', '26-setup-wizard-review.js'].map(f => read('shell-ui/src/main/webapp/js/' + f)).join('\n');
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
  const guideJs = read('shell-ui/src/main/webapp/js/42-ui-guide.js');
  const screenMatch = guideJs.match(/function buildScreenHelpTourSteps\(sectionId\)\s*\{[\s\S]*?\n  \}/);
  assert.ok(screenMatch, 'buildScreenHelpTourSteps must exist in 42-ui-guide.js');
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
  for (const k of ['setup.tour.repo.wsName', 'setup.tour.connector.toggle', 'setup.tour.seats.inst']) {
    assert.match(ko[k], /비워둘 시|끄기/, `${k} (ko) must explain blank/off fallback behavior`);
    assert.match(en[k], /When blank|When off/i, `${k} (en) must explain blank/off fallback behavior`);
  }
});

test('CASE-NERV-340: /settings places interactive workspace provisioning button in workspace panel header with responsive layout', () => {
  const settingsJava = readModuleJava(uiRoot, "settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java");
  assert.match(settingsJava, /headerActions\.id\s*=\s*"workspace-head-actions"/, 'Settings.java must create #workspace-head-actions in workspace panel header');
  assert.match(settingsJava, /headerActions\.className\s*=\s*"access-head-actions workspace-head-actions"/, 'Settings.java must style workspace header actions consistently with access-head-actions');

  const authJs = read('shell-ui/src/main/webapp/js/20-settings-auth.js');
  assert.match(authJs, /provBtn\.className\s*=\s*"workspace-provision-btn"/, 'provisioning button must carry workspace-provision-btn class');
  assert.match(authJs, /\$\("workspace-head-actions"\)/, 'provisioning button must mount into #workspace-head-actions');
  assert.match(authJs, /headActions\.append\(provBtn\)/, 'provisioning button must append into header actions container');

  const css = readAllConsoleCss(path.resolve(__dirname, ".."));
  assert.match(css, /\.workspace-config-panel\s*>\s*\.panel-head\s*\{[^}]*align-items:\s*center;/s, 'workspace panel header must vertically align title and action button');
  assert.match(css, /\.workspace-head-actions\s*\{[^}]*margin-left:\s*auto;/s, 'workspace header actions must right-align on desktop');
  assert.match(css, /@media\s*\(max-width:\s*640px\)\s*\{[\s\S]*?\.workspace-config-panel\s*>\s*\.panel-head\s*\{[^}]*flex-direction:\s*column;/s, 'workspace panel header must stack cleanly on mobile viewports');
  assert.match(css, /@media\s*\(max-width:\s*640px\)\s*\{[\s\S]*?\.workspace-head-actions\s*>\s*\.workspace-provision-btn\s*\{[^}]*width:\s*100%;/s, 'provisioning button must span cleanly without overflow on mobile');
});

test('CASE-NERV-341: md-outlined-text-field supporting-text wraps cleanly without horizontal overflow and hints stay concise', () => {
  const settingsCss = ['01b-base-controls.css', '20-settings-core.css', '22-mobile-deck-responsive.css', '25-settings-peers-and-routines.css'].map(f => read('shell-ui/src/main/webapp/css/' + f)).join('\n');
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

  const guardsJs = read('shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js');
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

  const provJs = ['24-setup-wizard-model.js', '25-setup-wizard-steps.js', '25b-setup-wizard-integrations.js', '26-setup-wizard-review.js'].map(f => read('shell-ui/src/main/webapp/js/' + f)).join('\n');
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
  const shellCss = read('shell-ui/src/main/webapp/css/01-shell-layout.css') + '\n' + read('shell-ui/src/main/webapp/css/01b-base-controls.css');
  const provCss = read('shell-ui/src/main/webapp/css/55-setup-provisioning.css');
  const dockCss = read('shell-ui/src/main/webapp/css/40-agent-dock.css');

  const overlayZ = Number(provCss.match(/\.provision-overlay\s*\{[^}]*z-index:\s*(\d+)/s)?.[1] || 0);
  const scrimZ = Number(shellCss.match(/body\[nav="open"\]\s+#scrim\s*\{[^}]*z-index:\s*(\d+)/s)?.[1] || 0);
  const railZ = Number(shellCss.match(/body\[nav="open"\]\s+#rail\s*\{[^}]*z-index:\s*(\d+)/s)?.[1] || 0);
  const dockZ = Number(dockCss.match(/\.agent-dock\s*\{[^}]*z-index:\s*(\d+)/s)?.[1] || 0);

  assert.ok(overlayZ > 0 && scrimZ > 0 && railZ > 0 && dockZ > 0, `expected positive z-indices, got overlay=${overlayZ}, scrim=${scrimZ}, rail=${railZ}, dock=${dockZ}`);
  assert.ok(overlayZ < scrimZ && scrimZ < railZ && railZ < dockZ, `z-index layering must satisfy overlay(${overlayZ}) < open scrim(${scrimZ}) < open rail(${railZ}) < dock(${dockZ})`);

  const core = read('shell-ui/src/main/webapp/js/05-core-routing-nav.js');
  assert.match(core, /if \(existing && existing\.dataset\.mode === "workspace"\)\s*\{[\s\S]*?existing\.remove\(\);/, 'navigating away from /workspaces/new must cleanly remove #nerv-provision-overlay');
});

test('CASE-NERV-352: sequential core + fork hub dynamic steps, 0-selection straight-to-review, mid-step drop, and agent auto-fill fork inclusion', () => {
  const src = ['24-setup-wizard-model.js', '25-setup-wizard-steps.js', '25b-setup-wizard-integrations.js', '26-setup-wizard-review.js'].map(f => read('shell-ui/src/main/webapp/js/' + f)).join('\n');
  const m = src.match(/const PROVISION_HARNESS_OPTIONS = \[[\s\S]*?function buildProvisionGuideTourSteps\(mode, scope, currentStepId, toggles = \{\}\) \{[\s\S]*?\n  \}/);
  assert.ok(m, 'fork wizard helpers must exist');

  const ctx = vm.createContext({});
  vm.runInContext(`${m[0]}\n__api = { PROVISION_FORK_MODULES, getProvisionSteps, createProvisionWizardState, syncProvisionWizardSteps, stepProvisionWizard, resolveProvisionModuleForSelector };`, ctx);
  const { PROVISION_FORK_MODULES, getProvisionSteps, createProvisionWizardState, syncProvisionWizardSteps, stepProvisionWizard, resolveProvisionModuleForSelector } = ctx.__api;

  // 1. Six independent fork modules ordered by priority & affinity (CASE-NERV-359)
  assert.deepEqual(Array.from(PROVISION_FORK_MODULES, x => x.id), ['repo', 'seats', 'connector', 'stages', 'endpoint', 'vault']);

  // 2. 0 selected modules goes straight from modules -> review
  const zeroSteps = getProvisionSteps('workspace', {});
  assert.deepEqual(Array.from(zeroSteps, s => s.id), ['workspace', 'modules', 'review']);
  const zeroState = createProvisionWizardState('workspace', {});
  stepProvisionWizard(zeroState, 'next'); // -> modules
  stepProvisionWizard(zeroState, 'next'); // -> review directly
  assert.equal(zeroState.steps[zeroState.index].id, 'review');

  // 3. Selected modules carry forkIndex / forkTotal (1/N .. N/N) and mid-step drop removes module without validation lock
  const multiState = createProvisionWizardState('initial', { repo: true, vault: true, stages: true });
  assert.deepEqual(Array.from(multiState.steps, s => s.id), ['agent', 'node', 'workspace', 'modules', 'repo', 'stages', 'vault', 'review']);
  assert.equal(multiState.steps[4].forkIndex, 1);
  assert.equal(multiState.steps[4].forkTotal, 3);
  assert.equal(multiState.steps[5].forkIndex, 2);
  stepProvisionWizard(multiState, 'goto', 'stages');
  stepProvisionWizard(multiState, 'drop');
  assert.equal(multiState.selectedModules.stages, false);
  assert.equal(multiState.skipped.stages, true);
  assert.deepEqual(Array.from(multiState.steps, s => s.id), ['agent', 'node', 'workspace', 'modules', 'repo', 'vault', 'review']);
  assert.equal(multiState.steps[multiState.index].id, 'vault', 'dropping stages must immediately advance to next selected fork step');

  // 4. Re-enabling a module dynamically inserts it back into the fork group
  syncProvisionWizardSteps(multiState, { repo: true, connector: true, stages: true }, 'stages');
  assert.deepEqual(Array.from(multiState.steps, s => s.id), ['agent', 'node', 'workspace', 'modules', 'repo', 'connector', 'stages', 'review']);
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

  const guideJs = read('shell-ui/src/main/webapp/js/42-ui-guide.js');
  assert.match(guideJs, /window\.__nervProvisionBridge\.prepareForSelector\(selector\)/, 'prepareFillContext must invoke provisioning bridge for #prov-* selectors');

  const css = readAllConsoleCss(path.resolve(__dirname, ".."));
  assert.match(css, /\.provision-stepper-group\.is-fork-group\s*\{/, 'console.css must style the dynamic fork branch group in stepper');
  assert.match(css, /\.provision-modules-grid\s*\{/, 'console.css must style the fork hub module cards grid');

  // 7. KO/EN i18n symmetry for fork hub cards, drop button, and stepper labels
  const ko = JSON.parse(read('shell-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('shell-ui/src/main/i18n/language.en.json'));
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
  const provJs = ['24-setup-wizard-model.js', '25-setup-wizard-steps.js', '25b-setup-wizard-integrations.js', '26-setup-wizard-review.js'].map(f => read('shell-ui/src/main/webapp/js/' + f)).join('\n');
  assert.match(provJs, /provisioning_harness:\s*String\(fields\["prov-bootstrap-harness"\]\?\.value \|\| (?:provState\.)?selectedHarness \|\| ""\)\.trim\(\)/, 'collectPlan must submit provisioning_harness for persistence');
  assert.match(provJs, /disc\?\.provisioning_agent\?\.provisioning_harness/, 'loadDiscovery must read persisted provisioning_agent from /api/setup/discover');
  assert.match(provJs, /activateSetupDockBridge\("workspace"\)/, '/workspaces/new must reuse persisted provisioning agent in #agent-dock');
  assert.match(provJs, /refreshDockSeats\(\{incremental:\s*true\}\)/, 'deactivateSetupDockBridge must restore normal console dock seats');

  const dockJs = read('shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js');
  assert.match(dockJs, /bridge\.mode === "workspace"/, 'syncSetupDockDisplay must tailor welcome text for workspace provisioning reuse');
});

test('CASE-NERV-359: fork hub mode scoping, 3-group priority ordering, default ON unification, multi-repo/seat validation, dropdowns, auto dry-run review UX, and reduced-motion animations', () => {
  const src = ['24-setup-wizard-model.js', '25-setup-wizard-steps.js', '25b-setup-wizard-integrations.js', '26-setup-wizard-review.js'].map(f => read('shell-ui/src/main/webapp/js/' + f)).join('\n');
  const m = src.match(/const PROVISION_HARNESS_OPTIONS = \[[\s\S]*?function buildProvisionGuideTourSteps\(mode, scope, currentStepId, toggles = \{\}\) \{[\s\S]*?\n  \}/);
  assert.ok(m, 'provisioning helpers must exist');

  const ctx = vm.createContext({});
  vm.runInContext(`${m[0]}\n__api = { PROVISION_FORK_GROUPS, PROVISION_FORK_MODULES, getForkModulesForMode, getForkGroupsForMode, getProvisionSteps, validateMultiRepos, validateMultiSeats, validateProvisionStep };`, ctx);
  const { getForkModulesForMode, getForkGroupsForMode, getProvisionSteps, validateMultiRepos, validateMultiSeats, validateProvisionStep } = ctx.__api;

  // 1. Mode scope separation: workspace = 4 modules (2 groups), initial = 6 modules (3 groups)
  assert.deepEqual(Array.from(getForkModulesForMode('workspace'), x => x.id), ['repo', 'seats', 'connector', 'stages']);
  assert.deepEqual(Array.from(getForkModulesForMode('initial'), x => x.id), ['repo', 'seats', 'connector', 'stages', 'endpoint', 'vault']);
  assert.deepEqual(Array.from(getForkGroupsForMode('workspace'), x => x.id), ['core_exec', 'automation']);
  assert.deepEqual(Array.from(getForkGroupsForMode('initial'), x => x.id), ['core_exec', 'automation', 'node_ext']);

  // Node-wide modules are excluded from workspace mode steps even if flagged
  const wsSteps = getProvisionSteps('workspace', { repo: true, seats: true, endpoint: true, vault: true });
  assert.deepEqual(Array.from(wsSteps, s => s.id), ['workspace', 'modules', 'repo', 'seats', 'review']);

  // 2. Unified default ON for repo + seats in both modes
  assert.match(src, /enableRepo:\s*true,[\s\S]*?enableSeat:\s*true,/, 'both modes must default enableRepo and enableSeat to true');
  assert.match(src, /id = "provision-node-ext-note"/, '/workspaces/new must show node-wide settings note');

  // 3. Multi-repo validation (valid, incomplete row, duplicate ID)
  assert.equal(validateMultiRepos([{ id: 'api', path: '~/api' }, { id: 'web', path: '~/web' }]).valid, true);
  const dupRepo = validateMultiRepos([{ id: 'api', path: '~/api' }, { id: 'api', path: '~/api2' }]);
  assert.equal(dupRepo.valid, false);
  assert.equal(dupRepo.errors[0].msgKey, 'setup.val.repoIdDuplicate');
  const incRepo = validateMultiRepos([{ id: 'api', path: '~/api' }, { id: 'web', path: '' }]);
  assert.equal(incRepo.valid, false);
  assert.equal(incRepo.errors[0].fieldId, 'prov-repo-path-1');

  // 4. Multi-seat validation (valid, incomplete row, duplicate ID)
  assert.equal(validateMultiSeats([{ seat_id: 'be', delegate: 'codex' }, { seat_id: 'fe', delegate: 'claude' }]).valid, true);
  const dupSeat = validateMultiSeats([{ seat_id: 'be', delegate: 'codex' }, { seat_id: 'be', delegate: 'claude' }]);
  assert.equal(dupSeat.valid, false);
  assert.equal(dupSeat.errors[0].msgKey, 'setup.val.seatIdDuplicate');
  const stepSeatErr = validateProvisionStep('seats', { __seats: [{ seat_id: 'be', delegate: 'codex' }, { seat_id: '', delegate: 'claude' }] }, { enableSeat: true }, false);
  assert.equal(stepSeatErr.valid, false);
  assert.equal(stepSeatErr.errors[0].fieldId, 'prov-seat-id-1');

  // 5. Dropdown conversions & dynamic add buttons
  assert.match(src, /addSelect\([\s\S]*?"prov-tier"/, '#prov-tier must use md-outlined-select dropdown');
  assert.match(src, /addSelect\([\s\S]*?"prov-bootstrap-harness"/, '#prov-bootstrap-harness must use md-outlined-select dropdown');
  assert.match(src, /addSelect\([\s\S]*?delKey,[\s\S]*?harnessSelectOptions\(\)/, 'seat delegate must use md-outlined-select dropdown');
  assert.match(src, /addSelect\([\s\S]*?"prov-conn-provider"/, '#prov-conn-provider must use md-outlined-select dropdown');
  assert.match(src, /id = "provision-add-repo-btn"/, 'multi-repo step must expose + Add Repository button');
  assert.match(src, /id = "provision-add-seat-btn"/, 'multi-seat step must expose + Add Agent button');

  // 6. Auto Dry-Run Review UX & Apply gating
  assert.match(src, /verifyBanner\.id = "provision-verify-banner"/, 'review step must include auto-verify status banner');
  assert.match(src, /runAutoReviewDryRun\(\)/, 'entering review step must trigger automatic dry-run');
  assert.match(src, /applyBtn\.disabled = true/, 'apply button must be disabled while verifying or on validation failure');
  assert.match(src, /provision-review-check is-ok/, 'review rows must display inline verification badges');

  // 7. Motion keyframes + prefers-reduced-motion guard in assembled console.css
  const css = readAllConsoleCss(path.resolve(__dirname, ".."));
  for (const kf of ['provision-shell-enter', 'provision-step-in-forward', 'provision-step-in-back', 'provision-step-in-drop', 'provision-card-pulse', 'provision-fork-pill-in', 'provision-badge-pop', 'provision-row-in', 'provision-check-in']) {
    assert.match(css, new RegExp(`@keyframes\\s+${kf}`), `console.css must define @keyframes ${kf}`);
  }
  assert.match(css, /@media\s*\(prefers-reduced-motion:\s*reduce\)/, 'console.css must guard provisioning animations with prefers-reduced-motion: reduce');
});

test('CASE-NERV-363: /setup supports standalone vs join_cluster start mode, invite payload parsing, and non-workspace join flow', () => {
  const src = ['24-setup-wizard-model.js', '25-setup-wizard-steps.js', '25b-setup-wizard-integrations.js', '26-setup-wizard-review.js'].map(f => read('shell-ui/src/main/webapp/js/' + f)).join('\n');
  const m = src.match(/const PROVISION_HARNESS_OPTIONS = \[[\s\S]*?function buildProvisionGuideTourSteps\(mode, scope, currentStepId, toggles = \{\}\) \{[\s\S]*?\n  \}/);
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
  const joinTour = buildProvisionGuideTourSteps('initial', 'step', 'join_cluster', { __startMode: 'join_cluster' });
  assert.equal(joinTour[0].overview, true);
  assert.equal(joinTour[0].selector, '.provision-section[data-section="join_cluster"]');
  assert.match(src, /prov-start-mode-join/, 'openProvisioningModal must render Join Cluster start mode card');
  assert.match(src, /join_peer:\s*\{/, 'collectPlan must attach join_peer payload in join_cluster mode');

  const css = readAllConsoleCss(path.resolve(__dirname, ".."));
  assert.match(css, /\.provision-start-mode-grid\s*\{/, 'console.css must style .provision-start-mode-grid');

  // 6. KO/EN i18n symmetry
  const ko = JSON.parse(read('shell-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('shell-ui/src/main/i18n/language.en.json'));
  for (const k of ['setup.startMode.standalone.title', 'setup.startMode.join.title', 'setup.sec.joinCluster.title', 'setup.field.joinInvite', 'setup.join.publishSeats']) {
    assert.ok(ko[k] && en[k], `missing symmetric join_cluster i18n key ${k}`);
  }
});

test('CASE-NERV-369: /workspaces/new and join_cluster modules guide & help tour reflect actual module counts (4 / 6 / 2)', () => {
  const src = ['24-setup-wizard-model.js', '25-setup-wizard-steps.js', '25b-setup-wizard-integrations.js', '26-setup-wizard-review.js'].map(f => read('shell-ui/src/main/webapp/js/' + f)).join('\n');
  const m = src.match(/const PROVISION_HARNESS_OPTIONS = \[[\s\S]*?function buildProvisionGuideTourSteps\(mode, scope, currentStepId, toggles = \{\}\) \{[\s\S]*?\n  \}/);
  assert.ok(m, 'provisioning helpers must exist');

  const ctx = vm.createContext({ Buffer });
  vm.runInContext(`${m[0]}\n__api = { getProvisionSteps, buildProvisionGuideTourSteps };`, ctx);
  const { getProvisionSteps, buildProvisionGuideTourSteps } = ctx.__api;

  // 1. Mode-specific modules step whatKey
  const wsModStep = getProvisionSteps('workspace', { repo: true, seats: true }).find(s => s.id === 'modules');
  assert.equal(wsModStep.whatKey, 'setup.sec.modules.whatWorkspace');

  const initStandaloneModStep = getProvisionSteps('initial', { repo: true, seats: true }, 'standalone').find(s => s.id === 'modules');
  assert.equal(initStandaloneModStep.whatKey, 'setup.sec.modules.what');

  const initJoinModStep = getProvisionSteps('initial', { repo: true, seats: true }, 'join_cluster').find(s => s.id === 'modules');
  assert.equal(initJoinModStep.whatKey, 'setup.sec.modules.whatJoin');

  // 2. Mode-specific ? tour overview msgKey
  const wsTour = buildProvisionGuideTourSteps('workspace', 'step', 'modules', {});
  assert.equal(wsTour[0].msgKey, 'setup.tour.modules.overviewWorkspace');

  const initTour = buildProvisionGuideTourSteps('initial', 'step', 'modules', { __startMode: 'standalone' });
  assert.equal(initTour[0].msgKey, 'setup.tour.modules.overview');

  const joinTour = buildProvisionGuideTourSteps('initial', 'step', 'modules', { __startMode: 'join_cluster' });
  assert.equal(joinTour[0].msgKey, 'setup.tour.modules.overviewJoin');

  // 3. Dynamic whatKey sync in syncWizardView
  assert.match(src, /const whatEl = stepWhatEls\[st\.id\];/, 'syncWizardView must keep step guide description in sync when switching startMode');

  // 4. KO/EN i18n content & symmetry
  const ko = JSON.parse(read('shell-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('shell-ui/src/main/i18n/language.en.json'));

  assert.match(ko['setup.sec.modules.whatWorkspace'], /4가지/);
  assert.doesNotMatch(ko['setup.sec.modules.whatWorkspace'], /6가지/);
  assert.match(en['setup.sec.modules.whatWorkspace'], /4 workspace-scoped/);
  assert.doesNotMatch(en['setup.sec.modules.whatWorkspace'], /6 independent/);

  assert.match(ko['setup.tour.modules.overviewWorkspace'], /4가지/);
  assert.doesNotMatch(ko['setup.tour.modules.overviewWorkspace'], /6가지/);
  assert.match(en['setup.tour.modules.overviewWorkspace'], /4 workspace-scoped/);
  assert.doesNotMatch(en['setup.tour.modules.overviewWorkspace'], /6 independent/);

  assert.match(ko['setup.sec.modules.whatJoin'], /2가지/);
  assert.match(en['setup.sec.modules.whatJoin'], /2 local resource/);
  assert.match(ko['setup.tour.modules.overviewJoin'], /2가지/);
  assert.match(en['setup.tour.modules.overviewJoin'], /2 local resource/);

  assert.doesNotMatch(ko['setup.tour.all.overviewWorkspace'], /엔드포인트|Vault/);
  assert.doesNotMatch(en['setup.tour.all.overviewWorkspace'], /endpoint|Vault/i);
});

test('CASE-NERV-370: review dry-run retry button lives in sticky footer beside apply and verify banner is status-only', () => {
  const src = ['24-setup-wizard-model.js', '25-setup-wizard-steps.js', '25b-setup-wizard-integrations.js', '26-setup-wizard-review.js'].map(f => read('shell-ui/src/main/webapp/js/' + f)).join('\n');

  // 1. Verify banner contains only icon + copy (no action wrapper / retry button)
  assert.match(src, /verifyBanner\.append\(verifyIcon,\s*verifyCopy\);/, 'verify banner must be status-only (icon + copy)');
  assert.doesNotMatch(src, /provision-verify-actions/, 'verify banner must not render .provision-verify-actions wrapper');

  // 2. Retry button is placed directly before apply button inside .provision-footer-actions
  assert.match(src, /footerRight\.append\(skipBtn,\s*nextBtn,\s*dryBtn,\s*applyBtn\);/, '#provision-dry-run-btn must be placed before #provision-apply-btn in .provision-footer-actions');

  // 3. Retry button is hidden by default and only shown on final review step
  assert.match(src, /dryBtn\.hidden\s*=\s*true;/, '#provision-dry-run-btn must start hidden');
  assert.match(src, /dryBtn\.hidden\s*=\s*!isLast;/, 'syncWizardView must toggle #provision-dry-run-btn visibility on review step only');

  // 4. Review tour still targets #provision-dry-run-btn inside overlay
  assert.match(src, /stepId:\s*"review",\s*selector:\s*"#provision-dry-run-btn"/, 'review tour must keep targeting #provision-dry-run-btn');

  // 5. CSS class mismatch resolved in assembled console.css
  const css = readAllConsoleCss(path.resolve(__dirname, ".."));
  assert.match(css, /\.provision-verify-banner\s*\{[^}]*justify-content:\s*flex-start;/, '.provision-verify-banner must align left');
  assert.match(css, /\.provision-verify-icon\s*\{/, 'console.css must define .provision-verify-icon');
  assert.match(css, /\.provision-verify-copy\s*\{[^}]*flex:\s*1;/, 'console.css must define .provision-verify-copy with flex: 1');
  assert.doesNotMatch(css, /\.provision-verify-banner-copy/, 'obsolete .provision-verify-banner-copy mismatch class must be removed');
});

test('CASE-NERV-371: /workspaces/new reuses join_cluster flow, ?mode=join deep link, and /settings shortcut', () => {
  const src = ['24-setup-wizard-model.js', '25-setup-wizard-steps.js', '25b-setup-wizard-integrations.js', '26-setup-wizard-review.js'].map(f => read('shell-ui/src/main/webapp/js/' + f)).join('\n');
  const routingSrc = read('shell-ui/src/main/webapp/js/05-core-routing-nav.js');
  const settingsJava = readModuleJava(uiRoot, "settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java");
  const m = src.match(/const PROVISION_HARNESS_OPTIONS = \[[\s\S]*?function buildProvisionGuideTourSteps\(mode, scope, currentStepId, toggles = \{\}\) \{[\s\S]*?\n  \}/);
  assert.ok(m, 'provisioning helpers must exist');

  const ctx = vm.createContext({ Buffer, URLSearchParams });
  vm.runInContext(`${m[0]}\n__api = { resolveWorkspaceStartModeFromSearch, getProvisionSteps, createProvisionWizardState, syncProvisionWizardSteps, validateProvisionStep };`, ctx);
  const { resolveWorkspaceStartModeFromSearch, getProvisionSteps, createProvisionWizardState, syncProvisionWizardSteps, validateProvisionStep } = ctx.__api;

  // 1. ?mode=join query parsing
  assert.equal(resolveWorkspaceStartModeFromSearch('?mode=join'), 'join_cluster');
  assert.equal(resolveWorkspaceStartModeFromSearch('?foo=1&mode=join_cluster'), 'join_cluster');
  assert.equal(resolveWorkspaceStartModeFromSearch(''), 'standalone');
  assert.equal(resolveWorkspaceStartModeFromSearch('?mode=standalone'), 'standalone');

  // 2. workspace mode join_cluster steps & fork filtering (only repo + seats)
  const wsJoinSteps = Array.from(getProvisionSteps('workspace', { repo: true, connector: true, seats: true, stages: true }, 'join_cluster'), s => s.id);
  assert.deepEqual(wsJoinSteps, ['join_cluster', 'modules', 'repo', 'seats', 'review']);

  const st = createProvisionWizardState('workspace', { repo: true, seats: true }, 'join_cluster');
  assert.equal(st.startMode, 'join_cluster');
  assert.deepEqual(Array.from(st.steps, s => s.id), ['join_cluster', 'modules', 'repo', 'seats', 'review']);

  // Switching back to standalone restores workspace step
  syncProvisionWizardSteps(st, { repo: true, seats: true, connector: true }, 'workspace', 'standalone');
  assert.equal(st.startMode, 'standalone');
  assert.deepEqual(Array.from(st.steps, s => s.id), ['workspace', 'modules', 'repo', 'seats', 'connector', 'review']);

  // 3. join_cluster validation works in non-initial workspace mode
  assert.equal(validateProvisionStep('join_cluster', {}, {}, false).valid, false);
  assert.equal(validateProvisionStep('join_cluster', { 'prov-join-url': 'https://hub.internal:9443', 'prov-join-project': 'ws-collab', 'prov-join-token': 'ptok_1' }, {}, false).valid, true);

  // 4. Routing handles /workspaces/new?mode=join query string
  const routeFnMatch = routingSrc.match(/function provisionModeForPath\(rawPath\) \{[\s\S]*?\n  \}/);
  assert.ok(routeFnMatch, 'provisionModeForPath must exist');
  const rCtx = vm.createContext({});
  vm.runInContext(`${routeFnMatch[0]}\n__mode = provisionModeForPath('/workspaces/new?mode=join');`, rCtx);
  assert.equal(rCtx.__mode, 'workspace');

  // 5. /settings remote peer panel exposes wizard shortcut button
  assert.match(settingsJava, /peer-join-wizard-btn/, 'Settings.java must render #peer-join-wizard-btn');
  assert.match(settingsJava, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.go\("\/workspaces\/new\?mode=join"\)/, 'Settings.java shortcut must navigate to /workspaces/new?mode=join');

  // 6. KO/EN i18n symmetry for both shell-ui and settings-ui
  const shellKo = JSON.parse(read('shell-ui/src/main/i18n/language.ko.json'));
  const shellEn = JSON.parse(read('shell-ui/src/main/i18n/language.en.json'));
  for (const k of ['setup.wsStartMode.label', 'setup.wsStartMode.standalone.title', 'setup.wsStartMode.standalone.desc', 'setup.applyJoinBtn']) {
    assert.ok(shellKo[k] && shellEn[k], `missing shell-ui symmetric i18n key ${k}`);
  }
  const setKo = JSON.parse(read('settings-ui/src/main/i18n/language.ko.json'));
  const setEn = JSON.parse(read('settings-ui/src/main/i18n/language.en.json'));
  assert.ok(setKo['settings.peersJoinWizardBtn'] && setEn['settings.peersJoinWizardBtn']);
});

test('CASE-NERV-387: /workspaces/new provisioning mode selector is only visible on first step (workspace/join_cluster)', () => {
  const src = ['24-setup-wizard-model.js', '25-setup-wizard-steps.js', '25b-setup-wizard-integrations.js', '26-setup-wizard-review.js'].map(f => read('shell-ui/src/main/webapp/js/' + f)).join('\n');
  const bundled = read('shell-ui/src/main/webapp/console.js');

  assert.match(src, /let wsModeBlock = null;/, 'wsModeBlock must be hoisted so syncWizardView can toggle its visibility');
  assert.match(src, /wsModeBlock\.id = "provision-ws-mode-block";/, 'wsModeBlock must have a stable element id');
  assert.match(
    src,
    /if \(wsModeBlock\) \{\s*wsModeBlock\.hidden = cur\.id !== "workspace" && cur\.id !== "join_cluster";\s*\}/,
    'syncWizardView must show wsModeBlock only on workspace or join_cluster first step'
  );
  assert.match(
    bundled,
    /wsModeBlock\.hidden = cur\.id !== "workspace" && cur\.id !== "join_cluster";/,
    'assembled console.js must include wsModeBlock step-gating'
  );
});

test('CASE-NERV-390: provisioning overlay locks background scroll and prevents horizontal overflow in .provision-body', () => {
  const src = ['24-setup-wizard-model.js', '25-setup-wizard-steps.js', '25b-setup-wizard-integrations.js', '26-setup-wizard-review.js'].map(f => read('shell-ui/src/main/webapp/js/' + f)).join('\n');
  const routingSrc = read('shell-ui/src/main/webapp/js/05-core-routing-nav.js');
  const bundledJs = read('shell-ui/src/main/webapp/console.js');
  const css = read('shell-ui/src/main/webapp/css/55-setup-provisioning.css');
  const bundledCss = readAllConsoleCss(path.resolve(__dirname, ".."));

  assert.match(src, /document\.body\.classList\.add\("provision-open"\);/, 'opening provisioning overlay must lock background scroll');
  assert.match(src, /document\.body\.classList\.remove\("provision-open"\);/, 'closing provisioning overlay must restore background scroll');
  assert.match(routingSrc, /document\.body\.classList\.toggle\("provision-open",\s*Boolean\(overlay\)\);/, 'syncOnboardingLayout must keep provision-open in sync with overlay presence');
  assert.match(bundledJs, /classList\.add\("provision-open"\)/, 'assembled console.js must include provision-open lock');

  assert.match(css, /body\.provision-open,\s*body\.provision-open #workspace\s*\{[^}]*overflow:\s*hidden;/s, '55-setup-provisioning.css must lock body/#workspace overflow when provision-open');
  assert.match(css, /\.provision-body\s*\{[^}]*overflow-y:\s*auto;\s*overflow-x:\s*hidden;/s, '.provision-body must allow vertical scroll only and block horizontal overflow');
  assert.match(bundledCss, /body\.provision-open,\s*body\.provision-open #workspace\s*\{[^}]*overflow:\s*hidden;/s, 'assembled console.css must include provision-open scroll lock');
  assert.match(bundledCss, /\.provision-body\s*\{[^}]*overflow-y:\s*auto;\s*overflow-x:\s*hidden;/s, 'assembled console.css must include .provision-body overflow-x: hidden');
});

test('CASE-NERV-1203: v1 stage policy validation, inactive-field omission, diagnostic mapping, and classification', () => {
  const src = ['24-setup-wizard-model.js', '25-setup-wizard-steps.js', '25b-setup-wizard-integrations.js', '26-setup-wizard-review.js']
    .map(f => read('shell-ui/src/main/webapp/js/' + f))
    .join('\n');
  const m = src.match(/const ONBOARDING_API_VERSION = 1;[\s\S]*?function classifyProvisionDiagnostic\(diag = \{\}\) \{[\s\S]*?\n  \}/);
  assert.ok(m, 'v1 onboarding helpers must exist in 24-setup-wizard-model.js');

  const ctx = vm.createContext({});
  vm.runInContext(`${m[0]}\n__api = { ONBOARDING_API_VERSION, validateMultiStages, normalizeStageSpecV1, resolveDiagnosticFieldTarget, classifyProvisionDiagnostic };`, ctx);
  const { ONBOARDING_API_VERSION, validateMultiStages, normalizeStageSpecV1, resolveDiagnosticFieldTarget, classifyProvisionDiagnostic } = ctx.__api;

  assert.equal(ONBOARDING_API_VERSION, 1);

  // 1. Explicit pr_usage and back_merge_mode required (no automatic default)
  const missingPolicies = validateMultiStages([{ project_id: 'staging', pr_usage: '', back_merge_mode: '' }]);
  assert.equal(missingPolicies.valid, false);
  assert.ok(missingPolicies.errors.some(e => e.fieldId === 'prov-stage-pr-0' && e.msgKey === 'setup.val.stagePrUsageRequired'));
  assert.ok(missingPolicies.errors.some(e => e.fieldId === 'prov-stage-bm-mode-0' && e.msgKey === 'setup.val.stageBmModeRequired'));

  // 2. forbidden only allows disabled
  const conflict = validateMultiStages([{ project_id: 'staging', pr_usage: 'forbidden', back_merge_mode: 'case' }]);
  assert.equal(conflict.valid, false);
  assert.ok(conflict.errors.some(e => e.msgKey === 'setup.val.stageForbiddenBackMerge'));
  assert.equal(validateMultiStages([{ project_id: 'staging', pr_usage: 'forbidden', back_merge_mode: 'disabled' }]).valid, true);

  // 3. actions requires workflow, ci, and check
  const actionsMissing = validateMultiStages([{ project_id: 'staging', pr_usage: 'allowed', back_merge_mode: 'actions' }]);
  assert.equal(actionsMissing.valid, false);
  assert.equal(actionsMissing.errors.length, 3);
  assert.equal(validateMultiStages([{
    project_id: 'staging', pr_usage: 'allowed', back_merge_mode: 'actions',
    back_merge_workflow: 'back-merge.yml', back_merge_ci: 'ci.yml', back_merge_check: 'pr-gate',
  }]).valid, true);

  // 4. Duplicate stage ID rejected
  const dup = validateMultiStages([
    { project_id: 'staging', pr_usage: 'allowed', back_merge_mode: 'disabled' },
    { project_id: 'staging', pr_usage: 'allowed', back_merge_mode: 'disabled' },
  ]);
  assert.equal(dup.valid, false);
  assert.ok(dup.errors.some(e => e.fieldId === 'prov-stage-id-1' && e.msgKey === 'setup.val.stageIdDuplicate'));

  // 5. normalizeStageSpecV1 omits inactive fields and never emits verification_runners
  const disabledSpec = normalizeStageSpecV1({
    project_id: 'staging', pr_usage: 'forbidden', back_merge_mode: 'disabled',
    back_merge_workflow: 'stale.yml', back_merge_ci: 'stale-ci.yml', back_merge_check: 'stale-check',
    verification_runners: ['should-not-pass'],
  }, { target_repo_id: 'catalog', ci_connector: 'github-catalog' });
  assert.equal('back_merge_method' in disabledSpec, false);
  assert.equal('back_merge_workflow' in disabledSpec, false);
  assert.equal('back_merge_ci' in disabledSpec, false);
  assert.equal('back_merge_check' in disabledSpec, false);
  assert.equal('verification_runners' in disabledSpec, false);
  assert.equal('release_policy' in disabledSpec, false);

  const actionsSpec = normalizeStageSpecV1({
    project_id: 'staging', name: 'Staging', default_branch: 'main', default_environment: 'staging',
    pr_usage: 'allowed', back_merge_mode: 'actions',
    back_merge_workflow: 'back-merge.yml', back_merge_ci: 'ci.yml', back_merge_check: 'pr-gate',
    release_policy: { post_merge_verifier: 'hub_lineage', tag: { milestone_id: 'tag-ms', workflow: 'tag.yml', version_input: 'ver', sha_input: 'sha' } },
    milestones: [{ milestone_id: 'smoke', title: 'Smoke', mode: 'ci_auto', workflow: 'ci.yml', script: 'ignored.sh' }],
  }, { target_repo_id: 'catalog', ci_connector: 'github-catalog' });
  assert.equal(actionsSpec.back_merge_method, 'merge');
  assert.equal(actionsSpec.back_merge_workflow, 'back-merge.yml');
  assert.equal(actionsSpec.release_policy.post_merge_verifier, 'hub_lineage');
  assert.equal(actionsSpec.release_policy.tag.stage_id, 'staging');
  assert.equal(actionsSpec.milestones.length, 1);
  assert.equal(actionsSpec.milestones[0].workflow, 'ci.yml');
  assert.equal('script' in actionsSpec.milestones[0], false);

  // CASE-NERV-1340: an unprotected private repository requires explicit opt-in.
  const optedIn = { project_id: 'staging', pr_usage: 'allowed', back_merge_mode: 'case', back_merge_verification: 'nerv_ci' };
  const incomplete = validateMultiStages([optedIn]);
  assert.ok(incomplete.errors.some(e => e.fieldId === 'prov-stage-bm-ci-0'));
  assert.ok(incomplete.errors.some(e => e.fieldId === 'prov-stage-bm-check-0'));
  const ci = { ...optedIn, back_merge_ci: 'ci.yml', back_merge_check: 'pr-gate' };
  assert.equal(validateMultiStages([ci]).valid, true);
  assert.equal(validateMultiStages([{ ...ci, back_merge_mode: 'actions' }]).valid, false);
  const caseSpec = normalizeStageSpecV1({ ...ci, back_merge_workflow: 'stale.yml' }, {});
  assert.equal(caseSpec.back_merge_verification, 'nerv_ci');
  assert.equal(caseSpec.back_merge_ci, 'ci.yml');
  assert.equal(caseSpec.back_merge_check, 'pr-gate');
  assert.equal(caseSpec.back_merge_workflow, undefined);
  assert.equal(normalizeStageSpecV1({ ...ci, back_merge_mode: 'disabled' }, {}).back_merge_verification, undefined);
  assert.equal(normalizeStageSpecV1({ ...ci, back_merge_verification: 'github' }, {}).back_merge_ci, undefined);
  assert.equal(normalizeStageSpecV1({ ...actionsSpec, back_merge_verification: 'nerv_ci' }, {}).back_merge_verification, 'nerv_ci');
  assert.equal(resolveDiagnosticFieldTarget('stages[1].back_merge_verification').fieldId, 'prov-stage-bm-verification-1');
  for (const code of ['branch_protected', 'nerv_ci_private_required', 'back_merge_environment_unavailable']) {
    assert.equal(classifyProvisionDiagnostic({ code, status: 'fail' }).statusKind, 'fail');
  }

  // 6. Diagnostic field path mapping (0-based)
  assert.deepEqual(JSON.parse(JSON.stringify(resolveDiagnosticFieldTarget('stages[0].back_merge_check'))), {
    stepId: 'stages', fieldId: 'prov-stage-bm-check-0', openAdvancedIndex: -1,
  });
  assert.deepEqual(JSON.parse(JSON.stringify(resolveDiagnosticFieldTarget('stages[1].project_id'))), {
    stepId: 'stages', fieldId: 'prov-stage-id-1', openAdvancedIndex: -1,
  });
  assert.deepEqual(JSON.parse(JSON.stringify(resolveDiagnosticFieldTarget('stages[1].release_policy.tag.workflow'))), {
    stepId: 'stages', fieldId: 'prov-stage-id-1', openAdvancedIndex: 1,
  });

  // 7. Diagnostic classification distinguishes pass/fail/unknown/unsupported/skipped & unknown code never assumed pass
  assert.equal(classifyProvisionDiagnostic({ code: 'unsupported_provider', status: 'unknown' }).statusKind, 'unsupported');
  assert.equal(classifyProvisionDiagnostic({ code: 'required_check_missing', status: 'fail' }).statusKind, 'fail');
  assert.equal(classifyProvisionDiagnostic({ code: 'provider_unavailable', status: 'unknown' }).statusKind, 'unknown');
  assert.equal(classifyProvisionDiagnostic({ code: 'not_applicable', status: 'skipped' }).statusKind, 'skipped');
  assert.equal(classifyProvisionDiagnostic({ code: 'ok', status: 'pass' }).statusKind, 'pass');
  assert.equal(classifyProvisionDiagnostic({ code: 'future_unrecognized_code', status: 'pass' }).statusKind, 'unknown');
});
