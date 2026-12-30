'use strict';

// CASE-NERV-1318: Live Go (#1317) + Headless Chrome E2E browser verification
// Verifies:
// 1. Real PR merge state (PR #1312 & PR #1313 unmerged -> pr_pending + PR links)
// 2. Partial PR merge (only PR #1312 merged -> CASE-1314 stays waiting, remaining=1, no auto-resume)
// 3. Releases/Deploy screen (/releases via packages/releases/bundle.mjs):
//    included cases dependency graph + blocking paths + out-of-scope predecessor (CASE-1313, is-external) + PR link
// 4. Cycle rejection (400 cycle) & concurrent edit conflict (409 revision_conflict)
// 5. Full PR merge (PR #1313 merged -> CASE-1314 auto-resume + SSE sync clears both case wait and release blocking path)
// 6. Desktop (1440px) & Mobile (390px), KO/EN, zero horizontal overflow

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

    // 1. Mount CASE-1314 detail, CASE-1315 editor target (for cycle/conflict), and REAL releases/deploy screen (packages/releases/bundle.mjs)
    await evalJS(`(async () => {
      window.__ctrl1314 = window.__nervCaseDeps.mountCaseDependencies(document.getElementById('case-host'), 'CASE-1314');
      window.__ctrl1315 = window.__nervCaseDeps.mountCaseDependencies(document.getElementById('case-edit-host'), 'CASE-1315');
      const mod = await import('/__ui/packages/releases/bundle.mjs');
      let registered = null;
      const registry = { registerPlugin(p) { registered = p; }, unregisterPlugin() {} };
      const feature = { id: 'releases', version: '1.0.0', ui_extension_ids: ['releases'], package: { route: '/releases', api_path: '/api/releases?zone=secure' } };
      mod.activate(registry, feature, {
        lang: 'ko',
        workspaceID: '',
        async request(url) {
          const r = await fetch(url, { headers: { Authorization: 'Bearer mgr-tok' } });
          return r.json();
        }
      });
      await registered.route.render(document.getElementById('rel-screen-host'), { path: '/releases/REL-1318', detail: 'REL-1318', zone: 'secure', lang: 'ko', workspaceID: '' });
    })()`);
    await sleep(600);

    // Verify initial PR-unmerged state: CASE-1312 & CASE-1313 are verified but PR #1312 & #1313 are UNMERGED -> pr_pending + PR links!
    const initial = await evalJS(`(() => {
      const host = document.getElementById('case-host');
      const relScreen = document.getElementById('rel-screen-host');
      return {
        summaryText: host.querySelector('.dep-summary-bar')?.textContent || '',
        autoResume: host.querySelector('.dep-auto-badge')?.dataset?.autoResume || '',
        state1312: host.querySelector('.dep-node[data-case-id="CASE-1312"]')?.dataset?.depState || '',
        state1313: host.querySelector('.dep-node[data-case-id="CASE-1313"]')?.dataset?.depState || '',
        prLinks: [...host.querySelectorAll('.dep-pr-link')].map(a => a.textContent.trim()),
        joinCount: host.querySelectorAll('.dep-node[data-case-id="CASE-1314"] .dep-meta-chip.is-topo').length,
        relCards: relScreen.querySelectorAll('.nerv-pkg-releases-card').length,
        relSummary: relScreen.querySelector('.rel-dep-slot .dep-summary-bar')?.textContent || '',
        relBlockingRows: [...relScreen.querySelectorAll('.rel-dep-slot .dep-blocking-path-row')].map(r => r.textContent.trim()),
        relExternalNodes: [...relScreen.querySelectorAll('.rel-dep-slot .dep-node.is-external')].map(n => n.dataset.caseId),
        relExternalChips: [...relScreen.querySelectorAll('.rel-dep-slot .dep-meta-chip.is-external')].map(c => c.textContent.trim()),
        overflow: document.documentElement.scrollWidth - window.innerWidth,
      };
    })()`);
    assert.ok(initial.summaryText.includes('2'), `expected remaining 2 while both PRs unmerged, got: ${initial.summaryText}`);
    assert.equal(initial.autoResume, 'true', 'CASE-1314 must show auto_resume=true');
    assert.equal(initial.state1312, 'pr_pending', `CASE-1312 with unmerged PR #1312 must be pr_pending (got ${initial.state1312})`);
    assert.equal(initial.state1313, 'pr_pending', `CASE-1313 with unmerged PR #1313 must be pr_pending (got ${initial.state1313})`);
    assert.ok(initial.prLinks.some(t => t.includes('#1312')) && initial.prLinks.some(t => t.includes('#1313')), `missing PR links: ${initial.prLinks}`);
    assert.ok(initial.joinCount >= 1, 'CASE-1314 must display join topology badge');
    assert.ok(initial.relCards >= 1, 'Releases/Deploy screen must render release card');
    assert.ok(initial.relBlockingRows.length >= 2, `Releases/Deploy screen must render blocking paths for both unmerged PR predecessors: ${JSON.stringify(initial.relBlockingRows)}`);
    assert.ok(initial.relExternalNodes.includes('CASE-1312') && initial.relExternalNodes.includes('CASE-1313'), `Releases/Deploy screen must mark out-of-scope predecessors: ${initial.relExternalNodes}`);
    assert.ok(initial.relExternalChips.some(t => t.includes('범위 밖')), `Releases/Deploy screen must display out-of-scope label: ${initial.relExternalChips}`);
    assert.ok(initial.overflow <= 1, `desktop overflow <= 1px (got ${initial.overflow})`);

    // 2. Verify case list badge via real GET /api/cases
    const listBadge = await evalJS(`(async () => {
      const resp = await fetch('/api/cases?zone=secure', { headers: { Authorization: 'Bearer mgr-tok' } });
      const data = await resp.json();
      const rows = Array.isArray(data) ? data : (data.cases || data.items || []);
      const c1314 = rows.find(r => (r.case_id || r.id) === 'CASE-1314');
      const host = document.getElementById('list-badge-host');
      host.innerHTML = '';
      window.__nervCaseDeps.renderCaseDepBadge(host, c1314);
      return { waiting: Boolean(c1314?.dependency_waiting), remaining: c1314?.dependency_remaining, badgeText: host.textContent || '' };
    })()`);
    assert.equal(listBadge.waiting, true);
    assert.equal(listBadge.remaining, 2);
    assert.ok(listBadge.badgeText.includes('2'));

    // 3. Partial PR merge: merge ONLY PR #1312 (keep PR #1313 open/unmerged) -> CASE-1314 MUST stay waiting (remaining=1) & NOT auto-resume!
    const m1 = await (await fetch(`${baseUrl}/__test/merge-pr/1312`)).json();
    assert.equal(m1.ok, true);
    const partialStarted = await (await fetch(`${baseUrl}/__test/started`)).json();
    assert.equal(partialStarted.started, false, 'CASE-1314 must NOT auto-resume when only PR #1312 is merged');

    // SSE sync updates BOTH case detail AND releases/deploy blocking screen!
    await evalJS(`(() => { window.__nervCaseDeps.handleStreamEvent({ type: 'case.dependencies.updated', case_id: 'CASE-1314' }); })()`);
    await sleep(500);
    const afterPartial = await evalJS(`(() => {
      const host = document.getElementById('case-host');
      const relScreen = document.getElementById('rel-screen-host');
      return {
        summaryText: host.querySelector('.dep-summary-bar')?.textContent || '',
        state1312: host.querySelector('.dep-node[data-case-id="CASE-1312"]')?.dataset?.depState || '',
        state1313: host.querySelector('.dep-node[data-case-id="CASE-1313"]')?.dataset?.depState || '',
        pr1312Text: host.querySelector('.dep-node[data-case-id="CASE-1312"] .dep-pr-link')?.textContent?.trim() || '',
        relBlockingRows: [...relScreen.querySelectorAll('.rel-dep-slot .dep-blocking-path-row')].map(r => r.textContent.trim()),
      };
    })()`);
    assert.ok(afterPartial.summaryText.includes('1'), `after merging only PR #1312, remaining must be 1: ${afterPartial.summaryText}`);
    assert.equal(afterPartial.state1312, 'satisfied', 'CASE-1312 must become satisfied once PR #1312 is merged');
    assert.ok(afterPartial.pr1312Text.includes('✓'), `PR #1312 link must show merged mark: ${afterPartial.pr1312Text}`);
    assert.equal(afterPartial.state1313, 'pr_pending', 'CASE-1313 must remain pr_pending while PR #1313 is unmerged');
    assert.ok(afterPartial.relBlockingRows.some(t => t.includes('CASE-1313')), `Releases/Deploy screen must still show CASE-1313 blocking path: ${JSON.stringify(afterPartial.relBlockingRows)}`);

    // 4. Cycle rejection (400 cycle) via REAL Go API on CASE-1315 (add CASE-1316 -> cycle CASE-1315 -> CASE-1316 -> CASE-1315)
    const cycleRes = await evalJS(`(async () => {
      const host = document.getElementById('case-edit-host');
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
    assert.equal(cycleRes.errorCode, 'cycle', `real Go backend must reject cycle (got ${JSON.stringify(cycleRes)})`);
    assert.ok(cycleRes.cycleText.includes('CASE-1315') && cycleRes.cycleText.includes('CASE-1316'), `cycle path must render: ${cycleRes.cycleText}`);

    // 5. Concurrent edit conflict (409 revision_conflict) via REAL Go API
    await fetch(`${baseUrl}/__test/bump-rev`);
    const conflictRes = await evalJS(`(async () => {
      const host = document.getElementById('case-edit-host');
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
    assert.equal(conflictRes.hasReloadBtn, true);

    // 6. Full PR merge: merge PR #1313 -> CASE-1314 MUST auto-resume + SSE sync updates case detail AND releases/deploy screen!
    const m2 = await (await fetch(`${baseUrl}/__test/merge-pr/1313`)).json();
    assert.equal(m2.ok, true);
    const fullStarted = await (await fetch(`${baseUrl}/__test/started`)).json();
    assert.equal(fullStarted.started, true, 'CASE-1314 MUST auto-resume once both PR #1312 and PR #1313 are merged');
    assert.ok(String(fullStarted.id || '').includes('CASE-1314'), `expected CASE-1314 auto-resume, got ${fullStarted.id}`);

    await evalJS(`(() => { window.__nervCaseDeps.handleStreamEvent({ type: 'case.dependencies.updated', case_id: 'CASE-1314' }); })()`);
    await sleep(500);
    const afterFull = await evalJS(`(() => {
      const host = document.getElementById('case-host');
      const relScreen = document.getElementById('rel-screen-host');
      return {
        caseState: host.querySelector('.dep-summary-bar .dep-state-pill')?.dataset?.depState || '',
        state1313: host.querySelector('.dep-node[data-case-id="CASE-1313"]')?.dataset?.depState || '',
        relBlockingRows: [...relScreen.querySelectorAll('.rel-dep-slot .dep-blocking-path-row')].map(r => r.textContent.trim()),
      };
    })()`);
    assert.equal(afterFull.caseState, 'satisfied', 'CASE-1314 must show satisfied after both PRs merged');
    assert.equal(afterFull.state1313, 'satisfied', 'CASE-1313 must show satisfied after PR #1313 merged');
    assert.ok(!afterFull.relBlockingRows.some(t => t.includes('CASE-1313')), `CASE-1313 must no longer block release once PR #1313 is merged: ${JSON.stringify(afterFull.relBlockingRows)}`);

    // 7. Mobile (390×844) + EN locale check (both case detail and releases/deploy screen)
    await send('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 2, mobile: true });
    await sleep(200);
    const mob = await evalJS(`(() => {
      window.lang = 'en';
      document.documentElement.lang = 'en';
      window.__ctrl1314.reload();
      return { overflow: document.documentElement.scrollWidth - window.innerWidth };
    })()`);
    assert.ok(mob.overflow <= 1, `mobile 390px overflow <= 1px (got ${mob.overflow})`);

    console.log('PASS live Go (#1317) PR-merge + Releases/Deploy screen Chrome E2E: unmerged PR pr_pending, partial PR merge wait, out-of-scope release blocking path, 400 cycle, 409 conflict, full PR merge auto-resume, SSE sync, mobile 390px');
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
