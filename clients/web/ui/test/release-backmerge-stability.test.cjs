'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const RELEASES_DIR = path.resolve(__dirname, '../releases-ui/src/main/java/dev/sayaya/nerv/releases');
const read = (file) => fs.readFileSync(path.join(RELEASES_DIR, file), 'utf8');

test('CASE-NERV-1222: Releases strips volatile timestamps from releaseGraphSignature and repoHeadsSignature', () => {
  const releases = read('Releases.java');
  assert.match(releases, /VOLATILE_TIMESTAMP_KEYS/);
  assert.match(releases, /static JSONValue stripVolatileTimestamps\(JSONValue val\)/);
  assert.match(releases, /String repoHeadsSignature\(JSONValue repoHeads\)/);
  assert.match(releases, /stripVolatileTimestamps\(row\.get\(k\)\)/);
});

test('CASE-NERV-1222: ReleasePipelineGraph keys releases-detail on structural identity, not full finalSelectedRow JSON', () => {
  const pipe = read('ReleasePipelineGraph.java');
  assert.match(pipe, /host\.repoHeadsSignature\(payload\.get\("repo_heads"\)\)/);
  const detailStart = pipe.indexOf('panelAt(detailHost, "releases-detail"');
  const panelEnd = pipe.indexOf('if (!emptyDueToArchive', detailStart);
  const detailEnd = pipe.indexOf('void drawPipelineEdges', detailStart);
  assert.ok(detailStart > 0 && panelEnd > detailStart && detailEnd > panelEnd);
  const panelBlock = pipe.slice(detailStart, panelEnd);
  const detailBlock = pipe.slice(detailStart, detailEnd);
  assert.doesNotMatch(
    panelBlock,
    /,\s*finalSelectedRow\s*,/,
    'releases-detail panelAt must not pass raw finalSelectedRow as cache key'
  );
  assert.match(detailBlock, /detailHost\.querySelector\("\.rel-pipe-detail-card-host"\)/);
  assert.match(detailBlock, /host\.renderReleaseDetailCard\(/);
});

test('CASE-NERV-1222: ReleaseDetailCard mounts stable rel-detail-card-shell and granular sub-panels', () => {
  const detail = read('ReleaseDetailCard.java');
  assert.match(detail, /panelAt\(target, "rel-detail-card-shell"/);
  assert.match(detail, /data-rel-slot/);
  for (const subPanel of ['rel-lineage', 'rel-pred-gap', 'rel-cta', 'rel-summary', 'rel-meta', 'rel-retro', 'rel-reports']) {
    assert.match(detail, new RegExp(`panelAt\\([^,]+,\\s*"${subPanel}"`), `missing granular sub-panel: ${subPanel}`);
  }
  assert.match(detail, /setTextIfChanged\(badgeEl, cardBadge\)/);
  assert.match(detail, /ReleaseBackmergePanel\.render\(c, row, relState == ReleaseState\.BACK_MERGING\)/);
});

test('CASE-NERV-1222: ReleaseBackmergePanel patches status, meta, stepper, body, and <details> in-place', () => {
  const bm = read('ReleaseBackmergePanel.java');
  assert.match(bm, /host\.querySelector\(":scope > \.rel-backmerge-panel"\)/);
  assert.match(bm, /createPanelSkeleton\(host\)/);
  assert.match(bm, /syncStepperInPlace\(stepper/);
  assert.match(bm, /setTextIfChanged\(statusBadge, statusLabel\(status\)\)/);
  assert.match(bm, /setTextIfChanged\(updatedEl,/);
  assert.match(bm, /setTextIfChanged\(histSummary,/);
  assert.match(bm, /data-bm-slot="history"|setAttribute\("data-bm-slot", "history"\)/);
});
