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

test('CASE-NERV-330: wizard step models separate initial (7 steps) vs workspace (6 steps) and support next/prev/skip/goto', () => {
  const src = read('shell-ui/src/main/webapp/js/25-setup-provisioning.js');
  const m = src.match(/const PROVISION_GUIDE_SECTIONS = \[[\s\S]*?function buildProvisionGuideTourSteps\(mode, scope, currentStepId\) \{[\s\S]*?\n  \}/);
  assert.ok(m, 'wizard state helpers and buildProvisionGuideTourSteps must exist');

  const ctx = vm.createContext({});
  vm.runInContext(`${m[0]}\n__api = { getProvisionSteps, createProvisionWizardState, stepProvisionWizard, buildProvisionGuideTourSteps };`, ctx);
  const { getProvisionSteps, createProvisionWizardState, stepProvisionWizard, buildProvisionGuideTourSteps } = ctx.__api;

  const initSteps = Array.from(getProvisionSteps('initial'), s => s.id);
  assert.deepEqual(initSteps, ['node', 'repo', 'connector', 'endpoint', 'seats', 'stages', 'review']);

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

  const singleStepTour = buildProvisionGuideTourSteps('initial', 'step', 'repo');
  assert.ok(singleStepTour.length >= 2 && singleStepTour.every(t => t.stepId === 'repo'), 'step tour must target only that step');

  const fullTour = buildProvisionGuideTourSteps('initial', 'all', 'node');
  assert.ok(fullTour.length >= 10, 'full initial tour must span across all wizard steps');
  assert.ok(fullTour.some(t => t.stepId === 'review'), 'full tour must include final review step');
});

test('CASE-NERV-330: ? help buttons trigger NERV UI Guide showGuideOverlay above provision-overlay z-index', () => {
  const js = read('shell-ui/src/main/webapp/js/25-setup-provisioning.js');
  assert.match(js, /allHelpBtn\.onclick\s*=\s*\(\)\s*=>\s*runProvisionGuideTour\("all"/, 'top ? button must launch NERV UI Guide tour');
  assert.match(js, /helpBtn\.onclick\s*=\s*\(\)\s*=>\s*runProvisionGuideTour\("step",\s*stepMeta\.id\)/, 'step ? button must launch step NERV UI Guide tour');
  assert.match(js, /await showGuideOverlay\(el,\s*\{[\s\S]*?style:\s*"spotlight"/, 'runProvisionGuideTour must invoke showGuideOverlay spotlight');

  const dockCss = read('shell-ui/src/main/webapp/css/40-agent-dock.css');
  const provCss = read('shell-ui/src/main/webapp/css/55-setup-provisioning.css');
  const guideZ = Number((dockCss.match(/\.guide-overlay-root\s*\{[^}]*z-index:\s*(\d+)/s) || [])[1] || 0);
  const provZ = Number((provCss.match(/\.provision-overlay\s*\{[^}]*z-index:\s*(\d+)/s) || [])[1] || 0);
  assert.ok(guideZ > provZ, `guide-overlay-root z-index (${guideZ}) must be greater than provision-overlay z-index (${provZ})`);
});
