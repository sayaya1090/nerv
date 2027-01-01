'use strict';

const fs = require('node:fs');
const http = require('node:http');
const { once } = require('node:events');
const os = require('node:os');
const path = require('node:path');
const { spawn } = require('node:child_process');

function findChrome() {
  const explicit = process.env.CHROME_BIN || process.env.NERV_CHROME_PATH;
  if (explicit) return explicit;
  return [
    '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
    '/Applications/Chromium.app/Contents/MacOS/Chromium',
    '/usr/bin/google-chrome', '/usr/bin/chromium', '/usr/bin/chromium-browser',
  ].find(bin => fs.existsSync(bin));
}

// Keep startup, the WebSocket handshake and every CDP request bounded. Never
// include browser stderr, profile paths or DevTools endpoints in diagnostics.
async function withChrome(binary, run, timeout = 10000, budget = Infinity) {
  const profile = fs.mkdtempSync(path.join(os.tmpdir(), 'dep-'));
  let chrome, ws, timer, seq = 0;
  const end = performance.now() + budget;
  const remaining = () => Math.max(1, Math.min(timeout, end - performance.now()));
  const pending = new Map();
  const grouped = process.platform !== 'win32';
  let failure;
  function cancel(error) {
    failure ??= error;
    for (const request of pending.values()) request.reject(failure);
    pending.clear();
  }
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
        cancel(error);
      }
      timer = setTimeout(() => fail(ws ? 'DevTools handshake timeout' : 'DevTools startup timeout'), remaining());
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
      let m;
      try { m = JSON.parse(ev.data); } catch {}
      if (!m || typeof m !== 'object') return cancel(new Error('Chrome DevTools invalid response'));
      const request = pending.get(m.id);
      if (!request) return;
      pending.delete(m.id);
      m.error || !m.result ? request.reject(new Error('Chrome ' + request.stage + ' failed')) : request.resolve(m.result);
    });
    async function send(method, params = {}, sessionId, stage = 'DevTools command') {
      if (failure) throw failure;
      if (ws.readyState !== WebSocket.OPEN) throw new Error('Chrome DevTools disconnected');
      if (performance.now() >= end) throw new Error('Chrome ' + stage + ' timeout');
      const id = ++seq;
      let deadline;
      try {
        return await new Promise((resolve, reject) => {
          deadline = setTimeout(() => cancel(new Error('Chrome ' + stage + ' timeout')), remaining());
          pending.set(id, {resolve, reject, stage});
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
    cancel(new Error('Chrome DevTools disconnected'));
    ws?.close();
    try {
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
    } finally {
      fs.rmSync(profile, { recursive: true, force: true, maxRetries: 3 });
    }
  }
}

async function withPage(binary, server, run, timeout, budget) {
  try {
    server.listen(0, '127.0.0.1');
    await once(server, 'listening');
    const base = 'http://127.0.0.1:' + server.address().port;
    return await withChrome(binary, async send => {
      await send('Browser.getVersion', {}, undefined, 'version');
      const {targetId} = await send('Target.createTarget', {url: 'about:blank'}, undefined, 'target creation');
      if (!targetId) throw new Error('Chrome target creation failed');
      const {sessionId} = await send('Target.attachToTarget', {targetId, flatten: true}, undefined, 'target attach');
      if (!sessionId) throw new Error('Chrome target attach failed');
      const cdp = (method, params, stage) => send(method, params, sessionId, stage);
      async function navigate(url, marker = 'true') {
        const nav = await cdp('Page.navigate', {url}, 'navigation');
        if (nav.errorText || nav.isDownload) throw new Error('Chrome navigation failed');
        const deadline = performance.now() + 5000;
        const expression = 'location.href === ' + JSON.stringify(url) +
          ' && document.readyState === "complete" && Boolean(' + marker + ')';
        do {
          const response = await cdp('Runtime.evaluate', {expression, returnByValue: true}, 'DOM marker');
          if (response.exceptionDetails) throw new Error('Chrome DOM marker failed');
          if (response.result?.value === true) return;
          await new Promise(resolve => setTimeout(resolve, 50));
        } while (performance.now() < deadline);
        throw new Error('Chrome DOM marker timeout');
      }
      return run(cdp, base, navigate);
    }, timeout, budget);
  } finally {
    server.close();
    server.closeAllConnections();
  }
}

async function preflight(binary, timeout = 6000) {
  const server = http.createServer((req, res) => {
    res.writeHead(200, {'Content-Type': 'text/html', 'Cache-Control': 'no-store'});
    res.end('<!doctype html><p id="drill">renderer ready</p>');
  });
  return withPage(binary, server, async (_cdp, base, navigate) => {
    await navigate(base + '/', 'document.getElementById("drill")?.textContent === "renderer ready"');
  }, timeout, 19000);
}

module.exports = { findChrome, withChrome, withPage, preflight };
if (require.main === module) {
  preflight(findChrome()).catch(error => {
    console.error(error.message.startsWith('Chrome ') ? error.message : 'Chrome preflight failed');
    process.exitCode = 1;
  });
}
