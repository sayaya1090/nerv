const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const http = require('node:http');
const { findChrome, withChrome } = require('./drill-chromium.cjs');

const repoRoot = path.resolve(__dirname, '../../../..');
const webappDir = path.join(repoRoot, 'clients/web/ui/shell-ui/src/main/webapp');
const i18nDir = path.join(repoRoot, 'clients/web/ui/shell-ui/src/main/i18n');
const depModuleSrc = fs.readFileSync(path.join(webappDir, 'js/16b-case-dependencies.js'), 'utf8');
const i18nKo = JSON.parse(fs.readFileSync(path.join(i18nDir, 'language.ko.json'), 'utf8'));
const i18nEn = JSON.parse(fs.readFileSync(path.join(i18nDir, 'language.en.json'), 'utf8'));

function makeContractServer() {
  const state = {
    rev: 42,
    merged1313: false,
    extraPred: null,
    force409: false,
    force403: false,
    force404: false,
    restrictedMode: false,
  };

  function buildCase1314Graph() {
    const p1313Satisfied = state.merged1313;
    const nodes = [
      {
        case_id: 'CASE-NERV-1312',
        title: 'SDK 구현',
        relation: 'predecessor',
        depth: 1,
        state: 'completed',
        dependency_state: 'satisfied',
        satisfied: true,
        target_branch: 'release/v0.10.109',
        pull_requests: [{ number: 1312, url: 'https://github.com/sayaya1090/nerv/pull/1312', target_branch: 'release/v0.10.109', merged: true, merge_sha: 'aaa111' }],
      },
      ...(state.restrictedMode
        ? []
        : [{
            case_id: 'CASE-NERV-1313',
            title: '격리 UI 계약',
            relation: 'predecessor',
            depth: 1,
            state: p1313Satisfied ? 'completed' : 'verified',
            dependency_state: p1313Satisfied ? 'satisfied' : 'pr_pending',
            satisfied: p1313Satisfied,
            target_branch: 'release/v0.10.109',
            pull_requests: [{ number: 1313, url: 'https://github.com/sayaya1090/nerv/pull/1313', target_branch: 'release/v0.10.109', merged: p1313Satisfied, merge_sha: p1313Satisfied ? 'bbb222' : '' }],
          }]),
      {
        case_id: 'CASE-NERV-1314',
        title: '관리 API 구현',
        relation: 'current',
        depth: 0,
        state: p1313Satisfied ? 'cell_running' : 'queued',
        dependency_state: p1313Satisfied ? 'running' : 'waiting',
        satisfied: p1313Satisfied,
        target_branch: 'release/v0.10.109',
        pull_requests: [],
      },
      {
        case_id: 'CASE-NERV-1315',
        title: '플러그인 관리 화면',
        relation: 'successor',
        depth: 1,
        state: 'queued',
        dependency_state: 'waiting',
        satisfied: false,
        target_branch: 'release/v0.10.109',
        pull_requests: [],
      },
      {
        case_id: 'CASE-NERV-1316',
        title: '릴리즈 통합 검증',
        relation: 'successor',
        depth: 2,
        state: 'queued',
        dependency_state: 'waiting',
        satisfied: false,
        target_branch: 'release/v0.10.109',
        pull_requests: [],
      },
    ];
    if (state.extraPred) {
      nodes.unshift({
        case_id: state.extraPred,
        title: '추가 선행 케이스',
        relation: 'predecessor',
        depth: 1,
        state: 'completed',
        dependency_state: 'satisfied',
        satisfied: true,
        target_branch: 'release/v0.10.109',
        pull_requests: [],
      });
    }
    const edges = [
      { from: 'CASE-NERV-1312', to: 'CASE-NERV-1314', satisfied: true },
      ...(state.restrictedMode ? [] : [{ from: 'CASE-NERV-1313', to: 'CASE-NERV-1314', satisfied: p1313Satisfied }]),
      ...(state.extraPred ? [{ from: state.extraPred, to: 'CASE-NERV-1314', satisfied: true }] : []),
      { from: 'CASE-NERV-1314', to: 'CASE-NERV-1315', satisfied: false },
      { from: 'CASE-NERV-1315', to: 'CASE-NERV-1316', satisfied: false },
    ];
    const waiting = !p1313Satisfied;
    return {
      contract_version: 1,
      revision: 'dep-' + state.rev,
      case_id: 'CASE-NERV-1314',
      can_edit: !state.force403,
      nodes,
      edges,
      waiting,
      remaining_count: state.restrictedMode ? null : (waiting ? 1 : 0),
      blockers: waiting
        ? [state.restrictedMode ? { reason_code: 'restricted' } : { case_id: 'CASE-NERV-1313', reason_code: 'pr_pending' }]
        : [],
      affected_successors: ['CASE-NERV-1315', 'CASE-NERV-1316'],
      auto_resume: true,
    };
  }

  function buildReleaseGraph() {
    const blocked = !state.merged1313;
    return {
      contract_version: 1,
      revision: 'dep-' + state.rev,
      release_id: 'REL-2026.12.30-v0.10.109',
      nodes: [
        { case_id: 'CASE-NERV-1313', title: '격리 UI 계약', in_release: false, depth: 0, dependency_state: blocked ? 'pr_pending' : 'satisfied', satisfied: !blocked },
        { case_id: 'CASE-NERV-1314', title: '관리 API 구현', in_release: true, depth: 1, dependency_state: blocked ? 'waiting' : 'running', satisfied: !blocked },
        { case_id: 'CASE-NERV-1315', title: '플러그인 관리 화면', in_release: true, depth: 2, dependency_state: 'waiting', satisfied: false },
      ],
      edges: [
        { from: 'CASE-NERV-1313', to: 'CASE-NERV-1314', satisfied: !blocked },
        { from: 'CASE-NERV-1314', to: 'CASE-NERV-1315', satisfied: false },
      ],
      blocked,
      blocking_paths: blocked
        ? [
            state.restrictedMode
              ? { case_ids: [], reason_code: 'restricted', restricted: true }
              : { case_ids: ['CASE-NERV-1313', 'CASE-NERV-1314', 'CASE-NERV-1315'], reason_code: 'pr_pending', restricted: false },
          ]
        : [],
    };
  }

  const server = http.createServer((req, res) => {
    const u = new URL(req.url, 'http://127.0.0.1');
    const clean = decodeURIComponent(u.pathname);
    const json = (code, body) => {
      res.writeHead(code, { 'Content-Type': 'application/json; charset=utf-8' });
      res.end(JSON.stringify(body));
    };

    if (clean === '/__dep-harness.html') {
      res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
      res.end(`<!doctype html>
<html lang="ko">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <link rel="stylesheet" href="/console.css" />
  <link rel="stylesheet" href="/packages/shared-case-deps/bundle.css" />
  <link rel="stylesheet" href="/packages/cases/bundle.css" />
  <script>
    (function() {
      const __packs = { ko: ${JSON.stringify(i18nKo)}, en: ${JSON.stringify(i18nEn)} };
      function t(key, fallback, vars) {
        const l = String(document.documentElement.lang || 'ko').toLowerCase().startsWith('en') ? 'en' : 'ko';
        const pack = __packs[l] || __packs.ko;
        let text = Object.hasOwn(pack, key) ? String(pack[key]) : fallback;
        if (vars) for (const [k, v] of Object.entries(vars)) text = text.split('{' + k + '}').join(String(v));
        return text;
      }
      ${depModuleSrc}
    })();
  </script>
</head>
<body style="padding:16px;">
  <div id="case-list-badges" style="display:flex;gap:8px;margin-bottom:10px;"></div>
  <div id="case-dep-root"></div>
  <div id="rel-dep-root"></div>
</body>
</html>`);
      return;
    }

    if (clean === '/console.css') {
      res.writeHead(200, { 'Content-Type': 'text/css; charset=utf-8' });
      fs.createReadStream(path.join(webappDir, 'console.css')).pipe(res);
      return;
    }
    if (clean === '/packages/shared-case-deps/bundle.css') {
      res.writeHead(200, { 'Content-Type': 'text/css; charset=utf-8' });
      fs.createReadStream(path.join(webappDir, 'packages/shared-case-deps/bundle.css')).pipe(res);
      return;
    }
    if (clean === '/packages/cases/bundle.css') {
      res.writeHead(200, { 'Content-Type': 'text/css; charset=utf-8' });
      fs.createReadStream(path.join(webappDir, 'packages/cases/bundle.css')).pipe(res);
      return;
    }

    if (clean === '/__control' && req.method === 'POST') {
      let body = '';
      req.on('data', (c) => (body += c));
      req.on('end', () => {
        Object.assign(state, JSON.parse(body || '{}'));
        json(200, state);
      });
      return;
    }

    if (clean === '/api/cases/CASE-NERV-1314/dependencies' && req.method === 'GET') {
      if (state.force404) return json(404, { reason_code: 'not_found', error: 'not found' });
      return json(200, buildCase1314Graph());
    }

    if ((clean === '/api/cases' || clean === '/api/cases/CASE-NERV-1314/dependencies/candidates') && req.method === 'GET') {
      const q = (u.searchParams.get('q') || '').toLowerCase();
      const all = [
        { case_id: 'CASE-NERV-1316', title: '릴리즈 통합 검증 (순환 유발)', state: 'queued', selectable: true },
        { case_id: 'CASE-NERV-1308', title: '내장 패키지 이전', state: 'completed', selectable: true },
      ].filter((it) => !q || it.case_id.toLowerCase().includes(q) || it.title.toLowerCase().includes(q));
      return json(200, { items: all });
    }

    if (clean === '/api/cases/CASE-NERV-1314/dependencies' && req.method === 'POST') {
      let body = '';
      req.on('data', (c) => (body += c));
      req.on('end', () => {
        const reqBody = JSON.parse(body || '{}');
        if (state.force403) return json(403, { reason_code: 'forbidden', error: 'forbidden' });
        if (state.force409) return json(409, { reason_code: 'revision_conflict', error: 'conflict' });
        const add = Array.isArray(reqBody.add) ? reqBody.add : [];
        if (add.includes('CASE-NERV-1316')) {
          return json(422, {
            reason_code: 'cycle',
            cycle: ['CASE-NERV-1314', 'CASE-NERV-1315', 'CASE-NERV-1316', 'CASE-NERV-1314'],
          });
        }
        if (reqBody.preview) {
          return json(200, {
            revision: 'dep-' + state.rev,
            valid: true,
            blocked: false,
            confirmation: 'conf-token-' + state.rev,
            impact: {
              will_wait: !state.merged1313,
              remaining_count: state.merged1313 ? 0 : 1,
              affected_successors: ['CASE-NERV-1315', 'CASE-NERV-1316'],
              affected_releases: ['REL-2026.12.30-v0.10.109'],
              auto_resume: true,
            },
          });
        }
        if (reqBody.confirmation !== 'conf-token-' + state.rev) {
          return json(409, { reason_code: 'confirmation_required', error: 're-preview required' });
        }
        state.rev++;
        if (add.includes('CASE-NERV-1308')) state.extraPred = 'CASE-NERV-1308';
        return json(200, buildCase1314Graph());
      });
      return;
    }

    if (clean === '/api/releases/REL-2026.12.30-v0.10.109/dependencies' && req.method === 'GET') {
      if (state.force404) return json(404, { reason_code: 'not_found', error: 'not found' });
      return json(200, buildReleaseGraph());
    }

    res.writeHead(404);
    res.end();
  });

  return { server, state };
}

