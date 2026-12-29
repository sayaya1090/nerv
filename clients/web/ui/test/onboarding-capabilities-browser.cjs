'use strict';

// Run after assembleConsole with Playwright Chromium.
// Verifies #1262 onboarding capability dependencies, explicit provider choice, generic vs software stage repo guard,
// 4-way stage condition guidance, Back input preservation, and legacy-server non-transmission across desktop (1440px) & mobile (390px) in KO/EN.
const assert = require('node:assert/strict');
const path = require('node:path');
const {chromium} = require('playwright');
const {open} = require('./demo-page.cjs');

const CAPTURE_DIR = process.env.CAPTURE_DIR || '';

async function verifyCapabilitiesFlow(browser, {width, lang, capture}) {
  const page = await open(browser, width);
  try {
    if (lang === 'en') await page.evaluate(() => NervConsole.setLang('en'));

    await page.evaluate(() => {
      window.__capTestMode = 'v1'; // 'v1' | 'legacy'
      window.__capProvisionPayloads = [];
      const origFetch = window.fetch;
      window.fetch = async (url, init) => {
        const u = String(url);
        if (/\/api\/settings(\?|$)/.test(u)) {
          // Simulate workspace with NO existing repositories so software-stage repo blocker triggers cleanly
          return Response.json({zone: 'secure', repos: {}, integrations: {}, workspaces: {}});
        }
        if (/\/api\/capabilities(\?|$)/.test(u) || /\/api\/setup\/capabilities(\?|$)/.test(u)) {
          if (window.__capTestMode === 'legacy') {
            return new Response('not found', {status: 404});
          }
          return Response.json({
            contract_version: 1,
            revision: 'test-cap-1',
            mode: 'workspace',
            zone: 'secure',
            workspace_id: 'nerv',
            features: [
              {
                id: 'repo', version: '1.0.0', modes: ['initial', 'workspace', 'join_cluster'], order: 10,
                effective_state: 'enabled', reasons: [], later_path: '/settings',
              },
              {
                id: 'seats', version: '1.0.0', modes: ['initial', 'workspace', 'join_cluster'], order: 20,
                effective_state: 'enabled', reasons: [], later_path: '/companions',
              },
              {
                id: 'connector', version: '1.0.0', modes: ['initial', 'workspace'], order: 30,
                providers: [
                  {id: 'github-nerv', label: 'GitHub', capabilities: ['pr.provider']},
                  {id: 'gitlab-nerv', label: 'GitLab', capabilities: ['pr.provider']},
                ],
                effective_state: 'disabled', reasons: [], later_path: '/settings',
              },
              {
                id: 'stages', version: '1.0.0', modes: ['initial', 'workspace'], order: 40,
                conditional_requires: [
                  {when: 'pr_automation', requires: [{capability: 'pr.provider', version: '1'}]},
                  {when: 'backmerge', requires: [{capability: 'pr.provider', version: '1'}]},
                  {when: 'ci', requires: [{capability: 'ci.provider', version: '1'}]},
                ],
                effective_state: 'blocked',
                reasons: [{code: 'missing_repo', message: 'Connect a repository for software delivery or use generic stage.', feature_id: 'repo'}],
                later_path: '/releases/stages',
              },
            ],
          });
        }
        if (/\/api\/capabilities\/preview(\?|$)/.test(u) || /\/api\/setup\/capabilities\/preview(\?|$)/.test(u)) {
          if (window.__capTestMode === 'legacy') {
            return new Response('not found', {status: 404});
          }
          const body = JSON.parse(String(init?.body || '{}'));
          const selected = Array.isArray(body.selected_features) ? body.selected_features : [];
          const chosen = body.provider_choices || {};
          const stageKind = body.stage_kind || 'software';
          const blocked = selected.includes('stages') && stageKind === 'software' && !selected.includes('repo');
          return Response.json({
            contract_version: 1,
            revision: 'test-cap-1',
            valid: !blocked,
            applied: false,
            features: [
              {id: 'repo', effective_state: selected.includes('repo') ? 'enabled' : 'disabled', reasons: []},
              {id: 'seats', effective_state: selected.includes('seats') ? 'enabled' : 'disabled', reasons: []},
              {
                id: 'connector',
                providers: [
                  {id: 'github-nerv', label: 'GitHub', capabilities: ['pr.provider']},
                  {id: 'gitlab-nerv', label: 'GitLab', capabilities: ['pr.provider']},
                ],
                effective_state: selected.includes('connector') ? 'enabled' : 'disabled',
                reasons: [],
              },
              {
                id: 'stages',
                conditional_requires: [
                  {when: 'pr_automation', requires: [{capability: 'pr.provider', version: '1'}]},
                  {when: 'backmerge', requires: [{capability: 'pr.provider', version: '1'}]},
                  {when: 'ci', requires: [{capability: 'ci.provider', version: '1'}]},
                ],
                effective_state: blocked ? 'blocked' : (selected.includes('stages') ? 'enabled' : 'disabled'),
                reasons: blocked ? [{code: 'missing_repo', message: 'Connect a repository for software delivery or use generic stage.', feature_id: 'repo'}] : [],
              },
            ],
            diagnostics: blocked ? [{code: 'missing_repo', message: 'Repository required'}] : [],
          });
        }
        if (/\/api\/workspaces\/provision(\?|$)/.test(u)) {
          const body = JSON.parse(String(init?.body || '{}'));
          window.__capProvisionPayloads.push(body);
          return Response.json({
            onboarding_version: 1,
            dry_run: Boolean(body.dry_run),
            workspace_id: body.workspace?.workspace_id || 'cap-demo',
            valid: true,
            checks: [{id: 'workspace:cap-demo', ok: true, detail: 'OK'}],
            readiness: 'ready',
            stage_results: [],
          });
        }
        return origFetch(url, init);
      };
    });

    // 1. Open workspace wizard -> fill workspace ID -> go to modules step
    await page.evaluate(() => NervConsole.go('/workspaces/new'));
    await page.waitForSelector('#nerv-provision-overlay', {timeout: 15000});
    await page.locator('#prov-ws-id input').fill('cap-demo');
    await page.click('#provision-next-btn');
    await page.waitForSelector('#provision-modules-grid', {timeout: 10000});

    // Wait for server capability badge on stages card
    await page.waitForSelector('.provision-module-card[data-module="stages"] .provision-cap-state-badge:not([hidden])', {timeout: 10000});

    // Toggle off repo & seats, toggle on connector & stages (verify NO auto-select of repo!)
    await page.locator('.provision-module-card[data-module="repo"]').click();
    await page.locator('.provision-module-card[data-module="seats"]').click();
    await page.locator('.provision-module-card[data-module="connector"]').click();
    await page.locator('.provision-module-card[data-module="stages"]').click();

    // Server preview must mark stages as blocked when software delivery has no repo
    await page.waitForFunction(() => {
      const b = document.querySelector('.provision-module-card[data-module="stages"] .provision-cap-state-badge');
      return b && b.getAttribute('data-cap-state') === 'blocked';
    }, {timeout: 10000});

    const repoSelectedAfterStages = await page.locator('.provision-module-card[data-module="repo"]').evaluate(el => el.classList.contains('is-selected'));
    assert.equal(repoSelectedAfterStages, false, 'selecting stages must NOT auto-select repo');

    // Explicit multi-provider selector must appear with empty default value (no auto-select)
    await page.waitForSelector('#provision-provider-choices:not([hidden])', {timeout: 10000});
    const provSel = page.locator('#prov-provider-pr_provider');
    assert.equal(await provSel.evaluate(el => el.value), '', 'multi-provider must NOT be auto-selected');

    if (capture && CAPTURE_DIR) {
      await page.screenshot({path: path.join(CAPTURE_DIR, `onboarding-1262-modules-${width}-${lang}.png`), fullPage: false});
    }

    // Attempting Next without choosing provider must be blocked on modules step
    await page.click('#provision-next-btn');
    const stillOnModules = await page.locator('section.provision-section[data-section="modules"]').evaluate(el => !el.hidden);
    assert.equal(stillOnModules, true, 'must block Next when multi-provider choice is missing');

    // Explicitly select github-nerv provider, then deselect connector so we go directly to stages
    await provSel.evaluate(el => {
      el.value = 'github-nerv';
      el.dispatchEvent(new Event('change', {bubbles: true}));
    });
    await page.locator('.provision-module-card[data-module="connector"]').click();
    await page.click('#provision-next-btn');

    // 2. Stages step: software delivery without repo must show #prov-stage-repo-blocker and 4-way condition guide
    await page.waitForSelector('section.provision-section[data-section="stages"]:not([hidden])', {timeout: 10000});
    await page.waitForSelector('#prov-stage-repo-blocker:not([hidden])', {timeout: 5000});
    const condIds = await page.evaluate(() =>
      Array.from(document.querySelectorAll('#prov-stage-conditions-guide .provision-stage-cond-card')).map(el => el.dataset.condId)
    );
    assert.deepEqual(condIds, ['pr_usage', 'pr_automation', 'backmerge', 'ci'], 'must distinguish 4 stage conditions');

    if (capture && CAPTURE_DIR) {
      await page.screenshot({path: path.join(CAPTURE_DIR, `onboarding-1262-stages-blocked-${width}-${lang}.png`), fullPage: false});
    }

    // Fill stage ID + PR/BM policy, verify software stage WITHOUT repo is still blocked on Next
    await page.locator('#prov-stage-staging input').fill('ops-gate');
    await page.evaluate(() => {
      const pr = document.getElementById('prov-stage-pr-0');
      pr.value = 'forbidden';
      pr.dispatchEvent(new Event('change', {bubbles: true}));
      const bm = document.getElementById('prov-stage-bm-mode-0');
      bm.value = 'disabled';
      bm.dispatchEvent(new Event('change', {bubbles: true}));
    });
    await page.click('#provision-next-btn');
    const stillOnStages = await page.locator('section.provision-section[data-section="stages"]').evaluate(el => !el.hidden);
    assert.equal(stillOnStages, true, 'software stage without repository must block Next');

    // Switch to generic stage -> blocker disappears, Back/Next preserves stageKind & inputs, review succeeds!
    await page.click('#prov-stage-switch-generic-btn');
    const blockerHiddenAfterGeneric = await page.locator('#prov-stage-repo-blocker').evaluate(el => el.hidden);
    assert.equal(blockerHiddenAfterGeneric, true, 'generic stage must clear repository blocker');

    // Test Back -> Next preservation of generic stageKind
    await page.click('#provision-prev-btn');
    await page.waitForSelector('section.provision-section[data-section="modules"]:not([hidden])', {timeout: 5000});
    await page.click('#provision-next-btn');
    await page.waitForSelector('section.provision-section[data-section="stages"]:not([hidden])', {timeout: 5000});
    const preservedKind = await page.locator('#prov-stage-kind').evaluate(el => el.value);
    assert.equal(preservedKind, 'generic', 'Back/Next must preserve stageKind=generic');

    await page.click('#provision-next-btn');
    await page.waitForSelector('section.provision-section[data-section="review"]:not([hidden])', {timeout: 10000});
    await page.waitForFunction(() => window.__capProvisionPayloads.length > 0, {timeout: 10000});
    const v1Payload = await page.evaluate(() => window.__capProvisionPayloads[window.__capProvisionPayloads.length - 1]);
    assert.equal(v1Payload.stages[0].stage_kind, 'generic', 'v1 server receives stages[0].stage_kind=generic');

    // 3. Legacy server test: 404 on /api/capabilities must NEVER send stage_kind or provider_choices
    await page.evaluate(() => {
      window.__capTestMode = 'legacy';
      window.__capProvisionPayloads = [];
    });
    await page.click('#provision-close-btn');
    await page.evaluate(() => NervConsole.go('/workspaces/new'));
    await page.waitForSelector('#nerv-provision-overlay', {timeout: 15000});
    await page.locator('#prov-ws-id input').fill('legacy-demo');
    await page.click('#provision-next-btn');
    await page.waitForSelector('#provision-modules-grid', {timeout: 10000});
    await page.locator('.provision-module-card[data-module="repo"]').click();
    await page.locator('.provision-module-card[data-module="seats"]').click();
    await page.click('#provision-next-btn');
    await page.waitForSelector('section.provision-section[data-section="review"]:not([hidden])', {timeout: 10000});
    await page.waitForFunction(() => window.__capProvisionPayloads.length > 0, {timeout: 10000});
    const legacyPayload = await page.evaluate(() => window.__capProvisionPayloads[window.__capProvisionPayloads.length - 1]);
    assert.equal('provider_choices' in legacyPayload, false, 'legacy server must NOT receive provider_choices');
    assert.equal('stage_kind' in legacyPayload, false, 'legacy server must NOT receive stage_kind');
  } finally {
    await page.close();
  }
}

(async () => {
  const browser = await chromium.launch({headless: true});
  try {
    await verifyCapabilitiesFlow(browser, {width: 1440, lang: 'ko', capture: true});
    await verifyCapabilitiesFlow(browser, {width: 390, lang: 'ko', capture: true});
    await verifyCapabilitiesFlow(browser, {width: 1440, lang: 'en', capture: false});
    console.log('PASS: onboarding-capabilities-browser (1440/390, KO/EN, v1/legacy, generic/software)');
  } finally {
    await browser.close();
  }
})();
