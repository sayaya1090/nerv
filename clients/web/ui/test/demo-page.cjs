'use strict';

const fs = require('node:fs');
const path = require('node:path');

const root = path.resolve(__dirname, '../build/console');
const origin = 'http://127.0.0.1:19006';

// Serve the production bundle with the demo API, without demo-specific styles.
async function open(browser, width, {beforeLogin} = {}) {
  const page = await browser.newPage({viewport: {width, height: 812}, locale: 'ko-KR', hasTouch: true, reducedMotion: 'reduce'});
  page.setDefaultTimeout(10000);
  await page.route('**/*', route => {
    const url = new URL(route.request().url());
    if (url.origin !== origin) return route.abort();
    if (url.pathname === '/demo-mock.js') return route.fulfill({path: path.resolve(__dirname, '../demo/demo-mock.js')});
    const file = path.join(root, url.pathname);
    if (fs.existsSync(file) && fs.statSync(file).isFile()) return route.fulfill({path: file});
    const body = fs.readFileSync(path.join(root, 'index.html'), 'utf8')
      .replace('<script defer src="/console.js">', '<script src="/demo-mock.js"></script>$&');
    return route.fulfill({contentType: 'text/html', body});
  });
  await page.goto(origin + '/cases');
  if (beforeLogin) await beforeLogin(page);
  await page.getByText('관리자로 체험', {exact: true}).click();
  await page.locator('#demo-banner').evaluate(el => el.remove());
  await page.locator('.case-board').waitFor();
  return page;
}

module.exports = {open};
