"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

function workShell(request) {
  const sandbox = {request, URL, URLSearchParams, location: {origin: "https://console.example", search: ""}};
  const source = fs.readFileSync(path.join(__dirname, "../shell-ui/src/main/webapp/js/16-work.js"), "utf8");
  vm.runInNewContext(source, sandbox);
  return sandbox;
}

test("legacy bookmarks retain scope, filters and fragments without rewriting external URLs", () => {
  const {canonicalWorkPath} = workShell();
  for (const [input, target] of [
    ["/cases/CASE-18?ws=a#decision", "/work/cases/CASE-18?ws=a#decision"],
    ["/cases/new?ws=b", "/work/cases?ws=b&create=1"],
    ["/routines?run=RRUN-old&ws=a#report", "/work/runs/RRUN-old?ws=a#report"],
    ["/routines", "/work/runs?type=routine"],
    ["/routines/daily", "/work/routines/daily"],
    ["/companions/qa?tab=routines", "/companions/qa?tab=work&view=routines"],
    ["/api/cases", "/api/cases"],
    ["https://example.org/cases/x", "https://example.org/cases/x"]
  ]) {
    assert.equal(canonicalWorkPath(input), target);
    assert.equal(canonicalWorkPath(target), target);
  }
});

test("auth and server failures never trigger legacy reads", async () => {
  for (const status of [401, 403, 500]) {
    const requests = [];
    const {loadWork} = workShell(async url => {
      requests.push(url);
      throw Object.assign(new Error("denied"), {status});
    });
    await assert.rejects(loadWork({tab: "runs", id: "RRUN-old"}, "?zone=open"), {status});
    assert.equal(requests.length, 1);
    assert.match(requests[0], /^\/api\/work\?/);
  }
});

test("work rows preserve collisions and never infer historical seat from current assignment", () => {
  const {workRows} = workShell();
  const cases = [{case_id: "CASE-1", assigned_seat: "new", recent_outputs: [{run_id: "same"}]}];
  const runs = [{run_id: "same", routine_id: "daily"}];
  const legacy = workRows(cases, {runs});
  assert.equal(legacy.runs.size, 2);
  assert.equal([...legacy.runs.values()][0].seat_id, undefined);
  const unified = workRows([], {items: [], routines: [], runs: [...runs, {run_id: "same", case_id: "CASE-1"}]});
  assert.equal(unified.runs.size, 2);
});

test("archive metadata survives unified and legacy projections without hiding runs", async () => {
  const shell = workShell(async url => {
    const params = new URL(url, shell.location.origin).searchParams;
    assert.equal(params.get("include_archived"), "1");
    assert.equal(params.get("seat_id"), "qa");
    return {items: [{type: "case", id: "old", archived: true}], routines: []};
  });
  shell.location.search = "?tab=work&include_archived=1";
  const {history} = await shell.loadWork({owner: "qa", tab: "cases"}, "?zone=secure");
  assert.equal(shell.workRows([], history).rows[0].archived, true);
  const cases = [{case_id: "old", archived: true, recent_outputs: [{run_id: "before"}]}];
  const legacy = shell.workRows(cases, {});
  assert.equal(legacy.rows[0].archived, true);
  assert.equal(legacy.runs.size, 1);
  delete history.items[0].archived;
  assert.equal(shell.workRows(cases, history).rows[0].archived, true);
});

