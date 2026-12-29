'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const uiRoot = path.resolve(__dirname, '..');
const read = (rel) => fs.readFileSync(path.join(uiRoot, rel), 'utf8');

test('CASE-NERV-339: shouldRedirectToOnboarding redirects only empty non-dismissed nodes', () => {
  const src = read('shell-ui/src/main/webapp/js/05-core-routing-nav.js');
  const m = src.match(/function shouldRedirectToOnboarding\(menuData, dismissed\)\s*\{[\s\S]*?\n  \}/);
  assert.ok(m, 'shouldRedirectToOnboarding must exist in 05-core-routing-nav.js');
  const ctx = vm.createContext({});
  vm.runInContext(`${m[0]}\n__fn = shouldRedirectToOnboarding;`, ctx);
  const fn = ctx.__fn;

  assert.equal(fn({ onboarding: { needs_onboarding: true } }, false), true);
  assert.equal(fn({ onboarding: { needs_onboarding: true } }, true), false);
  assert.equal(fn({ onboarding: { needs_onboarding: false } }, false), false);
  assert.equal(fn(null, false), false);
});

test('CASE-NERV-339 / CASE-NERV-1203: buildOnboardingChecklist marks missing doctor as unknown and separates workspaces & connectors', () => {
  const src = read('shell-ui/src/main/webapp/js/26-setup-wizard-review.js');
  const m = src.match(/function buildOnboardingChecklist\(status = \{\}, opts = \{\}\)\s*\{[\s\S]*?\n  \}/);
  assert.ok(m, 'buildOnboardingChecklist must exist in 26-setup-wizard-review.js');

  const ctx = vm.createContext({
    t: (_k, fb) => fb || _k,
  });
  vm.runInContext(`${m[0]}\n__fn = buildOnboardingChecklist;`, ctx);
  const build = ctx.__fn;

  // Doctor result not received must stay unknown even when repos & seats exist
  const unknownDoctorItems = build({ repos_count: 2, seats_count: 2, connectors_count: 0, workspaces_count: 1 }, {});
  assert.equal(unknownDoctorItems.length, 5);
  assert.equal(unknownDoctorItems.find((i) => i.id === 'doctor').done, false);
  assert.equal(unknownDoctorItems.find((i) => i.id === 'doctor').state, 'unknown');
  assert.equal(unknownDoctorItems.find((i) => i.id === 'workspaces').done, true);
  assert.equal(unknownDoctorItems.find((i) => i.id === 'workspaces').required, false);
  assert.equal(unknownDoctorItems.find((i) => i.id === 'connectors').done, false);
  assert.equal(unknownDoctorItems.find((i) => i.id === 'connectors').required, false);

  const emptyItems = build({ repos_count: 0, seats_count: 0, connectors_count: 0, workspaces_count: 0 }, { doctorOk: false });
  assert.equal(emptyItems.length, 5);
  assert.equal(emptyItems.find((i) => i.id === 'repos').done, false);
  assert.equal(emptyItems.find((i) => i.id === 'seats').done, false);
  assert.equal(emptyItems.find((i) => i.id === 'doctor').done, false);
  assert.equal(emptyItems.find((i) => i.id === 'doctor').state, 'todo');

  const readyItems = build({ repos_count: 1, seats_count: 2, connectors_count: 1, workspaces_count: 1 }, { doctorOk: true });
  assert.equal(readyItems.find((i) => i.id === 'doctor').done, true);
  assert.equal(readyItems.find((i) => i.id === 'doctor').state, 'done');
  assert.equal(readyItems.find((i) => i.id === 'repos').done, true);
  assert.equal(readyItems.find((i) => i.id === 'seats').done, true);
  assert.equal(readyItems.find((i) => i.id === 'workspaces').done, true);
  assert.equal(readyItems.find((i) => i.id === 'connectors').done, true);
});

