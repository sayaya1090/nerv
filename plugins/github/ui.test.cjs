const {test} = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const fs = require("node:fs");
const path = require("node:path");

const {mount, messages, safeGitHubUrl} = vm.runInNewContext(
  fs.readFileSync(path.join(__dirname, "ui.js"), "utf8") + "\n;({mount, messages, safeGitHubUrl})"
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

const basePayload = {
  contract_version: "source_control_v1",
  service: "SourceControl@1",
  provider: "github",
  binding_state: "bound",
  operations: [
    {name: "repository.read", requires_host_approval: false},
    {name: "issue.read", requires_host_approval: false},
    {name: "pr.read", requires_host_approval: false},
    {name: "ci.read", requires_host_approval: false},
    {name: "issue.comment", requires_host_approval: true}
  ],
  repositories: [
    {
      full_name: "sayaya1090/nerv",
      url: "https://github.com/sayaya1090/nerv",
      default_branch: "main",
      auto_pr: true,
      branch_protection: true,
      back_merge_mode: "actions",
      open_prs: 3,
      open_issues: 12,
      ci_status: "passing"
    }
  ]
};

test("KO and EN message catalogs are symmetric and non-empty", () => {
  assert.deepEqual(Object.keys(messages.ko).sort(), Object.keys(messages.en).sort());
  for (const [k, v] of Object.entries(messages.ko)) assert.ok(v.trim(), `empty ko.${k}`);
  for (const [k, v] of Object.entries(messages.en)) assert.ok(v.trim(), `empty en.${k}`);
});

test("renders bound SourceControl@1 GitHub settings without secret inputs", async () => {
  const root = new Element("section");
  await mount(root, {
    onCleanup() {},
    t: key => messages.en[key],
    read: async () => basePayload
  });
  const text = root.text();
  assert.match(text, /SourceControl@1/);
  assert.match(text, /sayaya1090\/nerv/);
  assert.match(text, /issue\.comment/);
  assert.match(text, /Host approval required/);
  assert.match(text, /Secrets, token management, write approvals/);
  assert.equal(root.findAll(el => el.tagName === "INPUT" || el.tagName === "FORM").length, 0);
  const links = root.findAll(el => el.tagName === "A");
  assert.equal(links.length, 1);
  assert.equal(links[0].href, "https://github.com/sayaya1090/nerv");
  assert.equal(links[0].rel, "noopener noreferrer");
});

test("rejects unsafe URLs and escapes XSS text safely", async () => {
  assert.equal(safeGitHubUrl("javascript:alert(1)"), "");
  assert.equal(safeGitHubUrl("https://evil.example/sayaya1090/nerv"), "");
  assert.equal(safeGitHubUrl("https://github.com/sayaya1090/nerv"), "https://github.com/sayaya1090/nerv");

  const root = new Element("section");
  await mount(root, {
    onCleanup() {},
    t: key => messages.ko[key],
    read: async () => ({
      ...basePayload,
      repositories: [{
        full_name: "<img src=x onerror=alert(1)>",
        url: "javascript:alert(1)",
        default_branch: "main"
      }]
    })
  });
  assert.equal(root.findAll(el => el.tagName === "A").length, 0);
  assert.match(root.text(), /<img src=x onerror=alert\(1\)>/);
});

test("renders degraded binding states, empty repos, malformed payloads, and 403 denials distinctly", async () => {
  for (const state of ["missing", "ambiguous", "cycle", "unsupported", "denied"]) {
    const root = new Element("section");
    await mount(root, {
      onCleanup() {},
      t: key => messages.en[key],
      read: async () => ({
        ...basePayload,
        binding_state: state,
        reason: "policy_check_" + state,
        impact: "pr_sync_paused",
        alternatives: ["ext-gitlab-sc"],
        repositories: []
      })
    });
    const text = root.text();
    assert.match(text, new RegExp("policy_check_" + state));
    assert.match(text, /ext-gitlab-sc/);
    assert.match(text, /No GitHub repositories/);
  }

  for (const bad of [{}, {contract_version: "wrong"}, null]) {
    const root = new Element("section");
    await mount(root, {
      onCleanup() {},
      t: key => messages.en[key],
      read: async () => { if (!bad) throw Error("403"); return bad; }
    });
    assert.ok(root.text().includes(messages.en.failure));
  }
});

test("configured repositories distinguish missing policy, disabled policy and zero counts", async () => {
  for (const lang of ["ko", "en"]) {
    const msg = messages[lang];
    for (const mode of [undefined, null, "", "disabled"]) {
      const root = new Element("section");
      const repo = {full_name:"owner/repo"};
      if (mode !== undefined) repo.back_merge_mode = mode;
      if (mode === "disabled") Object.assign(repo, {open_prs:0, open_issues:0});
      await mount(root, {
        onCleanup() {},
        t:key=>msg[key],
        read:async ()=>({...basePayload, binding_state:"missing", operations:[], repositories:[repo]})
      });
      const text = root.text();
      for (const value of [msg.repositories, msg.stateMissing, msg.unbound, "owner/repo"]) {
        assert.ok(text.includes(value), value);
      }
      assert.ok(!text.includes(msg.ciStatus));
      const values = root.findAll(el=>el.tagName==="B").map(el=>el.text());
      assert.deepEqual(values, mode === "disabled"
        ? [msg.unknown,msg.unknown,msg.unknown,msg.disabled,"0","0"]
        : Array(4).fill(msg.unknown));
    }
  }
});

test("revocation cleanup discards late responses and clears DOM", async () => {
  const root = new Element("section");
  let stop;
  let resolveRead;
  const loading = mount(root, {
    onCleanup: fn => { stop = fn; },
    t: key => messages.en[key],
    read: () => new Promise(r => { resolveRead = r; })
  });
  stop();
  resolveRead(basePayload);
  await loading;
  assert.equal(root.children.length, 0);
});
