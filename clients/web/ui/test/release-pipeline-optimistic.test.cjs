"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const consolePath = path.resolve(__dirname, "../shell-ui/src/main/webapp/console.js");
const src = fs.readFileSync(consolePath, "utf8");

function extractFunction(name) {
  const sig = `  function ${name}(`;
  const start = src.indexOf(sig);
  assert(start > 0, `function ${name} not found in console.js`);
  let depth = 0;
  let inBrace = false;
  for (let i = start; i < src.length; i++) {
    const ch = src[i];
    if (ch === "{") {
      depth++;
      inBrace = true;
    } else if (ch === "}") {
      depth--;
      if (inBrace && depth === 0) {
        return src.slice(start, i + 1);
      }
    }
  }
  throw new Error(`unterminated function ${name}`);
}

function extractConstBlock(name) {
  const sig = `  const ${name} = `;
  const start = src.indexOf(sig);
  assert(start > 0, `const ${name} not found in console.js`);
  const end = src.indexOf("  });", start);
  assert(end > start, `unterminated const ${name}`);
  return src.slice(start, end + 5);
}

const applyOptimisticMilestonePatch = new Function(
  `${extractConstBlock("NERV_ENUMS")}\n${extractFunction("applyOptimisticMilestonePatch")}\nreturn applyOptimisticMilestonePatch;`
)();

function makeReleaseRow() {
  return {
    release: {
      release_id: "REL-1",
      project_id: "nerv-staging",
      state: "planning",
      test_schedule: [
        {
          milestone_id: "ms-manual",
          stage_id: "nerv-staging",
          status: "pending",
          checklist: [
            { id: "chk-1", label: "Check A", checked: false },
            { id: "chk-2", label: "Check B", checked: false }
          ]
        },
        {
          milestone_id: "ms-ci",
          stage_id: "nerv-staging",
          workflow: "ci.yml",
          status: "pending",
          checklist: [
            { id: "chk-1", label: "CI note", checked: false }
          ]
        },
        {
          milestone_id: "ms-prod",
          stage_id: "nerv-prod",
          status: "pending"
        }
      ]
    },
    readiness: {
      ready: false,
      milestones_passed: 0,
      milestones_total: 3
    },
    stage_readiness: {
      "nerv-staging": { ready: false, milestones_passed: 0, milestones_total: 2 },
      "nerv-prod": { ready: false, milestones_passed: 0, milestones_total: 1 }
    }
  };
}

test("saveMilestoneChecklist optimistic patch updates checklist, auto-advances pending manual milestone to running, and moves planning release to testing", () => {
  const row = makeReleaseRow();
  const changed = applyOptimisticMilestonePatch(row, "ms-manual", {
    checklist: [
      { id: "chk-1", label: "Check A", checked: true },
      { id: "chk-2", label: "Check B", checked: false }
    ]
  });
  assert.equal(changed, true);
  assert.equal(row.release.test_schedule[0].checklist[0].checked, true);
  assert.equal(row.release.test_schedule[0].status, "running");
  assert.equal(row.release.state, "testing");
  assert.equal(row.stage_readiness["nerv-staging"].milestones_passed, 0);
  assert.equal(row.stage_readiness["nerv-staging"].milestones_total, 2);

  // CI workflow milestone checklist update must NOT auto-advance workflow status.
  const ciChanged = applyOptimisticMilestonePatch(row, "ms-ci", {
    checklist: [{ id: "chk-1", label: "CI note", checked: true }]
  });
  assert.equal(ciChanged, true);
  assert.equal(row.release.test_schedule[1].status, "pending");
});

test("status optimistic patch immediately updates stage_readiness and overall readiness milestone counts", () => {
  const row = makeReleaseRow();
  assert.equal(applyOptimisticMilestonePatch(row, "ms-manual", { status: "passed" }), true);
  assert.equal(row.stage_readiness["nerv-staging"].milestones_passed, 1);
  assert.equal(row.stage_readiness["nerv-staging"].milestones_total, 2);
  assert.equal(row.readiness.milestones_passed, 1);
  assert.equal(row.readiness.milestones_total, 3);

  assert.equal(applyOptimisticMilestonePatch(row, "ms-ci", { status: "passed" }), true);
  assert.equal(row.stage_readiness["nerv-staging"].milestones_passed, 2);
  assert.equal(row.readiness.milestones_passed, 2);

  // Reverting to failed clears ready flag and decrements passed counts immediately.
  row.stage_readiness["nerv-staging"].ready = true;
  row.readiness.ready = true;
  assert.equal(applyOptimisticMilestonePatch(row, "ms-manual", { status: "failed" }), true);
  assert.equal(row.stage_readiness["nerv-staging"].milestones_passed, 1);
  assert.equal(row.stage_readiness["nerv-staging"].ready, false);
  assert.equal(row.readiness.milestones_passed, 1);
  assert.equal(row.readiness.ready, false);
});
