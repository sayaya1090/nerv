"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { readModuleJava } = require("./_java_module_reader.cjs");

const uiRoot = path.resolve(__dirname, "..");

test("Hub.java defaults to #hub-wiki-home folder overview, supports #hub-back-home-btn, and searches markdown content", () => {
  const hub = readModuleJava(uiRoot, "hub-ui/src/main/java/dev/sayaya/nerv/hub/Hub.java");
  assert.match(hub, /readFocusQueryParam\(\)/, "must honor ?focus= deep links");
  assert.doesNotMatch(hub, /pickDefaultSelection/, "must not auto-select first document on initial /hub entry");
  assert.match(hub, /homeRoot\.id = "hub-wiki-home";/);
  assert.match(hub, /homeSearch\.id = "hub-home-search";/);
  assert.match(hub, /backBtn\.id = "hub-back-home-btn";/);
  assert.match(hub, /str\(r,\s*"content"\)/, "full-text search must include markdown content");
  assert.match(hub, /q\.split\("\\\\s\+"\)/, "search must support multi-token AND matching");
  assert.match(hub, /extractSearchSnippet\(/, "search results must extract matched body snippets");
  assert.match(hub, /renderHomeFolderCard\(/, "space home must render folder hierarchy cards");
  assert.match(hub, /publishedAtMs\(JSONObject row\)/, "must parse published_at timestamps for recency sorting");
  assert.match(hub, /compareDocsByRecent\(JSONObject a, JSONObject b\)/, "must compare artifacts newest-first");
  assert.match(hub, /Collections\.sort\(rows,\s*Hub::compareDocsByRecent\)/, "must sort artifact list newest-first");
  assert.match(hub, /root\.sortByRecent\(\)/, "must sort wiki tree folders and docs newest-first");
});

test("console.css styles #hub-wiki-home, .hub-home-grid, .hub-search-result-card, and #hub-back-home-btn", () => {
  const css = fs.readFileSync(
    path.join(uiRoot, "shell-ui/src/main/webapp/packages/hub/bundle.css"),
    "utf8"
  );
  assert.match(css, /\.hub-wiki-home\b/);
  assert.match(css, /\.hub-home-grid\b/);
  assert.match(css, /\.hub-search-result-card\b/);
  assert.match(css, /\.hub-search-snippet\b/);
  assert.match(css, /#hub-back-home-btn\b/);
});

test("CASE-NERV-974: wiki home avoids duplicate title, count, and empty-search notice across mobile and desktop", () => {
  const hubJava = fs.readFileSync(path.join(uiRoot, "hub-ui/src/main/java/dev/sayaya/nerv/hub/Hub.java"), "utf8");
  const treeJava = fs.readFileSync(path.join(uiRoot, "hub-ui/src/main/java/dev/sayaya/nerv/hub/HubTreePanel.java"), "utf8");
  const css = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/packages/hub/bundle.css"), "utf8");
  const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, "hub-ui/src/main/i18n/language.ko.json"), "utf8"));
  const en = JSON.parse(fs.readFileSync(path.join(uiRoot, "hub-ui/src/main/i18n/language.en.json"), "utf8"));

  assert.match(hubJava, /hub\.wikiTreeTitle/, "sidebar header must use distinct tree title key");
  assert.match(hubJava, /countPill\.setAttribute\("aria-hidden",\s*"true"\)/, "sidebar count pill must avoid duplicate SR announcements");
  assert.match(hubJava, /if\s*\(!showingHome\)/, "tree empty notice must not duplicate home empty-search notice");
  assert.doesNotMatch(treeJava, /hub-home-count/, "wiki home must not repeat count badge above search bar");
  assert.match(treeJava, /emptyWrap\.setAttribute\("role",\s*"status"\)/, "single empty-search status region in main results");
  assert.match(css, /@media\s*\(max-width:\s*900px\)[\s\S]*?\.hub-home-head\s*\{\s*display:\s*none;\s*\}/, "mobile hides redundant .hub-home-head so search and results appear first");
  assert.ok(ko["hub.wikiTreeTitle"] && en["hub.wikiTreeTitle"]);
  assert.notEqual(ko["hub.wikiTreeTitle"], ko["hub.wikiSpace"]);
  assert.notEqual(en["hub.wikiTreeTitle"], en["hub.wikiSpace"]);
});

test("CASE-NERV-973: /hub keeps #hub-home-search mounted across search result updates and avoids overwriting focused input", () => {
  const hubJava = fs.readFileSync(path.join(uiRoot, "hub-ui/src/main/java/dev/sayaya/nerv/hub/Hub.java"), "utf8");
  const treeJava = fs.readFileSync(path.join(uiRoot, "hub-ui/src/main/java/dev/sayaya/nerv/hub/HubTreePanel.java"), "utf8");
  const e2e = fs.readFileSync(path.join(uiRoot, "test/e2e-uncovered-screens.cjs"), "utf8");
  assert.match(hubJava, /panelAt\(canvas,\s*"hub-doc",\s*\(\)\s*->\s*treePanel\.ensureSpaceHomeShell\([\s\S]*?\),\s*"home"\)/, "hub-doc home shell must use a stable 'home' key without treeSig/searchQuery");
  assert.doesNotMatch(hubJava, /"home",\s*treeSig,\s*searchQuery/, "treeSig and searchQuery must not invalidate the home search input panel");
  assert.match(treeJava, /!RxBindings\.isFocused\(homeSearch\)/, "must not overwrite focused #hub-home-search input");
  assert.match(hubJava, /!RxBindings\.isFocused\(searchInput\)/, "must not overwrite focused sidebar #hub-wiki-search input");
  assert.match(e2e, /setSelectionRange\(0, 2\)/, "E2E must verify cursor/selection range preservation");
  assert.match(e2e, /compositionend/, "E2E must verify Korean IME composition");
  assert.match(e2e, /zzz_nomatch_/, "E2E must verify typing after empty search results");
  assert.match(e2e, /must not steal focus back/, "E2E must verify focus moved elsewhere is not stolen back");
});
