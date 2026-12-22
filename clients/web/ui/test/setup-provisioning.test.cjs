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
  ]) {
    assert.ok(ko[key] && en[key], `missing symmetric i18n key ${key}`);
  }
});
