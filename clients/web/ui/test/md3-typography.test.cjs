"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const WEBAPP_DIR = path.resolve(__dirname, "../shell-ui/src/main/webapp");
const CSS_DIR = path.join(WEBAPP_DIR, "css");
const TOKENS_CSS = fs.readFileSync(path.join(CSS_DIR, "00-tokens.css"), "utf8");
const LAYOUT_CSS = fs.readFileSync(path.join(CSS_DIR, "01-shell-layout.css"), "utf8");
const OVERLAYS_CSS = fs.readFileSync(path.join(CSS_DIR, "15-chips-markdown-overlays.css"), "utf8");
const INDEX_HTML = fs.readFileSync(path.join(WEBAPP_DIR, "index.html"), "utf8");

test("CASE-NERV-1160: 00-tokens.css defines all 15 MD3 typescale roles with canonical size, line-height, weight, and tracking", () => {
  const roles = [
    ["display-large", "57px", "64px", "400", "-0.25px"],
    ["display-medium", "45px", "52px", "400", "0px"],
    ["display-small", "36px", "44px", "400", "0px"],
    ["headline-large", "32px", "40px", "400", "0px"],
    ["headline-medium", "28px", "36px", "400", "0px"],
    ["headline-small", "24px", "32px", "400", "0px"],
    ["title-large", "22px", "28px", "400", "0px"],
    ["title-medium", "16px", "24px", "500", "0.15px"],
    ["title-small", "14px", "20px", "500", "0.1px"],
    ["body-large", "16px", "24px", "400", "0.5px"],
    ["body-medium", "14px", "20px", "400", "0.25px"],
    ["body-small", "12px", "16px", "400", "0.4px"],
    ["label-large", "14px", "20px", "500", "0.1px"],
    ["label-medium", "12px", "16px", "500", "0.5px"],
    ["label-small", "11px", "16px", "500", "0.5px"]
  ];
  for (const [role, size, lh, weight, tracking] of roles) {
    assert.match(TOKENS_CSS, new RegExp(`--md-sys-typescale-${role}-size:\\s*${size};`), `missing/wrong ${role} size`);
    assert.match(TOKENS_CSS, new RegExp(`--md-sys-typescale-${role}-line-height:\\s*${lh};`), `missing/wrong ${role} line-height`);
    assert.match(TOKENS_CSS, new RegExp(`--md-sys-typescale-${role}-weight:\\s*${weight};`), `missing/wrong ${role} weight`);
    assert.match(TOKENS_CSS, new RegExp(`--md-sys-typescale-${role}-tracking:\\s*${tracking.replace(".", "\\.")};`), `missing/wrong ${role} tracking`);
  }
  assert.match(TOKENS_CSS, /--nerv-font-display:\s*[^;]*serif;/);
  assert.match(TOKENS_CSS, /--nerv-display-weight:\s*(700|800);/);
  assert.match(TOKENS_CSS, /--nerv-display-tracking:\s*-0\.0[34]em;/);
  assert.match(TOKENS_CSS, /--nerv-hud-tracking:\s*0\.12em;/);
  assert.match(TOKENS_CSS, /--md-ref-typeface-plain:\s*var\(--nerv-font-sans\);/);
  assert.match(TOKENS_CSS, /--md-ref-typeface-brand:\s*var\(--nerv-font-display\);/);
  assert.match(TOKENS_CSS, /--md-ref-typeface-weight-regular:\s*400;/);
  assert.match(TOKENS_CSS, /--md-ref-typeface-weight-medium:\s*500;/);
});

