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
