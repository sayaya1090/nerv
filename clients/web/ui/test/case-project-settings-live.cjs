// Started by TestCaseProjectSettingsHTTP with a temporary local server.
const { chromium } = require('playwright');
const fs = require('node:fs');
const path = require('node:path');
const origin = new URL(process.argv[2]);
if (origin.hostname !== '127.0.0.1') throw new Error('local fixture required');

(async () => {
  const chrome = process.env.CHROME_BIN || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome';
  const browser = await chromium.launch(fs.existsSync(chrome) ? { executablePath: chrome } : {});
  try {
    const page = await browser.newPage({ viewport: { width: 390, height: 820 } });
    page.setDefaultTimeout(6000);
    await page.goto(origin.href);
    await page.addStyleTag({ path: path.resolve(__dirname, '../shell-ui/src/main/webapp/css/37-case-project-settings.css') });
    await page.addScriptTag({ path: path.resolve(__dirname, '../shell-ui/src/main/webapp/js/16c-case-project-settings.js') });
    await page.evaluate(() => {
      window.request = async (url, options = {}) => {
        const headers = { ...options.headers, Authorization: 'Bearer manager', 'X-Nerv-Workspace': 'team' };
        const response = await fetch(url, { ...options, headers });
        if (!response.ok) throw new Error(await response.text());
        return response.json();
      };
      window.__nervCaseProjectSettings.mountCaseProjectSettings(document.querySelector('main'), 'CASE-1336',
        { zone: 'secure', workspaceId: 'team', canManage: true });
    });
    for (const action of ['approve', 'apply', 'revoke']) {
      const button = page.locator('[data-cps-action="' + action + '"]');
      await button.waitFor();
      if (await page.evaluate(() => document.documentElement.scrollWidth > innerWidth + 1)) {
        throw new Error("settings panel overflows the mobile viewport at " + action);
      }
      await page.locator('[data-cps-input="' + (action === 'revoke' ? 'grant' : 'decision') + '-reason"]').fill('fixture review');
      const response = page.waitForResponse(r => r.request().method() === 'POST');
      await button.click();
      const result = await response;
      if (!result.ok()) throw new Error(await result.text());
      await button.waitFor({ state: 'detached' });
    }
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
