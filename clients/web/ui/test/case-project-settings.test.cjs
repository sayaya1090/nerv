'use strict';

// CASE-NERV-1336: Unit + Headless Chrome browser regression tests for
// case-scoped project settings delegation, diff comparison, approval/rejection/apply,
// restore preview, 403/404 hiding, 409 conflict refetch, KO/EN & mobile layout.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const http = require('node:http');

const uiRoot = path.resolve(__dirname, '..');
const webappDir = path.join(uiRoot, 'shell-ui/src/main/webapp');
const moduleSrc = fs.readFileSync(path.join(webappDir, 'js/16c-case-project-settings.js'), 'utf8');
const moduleCss = fs.readFileSync(path.join(webappDir, 'css/37-case-project-settings.css'), 'utf8');
const tokensCss = fs.readFileSync(path.join(webappDir, 'css/00-tokens.css'), 'utf8');

function loadModule(langCode = 'ko') {
  const sandbox = {
    globalThis: {},
    URLSearchParams,
    lang: langCode,
    zone: 'secure',
    workspaceID: 'ws-nerv',
  };
  vm.runInNewContext(moduleSrc, sandbox);
  return sandbox.globalThis.__nervCaseProjectSettings;
}

test('CASE-NERV-1336: buildProjectSettingsUrl & diffStages compute stage, order, dependency, milestone, and policy diffs', () => {
  const api = loadModule('ko');
  assert.ok(api, '__nervCaseProjectSettings must be exported');
  assert.equal(
    api.buildProjectSettingsUrl('CASE-1336', { zone: 'secure', workspaceId: 'ws-nerv' }),
    '/api/cases/CASE-1336/project-settings?zone=secure&workspace_id=ws-nerv'
  );
  assert.deepEqual(Array.from(api.CPS_ALL_FIELDS), [
    'stages', 'order', 'dependencies', 'milestones', 'scripts', 'workflows', 'release_policy', 'back_merge'
  ]);

  const before = [
    {
      id: 'staging',
      name: 'Staging',
      repo_id: 'repo-nerv',
      upstream_targets: [],
      milestones: [
        { milestone_id: 'ms-build', title: 'Build', mode: 'ci_auto', workflow: 'ci.yml' },
        { milestone_id: 'ms-old', title: 'Legacy Check', mode: 'script', script: './old.sh' }
      ],
      release_branch_prefix: 'release/',
      back_merge_mode: 'case'
    },
    {
      id: 'prod',
      name: 'Production',
      repo_id: 'repo-nerv',
      upstream_targets: ['staging'],
      milestones: [],
      release_branch_prefix: 'release/',
      back_merge_mode: 'disabled'
    }
  ];
  const after = [
    {
      id: 'prod',
      name: 'Production',
      repo_id: 'repo-nerv',
      upstream_targets: ['staging', 'qa'],
      milestones: [],
      release_branch_prefix: 'rel/',
      back_merge_mode: 'actions'
    },
    {
      id: 'staging',
      name: 'Staging',
      repo_id: 'repo-nerv',
      upstream_targets: [],
      milestones: [
        { milestone_id: 'ms-build', title: 'Build + Lint', mode: 'ci_auto', workflow: 'ci-v2.yml' },
        { milestone_id: 'ms-smoke', title: 'Smoke Script', mode: 'script', script: './smoke.sh' }
      ],
      release_branch_prefix: 'release/',
      back_merge_mode: 'case'
    },
    {
      id: 'qa',
      name: 'QA Stage',
      repo_id: 'repo-nerv',
      upstream_targets: ['staging'],
      milestones: [],
      release_branch_prefix: 'release/',
      back_merge_mode: 'case'
    }
  ];

  const diffs = api.diffStages(before, after);
  const byId = Object.fromEntries(diffs.map(d => [d.id, d]));
  assert.equal(byId.qa.status, 'added');
  assert.equal(byId.prod.status, 'changed');
  assert.ok(byId.prod.changes.some(c => c.field === 'order' && c.before === '#2' && c.after === '#1'));
  assert.ok(byId.prod.changes.some(c => c.field === 'dependencies' && c.after === 'staging, qa'));
  assert.ok(byId.prod.changes.some(c => c.field === 'release_policy' && c.before === 'release/' && c.after === 'rel/'));
  assert.ok(byId.prod.changes.some(c => c.field === 'back_merge' && c.before === 'disabled' && c.after === 'actions'));
  assert.equal(byId.staging.status, 'changed');
  assert.ok(byId.staging.milestoneDiffs.some(m => m.id === 'ms-build' && m.status === 'changed'));
  assert.ok(byId.staging.milestoneDiffs.some(m => m.id === 'ms-old' && m.status === 'removed'));
  assert.ok(byId.staging.milestoneDiffs.some(m => m.id === 'ms-smoke' && m.status === 'added'));
});

