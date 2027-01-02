'use strict';

// CASE-NERV-1601: Verify Release PR Merge Gate hides incomplete/unknown cases,
// honors server case_completed:false over stale UI cases, aligns open/conflict counts and batch merge button,
// avoids false "All PRs Merged" when only incomplete PRs exist, updates on in-progress -> completed transition,
// and shows default (non-hover) underline + click & keyboard navigation on CASE-NERV-1575 (#1585 Merged row)
// across desktop/mobile, light/dark, and KO/EN.

const assert = require('node:assert/strict');
const { chromium } = require('playwright');
const { open } = require('./demo-page.cjs');

const MATRIX = [
  { name: '1440px/ko/light', width: 1440, height: 900, mobile: false, lang: 'ko', theme: 'light' },
  { name: '1440px/en/dark',  width: 1440, height: 900, mobile: false, lang: 'en', theme: 'dark'  },
  { name: '390px/ko/dark',   width: 390,  height: 844, mobile: true,  lang: 'ko', theme: 'dark'  },
  { name: '390px/en/light',  width: 390,  height: 844, mobile: true,  lang: 'en', theme: 'light' }
];

async function runScenario(browser, cfg) {
  const page = await open(browser, cfg.width, {
    height: cfg.height,
    lang: cfg.lang,
    theme: cfg.theme,
    isMobile: cfg.mobile,
    hasTouch: cfg.mobile,
  });
  const pageErrors = [];
  page.on('pageerror', (err) => pageErrors.push(String(err)));

  try {
    await page.evaluate(() => {
      const origFetch = window.fetch.bind(window);
      const st = window.__prGate1601 = {
        mode: 'mixed', // mixed | incomplete_only | transitioned
        mergePosts: [],
      };
      window.fetch = async (url, init) => {
        const u = new URL(url, location.origin);
        const method = String((init && init.method) || 'GET').toUpperCase();
        if (method === 'POST' && /^\/api\/releases\/[^/]+\/merge-prs$/.test(u.pathname)) {
          st.mergePosts.push(JSON.parse(String((init && init.body) || '{}')));
          return Response.json({ ok: true, merged: [] });
        }
        const resp = await origFetch(url, init);
        if (method === 'GET' && u.pathname === '/api/releases') {
          const data = await resp.json();
          if (Array.isArray(data.releases) && data.releases.length > 0) {
            const row = data.releases[0];
            row.release.state = 'testing';
            if (st.mode === 'mixed') {
              data.cases = [
                ...(Array.isArray(data.cases) ? data.cases : []),
                { case_id: 'CASE-NERV-1575', goal: 'Completed merged case', state: 'verified', aborted: false },
                { case_id: 'CASE-NERV-1601-DONE', goal: 'Completed open case', state: 'closed', aborted: false },
                { case_id: 'CASE-NERV-1601-WIP', goal: 'In-progress case', state: 'investigating', aborted: false },
                // Stale UI case says verified, but server explicitly says case_completed: false!
                { case_id: 'CASE-NERV-1601-STALE', goal: 'Server overrides stale', state: 'verified', aborted: false },
              ];
              row.pr_report = {
                open_count: 3,
                merged_count: 1,
                conflict_count: 1,
                all_merged: false,
                pull_requests: [
                  {
                    case_id: 'CASE-NERV-1575',
                    number: 1585,
                    repo: 'sayaya1090/nerv',
                    url: 'https://github.com/sayaya1090/nerv/pull/1585',
                    head_branch: 'nerv/case-nerv-1575',
                    base_branch: 'release/v0.10.114',
                    state: 'closed',
                    merged: true,
                    mergeable: true,
                    case_state: 'verified',
                    case_completed: true,
                  },
                  {
                    case_id: 'CASE-NERV-1601-DONE',
                    number: 1602,
                    repo: 'sayaya1090/nerv',
                    url: 'https://github.com/sayaya1090/nerv/pull/1602',
                    head_branch: 'nerv/case-nerv-1601-done',
                    base_branch: 'release/v0.10.114',
                    state: 'open',
                    merged: false,
                    mergeable: true,
                    ci_status: 'passed',
                    case_state: 'closed',
                    case_completed: true,
                  },
                  {
                    case_id: 'CASE-NERV-1601-WIP',
                    number: 1603,
                    repo: 'sayaya1090/nerv',
                    url: 'https://github.com/sayaya1090/nerv/pull/1603',
                    head_branch: 'nerv/case-nerv-1601-wip',
                    base_branch: 'release/v0.10.114',
                    state: 'open',
                    merged: false,
                    mergeable: false, // conflict on hidden PR must NOT block visible batch merge!
                    case_state: 'investigating',
                    case_completed: false,
                  },
                  {
                    case_id: 'CASE-NERV-1601-UNKNOWN',
                    number: 1604,
                    repo: 'sayaya1090/nerv',
                    url: 'https://github.com/sayaya1090/nerv/pull/1604',
                    head_branch: 'nerv/case-nerv-1601-unknown',
                    base_branch: 'release/v0.10.114',
                    state: 'open',
                    merged: false,
                    mergeable: true,
                    // case_completed omitted & not in data.cases -> unknown -> must be hidden!
                  },
                  {
                    case_id: 'CASE-NERV-1601-STALE',
                    number: 1605,
                    repo: 'sayaya1090/nerv',
                    url: 'https://github.com/sayaya1090/nerv/pull/1605',
                    head_branch: 'nerv/case-nerv-1601-stale',
                    base_branch: 'release/v0.10.114',
                    state: 'open',
                    merged: false,
                    mergeable: true,
                    case_state: 'investigating',
                    case_completed: false, // explicit false MUST win over stale data.cases!
                  },
                ],
              };
            } else if (st.mode === 'incomplete_only') {
              row.pr_report = {
                open_count: 1,
                merged_count: 0,
                conflict_count: 0,
                all_merged: false,
                pull_requests: [
                  {
                    case_id: 'CASE-NERV-1601-WIP',
                    number: 1603,
                    repo: 'sayaya1090/nerv',
                    url: 'https://github.com/sayaya1090/nerv/pull/1603',
                    head_branch: 'nerv/case-nerv-1601-wip',
                    base_branch: 'release/v0.10.114',
                    state: 'open',
                    merged: false,
                    mergeable: true,
                    case_state: 'investigating',
                    case_completed: false,
                  },
                ],
              };
            } else if (st.mode === 'transitioned') {
              row.pr_report = {
                open_count: 1,
                merged_count: 0,
                conflict_count: 0,
                all_merged: false,
                pull_requests: [
                  {
                    case_id: 'CASE-NERV-1601-WIP',
                    number: 1603,
                    repo: 'sayaya1090/nerv',
                    url: 'https://github.com/sayaya1090/nerv/pull/1603',
                    head_branch: 'nerv/case-nerv-1601-wip',
                    base_branch: 'release/v0.10.114',
                    state: 'open',
                    merged: false,
                    mergeable: true,
                    case_state: 'verified',
                    case_completed: true,
                  },
                ],
              };
            }
          }
          return Response.json(data);
        }
        return resp;
      };
      NervConsole.go('/releases');
    });

    await page.waitForSelector('.release-pr-gate-box', { timeout: 15000 });
    await page.waitForTimeout(200);

    // 1. Mixed list checks
    const mixed = await page.evaluate(() => {
      const box = document.querySelector('.release-pr-gate-box');
      const rows = [...document.querySelectorAll('.release-pr-row')].map((r) => r.textContent || '');
      const summary = box?.querySelector('.release-pr-gate-summary')?.textContent || '';
      const mergeAll = document.getElementById('merge-all-prs-btn');
      const link = document.querySelector('.release-pr-row a.nerv-entity-link.rel-pr-case-link[data-entity-id="CASE-NERV-1575"]');
      const linkStyle = link ? getComputedStyle(link) : null;
      return {
        rowCount: rows.length,
        has1575: rows.some((t) => t.includes('CASE-NERV-1575') && t.includes('#1585') && t.includes('Merged')),
        hasDone: rows.some((t) => t.includes('CASE-NERV-1601-DONE')),
        hasWip: rows.some((t) => t.includes('CASE-NERV-1601-WIP')),
        hasUnknown: rows.some((t) => t.includes('CASE-NERV-1601-UNKNOWN')),
        hasStale: rows.some((t) => t.includes('CASE-NERV-1601-STALE')),
        summary,
        hasMergeAll: Boolean(mergeAll),
        linkHref: link?.getAttribute('href') || '',
        textDecorationLine: linkStyle?.textDecorationLine || '',
        overflow: Math.max(0, Math.round(document.documentElement.scrollWidth - window.innerWidth)),
      };
    });

    assert.equal(mixed.rowCount, 2, `[${cfg.name}] mixed list must render ONLY 2 completed rows, got ${mixed.rowCount}`);
    assert.equal(mixed.has1575, true, `[${cfg.name}] must show completed Merged row CASE-NERV-1575 #1585`);
    assert.equal(mixed.hasDone, true, `[${cfg.name}] must show completed Open row CASE-NERV-1601-DONE`);
    assert.equal(mixed.hasWip, false, `[${cfg.name}] must hide incomplete CASE-NERV-1601-WIP`);
    assert.equal(mixed.hasUnknown, false, `[${cfg.name}] must hide unknown-state CASE-NERV-1601-UNKNOWN`);
    assert.equal(mixed.hasStale, false, `[${cfg.name}] explicit server case_completed:false must hide CASE-NERV-1601-STALE`);
    assert.equal(mixed.hasMergeAll, true, `[${cfg.name}] hidden PR conflict must not block #merge-all-prs-btn for clean completed PR`);
    assert.ok(mixed.textDecorationLine.includes('underline'),
      `[${cfg.name}] CASE-NERV-1575 Merged link must have default (non-hover) underline, got ${mixed.textDecorationLine}`);
    assert.match(mixed.linkHref, /\/work\/cases\/CASE-NERV-1575$/, `[${cfg.name}] link href mismatch: ${mixed.linkHref}`);
    assert.ok(mixed.overflow <= 1, `[${cfg.name}] horizontal overflow=${mixed.overflow}`);

    // Keyboard focus + Enter navigation on CASE-NERV-1575
    const caseLink = page.locator('.release-pr-row a.nerv-entity-link.rel-pr-case-link[data-entity-id="CASE-NERV-1575"]');
    await caseLink.focus();
    await page.keyboard.press('Enter');
    await page.waitForFunction(() => location.pathname.endsWith('/work/cases/CASE-NERV-1575'), null, { timeout: 10000 });

    // Return to /releases and verify click navigation on CASE-NERV-1575
    await page.evaluate(() => NervConsole.go('/releases'));
    await caseLink.waitFor({ state: 'visible', timeout: 10000 });
    await caseLink.click();
    await page.waitForFunction(() => location.pathname.endsWith('/work/cases/CASE-NERV-1575'), null, { timeout: 10000 });

    // 2. Incomplete-only list: 0 rows, NO #merge-all-prs-btn, NOT "All PRs Merged" / "PR 모두 Merged", shows empty note
    await page.evaluate(() => {
      window.__prGate1601.mode = 'incomplete_only';
      NervConsole.go('/releases');
    });
    await page.waitForSelector('.release-pr-empty-note', { timeout: 10000 });
    const wipOnly = await page.evaluate(() => {
      const box = document.querySelector('.release-pr-gate-box');
      const summary = box?.querySelector('.release-pr-gate-summary')?.textContent || '';
      return {
        rowCount: document.querySelectorAll('.release-pr-row').length,
        hasMergeAll: Boolean(document.getElementById('merge-all-prs-btn')),
        isAllMergedClass: Boolean(box?.classList.contains('is-all-merged')),
        summary,
        hasEmptyNote: Boolean(document.querySelector('.release-pr-empty-note')),
      };
    });
    assert.equal(wipOnly.rowCount, 0, `[${cfg.name}] incomplete-only must render 0 rows`);
    assert.equal(wipOnly.hasMergeAll, false, `[${cfg.name}] incomplete-only must hide #merge-all-prs-btn`);
    assert.equal(wipOnly.isAllMergedClass, false, `[${cfg.name}] incomplete-only must NOT have is-all-merged class`);
    assert.doesNotMatch(wipOnly.summary, /PR 모두 Merged|All PRs Merged/, `[${cfg.name}] must not mislead as all merged: ${wipOnly.summary}`);
    assert.equal(wipOnly.hasEmptyNote, true, `[${cfg.name}] incomplete-only must show explanatory note`);

    // 3. In-progress -> Completed transition: row appears & #merge-all-prs-btn appears
    await page.evaluate(() => {
      window.__prGate1601.mode = 'transitioned';
      document.getElementById('refresh')?.click();
    });
    await page.waitForSelector('.release-pr-row a.nerv-entity-link.rel-pr-case-link[data-entity-id="CASE-NERV-1601-WIP"]', { timeout: 10000 });
    const afterTransition = await page.evaluate(() => ({
      rowCount: document.querySelectorAll('.release-pr-row').length,
      hasMergeAll: Boolean(document.getElementById('merge-all-prs-btn')),
      overflow: Math.max(0, Math.round(document.documentElement.scrollWidth - window.innerWidth)),
    }));
    assert.equal(afterTransition.rowCount, 1, `[${cfg.name}] transitioned case must appear as 1 row`);
    assert.equal(afterTransition.hasMergeAll, true, `[${cfg.name}] transitioned open PR must enable #merge-all-prs-btn`);
    assert.ok(afterTransition.overflow <= 1, `[${cfg.name}] transitioned overflow=${afterTransition.overflow}`);
    assert.deepEqual(pageErrors, [], `[${cfg.name}] pageerror: ${pageErrors.join(' | ')}`);

    console.log(`PASS 1601-release-pr-gate (${cfg.name}): mixed=2/5-visible underline=default nav=kb+click wipOnly=0-rows transition=1-row overflow=0 pageerrors=0`);
  } finally {
    await page.context().close();
  }
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const cfg of MATRIX) {
      await runScenario(browser, cfg);
    }
  } finally {
    await browser.close();
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