test("CASE-NERV-1160: offline/secure font strategy uses zero external font CDN URLs", () => {
  assert.doesNotMatch(INDEX_HTML, /fonts\.googleapis\.com|fonts\.gstatic\.com|cdn\.jsdelivr\.net|unpkg\.com/i);
  assert.doesNotMatch(TOKENS_CSS, /@import\s+url\(|fonts\.googleapis\.com/i);
});

test("CASE-NERV-1183: NERV brand headings & HUD accents (.eyebrow/.wire) coexist with MD3 plain body/small and typescale tokens", () => {
  assert.match(LAYOUT_CSS, /h1\s*\{[\s\S]*font-family:\s*var\(--md-sys-typescale-headline-large-font\);[\s\S]*font-weight:\s*var\(--nerv-display-weight\);[\s\S]*letter-spacing:\s*var\(--nerv-display-tracking\);/);
  assert.match(LAYOUT_CSS, /\.wordmark\s*\{[\s\S]*font-family:\s*var\(--md-ref-typeface-brand\);[\s\S]*font-weight:\s*var\(--nerv-display-weight\);[\s\S]*letter-spacing:\s*var\(--nerv-display-tracking\);/);
  assert.match(OVERLAYS_CSS, /h1,\s*#heading,\s*md-outlined-card h2,\s*\.empty h2\s*\{[\s\S]*font-family:\s*var\(--md-ref-typeface-brand\);[\s\S]*font-weight:\s*var\(--nerv-display-weight\);[\s\S]*letter-spacing:\s*var\(--nerv-display-tracking\);/);
  assert.match(LAYOUT_CSS, /\.eyebrow\s*\{[\s\S]*font-family:\s*var\(--nerv-font-mono\);[\s\S]*letter-spacing:\s*var\(--nerv-hud-tracking\);[\s\S]*text-transform:\s*uppercase;/);
  assert.match(LAYOUT_CSS, /\.wire\s*\{[\s\S]*font-family:\s*var\(--nerv-font-mono\);[\s\S]*letter-spacing:\s*var\(--nerv-hud-tracking\);[\s\S]*text-transform:\s*uppercase;/);
  assert.match(LAYOUT_CSS, /code,\s*pre,\s*kbd,\s*samp\s*\{\s*font-family:\s*var\(--nerv-font-mono\);/);
  assert.match(LAYOUT_CSS, /small\s*\{\s*font-family:\s*var\(--md-sys-typescale-body-small-font\);[\s\S]*font-variant-numeric:\s*tabular-nums;/);

  const cssFiles = fs.readdirSync(CSS_DIR).filter(f => f.endsWith(".css") && f !== "00-tokens.css");
  const hudUppercaseRuleRe = /^\.(?:eyebrow|wire)\s*\{[^}]*text-transform\s*:\s*uppercase[^}]*\}$/gm;
  for (const f of cssFiles) {
    const txt = fs.readFileSync(path.join(CSS_DIR, f), "utf8");
    const strippedHud = txt.replace(hudUppercaseRuleRe, "");
    assert.doesNotMatch(strippedHud, /text-transform\s*:\s*uppercase/, `${f} must only use text-transform: uppercase on .eyebrow/.wire HUD labels`);
    assert.doesNotMatch(txt, /font-size\s*:\s*[0-9]*\.?[0-9]+(px|rem)\b/, `${f} must use --md-sys-typescale-*-size tokens instead of raw px/rem`);
    assert.doesNotMatch(txt, /font-weight\s*:\s*(800|900)\b/, `${f} must not hardcode 800/900 font-weight (use --nerv-display-weight token)`);
  }
});

test("CASE-NERV-1213 / CASE-NERV-1304: #railNav, #railFoot, and #railBar navigation labels, supporting text, and rail group headers use --md-ref-typeface-brand serif font", () => {
  const kanbanCss = fs.readFileSync(path.join(CSS_DIR, "12-kanban-and-cards.css"), "utf8");
  const consoleCss = fs.readFileSync(path.join(WEBAPP_DIR, "console.css"), "utf8");

  assert.match(LAYOUT_CSS, /#railNav \.dest::part\(label\),\s*#railFoot \.dest::part\(label\)\s*\{[\s\S]*font-family:\s*var\(--md-ref-typeface-brand\);[\s\S]*font-weight:\s*600;/);
  assert.match(LAYOUT_CSS, /#railNav \.dest\[active\]::part\(label\),\s*#railFoot \.dest\[active\]::part\(label\)\s*\{[\s\S]*font-weight:\s*var\(--nerv-display-weight\);/);
  assert.match(LAYOUT_CSS, /data-rail-group-label[\s\S]*font-family:\s*var\(--md-ref-typeface-brand\);/);
  assert.match(LAYOUT_CSS, /#railNav \.dest::part\(supporting-text\),\s*#railFoot \.dest::part\(supporting-text\)[\s\S]*font-family:\s*var\(--md-ref-typeface-brand\);/);
  assert.match(LAYOUT_CSS, /body\[nav="open"\] #rail \.sub\s*\{[\s\S]*font-family:\s*var\(--md-ref-typeface-brand\);/);
  assert.match(kanbanCss, /#railBar md-navigation-tab::part\(label\)\s*\{[\s\S]*font-family:\s*var\(--md-ref-typeface-brand\);[\s\S]*font-weight:\s*600;[\s\S]*text-overflow:\s*ellipsis;/);
  assert.match(kanbanCss, /#railBar md-navigation-tab\[active\]::part\(label\)\s*\{[\s\S]*font-weight:\s*var\(--nerv-display-weight\);/);

  assert.match(consoleCss, /#railNav \.dest::part\(label\),\s*#railFoot \.dest::part\(label\)\s*\{[\s\S]*font-family:\s*var\(--md-ref-typeface-brand\);/);
  assert.match(consoleCss, /data-rail-group-label[\s\S]*font-family:\s*var\(--md-ref-typeface-brand\);/);
  assert.match(consoleCss, /body\[nav="open"\] #rail \.sub\s*\{[\s\S]*font-family:\s*var\(--md-ref-typeface-brand\);/);
  assert.match(consoleCss, /#railBar md-navigation-tab::part\(label\)\s*\{[\s\S]*font-family:\s*var\(--md-ref-typeface-brand\);/);
});
