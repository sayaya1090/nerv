'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const uiRoot = path.resolve(__dirname, '..');

function read(rel) {
  return fs.readFileSync(path.join(uiRoot, rel), 'utf8');
}

function loadEntityLinkHelpers() {
  const src = read('shell-ui/src/main/webapp/js/05-core-routing-nav.js');
  const start = src.indexOf('  function entityKindForId(');
  const end = src.indexOf('  function syncWorkspaceURL(', start);
  assert.ok(start > 0 && end > start, 'entity link helpers must exist in 05-core-routing-nav.js');
  const snippet = src.slice(start, end);

  const navCalls = [];
  function createMockEl(tag) {
    const el = {
      tagName: String(tag).toUpperCase(),
      className: '',
      href: '',
      textContent: '',
      title: '',
      dataset: {},
      children: [],
      parent: null,
      listeners: new Map(),
      append(...nodes) {
        for (const n of nodes) {
          if (n && typeof n === 'object') n.parent = this;
          this.children.push(n);
        }
      },
      addEventListener(type, fn) {
        if (!this.listeners.has(type)) this.listeners.set(type, []);
        this.listeners.get(type).push(fn);
      },
      dispatch(type, evt) {
        for (const fn of this.listeners.get(type) || []) fn(evt);
      },
      closest(sel) {
        let cur = this;
        while (cur) {
          if (sel.toLowerCase() === 'a' && cur.tagName === 'A') return cur;
          cur = cur.parent;
        }
        return null;
      }
    };
    return el;
  }

  const sandbox = {
    document: {
      createElement: createMockEl,
      createTextNode: text => ({nodeType: 3, textContent: String(text)})
    },
    buildAppURL: p => '/console' + p + '?ws=nerv',
    go: p => navCalls.push(p),
    encodeURIComponent
  };
  vm.runInNewContext(
    `${snippet}\nthis.__exports = { entityKindForId, entityRouteForId, createEntityLink, appendLinkifiedEntityText };`,
    sandbox
  );
  return {...sandbox.__exports, createMockEl, navCalls};
}

test('CASE-NERV-1209: entityRouteForId and entityKindForId resolve CASE-, REL-, RRUN- canonical SPA routes', () => {
  const {entityKindForId, entityRouteForId} = loadEntityLinkHelpers();

  assert.equal(entityKindForId('CASE-NERV-1209'), 'case');
  assert.equal(entityRouteForId('CASE-NERV-1209'), '/work/cases/CASE-NERV-1209');

  assert.equal(entityKindForId('REL-2026.12.29-v0.10.107'), 'release');
  assert.equal(entityRouteForId('REL-2026.12.29-v0.10.107'), '/releases/REL-2026.12.29-v0.10.107');

  assert.equal(entityKindForId('RRUN-20261229-001'), 'run');
  assert.equal(entityRouteForId('RRUN-20261229-001'), '/work/runs/RRUN-20261229-001');

  assert.equal(entityRouteForId('PR-123'), '');
  assert.equal(entityRouteForId('CASE-'), '');
});

test('CASE-NERV-1209: appendLinkifiedEntityText linkifies mixed text, trims trailing dots, skips URLs, and prevents nested <a>', () => {
  const {appendLinkifiedEntityText, createMockEl, navCalls} = loadEntityLinkHelpers();

  const container = createMockEl('p');
  appendLinkifiedEntityText(
    container,
    '확인: CASE-NERV-1209, 선행 REL-2026.12.29-v0.10.107. 실행 RRUN-99 (경로 /work/cases/CASE-SKIP 제외)'
  );
  const links = container.children.filter(c => c.tagName === 'A');
  assert.equal(links.length, 3, 'should link CASE-, REL-, and RRUN- while skipping path-embedded CASE-SKIP');
  assert.equal(links[0].dataset.entityId, 'CASE-NERV-1209');
  assert.equal(links[0].href, '/console/work/cases/CASE-NERV-1209?ws=nerv');
  assert.equal(links[1].dataset.entityId, 'REL-2026.12.29-v0.10.107');
  assert.equal(links[1].textContent, 'REL-2026.12.29-v0.10.107');
  assert.equal(links[2].dataset.entityId, 'RRUN-99');

  // Click isolation + SPA navigation
  let stopped = false;
  let prevented = false;
  links[0].dispatch('click', {
    button: 0,
    ctrlKey: false,
    metaKey: false,
    shiftKey: false,
    altKey: false,
    stopPropagation: () => { stopped = true; },
    preventDefault: () => { prevented = true; }
  });
  assert.equal(stopped, true, 'click must stopPropagation to avoid parent card/row conflicts');
  assert.equal(prevented, true, 'plain click must preventDefault and use SPA go()');
  assert.deepEqual(navCalls, ['/work/cases/CASE-NERV-1209']);

  // Modifier click preserves native browser new-tab navigation
  let modPrevented = false;
  links[1].dispatch('click', {
    button: 0,
    ctrlKey: false,
    metaKey: true,
    shiftKey: false,
    altKey: false,
    stopPropagation: () => {},
    preventDefault: () => { modPrevented = true; }
  });
  assert.equal(modPrevented, false, 'Cmd/Ctrl+click must not preventDefault');
  assert.equal(navCalls.length, 1);

  // Nested <a> guard
  const outerAnchor = createMockEl('a');
  appendLinkifiedEntityText(outerAnchor, 'CASE-NERV-1209 REL-2026.12.29-v0.10.107');
  assert.equal(outerAnchor.children.filter(c => c.tagName === 'A').length, 0, 'must never create nested <a>');
  assert.equal(outerAnchor.children[0].textContent, 'CASE-NERV-1209 REL-2026.12.29-v0.10.107');
});

