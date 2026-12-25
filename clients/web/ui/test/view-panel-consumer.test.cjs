const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

function read(rel) {
  return fs.readFileSync(path.join(uiRoot, rel), 'utf8');
}

test('CASE-NERV-700: View.panel and View.panelAt expose explicit Consumer<HTMLElement> overloads and restore previous panelRoot', () => {
  const viewJava = read('ui-components/src/main/java/dev/sayaya/nerv/components/View.java');

  assert.match(viewJava, /import java\.util\.function\.Consumer;/, 'View.java must import Consumer');
  assert.match(
    viewJava,
    /public static HTMLElement panel\(String key,\s*Consumer<HTMLElement> draw,\s*Object\.\.\. inputs\)/,
    'View.panel must provide Consumer<HTMLElement> overload'
  );
  assert.match(
    viewJava,
    /public static HTMLElement panelAt\(HTMLElement parent,\s*String key,\s*Consumer<HTMLElement> draw,\s*Object\.\.\. inputs\)/,
    'View.panelAt must provide Consumer<HTMLElement> overload'
  );
  assert.match(
    viewJava,
    /HTMLElement prev = panelRoot;\s*panelRoot = staging;\s*try\s*\{\s*if \(draw != null\) draw\.accept\(staging\);\s*\}\s*finally\s*\{\s*panelRoot = prev;\s*\}/,
    'View.panelAt must pass staging root to Consumer and safely restore previous panelRoot'
  );
});

test('CASE-NERV-700: core screen panels pass explicit panelRoot parameter instead of capturing outer container', () => {
  const inboxJava = read('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/Inbox.java');
  const inboxCardJava = read('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxDecisionCard.java');
  const casesJava = read('cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java');
  const caseDetailJava = read('cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseDetailPanel.java');
  const releasesJava = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/Releases.java');
  const seatsJava = read('seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java');

  assert.match(inboxJava, /panel\("decision\/"\s*\+\s*cardKey,\s*panelRoot\s*->\s*decisionCard\.renderDecision\(panelRoot,/, 'Inbox.java must mount decision card via panelRoot consumer');
  assert.match(inboxCardJava, /void renderDecision\(HTMLElement mountParent,/, 'InboxDecisionCard must accept explicit mountParent');
  assert.match(casesJava, /panel\("squads",\s*panelRoot\s*->\s*SquadMatrix\.render\(panelRoot,/, 'Cases.java must pass panelRoot to SquadMatrix');
  assert.match(casesJava, /panelAt\(preview,\s*"preview\/"\s*\+\s*id,\s*panelRoot\s*->/, 'Cases.java preview panelAt must pass panelRoot');
  assert.match(caseDetailJava, /panelAt\(lineageSlot,\s*"case-lineage-bar",\s*panelRoot\s*->/, 'CaseDetailPanel lineage bar must pass panelRoot');
  assert.match(releasesJava, /panel\("value-stream",\s*panelRoot\s*->\s*ReleaseValueStream\.render\(panelRoot,/, 'Releases.java value-stream must pass panelRoot');
  assert.match(seatsJava, /panel\("team-hub-live-strip",\s*panelRoot\s*->\s*SeatHubTabs\.renderLiveTeamStrip\(panelRoot,/, 'Seats.java live strip must pass panelRoot');
});
