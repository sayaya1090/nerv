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
        ports:[],
        MessageChannel:class extends MessageChannel {
          constructor() {
            super();
            const port = this.port1;
            ports.push(port);
            const close = port.close.bind(port);
            port.close = () => { port.closed = true; close(); };
          }
        },
        request:async (url, opts={})=>{
          if (url.startsWith("/api/packages/ext-demo/read")) window.readSignal = opts.signal;
          const response = await fetch(url, {...opts, headers:{"X-Nerv-Token":token}});
          if (!response.ok) throw Object.assign(Error("denied"), {status: response.status});
          return response.json();
        }
      });
    });
    for (const file of ["01b-ui-extension-registry.js", "01d-workspace-packages.js"]) {
      await page.addScriptTag({path:path.resolve(__dirname,"../shell-ui/src/main/webapp/js", file)});
    }
    const mount = async language => page.evaluate(async language => {
      lang = language;
      await workspacePackages.sync();
      const reg = NervExtensionRegistry;
      const menu = reg.resolveMenus([]).find(m => m.path === "/plugins/ext-demo");
      if (!menu || reg.matchRoute(menu.path, []).pluginId !== menu.id) throw Error("missing menu or route");
      window.mountView = reg.getPlugin(menu.id).route.render;
      mountView(document.querySelector("main"));
    }, language);
    const checkDisposed = async count => {
      await page.waitForFunction(() => !document.querySelector("iframe"));
      assert.deepEqual(await page.evaluate(() => {
        const reg = NervExtensionRegistry;
        mountView(document.querySelector("main")); // retained renderer must be inert
        return {
          menu:reg.resolveMenus([]).some(m=>m.path==="/plugins/ext-demo"),
          route:reg.matchRoute("/plugins/ext-demo", []),
          frames:document.querySelectorAll("iframe").length,
          closed:ports.map(p=>p.closed && p.onmessage===null)
        };
      }), {menu:false, route:null, frames:0, closed:Array(count).fill(true)});
    };
    await mount("ko");
    await checkDisposed(1);
    // The next authenticated sync must restore the route without a revision bump.
    await mount("en");
    const view = page.frameLocator("iframe").getByText("Workspace · First",{exact:true});
    await view.waitFor();
    // A successful retry must restore deduplication and keep the active frame alive.
    assert.equal(await page.evaluate(async () => {
      const frame = document.querySelector("iframe");
      await workspacePackages.sync();
      return frame.isConnected && ports.length === 2 && !ports[1].closed;
    }), true);
    const isolated = await view.evaluate(async () => {
      const accessible = {};
      try { accessible.dom = Boolean(parent.document); } catch {}
      try { accessible.token = Boolean(parent.token || document.cookie); } catch {}
      try { await fetch("/healthz"); accessible.network = true; } catch {}
      return accessible;
    });
    assert.deepEqual(isolated,{});
    // Remount with a pending read to check both the old subscription and cancellation.
    await page.route("**/api/packages/ext-demo/read?*", route => {
      // Keep the request pending until the host aborts it.
    });
    await page.evaluate(()=>{
      window.readSignal = null;
      mountView(document.querySelector("main"));
    });
    await page.waitForFunction(()=>Boolean(window.readSignal));
    assert.equal(await page.evaluate(()=>ports[1].closed && !readSignal.aborted), true);
    await page.evaluate(async ()=>{
      const path="/api/package-management?zone=secure&workspace_id=one";
      const {revision}=await request(path);
      await request(path,{method:"POST",body:JSON.stringify({id:"ext-demo",action:"disable",expected_revision:revision})});
      await workspacePackages.sync();
    });
    assert.equal(await page.evaluate(()=>readSignal.aborted),true);
    await checkDisposed(3);
    console.log("PASS WASI, sandbox DOM/credentials/CSP, failed mount, remount, revoke, menu/route/frame removal, port cleanup and read abort");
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
  } finally { await browser.close(); }
})().catch(e=>{ console.error(e);process.exitCode=1; });
