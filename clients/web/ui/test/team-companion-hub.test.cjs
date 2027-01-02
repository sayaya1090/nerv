const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

function read(rel) {
  return fs.readFileSync(path.join(uiRoot, rel), 'utf8');
}

test('CASE-NERV-651 / CASE-NERV-1073: SeatHubTabs provides unified 5-tab companion detail view without duplicate live team strip and avoids duplicate memory metrics in cost tab', () => {
  const hubJava = read('seats-ui/src/main/java/dev/sayaya/nerv/seats/SeatHubTabs.java');
  const seatsJava = read('seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java');
  const agentsJava = [read('agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java'), read('agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsWorkloadMatrix.java'), read('agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsSchedulerPanel.java')].join('\n');

  for (const tabKey of ['"activity"', '"memory"', '"work"', '"config"', '"cost"']) {
    assert.ok(hubJava.includes(`{${tabKey}, Labels.t(`), `SeatHubTabs must define ${tabKey} tab`);
  }
  assert.doesNotMatch(hubJava, /id\s*=\s*"team-hub-live-strip"/, 'CASE-NERV-1073: duplicate #team-hub-live-strip must be removed');
  assert.doesNotMatch(seatsJava, /SeatHubTabs\.renderLiveTeamStrip/, 'CASE-NERV-1073: Seats.java must not render duplicate live team strip');
  assert.match(hubJava, /id\s*=\s*"seat-hub-tabs"/, 'SeatHubTabs must render #seat-hub-tabs');
  assert.match(seatsJava, /SeatHubTabs\.renderHubTabBar/, 'Seats.java must render 5-tab detail hub');
  assert.match(seatsJava, /panel\("seatFilters",/, 'CASE-NERV-1073: Seats.java must mount stable #seats-filter-bar');
  assert.match(seatsJava, /id\s*=\s*"seats-search-input"/, 'CASE-NERV-1073: Seats.java must provide companion search input');
  assert.match(agentsJava, /\?tab=activity/, 'Agents.java companion deep link must open unified activity tab');

  // Cost tab must not duplicate maturity/principles/episodes already shown in memory tab
  const costSection = hubJava.slice(hubJava.indexOf('static void renderCostTab'));
  assert.doesNotMatch(costSection, /seats\.hub\.maturityLevel|seats\.hub\.principlesCount|seats\.hub\.episodesCount/, 'CASE-NERV-1073: cost tab must not duplicate memory tab KPIs');
  assert.match(costSection, /seats\.hub\.activeTokens/);
  assert.match(costSection, /seats\.hub\.runtimeModel/);

  // Unified companion terminology & symmetric filter/cost i18n keys
  const ko = JSON.parse(read('seats-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('seats-ui/src/main/i18n/language.en.json'));
  assert.equal(ko['seats.edit'], '컴패니언 편집');
  assert.equal(ko['seats.delete'], '컴패니언 삭제');
  assert.equal(ko['seats.hub.tabMemory'], '장기 기억');
  assert.equal(ko['seats.hub.tabConfig'], '설정');
  assert.equal(ko['seats.judgeTitle'], '판정 모델');
  for (const k of ['seats.filterAll', 'seats.filterRunning', 'seats.filterIdle', 'seats.searchPlaceholder', 'seats.filterCount', 'seats.filterTotal', 'seats.filterEmpty', 'seats.hub.runtimeModel', 'seats.hub.costGuide', 'seats.judgeCta']) {
    assert.ok(ko[k] && ko[k].trim(), `missing ko key ${k}`);
    assert.ok(en[k] && en[k].trim(), `missing en key ${k}`);
  }
  // Companion list renders above collapsed provision & judge panels, with top CTA triggers
  const filterIdx = seatsJava.indexOf('panel("seatFilters"');
  const cardIdx = seatsJava.indexOf('panel("seat/" + seatId');
  const provIdx = seatsJava.indexOf('panel("provision"');
  const judgeIdx = seatsJava.indexOf('panel("judge"');
  assert.ok(filterIdx > 0 && cardIdx > filterIdx && provIdx > cardIdx && judgeIdx > provIdx,
    'seatFilters and seat cards must render before collapsed provision and judge panels');
  assert.match(seatsJava, /newBtn\.id = "seats-new-cta-btn"/);
  assert.match(seatsJava, /judgeBtn\.id = "seats-judge-cta-btn"/);
});

test('CASE-NERV-1094: #seats-filter-bar uses flexible compact search field, left-aligned filters, right-aligned actions, and full-width mobile search', () => {
  const seatsJava = read('seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java');
  const css = read('shell-ui/src/main/webapp/css/26-companions-workloads.css');
  const bundleCss = read('shell-ui/src/main/webapp/packages/seats/bundle.css');

  assert.match(seatsJava, /searchField\.className\s*=\s*"agents-filter-search seats-search-field"/);
  assert.match(seatsJava, /chips\.className\s*=\s*"agents-filter-chips agents-status-chips seats-filter-chips"/);
  for (const sheet of [css, bundleCss]) {
    assert.match(sheet, /\.seats-filter-bar\s*\{[^}]*justify-content:\s*flex-start;/s);
    assert.match(sheet, /\.seats-filter-bar\s+\.seats-search-field\s*\{[^}]*flex:\s*1 1 240px;[^}]*--md-outlined-text-field-top-space:\s*8px;/s);
    assert.match(sheet, /\.seats-filter-actions\s*\{[^}]*margin-left:\s*auto;/s);
    assert.match(sheet, /@media\s*\(max-width:\s*720px\)\s*\{[\s\S]*?\.seats-filter-bar\s+\.seats-search-field\s*\{[^}]*width:\s*100%;/s);
  }
});

test('CASE-NERV-966: companion and settings tabs expose concise labels, full accessible names, and directional scroll cues', () => {
  const uiRoot = path.resolve(__dirname, '..');
  const read = rel => fs.readFileSync(path.join(uiRoot, rel), 'utf8');
  const hubJava = read('seats-ui/src/main/java/dev/sayaya/nerv/seats/SeatHubTabs.java');
  const settingsJava = read('settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java');
  const viewJava = read('ui-components/src/main/java/dev/sayaya/nerv/components/View.java');
  const css = read('shell-ui/src/main/webapp/console.css') + '\n' + read('shell-ui/src/main/webapp/packages/seats/bundle.css');

  assert.match(hubJava, /createScrollableTabShell\(holder,\s*tabs\)/);
  assert.match(hubJava, /seats\.hub\.tabActivityShort/);
  assert.match(hubJava, /tab\.setAttribute\("aria-label",\s*fullLabel\)/);
  assert.match(settingsJava, /createScrollableTabShell\(root\(\),\s*nav\)/);
  assert.match(settingsJava, /settings\.tabCoreShort/);
  assert.match(settingsJava, /tabEl\.setAttribute\("aria-label",\s*fullLabel\)/);
  assert.match(viewJava, /tab-scroll-shell/);
  assert.match(viewJava, /tabs\.tabsScrollerElement/);
  assert.match(css, /\.tab-scroll-btn:focus-visible/);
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

test('CASE-NERV-1452: companion card edit button and detail config tab editor toggle share unified labels in KO and EN', () => {
  const ko = JSON.parse(read('seats-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('seats-ui/src/main/i18n/language.en.json'));
  const editorJava = read('seats-ui/src/main/java/dev/sayaya/nerv/seats/SeatEditorForm.java');

  assert.equal(ko['seats.edit'], '컴패니언 편집');
  assert.equal(ko['seats.s027'], '컴패니언 편집');
  assert.equal(ko['seats.s027'], ko['seats.edit']);
  assert.equal(ko['seats.s029'], '편집 내용 저장');

  assert.equal(en['seats.edit'], 'Edit companion');
  assert.equal(en['seats.s027'], 'Edit companion');
  assert.equal(en['seats.s027'], en['seats.edit']);
  assert.equal(en['seats.s029'], 'Save changes');

  assert.match(editorJava, /Labels\.t\("seats\.s027",\s*"컴패니언 편집"\)/);
  assert.match(editorJava, /Labels\.t\("seats\.editReasonPlaceholder",\s*"컴패니언 구성 편집"\)/);
  assert.doesNotMatch(editorJava, /에이전트 편집 \(이름·역할·런타임·모델\)/);
});
