"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { readAllConsoleCss } = require("./read-all-css.cjs");
const vm = require("node:vm");

function workShell(request) {
  const sandbox = {request, t: (key, fallback) => fallback, URL, URLSearchParams, location: {origin: "https://console.example", search: ""}};
  const source = fs.readFileSync(path.join(__dirname, "../shell-ui/src/main/webapp/js/16-work.js"), "utf8");
  vm.runInNewContext(source, sandbox);
  return sandbox;
}

test("work renderer falls back to the active workspace and refreshes on a scope change", () => {
  const shell = workShell();
  const hosts = new Map();
  const rendered = [];
  Object.assign(shell, {
    zone: "secure", manager: true, workspaceID: "demo",
    $: () => null, appPath: () => "/work",
    document: {createElement: () => ({})},
    renderPanel: (_, key, inputs) => {
      if (!hosts.has(inputs)) hosts.set(inputs, {});
      return hosts.get(inputs);
    },
    renderWork: (_, route) => rendered.push(route.workspaceId),
    reconcileWorkDom: () => {}
  });
  const draw = shell.workRenderer({owner: "", tab: "", id: ""});
  draw("{}");
  draw("{}");
  shell.workspaceID = "second";
  draw("{}");
  draw(JSON.stringify({workspace_id: "explicit"}));
  delete shell.workspaceID;
  draw("{}");
  assert.deepEqual(rendered, ["demo", "second", "explicit", ""]);
});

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

  // A keyboard user can reach Reset before the search restoration frame.
  const resetLink = makeFocusNode("reset");
  doc.activeElement = doc.body;
  sandbox.__setPending({kind: "search"});
  sandbox.scheduleWorkFocus(rootWithItem, {}, "/work?q=missing");
  resetLink.focus();
  frames.shift()();
  assert.equal(focused, resetLink);
  // The abandoned request must not run again on a later render.
  doc.activeElement = doc.body;
  assert.equal(sandbox.applyWorkFocusAfterRender(rootWithItem, {}, "/work?q=missing", false), false);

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

test("CASE-NERV-978: creation dates never come from retries, archival, edits or run times", () => {
  const shell = workShell();
  const at = "2026-12-26T01:00:00Z";
  const cases = [{case_id: "C", archived_at: at, dashboard: {first_at: at, last_at: at}}];
  const routines = [{id: "R", updated_at: at, last_run_at: at, next_run_at: at}];
  const items = [{id: "C", type: "case"}, {id: "R", type: "routine"}];
  for (const history of [{routines}, {items, routines}]) {
    const {rows} = shell.workRows(cases, history);
    assert.equal(rows.length, 2);
    for (const row of rows) assert.equal(shell.workRowCreatedAt(row), "");
    assert.equal(shell.canSortWorkByCreatedAt(rows), false);
  }
  assert.equal(shell.workRowCreatedAt({data: {started_at: at, finished_at: at}}), "");

  // The optional field may arrive on the combined item or its source record.
  items[0].created_at = at;
  routines[0].created_at = "2026-12-20T09:00:00Z";
  const {rows} = shell.workRows(cases, {items, routines});
  assert.equal(shell.workRowCreatedAt(rows[0]), at);
  assert.equal(shell.workRowCreatedAt(rows[1]), routines[0].created_at);
  assert.equal(shell.canSortWorkByCreatedAt(rows), true);
  rows[0].created_at = "unknown";
  assert.equal(shell.canSortWorkByCreatedAt(rows), false);
  assert.equal(shell.formatWorkDate(shell.workRowCreatedAt(rows[0])), "");
});

