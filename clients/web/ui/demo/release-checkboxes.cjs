'use strict';

const assert = require('node:assert/strict');

async function revealMilestoneCardByText(page, text) {
  for (let attempt = 0; attempt < 16; attempt++) {
    const ok = await page.evaluate((needle) => {
      const cards = Array.from(document.querySelectorAll('.milestone-board .lane-body > *'));
      const target = cards.find(c => (c.textContent || '').includes(needle));
      if (!target) return true;
      if (target.getAttribute('data-carousel-active') === 'true' && !target.hidden) return true;
      const lane = target.closest('.lane');
      const siblings = Array.from(target.parentElement.children).filter(c => !c.classList.contains('lane-empty'));
      const targetIdx = siblings.indexOf(target);
      const curIdx = Number(lane?.getAttribute('data-carousel-index') || 0);
      const btn = lane?.querySelector(targetIdx > curIdx ? '.lane-carousel-next' : '.lane-carousel-prev');
      if (btn && !btn.disabled && !btn.hidden) btn.click();
      return false;
    }, text);
    if (ok) return;
    await page.waitForTimeout(80);
  }
}

async function checkKeyboardFocus(page, name) {
  const input = page.getByRole('checkbox', {name, exact: true});
  await input.focus();
  await page.keyboard.press('Shift+Tab');
  await page.keyboard.press('Tab');
  assert.ok(await input.evaluate(el => el.matches(':focus')), name);
}

async function checkToggle(page, name, label, initial, checklist = false) {
  // The role must resolve to the native input inside MD3, including after a card redraw.
  const input = page.getByRole('checkbox', {name, exact: true});
  assert.ok(name);
  assert.equal(await input.count(), 1, name);
  assert.ok(await input.evaluate(el => el.matches('input[type=checkbox]')), name);
  assert.equal(await input.isChecked(), initial, name);
  const changes = await page.evaluate(() => window.releaseCheckboxChanges);
  // Each checklist edit redraws the card optimistically and saves asynchronously.
  // Wait for its successful save before targeting the next control. Never repeat a click.
  const verify = async (step, expected) => {
    if (checklist) {
      // refreshManagerResult reads the release again after the POST. The optimistic
      // checkbox can still be replaced until that readback has rendered.
      await page.waitForFunction(({count, name, expected}) => {
        if (window.checklistSaves !== count || window.pendingChecklistRead) return false;
        const label = [...document.querySelectorAll('.milestone-board .ms-chk-label')]
          .find(el => el.textContent === name);
        return label?.control?.checked === expected;
      }, {count: changes + step, name, expected}, {timeout: 5000});
    }
    assert.equal(await input.isChecked(), expected, name);
    assert.equal(await page.evaluate(() => window.releaseCheckboxChanges), changes + step, name);
  };
  await input.press('Space');
  await verify(1, !initial);
  await label.click();
  await verify(2, initial);
  await input.click();
  await verify(3, !initial);
}

