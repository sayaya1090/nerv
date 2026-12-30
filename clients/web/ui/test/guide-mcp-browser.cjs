// The Go integration test supplies resolved commands. Return only browser acknowledgements.
const {chromium} = require("playwright");
const assert = require("node:assert/strict");
const {open,ask,guide} = require("./guide-browser.cjs");
const actions = require("../../../../docs/guide-actions.json");
const [, locale, encoded] = process.argv.slice(2);

async function run() {
  const commands = JSON.parse(encoded);
  const release = {
    release_id:"REL-2026.12.30-v0.10.108", version:"v0.10.108", state:"released",
    back_merge_milestone:{status:"merged"}
  };
  const browser = await chromium.launch(process.env.CHROME_PATH ? {executablePath:process.env.CHROME_PATH} : {});
  try {
    const page = await open(browser,"UI/UX",locale === "en",false,release);
    await ask(page);
    await page.evaluate(()=>{ window.writes.length=0; });
    if (locale === "en") {
      await page.evaluate(()=>{
        const l=document.querySelector(".lang-select");
        l.value="en";
        l.dispatchEvent(new Event("change"));
      });
      await page.waitForFunction(()=>document.documentElement.lang==="en");
    }
    const replies = [];
    for (const cmd of commands) {
      const ack = await guide(page,cmd);
      assert.equal(ack.command_id,cmd.command_id);
      assert.equal(ack.status,"success",JSON.stringify(ack));
      const scope = cmd.target_id ? '[data-guide-release="'+release.release_id+'"] ' : "";
      const heading = page.locator(scope + cmd.selector);
      assert.equal(await heading.count(),1);
      assert.ok(await heading.isVisible());
      assert.ok((await heading.innerText()).includes(actions[cmd.action_id][locale]));
      replies.push(ack);
    }
    assert.deepEqual(await page.evaluate(()=>window.writes.filter(path=>/releases|package-management|decisions/.test(path))),[]);
    process.stdout.write(JSON.stringify(replies));
  } finally { await browser.close(); }
}
run().catch(err=>{console.error(err);process.exitCode=1});