test("CASE-NERV-978: all-work status tones, conditional date sorting, filter reset, permission-gated creation, and KO/EN i18n", () => {
  const ko = JSON.parse(fs.readFileSync(path.resolve(__dirname, "../shell-ui/src/main/i18n/language.ko.json"), "utf8"));
  const en = JSON.parse(fs.readFileSync(path.resolve(__dirname, "../shell-ui/src/main/i18n/language.en.json"), "utf8"));
  for (const key of [
    "work.searchPlaceholder", "work.resetFilters", "work.createMenu",
    "work.colTitle", "work.createdAt", "work.unassigned", "work.dateMissing",
    "work.sortNewest", "work.sortOldest", "work.sortByCreated", "work.emptyFiltered"
  ]) {
    assert.ok(ko[key], `missing ko key ${key}`);
    assert.ok(en[key], `missing en key ${key}`);
  }

  const shell = workShell();
  assert.equal(shell.workStatusTone("failed"), "error");
  assert.equal(shell.workStatusTone("at_risk"), "error");
  assert.equal(shell.workStatusTone("blocked_on_decision"), "warning");
  assert.equal(shell.workStatusTone("paused"), "warning");
  assert.equal(shell.workStatusTone("cell_running"), "active");
  assert.equal(shell.workStatusTone("investigating"), "active");
  assert.equal(shell.workStatusTone("verified"), "success");
  assert.equal(shell.workStatusTone("closed"), "success");
  assert.equal(shell.workStatusTone("idle"), "neutral");

  // Date sorting is only enabled when ALL visible rows have valid created_at timestamps
  assert.equal(shell.canSortWorkByCreatedAt([
    {data: {created_at: "2026-11-28T09:12:00Z"}},
    {data: {created_at: "2026-11-29T10:00:00Z"}},
  ]), true);
  assert.equal(shell.canSortWorkByCreatedAt([
    {data: {created_at: "2026-11-28T09:12:00Z"}},
    {data: {}},
  ]), false);
  assert.equal(shell.canSortWorkByCreatedAt([
    {data: {created_at: "2026-11-28T09:12:00Z"}},
  ]), false);

  // Filter active detection & reset path preserves companion scope while clearing filters
  assert.equal(Boolean(shell.workActiveFilters(new URLSearchParams(""), {owner: "", tab: ""}).length), false);
  assert.equal(Boolean(shell.workActiveFilters(new URLSearchParams("q=CASE-11"), {owner: "", tab: ""}).length), true);
  assert.equal(Boolean(shell.workActiveFilters(new URLSearchParams("include_archived=1"), {owner: "", tab: ""}).length), true);
  assert.equal(
    shell.workResetPath("/companions/orders-api", new URLSearchParams("tab=work&view=&q=foo&status=failed&page=2&include_archived=1")),
    "/companions/orders-api?tab=work&view="
  );
  assert.equal(
    shell.workResetPath("/work", new URLSearchParams("q=foo&type=case&seat_id=qa&status=closed&sort=created_asc")),
    "/work"
  );

  // Render all-work table with unassigned owner, missing date, and viewer permissions (no create links)
  const makeEl = tag => {
    const el = {
      tagName: String(tag).toUpperCase(),
      className: "",
      textContent: "",
      children: [],
      attrs: {},
      dataset: {},
      setAttribute(k, v) { this.attrs[k] = String(v); },
      getAttribute(k) { return this.attrs[k]; },
      append(...nodes) { this.children.push(...nodes); },
      insertBefore(node, ref) {
        const existing = this.children.indexOf(node);
        if (existing >= 0) this.children.splice(existing, 1);
        const i = this.children.indexOf(ref);
        if (i >= 0) this.children.splice(i, 0, node);
        else this.children.push(node);
      },
      add(opt) { this.children.push(opt); },
    };
    return el;
  };
  const findAll = (node, pred, out = []) => {
    if (!node || typeof node !== "object") return out;
    if (pred(node)) out.push(node);
    for (const c of node.children || []) findAll(c, pred, out);
    return out;
  };
  const src = fs.readFileSync(path.join(__dirname, "../shell-ui/src/main/webapp/js/16-work.js"), "utf8");
  const renderSandbox = {
    request: async () => ({}),
    URL,
    URLSearchParams,
    location: {origin: "https://console.example", search: ""},
    document: {createElement: makeEl},
    Option: function(text, value) { return {tagName: "OPTION", text, value}; },
    t: (k, fb) => en[k] || fb,
    routineStatusMeta: s => ({label: s}),
    appPath: () => "/work",
    buildAppURL: p => p,
    go: () => {},
    zone: "open",
    manager: false,
    lang: "en",
  };
  vm.runInNewContext(src, renderSandbox);

  const root = makeEl("div");
  const items = [
    {type: "case", id: "CASE-1", title: "Very long case title for layout check", seat: "orders-api", status: "cell_running", data: {created_at: "2026-11-28T09:12:00Z"}},
    {type: "routine", id: "rt_daily", title: "Daily regression", seat: "", status: "paused", data: {}},
  ];
  const seatName = id => id === "orders-api" ? "주문 / API" : id;
  renderSandbox.renderWork(root, {owner: "", tab: "", id: "", seatName}, new URLSearchParams(""), items, items, {}, false, false, []);
  const ownerLink = findAll(root, n => n.className === "work-owner-link")[0];
  assert.equal(ownerLink.textContent, "주문 / API");
  assert.equal(ownerLink.href, "/companions/orders-api?tab=work");
  const seatOpt = findAll(root, n => n.tagName === "MD-SELECT-OPTION" && n.getAttribute("value") === "orders-api")[0];
  assert.ok(seatOpt, "orders-api md-select-option should exist");
  assert.equal(findAll(seatOpt, n => n.getAttribute("slot") === "headline")[0].textContent, "주문 / API");
  const chip = renderSandbox.workActiveFilters(new URLSearchParams("seat_id=orders-api"), {seatName})[0];
  assert.equal(chip.display, "주문 / API");
  assert.equal(chip.value, "orders-api");

  // Table header & rows exist
  assert.equal(findAll(root, n => n.className === "work-table-head").length, 1);
  assert.equal(findAll(root, n => n.className === "work-card work-row").length, 2);
  // Status badges carry both text and semantic tone
  const badges = findAll(root, n => n.className === "work-status-badge");
  assert.deepEqual(badges.map(b => b.dataset.tone), ["active", "warning"]);
  // Unassigned fallback & missing date indicator rendered cleanly
  assert.equal(findAll(root, n => n.textContent === "Unassigned").length, 1);
  assert.equal(findAll(root, n => (n.className || "").includes("work-date-missing")).length, 1);
  // Mixed created_at -> date sort button is hidden
  assert.equal(findAll(root, n => n.className === "work-sort-btn").length, 0);
  // Open/viewer role -> no create menu rendered
  assert.equal(findAll(root, n => n.className === "work-create-menu").length, 0);

  // Workspace-specific case and routine permissions are independent.
  renderSandbox.zone = "secure";
  for (const [manage, create, expected] of [[false, true, "New case"], [true, false, "New routine"]]) {
    const scoped = makeEl("div");
    renderSandbox.renderWork(scoped, {owner: "", tab: "", id: ""}, new URLSearchParams(), [], [], {}, manage, create, []);
    assert.deepEqual(findAll(scoped, n => n.className === "work-create-link").map(n => n.textContent), [expected]);
  }

  // When all items have valid created_at and user is secure manager, date sort + both create links render
  renderSandbox.zone = "secure";
  renderSandbox.manager = true;
  const root2 = makeEl("div");
  const datedItems = [
    {type: "case", id: "CASE-1", title: "Older case", seat: "orders-api", status: "closed", data: {created_at: "2026-11-28T09:12:00Z"}},
    {type: "case", id: "CASE-2", title: "Newer case", seat: "orders-api", status: "failed", data: {created_at: "2026-11-30T09:12:00Z"}},
  ];
  renderSandbox.renderWork(root2, {owner: "", tab: "", id: ""}, new URLSearchParams("sort=created_desc"), datedItems, datedItems, {}, true, true, []);
  assert.equal(findAll(root2, n => n.className === "work-sort-btn").length, 1);
  assert.deepEqual(
    findAll(root2, n => n.className === "work-title").map(n => n.textContent),
    ["Newer case", "Older case"]
  );
  assert.deepEqual(
    findAll(root2, n => (n.className || "").includes("work-create-link")).map(n => n.textContent),
    ["New case", "New routine"]
  );
});


