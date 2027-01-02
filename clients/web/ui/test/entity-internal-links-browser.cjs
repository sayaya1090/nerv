'use strict';

// Run after assembleConsole with Playwright Chromium. Uses the demo API with deterministic entity IDs.
const assert = require('node:assert/strict');
const path = require('node:path');
const {chromium} = require('playwright');
const {open} = require('./demo-page.cjs');

const CAPTURE_DIR = process.env.CAPTURE_DIR || '';

async function patchMockData(page) {
  await page.evaluate(() => {
    const origFetch = window.fetch;
    window.fetch = async (...args) => {
      const resp = await origFetch(...args);
      const url = String(args[0] || '');
      if (/\/api\/releases(\?|$)/.test(url)) {
        const data = await resp.json();
        if (Array.isArray(data.releases) && data.releases.length > 0) {
          const row = data.releases[0];
          const blockers = [
            '검증 케이스 CASE-NERV-1209 미통과 (선행 릴리즈 REL-2026.12.28-v0.10.106 대비 확인 필요)',
            '정기 검증 루틴 RRUN-20261229-001 오류 확인 필요'
          ];
          if (row.readiness) row.readiness.blockers = blockers;
          if (row.stage_readiness && typeof row.stage_readiness === 'object') {
            for (const k of Object.keys(row.stage_readiness)) {
              row.stage_readiness[k].blockers = blockers;
              row.stage_readiness[k].ready = false;
            }
          }
          row.pr_report = {
            pull_requests: [
              {
                case_id: 'CASE-NERV-1209',
                number: 1209,
                repo: 'sayaya1090/nerv',
                url: 'https://github.com/sayaya1090/nerv/pull/1209',
                state: 'open',
                merged: false,
                head_branch: 'nerv/case-nerv-1209',
                base_branch: 'release/v0.10.107',
                ci_status: 'success',
                case_state: 'verified',
                case_completed: true
              }
            ]
          };
          row.release.included_cases = ['CASE-NERV-1209', 'CASE-NERV-1205'];
          row.predecessor_gap = {
            predecessor_release_id: 'REL-2026.12.28-v0.10.106',
            predecessor_version: 'v0.10.106',
            predecessor_branch: 'release/v0.10.106',
            target_branch: 'release/v0.10.107',
            missing_commits: 2
          };
        }
        return Response.json(data);
      }
      return resp;
    };
  });
}

