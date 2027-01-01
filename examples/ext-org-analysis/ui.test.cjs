const {test} = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const fs = require("node:fs");
const path = require("node:path");

const {mount, messages} = vm.runInNewContext(
  fs.readFileSync(path.join(__dirname, "ui.js"), "utf8") + "\n;({mount, messages})"
);

class Element {
  constructor(tag = "div") {
    this.tagName = tag.toUpperCase();
    this.children = [];
    this.attrs = {};
    this.dataset = {};
    this.textContent = "";
    this.hidden = false;
    this.ownerDocument = {createElement: t => new Element(t)};
  }
  append(...els) { this.children.push(...els); }
  replaceChildren(...els) { this.children = [...els]; }
  setAttribute(k, v) { this.attrs[k] = String(v); }
  text() { return [this.textContent, ...this.children.map(el => el.text())].join(" "); }
  findAll(pred, out = []) {
    if (pred(this)) out.push(this);
    for (const ch of this.children) ch.findAll(pred, out);
    return out;
  }
}

test("KO and EN catalogs are symmetric and non-empty", () => {
  assert.deepEqual(Object.keys(messages.ko).sort(), Object.keys(messages.en).sort());
  for (const [k, v] of Object.entries(messages.ko)) assert.ok(v.trim(), `empty ko.${k}`);
  for (const [k, v] of Object.entries(messages.en)) assert.ok(v.trim(), `empty en.${k}`);
});

test("renders impact analysis with before/after comparison, delta, verdict, and recommendation", async () => {
  const root = new Element("section");
  await mount(root, {
    onCleanup() {},
    t: key => messages.en[key],
    read: async () => ({
      v: 1,
      kind: "impact",
      impact: {
        before: {completed_cases: 5},
        after: {completed_cases: 6},
        verdict: "improved",
        recommendation: "keep"
      }
    })
  });
  const text = root.text();
  assert.match(text, /Improved/);
  assert.match(text, /Keep/);
  assert.match(text, /Completed cases/);
  assert.match(text, /\+1/);
});

test("renders diagnosis with keep_current and empty alternatives distinctly", async () => {
  const root = new Element("section");
  await mount(root, {
    onCleanup() {},
    t: key => messages.ko[key],
    read: async () => ({
      v: 1,
      kind: "diagnosis",
      diagnosis: {
        recommended_action: "keep_current",
        alternatives: []
      }
    })
  });
  const text = root.text();
  assert.match(text, /현행 유지/);
  assert.match(text, /제시된 추가 대안이 없습니다/);
});

test("missing metrics never render as zero", async () => {
  const root = new Element("section");
  await mount(root, {
    onCleanup() {},
    t: key => messages.en[key],
    read: async () => ({
      v: 1,
      kind: "impact",
      impact: {
        before: {completed_cases: 5, rework_rate: null},
        after: {completed_cases: null, rework_rate: 0.25},
        verdict: "neutral",
        recommendation: "monitor"
      }
    })
  });
  const text = root.text();
  assert.match(text, /Unavailable/);
  assert.match(text, /25%/);
  assert.doesNotMatch(text, /\b0%\b/);
});

test("distinguishes empty, insufficient samples, malformed payloads, and 403 errors", async () => {
  const emptyImpact = {v: 1, kind: "impact", impact: {before: {completed_cases: 0}, after: {completed_cases: 0}}};
  const emptyDiag = {v: 1, kind: "diagnosis", diagnosis: {recommended_action: "", alternatives: []}};
  for (const payload of [emptyImpact, emptyDiag]) {
    const root = new Element("section");
    await mount(root, {onCleanup() {}, t: key => messages.en[key], read: async () => payload});
    assert.ok(root.text().includes(messages.en.empty));
  }

  const insuffRoot = new Element("section");
  await mount(insuffRoot, {
    onCleanup() {},
    t: key => messages.en[key],
    read: async () => ({
      v: 1,
      kind: "impact",
      impact: {before: {completed_cases: 1}, after: {completed_cases: 1}, verdict: "insufficient_data", recommendation: "monitor"}
    })
  });
  assert.ok(insuffRoot.text().includes(messages.en.insufficient));

  for (const bad of [{}, {v: 2, kind: "impact", impact: {}}, {v: 1, kind: "unknown"}, null]) {
    const root = new Element("section");
    await mount(root, {
      onCleanup() {},
      t: key => messages.en[key],
      read: async () => { if (!bad) throw Error("403"); return bad; }
    });
    assert.ok(root.text().includes(messages.en.failure));
  }
});