test("all work never downgrades an authorization failure or two failed reads to an empty list", async () => {
  const route = {tab: "", owner: "", id: ""};
  const failed = status => Promise.reject(Object.assign(new Error("request failed"), {status}));
  for (const status of [401, 403]) {
    await assert.rejects(workShell(() => failed(status)).loadScreenWithWork(Promise.resolve({}), route, "", {}), {status});
    await assert.rejects(workShell(async () => ({})).loadScreenWithWork(failed(status), route, "", {}), {status});
  }
  await assert.rejects(workShell(() => failed(503)).loadScreenWithWork(failed(500), route, "", {}), {status: 500});
});

test("CASE-NERV-1009 / CASE-NERV-1068: work visualizations (status buckets, owner workloads, routine sparkline, run summary), KO/EN symmetry, and hill chart removal", () => {
  const ko = JSON.parse(fs.readFileSync(path.join(__dirname, "../shell-ui/src/main/i18n/language.ko.json"), "utf8"));
  const en = JSON.parse(fs.readFileSync(path.join(__dirname, "../shell-ui/src/main/i18n/language.en.json"), "utf8"));
  const keys = [
    "work.statusDistribution", "work.bucketActive", "work.bucketWarning", "work.bucketError",
    "work.bucketSuccess", "work.bucketNeutral", "work.ownerWorkload",
    "work.sparkRecent", "work.successRate", "work.nextRun", "work.consecutiveErrors",
    "work.autoPaused", "work.runOutcomes", "work.runOk", "work.runFail",
    "work.runInterrupted", "work.runRunning", "work.durationCompare"
  ];
  for (const key of keys) {
    assert.ok(ko[key] && ko[key].trim(), `missing ko key ${key}`);
    assert.ok(en[key] && en[key].trim(), `missing en key ${key}`);
  }

  const shell = workShell();
  const sampleRows = [
    {type: "case", id: "C-1", title: "Active", seat: "frontend", status: "cell_running", data: {state: "cell_running"}},
    {type: "case", id: "C-2", title: "Risk", seat: "backend", status: "at_risk", data: {state: "at_risk"}},
    {type: "case", id: "C-3", title: "Done", seat: "frontend", status: "closed", data: {state: "closed"}},
    {type: "routine", id: "RT-1", title: "Daily", seat: "frontend", status: "paused", data: {id: "RT-1", enabled: false, auto_paused: true, next_run_at: "2026-12-29T00:00:00Z"}}
  ];

  // 1. Status buckets & owner workloads
  const buckets = shell.workStatusBuckets(sampleRows);
  assert.deepEqual(Array.from(buckets, b => b.tone), ["active", "warning", "error", "success"]);
  const workloads = shell.workOwnerWorkloads(sampleRows);
  assert.equal(workloads[0].seat, "frontend");
  assert.equal(workloads[0].cases, 2);
  assert.equal(workloads[0].routines, 1);
  assert.equal(workloads[1].seat, "backend");

  // 2. Hill chart removed (CASE-NERV-1068)
  assert.equal(typeof shell.workHillPoints, "undefined");
  assert.equal(ko["work.hillTitle"], undefined);
  assert.equal(en["work.hillTitle"], undefined);

  // 3. Routine sparkline
  const runsMap = new Map([
    ["1", {run_id: "R1", routine_id: "RT-1", status: "ok", started_at: "2026-12-25T00:00:00Z"}],
    ["2", {run_id: "R2", routine_id: "RT-1", status: "failed", started_at: "2026-12-26T00:00:00Z"}],
    ["3", {run_id: "R3", routine_id: "RT-1", status: "ok", started_at: "2026-12-27T00:00:00Z"}]
  ]);
  const spark = shell.workRoutineSparkline({id: "RT-1"}, runsMap);
  assert.equal(spark.dots.length, 3);
  assert.equal(spark.ok, 2);
  assert.equal(spark.fail, 1);
  assert.equal(spark.rate, 67);
  const emptySpark = shell.workRoutineSparkline({id: "RT-EMPTY", enabled: false}, runsMap);
  assert.equal(emptySpark.dots.length, 1);
  assert.equal(emptySpark.dots[0].tone, "warning");

  // 4. Run summary & max duration
  const runRows = [
    {type: "run", id: "R1", status: "ok", data: {duration_ms: 1200}},
    {type: "run", id: "R2", status: "failed", data: {duration_ms: 4800}},
    {type: "run", id: "R3", status: "interrupted", data: {duration_ms: 2400}}
  ];
  const sum = shell.workRunSummary(runRows);
  assert.equal(sum.ok, 1);
  assert.equal(sum.fail, 1);
  assert.equal(sum.interrupted, 1);
  assert.equal(sum.maxDurationMs, 4800);

  // 5. Render verification across all 4 tabs in mock DOM
  const makeEl = tag => ({
    tagName: String(tag).toUpperCase(),
    className: "",
    textContent: "",
    children: [],
    attrs: {},
    dataset: {},
    style: {},
    setAttribute(k, v) { this.attrs[k] = String(v); },
    getAttribute(k) { return this.attrs[k]; },
    append(...nodes) { this.children.push(...nodes); },
    insertBefore(node, ref) {
      const existing = this.children.indexOf(node);
      if (existing >= 0) this.children.splice(existing, 1);
      const i = this.children.indexOf(ref);
      if (i >= 0) this.children.splice(i, 0, node);
      else this.children.push(node);
    },
    add(opt) { this.children.push(opt); }
  });
  const findAll = (node, pred, out = []) => {
    if (!node || typeof node !== "object") return out;
    if (pred(node)) out.push(node);
    for (const c of node.children || []) findAll(c, pred, out);
    return out;
  };
  const src = fs.readFileSync(path.join(__dirname, "../shell-ui/src/main/webapp/js/16-work.js"), "utf8");
  const sandbox = {
    request: async () => ({}),
    URL, URLSearchParams,
    location: {origin: "https://console.example", search: ""},
    document: {createElement: makeEl, createElementNS: (_, tag) => makeEl(tag)},
    Option: function(text, value) { return {tagName: "OPTION", text, value}; },
    t: (k, fb) => en[k] || fb,
    routineStatusMeta: s => ({label: s}),
    formatRoutineDuration: ms => ms + "ms",
    appPath: () => "/work",
    buildAppURL: p => p,
    go: () => {},
    zone: "secure", manager: true, lang: "en"
  };
  vm.runInNewContext(src, sandbox);

  // All work tab (CASE-NERV-1529: segmented status ratio bar + proportional horizontal stacked owner bars)
  const allRoot = makeEl("div");
  sandbox.renderWork(allRoot, {owner: "", tab: "", id: ""}, new URLSearchParams(""), sampleRows, sampleRows, {}, true, true, [], runsMap);
  assert.equal(findAll(allRoot, n => (n.className || "").includes("work-status-viz")).length, 1);
  assert.equal(findAll(allRoot, n => (n.className || "").includes("work-ratio-bar")).length, 1);
  assert.equal(findAll(allRoot, n => n.className === "work-owner-row").length, 2);
  assert.ok(findAll(allRoot, n => n.className === "work-owner-seg").length >= 2);

  // Cases tab (no hill chart or duplicate stage-pipeline above Kanban board)
  const casesRoot = makeEl("div");
  sandbox.renderWork(casesRoot, {owner: "", tab: "cases", id: ""}, new URLSearchParams(""), sampleRows, sampleRows, {}, true, true, [], runsMap);
  assert.equal(findAll(casesRoot, n => (n.className || "").includes("work-hill-card")).length, 0);
  assert.equal(findAll(casesRoot, n => (n.attrs?.class || "").includes("hill-pin")).length, 0);
  assert.equal(findAll(casesRoot, n => (n.className || "").includes("stage-pipeline")).length, 0);

  // Routines tab (spark dots)
  const rtRows = sampleRows.filter(r => r.type === "routine");
  const rtRoot = makeEl("div");
  sandbox.renderWork(rtRoot, {owner: "", tab: "routines", id: ""}, new URLSearchParams(""), rtRows, rtRows, {}, true, true, [], runsMap);
  assert.equal(findAll(rtRoot, n => n.className === "work-spark-dot").length, 3);

  // Runs tab (outcome summary + relative duration bars)
  const runsRoot = makeEl("div");
  sandbox.renderWork(runsRoot, {owner: "", tab: "runs", id: ""}, new URLSearchParams(""), runRows, runRows, {}, true, true, [], runsMap);
  assert.equal(findAll(runsRoot, n => (n.className || "").includes("work-runs-summary")).length, 1);
  assert.equal(findAll(runsRoot, n => n.className === "work-duration-fill").length, 3);
});

