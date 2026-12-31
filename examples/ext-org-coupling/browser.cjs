// Run against the frame extracted from a locally built distribution.
const path = require("node:path");
const {spawnSync} = require("node:child_process");
const {chromium} = require(require.resolve("playwright", {paths: [__dirname, path.resolve(__dirname, "../../clients/web/ui/test")]}));
const fs = require("node:fs");
const assert = require("node:assert/strict");

(async () => {
  const root = process.argv[2];
  const html = fs.readFileSync(path.join(root,"frame.html"), "utf8");
  const manifest = JSON.parse(fs.readFileSync(path.join(root,"dist/manifest.json")));
  const analyze = domains => {
    const proc = spawnSync(process.execPath, [path.join(__dirname, "wasi-host.cjs"),path.join(root,"server.wasm")], {
      input: JSON.stringify({contract_version:1,id:manifest.id,version:manifest.version,
        operation:"read",workspace:{id:"qa",name:"Independent host"},
        grants:["workspace.read","org.coupling.read"],payload:{v:1,domains}}),
      encoding:"utf8", timeout:10000
    });
    assert.equal(proc.status,0,proc.stderr);
    const {contract_version, data, writes} = JSON.parse(proc.stdout);
    assert.equal(contract_version,1);
    assert.equal(writes,undefined);
    assert.equal(data.v,1);
    return data.pairs;
  };
  assert.deepEqual(analyze([]),[]);
  const pairs = analyze([[0,1],[0]]);
  assert.deepEqual(pairs,[{a:0,b:1,cases:[0],ab:.5,ba:1}]);
  console.log("PASS independent WASI host",manifest.version);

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
        coupling_pairs:pairs.map(p=>({from_domain:[name,"b"][p.a],to_domain:[name,"b"][p.b],
          from_to_ratio:p.ab,to_from_ratio:p.ba,co_change_count:p.cases.length}))});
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
