'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { spawnSync } = require('node:child_process');
const { withChrome } = require('./drill-chromium.cjs');

function fake(t, script) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'fake-cdp-'));
  t.after(() => fs.rmSync(root, {recursive: true, force: true}));
  const bin = path.join(root, 'chrome');
  fs.writeFileSync(bin, '#!/bin/sh\n' + script, {mode: 0o700});
  return {root, bin};
}

test('dependency suite exits after Chrome exit 21, closes server and removes profile', t => {
  const {root, bin} = fake(t, 'echo "Failed to create socket directory SECRET_MARKER" >&2\nexit 21\n');
  const result = spawnSync(process.execPath, ['--test', path.join(__dirname, 'case-dependencies.test.cjs')], {
    env: {PATH: process.env.PATH, TMPDIR: root, CHROME_BIN: bin},
    encoding: 'utf8', timeout: 6000
  });
  assert.equal(result.status, 1, String(result.error));
  assert.match(result.stdout + result.stderr, /Chrome (socket directory unavailable|exited before completion \(exit 21\))/);
  assert.doesNotMatch(result.stdout + result.stderr, /SECRET_MARKER/);
  assert.deepEqual(fs.readdirSync(root), ['chrome']);
});

test('startup timeout reaps browser and child, including when child holds stderr', async t => {
  const {root, bin} = fake(t, 'sleep 60 &\necho "$$ $!" > "$0.pids"\nwait\n');
  await assert.rejects(withChrome(bin, assert.fail, 500), /DevTools startup timeout/);
  const pids = fs.readFileSync(path.join(root, 'chrome.pids'), 'utf8').trim().split(' ').map(Number);
  for (const pid of pids) {
    for (let i = 0; i < 30; i++) {
      try { process.kill(pid, 0); } catch { break; }
      await new Promise(resolve => setTimeout(resolve, 20));
    }
    assert.throws(() => process.kill(pid, 0), {code: 'ESRCH'});
  }
});

test('spawn and WebSocket errors fail without printing internal endpoints', async t => {
  const {bin} = fake(t, 'echo "DevTools listening on ws://127.0.0.1:1/devtools/browser/secret" >&2\nexec sleep 60\n');
  await assert.rejects(withChrome(bin + '-missing', assert.fail), /^Error: Chrome launch failed$/);
  await assert.rejects(withChrome(bin, assert.fail, 1500), /^Error: Chrome DevTools connection failed$/);
});
