const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

test("dock signals rollover even if two live windows are identical", () => {
  const src = fs.readFileSync(path.join(__dirname,"../shell-ui/src/main/webapp/js/30-agent-dock-core.js"),"utf8");
  const update = new Function("parseLiveRunStream", "replaceDockMessage",
    src.slice(src.indexOf("function updateLiveDockMessage("),src.indexOf("function processDockLiveTails(")) +
    "\nreturn updateLiveDockMessage;");
  const sizes = [];
  const run = {latest_output:"a".repeat(65536)};
  const msg = {};
  const render = update(text => ({text}), (_,m) => sizes.push(m.archiveBytes));
  render("a",msg,run);
  render("a",msg,{...run,archive_bytes:131072});
  render("a",msg,{...run,archive_bytes:131072});
  render("a",msg,{...run,archive_bytes:-1});
  assert.deepEqual(sizes,[undefined,131072,-1]);
  assert.equal(msg.liveOutput,run.latest_output);
});
