// 정적 데모(build/demo)를 브라우저로 확인합니다. 실제 nerv-web 서버 없이 동작해야 합니다.
// 사용법: node demo/demo-smoke.cjs <데모 URL, 예: http://127.0.0.1:18571/nerv/>
// Playwright는 clients/web/ui/test의 의존성을 사용합니다 (cd test && npm ci).
const {createRequire} = require('node:module');
const {join} = require('node:path');
const {chromium} = createRequire(join(__dirname, '../test/package.json'))('playwright');
const assert = require('node:assert/strict');
const checkReleaseCheckboxes = require('./release-checkboxes.cjs');

async function run() {
  const url = process.argv[2];
  if (!url) throw new Error('usage: demo-smoke.cjs <demo-url>');
  const base = new URL(url).pathname.replace(/\/+$/, '');
  const at = path => new RegExp('^' + base.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + path + '$');
  const browser = await chromium.launch();
  const errors = [];
  const open = async () => {
    const page = await browser.newPage({locale:'ko-KR'});
    page.on('pageerror', e => errors.push('pageerror: ' + e.message));
    page.on('console', m => { if (m.type() === 'error') errors.push('console: ' + m.text()); });
    await page.goto(url);
    await page.locator('#demo-banner').waitFor();
    return page;
  };
  async function revealKanbanCard(page, matchText, selector = '') {
  await page.waitForFunction(({text, sel}) => {
    const cards = Array.from(document.querySelectorAll('#nerv-view .kanban-board .lane-body > *'));
    const target = cards.find(c => (sel ? (c.matches(sel) || Boolean(c.querySelector(sel))) : (c.textContent || '').includes(text)));
    return Boolean(target && target.closest('.lane')?.hasAttribute('data-carousel-total'));
  }, {text: matchText, sel: selector}, {timeout: 15000});
  for (let attempt = 0; attempt < 16; attempt++) {
    const state = await page.evaluate(({text, sel}) => {
      const cards = Array.from(document.querySelectorAll('#nerv-view .kanban-board .lane-body > *'));
      const target = cards.find(c => (sel ? (c.matches(sel) || Boolean(c.querySelector(sel))) : (c.textContent || '').includes(text)));
      if (!target) return {found: false};
      if (target.getAttribute('data-carousel-active') === 'true' && !target.hidden) return {found: true, visible: true};
      const lane = target.closest('.lane');
      const siblings = Array.from(target.parentElement.children).filter(c => !c.classList.contains('lane-empty'));
      const targetIdx = siblings.indexOf(target);
      const curIdx = Number(lane?.getAttribute('data-carousel-index') || 0);
      const btn = lane?.querySelector(targetIdx > curIdx ? '.lane-carousel-next' : '.lane-carousel-prev');
      if (btn && !btn.disabled && !btn.hidden) btn.click();
      return {found: true, visible: false};
    }, {text: matchText, sel: selector});
    if (state.found && state.visible) return;
    await page.waitForTimeout(80);
  }
}

async function openCaseBoard(page) {
    await page.locator(`#railNav .dest[href="${base}/work"]`).click();
    const all = page.locator("#nerv-view .work-view[data-work-surface=all]");
    await all.locator(".work-tabs [data-work-tab=all][aria-current=page]").waitFor();
    assert.match(new URL(page.url()).pathname, at("/work"));
    const cases = all.locator(".work-tabs a[data-work-tab=cases]");
    assert.equal(new URL(await cases.evaluate(a => a.href)).pathname, base + "/work/cases");
    await cases.click();
    await page.locator("#nerv-view .work-view[data-work-surface=cases] [data-work-tab=cases][aria-current=page]").waitFor();
    assert.match(new URL(page.url()).pathname, at("/work/cases"));
  }
  try {
    const manager = await open();
    await manager.getByText('관리자로 체험', {exact: true}).click();
    await manager.locator('#workspace').waitFor();
    await manager.locator('.dash-actions').waitFor();
    assert.match(new URL(manager.url()).pathname, at('/dashboard'));
    await manager.locator(`#railNav .dest[href="${base}/inbox"]`).click();
    await manager.locator('#nerv-view md-outlined-card').first().waitFor();
    assert.equal(await manager.locator('#nerv-view md-outlined-card:not([data-handoff])').count(), 3, 'inbox should show 3 demo decisions');
    assert.equal(await manager.locator('[data-handoff]').count(), 2);
    assert.match(new URL(manager.url()).pathname, at('/inbox'));

    const declassCard = manager.locator('#nerv-view md-outlined-card', {hasText: 'dec_20261128_002'});
    const approveBtn = declassCard.getByText('(권장) 개방 구역에 게시 승인', {exact: true});
    assert.notEqual(await declassCard.locator('details.evidence-gate').getAttribute('open'), null, 'demo high-risk evidence gate must start open');
    assert.equal(await approveBtn.getAttribute('disabled'), null, 'demo high-risk approval must start enabled');
    await approveBtn.click();
    await manager.locator('#apply').click();
    await manager.getByText('산출물을 개방 구역에 게시했습니다.').waitFor();
    assert.equal(await manager.locator('#nerv-view md-outlined-card:not([data-handoff])').count(), 2);

    // 메뉴 패널은 메인 화면과 독립적이어야 합니다: 페이지를 끝까지 내려도 설정 및 세션 종료 버튼이 화면 안에 보여야 합니다.
    await manager.setViewportSize({width: 1280, height: 560});
    await manager.evaluate(() => window.scrollTo(0, 0));
    await manager.waitForTimeout(100);
    const atTop = await manager.evaluate(() => {
      const r = document.getElementById('logout').getBoundingClientRect();
      return {logoutTop: r.top, logoutBottom: r.bottom, vh: innerHeight, pageH: document.documentElement.scrollHeight};
    });
    assert(atTop.logoutTop >= 0 && atTop.logoutBottom <= atTop.vh, 'logout must be visible without scrolling: ' + JSON.stringify(atTop));
    await manager.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
    await manager.waitForTimeout(100);
    const sidebar = await manager.evaluate(() => {
      const r = document.getElementById('logout').getBoundingClientRect();
      const a = document.querySelector('aside').getBoundingClientRect();
      return {scrolled: window.scrollY, logoutTop: r.top, logoutBottom: r.bottom, asideTop: a.top, vh: innerHeight};
    });
    assert(sidebar.scrolled > 0, 'test page must be taller than the viewport to exercise scrolling: ' + JSON.stringify(sidebar));
    assert(sidebar.logoutTop >= 0 && sidebar.logoutBottom <= sidebar.vh, 'logout must stay visible after scrolling: ' + JSON.stringify(sidebar));
    assert(sidebar.asideTop >= 0, 'sidebar must not scroll away: ' + JSON.stringify(sidebar));
    await manager.evaluate(() => window.scrollTo(0, 0));
    await manager.setViewportSize({width: 1280, height: 720});

    await openCaseBoard(manager);
    // CASE-NERV-765: verify global #inbox-drawer opens from non-/inbox route without ReferenceError (screens/screen is not defined)
    await manager.locator('#inbox-drawer-toggle').click();
    await manager.locator('#inbox-drawer.is-open').waitFor();
    await manager.locator('#inbox-drawer-body md-outlined-card, #inbox-drawer-body .inbox-drawer-empty').first().waitFor();
    await manager.locator('#inbox-drawer-close').click();
    await manager.locator('#inbox-drawer').waitFor({state: 'hidden'});
    await manager.locator('details.new-case-panel > summary').waitFor();
    assert.equal(await manager.locator('.case-board .lane').count(), 4);
    await manager.locator('#nerv-view md-outlined-card').first().waitFor();
    assert.equal(await manager.locator('.case-board md-outlined-card', {hasText: '원인 탐색 중 (ETA 산출 전)'}).count(), 0,
      'case cards must not show stale pre-ETA forecast stage text');
    assert.equal(await manager.locator('.case-board md-outlined-card', {hasText: '예측 단계'}).count(), 0,
      'case cards must omit forecast stage row when no ETA is available');
    assert.equal(await manager.locator('.case-board md-outlined-card .agent-runtime-badge').count(), 0,
      'case board cards must not show global agent runtime status badges');
    await revealKanbanCard(manager, 'CASE-11');
    await manager.locator('#nerv-view md-outlined-card', {hasText: 'CASE-11'}).locator('h2.card-link-title').click();
    await manager.locator('.work-detail-crumb').waitFor();
    await manager.locator('[data-case-detail="CASE-11"]').waitFor();
    assert.equal(await manager.locator('[data-case-detail] .agent-runtime-badge').count(), 0,
      'case detail card must not show global agent runtime status badges');
    assert.equal(await manager.locator('#nerv-view').getAttribute('data-motion'), 'depth-down');
    await manager.getByText('증거 확보', {exact: true}).waitFor();
    const peer = manager.locator('.flow-panel').filter({hasText: '주문 조회 개선'});
    await peer.getByText('수정 커밋 · ' + 'a'.repeat(40), {exact: false}).waitFor();
    await peer.getByText('PR #311 · ' + 'c'.repeat(40) + ' · 릴리즈 반영 미확인').waitFor();
    await peer.getByText('독립 검증 · qa-e2e · 실패').waitFor();
    const routing = manager.getByText('자동 추천 근거 · 저장소 쓰기 · 규칙 기반 선택 · orders-api', {exact: true});
    await routing.click();
    await manager.getByText('qa-e2e · 제외 · 저장소 쓰기 불가', {exact: true}).waitFor();
    await routing.click();
    await manager.locator('#case-release-options-box').waitFor();
    await manager.locator('#case-auto-merge-checkbox').click();
    await manager.locator('#case-release-options-save-btn').click();
    await manager.getByText('저장', {exact: false}).first().waitFor();
    await manager.locator('[data-case-tab="resources"]').click();
    await manager.locator('details.attach-doc-panel summary').waitFor();
    await manager.locator('[data-case-tab="overview"]').click();
    await manager.locator('svg.flow-svg.dag-graph .flow-node').first().waitFor();
    { const gs=await manager.evaluate(()=>(()=>{const gs=[...document.querySelectorAll('svg.flow-svg')].map(svg=>({cls:svg.getAttribute('class'),vb:svg.viewBox.baseVal.width,w:Math.round(svg.getBoundingClientRect().width),box:Math.round(svg.parentElement.clientWidth)}));return gs;})());
      assert(gs.some(g=>g.vb<g.box-40),'case dag: need a graph narrower than its panel to test upscaling: '+JSON.stringify(gs));
      assert(gs.every(g=>g.w<=g.vb+1),'case dag: flow graph upscaled beyond its drawn size: '+JSON.stringify(gs)); }
    assert.equal(await manager.locator('.task-board .lane').count(), 4);
    assert.match(new URL(manager.url()).pathname, at('/work/cases/CASE-11'));

    // Closed case CASE-07: verify generic wiki (Confluence-compatible) & Obsidian completion report publishing, plus Case Archiving & Archive Search!
    await openCaseBoard(manager);
    await manager.locator('#nerv-view md-outlined-card', {hasText: 'CASE-07'}).locator('h2.card-link-title').click();
    await manager.locator('[data-case-tab="resources"]').click();
    await manager.locator('.published-docs-panel').waitFor();
    await manager.evaluate(() => {
      window.__demoRetroCalls = [];
      const origFetch = window.fetch.bind(window);
      window.__origDemoFetch = origFetch;
      window.fetch = async (input, init) => {
        const url = typeof input === 'string' ? input : (input && input.url) || '';
        const method = ((init && init.method) || 'GET').toUpperCase();
        if (method === 'POST' && /\/api\/cases\/CASE-07\/retro(?:\?|$)/.test(url)) {
          try { window.__demoRetroCalls.push(JSON.parse(String(init && init.body || '{}'))); } catch { window.__demoRetroCalls.push(null); }
        }
        return origFetch(input, init);
      };
    });
    const wikiPublishBtn = manager.locator('.publish-wiki-report-btn').first();
    await wikiPublishBtn.waitFor();
    assert.equal((await wikiPublishBtn.textContent() || '').trim(), '보고서 발행 (위키)', 'generic wiki publish button label must match current UI contract');
    await wikiPublishBtn.click();
    await manager.getByText('위키 완료 보고서를 발행했습니다', {exact: false}).waitFor();
    const afterWikiCalls = await manager.evaluate(() => window.__demoRetroCalls.slice());
    assert.equal(afterWikiCalls.length, 1, 'generic wiki publish must POST /api/cases/CASE-07/retro once');
    assert.deepEqual(afterWikiCalls[0], {provider: 'confluence', connector: ''}, 'generic wiki publish must keep Confluence-compatible provider payload');
    await manager.getByText('보고서 발행 (Obsidian)', {exact: true}).click();
    await manager.getByText('옵시디언 작업 회고 노트를 내보냈습니다', {exact: false}).waitFor();
    const allRetroCalls = await manager.evaluate(() => {
      const calls = window.__demoRetroCalls.slice();
      if (window.__origDemoFetch) { window.fetch = window.__origDemoFetch; delete window.__origDemoFetch; }
      delete window.__demoRetroCalls;
      return calls;
    });
    assert.equal(allRetroCalls.length, 2, 'Obsidian publish must POST /api/cases/CASE-07/retro');
    assert.deepEqual(allRetroCalls[1], {provider: 'obsidian', vault: ''}, 'Obsidian publish must send obsidian provider payload');
    await openCaseBoard(manager);
    const casesBadgeBeforeArch = await manager.evaluate(href => Number(document.querySelector(`#railNav .dest[href="${href}"]`)?.badgeValue || 0), `${base}/work`);
    await manager.locator('md-outlined-card[data-case-id="CASE-07"] .archive-case-btn').click();
    await manager.getByText('케이스(CASE-07)를 아카이브했습니다.', {exact: false}).first().waitFor();
    assert.equal(await manager.locator('.case-board md-outlined-card[data-case-id="CASE-07"]').count(), 0, 'archived case must disappear from active Kanban board');
    const casesBadgeAfterArch = await manager.evaluate(href => Number(document.querySelector(`#railNav .dest[href="${href}"]`)?.badgeValue || 0), `${base}/work`);
    assert.equal(casesBadgeAfterArch, casesBadgeBeforeArch - 1, 'archiving a case must decrement the Cases menu badge count');
    // The board fetches archived rows only when explicitly requested.
    await manager.locator('.work-view [name=include_archived]').click();
    await manager.waitForURL(/include_archived=1/);
    await manager.locator('#archived-cases-panel [data-archived-case="CASE-07"]').waitFor({state: 'attached'});
    await manager.locator('#archived-cases-panel > summary').click();
    const archivedCaseOrder = await manager.locator('#archived-cases-panel [data-archived-case]').evaluateAll(els => els.map(el => el.getAttribute('data-archived-case')));
    assert.deepEqual(archivedCaseOrder.slice(0, 3), ['CASE-07', 'CASE-05', 'CASE-03'],
      'archived cases must be sorted by archived_at descending: ' + JSON.stringify(archivedCaseOrder));
    await manager.locator('#archive-case-search input').fill('웹훅');
    await manager.locator('[data-archived-case="CASE-07"]').waitFor();
    await manager.locator('[data-archived-case="CASE-05"]').waitFor({state: 'detached'});
    await manager.locator('#archive-case-search input').fill('존재하지않는검색어999');
    await manager.locator('[data-archived-case="CASE-07"]').waitFor({state: 'detached'});
    assert.equal(await manager.locator('[data-archived-case="CASE-07"]').count(), 0, 'non-matching archive search must hide non-matching archived cases');
    await manager.locator('#archive-case-search input').fill('');
    await manager.locator('[data-archived-case="CASE-07"] .unarchive-case-btn').click();
    // The lane can retain the other card as its active slide across restoration.
    await revealKanbanCard(manager, 'CASE-07', 'md-outlined-card[data-case-id="CASE-07"]');
    await manager.locator('.case-board md-outlined-card[data-case-id="CASE-07"]').waitFor();
    const casesBadgeRestored = await manager.evaluate(href => Number(document.querySelector(`#railNav .dest[href="${href}"]`)?.badgeValue || 0), `${base}/work`);
    assert.equal(casesBadgeRestored, casesBadgeBeforeArch, 'unarchiving a case must restore the Cases menu badge count');
    const emptyBoxSpan = await manager.evaluate(() => {
      const view = document.getElementById('nerv-view');
      const probe = document.createElement('div');
      probe.className = 'empty';
      view.appendChild(probe);
      const ok = Math.abs(probe.getBoundingClientRect().width - view.getBoundingClientRect().width) <= 2;
      probe.remove();
      return ok;
    });
    assert.equal(emptyBoxSpan, true, '.empty banner in #nerv-view must span full width across multi-column grid');

    await manager.locator(`#railNav .dest[href="${base}/hub"]`).click();
    await manager.locator('#hub-wiki-home').waitFor();
    await manager.locator('details#lineage-graph.hub-lineage-fold:not([open])').waitFor();
    assert.ok(await manager.locator('.hub-home-folder-card').count() >= 1, 'hub space home must show folder overview cards');
    assert.ok(await manager.locator('.hub-wiki-tree-item').count() >= 1, 'hub wiki sidebar must list artifact pages');
    await manager.locator('.hub-wiki-tree-item[data-artifact-ref="specs/team-plan-features@v1"]').click();
    await manager.locator('.hub-wiki-main .hub-wiki-doc-title').waitFor();
    await manager.locator('#hub-back-home-btn').waitFor();
    await manager.locator('details#lineage-graph[open] svg.flow-svg.lineage-graph .flow-node').first().waitFor();
    await manager.locator('details#lineage-graph[open] svg.flow-svg.lineage-graph .flow-edge').first().waitFor({state: 'attached'});
    assert.ok(await manager.locator('details#lineage-graph[open] svg.flow-svg.lineage-graph .flow-edge').first().evaluate(edge => edge.getTotalLength() > 0), 'hub lineage edge must have positive path length');
    await manager.locator('#hub-lineage-scope-toggle').waitFor();
    assert.ok(await manager.locator('.hub-wiki-lineage-bar .lineage-chip').count() >= 1, 'hub document must show bidirectional lineage chips');
    await manager.locator('details.declass-request-box summary').first().click();
    await manager.locator('.declass-summary-input textarea').first().fill('외부 공개용 기능 요약: 팀 멤버 수 기준 단순 과금 구조 안내');
    await manager.locator('.submit-declass-btn').first().click();
    await manager.getByText('반출 승인을 요청했습니다', {exact: false}).first().waitFor();

    // Seats provisioning (with capability template, opencode harness, custom instructions, & scanline z-index behind #rail):
    await manager.locator(`#railNav .dest[href="${base}/companions"]`).click();
    await manager.locator('[data-seat-card="orders-api"]').filter({hasText: '이미지 입력'}).first().waitFor();
    await manager.locator('[data-seat-card="orders-api"] header').click();
    await manager.locator('md-primary-tab[data-seat-hub-tab="work"]').click();
    await manager.locator('.work-view').filter({hasText: '일일 주문 조회 p99 지연 회귀 점검'}).waitFor();
    await manager.locator(`#railNav .dest[href="${base}/companions"]`).click();
    const zCheck = await manager.evaluate(() => {
      const railZ = Number(getComputedStyle(document.querySelector('#rail')).zIndex || 0);
      const scanZ = Number(getComputedStyle(document.querySelector('#workspace'), '::before').zIndex || 0);
      return {railZ, scanZ};
    });
    assert.ok(zCheck.railZ > zCheck.scanZ, `expected #rail z-index (${zCheck.railZ}) > workspace scanline z-index (${zCheck.scanZ})`);
    await manager.locator('details.new-seat-panel summary').click();
    const seatFormBoxes = await manager.evaluate(() => {
      return ['#new-seat-id', '#new-seat-archetype', '#new-seat-route'].map(sel => {
        const el = document.querySelector(sel);
        return {sel, h: el ? Math.round(el.getBoundingClientRect().height) : 0};
      });
    });
    for (const b of seatFormBoxes) {
      assert.ok(b.h > 0 && b.h <= 60, `expected single-line input/select height <= 60px for ${b.sel}, got ${b.h}px`);
    }
    await manager.locator('#new-seat-id input').fill('billing-api');
    assert.equal(await manager.locator('#new-seat-archetype md-select-option').count(), 3, 'expected 3 execution boundaries');
    await manager.locator('#new-seat-capabilities md-filter-chip[data-capability="image_gen"]').click();
    assert.equal(await manager.locator('#new-seat-route md-select-option').count(), 0);
    assert.ok(await manager.locator('#submit-new-seat').evaluate(e => e.hasAttribute('disabled')));
    await manager.locator('#new-seat-capabilities md-filter-chip[data-capability="image_gen"]').click();
    await manager.locator('#new-seat-capabilities md-filter-chip[data-capability="vision_input"]').click();
    assert.equal(await manager.locator('#new-seat-route md-select-option').count(), 2, 'only codex and opencode should remain when vision_input is required');
    await manager.locator('#new-seat-route').click().then(() => manager.locator('#new-seat-route md-select-option').filter({hasText: 'opencode'}).first().click());
    await manager.locator('#new-seat-provider').click().then(() => manager.locator('#new-seat-provider md-select-option[value="anthropic"]').click());
    await manager.locator('#new-seat-model-select').click().then(() => manager.locator('#new-seat-model-select md-select-option[value="claude-sonnet-4-6"]').click());
    assert.equal(await manager.locator('#new-seat-id').evaluate(() => document.body.innerText.includes('모델 연결 프로필')), false, 'endpoint profile must not be required on Seats screen');
    assert.equal(await manager.locator('#new-seat-id').evaluate(() => document.body.innerText.includes('실행 구성')), false, 'cartesian route selector must not be shown on Seats screen');
    await manager.locator('#new-seat-responsibility input, #new-seat-responsibility textarea').first().fill('결제 API 장애 분석 및 회귀 검증 담당');
    await manager.locator('#new-seat-instructions textarea').fill('검증 근거를 함께 기록');
    await manager.locator('#submit-new-seat').click();
    await manager.getByText('컴패니언을 등록했습니다', {exact: false}).first().waitFor();
    const createdCard = manager.locator('[data-seat-card]').filter({hasText:'billing-api'});
    await createdCard.waitFor();
    const billingID = await createdCard.getAttribute('data-seat-card');
    assert.match(billingID, /^[a-z0-9][a-z0-9-]+$/);
    assert.doesNotMatch(billingID, /^seat-/);
    assert.notEqual(billingID, "billing-api");
    const billingCard = manager.locator(`[data-seat-card="${billingID}"]`);
    await billingCard.filter({hasText: '검증 근거를 함께 기록'}).first().waitFor();
    await billingCard.filter({hasText: 'anthropic'}).first().waitFor();
    await billingCard.filter({hasText: 'claude-sonnet-4-6'}).first().waitFor();
    await billingCard.filter({hasText: '이미지 입력'}).first().waitFor();
    assert.equal(await billingCard.locator('.edit-seat-btn').count(), 1, 'list cards must expose edit button');
    assert.equal(await billingCard.locator('.delete-seat-btn').count(), 1, 'list cards must expose delete button');
    const desktopSize = manager.viewportSize();
    await manager.setViewportSize({width: 320, height: 800});
    const templateLabel = billingCard.locator(':scope > header > code');
    assert.equal(await templateLabel.innerText(), 'code-readwrite');
    const labelMetrics = await templateLabel.evaluate(el => {
      const range = document.createRange();
      const labelText = document.createTreeWalker(el, NodeFilter.SHOW_TEXT).nextNode();
      range.selectNodeContents(labelText);
      return {
        lines: range.getClientRects().length,
        clipped: el.scrollWidth > el.clientWidth + 1
      };
    });
    assert.equal(labelMetrics.lines, 1, 'template label must fit on one line at mobile width');
    assert.equal(labelMetrics.clipped, false, 'template label must not be clipped at mobile width');
    // CASE-NERV-804: mobile topbar must render visible #mobile-context-chip and open popover on tap
    await manager.locator('#mobile-context-chip').waitFor({state: 'visible'});
    const mobileChipBox = await manager.locator('#mobile-context-chip').boundingBox();
    assert.ok(mobileChipBox && mobileChipBox.width > 40 && mobileChipBox.height >= 32,
      `#mobile-context-chip must have visible dimensions on mobile, got ${JSON.stringify(mobileChipBox)}`);
    await manager.locator('#mobile-context-chip').click();
    await manager.locator('#mobile-context-popover:not([hidden])').waitFor({state: 'visible'});
    await manager.keyboard.press('Escape');
    await manager.locator('#mobile-context-popover[hidden]').waitFor({state: 'attached'});
    await manager.setViewportSize(desktopSize);
    await billingCard.locator('.dream-seat-btn').click();
    await manager.getByText('업무 기록을 정리했습니다', {exact: false}).first().waitFor();
    for (const name of ['결제 팀', 'Billing / API']) {
      await manager.locator(`#railNav .dest[href="${base}/companions"]`).click();
      await billingCard.locator('.edit-seat-btn').click();
      await billingCard.locator('.seat-switch-id input').fill(name);
      await billingCard.locator('.switch-seat-btn').click();
      await billingCard.locator('h2').filter({hasText:name}).waitFor();
      await billingCard.locator('.seat-switch-box:not([open])').waitFor({state:'attached'});
      assert.equal(new URL(manager.url()).pathname, base + '/companions/' + billingID);
    }
    await openCaseBoard(manager);
    const renamedOption = manager.locator(`#new-case-seat md-select-option[value="${billingID}"]`);
    await renamedOption.waitFor({state: 'attached'});
    assert.match(await renamedOption.textContent(), /Billing \/ API/);
    await manager.locator(`#railNav .dest[href="${base}/companions"]`).click();
    await billingCard.locator('header').click();
    await billingCard.locator('.delete-seat-btn').waitFor();
    await billingCard.locator('.delete-seat-btn').click();
    await manager.locator('#confirm-guard-check').waitFor();
    await manager.locator('#confirm-guard-check').click();
    await manager.locator('#apply').click();
    await manager.getByText(`컴패니언을 삭제했습니다 (${billingID}).`, {exact: false}).first().waitFor();
    assert.equal(await billingCard.count(), 0, 'deleted seat card must disappear');

    // Multi-issue bundling, active-case assignment, and agent comment + external tracker issue closing:
    await openCaseBoard(manager);
    await manager.locator('details.issue-triage-panel > summary').click();
    await manager.locator('.issue-triage-cb[data-issue-id="ISS-58"]').click();
    await manager.locator('.issue-triage-cb[data-issue-id="ISS-59"]').click();
    await manager.locator('[data-bulk-mode="create"]').click();
    await manager.locator('[data-bulk-mode="create"]').press('Space');
    assert.equal(await manager.locator('.issue-bulk-mode-bar[role="group"]').getByRole('button', {pressed: true}).count(), 1);
    assert.deepEqual(await manager.locator('.issue-bulk-mode-chip').evaluateAll(chips =>
      chips.filter(chip => chip.selected).map(chip => chip.dataset.bulkMode)), ['create']);
    await manager.locator('details.issue-bulk-more > summary').click();
    await manager.locator('#bundle-case-id input').fill('CASE-BUNDLE-58');
    await manager.locator('#bundle-case-goal input').fill('유사 주문 타임아웃 및 풀 대기 이슈 통합 해결');
    await manager.locator('#submit-bundle-issues').click();
    await manager.getByText('선택한 이슈 2건으로 케이스(CASE-BUNDLE-58)를 만들었습니다.').first().waitFor();
    await revealKanbanCard(manager, 'CASE-BUNDLE-58');
    await manager.locator('#nerv-view md-outlined-card', {hasText: 'CASE-BUNDLE-58'}).first().waitFor();
    await manager.locator('#assign-target-case md-select-option[value="CASE-BUNDLE-58"]').waitFor({state: 'attached'});

    await manager.locator('.issue-triage-cb[data-issue-id="ISS-61"]').click();
    await manager.locator('[data-bulk-mode="assign"]').click();
    await manager.locator('#assign-target-case').click();
    await manager.locator('#assign-target-case md-select-option[value="CASE-11"]').click();
    await manager.waitForFunction(() => document.getElementById('assign-target-case')?.value === 'CASE-11');
    await manager.locator('#submit-assign-issues').click();
    await manager.getByText('선택한 이슈 1건을 기존 케이스(CASE-11)에 연결했습니다.').first().waitFor();
    await manager.waitForTimeout(350);

    await manager.locator('details[data-close-issue="ISS-60"] > summary').click();
    await manager.locator('details[data-close-issue="ISS-60"] .submit-close-issue').click();
    await manager.getByText('이슈(ISS-60)에 종결 댓글을 남기고 외부 트래커까지 닫았습니다.').first().waitFor();
    await manager.locator('#toggle-closed-issues-btn').click();
    await manager.locator('[data-issue-row="ISS-60"] .issue-resolution-note').waitFor();
    await manager.waitForTimeout(350);

    // Pre-decision mid-flight steering & interrupt from Case Board card -> Steering Cockpit (with recent agent output feed):
    await revealKanbanCard(manager, 'CASE-BUNDLE-58');
    await manager.locator('#nerv-view md-outlined-card[data-case-id="CASE-BUNDLE-58"] .case-output-preview').waitFor();
    await manager.locator('#nerv-view md-outlined-card[data-case-id="CASE-BUNDLE-58"] .case-steer-shortcut-btn').click();
    await manager.locator('#case-steering-cockpit[open]').waitFor();
    await manager.locator('#case-agent-output-feed .agent-request-block').getByText('유사 주문 타임아웃 및 풀 대기 이슈 통합 해결', {exact: false}).first().waitFor();
    await manager.locator('#case-agent-output-feed').getByText('ALTER TABLE', {exact: false}).first().waitFor();
    await manager.locator('.steering-presets md-suggestion-chip').nth(1).click();
    await manager.locator('#steer-pin-dossier').click();
    await manager.locator('#submit-steer-interrupt-steer').click();
    await manager.getByText('실행을 중단하고 새 지시를 적용했습니다 (CASE-BUNDLE-58).').first().waitFor();
    await manager.locator('#case-agent-output-feed').getByText('방향 재정렬 응답', {exact: false}).first().waitFor();
    await manager.locator('#case-steering-thread').getByText('실행 중단 후 새 지시 적용', {exact: true}).waitFor();
    await manager.locator('#case-steering-thread').getByText('운영 지침 고정됨', {exact: true}).waitFor();
    await openCaseBoard(manager);
    await revealKanbanCard(manager, 'CASE-BUNDLE-58');
    await manager.locator('#nerv-view md-outlined-card[data-case-id="CASE-BUNDLE-58"]').getByText('추가 지시 1건 등록됨').waitFor();

    // End-to-end Case lifecycle from Web UI (Create -> Investigate -> Submit Pact -> Inbox Approve -> Ratify -> Run):
    await openCaseBoard(manager);
    await manager.locator('details.new-case-panel > summary').click();
    await manager.locator('details.new-case-panel details.rel-advanced > summary').click();
    await manager.locator('#new-case-id input').fill('CASE-WEB-01');
    await manager.locator('#new-case-goal input').fill('웹 콘솔 전 주기 실행 검증');
    await manager.locator('#submit-new-case').click();
    await manager.locator('[data-case-detail="CASE-WEB-01"]').waitFor();
    await manager.waitForTimeout(350);
    await manager.locator('[data-case-tab="runs"]').click();
    if (await manager.locator('#case-steering-cockpit:not([open])').count()) {
      await manager.locator('#case-steering-cockpit > summary').click();
    }
    assert.equal(await manager.locator('#steer-directive-input').getAttribute('type'), 'textarea', 'case steer directive must be multi-line textarea');
    await manager.locator('#steer-session-select .session-suggest-field').click();
    assert.equal(await manager.locator('#steer-session-select [data-session-value="__new__"]').count(), 1, 'steer session picker must offer + Open new session');
    await manager.keyboard.press('Escape');
    await manager.locator('[data-case-tab="resources"]').click();
    await manager.locator('details.case-ops-panel summary').click();
    assert.equal(await manager.locator('#inv-question').getAttribute('type'), 'textarea', 'case investigate question must be multi-line textarea');
    await manager.locator('#inv-session-select .session-suggest-field').click();
    assert.equal(await manager.locator('#inv-session-select [data-session-value="__new__"]').count(), 1, 'investigate session picker must offer + Open new session');
    await manager.locator('#inv-session-select [data-session-value="__new__"]').click();
    await manager.locator('#inv-session-input input').fill('repro-sess-1');
    await manager.locator('#inv-question textarea').fill('배치 쿼리 경합 지점 확인\n락 대기 여부도 함께 조사');
    await manager.locator('#run-investigate-btn').click();
    await manager.getByText('원인 조사를 완료했습니다', {exact: false}).first().waitFor();
    await manager.locator('[data-case-tab="runs"]').click();
    await manager.locator('#case-agent-output-feed [data-session-id="repro-sess-1"]').filter({hasText: '배치 쿼리 경합 지점 확인'}).first().waitFor();
    await manager.locator('[data-case-tab="overview"]').click();
    await manager.locator('[data-case-detail="CASE-WEB-01"] .field[data-session-id="repro-sess-1"]').filter({hasText: '배치 쿼리 경합 지점 확인'}).waitFor();
    await manager.locator('[data-case-tab="resources"]').click();
    await manager.locator('#submit-pact-btn').click();
    await manager.getByText('실행 계획 승인을 요청했습니다', {exact: false}).first().waitFor();
    await manager.locator(`#railNav .dest[href="${base}/inbox"]`).click();
    const pactCard = manager.locator('#nerv-view md-outlined-card', {hasText: 'CASE-WEB-01'});
    await pactCard.getByText('(권장) 실행 계획 승인', {exact: true}).click();
    await manager.locator('#apply').click();
    await manager.getByText('결정을 기록했습니다.').first().waitFor();
    await openCaseBoard(manager);
    await revealKanbanCard(manager, 'CASE-WEB-01');
    await manager.locator('#nerv-view md-outlined-card', {hasText: 'CASE-WEB-01'}).locator('h2.card-link-title').click();
    await manager.locator('[data-case-tab="resources"]').click();
    await manager.locator('#ratify-pact-btn').waitFor();
    await manager.locator('#ratify-pact-btn').click();
    await manager.getByText('실행 계획을 승인했습니다', {exact: false}).first().waitFor();
    await manager.locator('#run-case-btn').waitFor();
    // Case execution picker must automatically inherit repro-sess-1 from investigation!
    assert.equal(await manager.locator('#run-session-select').getAttribute('data-selected-session'), 'repro-sess-1',
      'run session picker must auto-inherit investigation session repro-sess-1');
    await manager.locator('details.case-steps-editor summary').click();
    await manager.locator('#case-steps-textarea textarea').fill('[x] 원인 쿼리 경합 확인\n[-] 인덱스 힌트 적용\n[ ] 통합 회귀 검증');
    await manager.locator('#save-case-steps-btn').click();
    await manager.getByText('작업 단계를 갱신했습니다', {exact: false}).first().waitFor();
    await manager.locator('.case-stage-panel .case-stage-title').filter({hasText: '인덱스 힌트 적용'}).first().waitFor();
    await manager.locator('#run-session-select .session-suggest-field').click();
    assert.equal(await manager.locator('#run-session-select [data-session-value="repro-sess-1"][aria-selected="true"]').count(), 1, 'run session picker must mark repro-sess-1 selected');
    await manager.locator('#run-session-select [data-session-value="repro-sess-1"]').click();
    await manager.locator('#run-case-btn').click();
    await manager.getByText('케이스 격리 작업공간 실행 및 검증을 완료했습니다', {exact: false}).first().waitFor();

    // Direct end-to-end autonomous agent solve with multi-line Markdown details AND auto-generated Case ID (omitting BOTH #new-case-id and #new-case-goal!):
    await openCaseBoard(manager);
    await manager.locator('details.new-case-panel > summary').click();
    assert.equal(await manager.locator('#new-case-details').getAttribute('type'), 'textarea', 'new case details must be multi-line textarea');
    await manager.locator('#new-case-details textarea').fill('# 담당 에이전트 자율 수행 직결 검증\n- 재현 조건: 배치 웹훅 3회 연속 재시도\n- [ ] 멱등성 키 검증 추가\n- [ ] 통합 테스트 통과');
    await manager.locator('#submit-new-case').click();
    await manager.locator('[data-case-detail="CASE-22"]').waitFor();
    await manager.locator('[data-case-detail="CASE-22"] .case-details-box').getByText('재현 조건: 배치 웹훅 3회 연속 재시도', {exact: false}).first().waitFor();
    await manager.locator('.case-stage-panel .case-stage-title').filter({hasText: '멱등성 키 검증 추가'}).first().waitFor();
    await manager.locator('#solve-case-btn').click();
    await manager.getByText('컴패니언 자율 수행을 완료했습니다', {exact: false}).first().waitFor();

    // Releases: verify Plan Release + Milestone update + Request Deploy + CI/GitOps/Canary + Release Notes publishing!
    await manager.locator(`#railNav .dest[href="${base}/releases"]`).click();
    const traceGraph = manager.locator('svg.flow-svg.trace-graph').first();
    await traceGraph.waitFor();
    assert.ok(await traceGraph.locator('.flow-edge').first().evaluate(edge => edge.getTotalLength() > 0));
    await manager.locator('.ci-status-panel').first().waitFor();
    await manager.locator('.connector-workflows-panel').first().waitFor();
    await manager.locator('.gitops-panel').first().waitFor();
    // Verify the archive on the list before navigating to a single release.
    await manager.locator('#archived-releases-panel > summary').click();
    const archivedRelOrder = await manager.locator('#archived-releases-panel [data-archived-release]').evaluateAll(els => els.map(el => el.getAttribute('data-archived-release')));
    assert.deepEqual(archivedRelOrder.slice(0, 2), ['REL-2026.11.10', 'REL-2026.10.28'],
      'archived releases must be sorted by archived_at descending: ' + JSON.stringify(archivedRelOrder));
    await manager.locator('#release-scope-bar [data-release-scope="REL-2026.11.25"]').click();
    await manager.locator('.canary-panel').first().waitFor();
    await manager.locator('.published-docs-panel').first().waitFor();
    await manager.getByText('릴리즈 노트 (Obsidian)', {exact: true}).first().click();
    await manager.getByText('릴리즈 노트를 발행했습니다', {exact: false}).first().waitFor();
    await manager.waitForTimeout(350);
    await manager.locator('#rel-new-btn').click();
    await manager.locator('.new-release-panel').waitFor();
    await manager.locator('details.rel-advanced > summary').click();
    await manager.locator('#new-rel-id input').fill('REL-2026.12.20');
    await manager.locator('#new-rel-version input').fill('v1.9.0');
    await manager.locator('#propose-release').click();
    const proposedSteps = manager.locator('.rel-steps-editor .rel-step-input');
    await proposedSteps.first().waitFor();
    assert.deepEqual(await proposedSteps.evaluateAll(inputs => inputs.map(input => input.value)), ['저장소 회귀 테스트 실행', '스테이징 배포 검증']);
    assert.equal(await manager.locator('#new-rel-title input').inputValue(), 'orders-service 릴리즈');
    await proposedSteps.nth(0).locator('input').fill('통합 테스트 실행');
    await proposedSteps.nth(1).locator('input').fill('롤백 리허설 검증');
    await manager.locator('#new-rel-title input').fill('웹 콘솔 계획 출시');
    await manager.locator('#new-rel-sha input').fill('11223344556677889900aabbccddeeff00112233');
    if ((await manager.locator('#new-rel-rollback input').inputValue()).trim() === '') {
      await manager.locator('#new-rel-rollback input').fill('v1.8.0');
    }
    if (await manager.locator('#agent-dock:not(.collapsed)').count()) {
      await manager.locator('#dock-toggle').click();
    }
    await manager.locator('#submit-new-release').click();
    await revealKanbanCard(manager, '롤백 리허설 검증');
    await manager.locator('.milestone-board').getByText('롤백 리허설 검증', {exact: true}).first().waitFor();
    for (const msId of ['step-1', 'step-2']) {
      await revealKanbanCard(manager, '', `[data-milestone-key="REL-2026.12.20:${msId}"]`);
      await manager.locator(`[data-milestone-key="REL-2026.12.20:${msId}"] .ms-pass-btn`).click();
      await manager.getByText('검증 항목 상태를 갱신했습니다', {exact: false}).first().waitFor();
    }
    await manager.waitForTimeout(350);
    await manager.locator('#release-scope-bar [data-release-scope="REL-2026.12.20"]').click();
    const newRelCard = manager.locator('#nerv-view md-outlined-card', {hasText: 'REL-2026.12.20'});
    await newRelCard.locator('.request-deploy-btn').click();
    await manager.getByText('배포 승인을 요청했습니다', {exact: false}).first().waitFor();
    assert.equal(await manager.locator('.milestone-board .lane').count(), 4);
    assert.ok(await manager.locator('.rel-pipe-wrap .rel-pipe-stage').count() >= 1);

    // Runtimes & Autonomous Routines (accessed via Companion sub-tabs):
    await manager.locator(`#railNav .dest[href="${base}/companions"]`).click();
    await manager.locator('#companion-subtabs [data-companion-tab="agents"]').click();
    await manager.locator('#companion-workloads-panel table.workload-matrix-table').waitFor();
    assert.equal(await manager.locator('.squad-matrix:not(#companion-workloads-panel)').count(), 0,
      '/agents must not render duplicate SquadMatrix alongside #companion-workloads-panel');
    await manager.locator('#scheduler-routines-section').waitFor();
    await manager.locator('#scheduler-manage-routines-btn').waitFor();
    assert.equal(await manager.locator('#scheduler-routines-grid').count(), 0,
      '/agents must not render duplicate #scheduler-routines-grid after #1074');
    await revealKanbanCard(manager, '', '[data-agent-delegate="codex"]');
    await manager.locator('[data-agent-delegate="codex"] .agent-recent-output').waitFor();
    await revealKanbanCard(manager, '', '[data-agent-delegate="opencode"]');
    await manager.locator('[data-agent-delegate="opencode"] .agent-recent-output .agent-request-block').getByText('최소 재현 테스트 확보', {exact: false}).first().waitFor();
    await manager.locator('[data-agent-delegate="opencode"] .agent-recent-output').getByText('GOGC=50', {exact: false}).first().waitFor();
    await manager.waitForTimeout(350);
    await revealKanbanCard(manager, '', '[data-agent-delegate="codex"]');
    const codexHaltBtn = manager.locator('[data-agent-delegate="codex"] .agent-interrupt-btn');
    await codexHaltBtn.waitFor();
    await codexHaltBtn.click();
    await codexHaltBtn.waitFor({state: 'detached'});
    assert.equal(await manager.locator('.agent-board .lane').count(), 4);
    await manager.locator('#scheduler-manage-routines-btn').click();
    await manager.waitForURL(/\/work\/routines/);
    await manager.locator('.work-list').getByText('일일 주문 조회 p99 지연 회귀 점검', {exact: false}).first().waitFor();

    // Cost & Approval Quality screen (accessed via Companion sub-tabs):
    await manager.locator(`#railNav .dest[href="${base}/companions"]`).click();
    await manager.locator('#companion-subtabs [data-companion-tab="cost"]').click();
    await manager.locator('.cost-kpi-panel').waitFor();
    await manager.getByText('심사 품질 양호', {exact: true}).first().waitFor();

    // Settings & Doctor screen + Background Scheduler (#533) + Workspace shared/local scope (#521/#522):
    await manager.locator('#open-settings').click();
    await manager.locator('.doctor-panel').waitFor();
    await manager.getByText('정상 통과', {exact: true}).first().waitFor();
    await manager.getByText('opencode v2.2.7', {exact: false}).first().waitFor();
    await manager.locator('#settings-scheduler-panel').waitFor();
    await manager.locator('#settings-scheduler-panel').getByText('즉시 실행', {exact: true}).first().click();
    await manager.getByText('즉시 동기화 완료', {exact: false}).first().waitFor();
    await manager.locator('#settings-tab-access').click();
    await manager.locator('#user-form').waitFor();
    const userFormLayout = await manager.evaluate(() => {
      const form = document.getElementById('user-form');
      const ids = ['user-type', 'user-subject', 'user-role', 'user-scope'];
      const rects = ids.map(id => document.getElementById(id).getBoundingClientRect());
      const formRect = form.getBoundingClientRect();
      return {
        singleRow: rects.every(r => Math.abs(r.top - rects[0].top) <= 2),
        fitsForm: rects.every(r => r.right <= formRect.right + 1),
        subjectWidest: rects[1].width > rects[0].width && rects[1].width > rects[2].width && rects[1].width > rects[3].width
      };
    });
    assert(userFormLayout.singleRow && userFormLayout.fitsForm && userFormLayout.subjectWidest,
      'local user management inputs must sit in one proportioned row on desktop: ' + JSON.stringify(userFormLayout));
    await manager.locator('#settings-tab-resources').click();
    await manager.locator('#workspace-form .sync-scope-badge.is-shared').first().waitFor();
    await manager.waitForFunction(() => document.getElementById('workspace-edit')?.options.length >= 2);
    await manager.locator('#add-int-name input').fill('github-orders');
    await manager.locator('#add-int-auth input').fill('GITHUB_APP_TOKEN');
    await manager.locator('#add-int-btn').click();
    await manager.locator('#save-settings-btn').click();
    await manager.getByText('런타임 설정(nerv.toml)을 저장하고 즉시 반영했습니다.').first().waitFor();
    const ghSaved = await manager.evaluate(async () => {
      const r = await fetch('/api/settings?zone=secure', {headers: {'X-Nerv-Token': 'demo-manager'}});
      const j = await r.json();
      return (j.integrations || []).find(i => i.name === 'github-orders');
    });
    assert.equal(ghSaved?.auth_env, 'GITHUB_APP_TOKEN');
    assert.equal(ghSaved?.repo, 'acme/orders-service');
    assert.equal(ghSaved?.zone, 'secure');
    assert.deepEqual(ghSaved?.required_workflows, ['ci.yml', 'e2e-canary.yml']);

    // Return to /agents via Companion sub-tabs to verify live simulator over the fake WebSocket:
    await manager.locator(`#railNav .dest[href="${base}/companions"]`).click();
    await manager.locator('#companion-subtabs [data-companion-tab="agents"]').click();
    assert.equal(await manager.evaluate(() => window.__nerv_stream_status?.getValue().state), 'live');
    // PR #464 hides #stream while healthy/live; verify live event delivery via __nerv_events instead.
    const liveEventResult = await manager.evaluate(() => new Promise(resolve => {
      let received = false;
      const sub = window.__nerv_events?.subscribe(() => { received = true; });
      const ticked = window.__nervDemoTick();
      setTimeout(() => {
        sub?.unsubscribe();
        const streamEl = document.getElementById('stream');
        resolve({
          ticked,
          received,
          streamLive: Boolean(streamEl?.classList.contains('live')),
          streamHidden: Boolean(streamEl?.hidden),
          state: window.__nerv_stream_status?.getValue()?.state,
        });
      }, 250);
    }));
    assert(liveEventResult.ticked, 'demo simulator should advance something');
    assert.equal(liveEventResult.state, 'live', 'stream status must remain live after demo tick');
    assert(liveEventResult.streamLive && liveEventResult.streamHidden,
      '#stream must remain hidden with .live class while connected: ' + JSON.stringify(liveEventResult));
    assert(liveEventResult.received, 'live WebSocket event should arrive on __nerv_events after demo tick');
    assert.deepEqual(await manager.evaluate(() => performance.getEntriesByType('resource').filter(r => r.name.includes('/api/events')).length), 0);

    // Release Project Management UX: full-width layout check, unregistered repo quick-add recommendation, preflight validation, create, release auto-fill shortcut, delete
    await manager.locator(`#railNav .dest[href="${base}/releases"]`).click();
    await manager.locator('#rel-tab-projects').click();
    const ordersProjCard = manager.locator('.proj-card[data-project-id="orders-api"]');
    await ordersProjCard.waitFor();
    await manager.waitForTimeout(350);
    const projLayout = await manager.evaluate(() => {
      const view = document.getElementById('nerv-view').getBoundingClientRect();
      const tabsBar = document.querySelector('.rel-tabs-bar').getBoundingClientRect();
      const mgr = document.querySelector('.proj-manager').getBoundingClientRect();
      const visibleBoardPanels = [...document.getElementById('nerv-view').children]
        .filter(el => !el.hidden && !el.classList.contains('rel-tabs-bar') && !el.classList.contains('proj-manager')).length;
      return {
        viewW: Math.round(view.width),
        tabsW: Math.round(tabsBar.width),
        mgrW: Math.round(mgr.width),
        tabsFull: tabsBar.width >= view.width * 0.98,
        mgrFull: mgr.width >= view.width * 0.98,
        mgrRightBelowTabs: mgr.top >= tabsBar.bottom - 1 && mgr.top <= tabsBar.bottom + 40,
        visibleBoardPanels,
        noHScroll: document.documentElement.scrollWidth <= innerWidth + 1
      };
    });
    assert.ok(projLayout.tabsFull && projLayout.mgrFull && projLayout.mgrRightBelowTabs && projLayout.visibleBoardPanels === 0 && projLayout.noHScroll,
      'project management view must span full width directly below tab bar with no stale board panels or overflow: ' + JSON.stringify(projLayout));
    await ordersProjCard.locator('[data-proj-action="validate"]').click();
    await ordersProjCard.locator('.proj-validation.is-ok').waitFor();
    // Selecting a repository leaves the CI connection for the operator to choose.
    await manager.locator('[data-quick-repo="payments-service"]').click();
    await manager.locator('#proj-form').waitFor();
    assert.match(new URL(manager.url()).pathname, at('/releases/stages/new'));
    assert.equal(await manager.locator('#proj-id input').inputValue(), 'payments-service');
    assert.equal(await manager.locator('#proj-ci').evaluate(el => el.value || ''), '');
    await manager.locator('#proj-name input').fill('결제 서비스');
    await manager.locator('#proj-desc textarea').fill('결제 서비스 스테이징 배포 및 회귀 검증 스테이지');
    await manager.locator('#proj-submit-btn').click();
    await manager.locator('.proj-card[data-project-id="payments-service"]').waitFor();
    await manager.locator('.proj-card[data-project-id="payments-service"] [data-proj-action="delete"]').click();
    await manager.locator('#confirm-guard-check').waitFor();
    await manager.locator('#confirm-guard-check').click();
    await manager.locator('#apply').click();
    await manager.locator('.proj-card[data-project-id="payments-service"]').waitFor({state: 'detached'});
    assert.equal(await manager.locator('.proj-card[data-project-id="payments-service"]').count(), 0, 'deleted project card must disappear');
    await manager.locator('#rel-tab-board').click();
    await manager.locator('#rel-new-btn').click();
    await manager.locator('.new-release-panel').waitFor();
    assert.match(new URL(manager.url()).pathname, at('/releases/new'));
    await manager.locator('#rel-back-btn').click();

    // CASE-NERV-582 / CASE-NERV-626: real Chromium E2E for Control & Alt hold-to-peek shortcut overlay
    await manager.keyboard.down('Control');
    await manager.locator('#shortcut-peek-overlay:not([hidden])').waitFor({state: 'visible', timeout: 3000});
    const peekCheck = await manager.evaluate(() => ({
      badges: document.querySelectorAll('#shortcut-peek-overlay .shortcut-peek-badge').length,
      legend: Boolean(document.querySelector('#shortcut-peek-overlay .shortcut-peek-legend')),
    }));
    assert.ok(peekCheck.badges > 0 && peekCheck.legend,
      'Control hold must render shortcut peek badges and legend in Chromium: ' + JSON.stringify(peekCheck));
    await manager.keyboard.up('Control');
    await manager.locator('#shortcut-peek-overlay').waitFor({state: 'hidden', timeout: 3000});

    await manager.locator('#zone').click().then(()=>manager.locator('#zone md-select-option[value="open"]').click());
    await manager.locator(`#railNav .dest[href="${base}/hub"]`).click();
    await manager.locator('.hub-wiki-tree-item[data-artifact-ref="specs/team-plan-features.public@v1"]').click();
    await manager.getByText('specs/team-plan-features.public @v1').waitFor();
    for (const slug of ['/releases', '/companions']) {
      await manager.locator(`#railNav .dest[href="${base}${slug}"]`).click();
      await manager.locator('#nerv-view md-outlined-card, #nerv-view .empty, #nerv-view .flow-panel').first().waitFor();
    }
    for (const tab of ['agents', 'cost']) {
      await manager.locator(`#companion-subtabs [data-companion-tab="${tab}"]`).click();
      await manager.locator('#nerv-view md-outlined-card, #nerv-view .empty, #nerv-view .flow-panel').first().waitFor();
    }

    const viewer = await open();
    await viewer.getByText('열람자로 체험', {exact: true}).click();
    await viewer.locator('#workspace').waitFor();
    await viewer.locator('.dash-actions').waitFor();
    assert.match(new URL(viewer.url()).pathname, at('/dashboard'));
    await viewer.locator(`#railNav .dest[href="${base}/work"]`).click();
    assert.equal(await viewer.locator('#zone').evaluate(el=>el.disabled===true), true);
    assert.equal(await viewer.locator(`#railNav .dest[href="${base}/inbox"]`).count(), 0);
    await viewer.locator('.work-card').first().waitFor();
    assert.match(new URL(viewer.url()).pathname, at('/work'));
    assert.equal(await viewer.locator('.work-tools a').count(), 0, 'viewer must not have registration actions');
    assert.equal(await viewer.locator('.work-card', {hasText: 'CASE-18'}).count(), 0);
    await viewer.locator('.work-tabs a[href$="/work/cases"]').click();
    await viewer.locator('.case-board md-outlined-card').first().waitFor();
    assert.equal(await viewer.locator('#nerv-view md-outlined-card', {hasText: 'CASE-18'}).count(), 0, 'viewer must not see secure cases');
    assert.equal(await viewer.locator('#nerv-view', {hasText: 'ALTER TABLE'}).count(), 0, 'viewer must not see secure agent outputs');
    await viewer.setViewportSize({width: 375, height: 760});
    assert(await viewer.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    await viewer.locator('.case-board .lanes .lane').first().waitFor();
    assert.equal(await viewer.locator('.stage-pipeline').count(), 0);
    // Measure settled card sizes after the viewport change and entrance animation.
    await viewer.locator(".case-board").evaluate(board => Promise.all(board.getAnimations({subtree: true})
      .filter(a => Number.isFinite(a.effect?.getComputedTiming().endTime))
      .map(a => a.finished.catch(() => {}))));
    const laneCarousel = await viewer.evaluate(() => {
      const lanes = document.querySelector('.case-board .lanes');
      const laneEls = Array.from(document.querySelectorAll('.case-board .lanes > .lane'));
      const bodies = laneEls.map(el => el.querySelector('.lane-body')).filter(Boolean);
      const stages = document.querySelectorAll('.case-board .lane-carousel-stage').length;
      const maxVisiblePerLane = bodies.reduce((m, b) => {
        const vis = Array.from(b.children).filter(ch => !ch.classList.contains('lane-empty') && !ch.hidden).length;
        return Math.max(m, vis);
      }, 0);
      return {
        laneCount: laneEls.length,
        stages,
        maxVisiblePerLane,
        lanesNoHorizontalOverflow: lanes ? lanes.scrollWidth <= lanes.clientWidth + 2 : false,
        allBodiesNoVerticalScroll: bodies.length > 0 && bodies.every(b => b.scrollHeight <= b.clientHeight + 2),
        allBodiesNoHorizontalScroll: bodies.length > 0 && bodies.every(b => b.scrollWidth <= b.clientWidth + 2),
      };
    });
    assert.equal(laneCarousel.laneCount, 4, `mobile case-board must render 4 lanes: ${JSON.stringify(laneCarousel)}`);
    assert.equal(laneCarousel.stages, 4, `each lane must render lane-carousel-stage: ${JSON.stringify(laneCarousel)}`);
    assert.ok(laneCarousel.maxVisiblePerLane <= 1, `each lane must show at most 1 active card: ${JSON.stringify(laneCarousel)}`);
    assert.equal(laneCarousel.lanesNoHorizontalOverflow, true, 'single-card lane carousels must eliminate horizontal scroll on kanban board');
    assert.equal(laneCarousel.allBodiesNoVerticalScroll, true, 'lane bodies must not have nested vertical scroll');
    assert.equal(laneCarousel.allBodiesNoHorizontalScroll, true, 'lane bodies must not have nested horizontal scroll');
    await viewer.locator('#railBar md-navigation-tab[data-href$="/releases"]').click();
    await viewer.locator('svg.flow-svg.flow-vertical').first().waitFor();
    assert.equal(await viewer.evaluate(() => {
      const fs = document.querySelector('.flow-scroll');
      return fs ? fs.scrollWidth <= fs.clientWidth + 2 : false;
    }), true, 'vertical FlowGraph must fit mobile width without horizontal scroll');
    await viewer.locator('#logout').click();
    await viewer.locator('#login').waitFor();

    // CASE-NERV-1276: 390px mobile + 1440px desktop per-plugin disable/unregister isolation with agent-dock & sibling features
    const p1276 = await open();
    await p1276.setViewportSize({width: 390, height: 844});
    await p1276.getByText('관리자로 체험', {exact: true}).click();
    await p1276.locator('#workspace').waitFor();
    await p1276.locator('.dash-actions').waitFor();
    assert(await p1276.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), '390px dashboard must have zero horizontal overflow');
    const isolationReport = await p1276.evaluate(() => {
      const R = window.NervExtensions;
      if (!R) throw new Error('window.NervExtensions missing');
      const targets = [
        { id: 'inbox', path: '/inbox' },
        { id: 'releases', path: '/releases' },
        { id: 'cases', path: '/work' },
        { id: 'seats', path: '/companions' }
      ];
      const results = [];
      for (const t of targets) {
        const snap = R.getPlugin(t.id);
        const modSnap = R.getRawFeatureModule(t.id);
        R.setPluginEnabled(t.id, false);
        const menuRemoved = !document.querySelector(`#railBar [data-guide-menu="${t.id}"]`) && !document.querySelector(`#railNav [data-guide-menu="${t.id}"]`);
        const inboxToggleHidden = t.id !== 'inbox' ? true : Boolean(document.getElementById('inbox-drawer-toggle')?.hidden);
        const siblingsOk = targets.filter(o => o.id !== t.id).every(o =>
          Boolean(document.querySelector(`#railBar [data-guide-menu="${o.id}"]`)) && R.isPluginEnabled(o.id)
        );
        const dockEl = document.getElementById('agent-dock');
        const dockSeatEl = document.getElementById('dock-seat');
        const dockInputEl = document.getElementById('dock-input');
        const dockOk = Boolean(dockEl && !dockEl.hidden && dockSeatEl && dockInputEl);

        // Unregister & verify no resurrection, then re-register cleanly
        R.unregisterPlugin(t.id);
        const stillRemovedAfterUnreg = !document.querySelector(`#railBar [data-guide-menu="${t.id}"]`);
        R.registerPlugin({
          id: snap.id, builtin: snap.builtin, order: snap.order,
          extension_points: snap.extension_points, route: snap.route,
          subtab: snap.subtab, entityLinks: snap.entityLinks, menu: snap.menu
        });
        if (modSnap) R.attachFeatureModule(t.id, modSnap);
        const restoredCount = document.querySelectorAll(`#railBar [data-guide-menu="${t.id}"]`).length;
        results.push({ id: t.id, menuRemoved, inboxToggleHidden, siblingsOk, dockOk, stillRemovedAfterUnreg, restoredCount });
      }
      return results;
    });
    for (const r of isolationReport) {
      assert.equal(r.menuRemoved, true, `390px disabled ${r.id} must be removed from nav: ${JSON.stringify(r)}`);
      assert.equal(r.inboxToggleHidden, true, `390px disabled inbox must hide #inbox-drawer-toggle: ${JSON.stringify(r)}`);
      assert.equal(r.siblingsOk, true, `390px sibling plugins must stay intact when ${r.id} disabled: ${JSON.stringify(r)}`);
      assert.equal(r.dockOk, true, `390px #agent-dock must stay mounted & operational when ${r.id} disabled: ${JSON.stringify(r)}`);
      assert.equal(r.stillRemovedAfterUnreg, true, `390px unregistered ${r.id} must not resurrect: ${JSON.stringify(r)}`);
      assert.equal(r.restoredCount, 1, `390px re-registered ${r.id} must restore exactly 1 nav item: ${JSON.stringify(r)}`);
    }
    // Verify #agent-dock opens & closes cleanly at 390px after all plugin toggles
    await p1276.locator('#dock-toggle').click();
    await p1276.locator('#dock-input').waitFor({state: 'visible'});
    await p1276.locator('#dock-toggle').click();
    await p1276.setViewportSize({width: 1440, height: 900});
    assert(await p1276.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), '1440px dashboard must have zero horizontal overflow after plugin isolation');
    await p1276.close();
    console.log('PASS CASE-NERV-1276 390px/1440px per-plugin disable/unregister isolation & agent-dock integrity');

    assert.deepEqual(errors, []);
    await require('./seat-memory.cjs')(browser, url);
    await checkReleaseCheckboxes(browser, url);
    console.log('PASS - demo manager inbox, declassify, new case, case report, gitops/canary/release notes, scheduler, cost, settings/doctor, zone switch, viewer isolation, mobile, logout');
  } finally {
    await browser.close();
  }
}
run().catch(err => { console.error(err); process.exitCode = 1; });
