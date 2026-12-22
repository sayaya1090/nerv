'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const uiRoot = path.resolve(__dirname, '..');
const read = (rel) => fs.readFileSync(path.join(uiRoot, rel), 'utf8');

test('CASE-NERV-339: shouldRedirectToOnboarding redirects only empty non-dismissed nodes', () => {
  const src = read('shell-ui/src/main/webapp/js/00-core-routing-api.js');
  const m = src.match(/function shouldRedirectToOnboarding\(menuData, dismissed\)\s*\{[\s\S]*?\n  \}/);
  assert.ok(m, 'shouldRedirectToOnboarding must exist in 00-core-routing-api.js');
  const ctx = vm.createContext({});
  vm.runInContext(`${m[0]}\n__fn = shouldRedirectToOnboarding;`, ctx);
  const fn = ctx.__fn;

  assert.equal(fn({ onboarding: { needs_onboarding: true } }, false), true);
  assert.equal(fn({ onboarding: { needs_onboarding: true } }, true), false);
  assert.equal(fn({ onboarding: { needs_onboarding: false } }, false), false);
  assert.equal(fn(null, false), false);
});

test('CASE-NERV-339: buildOnboardingChecklist reflects live repo, seat, doctor, and connector state', () => {
  const src = read('shell-ui/src/main/webapp/js/25-setup-provisioning.js');
  const m = src.match(/function buildOnboardingChecklist\(status = \{\}, opts = \{\}\)\s*\{[\s\S]*?\n  \}/);
  assert.ok(m, 'buildOnboardingChecklist must exist in 25-setup-provisioning.js');

  const ctx = vm.createContext({
    t: (_k, fb) => fb || _k,
  });
  vm.runInContext(`${m[0]}\n__fn = buildOnboardingChecklist;`, ctx);
  const build = ctx.__fn;

  const emptyItems = build({ repos_count: 0, seats_count: 0, connectors_count: 0, workspaces_count: 0 }, { doctorOk: false });
  assert.equal(emptyItems.length, 4);
  assert.equal(emptyItems.find((i) => i.id === 'repos').done, false);
  assert.equal(emptyItems.find((i) => i.id === 'seats').done, false);
  assert.equal(emptyItems.find((i) => i.id === 'doctor').done, false);
  assert.equal(emptyItems.find((i) => i.id === 'workspace_connectors').required, false);

  const readyItems = build({ repos_count: 1, seats_count: 2, connectors_count: 1, workspaces_count: 1 }, { doctorOk: true });
  assert.equal(readyItems.find((i) => i.id === 'doctor').done, true);
  assert.equal(readyItems.find((i) => i.id === 'repos').done, true);
  assert.equal(readyItems.find((i) => i.id === 'seats').done, true);
  assert.equal(readyItems.find((i) => i.id === 'workspace_connectors').done, true);
});

test('CASE-NERV-339: shell-ui wires /onboarding clean route, read-only guard, and reopen button', () => {
  const core = read('shell-ui/src/main/webapp/js/00-core-routing-api.js');
  assert.match(core, /if \(path === "\/onboarding"\)/, 'menuPath must recognize /onboarding');
  assert.match(core, /shouldRedirectToOnboarding\(data, isOnboardingDismissed\(\)\)/, 'enter() must auto-redirect empty node to /onboarding');
  assert.match(core, /if \(menu\.id === "onboarding"\)/, 'render() must dispatch onboarding view');

  const settings = read('shell-ui/src/main/webapp/js/20-settings-auth.js');
  assert.match(settings, /open-onboarding-btn/, 'settings view must expose button to reopen /onboarding');
  assert.match(settings, /go\("\/onboarding"\)/, 'reopen button must navigate to /onboarding');

  const prov = read('shell-ui/src/main/webapp/js/25-setup-provisioning.js');
  assert.match(prov, /if \(canAdmin\)/, 'onboarding view must gate admin-only settings fetch behind canAdmin');
  assert.match(prov, /onboarding\.readonlyNote/, 'onboarding view must display read-only notice for non-admin sessions');

  const css = read('shell-ui/src/main/webapp/css/55-setup-provisioning.css');
  assert.match(css, /\.onboarding-page\s*\{/, 'onboarding page layout styles must be defined');
  assert.match(css, /\.onboarding-workflow-grid\s*\{/, 'onboarding workflow grid styles must be defined');
});

test('CASE-NERV-339: KO/EN i18n keys for onboarding are symmetric', () => {
  const ko = JSON.parse(read('shell-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('shell-ui/src/main/i18n/language.en.json'));
  assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort());
  for (const key of [
    'menu.onboarding',
    'onboarding.reopenBtn',
    'onboarding.hero.title',
    'onboarding.workflow.title',
    'onboarding.zones.title',
    'onboarding.check.title',
    'onboarding.readonlyNote',
    'onboarding.check.doctor.title',
    'onboarding.check.repos.title',
    'onboarding.check.seats.title',
    'onboarding.check.wsConn.title',
  ]) {
    assert.ok(ko[key] && en[key], `missing symmetric onboarding i18n key ${key}`);
  }
});
