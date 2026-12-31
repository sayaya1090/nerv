// Run against the frame extracted from a locally built distribution.
const {chromium} = require("../../clients/web/ui/test/node_modules/playwright");
const fs = require("node:fs");
const assert = require("node:assert/strict");

(async () => {
  const html = fs.readFileSync(process.argv[2], "utf8");
  const browser = await chromium.launch();
  try {
    for (const width of [360,1440]) for (const lang of ["ko","en"]) {
      const page = await browser.newPage({viewport:{width,height:800},colorScheme:lang==="ko"?"dark":"light"});
      const errors = [];
      page.on("pageerror", e=>errors.push(e.message));
      await page.setContent('<iframe sandbox="allow-scripts" style="border:0;width:100%;height:750px"></iframe>');
      await page.locator("iframe").evaluate((frame,html)=>new Promise(done=>{
        frame.onload=()=>done(true);
        frame.srcdoc=html;
      }),html);
      const view = page.frameLocator("iframe");
      const connect = data=>page.evaluate(({data,lang})=>{
        const channel = new MessageChannel();
        channel.port1.onmessage = ({data:req})=>{
          if(req.path!=="/api/packages/ext-org-coupling/read" || req.method!=="GET") throw Error("unexpected request");
          channel.port1.postMessage({id:req.id,ok:!!data,data,status:data?200:403});
        };
        document.querySelector("iframe").contentWindow.postMessage({
          type:"nerv:init",featureId:"ext-org-coupling",workspaceId:"qa",revision:"1",lang
        },"*",[channel.port2]);
      },{data,lang});
      const empty = {aggregation_version:"org_coupling_v1",confirmed_case_samples:0,domains:[],coupling_pairs:[]};
      await connect(empty);
      await view.getByText(lang==="ko"?/확정 변경 이력/:/No confirmed/).waitFor();
      const name = "repo:"+"domain".repeat(18);
      await connect({...empty,confirmed_case_samples:2,domains:[{domain_id:name,case_count:2},{domain_id:"b",case_count:1}],
        coupling_pairs:[{from_domain:name,to_domain:"b",from_to_ratio:.5,to_from_ratio:1,co_change_count:1}]});
      await view.getByText("50%",{exact:true}).waitFor();
      const summary = view.locator("summary");
      await summary.focus();
      await summary.press("Enter");
      assert.ok(await view.locator("details").evaluate(el=>el.open));
      assert.deepEqual(await view.locator("progress").evaluateAll(els=>els.map(el=>el.value)),[.5,1]);
      assert.ok(await view.locator("main").evaluate(el=>el.scrollWidth<=el.clientWidth));
      await connect(null);
      await view.getByText(lang==="ko"?/분석할 수 없습니다/:/Analysis unavailable/).waitFor();
      assert.equal(await view.locator("article").count(),0);
      assert.deepEqual(errors,[]);
      await page.close();
      console.log("PASS",width,lang,"empty, directions, keyboard, no overflow, revoked");
    }
  } finally { await browser.close(); }
})().catch(err=>{console.error(err); process.exitCode=1;});
