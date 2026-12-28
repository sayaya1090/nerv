'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-1025: bridge and shell implement scoped, deduplicated POST /api/agents/quota/refresh', () => {
  const hostJava = fs.readFileSync(path.join(uiRoot, 'nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java'), 'utf8');
  assert.match(hostJava, /public static native void refreshAgentQuota\(String runtimeId, JsonCallback onDone\);/);

  const consoleJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.js'), 'utf8');
  assert.match(consoleJs, /async function refreshAgentQuota\(runtimeId, onDone\)/);
  assert.match(consoleJs, /\/api\/agents\/quota\/refresh/);
  assert.match(consoleJs, /quotaRefreshInFlight/);
  assert.match(consoleJs, /quotaRefreshSeq/);
  assert.match(consoleJs, /isStaleScope \|\| isSuperseded/);
  assert.match(consoleJs, /Retry-After/);
  assert.match(consoleJs, /refreshAgentQuota,\s*apiRequest/);
});

test('CASE-NERV-1025: Agents and AgentQuotaView implement Contract v1 statuses, bottleneck selection, detail separation, and backward compatibility', () => {
  const agentsJava = fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java'), 'utf8');
  const quotaViewJava = fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentQuotaView.java'), 'utf8');

  // Scope isolation & runtime_id keying
  assert.match(agentsJava, /str\(row,\s*"runtime_id"\)/);
  assert.match(agentsJava, /obj\(row,\s*"provider_quota"\)/);
  assert.match(agentsJava, /!scopeKey\.equals\(lastScopeKey\)/);
  assert.match(agentsJava, /AgentQuotaView\.renderSummary\(/);
  assert.match(agentsJava, /AgentQuotaView\.renderProviderDetails\(/);
  assert.match(agentsJava, /data-quota-detail-kind",\s*"internal"/);

  // All Contract v1 statuses (no 'unreported', uses 'unknown')
  for (const st of ['ok', 'unknown', 'unsupported', 'auth_expired', 'rate_limited', 'error']) {
    assert.match(quotaViewJava, new RegExp(`case "${st}"|equals\\("${st}"\\)`), `missing status handling for ${st}`);
  }
  assert.doesNotMatch(quotaViewJava, /case "unreported"|equals\("unreported"\)/, 'Contract v1 uses unknown, not unreported');

  // Bottleneck selection (lowest known remaining_pct, tie-break by order), reset-passed guard, a11y
  assert.match(quotaViewJava, /if \(pct < minPct\)/, 'tie-break must keep earlier response order');
  assert.match(quotaViewJava, /agents\.quotaResetPassed/, 'must not assume 100% after reset_at passes');
  assert.match(quotaViewJava, /role",\s*"progressbar"/);
  assert.match(quotaViewJava, /aria-live",\s*"polite"/);
  assert.match(quotaViewJava, /data-quota-detail-kind",\s*"provider"/);
  assert.match(quotaViewJava, /data-quota-stale-badge/);
  assert.match(quotaViewJava, /data-quota-refresh/);
  assert.match(quotaViewJava, /retryBlocked/);

  // HTTP error branching
  for (const code of [400, 401, 403, 404, 429]) {
    assert.match(quotaViewJava, new RegExp(`case ${code}:`), `missing HTTP ${code} branch`);
  }
});

test('CASE-NERV-1025: agents i18n ko/en keys are symmetric and cover all quota states and errors', () => {
  const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/i18n/language.en.json'), 'utf8'));
  assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort());
  for (const k of [
    'agents.providerQuotaHeading', 'agents.internalBudgetHeading',
    'agents.quotaRefresh', 'agents.quotaRefreshing', 'agents.quotaStale',
    'agents.quotaStatusOk', 'agents.quotaStatusExhausted', 'agents.quotaStatusUnknown',
    'agents.quotaStatusUnsupported', 'agents.quotaStatusAuthExpired',
    'agents.quotaStatusRateLimited', 'agents.quotaStatusError',
    'agents.quotaBottleneckTag', 'agents.quotaResetPassed',
    'agents.quotaErr400', 'agents.quotaErr401', 'agents.quotaErr403',
    'agents.quotaErr404', 'agents.quotaErr429', 'agents.quotaErr5xx'
  ]) {
    assert.ok(ko[k] && en[k], `missing symmetric i18n key ${k}`);
  }
});

test('CASE-NERV-1025: console.css styles quota summary, focus-visible, reduced motion, and mobile layout', () => {
  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');
  assert.match(css, /\.agent-quota-summary\s*\{/);
  assert.match(css, /\.agent-quota-refresh-btn:focus-visible\s*\{/);
  assert.match(css, /prefers-reduced-motion:\s*reduce/);
  assert.match(css, /\.agent-quota-window-item\s*\{/);
  assert.match(css, /@media \(max-width: 480px\)/);
});

test('CASE-NERV-1025: demo-mock.js seeds Contract v1 provider_quota scenarios and refresh endpoint', () => {
  const demoMock = fs.readFileSync(path.join(uiRoot, 'demo/demo-mock.js'), 'utf8');
  assert.match(demoMock, /runtime_id:\s*"rt_codex_secure"/);
  assert.match(demoMock, /runtime_id:\s*"rt_claude_secure"/);
  assert.match(demoMock, /status:\s*"unsupported"/);
  assert.match(demoMock, /status:\s*"auth_expired"/);
  assert.match(demoMock, /status:\s*"rate_limited"/);
  assert.match(demoMock, /path === "\/api\/agents\/quota\/refresh" && method === "POST"/);
});
