'use strict';

// The demo has no native CLI. Supply a scoped read response only.
module.exports = async function checkSeatMemory(browser, url) {
  for (const [locale, width, provider, runtime] of [
    ['ko-KR', 360, 'codex', 'enabled'], ['en-US', 1440, 'agy', '']
  ]) {
    const page = await browser.newPage({locale, viewport: {width, height: 850}});
    try {
      await page.goto(url);
      await page.getByText('관리자로 체험', {exact: true}).click();
      await page.locator('.dash-actions').waitFor();
      await page.evaluate(({provider, runtime}) => {
        const original = window.fetch;
        window.fetch = async (input, init) => {
          const res = await original(input, init);
          const path = new URL(input.url || input, location.href).pathname;
          if (!path.endsWith('/api/seats') || !res.ok) return res;
          const data = await res.json();
          data.can_manage_workspace_seats = true;
          data.seat_memory = {'orders-api': {provider, runtime, enabled:true,
            native: provider === 'codex', status:'configured', preference:'tests',
            summary:runtime?'absent':'', checked_at:runtime?'2026-12-28T03:15:00Z':''}};
          return Response.json(data);
        };
        window.NervConsole.go('/companions/orders-api');
      }, {provider, runtime});
      await page.locator('#seat-tab-memory').click();
      const strings = require('../seats-ui/src/main/i18n/language.' + locale.split('-')[0] + '.json');
      const panel = page.locator('[data-seat-hub-panel="memory"]');
      for (const key of ['configured', 'tests', provider, 'disable', 'delete', ...(runtime ? [runtime, 'native_off','summary_absent','checked'] : [])]) {
        await panel.getByText(strings['seats.memory.' + key], {exact:true}).first().waitFor({timeout:5000});
      }
      console.log('PASS companion memory', provider, locale, width);
    } finally {
      await page.close();
    }
  }
};
