const assert = require("node:assert/strict");
const {chromium} = require("playwright");

(async () => {
  const browser = await chromium.launch({channel:process.env.NERV_CHROME_CHANNEL});
  try {
    const page = await browser.newPage({viewport:{width:1280,height:800}});
    page.setDefaultTimeout(12000);
    const errors = [];
    page.on("pageerror", e => errors.push(e.message));
    page.on("request", r => {
      if (/^\/(api\/)?packages\//.test(new URL(r.url()).pathname)) errors.push(r.url());
    });
    await page.goto(process.argv[2] + "/dashboard?ws=qa");
    await page.waitForFunction(() => !document.querySelector("#connect").disabled);
    const input = page.locator("#token input");
    await input.fill(process.env.NERV_WEB_TOKEN);
    await input.press("Enter");
    await page.locator("#workspace:not([hidden])").waitFor();
    await page.locator('#nerv-view .dash[data-panel-key="dashboard-shell"]').waitFor();
    assert.equal(await page.locator('[href*="/plugins/"]').count(), 0);
    assert.deepEqual(errors, []);
    console.log("PASS authenticated dashboard, no optional bundles");
  } finally { await browser.close(); }
})().catch(err => {console.error(err); process.exitCode = 1;});
