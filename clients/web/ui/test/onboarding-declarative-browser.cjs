'use strict';

// Run after assembleConsole with Playwright Chromium. Verifies #1221 declarative onboarding wizard across modes, viewports, KO/EN, and v1/legacy responses.
const assert = require('node:assert/strict');
const path = require('node:path');
const {chromium} = require('playwright');
const {open} = require('./demo-page.cjs');

const CAPTURE_DIR = process.env.CAPTURE_DIR || '';

async function verifyWizard(browser, {width, lang, capture}) {
  const page = await open(browser, width);
  try {
    if (lang === 'en') await page.evaluate(() => NervConsole.setLang('en'));

    // Intercept both /api/workspaces/provision and /api/setup/apply to inspect v1 payloads and test v1 readiness + legacy server block
    await page.evaluate(() => {
      window.__lastProvisionPayloads = [];
      window.__lastSetupApplyPayloads = [];
      window.__provisionResponseMode = 'v1_blocked';
      window.__setupApplyResponseMode = 'v1_blocked';
      const origFetch = window.fetch;
      window.fetch = async (url, init) => {
        const u = String(url);
        if (/\/api\/setup\/unlock(\?|$)/.test(u)) {
          return Response.json({setup_token: 'demo-setup-tok'});
        }
        if (/\/api\/workspaces\/provision(\?|$)/.test(u) || /\/api\/setup\/apply(\?|$)/.test(u)) {
          const isSetupApply = /\/api\/setup\/apply(\?|$)/.test(u);
          const body = JSON.parse(String(init?.body || '{}'));
          if (isSetupApply) window.__lastSetupApplyPayloads.push(body);
          else window.__lastProvisionPayloads.push(body);
          const mode = isSetupApply ? window.__setupApplyResponseMode : window.__provisionResponseMode;
          if (mode === 'legacy') {
            return Response.json({dry_run: true, valid: true, workspace_id: body.workspace?.workspace_id || 'team', checks: []});
          }
          const isReady = mode === 'v1_ready';
          return Response.json({
            onboarding_version: 1,
            dry_run: Boolean(body.dry_run),
            workspace_id: body.workspace?.workspace_id || 'team',
            valid: true,
            checks: [{id: 'workspace:' + (body.workspace?.workspace_id || 'team'), ok: true, detail: 'OK'}],
            readiness: Array.isArray(body.stages) && body.stages.length > 0 ? (isReady ? 'ready' : 'blocked') : 'not_applicable',
            stage_results: Array.isArray(body.stages) && body.stages.length > 0 ? [{
              project_id: body.stages[0].project_id,
              readiness: isReady ? 'ready' : 'blocked',
              approved_runner_ids: [],
              diagnostics: isReady
                ? [{code: 'ok', status: 'pass', field: 'stages[0].back_merge_mode', detail: 'OK'}]
                : [{code: 'required_check_missing', status: 'fail', field: 'stages[0].back_merge_check', detail: 'Required check missing'}],
            }] : [],
          });
        }
        return origFetch(url, init);
      };
    });

    // 1. /onboarding checklist
    await page.evaluate(() => NervConsole.go('/onboarding'));
    await page.waitForSelector('#onboarding-page', {timeout: 15000});
    if (capture && CAPTURE_DIR) {
      await page.screenshot({path: path.join(CAPTURE_DIR, `onboarding-1221-after-checklist-${width}-${lang}.png`), fullPage: false});
    }

    // 2. /workspaces/new -> workspace mode (4 modules) + keyboard toggle + skip + review v1 payload
    await page.evaluate(() => NervConsole.go('/workspaces/new'));
    await page.waitForSelector('#nerv-provision-overlay', {timeout: 15000});
    await page.locator('#prov-ws-id input').fill('team-demo');
    await page.click('#provision-next-btn');
    await page.waitForSelector('#provision-modules-grid', {timeout: 10000});

    const visibleModules = await page.evaluate(() =>
      Array.from(document.querySelectorAll('.provision-module-card'))
        .filter(el => !el.hidden)
        .map(el => el.dataset.module)
    );
    assert.deepEqual(visibleModules, ['repo', 'seats', 'connector', 'stages'], 'workspace mode must show 4 modules in declarative order');

    if (capture && CAPTURE_DIR) {
      await page.screenshot({path: path.join(CAPTURE_DIR, `onboarding-1221-after-modules-${width}-${lang}.png`), fullPage: false});
    }

    // Keyboard toggle on stages card (focus + Space)
    const stagesCard = page.locator('.provision-module-card[data-module="stages"]');
    await stagesCard.focus();
    await page.keyboard.press('Space');
    assert.equal(await stagesCard.evaluate(el => el.classList.contains('is-selected')), true, 'Space key must toggle stages card');

    // Deselect repo & seats via click so only stages is selected, then verify next -> back -> re-enter -> review parity
    await page.click('.provision-module-card[data-module="repo"]');
    await page.click('.provision-module-card[data-module="seats"]');
    await page.click('#provision-next-btn'); // -> stages
    await page.evaluate(() => {
      const kind = document.querySelector('#prov-stage-kind');
      if (kind) {
        kind.value = 'generic';
        kind.setAttribute('value', 'generic');
        kind.dispatchEvent(new Event('change', {bubbles: true}));
      }
    });
    await page.locator('#prov-stage-staging input').fill('staging');
    await page.evaluate(() => {
      const pr = document.querySelector('#prov-stage-pr-0');
      if (pr) {
        pr.value = 'forbidden';
        pr.setAttribute('value', 'forbidden');
        pr.dispatchEvent(new Event('change', {bubbles: true}));
      }
      const bm = document.querySelector('#prov-stage-bm-mode-0');
      if (bm) {
        bm.value = 'disabled';
        bm.setAttribute('value', 'disabled');
        bm.dispatchEvent(new Event('change', {bubbles: true}));
      }
    });
    await page.click('#provision-prev-btn'); // back -> modules
    await page.waitForSelector('#provision-modules-grid', {timeout: 10000});
    assert.equal(await stagesCard.evaluate(el => el.classList.contains('is-selected')), true, 'back navigation must preserve selected stages module');
    await page.click('#provision-next-btn'); // re-enter -> stages
    assert.equal(await page.locator('#prov-stage-staging input').inputValue(), 'staging', 're-entering stages must preserve user input');
    await page.click('#provision-next-btn'); // -> review (triggers v1 dry_run)
    await page.waitForSelector('#provision-verify-banner.is-ok', {timeout: 10000});

    const v1Payload = await page.evaluate(() => window.__lastProvisionPayloads.at(-1));
    assert.equal(v1Payload.onboarding_version, 1);
    assert.equal(v1Payload.dry_run, true);
    assert.equal('repos' in v1Payload, false, 'deselected repo must be omitted from payload');
    assert.equal('seats' in v1Payload, false, 'deselected seats must be omitted from payload');
    assert.equal(v1Payload.stages.length, 1);
    assert.equal(v1Payload.stages[0].pr_usage, 'forbidden');
    assert.equal(v1Payload.stages[0].back_merge_mode, 'disabled');
    // Apply button must remain enabled even when readiness=blocked (valid=true)
    assert.equal(await page.locator('#provision-apply-btn').evaluate(el => Boolean(el.disabled)), false);

    if (capture && CAPTURE_DIR) {
      await page.screenshot({path: path.join(CAPTURE_DIR, `onboarding-1221-after-review-${width}-${lang}.png`), fullPage: false});
    }

    // 3. Switch to legacy server response and re-verify -> apply must be blocked!
    await page.evaluate(() => { window.__provisionResponseMode = 'legacy'; });
    await page.click('#provision-dry-run-btn');
    await page.waitForSelector('#provision-verify-banner.is-fail, #provision-verify-banner.is-legacy_blocked', {timeout: 10000});
    assert.equal(await page.locator('#provision-apply-btn').evaluate(el => Boolean(el.disabled)), true, 'legacy server without onboarding_version=1 must block saving v1 stage policies');

    // 4. Join cluster mode (?mode=join) -> only 2 modules (repo, seats), automation group hidden
    await page.evaluate(() => NervConsole.go('/workspaces/new?mode=join'));
    await page.waitForSelector('#nerv-provision-overlay', {timeout: 15000});
    await page.locator('#prov-join-url input').fill('https://peer.local:9443');
    await page.locator('#prov-join-project input').fill('shared-ws');
    await page.locator('#prov-join-token input').fill('tok-123');
    await page.click('#provision-next-btn');
    await page.waitForSelector('#provision-modules-grid', {timeout: 10000});

    const joinModules = await page.evaluate(() =>
      Array.from(document.querySelectorAll('.provision-module-card'))
        .filter(el => !el.hidden)
        .map(el => el.dataset.module)
    );
    assert.deepEqual(joinModules, ['repo', 'seats'], 'join_cluster mode must show only 2 modules');

    // 5. Initial setup mode (/setup -> POST /api/setup/apply): 6 modules + v1 dry_run + legacy block + v1 save
    await page.evaluate(() => {
      document.getElementById('nerv-provision-overlay')?.remove();
      document.body.classList.remove('provision-open');
      NervConsole.go('/setup');
    });
    await page.waitForFunction(() => document.getElementById('nerv-provision-overlay')?.dataset?.mode === 'initial', null, {timeout: 15000});
    const unlockInput = page.locator('#setup-unlock-token input');
    if (await unlockInput.isVisible({timeout: 1500}).catch(() => false)) {
      await unlockInput.fill('demo-setup-tok');
      await page.click('#setup-unlock-btn');
      await page.waitForTimeout(150);
    }
    const standaloneBtn = page.locator('#prov-start-mode-standalone');
    if (await standaloneBtn.isVisible({timeout: 1500}).catch(() => false)) {
      await standaloneBtn.click();
    }
    // Advance through initial core steps (agent/node/workspace) to modules step
    for (let i = 0; i < 6; i++) {
      if (await page.locator('#provision-modules-grid').isVisible().catch(() => false)) break;
      const dockCollapse = page.locator('#dock-collapse');
      if (width <= 760 && await page.locator('#agent-dock[data-dock-state="open"]').count()) {
        if (await dockCollapse.isVisible().catch(() => false)) await dockCollapse.click();
      }
      const wsInput = page.locator('#prov-ws-id input');
      if (await wsInput.isVisible().catch(() => false)) await wsInput.fill('init-ws');
      const nextBtn = page.locator('#provision-next-btn');
      if (await nextBtn.isVisible().catch(() => false)) await nextBtn.click();
      await page.waitForTimeout(150);
    }
    await page.waitForSelector('#provision-modules-grid', {timeout: 10000});
    const initialModules = await page.evaluate(() =>
      Array.from(document.querySelectorAll('.provision-module-card'))
        .filter(el => !el.hidden)
        .map(el => el.dataset.module)
    );
    assert.deepEqual(initialModules, ['repo', 'seats', 'connector', 'stages', 'endpoint', 'vault'], 'initial mode must show all 6 modules in declarative order');

    // Select stages only (deselect repo & seats) -> stages -> review (POST /api/setup/apply v1 dry_run)
    for (const [mod, want] of [['repo', false], ['seats', false], ['stages', true]]) {
      const card = page.locator(`.provision-module-card[data-module="${mod}"]`);
      const sel = await card.evaluate(el => el.classList.contains('is-selected'));
      if (sel !== want) await card.click();
    }
    await page.click('#provision-next-btn'); // -> stages
    await page.evaluate(() => {
      const kind = document.querySelector('#prov-stage-kind');
      if (kind) {
        kind.value = 'generic';
        kind.setAttribute('value', 'generic');
        kind.dispatchEvent(new Event('change', {bubbles: true}));
      }
    });
    await page.locator('#prov-stage-staging input').fill('staging');
    await page.evaluate(() => {
      const pr = document.querySelector('#prov-stage-pr-0');
      if (pr) {
        pr.value = 'forbidden';
        pr.setAttribute('value', 'forbidden');
        pr.dispatchEvent(new Event('change', {bubbles: true}));
      }
      const bm = document.querySelector('#prov-stage-bm-mode-0');
      if (bm) {
        bm.value = 'disabled';
        bm.setAttribute('value', 'disabled');
        bm.dispatchEvent(new Event('change', {bubbles: true}));
      }
    });
    await page.click('#provision-next-btn'); // -> review
    await page.waitForSelector('#provision-verify-banner.is-ok', {timeout: 10000});

    const setupDry = await page.evaluate(() => window.__lastSetupApplyPayloads.at(-1));
    assert.ok(setupDry, 'expected POST /api/setup/apply dry_run payload');
    assert.equal(setupDry.onboarding_version, 1);
    assert.equal(setupDry.dry_run, true);
    assert.equal('repos' in setupDry, false, 'deselected repo must be omitted from /api/setup/apply');
    assert.equal('seats' in setupDry, false, 'deselected seats must be omitted from /api/setup/apply');
    assert.equal('endpoints' in setupDry, false, 'deselected endpoints must be omitted from /api/setup/apply');
    assert.equal('vaults' in setupDry, false, 'deselected vaults must be omitted from /api/setup/apply');
    assert.equal(setupDry.stages.length, 1);
    assert.equal(await page.locator('#provision-apply-btn').evaluate(el => Boolean(el.disabled)), false);

    // Legacy server response on /api/setup/apply must block saving v1 stage policies
    await page.evaluate(() => { window.__setupApplyResponseMode = 'legacy'; });
    await page.click('#provision-dry-run-btn');
    await page.waitForSelector('#provision-verify-banner.is-fail, #provision-verify-banner.is-legacy_blocked', {timeout: 10000});
    assert.equal(await page.locator('#provision-apply-btn').evaluate(el => Boolean(el.disabled)), true, 'legacy /api/setup/apply must block saving v1 stage policies');

    // Switch back to v1_ready -> re-verify -> save (dry_run=false)
    await page.evaluate(() => { window.__setupApplyResponseMode = 'v1_ready'; });
    await page.click('#provision-dry-run-btn');
    await page.waitForSelector('#provision-verify-banner.is-ok', {timeout: 10000});
    await page.click('#provision-apply-btn');
    await page.waitForFunction(() => window.__lastSetupApplyPayloads.some(p => p.dry_run === false), null, {timeout: 10000});
    const setupSave = await page.evaluate(() => window.__lastSetupApplyPayloads.find(p => p.dry_run === false));
    assert.equal(setupSave.onboarding_version, 1);
    assert.equal(setupSave.dry_run, false);
    assert.equal(setupSave.stages.length, 1);

    console.log(`PASS CASE-NERV-1221 browser ${width}px ${lang} (workspace+join+initial /api/setup/apply v1 & legacy)`);
  } finally {
    await page.close();
  }
}

(async () => {
  const browser = await chromium.launch();
  try {
    await verifyWizard(browser, {width: 1440, lang: 'ko', capture: true});
    await verifyWizard(browser, {width: 390, lang: 'ko', capture: true});
    await verifyWizard(browser, {width: 1440, lang: 'en', capture: false});
    await verifyWizard(browser, {width: 390, lang: 'en', capture: false});
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
