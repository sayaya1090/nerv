'use strict';

const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { spawn } = require('node:child_process');

function findChrome() {
  const explicit = process.env.CHROME_BIN || process.env.NERV_CHROME_PATH;
  if (explicit) return explicit;
  return [
    '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
    '/usr/bin/google-chrome', '/usr/bin/chromium', '/usr/bin/chromium-browser',
  ].find(bin => fs.existsSync(bin));
}

// Keep startup, the WebSocket handshake and every CDP request bounded. Never
// include browser stderr, profile paths or DevTools endpoints in diagnostics.
async function withChrome(binary, run, timeout = 10000) {
  const profile = fs.mkdtempSync(path.join(os.tmpdir(), 'dep-'));
  let chrome, ws, timer, seq = 0;
  const pending = new Map();
  const grouped = process.platform !== 'win32';
  try {
    chrome = spawn(binary, [
      '--headless=new', '--no-sandbox', '--disable-gpu', '--disable-crash-reporter',
      '--remote-debugging-port=0', '--user-data-dir=' + profile, 'about:blank',
    ], { detached: grouped, stdio: ['ignore', 'ignore', 'pipe'] });
    await new Promise((resolve, reject) => {
      let tail = '', socketFailure = false;
      function fail(reason) {
        const error = new Error('Chrome ' + reason);
        reject(error);
        for (const request of pending.values()) request.reject(error);
        pending.clear();
      }
      timer = setTimeout(() => fail(ws ? 'DevTools handshake timeout' : 'DevTools startup timeout'), timeout);
      chrome.once('error', () => fail('launch failed'));
      chrome.once('exit', code => fail(socketFailure ? 'socket directory unavailable' :
        'exited before completion (exit ' + (code ?? 'signal') + ')'));
      chrome.stderr.on('data', chunk => {
        if (ws) return;
        tail = (tail + chunk).slice(-8192);
        if (tail.includes('Failed to create socket directory')) socketFailure = true;
        const match = tail.match(/DevTools listening on (ws:\/\/127\.0\.0\.1:\d+\/devtools\/browser\/[\w-]+)\s/);
        if (!match) return;
        try {
          ws = new WebSocket(match[1]);
        } catch {
          fail('DevTools connection failed');
          return;
        }
        ws.addEventListener('error', () => fail('DevTools connection failed'));
        ws.addEventListener('close', () => fail('DevTools disconnected'));
        ws.addEventListener('open', resolve, { once: true });
      });
    });
    clearTimeout(timer);
    ws.addEventListener('message', ev => {
      const m = JSON.parse(ev.data);
      const request = pending.get(m.id);
      if (!request) return;
      pending.delete(m.id);
      m.error ? request.reject(new Error('Chrome DevTools command failed')) : request.resolve(m.result);
    });
    async function send(method, params = {}, sessionId) {
      if (ws.readyState !== WebSocket.OPEN) throw new Error('Chrome DevTools disconnected');
      const id = ++seq;
      let deadline;
      try {
        return await new Promise((resolve, reject) => {
          deadline = setTimeout(() => reject(new Error('Chrome DevTools command timeout')), timeout);
          pending.set(id, {resolve, reject});
          ws.send(JSON.stringify({id, method, params, sessionId}));
        });
      } finally {
        clearTimeout(deadline);
        pending.delete(id);
      }
    }
    return await run(send);
  } finally {
    clearTimeout(timer);
    ws?.close();
    if (chrome?.pid) {
      const exited = chrome.exitCode !== null || chrome.signalCode !== null;
      const stopped = exited ? null : new Promise(resolve => chrome.once('exit', resolve));
      try {
        if (grouped) process.kill(-chrome.pid, 'SIGKILL');
        else if (!exited) chrome.kill('SIGKILL');
      } catch (err) {
        if (err.code !== 'ESRCH') throw err;
      }
      await stopped;
    }
    fs.rmSync(profile, { recursive: true, force: true, maxRetries: 3 });
  }
}

module.exports = { findChrome, withChrome };
if (require.main === module) {
  withChrome(findChrome(), send => send('Browser.getVersion')).catch(error => {
    console.error(error.message.startsWith('Chrome ') ? error.message : 'Chrome preflight failed');
    process.exitCode = 1;
  });
}
