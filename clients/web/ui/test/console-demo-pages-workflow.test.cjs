'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const repoRoot = path.resolve(__dirname, '../../../..');
const workflowPath = path.join(repoRoot, '.github/workflows/console-demo-pages.yml');
const releasePlanFormPath = path.join(
  repoRoot,
  'clients/web/ui/releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePlanForm.java',
);

test('CASE-NERV-771: console-demo-pages.yml skips duplicate Chromium smoke by default and exposes opt-in run_smoke input', () => {
  const src = fs.readFileSync(workflowPath, 'utf8');
  assert.match(src, /run_smoke:\s*\n[\s\S]*?type:\s*boolean\s*\n\s*default:\s*false/);
  assert.match(src, /if:\s*\$\{\{\s*inputs\.run_smoke\s*==\s*true\s*\}\}/);
  assert.match(src, /Publish to \$\{\{ env\.DEMO_REPO \}\} \(gh-pages\)/);
});

test('CASE-NERV-771: ReleasePlanForm.java renders unmerged back-merge warning banner and base_branch override', () => {
  const bannerPath = path.join(
    repoRoot,
    'clients/web/ui/releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePlanBackmergeBanner.java',
  );
  const src = fs.readFileSync(releasePlanFormPath, 'utf8') + '\n' + fs.readFileSync(bannerPath, 'utf8');
  assert.match(src, /unmerged_backmerge_warnings/);
  assert.match(src, /new-rel-backmerge-warning/);
  assert.match(src, /suggested_base_branch/);
  assert.match(src, /backmerge_case_id/);
  assert.match(src, /body\.put\("base_branch"/);
});

const { checkSpace } = require('../demo/runner-space.cjs');
const { spawnSync } = require('node:child_process');

test('Pages checks available blocks on each volume and fails closed on unknown paths', () => {
  const env = { GITHUB_WORKSPACE: '/work', RUNNER_TEMP: '/runner/_work/_temp' };
  for (const low of ['/work', env.RUNNER_TEMP, '/runner/_diag', '/external']) {
    const logs = [];
    const paths = low === '/external' ? {...env, NERV_RUNNER_DIAG_DIR: low} : env;
    assert.equal(checkSpace(paths, dir => ({
      bsize: 4096, bavail: (dir === low ? 2047 : 4096) * 256, bfree: 99999999
    }), line => logs.push(line)), false);
    assert.equal(logs.filter(l => l.includes('available=')).length, 3);
    assert.match(logs.join('\n'), /::error::.*available=2047/);
  }
  const logs = [];
  assert.equal(checkSpace(env, () => ({bsize: 4096, bavail: 2048 * 256}), l => logs.push(l)), true);
  assert.equal(logs.filter(l => l.startsWith('::warning::')).length, 3);
  assert.equal(checkSpace(env, () => { throw new Error('unreadable'); }, () => {}), false);
});

test('Pages workflow gates build and publish, and diagnoses failures without retry', () => {
  const workflow = fs.readFileSync(workflowPath, 'utf8');
  const stages = workflow.split('run: node demo/runner-space.cjs');
  assert.equal(stages.length, 3);
  assert.match(stages[0], /actions\/checkout/);
  assert.match(stages[1], /assembleConsole[\s\S]*build-demo\.mjs[\s\S]*ci-smoke\.py/);
  assert.match(stages[2], /id: publish[\s\S]*git push[\s\S]*failure\(\) && steps.publish.outcome == 'failure'[\s\S]*compare remote gh-pages[\s\S]*node demo\/runner-space.cjs/i);
  assert.equal(workflow.match(/git push/g).length, 1);
  assert.doesNotMatch(workflow, /continue-on-error/);
});

test('Pages blocks low space, records success and preserves post-push recording failure', t => {
  const workflow = fs.readFileSync(workflowPath, 'utf8');
  const publish = workflow.split('id: publish')[1].split('run: |')[1].split('\n      - name:')[0];
  const root = fs.mkdtempSync(path.join(require('node:os').tmpdir(), 'pages-space-'));
  t.after(() => fs.rmSync(root, {recursive: true, force: true}));
  fs.mkdirSync(path.join(root, 'build/demo'), {recursive: true});
  fs.mkdirSync(path.join(root, 'demo'));
  fs.copyFileSync(path.join(__dirname, '../demo/runner-space.cjs'), path.join(root, 'demo/runner-space.cjs'));
  fs.writeFileSync(path.join(root, 'mock.cjs'), "require('node:fs').statfsSync = () => ({bsize: 4096, bavail: Number(process.env.BLOCKS)});");
  // Execute the workflow's shell with fake network commands and no credentials.
  const script = [
    'git() { case "$1" in rev-parse) echo deadbeef;; push) echo mock-push;; esac; }',
    'ssh-keyscan() { echo stub; }',
    'node demo/runner-space.cjs',
    publish
  ].join('\n');
  const run = (blocks, summary) => spawnSync('bash', ['-ec', script], {
    cwd: root, encoding: 'utf8', env: {
      PATH: process.env.PATH, TMPDIR: root, GITHUB_WORKSPACE: root, RUNNER_TEMP: root,
      NODE_OPTIONS: '--require=./mock.cjs', BLOCKS: String(blocks),
      DEPLOY_KEY: 'fixture', GITHUB_SHA: 'a'.repeat(40), GITHUB_RUN_ID: '123',
      GITHUB_RUN_ATTEMPT: '1', GITHUB_STEP_SUMMARY: summary
    }
  });
  const summary = path.join(root, 'summary');
  const blocked = run(0, summary);
  assert.equal(blocked.status, 1, blocked.stderr);
  assert.match(blocked.stdout, /::error::.*available=0/);
  assert.doesNotMatch(blocked.stdout, /mock-push/);
  const normal = run(4096 * 256, summary);
  assert.equal(normal.status, 0, normal.stderr);
  assert.ok(fs.readFileSync(summary, 'utf8').includes('candidate=' + 'a'.repeat(40) + ' gh-pages=deadbeef'));
  // A directory rejects the append on macOS as well as Linux.
  const failed = run(4096 * 256, root);
  assert.equal(failed.status, 1, failed.stderr);
  assert.match(failed.stdout, /Publish intent:.*gh-pages=deadbeef run=123 attempt=1[\s\S]*mock-push[\s\S]*Push returned success/);
  assert.equal(failed.stdout.match(/mock-push/g).length, 1);
});
