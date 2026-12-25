"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const repoRoot = path.resolve(__dirname, "../../../../");
const consoleCssPath = path.join(repoRoot, "clients/web/ui/shell-ui/src/main/webapp/console.css");

function extractMaxWidthMediaBlocks(css) {
  const blocks = [];
  const re = /@media[^{]*max-width[^{]*\{/g;
  let m;
  while ((m = re.exec(css)) !== null) {
    let i = m.index + m[0].length;
    let depth = 1;
    while (i < css.length && depth > 0) {
      if (css[i] === "{") depth++;
      else if (css[i] === "}") depth--;
      i++;
    }
    blocks.push(css.slice(m.index, i));
  }
  return blocks.join("\n");
}

test("CASE-NERV-760: dock top bars, inbox filter/batch bar, hub home, palette modal, and lineage/topology bars have <=720px mobile rules", () => {
  const css = fs.readFileSync(consoleCssPath, "utf8");
  const mobileCss = extractMaxWidthMediaBlocks(css);

  // 1. Agent dock top bars & touch target height >= 32px
  assert.match(mobileCss, /\.dock-facts-bar\s*\{[^}]*flex-wrap:\s*nowrap;[^}]*overflow-x:\s*auto;/s);
  assert.match(mobileCss, /\.dock-session-controls\s+\.session-ctrl-btn[^}]*min-height:\s*32px;/s);
  assert.match(mobileCss, /\.nerv-stage-strip\s*\{/);
  assert.match(mobileCss, /\.nerv-turnbar\s*\{/);

  // 2. /inbox filter chips rail, inline compact batch select (CASE-NERV-829), & batch bar equal-width actions
  assert.match(mobileCss, /\.inbox-filter-chips\s*\{[^}]*flex-wrap:\s*nowrap;[^}]*overflow-x:\s*auto;/s);
  assert.match(mobileCss, /\.inbox-batch-select\s*\{[^}]*flex:\s*0\s+0\s+auto;[^}]*min-height:\s*32px;/s);
  assert.match(mobileCss, /\.inbox-batch-bar\s*>\s*button\s*\{[^}]*flex:\s*1\s+1\s+0;/s);

  // 3. /hub wiki topbar & home doc rows
  assert.match(mobileCss, /\.hub-wiki-topbar\s*\{[^}]*flex-direction:\s*column;/s);
  assert.match(mobileCss, /\.hub-home-doc-row\s*\{/);

  // 4. Command palette & shortcut modal mobile viewport (82dvh + 1fr grid)
  assert.match(mobileCss, /\.command-palette-backdrop,\s*\.shortcut-modal-backdrop\s*\{[^}]*padding:\s*12px\s+8px;/s);
  assert.match(mobileCss, /\.command-palette-card,\s*\.shortcut-modal-card\s*\{[^}]*max-height:\s*82dvh;/s);
  assert.match(mobileCss, /\.shortcut-modal-grid\s*\{[^}]*grid-template-columns:\s*1fr;/s);

  // 6. Lineage & cluster topology 1-line rail
  assert.match(mobileCss, /\.lineage-bar,\s*\.cluster-topology-bar[^}]*flex-wrap:\s*nowrap;[^}]*overflow-x:\s*auto;/s);
});

test("CASE-NERV-760: auto-fit/auto-fill grids guard minmax() with min(100%, ...) to prevent 360px horizontal overflow", () => {
  const css = fs.readFileSync(consoleCssPath, "utf8");
  assert.match(css, /\.hub-home-grid\s*\{[^}]*minmax\(min\(100%,\s*300px\),\s*1fr\)/s);
  assert.match(css, /\.peer-pairing-panel\s+\.peer-section-grid\s*\{[^}]*minmax\(min\(100%,\s*280px\),\s*1fr\)/s);
  assert.match(css, /\.case-release-options-group\s*\{[^}]*minmax\(min\(100%,\s*260px\),\s*1fr\)/s);
  assert.match(css, /\.provision-review-summary\s*\{[^}]*minmax\(min\(100%,\s*260px\),\s*1fr\)/s);
  assert.match(css, /\.onboarding-zone-grid\s*\{[^}]*minmax\(min\(100%,\s*280px\),\s*1fr\)/s);
});
