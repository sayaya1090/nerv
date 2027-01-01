'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { spawnSync } = require('node:child_process');
const { withChrome, preflight } = require('./drill-chromium.cjs');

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

function renderer(t, mode) {
  const {root, bin} = fake(t, [
    'echo "$$" > "$0.pid"',
    'echo "${6#--user-data-dir=}" > "$0.profile"',
    'echo "DevTools listening on ws://127.0.0.1:9222/devtools/browser/test" >&2',
    'exec sleep 60',
  ].join('\n'));
  const original = global.WebSocket;
  const calls = [];
  global.WebSocket = class extends EventTarget {
    static OPEN = 1;
    readyState = 1;
    constructor() {
      super();
      queueMicrotask(() => this.dispatchEvent(new Event('open')));
    }
    close() {
      this.readyState = 3;
      this.dispatchEvent(new Event('close'));
    }
    send(raw) {
      const {id, method, params} = JSON.parse(raw);
      calls.push({method, params});
      let result = {};
      if (method === 'Target.createTarget') result = {targetId: 'doc'};
      if (method === 'Target.attachToTarget') result = {sessionId: 'fixture'};
      if (method === 'Page.navigate' && mode === 'failed') result = {errorText: 'SECRET_MARKER'};
      if (method === 'Runtime.evaluate') {
        if (mode === 'hung') return;
        if (mode === 'closed') return queueMicrotask(() => this.close());
        result = {result: {value: mode !== 'missing'}};
      }
      queueMicrotask(() => this.dispatchEvent(new MessageEvent('message', {data: JSON.stringify({id, result})})));
    }
  };
  t.after(() => { global.WebSocket = original; });
  return {bin, calls, checkCleanup() {
    const pid = Number(fs.readFileSync(path.join(root, 'chrome.pid'), 'utf8'));
    assert.throws(() => process.kill(pid, 0), {code: 'ESRCH'});
    const profile = fs.readFileSync(bin + '.profile', 'utf8').trim();
    assert.match(path.basename(profile), /^dep-/);
    assert.equal(fs.existsSync(profile), false);
  }};
}

for (const [mode, failure] of [
  ['ready', null], ['missing', /^Error: Chrome DOM marker timeout$/], ['hung', /^Error: Chrome DOM marker timeout$/],
  ['closed', /^Error: Chrome DevTools disconnected$/], ['failed', /^Error: Chrome navigation failed$/],
]) {
  test('loopback preflight: ' + mode, {timeout: 9000}, async t => {
    const {bin, calls, checkCleanup} = renderer(t, mode);
    if (failure) await assert.rejects(preflight(bin, 1000), failure);
    else await preflight(bin, 1000);
    const url = calls.find(c => c.method === 'Page.navigate').params.url;
    assert.match(url, /^http:\/\/127\.0\.0\.1:\d+\/$/);
    if (mode !== 'failed') {
      const expression = calls.find(c => c.method === 'Runtime.evaluate').params.expression;
      assert.ok(expression.includes(url) && expression.includes('renderer ready'));
    }
    checkCleanup();
    await assert.rejects(fetch(url));
  });
}

test('disconnect rejects every outstanding command', {timeout: 5000}, async t => {
  const {bin, checkCleanup} = renderer(t, 'closed');
  const results = await withChrome(bin, send =>
    Promise.allSettled([send('Runtime.evaluate'), send('Runtime.evaluate')]));
  for (const result of results) {
    assert.equal(result.status, 'rejected');
    assert.match(result.reason.message, /disconnected/);
  }
  checkCleanup();
});