test('CASE-NERV-339: shell-ui wires /onboarding clean route, read-only guard, and reopen button', () => {
  const core = read('shell-ui/src/main/webapp/js/05-core-routing-nav.js');
  assert.match(core, /if \(path === "\/onboarding"\)/, 'menuPath must recognize /onboarding');
  assert.match(core, /shouldRedirectToOnboarding\(data, isOnboardingDismissed\(\)\)/, 'enter() must auto-redirect empty node to /onboarding');
  assert.match(core, /if \(menu\.id === "onboarding"\)/, 'render() must dispatch onboarding view');

  const settings = read('shell-ui/src/main/webapp/js/20-settings-auth.js');
  assert.match(settings, /open-onboarding-btn/, 'settings view must expose button to reopen /onboarding');
  assert.match(settings, /go\("\/onboarding"\)/, 'reopen button must navigate to /onboarding');

  const prov = read('shell-ui/src/main/webapp/js/26-setup-wizard-review.js');
  assert.match(prov, /if \(canAdmin\)/, 'onboarding view must gate admin-only settings fetch behind canAdmin');
  assert.match(prov, /onboarding\.readonlyNote/, 'onboarding view must display read-only notice for non-admin sessions');

  const css = read('shell-ui/src/main/webapp/css/55-setup-provisioning.css');
  assert.match(css, /\.onboarding-page\s*\{/, 'onboarding page layout styles must be defined');
  assert.match(css, /\.onboarding-workflow-grid\s*\{/, 'onboarding workflow grid styles must be defined');
});

test('CASE-NERV-339: KO/EN i18n keys for onboarding are symmetric', () => {
  const ko = JSON.parse(read('shell-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('shell-ui/src/main/i18n/language.en.json'));
  for (const key of [
    'menu.onboarding',
    'onboarding.reopenBtn',
    'onboarding.hero.title',
    'onboarding.workflow.title',
    'onboarding.zones.title',
    'onboarding.check.title',
    'onboarding.readonlyNote',
    'onboarding.check.doctor.title',
    'onboarding.check.doctor.unknownDesc',
    'onboarding.check.repos.title',
    'onboarding.check.seats.title',
    'onboarding.check.workspaces.title',
    'onboarding.check.connectors.title',
    'onboarding.check.state.unknown',
    'onboarding.check.releaseOptionalNote',
    'onboarding.check.wsConn.title',
  ]) {
    assert.ok(ko[key] && en[key], `missing symmetric onboarding i18n key ${key}`);
  }
  assert.doesNotMatch(ko['onboarding.check.seats.title'], /컴패니언\(컴패니언\)/, 'duplicate companion label must be removed in KO');
  assert.doesNotMatch(en['onboarding.check.seats.title'], /companion \(companion\)/i, 'duplicate companion label must be removed in EN');
  assert.doesNotMatch(ko['setup.sec.seats.title'], /컴패니언\(컴패니언\)/, 'duplicate companion title must be removed in KO');
});

test('CASE-NERV-351: syncOnboardingLayout hides #rail on /onboarding and /setup and restores it on console views', () => {
  const core = read('shell-ui/src/main/webapp/js/05-core-routing-nav.js');
  const m = core.match(/function syncOnboardingLayout\(rawPath = appPath\(\)\)\s*\{[\s\S]*?\n  \}/);
  assert.ok(m, 'syncOnboardingLayout must exist in 05-core-routing-nav.js');

  const classes = new Set();
  let railClosed = 0;
  let overlay = null;
  const ctx = vm.createContext({
    appPath: () => '/cases',
    $: (id) => (id === 'nerv-provision-overlay' ? overlay : null),
    document: {
      body: {
        classList: {
          toggle(cls, force) {
            if (force) classes.add(cls);
            else classes.delete(cls);
          },
        },
      },
    },
    window: {
      __nervRail: {
        close() {
          railClosed++;
        },
      },
    },
  });
  vm.runInContext(`${m[0]}\n__fn = syncOnboardingLayout;`, ctx);
  const sync = ctx.__fn;

  assert.equal(sync('/onboarding'), true);
  assert.equal(classes.has('is-onboarding-view'), true);
  assert.equal(railClosed, 1);

  assert.equal(sync('/cases'), false);
  assert.equal(classes.has('is-onboarding-view'), false);

  assert.equal(sync('/setup'), true);
  assert.equal(classes.has('is-onboarding-view'), true);
  assert.equal(railClosed, 2);

  overlay = { dataset: { mode: 'workspace' } };
  assert.equal(sync('/workspaces/new'), false);
  assert.equal(classes.has('is-onboarding-view'), false);

  overlay = { dataset: { mode: 'initial' } };
  assert.equal(sync('/'), true);
  assert.equal(classes.has('is-onboarding-view'), true);

  const shellCss = read('shell-ui/src/main/webapp/css/01-shell-layout.css') + '\n' + read('shell-ui/src/main/webapp/css/01b-base-controls.css');
  assert.match(shellCss, /body\.is-onboarding-view\s*\{[^}]*--nerv-rail-w:\s*0px;[^}]*--nerv-rail-now:\s*0px;/s, 'onboarding view must zero rail width variables');
  assert.match(shellCss, /body\.is-onboarding-view #rail,\s*body\.is-onboarding-view #scrim\s*\{[^}]*display:\s*none !important;/s, 'onboarding view must hide #rail and #scrim');
  assert.match(shellCss, /body\.is-onboarding-view #workspace\s*\{[^}]*padding-left:\s*0;/s, 'onboarding view must remove #workspace left rail padding');
});
