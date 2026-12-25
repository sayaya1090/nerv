'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const graphJavaPath = path.resolve(
  __dirname,
  '../releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePipelineGraph.java',
);
const detailCardJavaPath = path.resolve(
  __dirname,
  '../releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseDetailCard.java',
);
const demoSmokePath = path.resolve(__dirname, '../demo/demo-smoke.cjs');

test('CASE-NERV-778: ReleasePipelineGraph removes duplicate archive toggle, node milestone list, and node mini-action footer', () => {
  const src = fs.readFileSync(graphJavaPath, 'utf8');
  assert.doesNotMatch(src, /releases\.graph\.showArchived/);
  assert.doesNotMatch(src, /rel-pipe-node-gates/);
  assert.doesNotMatch(src, /rel-pipe-node-actions/);
  // Top-of-pipeline Production Gate CTA banner remains as the unified pipeline-level CTA.
  assert.match(src, /rel-pipe-gate-cta-slot/);
});

test('CASE-NERV-778: ReleaseDetailCard removes bottom deploy-request-box and unifies deploy approval CTA in #release-primary-cta-bar', () => {
  const src = fs.readFileSync(detailCardJavaPath, 'utf8');
  assert.doesNotMatch(src, /deploy-request-box/);
  assert.match(src, /id\s*=\s*"release-primary-cta-bar"/);
  assert.match(src, /needsProdApprovalRequest/);
  assert.match(src, /reqBtn\.classList\.add\("request-deploy-btn"\)/);
  assert.match(src, /awaitingProdApproval/);
});

test('CASE-NERV-778: demo-smoke.cjs triggers .request-deploy-btn directly without legacy details.deploy-request-box', () => {
  const src = fs.readFileSync(demoSmokePath, 'utf8');
  assert.doesNotMatch(src, /deploy-request-box/);
  assert.match(src, /newRelCard\.locator\('\.request-deploy-btn'\)\.click\(\)/);
});

test('CASE-NERV-778: Releases.java removes redundant top ReleaseValueStream workbench panel', () => {
  const releasesJavaPath = path.resolve(
    __dirname,
    '../releases-ui/src/main/java/dev/sayaya/nerv/releases/Releases.java',
  );
  const src = fs.readFileSync(releasesJavaPath, 'utf8');
  assert.doesNotMatch(src, /panel\("value-stream"/);
  assert.doesNotMatch(src, /ReleaseValueStream\.render/);
});
