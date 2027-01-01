'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const UI_ROOT = path.resolve(__dirname, '..');
const REPO_ROOT = path.resolve(UI_ROOT, '../../..');
const SEATS_DIR = path.join(UI_ROOT, 'seats-ui/src/main/java/dev/sayaya/nerv/seats');
const KO_PATH = path.join(UI_ROOT, 'seats-ui/src/main/i18n/language.ko.json');
const EN_PATH = path.join(UI_ROOT, 'seats-ui/src/main/i18n/language.en.json');
const PKG_PATH = path.join(__dirname, 'package.json');
const RECOVERY_DOC = path.join(REPO_ROOT, 'docs/onboarding/agent-runtime-recovery.md');

test('RuntimePluginsView distinguishes installed vs available, version, models, features, and unavailable reasons', () => {
  const src = fs.readFileSync(path.join(SEATS_DIR, 'RuntimePluginsView.java'), 'utf8');
  assert.match(src, /PREFERRED_ORDER = Arrays\.asList\("opencode", "codex", "magi"\)/);
  assert.match(src, /data-runtime-plugins-panel/);
  assert.match(src, /data-runtime-installed/);
  assert.match(src, /data-runtime-available/);
  assert.match(src, /data-runtime-status/);
  assert.match(src, /data-runtime-install-badge/);
  assert.match(src, /data-runtime-avail-badge/);
  assert.match(src, /data-runtime-version/);
  assert.match(src, /data-runtime-features/);
  assert.match(src, /data-runtime-models/);
  assert.match(src, /data-runtime-reason/);
  assert.match(src, /renderInlineRuntimeStatus/);
  assert.match(src, /appendSeatCardRuntimePluginNotice/);
});

test('Seats, SeatEditorForm, and JudgeModelsPanel integrate runtime_plugins and preserve existing selections', () => {
  const seatsSrc = fs.readFileSync(path.join(SEATS_DIR, 'Seats.java'), 'utf8');
  const formSrc = fs.readFileSync(path.join(SEATS_DIR, 'SeatEditorForm.java'), 'utf8');
  const judgeSrc = fs.readFileSync(path.join(SEATS_DIR, 'JudgeModelsPanel.java'), 'utf8');

  assert.match(seatsSrc, /RuntimePluginsView\.hasRuntimePlugins\(payload\)/);
  assert.match(seatsSrc, /panel\("runtime-plugins"/);
  assert.match(seatsSrc, /RuntimePluginsView\.appendSeatCardRuntimePluginNotice\(c, payload, curDel\)/);
  assert.match(seatsSrc, /"runtime_plugins"/);
  assert.match(seatsSrc, /RuntimePluginsView\.parsePlugin\(payload, cleanDel\)/);

  assert.match(formSrc, /new-seat-runtime-plugin-status/);
  assert.match(formSrc, /data-seat-runtime-plugin-status/);
  assert.match(formSrc, /RuntimePluginsView\.renderInlineRuntimeStatus\(provPluginStatus/);
  assert.match(formSrc, /RuntimePluginsView\.renderInlineRuntimeStatus\(editPluginStatus/);
  assert.match(formSrc, /if \(!curDel\.isEmpty\(\) && !delegateChoices\.contains\(curDel\)\) delegateChoices\.add\(0, curDel\);/);

  assert.match(judgeSrc, /RuntimePluginsView\.orderedPluginNames\(payload\)/);
  assert.match(judgeSrc, /judge-runtime-plugin-status/);
  assert.match(judgeSrc, /RuntimePluginsView\.renderInlineRuntimeStatus\(judgePluginStatus/);
});

test('seats-ui KO and EN i18n define symmetric seats.runtimePlugins.* keys', () => {
  const ko = JSON.parse(fs.readFileSync(KO_PATH, 'utf8'));
  const en = JSON.parse(fs.readFileSync(EN_PATH, 'utf8'));
  const koKeys = Object.keys(ko).filter(k => k.startsWith('seats.runtimePlugins.')).sort();
  const enKeys = Object.keys(en).filter(k => k.startsWith('seats.runtimePlugins.')).sort();

  assert.ok(koKeys.length >= 16, `expected at least 16 runtimePlugins keys, got ${koKeys.length}`);
  assert.deepEqual(koKeys, enKeys);
  for (const k of koKeys) {
    assert.ok(typeof ko[k] === 'string' && ko[k].trim().length > 0, `ko missing non-empty value for ${k}`);
    assert.ok(typeof en[k] === 'string' && en[k].trim().length > 0, `en missing non-empty value for ${k}`);
  }
});

test('runtime-plugins-browser.cjs is registered once in test and test:e2e and recovery doc exists', () => {
  const pkg = JSON.parse(fs.readFileSync(PKG_PATH, 'utf8'));
  const testHits = (pkg.scripts.test.match(/runtime-plugins-browser\.cjs/g) || []).length;
  const e2eHits = (pkg.scripts['test:e2e'].match(/runtime-plugins-browser\.cjs/g) || []).length;
  assert.equal(testHits, 1, 'runtime-plugins-browser.cjs must appear exactly once in test script');
  assert.equal(e2eHits, 1, 'runtime-plugins-browser.cjs must appear exactly once in test:e2e script');

  const doc = fs.readFileSync(RECOVERY_DOC, 'utf8');
  assert.match(doc, /opencode/i);
  assert.match(doc, /codex/i);
  assert.match(doc, /magi/i);
  assert.match(doc, /롤백/);
  assert.match(doc, /verify-agent-runtime\.sh/);
});
