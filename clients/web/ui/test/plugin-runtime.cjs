const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const path = require("node:path");

(async () => {
  const browser = await chromium.launch({channel: process.env.NERV_CHROME_CHANNEL});
  try {
    const page = await browser.newPage();
    page.setDefaultTimeout(8000);
    page.on("response", res => { if (!res.ok()) console.error(res.status(), new URL(res.url()).pathname); });
    await page.route(process.argv[2] + "/", route => route.fulfill({contentType:"text/html", body:"<main></main>"}));
    await page.goto(process.argv[2] + "/");
    await page.evaluate(() => {
      Object.assign(window, {
        BASE:"", appPath:()=>"/settings", zone:"secure", workspaceID:"one", token:"mgr", lang:"en",
        NervExtensionRegistry:{
          isSafeSameOriginPath:p=>p==="/plugins/ext-demo",
          registerPlugin:d=>d.route.render(document.querySelector("main")),
          unregisterPlugin:()=>{}
        },
        request:async (url, opts={})=>{
          const response = await fetch(url, {...opts, headers:{"X-Nerv-Token":token}});
          if (!response.ok) throw Object.assign(Error("denied"), {status: response.status});
          return response.json();
        }
      });
    });
    await page.addScriptTag({path:path.resolve(__dirname,"../shell-ui/src/main/webapp/js/01d-workspace-packages.js")});
    await page.evaluate(()=>workspacePackages.sync());
    const view = page.frameLocator("iframe").getByText("Workspace · First",{exact:true});
    await view.waitFor();
    const isolated = await view.evaluate(async () => {
      const accessible = {};
      try { accessible.dom = Boolean(parent.document); } catch {}
      try { accessible.token = Boolean(parent.token || document.cookie); } catch {}
      try { await fetch("/healthz"); accessible.network = true; } catch {}
      return accessible;
    });
    assert.deepEqual(isolated,{});
    await page.evaluate(async ()=>{
      const path="/api/package-management?zone=secure&workspace_id=one";
      const {revision}=await request(path);
      await request(path,{method:"POST",body:JSON.stringify({id:"ext-demo",action:"disable",expected_revision:revision})});
      await workspacePackages.sync();
    });
    assert.equal(await page.locator("iframe").count(),0);
    await page.addScriptTag({path:path.resolve(__dirname,"../shell-ui/src/main/webapp/js/20d-package-management.js")});
    await page.evaluate(async () => {
      window.t = key => key;
      const section = document.createElement("section");
      document.body.append(section);
      await NervPackageManagement.mount(section, workspaceID);
    });
    const card = page.locator('[data-package-id="ext-demo"]');
    const action = name => card.locator('[data-package-action="'+name+'"]');
    await action("update").click();
    const confirm = page.locator('[data-package-action="confirm"]');
    await page.locator('[data-permission-diff]').getByText("+ case.read",{exact:true}).waitFor();
    assert.equal(await confirm.evaluate(b=>b.disabled),true);
    await page.locator("[data-reapproval-checkbox]").check();
    assert.equal(await confirm.evaluate(b=>b.disabled),false);
    await confirm.click();
    await action("rollback").waitFor();
    await action("enable").waitFor();
    await action("rollback").click();
    await page.locator('[data-permission-diff]').getByText("- case.read",{exact:true}).waitFor();
    await confirm.click();
    await action("enable").waitFor();
    assert.equal(await action("rollback").count(),0);
    console.log("PASS management UI update, permission review, rollback and reapproval");
    console.log("PASS live WASI iframe, sandbox DOM/credentials/CSP, revoke and catalog refresh");
  } finally { await browser.close(); }
})().catch(e=>{ console.error(e);process.exitCode=1; });
