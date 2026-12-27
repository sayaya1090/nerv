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
