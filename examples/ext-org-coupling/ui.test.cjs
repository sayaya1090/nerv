const {test} = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const fs = require("node:fs");
const {mount, messages} = vm.runInNewContext(fs.readFileSync("ui.js", "utf8") + "\n;({mount,messages})");

class Element {
  children = [];
  ownerDocument = {createElement: () => new Element()};
  append(el) { this.children.push(el); }
  replaceChildren() { this.children = []; }
  setAttribute() {}
  text() { return [this.textContent, ...this.children.map(el => el.text())].join(" "); }
}
const empty = {aggregation_version:"org_coupling_v1", confirmed_case_samples:0, domains:[], coupling_pairs:[]};
const hooks = {onCleanup() {}, t:key => messages.en[key]};
test("missing metrics never render as zero", async () => {
  const root = new Element();
  await mount(root, {...hooks, read:async () => ({...empty, confirmed_case_samples:2, coupling_pairs:[
    {from_domain:"a",to_domain:"b",from_to_ratio:0.625,to_from_ratio:null,co_change_count:1}]})});
  assert.match(root.text(), /a → b 62.5%/);
  assert.match(root.text(), /b → a Unavailable/);
});
test("empty, independent domains, malformed response and denial", async () => {
  for (const [data, key] of [[empty,"empty"],[{...empty,confirmed_case_samples:1},"separate"],[{},"failure"],[null,"failure"]]) {
    const root = new Element();
    await mount(root, {...hooks, read:async () => { if (!data) throw Error("403"); return data; }});
    assert.ok(root.text().includes(messages.en[key]));
  }
});
test("revocation discards a late response", async () => {
  const root = new Element();
  let stop;
  const loading = mount(root, {...hooks,onCleanup:fn=>stop=fn, read:async () => empty});
  stop();
  await loading;
  assert.equal(root.children.length, 0);
});