test('CASE-NERV-1209: Java EntityLinks and screen integrations are wired across releases, dashboard, work, inbox, and cases', () => {
  const entityLinksJava = read('ui-components/src/main/java/dev/sayaya/nerv/components/EntityLinks.java');
  const hostJava = read('nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java');
  const releaseDetail = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseDetailCard.java');
  const releasePR = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePRAndCIPanel.java');
  const releasePipe = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePipelineGraph.java');
  const releaseBm = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseBackmergePanel.java');
  const msKanban = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/MilestoneKanban.java');
  const msModal = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/MilestoneDetailModal.java');
  const inboxCard = read('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxDecisionCard.java');
  const inboxCtx = read('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxDecisionContextRenderer.java');
  const inboxRemote = read('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxRemotePanel.java');
  const inboxMain = read('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/Inbox.java');
  const casesMain = read('cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java');
  const caseDetail = read('cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseDetailPanel.java');
  const caseOverview = read('cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseDetailOverviewTab.java');
  const issueTriage = read('cases-ui/src/main/java/dev/sayaya/nerv/cases/IssueTriagePanel.java');
  const dashboardJs = read('shell-ui/src/main/webapp/js/16-dashboard.js');
  const workJs = read('shell-ui/src/main/webapp/js/16-work.js');
  const cssPart = read('shell-ui/src/main/webapp/css/01b-base-controls.css');

  assert.match(hostJava, /String buildAppURL\(String path\)/);
  assert.match(entityLinksJava, /isInsideAnchor/);
  assert.match(entityLinksJava, /evt\.stopPropagation\(\)/);
  assert.match(releaseDetail, /add\(bList, "div", ""\)/, 'rel-blocker-item must not be a <button> enclosing <a> links');
  assert.match(releaseDetail, /EntityLinks\.appendTextWithLinks\(textSpan, bText\)/);
  assert.match(releasePR, /EntityLinks\.link\(left, cid/);
  assert.match(releasePipe, /EntityLinks\.appendTextWithLinks\(ctaSub, ctaMetaText\)/);
  assert.match(releaseBm, /EntityLinks\.appendTextWithLinks\(reasonVal, reason\)/);
  assert.match(msKanban, /EntityLinks\.link\(cardHeadCode, relId/);
  assert.match(msModal, /EntityLinks\.link\(modalIdCode, relId/);
  assert.match(inboxCard, /EntityLinks\.bindKeyboardLink/);
  assert.match(inboxCtx, /EntityLinks\.link\(row, cid/);
  assert.match(inboxRemote, /EntityLinks\.fieldWithLinks/);
  assert.match(inboxMain, /EntityLinks\.appendTextWithLinks\(val, value\)/);
  assert.match(casesMain, /EntityLinks\.link\(vtText, cardVerifyRel/);
  assert.match(caseDetail, /EntityLinks\.link\(vCode, detailVerifyRel/);
  assert.match(caseOverview, /EntityLinks\.appendTextWithLinks\(dispP, line\)/);
  assert.match(issueTriage, /EntityLinks\.link\(caseBadge, activeCase/);
  // CASE-NERV-1528: Dashboard Action Required is now a pure bottleneck summary without individual item rows; release blockers still linkify entities.
  assert.match(dashboardJs, /appendLinkifiedEntityText\(p, line\)/);
  assert.match(workJs, /appendLinkifiedEntityText\(errTextEl, errPreview\)/);
  assert.match(cssPart, /a\.nerv-entity-link:focus-visible/);
});
