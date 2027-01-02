// Exercise the generated artifact against the real external package loader.
const { chromium } = require("playwright");
const fs = require("node:fs");
const assert = require("node:assert/strict");
const path = require("node:path");

(async () => {
  const html = fs.readFileSync(process.argv[2], "utf8");
  const browser = await chromium.launch({channel: process.env.NERV_CHROME_CHANNEL});
  try {
    const page = await browser.newPage();
    page.setDefaultTimeout(5000);
    await page.route("**/*", route => route.fulfill({
      contentType:"text/html",
      body:route.request().url().includes("/frame.html") ? html : "<main></main>"
    }));
    await page.goto("https://sdk.invalid/");
    await page.evaluate(() => {
      const prefix = "/api/packages/ext-demo/";
      Object.assign(window, {
        BASE:"", zone:"secure", workspaceID:"qa", token:"", lang:"ko", rev:"r1", registerCount:0,
        NervExtensionRegistry:{
          isSafeSameOriginPath:p=>p==="/plugins/ext-demo",
          registerPlugin:d=>{window.registerCount++;d.route.render(document.querySelector("main"));},
          unregisterPlugin:()=>{}
        },
        request:async path=>{
          if (path.startsWith("/api/capabilities?")) return {
            contract_version:1, zone, workspace_id:workspaceID, revision:window.rev,
            features:[{id:"ext-demo",kind:"external",effective_state:"enabled",
              ui_extension_ids:["ext-demo-ui"],package:{route:"/plugins/ext-demo",
                frame_path:prefix+"frame.html",api_path:prefix+"read"}}]
          };
          if (path===prefix+"read?zone=secure&workspace_id=qa&v="+encodeURIComponent(window.rev)) {
            if (window.denial) {
              window.lastDenied = window.denial;
              throw Object.assign(Error("revoked"), {status:window.denial});
            }
            return {name:"Demo"};
          }
          throw Error("unexpected path: "+path);
        }
      });
    });
    await page.addScriptTag({path:path.resolve(__dirname,"../shell-ui/src/main/webapp/js/01d-workspace-packages.js")});
    for (const [lang, title] of [["ko","워크스페이스"],["en","Workspace"]]) {
      await page.evaluate(async locale=>{window.lang=locale;await workspacePackages.sync();},lang);
      await page.frameLocator("iframe").getByText(title+" · Demo",{exact:true}).waitFor();
      assert.equal(await page.locator("iframe").getAttribute("sandbox"),"allow-scripts");
    }
    for (const status of [401,403,404]) {
      await page.evaluate(async code=>{window.rev="r-"+code;window.denial=code;await workspacePackages.sync();},status);
      await page.waitForFunction(code=>window.lastDenied===code,status);
      await page.locator("iframe").waitFor({state:"detached"});
      // #1433 security invariant: repeated sync AND locale switch under the same denied revision must NOT re-register or remount.
      const beforeSameRev = await page.evaluate(() => window.registerCount);
      await page.evaluate(async ()=>{window.denial=0;await workspacePackages.sync();});
      assert.equal(await page.locator("iframe").count(),0,`status ${status}: same-revision sync must not remount denied iframe`);
      assert.equal(await page.evaluate(() => window.registerCount),beforeSameRev,`status ${status}: same-revision sync must not re-register denied plugin`);
      for (const nextLang of ["ko","en"]) {
        await page.evaluate(async locale=>{window.lang=locale;await workspacePackages.sync();},nextLang);
        assert.equal(await page.locator("iframe").count(),0,`status ${status}: locale=${nextLang} under same denied revision must not remount`);
        assert.equal(await page.evaluate(() => window.registerCount),beforeSameRev,`status ${status}: locale=${nextLang} under same denied revision must not re-register`);
      }
    }
    // 503 transient failure must still recover on retry without requiring a revision bump.
    await page.evaluate(async ()=>{window.rev="r-503";window.denial=503;await workspacePackages.sync();});
    await page.waitForFunction(()=>window.lastDenied===503);
    await page.locator("iframe").waitFor({state:"detached"});
    await page.evaluate(async ()=>{window.denial=0;await workspacePackages.sync();});
    await page.frameLocator("iframe").getByText("Workspace · Demo",{exact:true}).waitFor();

    await page.evaluate(async ()=>{window.rev="r-reauth";window.denial=0;await workspacePackages.sync();});
    await page.frameLocator("iframe").getByText("Workspace · Demo",{exact:true}).waitFor();
    console.log("PASS 401/403/404 iframe removal, same-revision (+locale) no-remount guard, 503 recovery, and new-revision reauthorization");
    await page.evaluate(async ()=>{window.zone="open";await workspacePackages.sync();});
    assert.equal(await page.locator("iframe").count(),0);
    console.log("PASS real shell loader, generated sandbox frame, read, ko/en, open cleanup");
  } finally {
    await browser.close();
  }
})().catch(e=>{console.error(e);process.exitCode=1;});
