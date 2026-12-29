'use strict';

// Run after assembleConsole with Playwright Chromium.
// Verifies #1263 settings capability management:
// - Allowed features, active states, required permissions, multi-provider selection (no user-code install UI)
// - Git disable impact preview on PR/back-merge while preserving generic stages (no auto-save, no cascade uncheck)
// - Cancel re-fetches and protects existing settings
// - Multi-provider swap + apply + live NervExtensionRegistry menu/route/widget refresh + re-enabling/re-registering
// - 409 conflict, 403 permission revoked, and 500 save failure recovery with catalog re-fetch
const assert = require('node:assert/strict');
const path = require('node:path');
const {chromium} = require('playwright');
const {open} = require('./demo-page.cjs');

const CAPTURE_DIR = process.env.CAPTURE_DIR || '';

async function verifySettingsCapabilities(browser, {width, lang, capture}) {
  const page = await open(browser, width);
  try {
    if (lang === 'en') await page.evaluate(() => NervConsole.setLang('en'));

    await page.evaluate(() => {
      window.__cap1263 = {
        revision: 'rev-1',
        enabled: {repo: true, seats: true, connector: true, stages: true},
        providers: {'pr.provider': 'github-orders', 'ci.provider': 'github-orders'},
        putCount: 0,
        getCount: 0,
        previewCount: 0,
        forcePutError: 0,
      };
      const origFetch = window.fetch;
      window.fetch = async (url, init = {}) => {
        const u = String(url);
        const method = String(init.method || 'GET').toUpperCase();
        const st = window.__cap1263;
        const buildCatalog = (en, provs, extra = {}) => ({
          contract_version: 1,
          revision: st.revision,
          mode: 'workspace',
          zone: 'secure',
          workspace_id: 'nerv',
          granted_permissions: ['repository.read', 'pull_request.write'],
          features: [
            {
              id: 'repo', version: '1.0.0', order: 10, configurable: true, ui_extension_ids: [],
              permissions: ['repository.read'],
              desired_state: en.repo ? 'enabled' : 'disabled',
              effective_state: en.repo ? 'enabled' : 'disabled',
              reasons: [],
            },
            {
              id: 'seats', version: '1.0.0', order: 20, configurable: true, ui_extension_ids: ['seats'],
              permissions: [],
              desired_state: en.seats ? 'enabled' : 'disabled',
              effective_state: en.seats ? 'enabled' : 'disabled',
              reasons: [],
            },
            {
              id: 'connector', version: '1.0.0', order: 30, configurable: true, ui_extension_ids: [],
              permissions: ['pull_request.write'],
              providers: [
                {id: 'github-orders', label: 'GitHub', capabilities: ['pr.provider']},
                {id: 'gitlab-orders', label: 'GitLab', capabilities: ['pr.provider']},
              ],
              current_providers: {...provs},
              desired_state: en.connector ? 'enabled' : 'disabled',
              effective_state: en.connector ? 'enabled' : 'disabled',
              reasons: [],
            },
            {
              id: 'stages', version: '1.0.0', order: 40, configurable: true, ui_extension_ids: ['releases'],
              permissions: [],
              desired_state: en.stages ? 'enabled' : 'disabled',
              effective_state: en.stages ? 'enabled' : 'disabled',
              reasons: [],
            },
          ],
          ...extra,
        });

        if (/\/api\/capabilities\/preview(\?|$)/.test(u) && method === 'POST') {
          st.previewCount++;
          const body = JSON.parse(String(init.body || '{}'));
          const nextEn = {...st.enabled};
          const nextProvs = {...st.providers};
          for (const [k, v] of Object.entries(body.changes || {})) {
            if (typeof v.enabled === 'boolean') nextEn[k] = v.enabled;
            if (v.providers) Object.assign(nextProvs, v.providers);
          }
          const affected = [];
          const diagnostics = [];
          if (!nextEn.repo && nextEn.stages) {
            affected.push('stages', 'pr', 'backmerge');
            diagnostics.push({
              code: 'missing_capability',
              severity: 'warning',
              feature_id: 'stages',
              capability: 'repository.git',
              candidates: ['github-orders', 'gitlab-orders'],
              message: 'Disabling Git affects PR and back-merge; generic stages remain available.',
            });
          }
          return Response.json(buildCatalog(nextEn, nextProvs, {
            valid: true,
            applied: false,
            affected,
            diagnostics,
          }));
        }

        if (/\/api\/capabilities(\?|$)/.test(u) && method === 'PUT') {
          st.putCount++;
          if (st.forcePutError) {
            const code = st.forcePutError;
            st.forcePutError = 0;
            return new Response(JSON.stringify({error: 'forced error ' + code, code: code === 409 ? 'revision_conflict' : 'err'}), {
              status: code,
              headers: {'Content-Type': 'application/json'},
            });
          }
          const body = JSON.parse(String(init.body || '{}'));
          for (const [k, v] of Object.entries(body.changes || {})) {
            if (typeof v.enabled === 'boolean') st.enabled[k] = v.enabled;
            if (v.providers) Object.assign(st.providers, v.providers);
          }
          st.revision = 'rev-' + (st.putCount + 1);
          return Response.json(buildCatalog(st.enabled, st.providers, {
            valid: true,
            applied: true,
            affected: [],
            diagnostics: [],
          }));
        }

        if (/\/api\/capabilities(\?|$)/.test(u) && method === 'GET') {
          st.getCount++;
          return Response.json(buildCatalog(st.enabled, st.providers));
        }

        return origFetch(url, init);
      };
    });

    // 1. Navigate to /settings -> verify capabilities panel renders allowed features, permissions, provider select (no code-install UI)
    await page.evaluate(() => NervConsole.go('/settings'));
    await page.waitForSelector('#settings-capabilities-panel .settings-cap-card[data-feature-id="repo"]', {timeout: 15000});

    const featureIds = await page.evaluate(() =>
      Array.from(document.querySelectorAll('#settings-cap-list .settings-cap-card')).map(el => el.dataset.featureId)
    );
    assert.deepEqual(featureIds, ['repo', 'seats', 'connector', 'stages']);
    assert.equal(await page.locator('#settings-capabilities-panel input[type="file"]').count(), 0, 'must NOT include user code/plugin upload UI');

    // 2. Disable Git (repo) -> must preview impact on PR/backmerge + generic-stage preservation note, WITHOUT saving or cascading stages toggle!
    await page.evaluate(() => {
      const sw = document.getElementById('settings-cap-toggle-repo');
      sw.selected = false;
      sw.dispatchEvent(new Event('change', {bubbles: true}));
    });
    await page.waitForSelector('#settings-cap-preview-panel', {timeout: 10000});
    await page.waitForSelector('#settings-cap-affected', {timeout: 5000});
    await page.waitForSelector('#settings-cap-generic-preserved-note', {timeout: 5000});

    assert.equal(await page.evaluate(() => window.__cap1263.putCount), 0, 'must NOT save before user confirmation');
    const stagesStillOn = await page.evaluate(() => Boolean(document.getElementById('settings-cap-toggle-stages')?.selected));
    assert.equal(stagesStillOn, true, 'must NOT auto-cascade-disable stages');

    if (capture && CAPTURE_DIR) {
      await page.locator('#settings-capabilities-panel').scrollIntoViewIfNeeded();
      await page.screenshot({path: path.join(CAPTURE_DIR, `settings-cap-1263-preview-${width}-${lang}.png`), fullPage: false});
    }

    // 3. Cancel -> discards draft & re-fetches catalog, protecting existing settings
    const getsBeforeCancel = await page.evaluate(() => window.__cap1263.getCount);
    await page.click('#settings-cap-cancel-btn');
    await page.waitForFunction(() => !document.getElementById('settings-cap-preview-panel'), {timeout: 10000});
    assert.ok(await page.evaluate((g) => window.__cap1263.getCount > g, getsBeforeCancel), 'cancel must re-fetch catalog');
    assert.equal(await page.evaluate(() => Boolean(document.getElementById('settings-cap-toggle-repo')?.selected)), true, 'repo toggle restored');

    // 4. Multi-provider swap (github-orders -> gitlab-orders) + disable stages -> Confirm & Apply -> updates NervExtensionRegistry live!
    await page.evaluate(() => {
      const sel = document.getElementById('settings-cap-provider-connector-pr_provider');
      sel.value = 'gitlab-orders';
      sel.dispatchEvent(new Event('change', {bubbles: true}));
      const stSw = document.getElementById('settings-cap-toggle-stages');
      stSw.selected = false;
      stSw.dispatchEvent(new Event('change', {bubbles: true}));
    });
    await page.waitForSelector('#settings-cap-apply-btn:not([disabled])', {timeout: 10000});
    await page.click('#settings-cap-apply-btn');
    await page.waitForSelector('#settings-cap-notice', {timeout: 10000});
    assert.equal(await page.evaluate(() => window.__cap1263.providers['pr.provider']), 'gitlab-orders', 'provider swapped to gitlab-orders');
    assert.equal(await page.evaluate(() => NervExtensionRegistry.isPluginEnabled('releases')), false, 'disabling stages disables releases extension in registry');

    // 5. Re-enable / re-register stages -> restores releases extension in NervExtensionRegistry!
    await page.evaluate(() => {
      const stSw = document.getElementById('settings-cap-toggle-stages');
      stSw.selected = true;
      stSw.dispatchEvent(new Event('change', {bubbles: true}));
    });
    await page.waitForSelector('#settings-cap-apply-btn:not([disabled])', {timeout: 10000});
    await page.click('#settings-cap-apply-btn');
    await page.waitForFunction(() => NervExtensionRegistry.isPluginEnabled('releases') === true, {timeout: 10000});

    // 6. Error recovery: 409 conflict & 403 permission revoked must show alert, re-fetch catalog, and protect existing config
    for (const errStatus of [409, 403, 500]) {
      const getsBefore = await page.evaluate(() => window.__cap1263.getCount);
      await page.evaluate((code) => {
        window.__cap1263.forcePutError = code;
        const sw = document.getElementById('settings-cap-toggle-seats');
        sw.selected = false;
        sw.dispatchEvent(new Event('change', {bubbles: true}));
      }, errStatus);
      await page.waitForSelector('#settings-cap-apply-btn:not([disabled])', {timeout: 10000});
      await page.click('#settings-cap-apply-btn');
      await page.waitForSelector('#settings-cap-error', {timeout: 10000});
      assert.ok(await page.evaluate((g) => window.__cap1263.getCount > g, getsBefore), `HTTP ${errStatus} must re-fetch catalog`);
      assert.equal(await page.evaluate(() => Boolean(document.getElementById('settings-cap-toggle-seats')?.selected)), true, `HTTP ${errStatus} must protect existing config`);
    }
  } finally {
    await page.close();
  }
}

(async () => {
  const browser = await chromium.launch({headless: true});
  try {
    await verifySettingsCapabilities(browser, {width: 1440, lang: 'ko', capture: true});
    await verifySettingsCapabilities(browser, {width: 390, lang: 'ko', capture: true});
    await verifySettingsCapabilities(browser, {width: 1440, lang: 'en', capture: false});
    console.log('PASS: settings-capabilities-browser (1440/390, KO/EN, Git impact, provider swap, re-register, 409/403/500 recovery)');
  } finally {
    await browser.close();
  }
})();
