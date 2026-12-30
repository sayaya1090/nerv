'use strict';

const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require('playwright');
const { open } = require('./demo-page.cjs');

const CAPTURE_DIR = process.env.CAPTURE_DIR || '';

async function verifyViewport(browser, width) {
  const page = await open(browser, width);
  try {
    // 1. Navigate to /dashboard first
    await page.evaluate(() => {
      const el = document.querySelector('.dest[href$="/dashboard"]');
      if (el) el.click();
    });
    await page.locator('.dash [data-dash-slot="extensions"]').waitFor({ state: 'attached', timeout: 10000 });

    // 2. Dynamically register a mock feature plugin without modifying 05-core-routing-nav.js
    await page.evaluate(() => {
      window.NervExtensions.registerPlugin({
        id: 'example.notifications',
        order: 70,
        depends_on: ['repo'],
        permissions: [],
        extension_points: ['route', 'menu', 'dashboard_widget', 'onboarding'],
        route: {
          path: '/plugins/notifications',
          prefixes: ['/plugins/notifications'],
          fallbackNotice: 'Notifications feature plugin is disabled.',
          render: (viewEl) => {
            const box = document.createElement('section');
            box.dataset.mockPluginScreen = 'example.notifications';
            box.textContent = 'Mock Notifications Plugin Screen';
            viewEl.append(box);
          }
        },
        menu: {
          id: 'example.notifications',
          path: '/plugins/notifications',
          title: '알림 센터',
          shortTitle: '알림',
          railGroup: 'workflow',
          injectIfMissing: true,
          order: 70
        },
        dashboardWidgets: [{
          id: 'notifications-summary',
          slot: 'extensions',
          order: 10,
          render: (host) => {
            const p = document.createElement('p');
            p.dataset.mockPluginWidget = 'notifications-summary';
            p.textContent = 'Unread alerts: 2';
            host.append(p);
          }
        }]
      });
    });

    // 3. Verify menu item in #railNav / #railBar AND dashboard widget in [data-dash-slot="extensions"]
    const navSelector = width <= 680
      ? '#railBar [data-guide-menu="example.notifications"]'
      : '#railNav [data-guide-menu="example.notifications"]';
    await page.locator(navSelector).waitFor({ state: 'visible', timeout: 10000 });
    await page.locator('[data-dash-slot="extensions"] [data-mock-plugin-widget="notifications-summary"]').waitFor({ state: 'visible', timeout: 10000 });

    // 4. Navigate to mock plugin route via menu click
    await page.locator(navSelector).click();
    await page.locator('[data-mock-plugin-screen="example.notifications"]').waitFor({ state: 'visible', timeout: 10000 });

    // 5. Disable mock plugin -> menu removed, direct route renders safe fallback screen
    await page.evaluate(() => {
      window.NervExtensions.setPluginEnabled('example.notifications', false);
    });
    await page.locator('[data-plugin-disabled-fallback="example.notifications"]').waitFor({ state: 'visible', timeout: 10000 });
    assert.equal(await page.locator(navSelector).count(), 0, 'disabled plugin must be removed from navigation');

    // 6. Return to dashboard via fallback CTA -> widget slot no longer renders disabled plugin widget
    await page.locator('[data-plugin-disabled-fallback="example.notifications"] md-outlined-button').click();
    await page.locator('.dash').waitFor({ state: 'visible', timeout: 10000 });
    assert.equal(await page.locator('[data-mock-plugin-widget="notifications-summary"]').count(), 0, 'disabled plugin widget must be excluded from dashboard slot');

    // Cleanup mock plugin
    await page.evaluate(() => window.NervExtensions.unregisterPlugin('example.notifications'));

    // 7. CASE-NERV-1266: Duplicate built-in ID registration must be rejected & preserve builtin=true
    const dupCheck = await page.evaluate(() => {
      let threw = false;
      try { window.NervExtensions.registerPlugin({ id: 'cases', builtin: false }); } catch { threw = true; }
      return { threw, builtin: window.NervExtensions.getPlugin('cases')?.builtin };
    });
    assert.equal(dupCheck.threw, true, 'duplicate cases registration must throw');
    assert.equal(dupCheck.builtin, true, 'built-in cases must remain builtin=true');

    // 8. CASE-NERV-1266: Exact flow query key parsing (?flow, ?flow=abc -> dashboard; ?workflow=abc -> cases)
    const flowCheck = await page.evaluate(() => {
      const m = [
        { id: 'dashboard', path: '/dashboard', title: 'Dashboard' },
        { id: 'cases', path: '/work', title: 'Work' }
      ];
      return {
        bareFlow: window.NervExtensions.matchRoute('/work/runs', m, '?flow')?.id,
        valFlow: window.NervExtensions.matchRoute('/work/runs', m, '?flow=abc')?.id,
        workflow: window.NervExtensions.matchRoute('/work/runs', m, '?workflow=abc')?.id
      };
    });
    assert.equal(flowCheck.bareFlow, 'dashboard');
    assert.equal(flowCheck.valFlow, 'dashboard');
    assert.equal(flowCheck.workflow, 'cases');

    // 9. CASE-NERV-1266: Companion subtabs respect NervExtensionRegistry disable/re-enable without duplicates
    await page.evaluate(() => NervConsole.go('/companions'));
    await page.waitForSelector('#companion-subtabs md-primary-tab[data-companion-tab="cost"]', { timeout: 10000 });
    await page.evaluate(() => window.NervExtensions.setPluginEnabled('cost', false));
    await page.waitForFunction(() => !document.querySelector('#companion-subtabs md-primary-tab[data-companion-tab="cost"]'), { timeout: 10000 });
    await page.evaluate(() => window.NervExtensions.setPluginEnabled('cost', true));
    await page.waitForSelector('#companion-subtabs md-primary-tab[data-companion-tab="cost"]', { timeout: 10000 });
    assert.equal(await page.locator('#companion-subtabs md-primary-tab[data-companion-tab="cost"]').count(), 1, 're-enabled cost subtab must not duplicate');

    // 10. CASE-NERV-1266: Unregistering built-in hub on open /hub clears content, shows unregistered fallback, does NOT resurrect in nav, and re-registering restores cleanly
    await page.evaluate(() => NervConsole.go('/hub'));
    await page.waitForSelector('#nerv-view', { timeout: 10000 });
    const hubNavSel = width <= 680 ? '#railBar [data-guide-menu="hub"]' : '#railNav [data-guide-menu="hub"]';
    await page.evaluate(() => {
      window.NervExtensions.setPluginEnabled('hub', false);
      window.NervExtensions.unregisterPlugin('hub');
    });
    await page.locator('[data-plugin-disabled-fallback="hub"][data-plugin-fallback-state="unregistered"]').waitFor({ state: 'visible', timeout: 10000 });
    assert.equal(await page.locator(hubNavSel).count(), 0, 'unregistered hub must NOT resurrect in navigation');

    if (CAPTURE_DIR) {
      await page.screenshot({ path: path.join(CAPTURE_DIR, `ext-1266-unregistered-${width}.png`), fullPage: false });
    }

    // Re-register hub -> restored in navigation without duplicates
    await page.evaluate(() => {
      window.NervExtensions.registerPlugin({
        id: 'hub', builtin: true, order: 50,
        extension_points: ['route', 'menu'],
        route: { path: '/hub', prefixes: ['/hub'], detailExtractor: (p, dec) => p.startsWith('/hub/') ? dec(p.slice(5)) : '' },
        menu: { id: 'hub', path: '/hub', title: 'Artifact Hub', railGroup: 'workflow', order: 50 }
      });
    });
    await page.locator(hubNavSel).waitFor({ state: 'visible', timeout: 10000 });
    assert.equal(await page.locator(hubNavSel).count(), 1, 're-registered hub must not duplicate in navigation');

    console.log(`PASS extension registry browser test (${width}px)`);
  } finally {
    await page.close();
  }
}

(async () => {
  const browser = await chromium.launch();
  try {
    await verifyViewport(browser, 1440);
    await verifyViewport(browser, 390);
  } finally {
    await browser.close();
  }
})();