test("CASE-NERV-1010: MD3 work tabs (icons, count/alert badges, arrow-key nav), unified header shell, detail breadcrumbs, and KO/EN keys", () => {
  const ko = JSON.parse(fs.readFileSync(path.join(__dirname, "../shell-ui/src/main/i18n/language.ko.json"), "utf8"));
  const en = JSON.parse(fs.readFileSync(path.join(__dirname, "../shell-ui/src/main/i18n/language.en.json"), "utf8"));
  for (const key of ["work.backToList", "work.breadcrumb", "work.tabCount", "work.tabAlerts"]) {
    assert.ok(ko[key] && ko[key].trim(), `missing ko key ${key}`);
    assert.ok(en[key] && en[key].trim(), `missing en key ${key}`);
  }

  const shell = workShell();
  const sampleRows = [
    {type: "case", id: "CASE-1", title: "Active", seat: "frontend", status: "cell_running", data: {}},
    {type: "case", id: "CASE-2", title: "Risk", seat: "backend", status: "at_risk", data: {}},
    {type: "routine", id: "RT-1", title: "Daily", seat: "frontend", status: "paused", data: {}}
  ];
  const runsMap = new Map([["1", {run_id: "R1", seat_id: "frontend", status: "failed"}]]);

  // Tab counts & alert aggregation + cross-tab cache persistence
  const countsAll = shell.workTabCounts(sampleRows, runsMap, {owner: "", tab: ""}, "secure:");
  assert.equal(countsAll.all, 3);
  assert.equal(countsAll.cases, 2);
  assert.equal(countsAll.routines, 1);
  assert.equal(countsAll.runs, 1);
  assert.equal(countsAll.alerts.cases, 1);
  assert.equal(countsAll.alerts.routines, 1);
  assert.equal(countsAll.alerts.runs, 1);
  // Switching to cases tab keeps cached routines/runs counts
  const countsCases = shell.workTabCounts(sampleRows.filter(r => r.type === "case"), new Map(), {owner: "", tab: "cases"}, "secure:");
  assert.equal(countsCases.cases, 2);
  assert.equal(countsCases.routines, 1);
  assert.equal(countsCases.runs, 1);

  // Detail back target preserves saved list origin and falls back cleanly on deep link
  const fallback = shell.workDetailBackTarget("routines", "", null);
  assert.equal(fallback.path, "/work/routines");
  assert.equal(fallback.restored, false);
  const restored = shell.workDetailBackTarget("routines", "", {path: "/work?q=daily", tab: "", owner: ""});
  assert.equal(restored.path, "/work?q=daily");
  assert.equal(restored.restored, true);

  // Render MD3 tabs + arrow-key navigation + detail breadcrumbs
  let focusedEl = null;
  const makeEl = tag => ({
    tagName: String(tag).toUpperCase(),
    className: "",
    textContent: "",
    children: [],
    attrs: {},
    dataset: {},
    style: {},
    setAttribute(k, v) { this.attrs[k] = String(v); },
    getAttribute(k) { return this.attrs[k]; },
    append(...nodes) { this.children.push(...nodes); },
    insertBefore(node, ref) {
      const existing = this.children.indexOf(node);
      if (existing >= 0) this.children.splice(existing, 1);
      const i = this.children.indexOf(ref);
      if (i >= 0) this.children.splice(i, 0, node);
      else this.children.push(node);
    },
    add(opt) { this.children.push(opt); },
    focus() { focusedEl = this; }
  });
  const findAll = (node, pred, out = []) => {
    if (!node || typeof node !== "object") return out;
    if (pred(node)) out.push(node);
    for (const c of node.children || []) findAll(c, pred, out);
    return out;
  };
  const src = fs.readFileSync(path.join(__dirname, "../shell-ui/src/main/webapp/js/16-work.js"), "utf8");
  const sandbox = {
    request: async () => ({}),
    URL, URLSearchParams,
    location: {origin: "https://console.example", search: ""},
    document: {createElement: makeEl, createElementNS: (_, tag) => makeEl(tag)},
    Option: function(text, value) { return {tagName: "OPTION", text, value}; },
    t: (k, fb) => en[k] || fb,
    routineStatusMeta: s => ({label: s}),
    formatRoutineDuration: ms => ms + "ms",
    appPath: () => "/work",
    buildAppURL: p => p,
    go: () => {},
    zone: "secure", manager: true, lang: "en"
  };
  vm.runInNewContext(src, sandbox);

  const root = makeEl("div");
  sandbox.renderWork(root, {owner: "", tab: "", id: ""}, new URLSearchParams(""), sampleRows, sampleRows, {}, true, true, [], runsMap, countsAll);
  const tabLinks = findAll(root, n => n.className === "work-tab-link");
  // CASE-NERV-1448: top-level work tabs consolidated to 3 (all, cases, routines); runs integrated via mode switch inside all-work.
  assert.equal(tabLinks.length, 3);
  assert.deepEqual(tabLinks.map(a => a.dataset.count), ["3", "2", "1"]);
  assert.equal(tabLinks[1].dataset.hasAlert, "true");
  assert.equal(findAll(root, n => (n.attrs?.class || "").includes("work-tab-icon")).length, 3);
  // ArrowRight moves focus from tab 0 to tab 1
  tabLinks[0].onkeydown({key: "ArrowRight", preventDefault() {}});
  assert.equal(focusedEl, tabLinks[1]);

  // Detail breadcrumb rendered on cases, routines, and runs detail
  for (const [tab, id] of [["cases", "CASE-1"], ["routines", "RT-1"], ["runs", "R1"]]) {
    const dRoot = makeEl("div");
    sandbox.renderWork(dRoot, {owner: "", tab, id}, new URLSearchParams(""), sampleRows, sampleRows, {}, true, true, [], runsMap, countsAll);
    assert.equal(findAll(dRoot, n => (n.className || "").includes("work-detail-bar")).length, 1, `missing detail bar on ${tab}`);
    assert.equal(findAll(dRoot, n => n.className === "work-back-link").length, 1, `missing back link on ${tab}`);
  }
});