function resolveChrome() {
  const candidates = [
    process.env.CHROME_BIN,
    '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
    '/usr/bin/google-chrome',
    '/usr/bin/chromium',
    '/usr/bin/chromium-browser',
  ].filter(Boolean);
  for (const p of candidates) {
    if (fs.existsSync(p)) return p;
  }
  return '';
}

const koLabels = JSON.parse(fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/i18n/language.ko.json'), 'utf8'));
const enLabels = JSON.parse(fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/i18n/language.en.json'), 'utf8'));

function resolvePlaywright() {
  try { return require('playwright'); } catch (_) {}
  return null;
}

test('CASE-NERV-1336 (Browser): grant/revoke, diff, approve/reject/apply, restore preview, 409 refetch, 403/404 hide, KO/EN & mobile 390px', async (t) => {
  const pw = resolvePlaywright();
  if (!pw) {
    t.skip('playwright not installed in this environment');
    return;
  }
  const chromePath = resolveChrome();
  const browser = await pw.chromium.launch({
    headless: true,
    ...(chromePath ? { executablePath: chromePath } : {}),
  });

  // In-memory mock API server implementing the exact #1336 contract
  const baseStages = [
    {
      id: 'staging',
      name: 'Staging',
      repo_id: 'repo-nerv',
      upstream_targets: [],
      milestones: [{ milestone_id: 'ms-ci', title: 'CI', mode: 'ci_auto', workflow: 'ci.yml' }],
      release_branch_prefix: 'release/',
      back_merge_mode: 'case'
    }
  ];
  const proposedStages = [
    {
      id: 'staging',
      name: 'Staging',
      repo_id: 'repo-nerv',
      upstream_targets: [],
      milestones: [
        { milestone_id: 'ms-ci', title: 'CI', mode: 'ci_auto', workflow: 'ci.yml' },
        { milestone_id: 'ms-e2e', title: 'E2E', mode: 'script', script: './e2e.sh' }
      ],
      release_branch_prefix: 'release/',
      back_merge_mode: 'actions'
    },
    {
      id: 'prod',
      name: 'Production',
      repo_id: 'repo-nerv',
      upstream_targets: ['staging'],
      milestones: [],
      release_branch_prefix: 'release/',
      back_merge_mode: 'actions'
    }
  ];

  let mode = 'normal'; // normal | forbidden | notfound | conflict_once
  let revNum = 1;
  let db = {
    case_id: 'CASE-1336',
    workspace_id: 'ws-nerv',
    project_id: 'proj-nerv',
    revision: 'rev-1',
    fields: ['stages'],
    allowed_fields: ['stages', 'order', 'dependencies', 'milestones', 'scripts', 'workflows', 'release_policy', 'back_merge'],
    stages: baseStages,
    active_releases: ['REL-2026.12.30-v0.10.109'],
    effective: 'next_release',
    pending: {
      id: 'PROP-100',
      before: baseStages,
      after: proposedStages,
      reason: 'E2E 마일스톤 및 prod 스테이지 추가',
      approval_required: true
    },
    history: [
      {
        action: 'apply',
        actor: 'agent-core',
        approver: 'admin-1',
        at: '2026-12-30T10:00:00Z',
        reason: '초기 스테이지 정책 적용',
        proposal_id: 'PROP-090',
        before: [],
        after: baseStages
      }
    ]
  };
  const receivedPosts = [];

  const server = http.createServer((req, res) => {
    const u = new URL(req.url, 'http://127.0.0.1');
    if (u.pathname === '/harness') {
      const langParam = u.searchParams.get('lang') === 'en' ? 'en' : 'ko';
      const dict = langParam === 'en' ? enLabels : koLabels;
      res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
      res.end(`<!doctype html><html lang="${langParam}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><style>${tokensCss}\n${moduleCss}\nbody{margin:0;padding:12px;background:var(--md-sys-color-surface);color:var(--md-sys-color-on-surface);font-family:var(--nerv-font-sans);}</style></head><body><div id="host"></div><script>var lang=${JSON.stringify(langParam)};var zone="secure";var workspaceID="ws-nerv";var __dict=${JSON.stringify(dict)};function t(k,fb,vars){var s=(__dict&&__dict[k])||fb||k;if(vars){for(var vk in vars){s=s.replaceAll('{'+vk+'}',String(vars[vk]??''));}}return s;}</script><script>${moduleSrc}</script></body></html>`);
      return;
    }
    if (u.pathname === '/api/cases/CASE-1336/project-settings') {
      if (mode === 'forbidden') {
        res.writeHead(403, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ error: 'forbidden' }));
        return;
      }
      if (mode === 'notfound') {
        res.writeHead(404, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ error: 'not found' }));
        return;
      }
      if (req.method === 'GET') {
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify(db));
        return;
      }
      if (req.method === 'POST') {
        let raw = '';
        req.on('data', ch => { raw += ch; });
        req.on('end', () => {
          const body = JSON.parse(raw || '{}');
          receivedPosts.push(body);
          if (mode === 'conflict_once') {
            mode = 'normal';
            revNum++;
            db.revision = 'rev-' + revNum;
            res.writeHead(409, { 'Content-Type': 'application/json' });
            res.end(JSON.stringify({ error: 'revision_conflict' }));
            return;
          }
          revNum++;
          db.revision = 'rev-' + revNum;
          if (body.action === 'grant') {
            db.fields = Array.isArray(body.fields) ? body.fields : [];
            db.pending = null;
            db.history.unshift({ action: 'grant', actor: 'admin-1', at: '2026-12-30T11:00:00Z', reason: body.reason || '', proposal_id: '' });
          } else if (body.action === 'revoke') {
            db.fields = [];
            db.history.unshift({ action: 'revoke', actor: 'admin-1', at: '2026-12-30T11:01:00Z', reason: body.reason || '', proposal_id: '' });
          } else if (body.action === 'approve') {
            db.pending = { ...db.pending, approver: 'admin-1' };
            db.history.unshift({ action: 'approve', actor: 'admin-1', approver: 'admin-1', at: '2026-12-30T11:02:00Z', reason: body.reason || '', proposal_id: body.proposal_id || '' });
          } else if (body.action === 'apply') {
            db.stages = db.pending.after;
            db.history.unshift({ action: 'apply', actor: 'admin-1', approver: 'admin-1', at: '2026-12-30T11:03:00Z', reason: body.reason || '', proposal_id: body.proposal_id || '' });
            db.pending = null;
          } else if (body.action === 'reject') {
            db.history.unshift({ action: 'reject', actor: 'admin-1', at: '2026-12-30T11:04:00Z', reason: body.reason || '', proposal_id: body.proposal_id || '' });
            db.pending = null;
          } else if (body.action === 'restore') {
            db.pending = {
              id: 'PROP-RESTORE-' + revNum,
              before: db.stages,
              after: baseStages,
              reason: body.reason || 'restore',
              approval_required: true
            };
          }
          res.writeHead(200, { 'Content-Type': 'application/json' });
          res.end(JSON.stringify(db));
        });
        return;
      }
    }
    res.writeHead(404);
    res.end();
  });

  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  const port = server.address().port;
  const baseUrl = `http://127.0.0.1:${port}`;

  try {
    // 1. Desktop KO full workflow: grant -> 409 conflict refetch -> approve -> apply -> restore preview -> reject -> revoke
    const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
    await page.goto(`${baseUrl}/harness?lang=ko`);
    await page.evaluate(() => {
      window.__nervCaseProjectSettings.mountCaseProjectSettings(
        document.getElementById('host'),
        'CASE-1336',
        { zone: 'secure', workspaceId: 'ws-nerv', canManage: true }
      );
    });
    await page.waitForSelector('[data-cps-action="approve"]');

    // Verify impact + active_releases + pending diff rendered
    const initialText = await page.locator('.cps-panel').innerText();
    assert.match(initialText, /다음 릴리즈부터 반영/);
    assert.match(initialText, /REL-2026\.12\.30-v0\.10\.109/);
    assert.match(initialText, /PROP-100/);
    assert.equal(await page.locator('[data-diff-stage="prod"][data-diff-status="added"]').count(), 1);
    assert.equal(await page.locator('[data-diff-stage="staging"][data-diff-status="changed"]').count(), 1);

    const priorProposal = db.pending;
    // Grant additional field ('milestones')
    await page.locator('[data-cps-field="milestones"]').check();
    await page.locator('[data-cps-input="grant-reason"]').fill('마일스톤 편집 위임');
    await page.locator('[data-cps-action="grant"]').click();
    await page.waitForSelector('.cps-banner.is-notice');
    assert.equal(receivedPosts.at(-1).action, 'grant');
    assert.deepEqual(receivedPosts.at(-1).fields, ['stages', 'milestones']);
    assert.equal(receivedPosts.at(-1).expected_revision, 'rev-1');

    // A grant cancels any outstanding approval. The agent resubmits.
    assert.equal(await page.locator('[data-cps-action="approve"]').count(), 0);
    db.pending = { ...priorProposal, id: 'PROP-101' };
    await page.locator('.cps-head button').click();
    await page.waitForSelector('[data-cps-action="approve"]');

    // Trigger 409 conflict on approve -> must auto-refetch latest revision and display conflict notice
    mode = 'conflict_once';
    await page.locator('[data-cps-input="decision-reason"]').fill('검토 완료 승인');
    await page.locator('[data-cps-action="approve"]').click();
    await page.waitForFunction(() => document.querySelector('.cps-panel')?.innerText.includes('rev-3'));
    assert.match(await page.locator('.cps-banner.is-notice').innerText(), /최신 상태를 다시 불러왔습니다/);

    // Approve with fresh rev-3, then apply with pending.id
    await page.locator('[data-cps-input="decision-reason"]').fill('재확인 후 승인');
    await page.locator('[data-cps-action="approve"]').click();
    await page.waitForSelector('[data-cps-action="apply"]');
    assert.equal(receivedPosts.at(-1).action, 'approve');
    assert.equal(receivedPosts.at(-1).proposal_id, 'PROP-101');
    assert.equal(receivedPosts.at(-1).expected_revision, 'rev-3');

    await page.locator('[data-cps-input="decision-reason"]').fill('적용 확인');
    await page.locator('[data-cps-action="apply"]').click();
    await page.waitForFunction(() => document.querySelector('.cps-panel')?.innerText.includes('변경안을 적용했습니다'));
    assert.equal(receivedPosts.at(-1).action, 'apply');
    assert.equal(receivedPosts.at(-1).proposal_id, 'PROP-101');

    // Restore preview from PROP-090 (previous apply history) -> creates pending restore preview
    await page.locator('[data-cps-action="restore"][data-proposal-id="PROP-090"]').click();
    await page.waitForSelector('[data-cps-action="approve"]');
    assert.equal(receivedPosts.at(-1).action, 'restore');
    assert.equal(receivedPosts.at(-1).proposal_id, 'PROP-090');

    // Reject the restore preview using its new pending.id
    await page.locator('[data-cps-input="decision-reason"]').fill('복구 보류');
    await page.locator('[data-cps-action="reject"]').click();
    await page.waitForFunction(() => document.querySelector('.cps-panel')?.innerText.includes('거절했습니다'));
    assert.equal(receivedPosts.at(-1).action, 'reject');
    assert.match(receivedPosts.at(-1).proposal_id, /^PROP-RESTORE-/);

    // Revoke delegation
    await page.locator('[data-cps-input="grant-reason"]').fill('작업 종료 회수');
    await page.locator('[data-cps-action="revoke"]').click();
    await page.waitForFunction(() => document.querySelector('.cps-panel')?.innerText.includes('위임을 회수했습니다'));
    assert.equal(receivedPosts.at(-1).action, 'revoke');
    await page.close();

    // 2. Mobile 390x844 EN locale: zero overflow & English labels
    const mobPage = await browser.newPage({ viewport: { width: 390, height: 844 } });
    await mobPage.goto(`${baseUrl}/harness?lang=en`);
    await mobPage.evaluate(() => {
      window.__nervCaseProjectSettings.mountCaseProjectSettings(
        document.getElementById('host'),
        'CASE-1336',
        { zone: 'secure', workspaceId: 'ws-nerv', canManage: true }
      );
    });
    await mobPage.waitForSelector('[data-cps-action="grant"]');
    const enText = await mobPage.locator('.cps-panel').innerText();
    assert.match(enText, /Project Settings Delegation/);
    assert.match(enText, /Effective Scope & Impact/);
    const overflowPx = await mobPage.evaluate(() => Math.max(0, document.documentElement.scrollWidth - window.innerWidth));
    assert.ok(overflowPx <= 1, `mobile 390px horizontal overflow: ${overflowPx}px`);
    await mobPage.close();

    // 3. 403 and 404 hide UI cleanly; non-secure zone hides immediately
    for (const errMode of ['forbidden', 'notfound']) {
      mode = errMode;
      const errPage = await browser.newPage({ viewport: { width: 1280, height: 800 } });
      await errPage.goto(`${baseUrl}/harness?lang=ko`);
      await errPage.evaluate(() => {
        window.__nervCaseProjectSettings.mountCaseProjectSettings(
          document.getElementById('host'),
          'CASE-1336',
          { zone: 'secure', workspaceId: 'ws-nerv', canManage: true }
        );
      });
      await errPage.waitForFunction(() => document.getElementById('host')?.hidden === true);
      assert.equal(await errPage.locator('#host .cps-panel').count(), 0);
      await errPage.close();
    }
  } finally {
    await browser.close();
    server.close();
  }
});
