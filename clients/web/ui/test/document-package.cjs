// Run via TestDocumentPackage/Browser. Only the test shell and lifecycle
// controls are fixtures. Catalog, module authentication and ledger are real.
const {chromium} = require("playwright");
const fs = require("node:fs");
const path = require("node:path");
const assert = require("node:assert/strict");
const origin = process.argv[2];
const source = name => fs.readFileSync(path.join(__dirname, "../shell-ui/src/main/webapp/js", name), "utf8");
const shell = `
const workspaceID = "team", zone = "secure", BASE = "", token = "mgr";
let lang = "ko";
async function request(url, options = {}) {
  const res = await fetch(url, {...options, headers: {...options.headers, "X-Nerv-Token":token, "X-Nerv-Workspace":workspaceID}});
  if (!res.ok) throw Object.assign(new Error(url), {status: res.status});
  return res.json();
}
` + source("01b-ui-extension-registry.js") + source("01d-workspace-packages.js") + `
async function refresh() {
  const registry = NervExtensionRegistry;
  const catalog = await request("/api/capabilities?zone=secure&workspace_id=team");
  registry.applyHostPackageManifest(catalog);
  await workspacePackages.sync();
  registry.applyHostPackageManifest(catalog);
  const menu = registry.matchRoute(location.pathname, []);
  document.querySelector("nav").textContent = registry.resolveMenus([]).map(m => m.title).join();
  const view = document.querySelector("main");
  if (menu) await registry.getPlugin(menu.pluginId).route.render(view, {workspaceID, zone, lang});
}
window.ready = refresh();
`;

(async () => {
  const browser = await chromium.launch(process.env.NERV_CHROME_CHANNEL ? {channel:process.env.NERV_CHROME_CHANNEL} : {});
  try {
    const page = await browser.newPage({viewport:{width:1280,height:800}});
    const errors = [];
    page.on("pageerror", e => errors.push(e.message));
    page.on("console", m => { if (m.type() === "error") errors.push(m.text()); });
    page.on("response", r => { if (r.status() >= 400) errors.push(r.url()+" "+r.status()); });
    await page.route("**/plugins/document-approval", route => route.fulfill({
      contentType:"text/html", headers:{"Content-Security-Policy":"default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'"},
      body:'<!doctype html><meta charset="utf-8"><nav></nav><main></main><script src="/shell.js"></script>'
    }));
    await page.route("**/shell.js", route => route.fulfill({contentType:"text/javascript", body:shell}));
    const open = async () => {
      await page.goto(origin + "/plugins/document-approval");
      await page.evaluate(() => window.ready);
    };
    const action = async name => {
      const res = await page.request.get(origin + "/fixture/" + name);
      assert.equal(res.status(), 200);
      await page.evaluate(() => refresh());
    };
    const denied = async () => {
      assert.equal(await page.locator("nav").innerText(), "");
      assert.equal(await page.locator("main").innerText(), "");
    };
    const capture = async name => {
      const bytes = await page.screenshot({fullPage:true});
      console.log(name, page.viewportSize(), bytes.length, "bytes");
      if (process.env.NERV_QA_SCREENSHOTS) fs.writeFileSync(path.join(process.env.NERV_QA_SCREENSHOTS,name+".png"),bytes);
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),true);
    };
    await open();
    assert.equal(await page.locator("nav").innerText(), "문서 승인", errors.join(", "));
    await page.getByLabel("문서 ID").fill("browser");
    await page.getByLabel("문서 참조").fill("minutes@v2");
    await page.getByText("문서 등록").click();
    await page.getByText("minutes@v2").waitFor();
    await open();
    await page.getByLabel("검토 근거").fill("review-9");
    await page.getByText("검토 완료").click();
    const row = page.locator("article").filter({hasText:"browser"});
    await row.getByText("승인", {exact:true}).click();
    await row.getByText("승격", {exact:true}).click();
    await row.getByText("승격 완료").waitFor();
    await capture("promoted");
    await action("remove");
    await denied();
    await action("fail");
    await open();
    await denied();
    await action("register");
    await denied();
    await page.setViewportSize({width:390,height:844});
    await page.evaluate(() => {lang = "en";});
    await action("approve");
    await row.getByText("Promoted").waitFor();
    assert.match(await row.innerText(), /review-9/);
    await capture("restored");
    assert.deepEqual(errors, []);
  } finally { await browser.close(); }
})().catch(err => { console.error(err); process.exitCode = 1; });
