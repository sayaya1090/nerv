// Standalone Chromium browser regression for GitHub SourceControl@1 plugin UI inside sandboxed iframe.
const path = require("node:path");
const fs = require("node:fs");
const assert = require("node:assert/strict");
const {chromium} = require(require.resolve("playwright", {
  paths: [
    __dirname,
    path.resolve(__dirname, "../../clients/web/ui/test"),
    ...(process.env.NODE_PATH ? process.env.NODE_PATH.split(path.delimiter) : [])
  ]
}));

(async () => {
  const html = fs.readFileSync(process.argv[2], "utf8");
  const version = process.argv[4];
  const invoke = repositories => {
  const input = JSON.stringify({contract_version:1,id:"ext-github",version,operation:"read",
    workspace:{id:"ws-qa"},grants:["workspace.read","source.configuration.read"],
    payload:{schema_version:1,interface:"SourceControl",major:1,operation:"configuration.read",provider:"github",repositories}});
  const response = JSON.parse(require("node:child_process").execFileSync(process.execPath,
    [path.join(__dirname,"host.cjs"),process.argv[3],version,"guest"],{input,timeout:10000}));
  assert.equal(response.contract_version,1);
  assert.equal(response.data.version,version);
  assert.equal(response.data.binding_state,"missing");
  assert.equal(response.writes,undefined);
  return response.data;
  };
  const empty = invoke([]);
  const configured = invoke(["owner/repo"]);
  assert.deepEqual(configured.repositories,[{full_name:"owner/repo"}]);
  const browser = await chromium.launch({headless: true});
  try {
    const matrix = [
      {width: 1440, lang: "ko", scheme: "dark"},
      {width: 1440, lang: "en", scheme: "light"},
      {width: 360, lang: "ko", scheme: "light"},
      {width: 360, lang: "en", scheme: "dark"}
    ];
    for (const {width, lang, scheme} of matrix) {
      const page = await browser.newPage({viewport: {width, height: 800}, colorScheme: scheme});
      const errors = [];
      page.on("pageerror", e => errors.push(e.message));

      await page.setContent('<iframe sandbox="allow-scripts" style="border:0;width:100%;height:760px"></iframe>');
      await page.locator("iframe").evaluate((frame, srcdoc) => new Promise(done => {
        frame.onload = () => done(true);
        frame.srcdoc = srcdoc;
      }), html);

      const view = page.frameLocator("iframe");
      const connect = payload => page.evaluate(({payload, lang}) => {
        window.__seenRequests = window.__seenRequests || [];
        const channel = new MessageChannel();
        channel.port1.onmessage = ({data: req}) => {
          window.__seenRequests.push({path: req.path, method: req.method});
          if (req.path !== "/api/packages/ext-github/read" || req.method !== "GET") {
            throw Error("unexpected_request:" + req.method + ":" + req.path);
          }
          channel.port1.postMessage({id: req.id, ok: Boolean(payload), data: payload, status: payload ? 200 : 403});
        };
        document.querySelector("iframe").contentWindow.postMessage({
          type: "nerv:init",
          featureId: "ext-github",
          workspaceId: "ws-qa",
          revision: "1",
          lang
        }, "*", [channel.port2]);
      }, {payload, lang});

      // Render the actual unbound WASI reply before exercising synthetic bindings.
      await connect(empty);
      await view.getByText(lang === "ko" ? "구현체 없음" : "Missing provider", {exact:true}).waitFor();
      assert.equal(await view.locator("article").count(),0);
      await connect(configured);
      await view.getByText("owner/repo",{exact:true}).waitFor();
      await view.getByText(lang === "ko" ? /서비스가 연결되지/ : /require a SourceControl/).waitFor();
      assert.deepEqual(await view.locator("article .kv b").allTextContents(),Array(4).fill(lang==="ko"?"미확인":"Unknown"));
      // 1. Empty repositories state
      await connect({
        contract_version: "source_control_v1",
        service: "SourceControl@1",
        provider: "github",
        binding_state: "bound",
        operations: [{name: "repository.read", requires_host_approval: false}],
        repositories: []
      });
      await view.getByText(lang === "ko" ? /연결된 GitHub 저장소가 없습니다/ : /No GitHub repositories/).waitFor();

      // 2. Bound GitHub repository with long name + degraded diagnostic alternatives + keyboard <details>
      const longRepo = "sayaya1090/" + "nerv-enterprise-source-control-module-".repeat(2) + "v1";
      await connect({
        contract_version: "source_control_v1",
        service: "SourceControl@1",
        provider: "github",
        binding_state: "ambiguous",
        reason: "multiple_approved_connectors",
        impact: "using_default_read_connector",
        alternatives: ["ext-github-enterprise"],
        operations: [
          {name: "repository.read", requires_host_approval: false},
          {name: "pr.read", requires_host_approval: false},
          {name: "issue.comment", requires_host_approval: true}
        ],
        repositories: [{
          full_name: longRepo,
          url: "https://github.com/" + longRepo,
          default_branch: "main",
          auto_pr: true,
          branch_protection: true,
          back_merge_mode: "actions",
          open_prs: 4,
          open_issues: 9,
          ci_status: "passing"
        }]
      });
      await view.getByText(longRepo).waitFor();
      assert.equal(await view.locator("input, form").count(), 0, "plugin iframe must never render secret inputs");
      assert.ok(await view.locator("main").evaluate(el => el.scrollWidth <= el.clientWidth + 1),
        `horizontal overflow at ${width}px ${lang}/${scheme}`);

      const summary = view.locator("summary");
      await summary.focus();
      await summary.press("Enter");
      assert.equal(await view.locator("details").evaluate(el => el.open), false);
      await summary.press("Enter");
      assert.equal(await view.locator("details").evaluate(el => el.open), true);

      // 3. Revoked / 403 denied state clears repo cards and shows failure notice
      await connect(null);
      await view.getByText(lang === "ko" ? /불러올 수 없습니다/ : /unavailable/).waitFor();
      assert.equal(await view.locator("article").count(), 0);

      const reqs = await page.evaluate(() => window.__seenRequests);
      assert.ok(reqs.length >= 4);
      assert.ok(reqs.every(r => r.method === "GET" && r.path === "/api/packages/ext-github/read"));
      assert.deepEqual(errors, []);
      await page.close();
      console.log("PASS", width, lang, scheme, "configured, empty, bound/ambiguous, keyboard, no-overflow, host-boundary, revoked");
    }
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err);
  process.exitCode = 1;
});
