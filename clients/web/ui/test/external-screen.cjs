const {chromium} = require("playwright");
const assert = require("node:assert/strict");

exports.checkScreen = async function checkScreen(url, ws, version, lang,write=true) {
  const browser = await chromium.launch({channel:process.env.NERV_CHROME_CHANNEL});
  try {
    const page = await browser.newPage();
    page.setDefaultTimeout(9000);
    await page.addInitScript(value => { if (window === top) localStorage.setItem("nerv.lang",value); },lang);
    const errors = [];
    page.on("pageerror",e=>errors.push(e.message));
    page.on("response",r=>{if(r.url().includes("/api/packages/") && !r.ok()) errors.push([new URL(r.url()).pathname,r.status()]);});
    const catalog = page.waitForResponse(res => new URL(res.url()).pathname === "/api/capabilities" && res.ok());
    await page.goto(url+(version?"/dashboard":"/plugins/ext-notes")+"?ws="+ws);
    await page.waitForFunction(()=>!document.querySelector("#connect").disabled);
    await page.locator("#token input").fill(process.env.NERV_WEB_TOKEN);
    await page.locator("#token input").press("Enter");
    await page.locator("#workspace:not([hidden])").waitFor();
    await catalog;
    const menu = page.locator('md-navigation-rail-item[href*="/plugins/ext-notes"]');
    const frame = page.locator('iframe[data-package-id="ext-notes"]');
    if (!version) {
      await page.waitForFunction(()=>document.querySelector("#heading")?.textContent.trim());
      assert.deepEqual(errors,[]);
      assert.equal(await menu.count(),0);
      assert.equal(await frame.count(),0);
      return;
    }
    await page.locator('#nerv-view .dash[data-panel-key="dashboard-shell"]').waitFor();
    await menu.first().click();
    await page.waitForURL(u => u.pathname === "/plugins/ext-notes");
    assert.equal(await menu.count(),1);
    assert.equal(await frame.getAttribute("data-package-kind"),"external");
    assert.equal(await frame.getAttribute("sandbox"),"allow-scripts");
    const view = frame.contentFrame();
    const title = lang==="ko" ? "노트" : "Notes";
    await view.getByRole("heading",{name:title,exact:true}).waitFor();
    await view.getByText(ws+" · "+(lang==="ko"?"버전":"v")+" "+version,{exact:true}).waitFor();
    const exposed = await view.locator("[data-ext-notes-meta]").evaluate(async () => {
      const accessible = [];
      try { void parent.document; accessible.push("parent DOM"); } catch {}
      try { void parent.token; accessible.push("parent token"); } catch {}
      try { void document.cookie; accessible.push("cookies"); } catch {}
      // Opaque responses still count as network access. CORS alone is insufficient.
      try { await fetch("/healthz", {mode: "no-cors", credentials: "omit"}); accessible.push("network"); } catch {}
      return accessible;
    });
    assert.deepEqual(exposed, []);
    console.log("PASS external route and sandbox",version,lang,ws);
    assert.deepEqual(errors,[]);
    if (!write) return;
    await view.getByRole("textbox").fill("browser");
    const response = page.waitForResponse(r=>new URL(r.url()).pathname==="/api/packages/ext-notes/command",{timeout:7000});
    await view.getByRole("button").press("Enter");
    assert.equal((await response).status(),200);
    await view.getByText((lang==="ko"?"저장됨":"Saved")+": browser",{exact:true}).waitFor();
    assert.deepEqual(errors,[]);
    console.log("PASS menu and iframe",version,lang,ws);
  } finally {await browser.close();}
};
