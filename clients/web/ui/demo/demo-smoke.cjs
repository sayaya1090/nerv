// 정적 데모(build/demo)를 브라우저로 확인합니다. 실제 nerv-web 서버 없이 동작해야 합니다.
// 사용법: node demo/demo-smoke.cjs <데모 URL, 예: http://127.0.0.1:18571/nerv/>
// Playwright는 clients/web/ui/test의 의존성을 사용합니다 (cd test && npm ci).
const {createRequire} = require('node:module');
const {join} = require('node:path');
const {chromium} = createRequire(join(__dirname, '../test/package.json'))('playwright');
const assert = require('node:assert/strict');

async function run() {
  const url = process.argv[2];
  if (!url) throw new Error('usage: demo-smoke.cjs <demo-url>');
  const base = new URL(url).pathname.replace(/\/+$/, '');
  const at = path => new RegExp('^' + base.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + path + '$');
  const browser = await chromium.launch();
  const errors = [];
  const open = async () => {
    const page = await browser.newPage();
    page.on('pageerror', e => errors.push('pageerror: ' + e.message));
    page.on('console', m => { if (m.type() === 'error') errors.push('console: ' + m.text()); });
    await page.goto(url);
    await page.locator('#demo-banner').waitFor();
    return page;
  };
  try {
    const manager = await open();
    await manager.getByText('관리자로 체험', {exact: true}).click();
    await manager.locator('#workspace').waitFor();
    await manager.locator('#nerv-view article').first().waitFor();
    assert.equal(await manager.locator('#nerv-view article').count(), 3, 'inbox should show 3 demo decisions');
    assert.match(new URL(manager.url()).pathname, at('/inbox'));

    await manager.getByText('(권장) 공개본 허브 게시 승인', {exact: true}).click();
    await manager.locator('#apply').click();
    await manager.getByText('공개본을 open 허브에 게시했습니다.').waitFor();
    assert.equal(await manager.locator('#nerv-view article').count(), 2);

    await manager.locator('nav a', {hasText: '케이스 상황판'}).click();
    await manager.locator('#nerv-view article').first().waitFor();
    await manager.locator('#nerv-view article', {hasText: 'CASE-11'}).getByText('상세 보기', {exact: true}).click();
    await manager.getByText('증거 확보', {exact: true}).waitFor();
    assert.match(new URL(manager.url()).pathname, at('/cases/CASE-11'));

    await manager.locator('#zone').selectOption('open');
    await manager.locator('nav a', {hasText: '공유 산출물 허브'}).click();
    await manager.getByText('specs/team-plan-features.public @v1').waitFor();
    for (const title of ['직군', '릴리즈', '에이전트']) {
      await manager.locator('nav a', {hasText: title}).click();
      await manager.locator('#nerv-view article, #nerv-view .empty').first().waitFor();
    }

    const viewer = await open();
    await viewer.getByText('열람자로 체험', {exact: true}).click();
    await viewer.locator('#workspace').waitFor();
    assert.equal(await viewer.locator('#zone').isDisabled(), true);
    assert.equal(await viewer.locator('nav a', {hasText: '결정 수신함'}).count(), 0);
    await viewer.locator('#nerv-view article').first().waitFor();
    assert.equal(await viewer.locator('#nerv-view article', {hasText: 'CASE-18'}).count(), 0, 'viewer must not see secure cases');
    await viewer.setViewportSize({width: 375, height: 760});
    assert(await viewer.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    await viewer.locator('#logout').click();
    await viewer.locator('#login').waitFor();

    assert.deepEqual(errors, []);
    console.log('PASS · manager inbox, declassify publish, case detail, zone switch, all menus, viewer isolation, mobile, logout');
  } finally {
    await browser.close();
  }
}
run().catch(err => { console.error(err); process.exitCode = 1; });
