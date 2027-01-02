'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const uiRoot = path.resolve(__dirname, '..');
const jsPath = path.join(uiRoot, 'shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js');
const detailJavaPath = path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseDetailCard.java');
const releasesJavaPath = path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/Releases.java');
const relCssPath = path.join(uiRoot, 'shell-ui/src/main/webapp/css/30-releases.css');

function loadArchiveRuntime(mockResponses) {
  const src = fs.readFileSync(jsPath, 'utf8');
  const start = src.indexOf('  function normalizeArchiveProgress(');
  const end = src.indexOf('  function archiveCompletedCases(');
  assert.ok(start > 0 && end > start, 'archiveRelease block must exist in 15-seats-cases-and-decisions.js');
  const batchStart = src.indexOf('    async archive_releases_batch(');
  const batchEnd = src.indexOf('    async merge_release_prs(');
  assert.ok(batchStart > 0 && batchEnd > batchStart, 'archive_releases_batch block must exist');

  const toasts = [];
  const notices = [];
  const progressLog = [];
  const requests = [];
  const storageMap = new Map();
  let pendingConfirm = null;

  const sandbox = {
    workspaceID: 'nerv',
    epoch: 1,
    pending: null,
    localStorage: {
      getItem: (k) => (storageMap.has(k) ? storageMap.get(k) : null),
      setItem: (k, v) => storageMap.set(k, String(v))
    },
    $: () => ({ textContent: '' }),
    openConfirm: () => { pendingConfirm = sandbox.pending; },
    t: (key, fallback, params) => {
      let out = fallback;
      if (params) {
        for (const [k, v] of Object.entries(params)) {
          out = out.replace(new RegExp(`\\{${k}\\}`, 'g'), String(v));
        }
      }
      return out;
    },
    showToast: (msg, opts) => toasts.push({ msg, opts }),
    showNotice: (msg, isErr, sticky, level) => notices.push({ msg, isErr, sticky, level }),
    updateConfirmProgress: (done, total, msg) => progressLog.push({ done, total, msg }),
    refresh: async () => {},
    request: async (url, init) => {
      requests.push({ url, body: JSON.parse(init.body) });
      const res = typeof mockResponses === 'function' ? mockResponses(url, JSON.parse(init.body)) : mockResponses;
      return res;
    },
    postManagerAction: async (url, body, opts) => {
      requests.push({ url, body });
      const res = typeof mockResponses === 'function' ? mockResponses(url, body) : mockResponses;
      if (typeof opts.onResult === 'function') opts.onResult(res);
      if (typeof opts.afterRefresh === 'function') opts.afterRefresh();
      return res;
    }
  };

  const snippet = `${src.slice(start, end)}\nconst batchHandlers = {\n${src.slice(batchStart, batchEnd)}\n};\nthis.__exports = { normalizeArchiveProgress, formatArchiveReason, archiveRelease, archiveReleasesBatch, batchHandlers };`;
  vm.runInNewContext(snippet, sandbox);
  return {
    ...sandbox.__exports,
    toasts,
    notices,
    progressLog,
    requests,
    storageMap,
    getPendingConfirm: () => pendingConfirm
  };
}

test('CASE-NERV-1580: single archive with archive_progress.pending prevents false completion, reports processed/total & reason, and offers retry', async () => {
  const rt = loadArchiveRuntime({
    archived: false,
    archive_progress: {
      processed: 22,
      total: 23,
      pending: [{ id: 'CASE-1', kind: 'case', reason: 'running' }],
      retry: 'archive'
    }
  });

  await rt.archiveRelease('REL-100', true);

  assert.equal(rt.notices.length, 0, 'must not show completion notice when archive is pending');
  assert.equal(rt.toasts.length, 1);
  assert.equal(rt.toasts[0].opts.level, 'warn');
  assert.match(rt.toasts[0].msg, /22\/23/);
  assert.match(rt.toasts[0].msg, /CASE-1/);
  assert.match(rt.toasts[0].msg, /실행 중/);
  assert.doesNotMatch(rt.toasts[0].msg, /아카이브했습니다/);
  assert.equal(rt.toasts[0].opts.action, '아카이브 재시도');
  assert.equal(rt.storageMap.get('nerv.archivedReleases') || '', '', 'pending release must not be cached as archived');

  // Clicking retry sends the same archive request again
  await rt.toasts[0].opts.onAction();
  assert.equal(rt.requests.length, 2);
  assert.equal(rt.requests[1].url, '/api/releases/REL-100/archive');
  assert.equal(rt.requests[1].body.archived, true);
});

test('CASE-NERV-1580: single restore with retry=restore offers restore retry action', async () => {
  const rt = loadArchiveRuntime({
    archived: true,
    archive_progress: {
      processed: 4,
      total: 5,
      pending: [{ id: 'CASE-9', kind: 'case', reason: 'peer_pending' }],
      retry: 'restore'
    }
  });

  await rt.archiveRelease('REL-200', false);

  assert.equal(rt.toasts.length, 1);
  assert.equal(rt.toasts[0].opts.level, 'warn');
  assert.match(rt.toasts[0].msg, /4\/5/);
  assert.match(rt.toasts[0].msg, /CASE-9/);
  assert.match(rt.toasts[0].msg, /협업 작업 진행 중/);
  assert.equal(rt.toasts[0].opts.action, '복원 재시도');

  await rt.toasts[0].opts.onAction();
  assert.equal(rt.requests[1].url, '/api/releases/REL-200/archive');
  assert.equal(rt.requests[1].body.archived, false);
});

