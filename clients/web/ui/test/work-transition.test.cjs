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
