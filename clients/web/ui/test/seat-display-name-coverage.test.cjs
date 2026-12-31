'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');
const read = rel => fs.readFileSync(path.join(uiRoot, rel), 'utf8');

test('CASE-NERV-1458: inbox, case detail, and release proposal render seatDisplayName/seat_names instead of raw seat_id', () => {
  const propEditor = read('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxProposalEditor.java');
  assert.match(propEditor, /String seatLabel = seatDisplayName\(payload, sId\);\s*add\(opt, "div", seatLabel\)\.setAttribute\("slot", "headline"\);/);
  assert.match(propEditor, /String seatChipLabel = seatDisplayName\(payload, s\);\s*HTMLElement seatChip = add\(summaryChips, "span", seatChipLabel\);/);
  assert.doesNotMatch(propEditor, /add\(summaryChips, "span", s\)/);

  const decActions = read('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxDecisionActions.java');
  const dropdownMatches = decActions.match(/String seatLabel = seatDisplayName\(payload, seatId\);\s*add\(opt, "div", seatLabel\)\.setAttribute\("slot", "headline"\);/g) || [];
  assert.equal(dropdownMatches.length, 2, 'both directive and inquiry seat dropdowns must use seatDisplayName(payload, seatId)');
  assert.match(decActions, /String seatLabel = seatDisplayName\(payload, seat\);/, 'inquiry thread must resolve target_seat via seatDisplayName');
  assert.doesNotMatch(decActions, /add\(opt, "div", seatId\)\.setAttribute\("slot", "headline"\)/);

  const remotePanel = read('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxRemotePanel.java');
  assert.match(remotePanel, /seatDisplayName\(host\.currentPayload, roleSeatId\)/);
  assert.doesNotMatch(remotePanel, /add\(row, "strong", str\(rd, "seat_id"\)\)/);

  const overviewTab = read('cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseDetailOverviewTab.java');
  assert.match(overviewTab, /seatDisplayName\(payload, str\(audit, "selected"\)\)/);
  assert.match(overviewTab, /seatDisplayName\(payload, str\(candidate, "seat_id"\)\)/);
  assert.match(overviewTab, /seatDisplayName\(payload, str\(d,\s*"seat_id"\)\)/);

  const relProposal = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseProposal.java');
  assert.match(relProposal, /str\(seatNames, seat\)\.trim\(\)/);
  const relForm = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePlanForm.java');
  assert.match(relForm, /new ReleaseProposal\(panel, planners, obj\(payload, "seat_names"\)/);
});
