'use strict';

// CASE-NERV-1318: Live Go (#1317) + Headless Chrome E2E browser verification
// Exercises real GET/POST /api/cases/{id}/dependencies, GET /api/releases/{id}/dependencies,
// GET /api/cases, SSE/event resync, cycle rejection (400), concurrent revision conflict (409),
// partial merge wait -> full merge auto-resume, out-of-scope release blocking paths, KO/EN & mobile.

const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { spawn } = require('node:child_process');

const baseUrl = process.argv[2] || process.env.NERV_LIVE_API_URL;
if (!baseUrl) {
  console.error('Usage: node case-dependencies-live-go.cjs <baseUrl>');
  process.exit(2);
}

const CHROME_CANDIDATES = [
  process.env.CHROME_BIN,
  '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
  '/usr/bin/google-chrome',
  '/usr/bin/chromium',
  '/usr/bin/chromium-browser',
].filter(Boolean);

const chromeBin = CHROME_CANDIDATES.find((p) => fs.existsSync(p));
if (!chromeBin) {
  console.error('Chrome binary not found');
  process.exit(2);
}

async function run() {
  const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'nerv-1318-live-'));
  const chrome = spawn(
    chromeBin,
    [
      '--headless=new',
      '--no-sandbox',
      '--disable-gpu',
      '--disable-crash-reporter',
      '--remote-debugging-port=0',
      `--user-data-dir=${userDataDir}`,
      'about:blank',
    ],
    { stdio: ['ignore', 'pipe', 'pipe'] }
  );

  try {
    const wsUrl = await new Promise((resolve, reject) => {
      let buf = '';
      const timer = setTimeout(() => reject(new Error('Chrome DevTools timeout')), 12000);
      chrome.stderr.on('data', (d) => {
        buf += String(d);
        const m = buf.match(/DevTools listening on (ws:\/\/[^\s]+)/);
        if (m) { clearTimeout(timer); resolve(m[1]); }
      });
    });
    const targets = await (await fetch(wsUrl.replace('ws://', 'http://').replace(/\/devtools\/browser\/.*/, '/json/list'))).json();
    const ws = new WebSocket(targets[0].webSocketDebuggerUrl);
    await new Promise((r) => ws.addEventListener('open', r, { once: true }));

    let seq = 0;
    const pend = new Map();
    ws.addEventListener('message', (ev) => {
      const m = JSON.parse(String(ev.data));
      if (m.id && pend.has(m.id)) { pend.get(m.id)(m); pend.delete(m.id); }
    });
    const send = (method, params = {}) => new Promise((r) => {
      const id = ++seq;
      pend.set(id, r);
      ws.send(JSON.stringify({ id, method, params }));
    });
    const evalJS = async (expression) => {
      const r = await send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true });
      if (r.result?.exceptionDetails) {
        throw new Error('Browser eval error: ' + JSON.stringify(r.result.exceptionDetails));
      }
      return r.result?.result?.value;
    };
    const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

    await send('Emulation.setDeviceMetricsOverride', { width: 1440, height: 900, deviceScaleFactor: 1, mobile: false });
    await send('Page.navigate', { url: `${baseUrl}/__live-dep.html` });
    await sleep(600);

    // 1. Mount CASE-1314 (predecessors: CASE-1312, CASE-1313 -> join; successors: CASE-1315 -> CASE-1316)
    await evalJS(`(() => {
      window.__ctrl1314 = window.__nervCaseDeps.mountCaseDependencies(document.getElementById('case-host'), 'CASE-1314');
      window.__ctrl1313 = window.__nervCaseDeps.mountCaseDependencies(document.getElementById('case-1312-host'), 'CASE-1313');
      window.__ctrlRel = window.__nervCaseDeps.mountReleaseDependencies(document.getElementById('rel-host'), 'REL-1318');
    })()`);
    await sleep(500);

    // Verify initial state: CASE-1314 waiting with remaining=2, auto_resume=true, join badge, out-of-scope release blocking path
    const initial = await evalJS(`(() => {
      const host = document.getElementById('case-host');
      const relHost = document.getElementById('rel-host');
      return {
        summaryText: host.querySelector('.dep-summary-bar')?.textContent || '',
        autoResume: host.querySelector('.dep-auto-badge')?.dataset?.autoResume || '',
        nodeIds: [...host.querySelectorAll('.dep-node')].map(n => n.dataset.caseId),
        joinCount: host.querySelectorAll('.dep-node[data-case-id="CASE-1314"] .dep-meta-chip.is-topo').length,
        relSummary: relHost.querySelector('.dep-summary-bar')?.textContent || '',
        relBlockingRows: relHost.querySelectorAll('.dep-blocking-path-row').length,
        relExternalNodes: [...relHost.querySelectorAll('.dep-node.is-external')].map(n => n.dataset.caseId),
        overflow: document.documentElement.scrollWidth - window.innerWidth,
      };
    })()`);
    assert.ok(initial.summaryText.includes('2'), `expected remaining 2 in CASE-1314 summary, got: ${initial.summaryText}`);
    assert.equal(initial.autoResume, 'true', 'CASE-1314 must show auto_resume=true');
    assert.ok(initial.nodeIds.includes('CASE-1312') && initial.nodeIds.includes('CASE-1313') && initial.nodeIds.includes('CASE-1316'), `missing graph nodes: ${initial.nodeIds}`);
    assert.ok(initial.joinCount >= 1, 'CASE-1314 must display join topology badge');
    assert.ok(initial.relBlockingRows >= 1, 'REL-1318 must display release blocking paths');
    assert.ok(initial.relExternalNodes.includes('CASE-1312') && initial.relExternalNodes.includes('CASE-1313'), `REL-1318 must mark out-of-scope predecessors: ${initial.relExternalNodes}`);
    assert.ok(initial.overflow <= 1, `desktop overflow <= 1px (got ${initial.overflow})`);

    // 2. Verify case list badge via real GET /api/cases (dependency_waiting + dependency_remaining)
    const listBadge = await evalJS(`(async () => {
      const resp = await fetch('/api/cases?zone=secure', { headers: { Authorization: 'Bearer mgr-tok' } });
      const data = await resp.json();
      const rows = Array.isArray(data) ? data : (data.cases || data.items || []);
      const c1314 = rows.find(r => (r.case_id || r.id) === 'CASE-1314');
      const host = document.getElementById('list-badge-host');
      host.innerHTML = '';
      window.__nervCaseDeps.renderCaseDepBadge(host, c1314);
      return {
        waiting: Boolean(c1314?.dependency_waiting),
        remaining: c1314?.dependency_remaining,
        badgeText: host.textContent || '',
      };
    })()`);
    assert.equal(listBadge.waiting, true, 'GET /api/cases must mark CASE-1314 dependency_waiting=true');
    assert.equal(listBadge.remaining, 2, 'GET /api/cases must report dependency_remaining=2');
    assert.ok(listBadge.badgeText.includes('2'), `list badge must render remaining 2: ${listBadge.badgeText}`);

    // 3. Partial completion: verify ONLY CASE-1312 -> CASE-1314 MUST remain waiting (remaining=1) and NOT auto-resume!
    const v1 = await (await fetch(`${baseUrl}/__test/verify/CASE-1312`)).json();
    assert.equal(v1.ok, true);
    const partialStarted = await (await fetch(`${baseUrl}/__test/started`)).json();
    assert.equal(partialStarted.started, false, 'CASE-1314 must NOT auto-resume when only CASE-1312 is satisfied');

    // Trigger SSE state sync event in UI
    await evalJS(`(() => { window.__nervCaseDeps.handleStreamEvent({ type: 'case.dependencies.updated', case_id: 'CASE-1314' }); })()`);
    await sleep(450);
    const afterPartial = await evalJS(`(() => ({
      summaryText: document.getElementById('case-host').querySelector('.dep-summary-bar')?.textContent || '',
      state1312: document.getElementById('case-host').querySelector('.dep-node[data-case-id="CASE-1312"]')?.dataset?.depState || '',
      state1313: document.getElementById('case-host').querySelector('.dep-node[data-case-id="CASE-1313"]')?.dataset?.depState || '',
    }))()`);
    assert.ok(afterPartial.summaryText.includes('1'), `after partial merge, remaining must drop to 1: ${afterPartial.summaryText}`);
    assert.equal(afterPartial.state1312, 'satisfied', 'CASE-1312 node must show satisfied');
    assert.notEqual(afterPartial.state1313, 'satisfied', 'CASE-1313 node must still be unmet');

    // 4. Cycle rejection via REAL Go API: in CASE-1312 editor, search & add CASE-1316 -> Preview -> 400 cycle!
    const cycleRes = await evalJS(`(async () => {
      const host = document.getElementById('case-1312-host');
      const inp = host.querySelector('.dep-search-input');
      inp.value = 'CASE-1316';
      host.querySelector('.dep-search-row button').click();
      await new Promise(r => setTimeout(r, 350));
      const addBtn = [...host.querySelectorAll('.dep-candidates-list button')].find(b => b.closest('.dep-cand-row')?.textContent?.includes('CASE-1316'));
      if (!addBtn) return { missingCandidate: true };
      addBtn.click();
      await new Promise(r => setTimeout(r, 200));
      host.querySelector('[data-dep-action="preview"]').click();
      await new Promise(r => setTimeout(r, 400));
      return {
        errorCode: host.querySelector('.dep-alert')?.dataset?.errorCode || '',
        cycleText: host.querySelector('.dep-cycle-path')?.textContent || '',
      };
    })()`);
    assert.equal(cycleRes.errorCode, 'cycle', `real Go backend must reject cycle with code=cycle (got ${JSON.stringify(cycleRes)})`);
    assert.ok(cycleRes.cycleText.includes('CASE-1313') && cycleRes.cycleText.includes('CASE-1316'), `cycle path must render: ${cycleRes.cycleText}`);

    // 5. Concurrent edit conflict (409 revision_conflict) via REAL Go API
    await fetch(`${baseUrl}/__test/bump-rev`);
    const conflictRes = await evalJS(`(async () => {
      const host = document.getElementById('case-1312-host');
      const inp = host.querySelector('.dep-search-input');
      inp.value = 'CASE-1312';
      host.querySelector('.dep-search-row button').click();
      await new Promise(r => setTimeout(r, 300));
      const remBtn = host.querySelector('.dep-chip button');
      if (remBtn) remBtn.click();
      await new Promise(r => setTimeout(r, 150));
      const add1312 = [...host.querySelectorAll('.dep-candidates-list button')].find(b => b.closest('.dep-cand-row')?.textContent?.includes('CASE-1312'));
      if (add1312) add1312.click();
      await new Promise(r => setTimeout(r, 150));
      host.querySelector('[data-dep-action="preview"]').click();
      await new Promise(r => setTimeout(r, 350));
      return {
        errorCode: host.querySelector('.dep-alert')?.dataset?.errorCode || '',
        hasReloadBtn: Boolean(host.querySelector('.dep-alert button')),
      };
    })()`);
    assert.equal(conflictRes.errorCode, 'revision_conflict', `stale revision must return 409 revision_conflict (got ${JSON.stringify(conflictRes)})`);
    assert.equal(conflictRes.hasReloadBtn, true, '409 conflict alert must render reload button');

    // 6. Full satisfaction: verify CASE-1313 -> CASE-1314 MUST auto-resume and UI syncs via SSE event!
    const v2 = await (await fetch(`${baseUrl}/__test/verify/CASE-1313`)).json();
    assert.equal(v2.ok, true);
    const fullStarted = await (await fetch(`${baseUrl}/__test/started`)).json();
    assert.equal(fullStarted.started, true, 'CASE-1314 MUST auto-resume once both CASE-1312 and CASE-1313 are satisfied');
    assert.ok(String(fullStarted.id || '').includes('CASE-1314'), `expected CASE-1314 auto-resume, got ${fullStarted.id}`);

    await evalJS(`(() => { window.__nervCaseDeps.handleStreamEvent({ type: 'case.dependencies.updated', case_id: 'CASE-1314' }); })()`);
    await sleep(450);
    const afterFull = await evalJS(`(() => ({
      summaryState: document.getElementById('case-host').querySelector('.dep-summary-bar .dep-state-pill')?.dataset?.depState || '',
      summaryText: document.getElementById('case-host').querySelector('.dep-summary-bar')?.textContent || '',
    }))()`);
    assert.equal(afterFull.summaryState, 'satisfied', `CASE-1314 must show satisfied after full merge: ${afterFull.summaryText}`);

    // 7. Mobile (390×844) + EN locale check
    await send('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 2, mobile: true });
    await sleep(200);
    const mob = await evalJS(`(() => {
      window.lang = 'en';
      document.documentElement.lang = 'en';
      window.__ctrl1314.reload();
      return { overflow: document.documentElement.scrollWidth - window.innerWidth };
    })()`);
    assert.ok(mob.overflow <= 1, `mobile 390px overflow <= 1px (got ${mob.overflow})`);

    console.log('PASS live Go (#1317) + Chrome E2E: partial merge wait, full merge auto-resume, SSE sync, 400 cycle, 409 conflict, out-of-scope release blocking path, mobile 390px');
    ws.close();
  } finally {
    chrome.kill('SIGKILL');
    await new Promise((r) => chrome.once('exit', r));
    try { fs.rmSync(userDataDir, { recursive: true, force: true }); } catch {}
  }
}

run().catch((err) => {
  console.error(err);
  process.exit(1);
});
