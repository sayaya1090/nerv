const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const repoRoot = path.resolve(__dirname, "..", "..", "..", "..");
const read = (rel) => fs.readFileSync(path.join(repoRoot, rel), "utf8");

test("CASE-NERV-740: computeReconnectBackoffMs and setStreamCountdownBanner render countdown and wire immediate retry", () => {
  const src = read("clients/web/ui/shell-ui/src/main/webapp/js/05-core-routing-nav.js");
  const start = src.indexOf("function setStreamCountdownBanner(");
  const end = src.indexOf("// WebSocket stream:", start);
  assert.ok(start > 0 && end > start, "countdown and backoff helpers must exist in 05-core-routing-nav.js");

  const streamEl = { hidden: true, dataset: {}, textContent: "" };
  const textEl = { textContent: "" };
  const retryBtn = { hidden: true, onclick: null };
  const ctx = {
    $: (id) => ({ "stream": streamEl, "stream-text": textEl, "stream-retry": retryBtn }[id] || null),
    t: (_k, fb, vars) => {
      let out = fb;
      if (vars) {
        for (const [k, v] of Object.entries(vars)) out = out.replace(new RegExp("\\{" + k + "\\}", "g"), String(v));
      }
      return out;
    }
  };
  vm.runInNewContext(
    `${src.slice(start, end)}
    this.computeReconnectBackoffMs = computeReconnectBackoffMs;
    this.setStreamCountdownBanner = setStreamCountdownBanner;`,
    ctx
  );

  // Exponential backoff: 1s -> 2s -> 4s -> 8s -> 15s cap
  assert.equal(ctx.computeReconnectBackoffMs(0), 1000);
  assert.equal(ctx.computeReconnectBackoffMs(1), 2000);
  assert.equal(ctx.computeReconnectBackoffMs(2), 4000);
  assert.equal(ctx.computeReconnectBackoffMs(3), 8000);
  assert.equal(ctx.computeReconnectBackoffMs(4), 15000);
  assert.equal(ctx.computeReconnectBackoffMs(10), 15000);

  let retried = 0;
  ctx.setStreamCountdownBanner(3, () => { retried++; });
  assert.equal(streamEl.hidden, false);
  assert.equal(streamEl.dataset.state, "reconnecting");
  assert.equal(textEl.textContent, "연결 끊김 · 3초 후 재연결…");
  assert.equal(retryBtn.hidden, false);
  retryBtn.onclick();
  assert.equal(retried, 1);
});

test("CASE-NERV-740: WebSocket /api/stream reconnect passes seq cursor, handles online/visibilitychange, and shows recovery toast", () => {
  const navSrc = read("clients/web/ui/shell-ui/src/main/webapp/js/05-core-routing-nav.js");
  const html = read("clients/web/ui/shell-ui/src/main/webapp/index.html");
  const consoleJs = read("clients/web/ui/shell-ui/src/main/webapp/console.js");
  const consoleCss = read("clients/web/ui/shell-ui/src/main/webapp/console.css");
  const ko = JSON.parse(read("clients/web/ui/shell-ui/src/main/i18n/language.ko.json"));
  const en = JSON.parse(read("clients/web/ui/shell-ui/src/main/i18n/language.en.json"));

  assert.match(html, /id="stream-text"/);
  assert.match(html, /id="stream-retry"/);
  assert.match(navSrc, /window\.addEventListener\("online",\s*onOnline\)/);
  assert.match(navSrc, /document\.addEventListener\("visibilitychange",\s*onVisibility\)/);
  assert.match(navSrc, /"&seq="\s*\+\s*encodeURIComponent/);
  assert.match(navSrc, /rx\.timer\(0,\s*1000\)\.pipe\(\s*rx\.switchMap\(/);
  assert.match(navSrc, /shell\.stream\.recovered/);
  assert.match(navSrc, /queueDockLiveRefresh\(0\)/);
  assert.match(consoleJs, /function computeReconnectBackoffMs\(/);
  assert.match(consoleCss, /\.wire-retry-btn\s*\{/);

  for (const key of [
    "shell.stream.reconnectCountdown",
    "shell.stream.retryNow",
    "shell.stream.recovered"
  ]) {
    assert.ok(ko[key], `missing ko key: ${key}`);
    assert.ok(en[key], `missing en key: ${key}`);
  }
});
