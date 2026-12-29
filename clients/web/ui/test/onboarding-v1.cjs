'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');

const consoleRoot = path.resolve(__dirname, '../build/console');
const origin = 'http://127.0.0.1:19012';
const shotsDir = process.env.ONBOARDING_V1_SHOTS_DIR || '';

async function createMockPage(browser, { width = 1440, height = 900, lang = 'ko', apiHandlers = {} } = {}) {
  const page = await browser.newPage({
    viewport: { width, height },
    locale: lang === 'en' ? 'en-US' : 'ko-KR',
    reducedMotion: 'reduce',
  });
  page.setDefaultTimeout(12000);
  const pageErrors = [];
  page.on('pageerror', err => pageErrors.push(err.message));

  await page.addInitScript(({ langCode }) => {
    localStorage.setItem('nerv.lang', langCode);
    localStorage.setItem('nerv.zone', 'secure');
  }, { langCode: lang });

  async function loginTo(targetPath) {
    await page.goto(origin + targetPath);
    const tokenInput = page.locator('#token input');
    if (await tokenInput.isVisible({ timeout: 1500 }).catch(() => false)) {
      await tokenInput.fill('nerv_sec_e2e_1203_token');
      await tokenInput.press('Enter');
      await page.locator('#login').waitFor({ state: 'hidden', timeout: 8000 });
    }
  }

  await page.route('**/*', async route => {
    const req = route.request();
    const url = new URL(req.url());
    if (url.origin !== origin) return route.abort();

    const p = url.pathname;
    if (p.startsWith('/api/')) {
      if (apiHandlers[p]) {
        return apiHandlers[p](route, req, url);
      }
      if (p === '/api/auth/options') {
        return route.fulfill({ contentType: 'application/json', body: JSON.stringify({ setup_required: false, local_auth: true }) });
      }
      if (p === '/api/menus') {
        return route.fulfill({
          contentType: 'application/json',
          body: JSON.stringify({
            zone: 'secure',
            manager: true,
            can_operate: true,
            can_switch_zone: true,
            workspace_id: 'nerv',
            workspaces: [{ workspace_id: 'nerv', name: 'NERV' }],
            onboarding: { needs_onboarding: false, repos_count: 2, seats_count: 2, connectors_count: 0, workspaces_count: 1 },
            menus: [
              { id: 'dashboard', title: 'Dashboard', path: '/dashboard' },
              { id: 'cases', title: 'Cases', path: '/work/cases' },
              { id: 'settings', title: 'Settings', path: '/settings' },
            ],
          }),
        });
      }
      if (p === '/api/settings') {
        return route.fulfill({
          contentType: 'application/json',
          body: JSON.stringify({
            repos: { catalog: { path: '~/catalog' }, web: { path: '~/web' } },
            integrations: {},
            workspaces: { nerv: { name: 'NERV' } },
            // Intentionally omit doctor checks to verify "unknown" state
          }),
        });
      }
      if (p === '/api/setup/discover') {
        return route.fulfill({
          contentType: 'application/json',
          body: JSON.stringify({
            harnesses: [{ name: 'codex', installed: true }, { name: 'claude', installed: true }],
            recommended_harness: 'codex',
            existing_seats: [{ seat_id: 'core' }],
          }),
        });
      }
      if (p === '/api/events' || p === '/api/stream') {
        return route.fulfill({ status: 200, contentType: 'text/event-stream', body: '' });
      }
      return route.fulfill({ contentType: 'application/json', body: JSON.stringify({}) });
    }

    const file = path.join(consoleRoot, p === '/' ? 'index.html' : p);
    if (fs.existsSync(file) && fs.statSync(file).isFile()) {
      return route.fulfill({ path: file });
    }
    return route.fulfill({ path: path.join(consoleRoot, 'index.html') });
  });

  return { page, pageErrors, loginTo };
}