test("operator guide uses live work routes and stage form controls", () => {
  const read = file => fs.readFileSync(path.resolve(__dirname, file), "utf8");
  const guide = read("../../../../docs/AGENT_GUIDE.md");
  const {canonicalWorkPath} = workShell();
  const instructions = guide.split("\n").filter(line => !line.startsWith("**기존 북마크 호환**")).join("\n");
  assert.doesNotMatch(instructions, /`\/(?:cases|routines|seats)\b/);
  for (const path of ["/cases", "/cases/new", "/routines", "/routines?run=RRUN-123"]) {
    assert.ok(guide.includes("`" + canonicalWorkPath(path) + "`"), path);
  }
  const java = (module, file) => read(`../${module}-ui/src/main/java/dev/sayaya/nerv/${module}/${file}.java`);
  const forms = [
    java("cases", "CaseCreateForm"), java("releases", "Releases"),
    java("releases", "ReleasePlanForm"), java("releases", "ReleaseProjects"),
    java("releases", "StageMilestoneEditor"), java("releases", "ReleaseStageForm"),
  ].join("\n");
  for (const id of ["new-case-goal", "submit-new-case", "rel-tab-board", "rel-tab-projects",
    "rel-new-btn", "proj-new-btn", "proj-repo", "proj-submit-btn", "new-rel-branch"]) {
    assert.ok(guide.includes("`#" + id + "`") && forms.includes('"' + id + '"'), id);
  }
  for (const field of ["mode", "owner_seat"]) {
    assert.ok(guide.includes(`[data-milestone-id="qa"] [data-ms-field="${field}"]`));
    assert.ok(forms.includes(`setAttribute("data-ms-field", "${field}")`));
  }
  for (const selector of guide.matchAll(/\x60#((?:proj-|new-rel-|new-case-)[\w-]+)\x60/g)) {
    const id = selector[1];
    assert.ok(forms.includes('"' + id + '"'), `stale guide selector #${id}`);
  }
  const labels = JSON.parse(read("../releases-ui/src/main/i18n/language.ko.json"));
  for (const key of ["tab.board", "tab.projects", "s057", "proj.new", "proj.msAdd", "proj.verifier", "proj.saveUpdate"]) {
    const label = labels["releases." + key];
    assert.ok(label && guide.includes(label), key);
  }
  assert.doesNotMatch(guide, /#seat-(?:routines-panel|add-routine-link|open-scheduler-link)\b/);
});

test("CASE-NERV-968: workActiveFilters & workResetPath surface hidden run filters, keep tab/companion scope, and distinguish empty states", () => {
  const ko = JSON.parse(fs.readFileSync(path.resolve(__dirname, "../shell-ui/src/main/i18n/language.ko.json"), "utf8"));
  const en = JSON.parse(fs.readFileSync(path.resolve(__dirname, "../shell-ui/src/main/i18n/language.en.json"), "utf8"));
  for (const key of ["work.empty", "work.emptyFiltered", "work.activeFilters", "work.resetFilters", "work.filteredCount", "work.filterCase", "work.filterRoutine"]) {
    assert.ok(ko[key] && ko[key].trim(), `missing ko key ${key}`);
    assert.ok(en[key] && en[key].trim(), `missing en key ${key}`);
  }
  const sandbox = {
    request: async () => ({}),
    URL,
    URLSearchParams,
    location: {origin: "https://console.example", search: ""},
    t: (k, fb) => ko[k] || fb,
    routineStatusMeta: s => ({label: s}),
  };
  const src = fs.readFileSync(path.join(__dirname, "../shell-ui/src/main/webapp/js/16-work.js"), "utf8");
  vm.runInNewContext(src, sandbox);

  const runParams = new URLSearchParams("q=no_matching_case_282&case_id=CASE-11&routine_id=rt_daily&status=failed&range=7d&cursor=abc&page=2&ws=nerv");
  const active = sandbox.workActiveFilters(runParams, {owner: "", tab: "runs"});
  assert.deepEqual(Array.from(active, f => f.key), ["q", "status", "range", "case_id", "routine_id"]);
  assert.equal(sandbox.workResetPath("/work/runs", runParams), "/work/runs?ws=nerv");

  // Companion scope (tab=work&view=runs) is preserved when resetting filters
  const seatParams = new URLSearchParams("tab=work&view=runs&q=missing&status=failed&cursor=c1&ws=nerv");
  assert.equal(sandbox.workResetPath("/companions/orders-api", seatParams), "/companions/orders-api?tab=work&view=runs&ws=nerv");

  // Source guards for empty state distinction & keyboard-accessible result summary
  assert.match(src, /data-empty-kind|dataset\.emptyKind\s*=\s*activeFilters\.length\s*\?\s*"filtered"\s*:\s*"initial"/);
  assert.match(src, /work-result-summary/);
  assert.match(src, /work-empty-reset/);
  assert.match(src, /work-empty-cta/);
});

test("CASE-NERV-965: work run cards group identity/time and runtime/model/duration semantically without clipping or case-transform", () => {
  const read = file => fs.readFileSync(path.resolve(__dirname, file), "utf8");
  const workJs = read("../shell-ui/src/main/webapp/js/16-work.js");
  const workCss = read("../shell-ui/src/main/webapp/css/23-work.css");
  assert.doesNotMatch(workJs, /add\(card,\s*"small",\s*\[key,/);
  assert.match(workJs, /"work-facts"/);
  assert.match(workJs, /dataset\.factGroup\s*=\s*"identity"/);
  assert.match(workJs, /dataset\.factGroup\s*=\s*"runtime"/);
  assert.match(workJs, /work-fact-id/);
  assert.match(workJs, /work-fact-model/);
  assert.match(workJs, /work-fact-duration/);
  assert.match(workCss, /\.work-fact-item\s*\{[\s\S]*white-space:\s*normal;[\s\S]*overflow:\s*visible;[\s\S]*overflow-wrap:\s*anywhere;[\s\S]*text-transform:\s*none;/);
});

test("CASE-NERV-963: case detail distinguishes global run history tab from scoped case run link and provides ko/en filter labels", () => {
  const read = file => fs.readFileSync(path.resolve(__dirname, file), "utf8");
  const workJs = read("../shell-ui/src/main/webapp/js/16-work.js");
  const ko = JSON.parse(read("../shell-ui/src/main/i18n/language.ko.json"));
  const en = JSON.parse(read("../shell-ui/src/main/i18n/language.en.json"));
  for (const key of ["work.runs", "work.caseRuns", "work.routineRuns", "work.activeFilters", "work.filterCase", "work.filterRoutine", "work.clearFilter", "work.viewAllRuns", "work.emptyFiltered"]) {
    assert.ok(ko[key] && ko[key].trim(), `missing ko key ${key}`);
    assert.ok(en[key] && en[key].trim(), `missing en key ${key}`);
  }
  assert.notEqual(ko["work.runs"], ko["work.caseRuns"]);
  assert.notEqual(en["work.runs"], en["work.caseRuns"]);
  assert.match(workJs, /text\("caseRuns"\)/);
  assert.match(workJs, /work-case-context/);
  assert.match(workJs, /work-active-filters/);
  assert.match(workJs, /work-filter-clear/);
  assert.match(workJs, /work-empty-reset/);
});

test("CASE-NERV-972: search keeps logical focus, detail focuses heading, back navigation restores item link & scroll (with list fallback), and live refresh never steals focus", () => {
  const ko = JSON.parse(fs.readFileSync(path.resolve(__dirname, "../shell-ui/src/main/i18n/language.ko.json"), "utf8"));
  const en = JSON.parse(fs.readFileSync(path.resolve(__dirname, "../shell-ui/src/main/i18n/language.en.json"), "utf8"));
  assert.ok(ko["work.resultCount"] && ko["work.resultCount"].includes("{count}"));
  assert.ok(en["work.resultCount"] && en["work.resultCount"].includes("{count}"));

  const src = fs.readFileSync(path.join(__dirname, "../shell-ui/src/main/webapp/js/16-work.js"), "utf8");
  let focused = null;
  let scrolledY = -1;
  const makeFocusNode = (name, extra = {}) => ({
    name,
    tagName: extra.tagName || "A",
    value: extra.value || "",
    dataset: extra.dataset || {},
    attrs: {},
    setAttribute(k, v) { this.attrs[k] = String(v); },
    hasAttribute(k) { return k in this.attrs; },
    focus() { focused = this; doc.activeElement = this; },
  });
  const searchInput = makeFocusNode("searchInput", {tagName: "INPUT", value: "CASE-11"});
  const detailHeading = makeFocusNode("detailHeading", {tagName: "H2"});
  const resultLink = makeFocusNode("resultLink", {dataset: {workItemKey: "case:CASE-11"}});
  const workList = makeFocusNode("workList", {tagName: "DIV"});
  const doc = {body: {tagName: "BODY"}, activeElement: null, querySelector: () => null};
  const win = {scrollTo(_x, y) { scrolledY = y; }};
  const sandbox = {
    request: async () => ({}),
    URL,
    URLSearchParams,
    location: {origin: "https://console.example", search: ""},
    document: doc,
    window: win,
    $: () => null,
  };
  vm.runInNewContext(src + "\nthis.__setPending = v => { workPendingFocus = v; };", sandbox);

  const rootWithItem = {
    querySelector(sel) {
      if (sel.includes('input[name="q"]')) return searchInput;
      if (sel === ".work-card h2") return detailHeading;
      if (sel === ".work-list") return workList;
      return null;
    },
    querySelectorAll(sel) {
      return sel === "a.work-title" ? [resultLink] : [];
    },
  };

  // 1) Search submit keeps focus in search input
  const frames = [];
  sandbox.requestAnimationFrame = fn => frames.push(fn);
  sandbox.__setPending({kind: "search"});
  sandbox.scheduleWorkFocus(rootWithItem, {}, "/work");
  sandbox.__setPending({kind: "search"});
  frames.shift()(); // The archive filter's frame must not consume the newer search.
  assert.equal(focused, null);
  sandbox.scheduleWorkFocus(rootWithItem, {}, "/work?q=CASE-11");
  frames.shift()();
  assert.equal(focused, searchInput);

  // 2) Live refresh does NOT steal focus from user typing
  focused = null;
  doc.activeElement = searchInput;
  sandbox.__setPending({kind: "history"});
  assert.equal(sandbox.applyWorkFocusAfterRender(rootWithItem, {owner: "", tab: "", id: ""}, "/work?q=CASE-11", true), false);
  assert.equal(focused, null);

  // 3) Entering detail focuses heading
  sandbox.__setPending({kind: "detail"});
  assert.equal(sandbox.applyWorkFocusAfterRender(rootWithItem, {owner: "", tab: "routines", id: "rt_1"}, "/work/routines/rt_1", false), true);
  assert.equal(focused, detailHeading);
  assert.equal(detailHeading.attrs.tabindex, "-1");

  // 4) Back navigation restores scroll position and clicked result link
  sandbox.saveWorkListReturnState("/work?q=CASE-11", "case:CASE-11", 420);
  sandbox.__setPending({kind: "history"});
  assert.equal(sandbox.applyWorkFocusAfterRender(rootWithItem, {owner: "", tab: "", id: ""}, "/work?q=CASE-11", false), true);
  assert.equal(scrolledY, 420);
  assert.equal(focused, resultLink);

  // 5) When saved item disappears, back navigation falls back to .work-list container
  const rootWithoutItem = {...rootWithItem, querySelectorAll: () => []};
  sandbox.saveWorkListReturnState("/work?q=CASE-11", "case:CASE-11", 180);
  sandbox.__setPending({kind: "history"});
  assert.equal(sandbox.applyWorkFocusAfterRender(rootWithoutItem, {owner: "", tab: "", id: ""}, "/work?q=CASE-11", false), true);
  assert.equal(scrolledY, 180);
  assert.equal(focused, workList);
});
