const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

function read(rel) {
  return fs.readFileSync(path.join(uiRoot, rel), 'utf8');
}

test('CASE-NERV-649: left navigation rail separates 3 domain groups without breaking rail child indexing', () => {
  const navJs = read('shell-ui/src/main/webapp/js/05-core-routing-nav.js');
  const baseCss = read('shell-ui/src/main/webapp/css/01-shell-layout.css') + '\n' + read('shell-ui/src/main/webapp/css/01b-base-controls.css');
  const consoleCss = read('shell-ui/src/main/webapp/console.css');

  assert.match(navJs, /railGroupForMenu/, '05-core-routing-nav.js must classify rail items into 3 domain groups');
  assert.match(navJs, /a\.dataset\.railGroup\s*=\s*group/, 'each rail destination should carry data-rail-group');
  assert.match(navJs, /a\.classList\.add\("rail-group-start"\)/, 'group transitions must mark .rail-group-start');
  assert.match(baseCss, /#railNav\s+\.dest\.rail-group-start\s*\{/, '01-base-and-shell.css must style .rail-group-start divider');
  assert.ok(consoleCss.includes('#railNav .dest.rail-group-start'), 'assembled console.css must include rail group divider styles');
});

test('CASE-NERV-649: cases-ui renders inline calibrated ETA chips on cards and detail lineage bar', () => {
  const casesJava = read('cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java');
  const detailJava = read('cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseDetailPanel.java');

  assert.match(casesJava, /formatInlineCaseEta/, 'Cases.java must format inline forecast ETA');
  assert.match(casesJava, /case-eta-chip/, 'Cases.java must render .case-eta-chip on active/queued cards');
  assert.match(detailJava, /Cases\.formatInlineCaseEta/, 'CaseDetailPanel.java must display inline ETA in detail lineage bar');
});

test('CASE-NERV-649: inbox-ui surfaces clickable RoleDossier chip backed by /api/inbox seat_dossiers', () => {
  const inboxCard = read('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxDecisionCard.java');
  const inboxJava = read('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/Inbox.java');

  assert.match(inboxJava, /"seat_dossiers"/, 'Inbox.java must track seat_dossiers in payload signature');
  assert.match(inboxCard, /formatDossierChipLabel/, 'InboxDecisionCard.java must format RoleDossier summary chip');
  assert.match(inboxCard, /inbox-dossier-chip/, 'InboxDecisionCard.java must render .inbox-dossier-chip');
  assert.match(inboxCard, /data-dossier-seat/, 'InboxDecisionCard.java must tag dossier chip with data-dossier-seat');
});
