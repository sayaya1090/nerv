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

test('CASE-NERV-966: companion and settings tabs expose concise labels, full accessible names, and directional scroll cues', () => {
  const uiRoot = path.resolve(__dirname, '..');
  const read = rel => fs.readFileSync(path.join(uiRoot, rel), 'utf8');
  const hubJava = read('seats-ui/src/main/java/dev/sayaya/nerv/seats/SeatHubTabs.java');
  const settingsJava = read('settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java');
  const viewJava = read('ui-components/src/main/java/dev/sayaya/nerv/components/View.java');
  const css = read('shell-ui/src/main/webapp/console.css');

  assert.match(hubJava, /createScrollableTabShell\(holder,\s*tabs\)/);
  assert.match(hubJava, /seats\.hub\.tabActivityShort/);
  assert.match(hubJava, /tab\.setAttribute\("aria-label",\s*fullLabel\)/);
  assert.match(settingsJava, /createScrollableTabShell\(root\(\),\s*nav\)/);
  assert.match(settingsJava, /settings\.tabCoreShort/);
  assert.match(settingsJava, /tabEl\.setAttribute\("aria-label",\s*fullLabel\)/);
  assert.match(viewJava, /tab-scroll-shell/);
  assert.match(viewJava, /data-scroll-left/);
  assert.match(viewJava, /data-scroll-right/);
  assert.match(css, /\.tab-scroll-shell\[data-scroll-right="true"\]::after/);
  assert.match(css, /\.tab-scroll-btn\.is-next/);

  for (const [mod, keys] of [
    ['seats-ui', ['seats.hub.tabActivityShort', 'seats.hub.tabMemoryShort', 'seats.hub.tabWorkShort', 'seats.hub.tabConfigShort', 'seats.hub.tabCostShort']],
    ['settings-ui', ['settings.tabCoreShort', 'settings.tabResourcesShort', 'settings.tabClusterShort', 'settings.tabAccessShort']],
    ['ui-components', ['view.tabsScrollPrev', 'view.tabsScrollNext']],
  ]) {
    const ko = JSON.parse(read(`${mod}/src/main/i18n/language.ko.json`));
    const en = JSON.parse(read(`${mod}/src/main/i18n/language.en.json`));
    for (const k of keys) {
      assert.ok(ko[k] && ko[k].trim(), `missing ko key ${mod}:${k}`);
      assert.ok(en[k] && en[k].trim(), `missing en key ${mod}:${k}`);
    }
  }
});