test('E2E browser regression (#1312·#1313 -> #1314 -> #1315 -> #1316): waiting, auto-resume, cycle rejection, conflicts, legacy 404, restricted masking, KO/EN & mobile', async (t) => {
  const chromeBin = findChrome();
  if (!chromeBin) {
    t.skip('Chrome binary not available');
    return;
  }

  const { server, state } = makeContractServer();
  t.after(async () => {
    const closed = new Promise(resolve => server.close(resolve));
    server.closeAllConnections();
    await closed;
  });
  await new Promise((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', resolve);
  });
  const port = server.address().port;
  await withChrome(chromeBin, async send => {
    const { targetId } = await send('Target.createTarget', { url: `http://127.0.0.1:${port}/__dep-harness.html` });
    const { sessionId } = await send('Target.attachToTarget', { targetId, flatten: true });
    await send('Page.enable', {}, sessionId);
    await send('Runtime.enable', {}, sessionId);
    await send('Emulation.setDeviceMetricsOverride', { width: 1440, height: 900, deviceScaleFactor: 2, mobile: false }, sessionId);

    const evalJs = async (expression) => {
      const res = await send('Runtime.evaluate', { returnByValue: true, awaitPromise: true, expression }, sessionId);
      if (res.exceptionDetails) {
        const detail = res.exceptionDetails.exception?.description || res.exceptionDetails.text || 'Runtime error';
        throw new Error(detail);
      }
      return res.result.value;
    };

    // Wait for /__dep-harness.html, /console.css, and inline 16b-case-dependencies.js to finish loading.
    // Under parallel :uiUnitTest browser load, Target.createTarget navigation often exceeds a fixed 300ms sleep.
    const harnessDeadline = Date.now() + 10000;
    while (true) {
      const ready = await evalJs(`Boolean(
        document.readyState === 'complete' &&
        window.__nervCaseDeps &&
        typeof window.__nervCaseDeps.renderCaseDepBadge === 'function' &&
        document.getElementById('case-list-badges') &&
        document.getElementById('case-dep-root') &&
        document.getElementById('rel-dep-root')
      )`);
      if (ready) break;
      if (Date.now() >= harnessDeadline) {
        throw new Error('Dependency harness page did not finish loading within 10s');
      }
      await new Promise((r) => setTimeout(r, 25));
    }

    await evalJs(`(() => {
      window.__depWait = async (predicate, label, timeoutMs = 5000) => {
        const deadline = performance.now() + timeoutMs;
        while (true) {
          const val = predicate();
          if (val) return val;
          if (performance.now() >= deadline) {
            throw new Error('Timed out waiting for ' + label + ' (' + timeoutMs + 'ms)');
          }
          await new Promise(r => setTimeout(r, 25));
        }
      };
      return true;
    })()`);

    // Scenario A: Mount case #1314 & release graph when only #1312 is merged (#1313 pr_pending)
    const a = await evalJs(`(async () => {
      const api = window.__nervCaseDeps;
      api.renderCaseDepBadge(document.getElementById('case-list-badges'), { dependency_waiting: true, dependency_remaining_count: 1, dependency_reason_code: 'pr_pending', dependency_auto_resume: true });
      api.renderReleaseDepBadge(document.getElementById('case-list-badges'), { dependency_blocked: true, dependency_blocker_count: 1 });
      api.mountCaseDependencies(document.getElementById('case-dep-root'), 'CASE-NERV-1314');
      api.mountReleaseDependencies(document.getElementById('rel-dep-root'), 'REL-2026.12.30-v0.10.109');
      await window.__depWait(
        () => document.querySelector('#case-dep-root .dep-summary-bar') && document.querySelector('#rel-dep-root .dep-blocking-path-row'),
        'initial dependency panels'
      );
      return {
        listBadges: document.getElementById('case-list-badges').textContent,
        summary: document.querySelector('#case-dep-root .dep-summary-bar')?.textContent,
        nodeCount: document.querySelectorAll('#case-dep-root .dep-node').length,
        edgeCount: document.querySelectorAll('#case-dep-root .dep-edge-line').length,
        joinChip: document.querySelector('#case-dep-root .dep-node[data-case-id="CASE-NERV-1314"]')?.textContent,
        prHref: document.querySelector('#case-dep-root .dep-node[data-case-id="CASE-NERV-1313"] .dep-pr-link')?.getAttribute('href'),
        relBlocked: document.querySelector('#rel-dep-root .dep-blocking-path-row')?.textContent,
        extNode: document.querySelector('#rel-dep-root .dep-node.is-external')?.textContent,
      };
    })()`);

    assert.ok(a.listBadges.includes('선행 대기 (1)'), 'case list badge shows remaining count 1');
    assert.ok(a.listBadges.includes('의존 차단 (1)'), 'release list badge shows blocker count 1');
    assert.ok(a.summary.includes('남은 조건 1건'), 'case detail summary shows 1 remaining');
    assert.ok(a.summary.includes('충족 시 자동 재개'), 'auto_resume server verdict shown');
    assert.equal(a.nodeCount, 5, '5 nodes (#1312, #1313, #1314, #1315, #1316)');
    assert.equal(a.edgeCount, 4, '4 directed edges');
    assert.ok(a.joinChip.includes('합류'), '#1314 shows join badge (in-degree 2)');
    assert.equal(a.prHref, 'https://github.com/sayaya1090/nerv/pull/1313', 'permitted PR link rendered');
    assert.ok(a.relBlocked.includes('CASE-NERV-1313') && a.relBlocked.includes('CASE-NERV-1315'), 'release blocking path rendered');
    assert.ok(a.extNode.includes('범위 밖 선행'), 'out-of-scope predecessor #1313 marked');

    // Scenario B: Cycle rejection (adding #1316 as predecessor of #1314 -> 422 cycle)
    const cyc = await evalJs(`(async () => {
      const inp = document.querySelector('#case-dep-root .dep-search-input');
      inp.value = '1316';
      document.querySelector('#case-dep-root .dep-search-row .dep-btn').click();
      const candBtn = await window.__depWait(
        () => document.querySelector('#case-dep-root .dep-cand-row .dep-btn'),
        '1316 candidate button'
      );
      candBtn.click();
      await window.__depWait(
        () => document.querySelector('#case-dep-root .dep-edit-pill.is-added'),
        'staged 1316 pill'
      );
      document.querySelector('#case-dep-root [data-dep-action="preview"]').click();
      await window.__depWait(
        () => document.querySelector('#case-dep-root .dep-alert.is-error[data-error-code="cycle"]'),
        'cycle rejection alert'
      );
      return {
        errCode: document.querySelector('#case-dep-root .dep-alert.is-error')?.dataset.errorCode,
        cycleText: document.querySelector('#case-dep-root .dep-cycle-path')?.textContent,
        commitDisabled: document.querySelector('#case-dep-root [data-dep-action="commit"]')?.disabled,
      };
    })()`);
    assert.equal(cyc.errCode, 'cycle', 'cycle error code');
    assert.ok(cyc.cycleText.includes('CASE-NERV-1314 → CASE-NERV-1315 → CASE-NERV-1316 → CASE-NERV-1314'), 'cycle path shown');
    assert.equal(cyc.commitDisabled, true, 'commit stays disabled on cycle');

    // Scenario C: Valid add (#1308) -> Preview -> Commit
    const commitRes = await evalJs(`(async () => {
      // Remove staged 1316 first
      document.querySelector('#case-dep-root .dep-edit-pill.is-added .dep-pill-x').click();
      await window.__depWait(
        () => !document.querySelector('#case-dep-root .dep-edit-pill.is-added'),
        'removal of staged 1316 pill'
      );
      const inp = document.querySelector('#case-dep-root .dep-search-input');
      inp.value = '1308';
      document.querySelector('#case-dep-root .dep-search-row .dep-btn').click();
      const candBtn = await window.__depWait(
        () => {
          const row = document.querySelector('#case-dep-root .dep-cand-row');
          return row && row.textContent.includes('1308') ? row.querySelector('.dep-btn') : null;
        },
        '1308 candidate button'
      );
      candBtn.click();
      await window.__depWait(
        () => document.querySelector('#case-dep-root .dep-edit-pill.is-added'),
        'staged 1308 pill'
      );
      document.querySelector('#case-dep-root [data-dep-action="preview"]').click();
      const previewBox = await window.__depWait(
        () => {
          const box = document.querySelector('#case-dep-root .dep-preview-box');
          const commitBtn = document.querySelector('#case-dep-root [data-dep-action="commit"]');
          return box && commitBtn && !commitBtn.disabled ? box : null;
        },
        'impact preview box and enabled commit button'
      );
      const previewText = previewBox.textContent || '';
      document.querySelector('#case-dep-root [data-dep-action="commit"]').click();
      await window.__depWait(
        () => document.querySelector('#case-dep-root .dep-node[data-case-id="CASE-NERV-1308"]'),
        'committed CASE-NERV-1308 node'
      );
      return {
        previewText,
        has1308Node: Boolean(document.querySelector('#case-dep-root .dep-node[data-case-id="CASE-NERV-1308"]')),
      };
    })()`);
    assert.ok(commitRes.previewText.includes('영향 미리보기'), 'impact preview displayed before commit');
    assert.equal(commitRes.has1308Node, true, 'committed predecessor appears in graph');

    // Scenario D: #1313 merged -> WS event case.dependencies.resumed -> auto-resume & release unblocked!
    state.merged1313 = true;
    const resumed = await evalJs(`(async () => {
      window.__nervCaseDeps.handleStreamEvent({ type: 'case.dependencies.resumed', case_id: 'CASE-NERV-1314', data: { revision: 'dep-44' } });
      await window.__depWait(
        () => (document.querySelector('#case-dep-root .dep-summary-bar')?.textContent || '').includes('선행 조건 충족') &&
              (document.querySelector('#rel-dep-root .dep-summary-bar')?.textContent || '').includes('의존관계 차단 없음'),
        'resumed case and unblocked release summaries'
      );
      return {
        caseSummary: document.querySelector('#case-dep-root .dep-summary-bar')?.textContent,
        relSummary: document.querySelector('#rel-dep-root .dep-summary-bar')?.textContent,
      };
    })()`);
    assert.ok(resumed.caseSummary.includes('선행 조건 충족'), 'case summary updates to satisfied on live resumed event');
    assert.ok(resumed.relSummary.includes('의존관계 차단 없음'), 'release blocking path clears on live resumed event');

    // Scenario E: Restricted masking & EN i18n & Legacy 404 (never treated as satisfied!)
    state.merged1313 = false;
    state.restrictedMode = true;
    const restricted = await evalJs(`(async () => {
      document.documentElement.lang = 'en';
      window.__nervCaseDeps.onScopeChange();
      await window.__depWait(
        () => (document.getElementById('case-dep-root')?.textContent || '').includes('restricted') &&
              (document.getElementById('rel-dep-root')?.textContent || '').includes('Blocked by restricted predecessor path'),
        'restricted EN masked dependency panels'
      );
      return {
        caseHtml: document.getElementById('case-dep-root').textContent,
        relHtml: document.getElementById('rel-dep-root').textContent,
      };
    })()`);
    assert.ok(!restricted.caseHtml.includes('CASE-NERV-1313'), 'restricted predecessor ID is hidden');
    assert.ok(restricted.caseHtml.includes('restricted'), 'restricted notice shown in EN');
    assert.ok(restricted.relHtml.includes('Blocked by restricted predecessor path'), 'restricted release path masked in EN');

    state.force404 = true;
    const legacy = await evalJs(`(async () => {
      window.__nervCaseDeps.onScopeChange();
      await window.__depWait(
        () => document.querySelector('#case-dep-root .dep-alert.is-error[data-error-code="not_found"]'),
        'legacy 404 unavailable alert'
      );
      return {
        errCode: document.querySelector('#case-dep-root .dep-alert.is-error')?.dataset.errorCode,
        text: document.querySelector('#case-dep-root .dep-alert.is-error')?.textContent,
      };
    })()`);
    assert.equal(legacy.errCode, 'not_found', 'legacy 404 shows explicit unavailable error');
    assert.ok(!legacy.text.includes('satisfied'), '404 is never treated as satisfied');

    // Mobile 390px overflow check
    state.force404 = false;
    state.restrictedMode = false;
    await send('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 2, mobile: true }, sessionId);
    const mob = await evalJs(`(async () => {
      document.documentElement.lang = 'ko';
      window.__nervCaseDeps.onScopeChange();
      const previewBtn = await window.__depWait(
        () => {
          const summary = document.querySelector('#case-dep-root .dep-summary-bar')?.textContent || '';
          const btn = document.querySelector('#case-dep-root [data-dep-action="preview"]');
          return summary.includes('남은 조건') && btn && btn.getBoundingClientRect().height > 0 ? btn : null;
        },
        'mobile KO dependency panel'
      );
      return {
        overflow: document.documentElement.scrollWidth - window.innerWidth,
        btnH: Math.round(previewBtn.getBoundingClientRect().height),
      };
    })()`);
    assert.ok(mob.overflow <= 1, `mobile horizontal overflow <= 1px (got ${mob.overflow})`);
    assert.ok(mob.btnH >= 44, `mobile action button touch height >= 44px (got ${mob.btnH})`);
  }, 20000);
});
