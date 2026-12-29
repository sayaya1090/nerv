"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const UI_ROOT = path.resolve(__dirname, "..");

function walkSrcFiles(dir, out = []) {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      if (entry.name === "build" || entry.name === "node_modules" || entry.name === "vendor") continue;
      walkSrcFiles(full, out);
    } else if (/\.(js|java|json|html|css)$/.test(entry.name)) {
      out.push(full);
    }
  }
  return out;
}

test("CASE-NERV-1144: zero sayaya1090/nerv hardcoding across production UI src trees", () => {
  const modules = fs.readdirSync(UI_ROOT, { withFileTypes: true })
    .filter(e => e.isDirectory() && fs.existsSync(path.join(UI_ROOT, e.name, "src")))
    .map(e => path.join(UI_ROOT, e.name, "src"));
  const hits = [];
  for (const srcDir of modules) {
    for (const file of walkSrcFiles(srcDir)) {
      const content = fs.readFileSync(file, "utf8");
      if (content.includes("sayaya1090/nerv")) {
        hits.push(path.relative(UI_ROOT, file));
      }
    }
  }
  assert.deepEqual(hits, [], `Unexpected sayaya1090/nerv hardcoding in UI src: ${hits.join(", ")}`);
});

test("CASE-NERV-1144: setup wizard uses neutral my-org/my-repo placeholder and symmetric KO/EN tour text", () => {
  const wizJs = fs.readFileSync(path.join(UI_ROOT, "shell-ui/src/main/webapp/js/25b-setup-wizard-integrations.js"), "utf8");
  const shellKo = JSON.parse(fs.readFileSync(path.join(UI_ROOT, "shell-ui/src/main/i18n/language.ko.json"), "utf8"));
  const shellEn = JSON.parse(fs.readFileSync(path.join(UI_ROOT, "shell-ui/src/main/i18n/language.en.json"), "utf8"));
  assert.match(wizJs, /placeholder:\s*"my-org\/my-repo"/);
  assert.match(wizJs, /setAttribute\("placeholder",\s*"my-org\/my-repo"\)/);
  assert.doesNotMatch(wizJs, /sayaya1090\/nerv/);
  assert.match(shellKo["setup.tour.connector.repo"], /my-org\/my-repo/);
  assert.match(shellEn["setup.tour.connector.repo"], /my-org\/my-repo/);
  assert.doesNotMatch(shellKo["shell.done.case_wiki"], /컨플루언스|Confluence/i);
  assert.doesNotMatch(shellEn["shell.done.case_wiki"], /Confluence/i);
});

test("CASE-NERV-1144: CaseDetailOverviewTab dynamically renders wiki_targets and generic fallback without Confluence hardcoding", () => {
  const overviewJava = fs.readFileSync(path.join(UI_ROOT, "cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseDetailOverviewTab.java"), "utf8");
  const panelJava = fs.readFileSync(path.join(UI_ROOT, "cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseDetailPanel.java"), "utf8");
  const casesKo = JSON.parse(fs.readFileSync(path.join(UI_ROOT, "cases-ui/src/main/i18n/language.ko.json"), "utf8"));
  const casesEn = JSON.parse(fs.readFileSync(path.join(UI_ROOT, "cases-ui/src/main/i18n/language.en.json"), "utf8"));

  assert.doesNotMatch(overviewJava, /"confluence"|Confluence/i);
  assert.match(overviewJava, /values\(row,\s*"wiki_targets"\)/);
  assert.match(overviewJava, /Labels\.t\("cases\.publishWikiWithLabel"/);
  assert.match(overviewJava, /Labels\.t\("cases\.s079",\s*"보고서 발행 \(위키\)"\)/);
  assert.match(panelJava, /"wiki_targets"/);
  assert.equal(casesKo["cases.s079"], "보고서 발행 (위키)");
  assert.equal(casesEn["cases.s079"], "Publish report (Wiki)");
  assert.equal(casesKo["cases.publishWikiWithLabel"], "보고서 발행 ({0})");
  assert.equal(casesEn["cases.publishWikiWithLabel"], "Publish report ({0})");
});

test("CASE-NERV-1144: publishCaseReport preserves Confluence backend compatibility for generic wiki provider and explicit targets", () => {
  const actionsJs = fs.readFileSync(path.join(UI_ROOT, "shell-ui/src/main/webapp/js/09-manager-actions.js"), "utf8");
  const match = actionsJs.match(/function publishCaseReport\(caseId, provider, target\)\s*\{[\s\S]*?\n  \}/);
  assert.ok(match, "publishCaseReport function must exist");
  const calls = [];
  const ctx = vm.createContext({
    encodeURIComponent,
    t: (_k, fb, vars) => fb.replace(/\{(\w+)\}/g, (_, k) => (vars && vars[k]) || ""),
    postManagerAction: (p, body, opts) => {
      calls.push({ p, body: JSON.parse(JSON.stringify(body)), notice: opts.doneNotice({ retro: { url: "https://wiki.example/p/1" } }) });
      return Promise.resolve();
    }
  });
  vm.runInContext(match[0], ctx);

  ctx.publishCaseReport("CASE-1", "wiki", "");
  ctx.publishCaseReport("CASE-2", "confluence", "team-wiki");
  ctx.publishCaseReport("CASE-3", "obsidian", "vault-a");

  assert.deepEqual(calls[0].body, { provider: "confluence", connector: "" });
  assert.match(calls[0].notice, /위키 완료 보고서/);
  assert.deepEqual(calls[1].body, { provider: "confluence", connector: "team-wiki" });
  assert.deepEqual(calls[2].body, { provider: "obsidian", vault: "vault-a" });
});