test("revocation cleanup discards late delayed response and clears DOM", async () => {
  const root = new Element("section");
  let stop;
  let resolveRead;
  const loading = mount(root, {
    onCleanup: fn => { stop = fn; },
    t: key => messages.en[key],
    read: () => new Promise(r => { resolveRead = r; })
  });
  stop();
  resolveRead({v: 1, kind: "diagnosis", diagnosis: {recommended_action: "keep_current", alternatives: []}});
  await loading;
  assert.equal(root.children.length, 0);
});

test("explicit sample warnings and unknown counts are distinct from empty or invalid results", async () => {
  for (const [kind, value, expected] of [
    ["impact", {before: {completed_cases: null}, after: {completed_cases: null}}, "missing"],
    ["impact", {before: {completed_cases: 0}, after: {completed_cases: null}}, "missing"],
    ["impact", {verdict: "insufficient_data"}, "insufficient"],
    ["impact", {before: {completed_cases: 0}, after: {completed_cases: 0}, insufficient_samples: true}, "insufficient"],
    ["diagnosis", {insufficient_samples: true, alternatives: []}, "insufficient"],
    ["impact", [], "failure"],
    ["impact", {before: []}, "failure"],
    ["diagnosis", [], "failure"],
    ["diagnosis", {alternatives: {}}, "failure"]
  ]) {
    const root = new Element("section");
    await mount(root, {onCleanup() {}, t: key => messages.en[key],
      read: async () => ({v: 1, kind, [kind]: value})});
    assert.ok(root.text().includes(messages.en[expected]), JSON.stringify(value));
    assert.ok(!root.text().includes(messages.en.empty));
  }
});

test("v1 confounders and diagnosis options render without guessing from verdicts", async () => {
  for (const lang of ["ko", "en"]) {
    const strings = messages[lang];
    const render = async payload => {
      const root = new Element("section");
      await mount(root, {onCleanup() {}, t: key => strings[key], read: async () => ({v: 1, ...payload})});
      return root.text();
    };
    for (const verdict of ["inconclusive", "degraded"]) {
      const impact = {verdict, recommendation: "review_keep_or_reassign"};
      assert.ok(!(await render({kind: "impact", impact})).includes(strings.insufficient));
      impact.confounders = [{kind: "low_sample_size", severity: "warn", summary: "Small cohort"}];
      assert.ok((await render({kind: "impact", impact})).includes(strings.insufficient));
    }
    const alternatives = ["keep_current", "multi_session", "provision_seat"].map((option, i) =>
      ({option, summary: "Choice " + i}));
    const text = await render({kind: "diagnosis", diagnosis: {recommended_action: "keep", alternatives}});
    for (const [i, label] of [strings.actKeepCurrent, strings.actMulti, strings.actProvision].entries()) {
      assert.ok(text.includes(label + " — Choice " + i));
    }
  }
});

test("CASE-NERV-1559: distinguishes standalone analysis from coupled analysis+coupling capabilities", async () => {
  const standaloneImpact = new Element("section");
  await mount(standaloneImpact, {
    onCleanup() {},
    t: key => messages.en[key],
    capabilities: ["workspace.read", "org.analysis.read"],
    read: async () => ({
      v: 1,
      kind: "impact",
      impact: {before: {completed_cases: 4}, after: {completed_cases: 5}, verdict: "improved", recommendation: "keep"}
    })
  });
  assert.ok(standaloneImpact.text().includes(messages.en.modeStandalone));
  assert.ok(standaloneImpact.text().includes(messages.en.verdictImproved));

  const standaloneDiag = new Element("section");
  await mount(standaloneDiag, {
    onCleanup() {},
    t: key => messages.en[key],
    capabilities: ["workspace.read", "org.analysis.read"],
    read: async () => ({
      v: 1,
      kind: "diagnosis",
      diagnosis: {recommended_action: "keep_current", alternatives: []}
    })
  });
  assert.ok(standaloneDiag.text().includes(messages.en.failure));
  assert.ok(!standaloneDiag.text().includes(messages.en.actKeepCurrent));

  const coupledDiag = new Element("section");
  await mount(coupledDiag, {
    onCleanup() {},
    t: key => messages.ko[key],
    capabilities: ["workspace.read", "org.analysis.read", "org.coupling.read"],
    read: async () => ({
      v: 1,
      kind: "diagnosis",
      diagnosis: {recommended_action: "keep_current", alternatives: [{option: "multi_session", summary: "Parallel"}]}
    })
  });
  assert.ok(coupledDiag.text().includes(messages.ko.modeCoupled));
  assert.ok(coupledDiag.text().includes(messages.ko.actKeepCurrent));
});