async function setSelectValue(page, selector, val) {
  await page.locator(selector).evaluate((el, v) => {
    el.value = v;
    el.setAttribute('value', v);
    el.dispatchEvent(new Event('change', { bubbles: true }));
  }, val);
}

async function fillTextField(page, selector, val) {
  await page.locator(selector).evaluate((el, v) => {
    el.value = v;
    el.dispatchEvent(new Event('input', { bubbles: true }));
    el.dispatchEvent(new Event('change', { bubbles: true }));
  }, val);
}

async function run() {
  const browser = await chromium.launch();
  try {
    // 1. /onboarding checklist: missing doctor -> unknown, separate workspaces & connectors, re-entry
    {
      const { page, pageErrors, loginTo } = await createMockPage(browser, { width: 1440, height: 900, lang: 'ko' });
      await loginTo('/onboarding');
      await page.locator('#onboarding-page').waitFor();
      const doctorRow = page.locator('.onboarding-check-item[data-check-id="doctor"]');
      await doctorRow.waitFor();
      assert.equal(await doctorRow.getAttribute('data-check-state'), 'unknown', 'unreceived doctor must render as unknown');
      assert.equal(await page.locator('.onboarding-check-item[data-check-id="workspaces"]').getAttribute('data-check-state'), 'done');
      assert.equal(await page.locator('.onboarding-check-item[data-check-id="connectors"]').getAttribute('data-check-state'), 'todo');
      assert.equal(await page.locator('.onboarding-release-optional-note').count(), 1);
      if (shotsDir) await page.screenshot({ path: path.join(shotsDir, 'onboarding-v1-checklist-1440-ko.png'), fullPage: true });
      assert.deepEqual(pageErrors, []);
      await page.close();
      console.log('PASS /onboarding checklist unknown doctor + workspace/connector separation');
    }

    // 2. /workspaces/new (4 modules) + multi-stage v1 policy + diagnostics + out-of-order + legacy + 403/429 + identical save payload
    {
      const capturedBodies = [];
      let provisionMode = 'v1_blocked'; // v1_blocked | out_of_order_slow | legacy | err403 | err429 | v1_ready
      let callCount = 0;

      const { page, pageErrors, loginTo } = await createMockPage(browser, {
        width: 1440,
        height: 900,
        lang: 'ko',
        apiHandlers: {
          '/api/workspaces/provision': async (route, req) => {
            const body = JSON.parse(req.postData() || '{}');
            capturedBodies.push(body);
            const myCall = ++callCount;
            if (provisionMode === 'err403') {
              return route.fulfill({ status: 403, contentType: 'application/json', body: JSON.stringify({ error: 'forbidden' }) });
            }
            if (provisionMode === 'err429') {
              return route.fulfill({ status: 429, contentType: 'application/json', body: JSON.stringify({ error: 'rate limited' }) });
            }
            if (provisionMode === 'legacy') {
              return route.fulfill({
                status: 200,
                contentType: 'application/json',
                body: JSON.stringify({ dry_run: body.dry_run, valid: true, workspace_id: body.workspace?.workspace_id, checks: [{ id: 'workspace', ok: true, detail: 'ok' }] }),
              });
            }
            if (provisionMode === 'out_of_order_slow') {
              provisionMode = 'v1_ready';
              await new Promise(r => setTimeout(r, 450));
              return route.fulfill({
                status: 200,
                contentType: 'application/json',
                body: JSON.stringify({
                  onboarding_version: 1,
                  dry_run: true,
                  workspace_id: body.workspace?.workspace_id,
                  valid: false,
                  readiness: 'blocked',
                  checks: [{ id: 'stale', ok: false, detail: `stale response #${myCall}` }],
                  stage_results: [],
                }),
              });
            }
            if (provisionMode === 'v1_ready') {
              return route.fulfill({
                status: 200,
                contentType: 'application/json',
                body: JSON.stringify({
                  onboarding_version: 1,
                  dry_run: body.dry_run,
                  workspace_id: body.workspace?.workspace_id,
                  valid: true,
                  readiness: 'ready',
                  checks: [{ id: 'stage:staging', ok: true, detail: '구성 유효' }],
                  stage_results: [{
                    project_id: 'staging',
                    readiness: 'ready',
                    approved_runner_ids: ['runner-go-test'],
                    diagnostics: [{ code: 'ok', status: 'pass', field: 'stages[0].project_id', detail: '준비 완료' }],
                  }],
                }),
              });
            }
            // Default: v1_blocked (valid=true, readiness=blocked, mixed diagnostics including unsupported_provider & unknown code)
            return route.fulfill({
              status: 200,
              contentType: 'application/json',
              body: JSON.stringify({
                onboarding_version: 1,
                dry_run: body.dry_run,
                workspace_id: body.workspace?.workspace_id,
                valid: true,
                readiness: 'blocked',
                checks: [{ id: 'stage:staging', ok: true, detail: '구성 유효' }],
                stage_results: [
                  {
                    project_id: 'staging',
                    readiness: 'blocked',
                    approved_runner_ids: ['runner-go-test'],
                    diagnostics: [
                      { code: 'required_check_missing', status: 'fail', field: 'stages[0].back_merge_check', detail: '기준 브랜치에 필수 검사가 없습니다.' },
                      { code: 'unsupported_provider', status: 'unknown', field: 'stages[0].ci_connector', detail: '자동 진단 미지원 공급자입니다.' },
                      { code: 'future_custom_code', status: 'pass', field: 'stages[0].default_branch', detail: '미지 코드 상세 설명' },
                    ],
                  },
                ],
              }),
            });
          },
        },
      });

      await loginTo('/workspaces/new');
      await page.locator('#nerv-provision-overlay').waitFor();

      // Step 1: workspace
      await fillTextField(page, '#prov-ws-id', 'team');
      await page.locator('#provision-next-btn').click();

      // Step 2: modules (workspace mode = 4 modules)
      const modCount = await page.locator('#provision-modules-grid .provision-module-card:not([hidden])').count();
      assert.equal(modCount, 4, 'workspace mode must display 4 modules');
      // Disable repo & seats, enable stages only to verify unselected modules are omitted
      await page.locator('.provision-module-card[data-module="repo"]').click();
      await page.locator('.provision-module-card[data-module="seats"]').click();
      await page.locator('.provision-module-card[data-module="stages"]').click();
      await page.locator('#provision-next-btn').click();

      // Step 3: stages — verify NO default selection for pr_usage & back_merge_mode
      assert.equal(await page.locator('#prov-stage-pr-0').evaluate(el => el.value), '', 'pr_usage must have no auto default');
      assert.equal(await page.locator('#prov-stage-bm-mode-0').evaluate(el => el.value), '', 'back_merge_mode must have no auto default');

      // Add a second stage and verify multi-stage + forbidden constraint + reorder
      await fillTextField(page, '#prov-stage-staging', 'staging');
      await setSelectValue(page, '#prov-stage-pr-0', 'allowed');
      await setSelectValue(page, '#prov-stage-bm-mode-0', 'actions');
      await fillTextField(page, '#prov-stage-bm-wf-0', 'back-merge.yml');
      await fillTextField(page, '#prov-stage-bm-ci-0', 'ci.yml');
      await fillTextField(page, '#prov-stage-bm-check-0', 'pr-gate');

      await page.locator('#provision-add-stage-btn').click();
      await fillTextField(page, '#prov-stage-id-1', 'prod');
      await setSelectValue(page, '#prov-stage-pr-1', 'forbidden');
      const bmOptsWhenForbidden = await page.locator('#prov-stage-bm-mode-1 md-select-option').evaluateAll(els => els.map(e => e.getAttribute('value')));
      assert.deepEqual(bmOptsWhenForbidden, ['', 'disabled'], 'forbidden pr_usage must restrict back_merge_mode to disabled');
      await setSelectValue(page, '#prov-stage-bm-mode-1', 'disabled');

      if (shotsDir) await page.screenshot({ path: path.join(shotsDir, 'onboarding-v1-stages-1440-ko.png') });

      // Go to review -> automatic dry-run fires
      await page.locator('#provision-next-btn').click();
      await page.locator('#provision-readiness-box .provision-readiness-card.is-blocked').waitFor();

      // Verify valid=true + readiness=blocked keeps Apply ENABLED!
      assert.equal(await page.locator('#provision-apply-btn').evaluate(el => el.disabled), false, 'external readiness blocked must NOT disable config save');
      assert.equal(await page.locator('.provision-diag-item[data-diag-code="required_check_missing"]').getAttribute('data-diag-status'), 'fail');
      assert.equal(await page.locator('.provision-diag-item[data-diag-code="unsupported_provider"]').getAttribute('data-diag-status'), 'unsupported');
      assert.equal(await page.locator('.provision-diag-item[data-diag-code="future_custom_code"]').getAttribute('data-diag-status'), 'unknown', 'unknown code must never be treated as pass');
      assert.match(await page.locator('.provision-stage-runners-readonly').first().textContent(), /runner-go-test/);

      if (shotsDir) await page.screenshot({ path: path.join(shotsDir, 'onboarding-v1-review-1440-ko.png') });

      // Verify diagnostic jump-to-field navigates directly back to stages[0].back_merge_check
      await page.locator('.provision-diag-item[data-diag-code="required_check_missing"] .provision-diag-goto').click();
      assert.equal(await page.locator('.provision-section[data-section="stages"]').isVisible(), true);
      await page.locator('#provision-next-btn').click();
      await page.locator('#provision-readiness-box .provision-readiness-card').waitFor();

      // Verify dry-run payload contract: onboarding_version=1, unselected modules omitted, inactive fields omitted on prod, no verification_runners
      const lastDry = capturedBodies[capturedBodies.length - 1];
      assert.equal(lastDry.onboarding_version, 1);
      assert.equal(lastDry.dry_run, true);
      assert.equal('repos' in lastDry, false, 'unselected repo module must be omitted');
      assert.equal('seats' in lastDry, false, 'unselected seats module must be omitted');
      assert.equal(lastDry.stages.length, 2);
      assert.equal(lastDry.stages[0].back_merge_method, 'merge');
      assert.equal(lastDry.stages[0].back_merge_check, 'pr-gate');
      assert.equal('back_merge_method' in lastDry.stages[1], false, 'disabled back_merge must omit back_merge_method');
      assert.equal('verification_runners' in lastDry.stages[0], false, 'verification_runners must never be sent');

      // Out-of-order response guard: trigger slow stale dry-run, then immediately trigger fresh ready dry-run
      provisionMode = 'out_of_order_slow';
      await page.locator('#provision-readiness-recheck-btn').click();
      await page.waitForTimeout(40);
      await page.locator('#provision-dry-run-btn').evaluate(el => { el.disabled = false; el.click(); });
      await page.locator('#provision-readiness-box .provision-readiness-card.is-ready').waitFor();
      await page.waitForTimeout(550);
      assert.equal(await page.locator('#provision-readiness-box .provision-readiness-card.is-ready').count(), 1, 'stale slower response must be ignored');

      // Legacy server guard: no onboarding_version blocks v1 stage save
      provisionMode = 'legacy';
      await page.locator('#provision-dry-run-btn').click();
      await page.locator('.provision-readiness-card.is-legacy-blocked').waitFor();
      assert.equal(await page.locator('#provision-apply-btn').evaluate(el => el.disabled), true, 'legacy server must block v1 policy save');

      // HTTP 403 & 429 friendly error handling
      provisionMode = 'err403';
      await page.locator('#provision-dry-run-btn').click();
      await page.waitForFunction(() => document.getElementById('provision-verify-desc')?.textContent?.includes('403'));
      provisionMode = 'err429';
      await page.locator('#provision-dry-run-btn').click();
      await page.waitForFunction(() => document.getElementById('provision-verify-desc')?.textContent?.includes('429'));

      // Ready dry-run -> Apply save -> verify exact same payload except dry_run=false
      provisionMode = 'v1_ready';
      await page.locator('#provision-dry-run-btn').click();
      await page.locator('#provision-readiness-box .provision-readiness-card.is-ready').waitFor();
      const drySnapshot = JSON.parse(JSON.stringify(capturedBodies[capturedBodies.length - 1]));
      await page.locator('#provision-apply-btn').click();
      await page.waitForFunction(() => !document.getElementById('nerv-provision-overlay'));
      const saveSnapshot = JSON.parse(JSON.stringify(capturedBodies[capturedBodies.length - 1]));
      assert.equal(saveSnapshot.dry_run, false);
      assert.deepEqual({ ...saveSnapshot, dry_run: true }, drySnapshot, 'save payload must match dry-run payload exactly');

      assert.deepEqual(pageErrors, []);
      await page.close();
      console.log('PASS /workspaces/new v1 multi-stage, diagnostics, out-of-order, legacy, 403/429, identical save payload');
    }

    // 3. Join cluster (?mode=join): 2 modules only, stages forbidden
    {
      const capturedJoin = [];
      const { page, pageErrors, loginTo } = await createMockPage(browser, {
        width: 390,
        height: 844,
        lang: 'en',
        apiHandlers: {
          '/api/workspaces/provision': async (route, req) => {
            const body = JSON.parse(req.postData() || '{}');
            capturedJoin.push(body);
            return route.fulfill({
              status: 200,
              contentType: 'application/json',
              body: JSON.stringify({
                onboarding_version: 1,
                dry_run: true,
                workspace_id: body.workspace?.workspace_id,
                valid: true,
                readiness: 'not_applicable',
                checks: [{ id: 'join_peer', ok: true, detail: 'ok' }],
                stage_results: [],
              }),
            });
          },
        },
      });
      await loginTo('/workspaces/new?mode=join');
      await page.locator('#nerv-provision-overlay').waitFor();
      await fillTextField(page, '#prov-join-url', 'https://hub.internal:9443');
      await fillTextField(page, '#prov-join-project', 'ws-collab');
      await fillTextField(page, '#prov-join-token', 'ptok_123');
      await page.locator('#provision-next-btn').click();
      const joinModCount = await page.locator('#provision-modules-grid .provision-module-card:not([hidden])').count();
      assert.equal(joinModCount, 2, 'join_cluster mode must show only 2 local modules');
      await page.locator('.provision-module-card[data-module="repo"]').click();
      await page.locator('.provision-module-card[data-module="seats"]').click();
      await page.locator('#provision-next-btn').click();
      await page.locator('#provision-readiness-box .provision-readiness-card.is-not_applicable').waitFor();
      assert.equal('stages' in capturedJoin[0], false, 'join_cluster must never send stages');
      // Zero horizontal overflow on 390px narrow viewport
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1);
      assert.equal(overflow, false, 'narrow 390px viewport must not horizontally overflow');
      if (shotsDir) await page.screenshot({ path: path.join(shotsDir, 'onboarding-v1-join-390-en.png') });
      assert.deepEqual(pageErrors, []);
      await page.close();
      console.log('PASS /workspaces/new?mode=join 2 modules, no stages, 390px EN zero overflow');
    }

    console.log('ALL ONBOARDING V1 PLAYWRIGHT TESTS PASSED');
  } finally {
    await browser.close();
  }
}

run().catch(err => {
  console.error(err);
  process.exit(1);
});
