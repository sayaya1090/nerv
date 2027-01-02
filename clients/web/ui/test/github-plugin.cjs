// Run against the signed release served by TestGitHubPluginLifecycle.
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const path = require("node:path");
const fs = require("node:fs");
const [origin, language, size] = process.argv.slice(2);
const width = Number(size);
assert.ok([390,1440].includes(width));
const shell = path.resolve(__dirname, "../shell-ui/src/main");
const asset = file => fs.readFileSync(path.join(shell, "webapp", file), "utf8");
const messages = require(path.join(shell, "i18n", "language." + language + ".json"));

(async () => {
  const browser = await chromium.launch({channel: process.env.NERV_CHROME_CHANNEL});
  try {
    const page = await browser.newPage({viewport: {width, height: width === 390 ? 844 : 900}});
    page.setDefaultTimeout(10000);
    const errors = [];
    page.on("pageerror", error => errors.push(error.message));
    const html = asset("index.html").replace(/<script\b[^>]*>[\s\S]*?<\/script>/gi, "");
    await page.route(origin + "/", route => route.fulfill({contentType:"text/html", body:html}));
    await page.route(origin + "/console.css", route => route.fulfill({contentType:"text/css",body:asset("console.css")}));
    await page.goto(origin + "/");
    await page.addScriptTag({path:path.join(shell,"webapp/vendor/sayaya-ui.js")});
    const api = asset("js/00-core-api-cache.js");
    const toast = api.slice(api.indexOf("  function showToast("),api.indexOf("  function nervIcon("));
    assert.match(toast,/function showToast/);
    await page.addScriptTag({content:toast});
    await page.evaluate(({language, messages}) => {
      document.documentElement.lang = language;
      document.querySelector("#login").hidden = true;
      document.querySelector("#workspace").hidden = false;
      document.querySelector("#agent-dock").hidden = false;
      // Match the shell's closed drawer, including its mobile floating button.
      document.querySelector("#agent-dock").classList.add("collapsed");
      document.body.classList.add("dock-collapsed");
      document.querySelector("#heading").textContent = "Plugins";
      const show = window.showToast;
      Object.assign(window, {
        BASE:"", appPath:()=>"/plugins/ext-github", zone:"secure", workspaceID:"one", token:"mgr",
        lang:language, t:(key,fallback)=>messages[key] || fallback, notices:[],
        showToast:(text,options)=>{ notices.push(text); return show(text,options); },
        mount:()=>mountView(document.querySelector("#nerv-view")),
        request:async (url, opts={}) => {
          if (window.delayRead && url.startsWith("/api/packages/ext-github/read?")) {
            window.delayRead = false;
            return new Promise((_,reject)=>{
              window.deny = () => reject(Object.assign(Error("late"), {status:403}));
            });
          }
          const response = await fetch(url, {...opts, headers:{"X-Nerv-Token":token}});
          if (!response.ok) throw Object.assign(Error("denied"), {status:response.status});
          const data = await response.json();
          // Each simulated grant starts a new catalog revision. Real revocation
          // below uses the unmodified server revision.
          if (window.testRevision && url.startsWith("/api/capabilities?")) {
            return {...data, revision: window.testRevision};
          }
          return data;
        }
      });
    }, {language, messages});
    for (const file of ["01b-ui-extension-registry.js", "01d-workspace-packages.js"]) {
      await page.addScriptTag({path:path.join(shell,"webapp/js",file)});
    }
    await page.evaluate(async () => {
      window.syncView = async () => {
        // Start a new mount. An unchanged catalog must not resurrect a denied frame.
        workspacePackages.clear();
        await workspacePackages.sync();
        const reg = NervExtensionRegistry;
        const menu = reg.resolveMenus([]).find(m => m.path === "/plugins/ext-github");
        window.mountView = reg.getPlugin(menu.id).route.render;
      };
      await syncView();
      mount();
    });
    const view = page.frameLocator("iframe");
    await view.getByText("owner/repo", {exact:true}).waitFor();
    assert.deepEqual(await view.locator("article .kv b").allTextContents(),
      Array(4).fill(language === "ko" ? "미확인" : "Unknown"));
    // Simulate a response queued despite abort. It cannot retire a replacement
    // mount or announce an error in a different workspace.
    for (const stale of ["replaced","workspace","detached"]) {
      await page.evaluate(() => { window.delayRead=true; mount(); });
      await page.waitForFunction(() => typeof window.deny === "function");
      await page.evaluate(async stale => {
        if (stale === "workspace") workspaceID="two";
        if (stale === "replaced") mount();
        if (stale === "detached") document.querySelector("iframe").remove();
        window.deny();
        delete window.deny;
        await new Promise(resolve=>setTimeout(resolve,0));
        workspaceID="one";
      }, stale);
      assert.deepEqual(await page.evaluate(()=>notices),[]);
      if (stale === "replaced") await view.getByText("owner/repo",{exact:true}).waitFor();
    }
    // Two active mounts rejected in a burst should each be retired. Only the
    // first announces the denial. Advance the clock before the real revocation.
    const expected = messages["shell.plugin.accessDenied"];
    assert.ok(expected);
    await page.clock.install();
    for (let i=0;i<2;i++) {
      await page.evaluate(async i => {
        window.testRevision = "grant-" + i;
        await syncView();
        window.delayRead=true;
        mount();
      }, i);
      await page.waitForFunction(()=>typeof window.deny === "function");
      await page.evaluate(()=>{ window.deny(); delete window.deny; });
      await page.waitForFunction(()=>!document.querySelector("iframe"));
      await page.evaluate(() => workspacePackages.sync());
      assert.equal(await page.evaluate(() => NervExtensionRegistry.resolveMenus([]).some(m => m.path === "/plugins/ext-github")), false);
      assert.deepEqual(await page.evaluate(()=>notices),[expected]);
    }
    await page.locator("md-toast[open]").evaluate(el=>el.close());
    await page.clock.fastForward(6000);
    await page.locator("md-toast[open]").waitFor({state:"detached"});
    await page.evaluate(async () => { notices.length=0; delete window.testRevision; await syncView(); });
    // Revoke after the new frame loads, before its read reaches the server.
    const read = "**/api/packages/ext-github/read?*";
    await page.route(read, async route => {
      await page.evaluate(async () => {
        document.querySelector("iframe").focus();
        if (document.activeElement.tagName !== "IFRAME") throw Error("frame did not receive focus");
        const url = "/api/package-management?zone=secure&workspace_id=one";
        const {revision} = await request(url);
        await request(url, {method:"POST",body:JSON.stringify({id:"ext-github",action:"disable",expected_revision:revision})});
      });
      await route.continue();
    }, {times:1});
    const denied = page.waitForResponse(read);
    await page.evaluate(() => mount());
    assert.equal((await denied).status(),403);
    await page.waitForFunction(() => !document.querySelector("iframe"));
    const state = await page.evaluate(() => {
      mount();
      return {frames:document.querySelectorAll("iframe").length, notices,
        menu:NervExtensionRegistry.resolveMenus([]).some(m=>m.path==="/plugins/ext-github")};
    });
    assert.deepEqual(state,{frames:0, notices:[expected], menu:false});
    assert.equal(await page.evaluate(()=>document.activeElement.id),"heading");
    const notice=page.locator("md-toast[open]");
    await notice.waitFor();
    assert.equal(await notice.count(),1);
    assert.equal(await notice.textContent(),expected);
    assert.doesNotMatch(expected,/github|owner\/repo|mgr/i);
    assert.equal(await notice.getAttribute("role"),"alert");
    assert.equal(await notice.getAttribute("aria-live"),"assertive");
    await notice.evaluate(async el=>{
      await Promise.all(el.getAnimations().map(a=>a.finished));
      const box=el.getBoundingClientRect();
      if (box.left < 0 || box.right > innerWidth || box.top < 0 || box.bottom > innerHeight ||
          el.scrollWidth > el.clientWidth+1) throw Error("toast outside viewport");
      for (const id of ["railBar","agent-dock"]) {
        const bar=document.getElementById(id).getBoundingClientRect();
        if (innerWidth===390 && !bar.height) throw Error("missing "+id);
        if (bar.height && box.bottom>bar.top && box.top<bar.bottom &&
            box.left<bar.right && box.right>bar.left) throw Error("overlaps "+id);
      }
    });
    await page.evaluate(async()=>{
      const menus=await request("/api/menus?zone=secure&workspace_id=one");
      const route=NervExtensionRegistry.matchRoute("/work",menus.menus);
      if (!route || route.id!=="cases") throw Error("work route unavailable after rollback");
      history.pushState({}, "", route.path);
      const cases=await request("/api/cases?zone=secure&workspace_id=one");
      if (!cases) throw Error("cases unavailable after rollback");
      workspacePackages.clear();
    });
    assert.deepEqual(errors,[]);
    console.log("PASS host 403", language, width, "configured, stale, revoked, detached, focus, notice, navigation");
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode=1; });
