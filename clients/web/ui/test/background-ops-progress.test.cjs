const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

function read(rel) {
  return fs.readFileSync(path.join(uiRoot, rel), 'utf8');
}

test('CASE-NERV-676: decouples progress from blocking #confirm modal with opKey backgroundOps$ store and toolbar popover', () => {
  const indexHtml = read('shell-ui/src/main/webapp/index.html');
  const navJs = read('shell-ui/src/main/webapp/js/08-confirm-and-actions.js');
  const actionsJs = read('shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js');
  const consoleJs = read('shell-ui/src/main/webapp/console.js');
  const cssPart = read('shell-ui/src/main/webapp/css/18-domain-hubs-and-drawers.css');
  const consoleCss = read('shell-ui/src/main/webapp/console.css');

  // 1. Toolbar multi-job chip & popover markup
  assert.match(indexHtml, /id="bg-ops-toggle"/, 'index.html must include #bg-ops-toggle toolbar chip');
  assert.match(indexHtml, /id="bg-ops-popover"/, 'index.html must include #bg-ops-popover container');
  assert.match(indexHtml, /id="bg-ops-list"/, 'index.html must include #bg-ops-list');

  // 2. Multi-job opKey reactive store & no blocking openProgressOnlyConfirm
  assert.match(navJs, /const backgroundOpsMap = new Map\(\);/, 'must store concurrent ops in Map keyed by opKey');
  assert.match(navJs, /window\.__nerv_background_ops\$\s*=\s*backgroundOps\$/, 'must expose backgroundOps$ BehaviorSubject');
  assert.match(navJs, /window\.__nervBackgroundOps\s*=/, 'must expose window.__nervBackgroundOps controller');
  assert.doesNotMatch(navJs, /function openProgressOnlyConfirm\(/, 'blocking openProgressOnlyConfirm must be removed');
  assert.doesNotMatch(navJs, /\bstopConfirmProgress\s*\(/, 'openConfirm/closeConfirm must not call removed stopConfirmProgress()');
  assert.match(navJs, /function syncInlineBackgroundOps\(\)/, 'must mount contextual inline progress bars');
  assert.match(navJs, /function syncBgOpsPopover\(\)/, 'must sync toolbar multi-job popover');
  assert.ok(consoleJs.includes('__nerv_background_ops$'), 'assembled console.js must include backgroundOps$');

  // 3. submitDecision closes #confirm immediately before async requests and tracks opKey
  assert.match(
    actionsJs,
    /async function submitDecision\(\)\s*\{[\s\S]*?pending=null;\s*submitting=false;\s*closeConfirm\(\);[\s\S]*?const opKey = startBackgroundOp\(action\);[\s\S]*?finishBackgroundOp\(opKey\);/,
    'submitDecision must close #confirm immediately and track progress via startBackgroundOp/finishBackgroundOp'
  );
  assert.doesNotMatch(actionsJs, /startConfirmProgress\(/, 'submitDecision must not call blocking startConfirmProgress');

  // 4. CSS styles & reduced-motion guard
  assert.match(cssPart, /\.bg-ops-popover\s*\{/, 'CSS must style .bg-ops-popover');
  assert.match(cssPart, /\.nerv-inline-op-progress\s*\{/, 'CSS must style .nerv-inline-op-progress');
  assert.match(cssPart, /@media\s*\(prefers-reduced-motion:\s*reduce\)\s*\{[^}]*\.bg-ops-dot/s, 'CSS must guard pulse animation under prefers-reduced-motion');
  assert.ok(consoleCss.includes('.nerv-inline-op-progress'), 'assembled console.css must include inline op progress styles');
});

test('CASE-NERV-676: concurrent background ops keyed by opKey receive SSE progress updates without overwriting each other', () => {
  const navJs = read('shell-ui/src/main/webapp/js/08-confirm-and-actions.js');
  const startIdx = navJs.indexOf('function buildBackgroundOpKey(action)');
  const endIdx = navJs.indexOf('function emitBackgroundOps()');
  assert.ok(startIdx > 0 && endIdx > startIdx, 'must locate opKey helpers');

  const keyFn = new Function('t', navJs.slice(startIdx, endIdx) + '\nreturn { buildBackgroundOpKey, targetIdForBackgroundOp, routeForBackgroundOp };');
  const { buildBackgroundOpKey, targetIdForBackgroundOp, routeForBackgroundOp } = keyFn((k, fb) => fb);

  const keyA = buildBackgroundOpKey({ kind: 'merge_release_prs', releaseId: 'REL-100' });
  const keyB = buildBackgroundOpKey({ kind: 'deploy', releaseId: 'REL-200', stageId: 'prod' });
  const keyC = buildBackgroundOpKey({ kind: 'restart_seat', seatId: 'SEAT-MAGI' });
  const keyD = buildBackgroundOpKey({ kind: 'decision', body: { case_id: 'CASE-1', decision_id: 'DEC-1' } });

  assert.equal(keyA, 'merge_release_prs:REL-100');
  assert.equal(keyB, 'deploy:REL-200:prod');
  assert.equal(keyC, 'restart_seat:SEAT-MAGI');
  assert.equal(keyD, 'decision:CASE-1/DEC-1');
  assert.equal(new Set([keyA, keyB, keyC, keyD]).size, 4, 'distinct concurrent operations must have distinct opKeys');
  assert.equal(targetIdForBackgroundOp({ kind: 'decision', body: { case_id: 'CASE-1', decision_id: 'DEC-1' } }), 'DEC-1');
  assert.equal(routeForBackgroundOp({ kind: 'deploy', releaseId: 'REL-200', stageId: 'prod' }), '/releases/REL-200');
  assert.equal(routeForBackgroundOp({ kind: 'restart_seat', seatId: 'SEAT-MAGI' }), '/companions/SEAT-MAGI');
});