test("CASE-NERV-1038: /work visual signature ignores volatile stream output and reconciles DOM granularly without flicker", () => {
  const src = fs.readFileSync(path.join(__dirname, "../shell-ui/src/main/webapp/js/16-work.js"), "utf8");
  const consoleJs = fs.readFileSync(path.join(__dirname, "../shell-ui/src/main/webapp/console.js"), "utf8");

  assert.match(src, /function workVisualSignature\(/, "16-work.js must define workVisualSignature");
  assert.match(src, /function reconcileWorkDom\(/, "16-work.js must define reconcileWorkDom");
  assert.match(src, /function reconcileWorkChildList\(/, "16-work.js must define reconcileWorkChildList");
  assert.match(src, /shellKey = JSON\.stringify\(\["work-shell",/, "workRenderer must use a stable shellKey for renderPanel");
  assert.match(src, /host\.__workVisualSig !== visualSig/, "workRenderer must skip DOM work when visual signature is unchanged");
  assert.match(src, /card\.dataset\.workCardKey = type \+ ":" \+ key;/, "work cards and rows must carry stable data-work-card-key");
  assert.match(src, /sameTabs \|\| activeTools/, "reconcileWorkDom must preserve tabs despite scroll-hint attrs and preserve focused tools");
  assert.ok(consoleJs.includes("function reconcileWorkDom("), "assembled console.js must include reconcileWorkDom");

  const sandbox = {
    lang: "ko",
    formatRoutineDuration: ms => ms + "ms",
    workRoutineSparkline: () => ({ok: 0, fail: 0, total: 0, dots: []}),
    workRowCreatedAt: r => r?.data?.created_at || "",
  };
  vm.runInNewContext(
    src.match(/function workVisualSignature[\s\S]*?\n  \}/)[0],
    sandbox
  );

  const route = {owner: "", tab: "", id: ""};
  const params = new URLSearchParams("");
  const tabCounts = {all: 2, cases: 2, routines: 0, runs: 1, alerts: {all: 0, cases: 0, routines: 0, runs: 0}};
  const rowA1 = {
    type: "case", id: "CASE-1", title: "Work A", seat: "UI/UX", status: "cell_running", archived: false,
    data: {case_id: "CASE-1", created_at: "2026-12-28T00:00:00Z", active_runs: [{run_id: "R1", latest_output: "chunk 1"}]}
  };
  const rowA2 = {
    type: "case", id: "CASE-1", title: "Work A", seat: "UI/UX", status: "cell_running", archived: false,
    data: {case_id: "CASE-1", created_at: "2026-12-28T00:00:00Z", active_runs: [{run_id: "R1", latest_output: "chunk 2 (stream update)"}]}
  };
  const rowA3 = {
    type: "case", id: "CASE-1", title: "Work A", seat: "UI/UX", status: "verified", archived: false,
    data: {case_id: "CASE-1", created_at: "2026-12-28T00:00:00Z", active_runs: []}
  };

  const sig1 = sandbox.workVisualSignature(route, params, [rowA1], [rowA1], {}, true, true, [], new Map(), tabCounts);
  const sig2 = sandbox.workVisualSignature(route, params, [rowA2], [rowA2], {}, true, true, [], new Map(), tabCounts);
  const sig3 = sandbox.workVisualSignature(route, params, [rowA3], [rowA3], {}, true, true, [], new Map(), tabCounts);

  assert.equal(sig1, sig2, "stream.output-only payload changes must not invalidate /work visual signature");
  assert.notEqual(sig2, sig3, "visible status change must invalidate /work visual signature");
});

test("CASE-NERV-1069: /work vs /work/runs role cues, compact top viz with display_name chips, row run shortcut, and 1-line failed run error preview", () => {
  const ko = JSON.parse(fs.readFileSync(path.join(__dirname, "../shell-ui/src/main/i18n/language.ko.json"), "utf8"));
  const en = JSON.parse(fs.readFileSync(path.join(__dirname, "../shell-ui/src/main/i18n/language.en.json"), "utf8"));
  for (const key of ["work.allRoleHint", "work.runsRoleHint", "work.runErrorLabel", "work.runsShort"]) {
    assert.ok(ko[key] && ko[key].trim(), `missing ko key ${key}`);
    assert.ok(en[key] && en[key].trim(), `missing en key ${key}`);
  }

  const makeEl = tag => ({
    tagName: String(tag).toUpperCase(),
    className: "",
    textContent: "",
    title: "",
    children: [],
    attrs: {},
    dataset: {},
    style: {},
    setAttribute(k, v) { this.attrs[k] = String(v); },
    getAttribute(k) { return this.attrs[k]; },
    append(...nodes) { this.children.push(...nodes); },
    insertBefore(node, ref) {
      const existing = this.children.indexOf(node);
      if (existing >= 0) this.children.splice(existing, 1);
      const i = this.children.indexOf(ref);
      if (i >= 0) this.children.splice(i, 0, node);
      else this.children.push(node);
    },
    add(opt) { this.children.push(opt); }
  });
  const findAll = (node, pred, out = []) => {
    if (!node || typeof node !== "object") return out;
    if (pred(node)) out.push(node);
    for (const c of node.children || []) findAll(c, pred, out);
    return out;
  };
  const src = fs.readFileSync(path.join(__dirname, "../shell-ui/src/main/webapp/js/16-work.js"), "utf8");
  const sandbox = {
    request: async () => ({}),
    URL, URLSearchParams,
    location: {origin: "https://console.example", search: ""},
    document: {createElement: makeEl, createElementNS: (_, tag) => makeEl(tag)},
    Option: function(text, value) { return {tagName: "OPTION", text, value}; },
    t: (k, fb) => ko[k] || fb,
    routineStatusMeta: s => ({label: s}),
    formatRoutineDuration: ms => ms + "ms",
    appPath: () => "/work",
    buildAppURL: p => p,
    go: () => {},
    zone: "secure", manager: true, lang: "ko"
  };
  vm.runInNewContext(src, sandbox);

  // 1. All work tab: role cue, compact top viz without duplicate ratio bar, display_name on owner chips, and per-row runs shortcut
  const allRows = [
    {type: "case", id: "CASE-10", title: "Fix login", seat: "seat_alpha", status: "cell_running", data: {created_at: "2026-12-28T01:00:00Z"}},
    {type: "routine", id: "RT-10", title: "Daily sweep", seat: "seat_beta", status: "active", data: {created_at: "2026-12-28T00:30:00Z"}}
  ];
  const displayNames = {seat_alpha: "알파 엔지니어", seat_beta: "베타 옵스"};
  const allRoot = makeEl("div");
  sandbox.renderWork(allRoot, {owner: "", tab: "", id: "", seatName: id => displayNames[id] || id}, new URLSearchParams(""), allRows, allRows, {}, true, true, [], new Map());
  const allCue = findAll(allRoot, n => (n.className || "").includes("work-role-cue"));
  assert.equal(allCue.length, 1);
  assert.equal(allCue[0].textContent, ko["work.allRoleHint"]);
  assert.equal(findAll(allRoot, n => (n.className || "").includes("work-viz-compact")).length, 1);
  assert.equal(findAll(allRoot, n => (n.className || "").includes("work-ratio-bar")).length, 1, "CASE-NERV-1529: status distribution renders segmented ratio bar");
  const ownerRowNames = findAll(allRoot, n => n.className === "work-owner-row-name").map(n => n.textContent);
  assert.deepEqual(ownerRowNames, ["알파 엔지니어", "베타 옵스"]);
  assert.equal(findAll(allRoot, n => (n.className || "").includes("work-row-runs-link")).length, 2);

  // 2. Runs tab: audit-log role cue, tone-accented run cards, and 1-line error preview on failed runs only
  const runRows = [
    {type: "run", id: "RUN-OK", title: "Build check", seat: "seat_alpha", status: "succeeded", data: {case_id: "CASE-10", duration_ms: 1200, summary: "All passed"}},
    {type: "run", id: "RUN-FAIL", title: "Deploy check", seat: "seat_beta", status: "failed", data: {case_id: "CASE-10", duration_ms: 3400, error: "exit status 1:\nconnection refused"}}
  ];
  const runsRoot = makeEl("div");
  sandbox.renderWork(runsRoot, {owner: "", tab: "runs", id: "", seatName: id => displayNames[id] || id}, new URLSearchParams(""), runRows, runRows, {}, true, true, [], new Map());
  const runsCue = findAll(runsRoot, n => (n.className || "").includes("work-role-cue"));
  assert.equal(runsCue.length, 1);
  assert.equal(runsCue[0].textContent, ko["work.runsRoleHint"]);
  const runCards = findAll(runsRoot, n => (n.className || "").includes("work-run-card"));
  assert.equal(runCards.length, 2);
  const errPreviews = findAll(runsRoot, n => (n.className || "").includes("work-run-error-preview"));
  assert.equal(errPreviews.length, 1, "only failed/errored run card should render error preview");
  assert.equal(errPreviews[0].title, "exit status 1: connection refused");
  const errText = findAll(errPreviews[0], n => n.className === "work-run-error-text")[0];
  assert.equal(errText.textContent, "exit status 1: connection refused");
});

test("CASE-NERV-1076: /work and /dashboard form controls use MD3 web components", () => {
  const uiDir = path.resolve(__dirname, "..");
  const workJs = fs.readFileSync(path.join(uiDir, "shell-ui/src/main/webapp/js/16-work.js"), "utf8");
  const dashJs = fs.readFileSync(path.join(uiDir, "shell-ui/src/main/webapp/js/16-dashboard.js"), "utf8");
  const workCss = fs.readFileSync(path.join(uiDir, "shell-ui/src/main/webapp/css/23-work.css"), "utf8");
  const dashCss = fs.readFileSync(path.join(uiDir, "shell-ui/src/main/webapp/css/23-dashboard.css"), "utf8");

  // /work MD3 controls
  assert.match(workJs, /add\(search,\s*"md-outlined-text-field"/);
  assert.match(workJs, /add\(filterGroup,\s*"md-outlined-select"/);
  assert.match(workJs, /add\(field,\s*"md-select-option"/);
  assert.match(workJs, /add\(label,\s*"md-checkbox"/);
  assert.match(workJs, /add\(search,\s*"md-filled-tonal-button"/);
  assert.match(workJs, /add\(summaryBar,\s*"md-outlined-button"/);
  assert.match(workJs, /add\(notice,\s*"md-outlined-button"/);
  assert.doesNotMatch(workJs, /workspaceId:\s*body\.workspace_id\s*\|\|\s*workspaceId\b/, "must reference workspaceID, not undefined workspaceId");

  // /dashboard MD3 controls
  assert.match(dashJs, /add\(top,\s*"md-outlined-button",\s*"dash-refresh-btn"/);
  assert.match(dashJs, /add\(bar,\s*"md-outlined-select",\s*"dash-filter-select"/);
  assert.match(dashJs, /add\(input,\s*"md-select-option"/);

  // CSS rules for MD3 controls
  assert.match(workCss, /\.work-search-field\s*\{/);
  assert.match(workCss, /\.work-filter-select\s*\{/);
  assert.match(dashCss, /\.dash-refresh-btn\s*\{/);
  assert.match(dashCss, /\.dash-filter-select\s*\{/);
});

test("CASE-408: explicit navigation cancels queued refresh and livePulse never aborts navInFlight or overwrites route error state", () => {
  const uiDir = path.resolve(__dirname, "..");
  const navJs = fs.readFileSync(path.join(uiDir, "shell-ui/src/main/webapp/js/05-core-routing-nav.js"), "utf8");
  assert.match(navJs, /if \(!opts\.livePulse\) cancelQueuedRefresh\(\);/);
  assert.match(navJs, /if \(opts\.livePulse && \$\("nerv-view"\)\?\.querySelector\?\.\("\.nerv-route-error"\)\)/);
  assert.match(navJs, /typeof navInFlight !== "undefined" && navInFlight/);
});

test("CASE-NERV-1092: .work-view-host spans full #nerv-view grid width and .work-tools aligns cleanly on desktop and mobile", () => {
  const uiDir = path.resolve(__dirname, "..");
  const workCss = fs.readFileSync(path.join(uiDir, "shell-ui/src/main/webapp/css/23-work.css"), "utf8");
  const bundleCss = readAllConsoleCss(path.resolve(__dirname, ".."));
  for (const sheet of [workCss, bundleCss]) {
    assert.match(sheet, /\.work-view-host\s*\{[^}]*grid-column:\s*1\s*\/\s*-1;[^}]*width:\s*100%;[^}]*min-width:\s*0;/s);
    assert.match(sheet, /\.work-tools:not\(\.work-all-tools\)\s+\.work-tools-filters\s*\{[^}]*grid-template-columns:\s*repeat\(2,\s*minmax\(0,\s*1fr\)\);/s);
  }
});

test("CASE-NERV-1448: unified all-work consolidates runs tab into by-work/timeline modes with batch summaries, on-demand expand, and KO/EN i18n", () => {
  const src = fs.readFileSync(path.join(__dirname, "../shell-ui/src/main/webapp/js/16-work.js"), "utf8");
  const ko = JSON.parse(fs.readFileSync(path.join(__dirname, "../shell-ui/src/main/i18n/language.ko.json"), "utf8"));
  const en = JSON.parse(fs.readFileSync(path.join(__dirname, "../shell-ui/src/main/i18n/language.en.json"), "utf8"));

  const requiredKeys = [
    "work.viewMode", "work.modeByWork", "work.modeTimeline",
    "work.filterScopeWork", "work.filterScopeRuns", "work.latestRun",
    "work.runCountLabel", "work.noRuns", "work.expandRuns", "work.collapseRuns",
    "work.runsLoading", "work.runsEmpty", "work.runsLoadFailed", "work.runsRetry",
    "work.runsLoadMore", "work.runsShownOfTotal", "work.runDetailLink", "work.openInTimeline"
  ];
  for (const k of requiredKeys) {
    assert.ok(ko[k] && ko[k].trim(), `missing KO key ${k}`);
    assert.ok(en[k] && en[k].trim(), `missing EN key ${k}`);
  }

  function makeEl(tag) {
    const el = {
      tagName: tag.toUpperCase(), className: "", textContent: "", value: "", hidden: false,
      children: [], dataset: {}, attrs: {}, style: {},
      classList: { add(...c) { this._c = new Set([...(this._c || []), ...c]); }, contains(c) { return Boolean(this._c?.has(c)); } },
      append(...nodes) { this.children.push(...nodes); },
      prepend(...nodes) { this.children.unshift(...nodes); },
      insertBefore(node, ref) {
        const idx = this.children.indexOf(ref);
        if (idx >= 0) this.children.splice(idx, 0, node);
        else this.children.push(node);
      },
      replaceChildren(...nodes) { this.children = [...nodes]; },
      setAttribute(k, v) { this.attrs[k] = String(v); if (k === "id") this.id = String(v); },
      getAttribute(k) { return this.attrs[k] ?? null; },
      removeAttribute(k) { delete this.attrs[k]; },
      addEventListener() {},
      focus() {}
    };
    return el;
  }
  function findAll(node, pred, out = []) {
    if (!node || typeof node !== "object") return out;
    if (pred(node)) out.push(node);
    for (const ch of node.children || []) findAll(ch, pred, out);
    return out;
  }
  const navigated = [];
  const sandbox = {
    request: async () => ({runs: [], total: 0, next_cursor: ""}),
    URL, URLSearchParams,
    location: {origin: "https://console.example", search: ""},
    document: {createElement: makeEl, createElementNS: (_, tag) => makeEl(tag)},
    Option: function(text, value) { return {tagName: "OPTION", text, value}; },
    t: (k, fb) => ko[k] || fb,
    routineStatusMeta: s => ({label: s}),
    formatRoutineDuration: ms => ms + "ms",
    appPath: () => "/work",
    buildAppURL: p => p,
    go: p => navigated.push(p),
    zone: "secure", manager: true, lang: "ko"
  };
  vm.runInNewContext(src, sandbox);

  const rows = [
    {type: "case", id: "CASE-0", title: "Zero runs", seat: "dev-a", status: "triage", run_count: 0, data: {case_id: "CASE-0", created_at: "2026-12-31T01:00:00Z"}},
    {type: "case", id: "CASE-2", title: "Retried case", seat: "dev-a", status: "verified", run_count: 2, last_run_id: "run-2", last_run_at: "2026-12-31T02:10:00Z", last_run_status: "completed", data: {case_id: "CASE-2", created_at: "2026-12-31T01:05:00Z"}}
  ];

  // 1) Default /work is by_work mode with 3 tabs, mode switch, filter scope badge, batch summaries, and expand buttons
  const byWorkRoot = makeEl("div");
  sandbox.renderWork(byWorkRoot, {owner: "", tab: "", id: "", scopeKey: "s1"}, new URLSearchParams(""), rows, rows, {}, true, true, [], new Map(), {all: 2, cases: 2, routines: 0, alerts: {}});
  const tabs = findAll(byWorkRoot, n => n.className === "work-tab-link");
  assert.deepEqual(tabs.map(a => a.dataset.workTab), ["all", "cases", "routines"]);
  assert.equal(tabs[0].getAttribute("aria-current"), "page");
  const modeBtns = findAll(byWorkRoot, n => n.className === "work-mode-btn");
  assert.equal(modeBtns.length, 2);
  assert.equal(modeBtns[0].dataset.workMode, "by_work");
  assert.equal(modeBtns[0].getAttribute("aria-pressed"), "true");
  assert.equal(modeBtns[1].dataset.workMode, "timeline");
  assert.equal(modeBtns[1].getAttribute("aria-pressed"), "false");
  const scopeBadge = findAll(byWorkRoot, n => n.className === "work-filter-scope-badge")[0];
  assert.equal(scopeBadge.dataset.filterScope, "work");
  const expandBtns = findAll(byWorkRoot, n => n.className === "work-expand-runs-btn");
  assert.equal(expandBtns.length, 2);
  assert.equal(expandBtns[0].getAttribute("aria-expanded"), "false");
  assert.ok(expandBtns[0].getAttribute("aria-controls"));
  const noRunsLabels = findAll(byWorkRoot, n => (n.className || "").includes("work-no-runs-label"));
  assert.equal(noRunsLabels.length, 1);
  const runCountPills = findAll(byWorkRoot, n => n.className === "work-run-count-pill");
  assert.equal(runCountPills.length, 1);
  assert.equal(runCountPills[0].textContent, "2회");

  // 2) Legacy /work/runs maps to timeline mode with All-work tab active and runs filter scope
  const timelineRoot = makeEl("div");
  const runRows = [{type: "run", id: "run-1", title: "Failed attempt", seat: "dev-a", status: "failed", data: {run_id: "run-1", case_id: "CASE-2", status: "failed", started_at: "2026-12-31T02:00:00Z"}}];
  sandbox.renderWork(timelineRoot, {owner: "", tab: "runs", id: "", scopeKey: "s1"}, new URLSearchParams("status=failed"), runRows, runRows, {}, true, true, [], new Map(), {all: 2, cases: 2, routines: 0, alerts: {}});
  const tlTabs = findAll(timelineRoot, n => n.className === "work-tab-link");
  assert.equal(tlTabs[0].getAttribute("aria-current"), "page");
  const tlModeBtns = findAll(timelineRoot, n => n.className === "work-mode-btn");
  assert.equal(tlModeBtns[1].getAttribute("aria-pressed"), "true");
  const tlScopeBadge = findAll(timelineRoot, n => n.className === "work-filter-scope-badge")[0];
  assert.equal(tlScopeBadge.dataset.filterScope, "runs");
});