test('CASE-NERV-1580: empty pending or omitted archive_progress completes archive normally', async () => {
  const rt = loadArchiveRuntime({
    archived: true,
    archive_progress: { processed: 23, total: 23, pending: [], retry: 'archive' }
  });

  await rt.archiveRelease('REL-300', true);

  assert.equal(rt.toasts.length, 1);
  assert.equal(rt.toasts[0].opts.level, 'info');
  assert.match(rt.toasts[0].msg, /아카이브했습니다/);
  assert.equal(rt.storageMap.get('nerv.archivedReleases'), 'REL-300');
});

test('CASE-NERV-1580: batch archive separates completed vs pending releases, prevents false batch completion, and retries only pending IDs', async () => {
  const rt = loadArchiveRuntime((url) => {
    if (url.includes('REL-OK')) {
      return { archived: true };
    }
    return {
      archived: false,
      archive_progress: {
        processed: 22,
        total: 23,
        pending: [{ id: 'CASE-1', kind: 'case', reason: 'running' }],
        retry: 'archive'
      }
    };
  });

  await rt.batchHandlers.archive_releases_batch({ releaseIds: ['REL-OK', 'REL-PEND'] }, 1);

  assert.equal(rt.notices.length, 0, 'must not show full batch completion notice when any release is pending');
  assert.equal(rt.toasts.length, 1);
  assert.equal(rt.toasts[0].opts.level, 'warn');
  assert.match(rt.toasts[0].msg, /완료 1건/);
  assert.match(rt.toasts[0].msg, /보류 1건/);
  assert.match(rt.toasts[0].msg, /CASE-1/);
  assert.equal(rt.storageMap.get('nerv.archivedReleases'), 'REL-OK', 'only completed release may be cached as archived');
});

test('CASE-NERV-1580: ReleaseDetailCard & Releases render persistent archive_progress from GET /api/releases with all kinds/reasons and KO/EN i18n parity', () => {
  const detailSrc = fs.readFileSync(detailJavaPath, 'utf8');
  const releasesSrc = fs.readFileSync(releasesJavaPath, 'utf8');
  const cssSrc = fs.readFileSync(relCssPath, 'utf8');

  assert.match(detailSrc, /"archive-progress"/);
  assert.match(detailSrc, /obj\(row,\s*"archive_progress"\)/);
  assert.match(detailSrc, /rel-archive-progress/);
  assert.match(detailSrc, /rel-archive-retry-btn/);
  for (const kind of ['case', 'issue', 'feedback']) {
    assert.match(detailSrc, new RegExp(`releases\\.archive\\.kind\\.${kind}`));
  }
  for (const reason of ['running', 'state', 'write_failed', 'peer_pending']) {
    assert.match(detailSrc, new RegExp(`releases\\.archive\\.reason\\.${reason}`));
  }
  assert.match(releasesSrc, /serverUnarchivedReleases/, 'Releases.java must reconcile localStorage against server archived:false rows');
  assert.match(cssSrc, /\.rel-archive-progress\s*\{/);

  const shellKo = JSON.parse(fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const shellEn = JSON.parse(fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/i18n/language.en.json'), 'utf8'));
  const relKo = JSON.parse(fs.readFileSync(path.join(uiRoot, 'releases-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const relEn = JSON.parse(fs.readFileSync(path.join(uiRoot, 'releases-ui/src/main/i18n/language.en.json'), 'utf8'));

  for (const k of [
    'shell.archive.pending_more', 'shell.archive.reason.running', 'shell.archive.reason.state',
    'shell.archive.reason.write_failed', 'shell.archive.reason.peer_pending',
    'shell.archive.retry_archive', 'shell.archive.retry_restore',
    'shell.done.release_archive_pending', 'shell.done.release_restore_pending',
    'shell.done.release_archived_batch_partial', 'shell.progress.archive_batch_item_pending'
  ]) {
    assert.ok(shellKo[k], `shell ko missing ${k}`);
    assert.ok(shellEn[k], `shell en missing ${k}`);
  }
  for (const k of [
    'releases.archive.progress.archiveTitle', 'releases.archive.progress.restoreTitle',
    'releases.archive.progress.count', 'releases.archive.progress.archiveGuide',
    'releases.archive.progress.restoreGuide', 'releases.archive.retryArchive',
    'releases.archive.retryRestore', 'releases.archive.kind.case',
    'releases.archive.kind.issue', 'releases.archive.kind.feedback',
    'releases.archive.reason.running', 'releases.archive.reason.state',
    'releases.archive.reason.write_failed', 'releases.archive.reason.peer_pending'
  ]) {
    assert.ok(relKo[k], `releases ko missing ${k}`);
    assert.ok(relEn[k], `releases en missing ${k}`);
  }
});
