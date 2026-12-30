'use strict';

const assert = require('node:assert/strict');
const {chromium} = require('playwright');
const {open} = require('./demo-page.cjs');

async function check(browser, width) {
  const page = await open(browser, width, {
    beforeLogin: async page => page.evaluate(() => {
      const fetchDemo = window.fetch;
      window.caseReads = [];
      window.releaseReads = [];
      window.fetch = async (url, options) => {
        const response = await fetchDemo(url, options);
        const u = new URL(url, location.href);
        if (/^\/api\/releases(?:\/REL-[^/]+)?$/.test(u.pathname)) {
          window.releaseReads.push(u.pathname + u.search);
        }
        if (u.pathname === '/api/cases' || u.pathname.startsWith('/api/cases/')) {
          window.caseReads.push(u.pathname + u.search);
          if (u.pathname === '/api/cases' && u.searchParams.has('include_archived')) {
            const data = await response.json();
            const archived = data.cases.find(c => c.archived);
            data.cases = [archived, ...Array.from({length:50}, (_, i) => ({
              ...archived, case_id: 'CASE-OLD-' + i, archived_at: '2020-01-01T00:00:00Z'
            }))];
            return Response.json(data);
          }
          if (u.pathname === '/api/cases') {
            const data = await response.json();
            // No finalized cases, so the Java board has no archive panel yet.
            data.cases = data.cases.slice(0, 1).map(c => ({...c, state:'triage', archived:false, aborted:false}));
            return Response.json(data);
          }
        }
        return response;
      };
    })
  });
  try {
    const toggle = page.locator('#nerv-view [name=include_archived]');
    assert.equal(await page.locator('#archived-cases-panel').count(), 0);
    await toggle.tap();
    await page.waitForURL(/include_archived=1/);
    await page.locator('#archived-cases-panel > summary').click();
    const archived = page.locator('[data-archived-case]');
    const id = await archived.first().getAttribute('data-archived-case');
    assert.equal(await archived.count(), 50);
    const pager = page.locator('#archived-cases-panel nav md-text-button');
    await pager.last().tap();
    assert.equal(await archived.count(), 1);
    await pager.first().tap();
    assert.equal(await archived.count(), 50);
    await page.evaluate(id => window.NervConsole.go('/work/cases/' + encodeURIComponent(id)), id);
    await page.locator('[data-case-detail="' + id + '"]').waitFor();
    const reads = await page.evaluate(() => window.caseReads);
    assert.ok(reads.some(url => url.includes('view=summary') && !url.includes('include_archived')));
    assert.ok(reads.some(url => url.includes('include_archived=1')));
    assert.ok(reads.at(-1).startsWith('/api/cases/' + encodeURIComponent(id) + '?'));
    assert.ok(reads.every(url => !url.includes('report_case')));
    await page.evaluate(() => window.NervConsole.go('/releases?scope=all'));
    const chips = page.locator('#release-scope-bar [data-release-scope]:not([data-release-scope="all"])');
    await chips.first().waitFor();
    const total = await chips.count();
    const rid = await chips.first().getAttribute('data-release-scope');
    await chips.first().tap();
    await page.waitForURL(u => u.pathname === '/releases/' + encodeURIComponent(rid));
    await page.locator('[data-release-scope="' + rid + '"][selected]').waitFor();
    assert.equal(await chips.count(), 1);
    await page.locator('#release-scope-bar [data-release-scope="all"]').tap();
    await page.waitForURL(/scope=all/);
    await page.locator('#release-scope-bar [data-release-scope="all"][selected]').waitFor();
    assert.equal(await chips.count(), total);
    const releases = await page.evaluate(() => window.releaseReads);
    assert.ok(releases.some(path => path.startsWith('/api/releases/' + encodeURIComponent(rid) + '?')));
    assert.ok(releases.at(-1).includes('view=summary&board=1'));
    console.log(width, reads, releases);
  } finally {
    await page.close();
  }
}

(async () => {
  const browser = await chromium.launch({executablePath: process.env.CHROME_BIN || undefined});
  try {
    for (const width of [1440, 390]) await check(browser, width);
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
