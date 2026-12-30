// The Go fixture owns registration and grants. Exercise the real v1 module,
// checking menu and direct-route access after each server change.
const {chromium} = require("playwright");
const fs = require("node:fs");
const assert = require("node:assert/strict");
const origin = process.argv[2];
const source = name => fs.readFileSync("../../../clients/web/ui/shell-ui/src/main/webapp/js/" + name, "utf8");
const js = `
const token="qa", zone="secure", BASE="", lang="en", workspaceID="one";
async function request(path, opts={}) {
  const response=await fetch(path,{...opts,headers:{"X-Nerv-Token":token}});
  if (!response.ok) throw new Error("unexpected HTTP "+response.status);
  return response.json();
}
` + source("01b-ui-extension-registry.js") + source("01d-workspace-packages.js") + `
async function sync() {
  const registry=NervExtensionRegistry;
  const catalog = await request("/api/capabilities?zone=secure&workspace_id=one");
  registry.applyHostPackageManifest(catalog);
  await workspacePackages.sync();
  registry.applyHostPackageManifest(catalog);
  const menu=registry.matchRoute(location.pathname,[]);
  if (menu) await registry.getPlugin(menu.pluginId).route.render(document.querySelector("main"),{workspaceID,zone,lang});
  return {route:Boolean(menu), menus:registry.resolveMenus([]).length, text:document.querySelector("main").innerText};
}
`;
(async () => {
  const browser = await chromium.launch({channel:process.env.NERV_CHROME_CHANNEL});
  try {
    const page = await browser.newPage();
    const errors = [];
    page.on("pageerror", e => errors.push(e.message));
    await page.route("**/plugins/document-approval", route => route.fulfill({
      contentType:"text/html",body:'<main></main><script src="/fixture.js"></script>'
    }));
    await page.route("**/fixture.js", route => route.fulfill({contentType:"text/javascript",body:js}));
    await page.goto(origin + "/plugins/document-approval");
    for (const step of ["active","revoke","approve","remove","duplicate","version","contract","partial","register","approve"]) {
      const res = await page.request.post(origin + "/qa/" + step);
      assert.equal(res.status(),200,step);
      const state = await page.evaluate(() => sync());
      if (step === "active" || step === "approve") {
        assert.equal(state.route,true);
        assert.equal(state.menus,1);
        assert.match(state.text,/Register document/);
        assert.match(state.text,/legacy-one/);
        assert.match(state.text,/private-one/);
        assert.doesNotMatch(state.text,/private-two|legacy-two/);
      } else {
        assert.deepEqual(state,{route:false,menus:0,text:""},step);
      }
    }
    assert.deepEqual(errors,[]);
    console.log("PASS package menu, route and DOM lifecycle");
  } finally { await browser.close(); }
})().catch(e => {console.error(e); process.exitCode=1;});
