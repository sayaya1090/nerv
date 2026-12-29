'use strict';

const assert = require('node:assert/strict');
const { chromium } = require('playwright');
const { open } = require('./demo-page.cjs');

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

    // Cleanup
    await page.evaluate(() => window.NervExtensions.unregisterPlugin('example.notifications'));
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
