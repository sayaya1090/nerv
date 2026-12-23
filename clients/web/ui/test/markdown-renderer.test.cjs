const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { readModuleJava } = require("./_java_module_reader.cjs");
const vm = require("node:vm");

const uiRoot = path.resolve(__dirname, "..");
const webappDir = path.join(uiRoot, "shell-ui/src/main/webapp");
const markedUmd = require(path.join(webappDir, "vendor/marked.umd.js"));
const modalsJs = fs.readFileSync(path.join(webappDir, "js/40-ui-guide-and-modals.js"), "utf8");

function makeFakeElement(tag) {
  const classes = new Set();
  const el = {
    tagName: tag.toUpperCase(),
    children: [],
    dataset: {},
    classList: {
      add: (...cs) => cs.forEach(c => c && classes.add(c)),
      contains: c => classes.has(c),
    },
    set className(v) {
      classes.clear();
      String(v || "").split(/\s+/).filter(Boolean).forEach(c => classes.add(c));
    },
    get className() {
      return [...classes].join(" ");
    },
    _text: "",
    set textContent(v) {
      this._text = String(v ?? "");
      this.children = [];
    },
    get textContent() {
      if (this.children.length === 0) return this._text;
      return this.children.map(c => (c.nodeType === 3 ? c.data : c.textContent)).join("");
    },
    append(...nodes) {
      for (const n of nodes) this.children.push(n);
    },
    replaceChildren() {
      this.children = [];
      this._text = "";
    },
  };
  return el;
}

function loadRenderer() {
  const start = modalsJs.indexOf("  function isSafeMarkdownHref(");
  const end = modalsJs.indexOf("  function splitThinkingFromText(");
  assert.ok(start > 0 && end > start, "could not locate unified markdown renderer in 40-ui-guide-and-modals.js");
  const snippet = modalsJs.slice(start, end) + "\nmodule.exports = { renderMarkdown, renderDockMarkdown, isSafeMarkdownHref };";
  const mermaidBlocks = [];
  const sandbox = {
    module: { exports: {} },
    globalThis: { marked: markedUmd.marked },
    window: { marked: markedUmd.marked },
    t: (_k, fb) => fb,
    createMermaidBlock: (src) => {
      mermaidBlocks.push(src);
      const w = makeFakeElement("div");
      w.className = "dock-mermaid-wrap";
      w.textContent = src;
      return w;
    },
    document: {
      createElement: makeFakeElement,
      createTextNode: (data) => ({ nodeType: 3, data: String(data ?? "") }),
    },
  };
  vm.runInNewContext(snippet, sandbox);
  return { ...sandbox.module.exports, mermaidBlocks };
}

function findAll(root, pred, out = []) {
  if (!root || root.nodeType === 3) return out;
  if (pred(root)) out.push(root);
  for (const ch of root.children || []) findAll(ch, pred, out);
  return out;
}

test("ordered list with nested bullets preserves a single <ol> with 3 items instead of 1, 1, 1", () => {
  const { renderMarkdown } = loadRenderer();
  const root = makeFakeElement("div");
  renderMarkdown(root, [
    "1. 첫 번째 항목",
    "   - 하위 불릿 A",
    "   - 하위 불릿 B",
    "2. 두 번째 항목",
    "   - 하위 불릿 C",
    "3. 세 번째 항목",
  ].join("\n"));

  const topOls = root.children.filter(c => c.tagName === "OL");
  assert.equal(topOls.length, 1, "must keep all 3 numbered items in a single <ol>");
  const directLis = topOls[0].children.filter(c => c.tagName === "LI");
  assert.equal(directLis.length, 3, "single <ol> must contain 3 <li> items");
  const nestedUls = findAll(directLis[0], el => el.tagName === "UL");
  assert.equal(nestedUls.length, 1, "first <li> must contain nested <ul>");
  assert.equal(nestedUls[0].children.length, 2, "nested <ul> must contain 2 sub-bullets");
});

test("ordered list preserves non-1 start attribute", () => {
  const { renderMarkdown } = loadRenderer();
  const root = makeFakeElement("div");
  renderMarkdown(root, "3. 세 번째\n4. 네 번째");
  const ol = root.children.find(c => c.tagName === "OL");
  assert.ok(ol);
  assert.equal(ol.start, 3);
  assert.equal(ol.children.length, 2);
});

