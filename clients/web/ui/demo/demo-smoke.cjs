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
    const page = await browser.newPage({locale:'ko-KR'});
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
    await manager.locator('#nerv-view md-outlined-card').first().waitFor();
    assert.equal(await manager.locator('#nerv-view md-outlined-card:not([data-handoff])').count(), 3, 'inbox should show 3 demo decisions');
    assert.equal(await manager.locator('[data-handoff]').count(), 2);
    assert.match(new URL(manager.url()).pathname, at('/inbox'));

    const declassCard = manager.locator('#nerv-view md-outlined-card', {hasText: 'dec_20261128_002'});
    assert.equal(await declassCard.locator('.inquiry-input').getAttribute('type'), 'textarea', 'demo inquiry input must be multi-line textarea');
    await declassCard.locator('.inquiry-input textarea').fill('내부 테이블 이름이 완전히 제외됐나요?');
    await declassCard.locator('.inquiry-send').click();
    await declassCard.locator('details.inquiry-collapse summary').click();
    await declassCard.getByText('에이전트 답변 - 검증 안 됨', {exact: true}).waitFor();
    await declassCard.locator('.inquiry-turn .inquiry-a .md-prose strong').first().waitFor();
    await declassCard.locator('.inquiry-turn .inquiry-a .md-prose code.md-inline-code').first().waitFor();
    await declassCard.locator('.inquiry-turn .inquiry-a .md-prose ul.md-list li').first().waitFor();

    const approveBtn = declassCard.getByText('(권장) 개방 구역에 게시 승인', {exact: true});
    assert.notEqual(await approveBtn.getAttribute('disabled'), null, 'demo high-risk approval must start disabled');
    await declassCard.locator('details.evidence-gate summary').click();
    await declassCard.locator('md-filled-button:not([disabled])').filter({hasText: '(권장) 개방 구역에 게시 승인'}).waitFor();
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

    await manager.locator(`#railNav .dest[href="${base}/cases"]`).click();
    await manager.locator('.stage-pipeline .pipeline-chip').first().waitFor();
    await manager.locator('.squad-matrix table.matrix-table').waitFor();
    await manager.locator('details.new-case-panel summary').waitFor();
    assert.equal(await manager.locator('.case-board .lane').count(), 4);
    await manager.locator('#nerv-view md-outlined-card').first().waitFor();
    assert.equal(await manager.locator('.case-board md-outlined-card', {hasText: '원인 탐색 중 (ETA 산출 전)'}).count(), 0,
      'case cards must not show stale pre-ETA forecast stage text');
    assert.equal(await manager.locator('.case-board md-outlined-card', {hasText: '예측 단계'}).count(), 0,
      'case cards must omit forecast stage row when no ETA is available');
    assert.equal(await manager.locator('.case-board md-outlined-card .agent-runtime-badge').count(), 0,
      'case board cards must not show global agent runtime status badges');
    await manager.locator('#nerv-view md-outlined-card', {hasText: 'CASE-11'}).locator('h2.card-link-title').click();
    await manager.locator('.depth-crumb').waitFor();
    assert.equal(await manager.locator('[data-case-detail] .agent-runtime-badge').count(), 0,
      'case detail card must not show global agent runtime status badges');
    assert.equal(await manager.locator('#nerv-view').getAttribute('data-motion'), 'depth-down');
    await manager.getByText('증거 확보', {exact: true}).waitFor();
    await manager.locator('[data-case-tab="resources"]').click();
    await manager.locator('details.attach-doc-panel summary').waitFor();
    await manager.locator('[data-case-tab="overview"]').click();
    await manager.locator('svg.flow-svg.dag-graph .flow-node').first().waitFor();
    { const gs=await manager.evaluate(()=>(()=>{const gs=[...document.querySelectorAll('svg.flow-svg')].map(svg=>({cls:svg.getAttribute('class'),vb:svg.viewBox.baseVal.width,w:Math.round(svg.getBoundingClientRect().width),box:Math.round(svg.parentElement.clientWidth)}));return gs;})());
      assert(gs.some(g=>g.vb<g.box-40),'case dag: need a graph narrower than its panel to test upscaling: '+JSON.stringify(gs));
      assert(gs.every(g=>g.w<=g.vb+1),'case dag: flow graph upscaled beyond its drawn size: '+JSON.stringify(gs)); }
    assert.equal(await manager.locator('.task-board .lane').count(), 4);
    assert.match(new URL(manager.url()).pathname, at('/cases/CASE-11'));

    // Closed case CASE-07: verify Confluence & Obsidian completion report publishing, plus Case Archiving & Archive Search!
    await manager.locator(`#railNav .dest[href="${base}/cases"]`).click();
    await manager.locator('#nerv-view md-outlined-card', {hasText: 'CASE-07'}).locator('h2.card-link-title').click();
    await manager.locator('[data-case-tab="resources"]').click();
    await manager.locator('.published-docs-panel').waitFor();
    await manager.getByText('보고서 발행 (Confluence)', {exact: true}).click();
    await manager.getByText('컨플루언스 완료 보고서를 발행했습니다', {exact: false}).waitFor();
    await manager.locator(`#railNav .dest[href="${base}/cases"]`).click();
    const casesBadgeBeforeArch = await manager.evaluate(href => Number(document.querySelector(`#railNav .dest[href="${href}"]`)?.badgeValue || 0), `${base}/cases`);
    await manager.locator('md-outlined-card[data-case-id="CASE-07"] .archive-case-btn').click();
    await manager.getByText('케이스(CASE-07)를 아카이브했습니다.', {exact: false}).first().waitFor();
    assert.equal(await manager.locator('.case-board md-outlined-card[data-case-id="CASE-07"]').count(), 0, 'archived case must disappear from active Kanban board');
    assert.equal(await manager.locator('.squad-matrix .squad-row-head', {hasText: 'CASE-07'}).count(), 0, 'archived case must disappear from squad matrix');
    const casesBadgeAfterArch = await manager.evaluate(href => Number(document.querySelector(`#railNav .dest[href="${href}"]`)?.badgeValue || 0), `${base}/cases`);
    assert.equal(casesBadgeAfterArch, casesBadgeBeforeArch - 1, 'archiving a case must decrement the Cases menu badge count');
    await manager.locator('#archived-cases-panel > summary').click();
    await manager.locator('#archive-case-search input').fill('웹훅');
    await manager.locator('[data-archived-case="CASE-07"]').waitFor();
    await manager.locator('#archive-case-search input').fill('존재하지않는검색어999');
    assert.equal(await manager.locator('[data-archived-case="CASE-07"]').count(), 0, 'non-matching archive search must hide non-matching archived cases');
    await manager.locator('#archive-case-search input').fill('');
    await manager.locator('[data-archived-case="CASE-07"] .unarchive-case-btn').click();
    await manager.locator('.case-board md-outlined-card[data-case-id="CASE-07"]').waitFor();
    await manager.locator('.squad-matrix .squad-row-head', {hasText: 'CASE-07'}).waitFor();
    const casesBadgeRestored = await manager.evaluate(href => Number(document.querySelector(`#railNav .dest[href="${href}"]`)?.badgeValue || 0), `${base}/cases`);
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
    await manager.locator('svg.flow-svg.lineage-graph .flow-edge').first().waitFor();
    assert.equal(await manager.locator('.hub-board .lane').count(), 3);
    await manager.locator('details.declass-request-box summary').first().click();
    await manager.locator('.declass-summary-input textarea').first().fill('외부 공개용 기능 요약: 팀 멤버 수 기준 단순 과금 구조 안내');
    await manager.locator('.submit-declass-btn').first().click();
    await manager.getByText('반출 승인을 요청했습니다', {exact: false}).first().waitFor();

    // Seats provisioning (with capability template, opencode harness, custom instructions, & scanline z-index behind #rail):
    await manager.locator(`#railNav .dest[href="${base}/seats"]`).click();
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
    await manager.locator('#new-seat-instructions textarea').fill('검증 근거를 함께 기록');
    await manager.locator('#submit-new-seat').click();
    await manager.getByText('담당 에이전트를 등록했습니다', {exact: false}).first().waitFor();
    await manager.locator('[data-seat-card="billing-api"]').filter({hasText: '검증 근거를 함께 기록'}).first().waitFor();
    await manager.locator('[data-seat-card="billing-api"]').filter({hasText: 'anthropic'}).first().waitFor();
    await manager.locator('[data-seat-card="billing-api"]').filter({hasText: 'claude-sonnet-4-6'}).first().waitFor();
    await manager.locator('[data-seat-card="billing-api"]').filter({hasText: '이미지 입력 필수'}).first().waitFor();
    const billingCard = manager.locator('[data-seat-card="billing-api"]');
    assert.equal(await billingCard.locator('.delete-seat-btn').count(), 0, 'list cards must hide deletion');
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
    await manager.setViewportSize(desktopSize);
    await manager.locator('[data-seat-card="billing-api"] .dream-seat-btn').click();
    await manager.getByText('업무 기록을 정리했습니다', {exact: false}).first().waitFor();
    const seatFooterBox = await manager.evaluate(() => {
      const foot = document.querySelector('[data-seat-card="billing-api"] > footer');
      const btns = [...foot.querySelectorAll('md-outlined-button')];
      const fr = foot.getBoundingClientRect();
      const b0 = btns[0].getBoundingClientRect(), b1 = btns[1].getBoundingClientRect();
      return {
        count: btns.length,
        sameRow: Math.abs(b0.top - b1.top) <= 2,
        fillsCardWidth: Math.abs((b0.width + b1.width + 8) - fr.width) <= 4
      };
    });
    assert(seatFooterBox.count === 2 && seatFooterBox.sameRow && seatFooterBox.fillsCardWidth,
      'seat card footer buttons must sit side-by-side filling card width: ' + JSON.stringify(seatFooterBox));
    await manager.locator('[data-seat-card="billing-api"] .ask-seat-shortcut-btn').click();
    assert.equal(await manager.locator('#ask-seat-question').getAttribute('type'), 'textarea', 'seat ask question must be multi-line textarea');
    assert.equal(await manager.locator('.session-tab-bar [data-session-chip]').count(), 0,
      'the static demo has saved conversations but no running worker');
    // Existing active session (resume-cli-01) must be automatically selected by default so agents keep reusing existing sessions!
    await manager.locator('#seat-console-thread .inquiry-turn').filter({hasText: '기존 CLI 세션에서 기록된 /resume 답변 본문입니다.'}).first().waitFor();
    await manager.locator('#ask-seat-session-select .session-suggest-field').click();
    assert.equal(await manager.locator('#ask-seat-session-select [data-session-value="__new__"]').count(), 1, 'seat session suggest box must offer + Open new session');
    await manager.locator('#ask-seat-session-select [data-session-value="default"]').click();
    await manager.locator('#ask-seat-question textarea').fill('과금 이벤트 멱등성 키 규칙 알려줘\n중복 결제 방지 조건도 정리해 줘');
    await manager.locator('#submit-seat-ask').click();
    await manager.getByText('담당 에이전트(billing-api)의 응답이 도착했습니다.', {exact: false}).first().waitFor();
    await manager.locator('#seat-console-thread .inquiry-turn').filter({hasText: '[default]'}).first().waitFor();
    await manager.locator('#new-seat-session-chip').click();
    await manager.locator('#ask-seat-question textarea').fill('두 번째 독립 세션 질문입니다');
    await manager.locator('#submit-seat-ask').click();
    await manager.locator('#seat-console-thread .inquiry-turn').filter({hasText: '[s-3]'}).first().waitFor();
    // Search sessions by conversation message content inside SessionSuggestBox!
    await manager.locator('#ask-seat-session-select .session-suggest-field').click();
    await manager.locator('#ask-seat-session-select .session-suggest-field input').fill('중복 결제 방지');
    await manager.locator('#ask-seat-session-select [data-session-value="default"]').waitFor();
    await manager.locator('#ask-seat-session-select [data-session-value="default"]').click();
    await manager.locator('#seat-console-thread .inquiry-turn').filter({hasText: '과금 이벤트 멱등성 키 규칙 알려줘'}).first().waitFor();
    // Search deep /resume transcript content inside SessionSuggestBox!
    await manager.locator('#ask-seat-session-select .session-suggest-field').click();
    await manager.locator('#ask-seat-session-select .session-suggest-field input').fill('기록된 /resume 답변');
    await manager.locator('#ask-seat-session-select [data-session-value="resume-cli-01"]').waitFor();
    await manager.locator('#ask-seat-session-select [data-session-value="resume-cli-01"]').click();
    await manager.locator('#seat-console-thread .inquiry-turn').filter({hasText: '기존 CLI 세션에서 기록된 /resume 답변 본문입니다.'}).first().waitFor();
    await manager.locator('#ask-seat-question textarea').fill('이어가는 후속 질문입니다');
    await manager.locator('#submit-seat-ask').click();
    await manager.locator('#seat-console-thread .inquiry-turn').filter({hasText: '기존 CLI 세션에서 기록된 /resume 답변 본문입니다.'}).first().waitFor();
    await manager.locator('#seat-console-thread .inquiry-turn').filter({hasText: '이어가는 후속 질문입니다'}).first().waitFor();
    const detailDeleteLayout = await manager.evaluate(() => {
      const card = document.querySelector('[data-seat-card="billing-api"]');
      const header = card.querySelector(':scope > header');
      const code = card.querySelector(':scope > header > code');
      const foot = card.querySelector(':scope > footer');
      const del = card.querySelector(':scope > .delete-seat-btn');
      const range = document.createRange();
      const labelText = document.createTreeWalker(code, NodeFilter.SHOW_TEXT).nextNode();
      range.selectNodeContents(labelText);
      return {
        inHeader: Boolean(header && header.querySelector('.delete-seat-btn')),
        belowFooter: Boolean(foot && del && del.getBoundingClientRect().top >= foot.getBoundingClientRect().bottom - 1),
        labelLines: range.getClientRects().length,
        labelClipped: code.scrollWidth > code.clientWidth + 1
      };
    });
    assert.equal(detailDeleteLayout.inHeader, false, 'delete button must not appear inside seat card header');
    assert.equal(detailDeleteLayout.belowFooter, true, 'delete button must sit below detail card footer');
    assert.equal(detailDeleteLayout.labelLines, 1, 'detail card template label must stay on one line');
    assert.equal(detailDeleteLayout.labelClipped, false, 'detail card template label must not be clipped');
    await manager.locator('[data-seat-card="billing-api"] .delete-seat-btn').click();
    await manager.locator('#apply').click();
    await manager.getByText('담당 에이전트를 삭제했습니다 (billing-api).', {exact: false}).first().waitFor();
    assert.equal(await manager.locator('[data-seat-card="billing-api"]').count(), 0, 'deleted seat card must disappear');

    // Multi-issue bundling, active-case assignment, and agent comment + external tracker issue closing:
    await manager.locator(`#railNav .dest[href="${base}/cases"]`).click();
    await manager.locator('details.issue-triage-panel > summary').click();
    await manager.locator('.issue-triage-cb[data-issue-id="ISS-58"]').check();
    await manager.locator('.issue-triage-cb[data-issue-id="ISS-59"]').check();
    await manager.locator('#bundle-case-id input').fill('CASE-BUNDLE-58');
    await manager.locator('#bundle-case-goal input').fill('유사 주문 타임아웃 및 풀 대기 이슈 통합 해결');
    await manager.locator('#submit-bundle-issues').click();
    await manager.getByText('선택한 이슈 2건으로 케이스(CASE-BUNDLE-58)를 만들었습니다.').first().waitFor();
    await manager.locator('#nerv-view md-outlined-card', {hasText: 'CASE-BUNDLE-58'}).first().waitFor();
    await manager.locator('#assign-target-case md-select-option[value="CASE-BUNDLE-58"]').waitFor({state: 'attached'});

    await manager.locator('.issue-triage-cb[data-issue-id="ISS-61"]').check();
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
    await manager.locator('#nerv-view md-outlined-card[data-case-id="CASE-BUNDLE-58"] .case-output-preview').waitFor();
    await manager.locator('#nerv-view md-outlined-card[data-case-id="CASE-BUNDLE-58"] .case-steer-shortcut-btn').click();
    await manager.locator('#case-steering-cockpit[open]').waitFor();
    await manager.locator('#case-agent-output-feed .agent-request-block').getByText('유사 주문 타임아웃 및 풀 대기 이슈 통합 해결', {exact: false}).first().waitFor();
    await manager.locator('#case-agent-output-feed').getByText('ALTER TABLE', {exact: false}).first().waitFor();
    await manager.locator('.steering-presets md-suggestion-chip').nth(1).click();
    await manager.locator('#steer-pin-dossier').check();
    await manager.locator('#submit-steer-interrupt-steer').click();
    await manager.getByText('실행을 중단하고 새 지시를 적용했습니다 (CASE-BUNDLE-58).').first().waitFor();
    await manager.locator('#case-agent-output-feed').getByText('방향 재정렬 응답', {exact: false}).first().waitFor();
    await manager.locator('#case-steering-thread').getByText('실행 중단 후 새 지시 적용', {exact: true}).waitFor();
    await manager.locator('#case-steering-thread').getByText('운영 지침 고정됨', {exact: true}).waitFor();
    await manager.locator(`#railNav .dest[href="${base}/cases"]`).click();
    await manager.locator('#nerv-view md-outlined-card[data-case-id="CASE-BUNDLE-58"]').getByText('추가 지시 1건 등록됨').waitFor();

    // End-to-end Case lifecycle from Web UI (Create -> Investigate -> Submit Pact -> Inbox Approve -> Ratify -> Run):
    await manager.locator(`#railNav .dest[href="${base}/cases"]`).click();
    await manager.locator('details.new-case-panel summary').click();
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
    await manager.locator(`#railNav .dest[href="${base}/cases"]`).click();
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
    await manager.getByText('진행 단계(Todo)를 갱신했습니다', {exact: false}).first().waitFor();
    await manager.locator('.case-stage-panel text').filter({hasText: '인덱스 힌트 적용'}).first().waitFor();
    await manager.locator('#run-session-select .session-suggest-field').click();
    assert.equal(await manager.locator('#run-session-select [data-session-value="repro-sess-1"][aria-selected="true"]').count(), 1, 'run session picker must mark repro-sess-1 selected');
    await manager.locator('#run-session-select [data-session-value="repro-sess-1"]').click();
    await manager.locator('#run-case-btn').click();
    await manager.getByText('케이스 격리 작업공간 실행 및 검증을 완료했습니다', {exact: false}).first().waitFor();

    // Direct end-to-end autonomous agent solve with multi-line Markdown details AND auto-generated Case ID (omitting BOTH #new-case-id and #new-case-goal!):
    await manager.locator(`#railNav .dest[href="${base}/cases"]`).click();
    await manager.locator('details.new-case-panel summary').click();
    assert.equal(await manager.locator('#new-case-details').getAttribute('type'), 'textarea', 'new case details must be multi-line textarea');
    await manager.locator('#new-case-details textarea').fill('# 담당 에이전트 자율 수행 직결 검증\n- 재현 조건: 배치 웹훅 3회 연속 재시도\n- [ ] 멱등성 키 검증 추가\n- [ ] 통합 테스트 통과');
    await manager.locator('#submit-new-case').click();
    await manager.locator('[data-case-detail="CASE-22"]').waitFor();
    await manager.locator('[data-case-detail="CASE-22"] .case-details-box').getByText('재현 조건: 배치 웹훅 3회 연속 재시도', {exact: false}).first().waitFor();
    await manager.locator('.case-stage-panel text').filter({hasText: '멱등성 키 검증 추가'}).first().waitFor();
    await manager.locator('#solve-case-btn').click();
    await manager.getByText('담당 에이전트 자율 수행을 완료했습니다', {exact: false}).first().waitFor();

    // Releases: verify Plan Release + Milestone update + Request Deploy + CI/GitOps/Canary + Release Notes publishing!
    await manager.locator(`#railNav .dest[href="${base}/releases"]`).click();
    const traceGraph = manager.locator('svg.flow-svg.trace-graph').first();
    await traceGraph.waitFor();
    assert.ok(await traceGraph.locator('.flow-edge').first().evaluate(edge => edge.getTotalLength() > 0));
    await manager.locator('.ci-status-panel').first().waitFor();
    await manager.locator('.connector-workflows-panel').first().waitFor();
    await manager.locator('.gitops-panel').first().waitFor();
    await manager.locator('.canary-panel').first().waitFor();
    await manager.locator('.published-docs-panel').first().waitFor();
    await manager.getByText('릴리즈 노트 (Obsidian)', {exact: true}).first().click();
    await manager.getByText('릴리즈 노트를 발행했습니다', {exact: false}).first().waitFor();
    await manager.waitForTimeout(350);
    await manager.locator('details.new-release-panel > summary').click();
    await manager.locator('#new-rel-id input').fill('REL-2026.12.20');
    await manager.locator('#new-rel-version input').fill('v1.9.0');
    await manager.locator('#release-target').click();
    await manager.locator('#release-target md-select-option[value="orders-service"]').click();
    await manager.locator('#propose-release').click();
    const proposedSteps = manager.locator('.rel-steps-editor .rel-step-input');
    await proposedSteps.first().waitFor();
    assert.deepEqual(await proposedSteps.evaluateAll(inputs => inputs.map(input => input.value)), ['저장소 회귀 테스트 실행', '스테이징 배포 검증']);
    assert.equal(await manager.locator('#new-rel-title input').inputValue(), 'orders-service 릴리즈');
    await proposedSteps.nth(0).fill('통합 테스트 실행');
    await proposedSteps.nth(1).fill('롤백 리허설 검증');
    await manager.locator('#new-rel-title input').fill('웹 콘솔 계획 출시');
    await manager.locator('#new-rel-sha input').fill('11223344556677889900aabbccddeeff00112233');
    await manager.locator('#submit-new-release').click();
    await manager.getByText('새 릴리즈 계획을 등록했습니다', {exact: false}).first().waitFor();
    await manager.getByText('롤백 리허설 검증', {exact: true}).first().waitFor();
    for (const msId of ['step-1', 'step-2']) {
      await manager.locator(`[data-milestone-key="REL-2026.12.20:${msId}"] .ms-pass-btn`).click();
      await manager.getByText('마일스톤 상태를 갱신했습니다', {exact: false}).first().waitFor();
    }
    await manager.waitForTimeout(350);
    const newRelCard = manager.locator('#nerv-view md-outlined-card', {hasText: 'REL-2026.12.20'});
    await newRelCard.locator('details.deploy-request-box summary').click();
    await newRelCard.locator('.request-deploy-btn').click();
    await manager.getByText('배포 승인을 요청했습니다', {exact: false}).first().waitFor();
    assert.equal(await manager.locator('.milestone-board .lane').count(), 4);
    assert.equal(await manager.locator('.release-board .lane').count(), 4);

    // Runtimes & Background Scheduler:
    await manager.locator(`#railNav .dest[href="${base}/agents"]`).click();
    await manager.locator('.squad-matrix table.matrix-table').waitFor();
    await manager.locator('.scheduler-panel').waitFor();
    await manager.locator('[data-agent-delegate="codex"] .agent-recent-output').waitFor();
    await manager.locator('[data-agent-delegate="opencode"] .agent-recent-output .agent-request-block').getByText('최소 재현 테스트 확보', {exact: false}).first().waitFor();
    await manager.locator('[data-agent-delegate="opencode"] .agent-recent-output').getByText('GOGC=50', {exact: false}).first().waitFor();
    await manager.locator('[data-agent-delegate="codex"] .agent-interrupt-btn').click();
    await manager.getByText('실행을 중단했습니다 (CASE-09).').first().waitFor();
    await manager.getByText('즉시 실행', {exact: true}).first().click();
    await manager.getByText('즉시 동기화 완료', {exact: false}).first().waitFor();
    assert.equal(await manager.locator('.agent-board .lane').count(), 4);

    // Cost & Approval Quality screen:
    await manager.locator(`#railNav .dest[href="${base}/cost"]`).click();
    await manager.locator('.cost-kpi-panel').waitFor();
    await manager.getByText('심사 품질 양호', {exact: true}).first().waitFor();

    // Settings & Doctor screen + non-destructive connector field merge:
    await manager.locator('#open-settings').click();
    await manager.locator('.doctor-panel').waitFor();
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
    await manager.getByText('정상 통과', {exact: true}).first().waitFor();
    await manager.getByText('opencode v2.2.7', {exact: false}).first().waitFor();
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

    // Return to /agents to verify live simulator over the fake WebSocket:
    await manager.locator(`#railNav .dest[href="${base}/agents"]`).click();
    assert.equal(await manager.evaluate(() => window.__nerv_stream_status?.getValue().state), 'live');
    const ticked = await manager.evaluate(() => window.__nervDemoTick());
    assert(ticked, 'demo simulator should advance something');
    await manager.getByText('실시간 연결 - 방금 갱신').waitFor({timeout: 5000});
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
    // Click unregistered repo quick-add recommendation chip -> form opens pre-filled with recommended settings
    await manager.locator('[data-quick-repo="payments-service"]').click();
    await manager.locator('#proj-form').waitFor();
    assert.equal(await manager.locator('#proj-id input').inputValue(), 'payments-service');
    await manager.locator('.proj-rec-box').filter({hasText: 'github-orders'}).waitFor();
    await manager.locator('#proj-name input').fill('결제 서비스');
    await manager.locator('#proj-submit-btn').click();
    await manager.getByText('새 릴리즈 프로젝트를 등록했습니다', {exact: false}).first().waitFor();
    await manager.locator('.proj-card[data-project-id="payments-service"]').waitFor();
    await ordersProjCard.locator('[data-proj-action="release"]').click();
    await manager.locator('details.new-release-panel[open]').waitFor();
    await manager.locator('.rel-proj-applied').filter({hasText: '주문 서비스'}).waitFor();
    await manager.locator('#rel-tab-projects').click();
    await manager.locator('.proj-card[data-project-id="payments-service"] [data-proj-action="delete"]').click();
    await manager.locator('#apply').click();
    await manager.getByText('릴리즈 프로젝트를 삭제했습니다', {exact: false}).first().waitFor();
    assert.equal(await manager.locator('.proj-card[data-project-id="payments-service"]').count(), 0, 'deleted project card must disappear');
    await manager.locator('#rel-tab-board').click();

    await manager.locator('#zone').click().then(()=>manager.locator('#zone md-select-option[value="open"]').click());
    await manager.locator(`#railNav .dest[href="${base}/hub"]`).click();
    await manager.getByText('specs/team-plan-features.public @v1').waitFor();
    for (const slug of ['/seats', '/releases', '/agents', '/cost']) {
      await manager.locator(`#railNav .dest[href="${base}${slug}"]`).click();
      await manager.locator('#nerv-view md-outlined-card, #nerv-view .empty, #nerv-view .flow-panel').first().waitFor();
    }

    const viewer = await open();
    await viewer.getByText('열람자로 체험', {exact: true}).click();
    await viewer.locator('#workspace').waitFor();
    assert.equal(await viewer.locator('#zone').evaluate(el=>el.disabled===true), true);
    assert.equal(await viewer.locator(`#railNav .dest[href="${base}/inbox"]`).count(), 0);
    await viewer.locator('#nerv-view md-outlined-card').first().waitFor();
    assert.equal(await viewer.locator('#nerv-view md-outlined-card', {hasText: 'CASE-18'}).count(), 0, 'viewer must not see secure cases');
    assert.equal(await viewer.locator('#nerv-view', {hasText: 'ALTER TABLE'}).count(), 0, 'viewer must not see secure agent outputs');
    await viewer.setViewportSize({width: 375, height: 760});
    assert(await viewer.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    await viewer.locator('.case-board .carousel-chrome').waitFor();
    assert.equal(await viewer.evaluate(() => {
      const pt = document.querySelector('.pipeline-track');
      return pt ? pt.scrollWidth <= pt.clientWidth + 2 : true;
    }), true, 'mobile stage pipeline must stack vertically without horizontal scroll');
    await viewer.locator('.case-board .carousel-mode-btn').click();
    assert.equal(await viewer.evaluate(() => {
      const lanes = document.querySelector('.case-board .lanes');
      return lanes ? lanes.scrollWidth <= lanes.clientWidth + 2 : false;
    }), true, 'stack toggle must eliminate horizontal scroll on kanban board');
    await viewer.locator(`#railBar md-navigation-tab`).nth(1).click();
    await viewer.locator('svg.flow-svg.flow-vertical').first().waitFor();
    assert.equal(await viewer.evaluate(() => {
      const fs = document.querySelector('.flow-scroll');
      return fs ? fs.scrollWidth <= fs.clientWidth + 2 : false;
    }), true, 'vertical FlowGraph must fit mobile width without horizontal scroll');
    await viewer.locator('#logout').click();
    await viewer.locator('#login').waitFor();

    assert.deepEqual(errors, []);
    console.log('PASS - demo manager inbox, declassify, new case, case report, gitops/canary/release notes, scheduler, cost, settings/doctor, zone switch, viewer isolation, mobile, logout');
  } finally {
    await browser.close();
  }
}
run().catch(err => { console.error(err); process.exitCode = 1; });
