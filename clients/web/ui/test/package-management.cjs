// Driven by TestPackageManagement against an isolated host with a real ledger.
const {chromium} = require("playwright");
const fs = require("node:fs");
const path = require("node:path");
const assert = require("node:assert/strict");
const ui = path.join(__dirname, "..");
const source = fs.readFileSync(path.join(ui,"shell-ui/src/main/webapp/js/20d-package-management.js"),"utf8");
const labels = JSON.parse(fs.readFileSync(path.join(ui,"settings-ui/src/main/i18n/language.en.json")));
(async () => {
  const browser = await chromium.launch({channel:process.env.NERV_CHROME_CHANNEL});
  try {
    const page = await browser.newPage({viewport:{width:390,height:844}});
    page.setDefaultTimeout(5000);
    const errors = [];
    page.on("response",r=>{if (!r.ok()) console.log(r.status(),r.url());});
    page.on("pageerror",e=>console.log(e.message));
    page.on("pageerror", e => errors.push(e.message));
    await page.route("**/settings*", route => route.fulfill({
      contentType:"text/html",body:'<meta charset="utf-8"><main></main><script src="/qa.js"></script>'
    }));
    await page.route("**/qa.js", route => route.fulfill({contentType:"text/javascript",body:`
      const workspaceID = location.search.slice(1), zone = "secure";
      const t = key => (${JSON.stringify(labels)})[key];
      async function request(path, opts={}) {
        const res = await fetch(path,{...opts,headers:{...opts.headers,"X-Nerv-Token":"mgr"}});
        if (!res.ok) throw Object.assign(new Error(String(res.status)),{status:res.status});
        return res.json();
      }
      ${source}
      window.ready = NervPackageManagement.mount(document.querySelector("main"),workspaceID);
    `}));
    const visit = async ws => {
      await page.goto(process.argv[2]+"/settings?"+ws);
      await page.evaluate(() => window.ready);
    };
    const doc = page.locator('[data-package-id="document-approval"]');
    const click = text => page.getByText(text,{exact:true}).first().click();
    await visit("");
    await doc.getByText("Remove",{exact:true}).click();
    await page.getByText("First (one) · document-approval",{exact:true}).waitFor();
    await click("Cancel");
    await doc.getByText("Deny globally",{exact:true}).click();
    await doc.getByText("Allow",{exact:true}).waitFor();
    await visit("one");
    await doc.getByText(/Denied by node policy/).waitFor();
    assert.equal(await doc.locator("md-outlined-button").count(),0);
    assert.equal(await page.locator('[data-package-id="singleton"]').count(),0);
    await visit("");
    await doc.getByText("Allow",{exact:true}).click();
    await doc.getByText("Deny globally",{exact:true}).waitFor();
    await visit("one");
    await doc.getByText("Approve and enable",{exact:true}).click();
    await doc.getByText("Revoke access",{exact:true}).waitFor();
    await page.setViewportSize({width:1280,height:800});
    await doc.getByText("Revoke access",{exact:true}).click();
    await click("Confirm change");
    await doc.getByText("Approve and enable",{exact:true}).waitFor();
    await visit("");
    await doc.getByText("Remove",{exact:true}).click();
    await page.getByText("Confirm change",{exact:true}).waitFor();
    const endpoint = "**/api/package-management?*";
    await page.route(endpoint, route => route.fulfill({status:409}), {times:1});
    await click("Confirm change");
    await page.getByText(labels["packageAdmin.conflict"]).waitFor();
    assert.equal(await page.getByText("Confirm change",{exact:true}).count(),0);
    await doc.getByText("Remove",{exact:true}).waitFor();
    for (const status of [401,403,404]) {
      await page.route(endpoint, route => route.fulfill({status}), {times:1});
      await page.evaluate(() => NervPackageManagement.mount(document.querySelector("main"),""));
      assert.equal(await doc.count(),0);
      if (status === 404) assert.equal(await page.locator("main").innerText(),"");
      else await page.getByText(labels["packageAdmin.denied"]).waitFor();
    }
    assert.deepEqual(errors,[]);
    console.log("PASS scope, preview, cancel, global deny, enable, confirm revoke");
  } finally { await browser.close(); }
})().catch(err => {console.error(err); process.exitCode=1;});
