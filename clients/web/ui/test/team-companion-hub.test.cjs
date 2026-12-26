const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

function read(rel) {
  return fs.readFileSync(path.join(uiRoot, rel), 'utf8');
}

test('CASE-NERV-651: SeatHubTabs provides unified 5-tab companion detail view and live team strip', () => {
  const hubJava = read('seats-ui/src/main/java/dev/sayaya/nerv/seats/SeatHubTabs.java');
  const seatsJava = read('seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java');
  const agentsJava = [read('agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java'), read('agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsWorkloadMatrix.java'), read('agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsSchedulerPanel.java')].join('\n');
  const cssPart = read('shell-ui/src/main/webapp/css/18-domain-hubs-and-drawers.css');
  const consoleCss = read('shell-ui/src/main/webapp/console.css');

  for (const tabKey of ['"activity"', '"memory"', '"work"', '"config"', '"cost"']) {
    assert.ok(hubJava.includes(`{${tabKey}, Labels.t(`), `SeatHubTabs must define ${tabKey} tab`);
  }
  assert.match(hubJava, /id\s*=\s*"team-hub-live-strip"/, 'SeatHubTabs must render #team-hub-live-strip');
  assert.match(hubJava, /id\s*=\s*"seat-hub-tabs"/, 'SeatHubTabs must render #seat-hub-tabs');
  assert.match(seatsJava, /SeatHubTabs\.renderLiveTeamStrip/, 'Seats.java must render live team strip');
  assert.match(seatsJava, /SeatHubTabs\.renderHubTabBar/, 'Seats.java must render 5-tab detail hub');
  assert.match(agentsJava, /\?tab=activity/, 'Agents.java companion deep link must open unified activity tab');
  assert.match(cssPart, /\.team-hub-live-strip\s*\{/, '15-chips-markdown-overlays.css must style .team-hub-live-strip');
  assert.ok(consoleCss.includes('.team-hub-live-strip'), 'assembled console.css must include .team-hub-live-strip');
});
