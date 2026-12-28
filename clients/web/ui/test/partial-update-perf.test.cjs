'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-436: coarse panels are split in releases, hub, and agents; renderPanel preserves details/scroll; request supports ETag 304', () => {
  const routingJs = ['00-core-api-cache.js', '02-core-panel-engine.js', '05-core-routing-nav.js'].map(f => fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js', f), 'utf8')).join('\n');
  const releasesJava = fs.readFileSync(path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/Releases.java'), 'utf8');
  const pipelineJava = fs.readFileSync(path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePipelineGraph.java'), 'utf8');
  const hubJava = fs.readFileSync(path.join(uiRoot, 'hub-ui/src/main/java/dev/sayaya/nerv/hub/Hub.java'), 'utf8');
  const agentsJava = [
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java',
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsWorkloadMatrix.java',
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsSchedulerPanel.java',
  ].map(p => fs.readFileSync(path.join(uiRoot, p), 'utf8')).join('\n');

  // 1. Releases: separate pipeline graph & selected stage/release detail panelAt
  assert.match(releasesJava, /pipelineGraph\.renderReleaseGraph\(/, 'Releases.java should delegate panel splitting to ReleasePipelineGraph');
  assert.match(pipelineJava, /panelAt\(graphSlot,\s*"releases-graph"/, 'ReleasePipelineGraph should mount releases-graph as its own panelAt');
  assert.match(pipelineJava, /panelAt\(detailHost,\s*"releases-detail"/, 'ReleasePipelineGraph should mount releases-detail as its own panelAt');

  // 2. Hub: separate hub-tree and hub-doc panels
  assert.match(hubJava, /panelAt\(treeHost,\s*"hub-tree"/, 'Hub.java should mount hub-tree as its own panelAt');
  assert.match(hubJava, /panelAt\(canvas,\s*"hub-doc"/, 'Hub.java should mount hub-doc as its own panelAt');

  // 3. Agents: compact scheduler summary panel keyed on counts + routine editor preserved in 16-work.js (#1074)
  const workJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/16-work.js'), 'utf8');
  assert.match(agentsJava, /panel\("scheduler",/, 'AgentsSchedulerPanel should isolate scheduler summary bar in its own panel');
  assert.match(workJs, /work-routine-editor-host/, '16-work.js should isolate routine editor host across live DOM reconciliation');

  // 4. renderPanel <details> and scroll position preservation
  assert.match(routingJs, /function snapshotPanelUiState\(nodes\)/, '00-core-routing-api.js should define snapshotPanelUiState');
  assert.match(routingJs, /function restorePanelUiState\(nodes,\s*snap\)/, '00-core-routing-api.js should define restorePanelUiState');
  assert.match(routingJs, /const uiSnap = panel \? snapshotPanelUiState\(panel\.nodes\) : null;/, 'renderPanel should snapshot UI state before replacement');
  assert.match(routingJs, /if \(uiSnap\) restorePanelUiState\(nodes,\s*uiSnap\);/, 'renderPanel should restore UI state after mount');

  // 5. ETag / If-None-Match / 304 cache in request()
  assert.match(routingJs, /const etagCache = new Map\(\);/, '00-core-routing-api.js should maintain an in-memory etagCache');
  assert.match(routingJs, /"If-None-Match":cached\.etag/, 'request() should send If-None-Match when cached ETag exists');
  assert.match(routingJs, /if \(res\.status === 304 && cached\)\s*\{\s*return cached\.data;\s*\}/, 'request() should reuse cached payload on 304 Not Modified');
});

test('CASE-NERV-436: snapshotPanelUiState and restorePanelUiState preserve open <details> and scrollTop across panel replacement', () => {
  const routingJs = ['00-core-api-cache.js', '02-core-panel-engine.js', '05-core-routing-nav.js'].map(f => fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js', f), 'utf8')).join('\n');
  const startIdx = routingJs.indexOf('function collectPanelElements(');
  const endIdx = routingJs.indexOf('// Each renderer owns complete nodes');
  assert.ok(startIdx > 0 && endIdx > startIdx, 'expected panel UI state helpers in 00-core-routing-api.js');
  const snippet = routingJs.slice(startIdx, endIdx);
  const factory = new Function(`${snippet}; return { snapshotPanelUiState, restorePanelUiState };`);
  const { snapshotPanelUiState, restorePanelUiState } = factory();

  function makeEl(tag, opts = {}) {
    const el = {
      nodeType: 1,
      tagName: tag.toUpperCase(),
      id: opts.id || '',
      className: opts.className || '',
      open: Boolean(opts.open),
      scrollTop: opts.scrollTop || 0,
      scrollLeft: opts.scrollLeft || 0,
      children: opts.children || [],
      hasAttribute(attr) { return attr === 'open' ? this.open : false; },
      matches(sel) { return sel === '*' || sel.toLowerCase() === this.tagName.toLowerCase(); },
      querySelectorAll(sel) {
        const res = [];
        const walk = list => {
          for (const c of list) {
            if (c.matches(sel)) res.push(c);
            walk(c.children);
          }
        };
        walk(this.children);
        return res;
      }
    };
    return el;
  }

  const oldCard = makeEl('div', {
    className: 'card',
    scrollTop: 180,
    scrollLeft: 12,
    children: [
      makeEl('details', { className: 'card-meta-details', open: true }),
      makeEl('details', { className: 'card-meta-details', open: false }),
      makeEl('div', { id: 'inner-scroll', scrollTop: 340 })
    ]
  });

  const snap = snapshotPanelUiState([oldCard]);
  assert.ok(snap, 'snapshot should capture open details and scroll offsets');

  const newCard = makeEl('div', {
    className: 'card',
    scrollTop: 0,
    scrollLeft: 0,
    children: [
      makeEl('details', { className: 'card-meta-details', open: false }),
      makeEl('details', { className: 'card-meta-details', open: false }),
      makeEl('div', { id: 'inner-scroll', scrollTop: 0 })
    ]
  });

  restorePanelUiState([newCard], snap);
  assert.equal(newCard.children[0].open, true, 'first <details> should be reopened');
  assert.equal(newCard.children[1].open, false, 'second <details> should stay closed');
  assert.equal(newCard.scrollTop, 180, 'outer scrollTop should be restored');
  assert.equal(newCard.scrollLeft, 12, 'outer scrollLeft should be restored');
  assert.equal(newCard.children[2].scrollTop, 340, 'inner scrollTop should be restored');
});
