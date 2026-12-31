// Run against a project directory containing frame.html (process.argv[2]),
// or standalone using sdk/plugin/ui.js + local ui.js when no argument is supplied.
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

function loadFrameAndFeatureId(projectRoot) {
  if (projectRoot) {
    const html = fs.readFileSync(path.join(projectRoot, "frame.html"), "utf8");
    let featureId = "ext-org-analysis";
    const manifestPath = path.join(projectRoot, "dist/manifest.json");
    if (fs.existsSync(manifestPath)) {
      const manifest = JSON.parse(fs.readFileSync(manifestPath, "utf8"));
      if (manifest && manifest.id) featureId = manifest.id;
    }
    return {html, featureId};
  }
  const sdkUi = fs.readFileSync(path.resolve(__dirname, "../../sdk/plugin/ui.js"), "utf8");
  const pluginUi = fs.readFileSync(path.join(__dirname, "ui.js"), "utf8");
  const html = `<!doctype html>
<html>
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"></head>
<body style="margin:0"><main id="root"></main>
<script>
${sdkUi}
${pluginUi}
connectPlugin(window, document.getElementById("root"), {id: "ext-org-analysis", command: false}, messages, mount);
</script>
</body>
</html>`;
  return {html, featureId: "ext-org-analysis"};
}

(async () => {
  const {html, featureId} = loadFrameAndFeatureId(process.argv[2]);
  const browser = await chromium.launch({headless: true});
  try {
    for (const width of [360, 1440]) {
      for (const lang of ["ko", "en"]) {
        const scheme = lang === "ko" ? "dark" : "light";
        const page = await browser.newPage({viewport: {width, height: 800}, colorScheme: scheme});
        const errors = [];
        page.on("pageerror", e => errors.push(e.message));
        await page.setContent('<iframe sandbox="allow-scripts" style="border:0;width:100%;height:760px"></iframe>');
        await page.locator("iframe").evaluate((frame, srcdoc) => new Promise(done => {
          frame.onload = () => done(true);
          frame.srcdoc = srcdoc;
        }), html);
        const view = page.frameLocator("iframe");

        const connect = (payload, delayMs = 0) => page.evaluate(({payload, lang, featureId, delayMs}) => {
          const channel = new MessageChannel();
          channel.port1.onmessage = ({data: req}) => {
            if (req.path !== `/api/packages/${featureId}/read` || req.method !== "GET") {
              throw Error("unexpected_request:" + req.method + ":" + req.path);
            }
            const send = () => channel.port1.postMessage({
              id: req.id,
              ok: Boolean(payload),
              data: payload,
              status: payload ? 200 : 403
            });
            if (delayMs > 0) setTimeout(send, delayMs);
            else send();
          };
          document.querySelector("iframe").contentWindow.postMessage({
            type: "nerv:init",
            featureId,
            workspaceId: "qa",
            revision: "1",
            lang
          }, "*", [channel.port2]);
        }, {payload, lang, featureId, delayMs});

        // 1. Empty state
        await connect({v: 1, kind: "diagnosis", diagnosis: {recommended_action: "", alternatives: []}});
        await view.getByText(lang === "ko" ? /표시할 조직 분석 데이터가 없습니다/ : /No organization analysis data/).waitFor();

        await connect({v: 1, kind: "impact", impact: {verdict: "insufficient_data"}});
        await view.locator('[data-analysis-state="insufficient"]').waitFor();
        await connect({v: 1, kind: "diagnosis", diagnosis: {insufficient_samples: true, alternatives: []}});
        await view.locator('[data-analysis-state="insufficient"]').waitFor();
        await connect({v: 1, kind: "impact", impact: []});
        await view.locator('[data-analysis-state="failure"]').waitFor();

        // 2. Impact view: normal + missing metric (never 0)
        await connect({
          v: 1,
          kind: "impact",
          impact: {
            before: {completed_cases: 5, rework_rate: null},
            after: {completed_cases: 6, rework_rate: 0.2},
            verdict: "improved",
            recommendation: "keep"
          }
        });
        await view.getByText(lang === "ko" ? "개선됨" : "Improved", {exact: true}).waitFor();
        await view.getByText(lang === "ko" ? "측정 불가" : "Unavailable").first().waitFor();
        assert.ok(await view.locator("main").evaluate(el => el.scrollWidth <= el.clientWidth + 1),
          `overflow on impact ${width} ${lang}`);

        const cells = await view.locator(".compare-grid > *").evaluateAll(nodes =>
          nodes.map(el => ({x: el.getBoundingClientRect().left, text: el.textContent})));
        assert.equal(cells[5].text, "5");
        assert.equal(cells[6].text, "6");
        assert.ok(cells[0].x < cells[1].x && cells[1].x < cells[2].x && cells[2].x < cells[3].x,
          `comparison headings must be in four columns at ${width} ${lang}`);
        for (let i = 4; i < cells.length; i++) {
          assert.ok(Math.abs(cells[i].x - cells[i % 4].x) < 1,
            `comparison cell ${i} must align with its heading at ${width} ${lang}`);
        }

        // 3. Insufficient samples state
        await connect({
          v: 1,
          kind: "impact",
          impact: {
            before: {completed_cases: 1},
            after: {completed_cases: 1},
            verdict: "inconclusive",
            confounders: [{kind: "low_sample_size", severity: "warn", summary: "Small cohort"}],
            recommendation: "review_keep_or_reassign"
          }
        });
        await view.getByText(lang === "ko" ? /표본이 부족/ : /Insufficient samples/).first().waitFor();

        // 4. Diagnosis view: keep_current + alternatives + keyboard <details>
        await connect({
          v: 1,
          kind: "diagnosis",
          diagnosis: {
            recommended_action: "keep",
            alternatives: [
              {option: "keep_current", summary: "Retain topology"},
              {option: "multi_session", summary: "Run in parallel"},
              {option: "provision_seat", summary: "high_coupling_" + "segment".repeat(6)}
            ]
          }
        });
        await view.getByText(lang === "ko" ? "현행 유지" : "Keep current", {exact: true}).waitFor();
        await view.getByText(/Run in parallel/).waitFor();
        assert.equal(await view.locator("details li").count(), 3);
        const summary = view.locator("summary").first();
        await summary.focus();
        await summary.press("Enter");
        assert.equal(await view.locator("details").first().evaluate(el => el.open), false);
        await summary.press("Enter");
        assert.equal(await view.locator("details").first().evaluate(el => el.open), true);
        assert.ok(await view.locator("main").evaluate(el => el.scrollWidth <= el.clientWidth + 1),
          `overflow on diagnosis ${width} ${lang}`);

        // 5. Delayed response discarded when superseded by revocation (403)
        await connect({v: 1, kind: "impact", impact: {before: {completed_cases: 5}, after: {completed_cases: 6}, verdict: "improved", recommendation: "keep"}}, 250);
        await connect(null, 0);
        await view.getByText(lang === "ko" ? /불러올 수 없습니다/ : /Analysis unavailable/).waitFor();
        await page.waitForTimeout(320);
        assert.equal(await view.locator("article").count(), 0);
        assert.deepEqual(errors, []);
        await page.close();
        console.log("PASS", width, lang, scheme, "empty, impact+missing, insufficient, diagnosis+keyboard, delayed+revoked, no-overflow");
      }
    }
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err);
  process.exitCode = 1;
});