test("GFM tables, task lists, mermaid blocks, and collapsible tool calls render properly", () => {
  const { renderMarkdown, mermaidBlocks } = loadRenderer();
  const root = makeFakeElement("div");
  renderMarkdown(root, [
    "| 이름 | 상태 |",
    "| :--- | ---: |",
    "| nerv | **OK** |",
    "",
    "- [x] 완료됨",
    "- [ ] 대기 중",
    "",
    "```mermaid",
    "flowchart LR",
    "  A --> B",
    "```",
    "",
    "[tool] read_file | {\"path\":\"a.go\"}",
  ].join("\n"));

  const tables = findAll(root, el => el.tagName === "TABLE");
  assert.equal(tables.length, 1);
  const aligned = findAll(tables[0], el => el.dataset && el.dataset.align === "right");
  assert.ok(aligned.length >= 1);

  const checks = findAll(root, el => el.tagName === "INPUT" && el.type === "checkbox");
  assert.equal(checks.length, 2);
  assert.equal(checks[0].checked, true);
  assert.equal(checks[1].checked, false);

  assert.equal(mermaidBlocks.length, 1);
  assert.match(mermaidBlocks[0], /A --> B/);

  const toolFolds = findAll(root, el => el.tagName === "DETAILS" && el.classList.contains("md-tool-call"));
  assert.equal(toolFolds.length, 1);
});

test("XSS payloads (<script>, <img onerror>, javascript: links) are completely neutralized", () => {
  const { renderMarkdown } = loadRenderer();
  const root = makeFakeElement("div");
  renderMarkdown(root, [
    "<script>alert(1)</script>",
    "<img src=x onerror=alert(2)>",
    "[evil](javascript:alert(3))",
    "[safe](https://example.com)",
  ].join("\n\n"));

  assert.equal(findAll(root, el => el.tagName === "SCRIPT").length, 0);
  assert.equal(findAll(root, el => el.tagName === "IMG").length, 0);
  const links = findAll(root, el => el.tagName === "A");
  assert.equal(links.length, 1, "only safe https link should be rendered as <a>");
  assert.equal(links[0].href, "https://example.com");
  assert.equal(links[0].target, "_blank");
  assert.equal(links[0].rel, "noopener noreferrer");
});

test("all 13 previously plain-text UI locations now render via Markdown", () => {
  const checks = [
    ["releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseProjects.java", /renderMarkdown\(descEl,\s*desc\)/],
    ["shell-ui/src/main/webapp/js/10-workspace-and-releases.js", /renderMarkdown\(desc,\s*p\.description\)/],
    ["releases-ui/src/main/java/dev/sayaya/nerv/releases/MilestoneDetailModal.java", /renderMarkdown\(cmtText,\s*str\(c,\s*"text"\)\)/],
    ["seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java", /fieldMarkdown\(c,\s*Labels\.t\("seats\.responsibility"/],
    ["seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java", /fieldMarkdown\(c,\s*Labels\.t\("seats\.instructions"/],
    ["seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java", /renderMarkdown\(hl,\s*"\[" \+ str\(prin,\s*"applies_when"\)/],
    ["inbox-ui/src/main/java/dev/sayaya/nerv/inbox/Inbox.java", /renderMarkdown\(subH,\s*decisionHeadline\)/],
    ["inbox-ui/src/main/java/dev/sayaya/nerv/inbox/Inbox.java", /renderMarkdown\(bq,\s*line\)/],
    ["cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java", /fieldMarkdown\(root\(\),\s*Labels\.t\("cases\.s021"/],
    ["cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java", /renderMarkdown\(qEl,\s*targetPrefix/],
    ["cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java", /renderMarkdown\(reqFullBox,\s*cleanPrompt\)/],
    ["cases-ui/src/main/java/dev/sayaya/nerv/cases/IssueTriagePanel.java", /renderMarkdown\(noteEl,\s*prefix \+ resNote\)/],
    ["agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java", /renderMarkdown\(tailBox,\s*tail\)/],
    ["agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java", /renderMarkdown\(reqFullBox,\s*reqFull\)/],
    ["shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js", /renderDockMarkdown\(body,\s*msg\.text\)/],
  ];
  for (const [rel, re] of checks) {
    const src = rel.endsWith(".java") ? readModuleJava(uiRoot, rel) : fs.readFileSync(path.join(uiRoot, rel), "utf8");
    assert.match(src, re, `${rel} must use unified Markdown renderer`);
  }
});