module.exports = async function checkReleaseCheckboxes(browser, url) {
  for (const locale of ['ko-KR', 'en-US']) {
    for (const width of [360, 1440]) {
      const page = await browser.newPage({locale, viewport: {width, height: 850}});
      try {
        await page.goto(url);
        await page.getByText('관리자로 체험', {exact: true}).click();
        await page.locator('.dash-actions').waitFor();
        await page.evaluate(() => {
          window.checklistSaves = 0;
          const original = window.fetch;
          window.fetch = async (input, init) => {
            const url = new URL(input.url || input, location.href);
            const path = url.pathname;
            const readback = window.pendingChecklistRead === path && url.searchParams.get('async') === '1';
            const response = await original(input, init);
            if (readback && response.ok) window.pendingChecklistRead = null;
            if (response.ok && init?.method === 'POST' && /\/api\/releases\/[^/]+\/milestones\/[^/]+$/.test(path)
                && Array.isArray(JSON.parse(init.body).checklist)) {
              window.checklistSaves++;
              window.pendingChecklistRead = path.split('/milestones/')[0];
            }
            if (!path.endsWith('/api/releases')) return response;
            const data = await response.json();
            for (const row of data.releases) {
              row.release.back_merge_runs = [
                {attempt:1,purpose:'prepare',requested_at:1700000000,completed_at:1700000100,result:'ci_running',run_url:'https://github.com/example/demo/actions/runs/41'},
                {attempt:2,purpose:'merge',requested_at:1700000200,result:'queued',run_url:'https://github.com/example/demo/actions/runs/42'}
              ];
              row.release.back_merge_milestone = {
                status:'ci_unknown', reason:'PR #1058 · unstable', next_action:'Inspect checks',
                pr_number:1058, pr_url:'https://github.com/example/demo/pull/1058',
                run_url:'https://github.com/example/demo/actions/runs/42',
                job_url:'https://github.com/example/demo/actions/runs/42/job/77',
                started_at:Math.floor(Date.now()/1000)-1900, updated_at:Math.floor(Date.now()/1000)
              };
            }
            return Response.json(data);
          };
          window.NervConsole.go('/releases');
        });
        await page.evaluate(() => {
          window.releaseCheckboxChanges = 0;
          document.addEventListener('change', event => {
            if (event.target.matches('.ms-chk-box, #new-rel-auto-merge')) window.releaseCheckboxChanges++;
          }, true);
        });
        const labels = page.locator('.milestone-board .ms-chk-label');
        await labels.first().waitFor({state: 'attached'});
        const gate = page.locator('[data-milestone="back-merge"]').first();
        await gate.waitFor({timeout:8000});
        assert.equal(await gate.getAttribute('data-bm-state'), 'ci_unknown');
        assert.equal(await gate.locator('.rel-bm-status-badge').getAttribute('data-bm-status'), 'ci_unknown');
        assert.match(await gate.textContent(), /(확인 중|Checking).*unstable.*Inspect checks/s);
        assert.equal(await gate.locator('[role=alert]').count(), 1);
        assert.equal(await gate.locator('a[href*="github.com/example/demo"]').count(), 5);
        assert.match(await gate.textContent(), /#1.*ci_running.*2023-11-14.*#2.*queued/s);
        console.log('PASS back-merge milestone', locale, width);
        const names = await labels.allTextContents();
        // Only the retrospective read is mocked here. Exercise the compiled
        // release card, bridge and response rendering in both locales.
        const strings = require('../releases-ui/src/main/i18n/language.' + locale.split('-')[0] + '.json');
        await page.evaluate(() => {
          const original = window.fetch;
          window.fetch = async (input, init) => {
            const id = new URL(input.url || input, location.href).searchParams.get('retrospective');
            if (!id) return original(input, init);
            if ((init?.method || 'GET') !== 'GET') throw new Error('unexpected mutation');
            return Response.json({
              release_id: id, planned_rollback_ref: 'plan-v0', local_status: 'match',
              remote: {status:'mismatch', notes_compare_base:'notes-v1', notes_head:'bbbbbbbb', commit_sha:'c'.repeat(40)},
              next_production: [{stage_id:'prod', rollback_ref:'next-v2', rollback_basis:{receipt_id:'rcpt-test', reason:'local_tag_verified'}}]
            });
          };
        });
        const inspect = page.getByText(strings['releases.retro.title'], {exact:true}).first();
        await inspect.click({timeout:8000});
        for (const value of ['plan-v0','notes-v1','next-v2','rcpt-test', strings['releases.retro.mismatch']]) {
          await page.getByText(value, {exact:false}).first().waitFor({timeout:5000});
        }
        console.log('PASS release retrospective', locale, width);

        assert.equal(names.length, 6);
        // Checklist labels are user content, independent of the console locale.
        // Test tab order before any saves can replace a sibling between key presses.
        for (const name of names) {
          await revealMilestoneCardByText(page, name);
          await checkKeyboardFocus(page, name);
        }
        for (const name of names) {
          await revealMilestoneCardByText(page, name);
          const row = page.locator('.milestone-board .ms-chk-item').filter({hasText: name});
          const initial = await row.evaluate(el => el.classList.contains('is-checked'));
          await checkToggle(page, name, row.locator('.ms-chk-label'), initial, true);
        }
        // The board and dialog can show the same item at the same time.
        await revealMilestoneCardByText(page, names[0]);
        const card = page.locator('.milestone-board [data-milestone-key]').filter({hasText: names[0]});
        await card.locator('.ms-detail-open-btn').click();
        const dialog = page.locator('#ms-detail-modal');
        await dialog.locator('.ms-chk-label').first().waitFor();
        assert.ok(await page.locator('.ms-chk-label').evaluateAll(labels =>
          labels.every(label => label.control === label.closest('.ms-chk-item').querySelector('.ms-chk-box'))));
        await dialog.locator('.ms-modal-close').click();
        await page.evaluate(() => window.NervConsole.go('/releases/new'));
        const label = page.locator('.rel-auto-merge-row span');
        const lang = locale.split('-')[0];
        const name = require('../releases-ui/src/main/i18n/language.' + lang + '.json')['releases.plan.autoMergePRs'];
        assert.equal(await label.textContent(), name);
        await checkKeyboardFocus(page, name);
        await checkToggle(page, name, label, true);
        console.log('PASS release checkbox names, Space and label click', locale, width);
      } finally {
        await page.close();
      }
    }
  }
};