async function verifyScreen(browser, {width, lang, theme, capture}) {
  const page = await open(browser, width);
  try {
    await patchMockData(page);
    if (lang === 'en') await page.evaluate(() => NervConsole.setLang('en'));
    await page.evaluate(desired => {
      if (NervConsole.getTheme() !== desired) NervConsole.toggleTheme();
    }, theme);

    // 1. /releases: blockers, PR gate, predecessor gap, milestone header links, zero nested anchors
    await page.evaluate(() => NervConsole.go('/releases'));
    await page.waitForSelector('.rel-blocker-item a.nerv-entity-link[data-entity-id="CASE-NERV-1209"]', {timeout: 15000});
    await page.waitForTimeout(200);

    const releaseAudit = await page.evaluate(() => ({
      nestedAnchors: document.querySelectorAll('a a').length,
      anchorInButton: document.querySelectorAll('button a').length,
      blockerCaseHref: document.querySelector('.rel-blocker-item a.nerv-entity-link[data-entity-id="CASE-NERV-1209"]')?.getAttribute('href') || '',
      blockerRelHref: document.querySelector('.rel-blocker-item a.nerv-entity-link[data-entity-id="REL-2026.12.28-v0.10.106"]')?.getAttribute('href') || '',
      blockerRunHref: document.querySelector('.rel-blocker-item a.nerv-entity-link[data-entity-id="RRUN-20261229-001"]')?.getAttribute('href') || '',
      prCaseHref: document.querySelector('.release-pr-row a.nerv-entity-link[data-entity-id="CASE-NERV-1209"]')?.getAttribute('href') || '',
      predRelHref: document.querySelector('#release-predecessor-gap-banner a.nerv-entity-link[data-entity-id="REL-2026.12.28-v0.10.106"]')?.getAttribute('href') || ''
    }));
    assert.equal(releaseAudit.nestedAnchors, 0, 'no nested <a> allowed on /releases');
    assert.equal(releaseAudit.anchorInButton, 0, 'no <a> inside <button> allowed on /releases');
    assert.match(releaseAudit.blockerCaseHref, /\/work\/cases\/CASE-NERV-1209/);
    assert.match(releaseAudit.blockerRelHref, /\/releases\/REL-2026\.12\.28-v0\.10\.106/);
    assert.match(releaseAudit.blockerRunHref, /\/work\/runs\/RRUN-20261229-001/);
    assert.match(releaseAudit.prCaseHref, /\/work\/cases\/CASE-NERV-1209/);
    assert.match(releaseAudit.predRelHref, /\/releases\/REL-2026\.12\.28-v0\.10\.106/);

    if (capture && CAPTURE_DIR) {
      await page.screenshot({path: path.join(CAPTURE_DIR, `entity-links-1209-after-releases-${width}-${lang}-${theme}.png`), fullPage: false});
    }

    // Keyboard activation (focus + Enter) on CASE-NERV-1209 link in blocker
    const caseLink = page.locator('.rel-blocker-item a.nerv-entity-link[data-entity-id="CASE-NERV-1209"]').first();
    await caseLink.focus();
    await page.keyboard.press('Enter');
    await page.waitForFunction(() => location.pathname.endsWith('/work/cases/CASE-NERV-1209'), null, {timeout: 10000});

    // Navigate back to /releases and click RRUN- link
    await page.evaluate(() => NervConsole.go('/releases'));
    const runLink = page.locator('.rel-blocker-item a.nerv-entity-link[data-entity-id="RRUN-20261229-001"]').first();
    await runLink.waitFor({timeout: 15000});
    await runLink.click();
    await page.waitForFunction(() => location.pathname.endsWith('/work/runs/RRUN-20261229-001'), null, {timeout: 10000});

    // 2. /dashboard: blockers & action targets
    await page.evaluate(() => NervConsole.go('/dashboard'));
    await page.waitForSelector('.dash-box', {timeout: 15000});
    await page.waitForTimeout(200);
    const dashAudit = await page.evaluate(() => ({
      nestedAnchors: document.querySelectorAll('a a').length,
      anchorInButton: document.querySelectorAll('button a').length,
      entityLinkCount: document.querySelectorAll('.dash a.nerv-entity-link').length
    }));
    assert.equal(dashAudit.nestedAnchors, 0, 'no nested <a> allowed on /dashboard');
    assert.equal(dashAudit.anchorInButton, 0, 'no <a> inside <button> allowed on /dashboard');
    assert.ok(dashAudit.entityLinkCount > 0, 'dashboard should render entity links for CASE-/REL-/RRUN-');

    if (capture && CAPTURE_DIR) {
      await page.screenshot({path: path.join(CAPTURE_DIR, `entity-links-1209-after-dashboard-${width}-${lang}-${theme}.png`), fullPage: false});
    }

    console.log(`PASS CASE-NERV-1209 browser ${width}px ${lang} ${theme} (dashLinks=${dashAudit.entityLinkCount})`);
  } finally {
    await page.close();
  }
}

(async () => {
  const browser = await chromium.launch();
  try {
    await verifyScreen(browser, {width: 1440, lang: 'ko', theme: 'dark', capture: true});
    await verifyScreen(browser, {width: 390, lang: 'ko', theme: 'dark', capture: true});
    await verifyScreen(browser, {width: 1440, lang: 'en', theme: 'light', capture: true});
    await verifyScreen(browser, {width: 390, lang: 'en', theme: 'light', capture: false});
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
