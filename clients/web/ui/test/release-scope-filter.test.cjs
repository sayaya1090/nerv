'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

function read(rel) {
  return fs.readFileSync(path.join(uiRoot, rel), 'utf8');
}

test('CASE-NERV-733: /releases renders global #release-scope-bar with active chips, quick archive search, and archived banner', () => {
  const scopeBarJava = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseScopeBar.java');
  const releasesJava = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/Releases.java');
  const detailJava = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseDetailCard.java');
  const cssPart = read('shell-ui/src/main/webapp/css/18-domain-hubs-and-drawers.css');
  const consoleCss = read('shell-ui/src/main/webapp/console.css');

  // 1. Global scope bar markup and controls
  assert.match(scopeBarJava, /section\.id\s*=\s*"release-scope-bar"/, 'ReleaseScopeBar must render #release-scope-bar');
  assert.match(scopeBarJava, /data-release-scope",\s*"all"/, 'ReleaseScopeBar must include All Active chip');
  assert.match(scopeBarJava, /searchField\.id\s*=\s*"release-scope-archive-search"/, 'ReleaseScopeBar must include quick archive search input');
  assert.match(scopeBarJava, /banner\.id\s*=\s*"release-scope-archived-banner"/, 'ReleaseScopeBar must render archived inspection banner');
  assert.match(scopeBarJava, /host\.setReleaseScope\(rid,\s*false,\s*true\)/, 'selecting a chip or archive result must call host.setReleaseScope');

  // 2. Releases.java unified scope state & URL sync
  assert.match(releasesJava, /panel\("release-scope",\s*\(\)\s*->\s*ReleaseScopeBar\.render\(/, 'Releases.java must mount release-scope panel');
  assert.match(releasesJava, /void setReleaseScope\(String relId,\s*boolean all,\s*boolean syncUrl\)/, 'Releases.java must expose setReleaseScope');
  assert.match(releasesJava, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.go\("\/releases\/"\s*\+\s*URL\.encodePathSegment\(clean\)\)/, 'setReleaseScope must load the selected release');
  assert.match(releasesJava, /currentGateway\.go\("\/releases\?scope=all"\)/, 'all scope must reload the board from a single-release snapshot');
  assert.match(detailJava, /host\.setReleaseScope\(relId,\s*false,\s*true\)/, 'bottom archived releases panel must also route inspect clicks through setReleaseScope');

  // 3. CSS & assembled console.css
  assert.match(cssPart, /\.release-scope-bar\s*\{/, '18-domain-hubs-and-drawers.css must style .release-scope-bar');
  assert.match(cssPart, /\.release-scope-archived-banner\s*\{/, '18-domain-hubs-and-drawers.css must style .release-scope-archived-banner');
  assert.ok(consoleCss.includes('.release-scope-bar'), 'assembled console.css must include .release-scope-bar');

  // 4. KO/EN i18n symmetry
  const ko = JSON.parse(read('releases-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('releases-ui/src/main/i18n/language.en.json'));
  for (const key of [
    'releases.scope.aria',
    'releases.scope.label',
    'releases.scope.allActive',
    'releases.scope.viewAllActive',
    'releases.scope.archiveSearchLabel',
    'releases.scope.archiveSearchPlaceholder',
    'releases.scope.archivedViewing',
    'releases.scope.backToLatestActive',
    'releases.ms.noneForScoped',
    'releases.ci.scopeFallback',
  ]) {
    assert.ok(ko[key], `missing KO i18n key: ${key}`);
    assert.ok(en[key], `missing EN i18n key: ${key}`);
  }
});

test('CASE-NERV-733: MilestoneKanban, TraceabilityGraph, PipelineGraph, and CI panel all filter by activeScopedReleaseId()', () => {
  const kanbanJava = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/MilestoneKanban.java');
  const graphJava = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePipelineGraph.java');
  const ciJava = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePRAndCIPanel.java');

  // 1. MilestoneKanban scopes to selected release (and shows archived/finalized milestones when explicitly scoped)
  assert.match(kanbanJava, /String scopedRelId = host\.activeScopedReleaseId\(\);/, 'MilestoneKanban must read host.activeScopedReleaseId()');
  assert.match(kanbanJava, /if \(!scopedRelId\.isEmpty\(\) && !scopedRelId\.equals\(rid\)\)/, 'MilestoneKanban must skip non-matching releases when scoped');
  assert.match(kanbanJava, /if \(scopedRelId\.isEmpty\(\) && \(archivedRelIds\.contains\(rid\)/, 'MilestoneKanban must only skip archived/finalized releases in All Active mode');

  // 2. TraceabilityGraph filters feedbacks/issues/cases/releases to scopedRelId & stage-local selectors stay removed
  assert.match(graphJava, /String scopedRelId = host\.activeScopedReleaseId\(\);/, 'renderTraceabilityGraph must read host.activeScopedReleaseId()');
  assert.match(graphJava, /if \(!archivedRelIds\.contains\(rid\) \|\| rid\.equals\(scopedRelId\)\) continue;/, 'renderTraceabilityGraph must include explicitly scoped archived release');
  for (const src of [graphJava, read('shell-ui/src/main/webapp/console.css')]) {
    assert.doesNotMatch(src, /rel-pipe-(?:cand-strip|cand-pill|cand-id|history-select)/);
  }

  // 3. Connector CI panel filters/highlights by scopedRelease and falls back with notice
  assert.match(ciJava, /populateConnectorWorkflowsBody\(HTMLElement section,\s*List<JSONObject> connectorCI,\s*boolean loading,\s*JSONObject scopedRelease\)/, 'CI panel must accept scopedRelease');
  assert.match(ciJava, /is-release-scope-match/, 'CI panel must highlight matched workflows');
  assert.match(ciJava, /releases\.ci\.scopeFallback/, 'CI panel must display fallback notice when no workflow matches scoped release');
});

test('CASE-NERV-975: ReleaseScopeBar uses md-chip-set + md-filter-chip with >=48px mobile touch target, status dot slot, and focus restoration', () => {
  const scopeBarJava = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseScopeBar.java');
  const cssPart = read('shell-ui/src/main/webapp/css/18-domain-hubs-and-drawers.css');
  const consoleCss = read('shell-ui/src/main/webapp/console.css');

  assert.match(scopeBarJava, /add\(mainRow,\s*"md-chip-set",\s*""\)/, 'scope bar must use md-chip-set');
  assert.match(scopeBarJava, /add\(chips,\s*"md-filter-chip",\s*""\)/, 'scope bar chips must use md-filter-chip');
  assert.match(scopeBarJava, /dot\.setAttribute\("slot",\s*"icon"\)/, 'status dot must render in md-filter-chip icon slot');
  assert.match(scopeBarJava, /RxBindings\.setSelected\(/, 'must sync MD3 selected state');
  assert.match(scopeBarJava, /#release-scope-bar md-filter-chip\[selected\][\s\S]*active\.focus\(\)/, 'must restore keyboard focus to selected scope chip after rerender');
  const chip = cssPart.match(/md-filter-chip\.release-scope-chip\s*\{([^}]*)\}/)?.[1] || '';
  assert.match(chip, /min-width:\s*48px;/);
  assert.match(chip, /min-height:\s*48px;/);
  assert.match(chip, /--md-filter-chip-container-height:\s*32px;/);
  assert.match(chip, /--md-filter-chip-selected-container-color:\s*var\(--md-sys-color-primary-container\)/);
  const normalizeCss = (s) => s.replace(/\/\*[\s\S]*?\*\//g, '').replace(/\s+/g, ' ').replace(/\s*([:;{}])\s*/g, '$1').trim();
  const assembledChip = consoleCss.match(/md-filter-chip\.release-scope-chip\s*\{([^}]*)\}/)?.[1] || '';
  assert.equal(normalizeCss(assembledChip), normalizeCss(chip), 'assembled CSS must include the exact release chip rules');
});
