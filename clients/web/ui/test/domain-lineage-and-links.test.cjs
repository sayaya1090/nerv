const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

function read(rel) {
  return fs.readFileSync(path.join(uiRoot, rel), 'utf8');
}

test('CASE-NERV-648: shared LineageBar component and CSS are wired across cases, inbox, and releases', () => {
  const lineageJava = read('ui-components/src/main/java/dev/sayaya/nerv/components/LineageBar.java');
  const cssPart = read('shell-ui/src/main/webapp/css/18-domain-hubs-and-drawers.css');
  const consoleCss = read('shell-ui/src/main/webapp/console.css');
  const caseDetail = read('cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseDetailPanel.java');
  const inboxCard = read('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxDecisionCard.java');
  const releaseDetail = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseDetailCard.java');

  assert.match(lineageJava, /className\s*=\s*"lineage-bar"/, 'LineageBar must render .lineage-bar');
  assert.match(lineageJava, /className\s*=\s*"lineage-node is-link"/, 'LineageBar must support clickable internal links');
  assert.match(lineageJava, /className\s*=\s*"lineage-node is-link is-external"/, 'LineageBar must support external links');
  assert.match(cssPart, /\.lineage-bar\s*\{/, '15-chips-markdown-overlays.css must style .lineage-bar');
  assert.ok(consoleCss.includes('.lineage-bar'), 'assembled console.css must include .lineage-bar');

  assert.match(caseDetail, /renderCaseLineageBar/, 'CaseDetailPanel must render case lineage bar');
  assert.match(caseDetail, /LineageBar\.create/, 'CaseDetailPanel must use shared LineageBar');
  assert.match(inboxCard, /LineageBar\.create/, 'InboxDecisionCard must render decision lineage bar');
  assert.match(inboxCard, /\/companions\//, 'InboxDecisionCard lineage bar must link to companion detail');
  assert.match(releaseDetail, /LineageBar\.create/, 'ReleaseDetailCard must render release lineage bar');
  assert.match(releaseDetail, /verification_case_id/, 'ReleaseDetailCard lineage bar must surface verification case links');
});

test('CASE-NERV-648 / CASE-NERV-854: /releases/stages unifies Deploy Stages and legacy 10-workspace-projects.js is removed', () => {
  const relProjectsJava = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseProjects.java');
  const enI18n = JSON.parse(read('releases-ui/src/main/i18n/language.en.json'));
  const koI18n = JSON.parse(read('releases-ui/src/main/i18n/language.ko.json'));

  assert.equal(koI18n['releases.tab.projects'], '배포 스테이지');
  assert.equal(enI18n['releases.tab.projects'], 'Deploy Stages');
  assert.match(relProjectsJava, /\/releases\/stages\//, 'ReleaseProjects.java must route stage editing via /releases/stages/<id>');
  assert.equal(fs.existsSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/10-workspace-projects.js')), false, 'legacy 10-workspace-projects.js must be removed');
});

test('CASE-NERV-648: /agents and /companions provide bidirectional companion deep links', () => {
  const agentsJava = [read('agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java'), read('agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsWorkloadMatrix.java'), read('agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsSchedulerPanel.java')].join('\n');
  const seatsJava = read('seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java');

  assert.match(agentsJava, /workload-row-name is-link/, 'Agents.java workload row name must be a clickable link');
  assert.match(agentsJava, /data-seat-link/, 'Agents.java must tag companion link with data-seat-link');
  assert.match(agentsJava, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.go\("\/companions\/"/, 'Agents.java must navigate to /companions/{seatId}');

  assert.match(seatsJava, /seat-live-activity-link/, 'Seats.java must style live runtime badge as clickable activity link');
  assert.match(seatsJava, /data-seat-activity-link/, 'Seats.java must tag live activity badge with data-seat-activity-link');
  assert.match(seatsJava, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.go\("\/agents"\)/, 'Seats.java live activity badge must navigate to /agents');
});
