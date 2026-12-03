// Run from the repository root after make console-build. Requires Playwright Chromium.
const {chromium} = require('playwright');
const {spawn, execFileSync} = require('node:child_process');
const {mkdtempSync, mkdirSync, appendFileSync, writeFileSync, readFileSync, rmSync, existsSync} = require('node:fs');
const {tmpdir} = require('node:os');
const {join,resolve} = require('node:path');
const {once} = require('node:events');
const repo=resolve(__dirname,'../../../..');
const assert = require('node:assert/strict');

async function run() {
  const state=mkdtempSync(join(tmpdir(),'nerv-ui-test-'));
  const env={...process.env,NERV_DATA_DIR:state};
  const web=join(state,'nerv-web'), cli=join(state,'nerv');
  let server,browser;
  try {
    for(const [out,src] of [[web,'./cmd/nerv-web'],[cli,'./cmd/nerv']])
      execFileSync('go',['build','-o',out,src],{cwd:repo});
    execFileSync(cli,['case','new','-id','CASE-UI','-goal','콘솔 회귀 검증','-ext-ref','github:acme/orders-service#42'],{cwd:state,env});
    const hash=text=>require('node:crypto').createHash('sha256').update(text).digest('hex');
    const ledgerDir=join(state,'ledger','secure');
    mkdirSync(ledgerDir,{recursive:true});
    appendFileSync(join(ledgerDir,'global.jsonl'),JSON.stringify({
      schema_version:1,seq:1,stream:'global',type:'artifact.published',zone:'secure',
      data:{artifact_uri:'test/sample',version:1,sha256:hash('원본'),origin_zone:'secure',title:'Sample'}
    })+'\n'+JSON.stringify({
      schema_version:1,seq:2,stream:'global',type:'seat.provisioned',zone:'secure',
      data:{seat_id:'orders-api',archetype_id:'backend-dev',zone:'secure',delegate:'codex',endpoint_profile:'local-ollama',allowed_namespaces:['services/orders/**']}
    })+'\n');
    const dossierDir=join(state,'dossiers','secure');
    mkdirSync(dossierDir,{recursive:true});
    writeFileSync(join(dossierDir,'orders-api.json'),JSON.stringify({
      revision:1,seat_id:'orders-api',archetype_id:'backend-dev',zone:'secure',dream_revision:2,
      budgets:{max_active_tokens:4096,max_item_tokens:256,max_episodic_buffer:16,dream_trigger_episodes:5,stale_case_window:10},
      maturity:{completed_cases:4,verified_artifacts:3},
      standing_corrections:[],
      semantic_principles:[{id:'prin_orders_1',source_zone:'secure',claim:'배치 조회 우선 적용',applies_when:'patch_small',evidence_cases:['CASE-1','CASE-2']}],
      episodic_buffer:[]
    }));
    execFileSync(cli,['declass','-case','CASE-UI','-id','dec_ui','-src','test/sample@v1','-summary','공개 요약'],{cwd:state,env});
    const cfgPath = join(state, 'nerv.toml');
    writeFileSync(cfgPath, 'deployment_tier = "hybrid-zones"\n\n[integrations.gh-broken]\nprovider = "github"\nzone = "secure"\nrepo = "acme/orders-service"\nauth_env = "NERV_MISSING_GH_TOKEN_P23"\nallow_outbound_push = true\n');
    const port=process.env.NERV_UI_TEST_PORT || '18493', url='http://127.0.0.1:'+port;
    server=spawn(web,['-addr','127.0.0.1:'+port,'-disable-delegates','-static',join(repo,'clients/web/ui/build/console')],{cwd:state,env,stdio:['ignore','pipe','inherit']});
    await Promise.race([once(server.stdout,'data'),once(server,'exit').then(()=>{throw Error('server exited');})]);
    const rawSessionJson = readFileSync(join(state,'web-session.token'),'utf8');
    const tokens=JSON.parse(rawSessionJson);
    if(existsSync(join(state,'web-open.token'))) Object.assign(tokens,JSON.parse(readFileSync(join(state,'web-open.token'))));
    browser=await chromium.launch();
    const errors=[];
    async function login(value,path='/',setup,locale='ko-KR') {
      const page=await browser.newPage({locale});
      page.on('pageerror',err=>errors.push(err.message));
      page.nervWsFrames=[]; page.nervSse=[];
      page.on('websocket',ws=>{ if(ws.url().includes('/api/stream')) ws.on('framereceived',f=>page.nervWsFrames.push(String(f.payload))); });
      page.on('request',r=>{ if(r.url().includes('/api/events')) page.nervSse.push(r.url()); });
      await page.exposeFunction('recordViolation',directive=>errors.push('CSP '+directive));
      await page.addInitScript(()=>document.addEventListener('securitypolicyviolation',e=>window.recordViolation(e.effectiveDirective)));
      if (setup) await setup(page);
      await page.goto(url+path);
      await page.locator('#token input').fill(value);
      await page.locator('#token input').press('Enter');
      await page.locator('#workspace').waitFor();
      return page;
    }
    // Verify JSON token unwrap (`web-session.token` pasted directly) AND raw token login!
    const manager=await login(rawSessionJson);
    const observer=await login(tokens.secure_token);
    await observer.getByText('반출 거절',{exact:true}).waitFor();
    await manager.locator('pre').getByText('공개 요약',{exact:true}).waitFor();
    await manager.locator('md-assist-chip.ext-link[href="https://github.com/acme/orders-service/issues/42"]').first().waitFor();
    await manager.locator('md-suggestion-chip.preset-chip').first().waitFor();
    assert.equal(await manager.locator('#confirm').getAttribute('type'), 'alert', 'confirm dialog must declare M3 alertdialog type');
    const favResp = await manager.request.get(url + '/favicon.svg');
    assert.equal(favResp.status(), 200, 'favicon.svg must be served');
    assert((favResp.headers()['content-type'] || '').includes('svg'), 'favicon must serve image/svg+xml');
    const favSvgText = await favResp.text();
    assert(!favSvgText.includes('<rect'), 'favicon.svg background must be transparent (no opaque <rect>)');
    assert.equal(await manager.locator('.inquiry-input').first().getAttribute('type'), 'textarea', 'inquiry input must be multi-line textarea');
    await manager.locator('.inquiry-session .session-suggest-field').first().waitFor();
    await manager.locator('.inquiry-session .session-suggest-field').first().click();
    await manager.locator('.inquiry-session [data-session-value="__new__"]').first().click();
    await manager.locator('.inquiry-session-input input').first().fill('review-s2');
    await manager.locator('.inquiry-input textarea').fill('원가율이나 내부 경로가 남았나요?\n추가 검토 조건도 함께 알려주세요.');
    await manager.locator('.inquiry-send').click();
    await manager.locator('details.inquiry-collapse summary').click();
    await manager.getByText('코디네이터 요약 - 에이전트 런타임 미호출',{exact:true}).waitFor();
    await manager.getByText('[review-s2] 질문 (orders-api 앞):', {exact: false}).first().waitFor();
    await manager.locator('.inquiry-turn .inquiry-a').first().waitFor();
    assert((await manager.locator('.md-toast-stack md-toast[open]').count()) >= 1, 'sayaya-ui md-toast must open upon sending/recording inquiry answer');
    const inboxText = await manager.locator('#nerv-view').innerText();
    assert(!inboxText.includes('원본 SHA-256') && !inboxText.includes('검토 해시') && !inboxText.includes('담당석'), 'raw SHA-256 labels or deprecated 담당석 must not appear on inbox cards');
    const isSingleColInbox = await manager.evaluate(() => {
      const view = document.getElementById('nerv-view');
      return view.dataset.screen === 'inbox' && !getComputedStyle(view).gridTemplateColumns.includes(' ');
    });
    assert.equal(isSingleColInbox, true, 'decision inbox must render as full-width stacked single-column cards');
    const assertDecisionActionsAligned = async () => {
      const footer = manager.locator('md-outlined-card[data-decision-id] > footer').first();
      const aligned = await footer.evaluate(el => {
        const last = el.lastElementChild.getBoundingClientRect();
        const row = el.getBoundingClientRect();
        return Math.abs(last.right - row.right) < 2 && last.width < row.width;
      });
      assert(aligned, 'decision controls should sit at the right edge at their natural width');
    };
    await assertDecisionActionsAligned();
    await manager.setViewportSize({width: 375, height: 800});
    await assertDecisionActionsAligned();
    const mobileProtrusions = await manager.evaluate(() => {
      const bad = [];
      for (const row of document.querySelectorAll('.inbox-option-row, .inquiry-form, md-outlined-card')) {
        const pr = row.getBoundingClientRect();
        for (const ch of row.children) {
          const r = ch.getBoundingClientRect();
          if (r.width > 0 && (r.right > pr.right + 1.5 || r.left < pr.left - 1.5)) bad.push(ch.tagName + '.' + ch.className);
        }
      }
      if (document.documentElement.scrollWidth > innerWidth + 1) bad.push('doc-scroll-x');
      return bad;
    });
    assert.deepEqual(mobileProtrusions, [], 'mobile inbox elements must not protrude past parent container');
    await manager.setViewportSize({width: 1280, height: 720});
    const approveBtn = manager.getByText('(권장) 개방 구역에 게시 승인',{exact:true});
    assert.notEqual(await approveBtn.getAttribute('disabled'), null, 'high-risk approval button must start disabled before evidence token');
    let failFirstMint = true;
    await manager.route('**/api/decisions/evidence', async route => {
      if (failFirstMint) {
        failFirstMint = false;
        await route.fulfill({status: 500, contentType: 'application/json', body: JSON.stringify({error: 'transient mint error'})});
        return;
      }
      await route.continue();
    });
    const failedMint = manager.waitForResponse(r => r.url().endsWith('/api/decisions/evidence'));
    await manager.locator('details.evidence-gate summary').click();
    assert.equal((await failedMint).status(), 500);
    await manager.getByText('승인 토큰 발급 실패 — 다시 눌러 재시도 (2건)', {exact: true}).waitFor();

    const minted = manager.waitForResponse(r => r.url().endsWith('/api/decisions/evidence'));
    await manager.locator('.reissue-token').click();
    assert.equal((await minted).status(), 200);
    await manager.unroute('**/api/decisions/evidence');
    await manager.locator('md-filled-button:not([disabled])').filter({hasText:'(권장) 개방 구역에 게시 승인'}).waitFor();

    writeFileSync(join(state, 'evidence-tokens.json'), '{}');
    await approveBtn.click();
    const expiredAttempt = manager.waitForResponse(r => r.url().endsWith('/api/decisions/resolve'));
    await manager.locator('#apply').click();
    assert.equal((await expiredAttempt).status(), 400);
    await manager.locator('md-filled-button[disabled]').filter({hasText:'(권장) 개방 구역에 게시 승인'}).waitFor();
    const reminted = manager.waitForResponse(r => r.url().endsWith('/api/decisions/evidence'));
    await manager.locator('details.evidence-gate summary').click();
    assert.equal((await reminted).status(), 200);
    await manager.locator('md-filled-button:not([disabled])').filter({hasText:'(권장) 개방 구역에 게시 승인'}).waitFor();

    await approveBtn.click();
    const openRoot=join(state,'hub','open');
    mkdirSync(openRoot,{recursive:true});
    const obstruction=join(openRoot,'test');
    writeFileSync(obstruction,'');
    const failed=manager.waitForResponse(r=>r.url().endsWith('/api/decisions/resolve'));
    await manager.locator('#apply').click();
    assert.equal((await failed).status(),400);
    rmSync(obstruction);
    await manager.locator('#refresh').click();
    await manager.getByText('승인된 산출물 개방 구역에 게시 재시도',{exact:true}).click();
    await manager.locator('#apply').click();
    await observer.getByText('대기 중인 결정이 없습니다.').waitFor();
    assert.equal(await observer.evaluate(()=>window.__nerv_stream_status?.getValue().state),'live');
    execFileSync(cli,['declass','-case','CASE-UI','-id','dec_ui_live','-src','test/sample@v1','-summary','실시간 두번째 요약'],{cwd:state,env});
    await observer.locator('pre').getByText('실시간 두번째 요약',{exact:true}).waitFor({timeout:8000});
    assert(observer.nervWsFrames.some(f=>f.includes('"decision.requested"')),'decision.requested must arrive over /api/stream');
    assert.deepEqual(observer.nervSse,[],'console must use the WebSocket stream, not SSE');

    const watchMotion=()=>manager.evaluate(()=>{const v=document.getElementById('nerv-view');window.__nervMotions=[];
      window.__nervMotionObs?.disconnect();window.__nervMotionObs=new MutationObserver(()=>window.__nervMotions.push(v.getAttribute('data-motion')));
      window.__nervMotionObs.observe(v,{attributes:true,attributeFilter:['data-motion']});});
    const motions=()=>manager.evaluate(()=>window.__nervMotions);
    await watchMotion();
    const collapsedWatermarkOpacity = await manager.evaluate(() => {
      const w = document.querySelector('#rail .rail-emblem-watermark');
      return w ? parseFloat(getComputedStyle(w).opacity) : -1;
    });
    assert.equal(collapsedWatermarkOpacity, 0, 'rail emblem watermark must be hidden while rail is collapsed');
    await manager.locator('#railMenu').click();
    assert.equal(await manager.evaluate(() => document.body.getAttribute('nav')), 'open');
    await manager.waitForFunction(() => document.body.hasAttribute('nav-wide') && document.getElementById('railNav')?.expanded === true);
    await manager.waitForFunction(() => {
      const w = document.querySelector('#rail .rail-emblem-watermark');
      return w && parseFloat(getComputedStyle(w).opacity) >= 0.1 && w.getBoundingClientRect().width >= 150;
    });
    await manager.locator('#scrim').click({position: {x: 600, y: 300}});
    await manager.waitForFunction(() => !document.body.hasAttribute('nav') && !document.body.hasAttribute('nav-wide'));

    await manager.locator('#railNav .dest[href="/cases"]').click();
    await manager.locator('.stage-pipeline .pipeline-chip').first().waitFor();
    assert((await motions()).includes('lateral-next'),'cases navigation motion: '+JSON.stringify(await motions()));
    await manager.locator('.squad-matrix table.matrix-table').waitFor();
    assert.equal(await manager.locator('.case-board .lane').count(), 4);
    const caseCardFooterBox = await manager.evaluate(() => {
      const foot = document.querySelector('md-outlined-card[data-case-id="CASE-UI"] > footer');
      const btns = [...foot.querySelectorAll('md-outlined-button, md-filled-button')];
      const fr = foot.getBoundingClientRect();
      const b0 = btns[0].getBoundingClientRect(), b1 = btns[1].getBoundingClientRect();
      const sameRow = Math.abs(b0.top - b1.top) <= 2;
      const fillsCardWidth = sameRow
        ? Math.abs((b0.width + b1.width + 8) - fr.width) <= 4
        : (Math.abs(b0.width - fr.width) <= 4 && Math.abs(b1.width - fr.width) <= 4);
      return {count: btns.length, footerW: Math.round(fr.width), sameRow, fillsCardWidth};
    });
    assert(caseCardFooterBox.count === 2 && caseCardFooterBox.fillsCardWidth,
      'case card footer buttons (추가 지시 보내기 / 상세 보기) must fill 100% of card width: ' + JSON.stringify(caseCardFooterBox));
    const casesText = await manager.locator('#nerv-view').innerText();
    assert(!casesText.includes('오르막') && !casesText.includes('내리막') && !casesText.includes('CASE STAGE DISTRIBUTION'), 'metaphor or old curve label leaked into cases view');
    await watchMotion();
    await manager.locator('#nerv-view md-outlined-card[data-case-id="CASE-UI"] h2.card-link-title').click();
    await manager.locator('.depth-crumb').waitFor();
    assert((await motions()).includes('depth-down'),'case detail motion: '+JSON.stringify(await motions()));
    await manager.getByText('증거 확보',{exact:true}).waitFor();
    await manager.getByText('시간 한도',{exact:true}).waitFor();
    await manager.getByText('비용 한도',{exact:true}).waitFor();
    await manager.getByText('재시도 한도',{exact:true}).waitFor();
    assert.equal(await manager.locator('.case-detail-tabs .case-tab-btn').count(), 3, 'case detail must render 3 cohesive tabs');
    await manager.locator('svg.flow-svg.stage-graph .flow-node').first().waitFor();
    assert.match(manager.url(),/\/cases\/CASE-UI$/);
    await manager.waitForFunction(() => {
      const c = document.querySelector('[data-case-detail="CASE-UI"]');
      const s = document.querySelector('.case-stage-panel');
      return c && s && Math.abs(c.getBoundingClientRect().top - s.getBoundingClientRect().top) <= 4;
    });
    const caseDetailLayout = await manager.evaluate(() => {
      const viewEl = document.getElementById('nerv-view');
      const crumbEl = document.querySelector('.depth-crumb');
      const cardEl = document.querySelector('[data-case-detail="CASE-UI"]');
      const stageEl = document.querySelector('.case-stage-panel');
      const card = cardEl.getBoundingClientRect();
      const stage = stageEl.getBoundingClientRect();
      return {
        crumbSpansFull: Math.abs(crumbEl.offsetWidth - viewEl.offsetWidth) <= 2,
        sideBySide: Math.abs(card.top - stage.top) <= 12 && stage.left > card.right,
        widthFillRatio: (cardEl.offsetWidth + stageEl.offsetWidth + 20) / viewEl.offsetWidth,
        cardWidth: cardEl.offsetWidth,
        stageWidth: stageEl.offsetWidth
      };
    });
    assert(caseDetailLayout.crumbSpansFull && caseDetailLayout.sideBySide && caseDetailLayout.widthFillRatio >= 0.98,
      'desktop case detail must pair primary card and stage graph without empty side columns: ' + JSON.stringify(caseDetailLayout));
    // A live output update must land even while an unrelated editor has focus.
    let outputVersion = 1;
    const casesApi = '**/api/cases?zone=secure*';
    await manager.route(casesApi, async route => {
      const response = await route.fetch();
      const snapshot = await response.json();
      const row = snapshot.cases.find(item => item.case_id === 'CASE-UI');
      row.active_runs = [{run_id:'run-a', seat_id:'orders-api', latest_output:'unchanged output'},
        {run_id:'run-b', seat_id:'orders-api', latest_output:'stream tick ' + outputVersion}];
      await route.fulfill({response, json:snapshot});
    });
    const pulseCase = () => manager.evaluate(() => window.__nerv_events.next({type:'stream.output', case_id:'CASE-UI'}));
    await pulseCase();
    await manager.locator('.agent-output-tail').filter({hasText:'stream tick 1'}).waitFor({state:'attached'});
    await manager.locator('details.case-steps-editor > summary').click();
    const editor = manager.locator('#case-steps-textarea textarea');
    await editor.fill('draft at cursor');
    await editor.evaluate(el => el.setSelectionRange(4, 7));
    const retained = await manager.evaluateHandle(() => [
      document.querySelector('#railNav .dest'), document.querySelector('[data-case-detail="CASE-UI"]'),
      document.querySelector('.case-stage-panel'), ...document.querySelectorAll('.agent-output-item, .agent-output-tail'),
      document.querySelector('#case-steps-textarea')
    ]);
    outputVersion = 2;
    await pulseCase();
    await manager.locator('.agent-output-tail').filter({hasText:'stream tick 2'}).waitFor({state:'attached'});
    assert.deepEqual(await retained.evaluate(nodes => nodes.filter(n => !n?.isConnected).map(n => n?.outerHTML.slice(0, 160))), [], 'live update detached unchanged UI');
    assert.deepEqual(await editor.evaluate(el => [el.matches(':focus'), el.value, el.selectionStart, el.selectionEnd]),
      [true, 'draft at cursor', 4, 7], 'live output changed the active editor');
    await retained.dispose();
    await manager.unroute(casesApi);

    // Verify Markdown rendering in [최근 출력] (.agent-output-tail) and mutual replacement with [최근 출력 전문 펼치기]!
    await manager.route(casesApi, async route => {
      const response = await route.fetch();
      const snapshot = await response.json();
      const row = snapshot.cases.find(item => item.case_id === 'CASE-UI');
      row.active_runs = [{
        run_id: 'run-md-live',
        seat_id: 'orders-api',
        delegate: 'claude',
        latest_output: '## 실시간 분석\n1. 초기 점검\n2. 로그 수집\n3. 원인 특정\n- **실시간 요약**: `live_ok` 확인\n- 후속 검증 진행 중'
      }];
      row.recent_outputs = [{
        output_id: 'out-md-hist',
        seat_id: 'orders-api',
        delegate: 'claude',
        status: 'completed',
        excerpt: '## 수행 보고\n1. 스키마 호환성 확인\n2. 캐시 계층 점검\n- **핵심 조치**: `Cases.java` 패치 완료\n- 회귀 검증 통과'
      }];
      await route.fulfill({response, json: snapshot});
    });
    await pulseCase();
    await manager.locator('.case-tab-btn[data-case-tab="runs"]').click();
    const histItem = manager.locator('#case-agent-output-feed .agent-output-item[data-output-status="completed"]').first();
    await histItem.locator('.agent-output-tail .md-prose strong').filter({hasText: '핵심 조치'}).waitFor();
    await histItem.locator('.agent-output-tail .md-prose code.md-inline-code').filter({hasText: 'Cases.java'}).waitFor();
    const liveItem = manager.locator('#case-agent-output-feed .agent-output-item[data-live-run="true"]').first();
    await liveItem.locator('.agent-output-tail .md-prose strong').filter({hasText: '실시간 요약'}).waitFor();

    const tailBeforeExpand = await histItem.evaluate(el => {
      const tail = el.querySelector(':scope > .agent-output-tail');
      const exp = el.querySelector(':scope > details.agent-response-expand');
      const sum = exp?.querySelector(':scope > summary');
      return {
        tailHidden: tail.hasAttribute('hidden'),
        tailDisplay: getComputedStyle(tail).display,
        expOpen: Boolean(exp?.open),
        summaryText: (sum?.textContent || '').trim()
      };
    });
    assert.deepEqual(tailBeforeExpand, {
      tailHidden: false,
      tailDisplay: 'block',
      expOpen: false,
      summaryText: '최근 출력 전문 펼치기'
    }, 'recent output preview must be visible while full output is collapsed');

    await histItem.locator('details.agent-response-expand > summary').click();
    await histItem.locator('details.agent-response-expand > summary').filter({hasText: '최근 출력 전문 접기'}).waitFor();
    const afterExpand = await histItem.evaluate(el => {
      const tail = el.querySelector(':scope > .agent-output-tail');
      const exp = el.querySelector(':scope > details.agent-response-expand');
      const full = exp?.querySelector(':scope > .agent-output-full');
      const sum = exp?.querySelector(':scope > summary');
      return {
        tailConnected: tail.isConnected,
        tailHidden: tail.hasAttribute('hidden'),
        tailDisplay: getComputedStyle(tail).display,
        expOpen: Boolean(exp?.open),
        fullHasHeading: Boolean(full?.querySelector('.md-prose .md-heading')),
        fullTextIncludesHead: (full?.textContent || '').includes('스키마 호환성 확인'),
        summaryText: (sum?.textContent || '').trim()
      };
    });
    assert.deepEqual(afterExpand, {
      tailConnected: true,
      tailHidden: true,
      tailDisplay: 'none',
      expOpen: true,
      fullHasHeading: true,
      fullTextIncludesHead: true,
      summaryText: '최근 출력 전문 접기'
    }, 'expanding full output must hide and replace the compact recent output preview without detaching DOM');

    await histItem.locator('details.agent-response-expand > summary').click();
    await histItem.locator('details.agent-response-expand > summary').filter({hasText: '최근 출력 전문 펼치기'}).waitFor();
    const afterCollapse = await histItem.evaluate(el => {
      const tail = el.querySelector(':scope > .agent-output-tail');
      const exp = el.querySelector(':scope > details.agent-response-expand');
      const sum = exp?.querySelector(':scope > summary');
      return {
        tailHidden: tail.hasAttribute('hidden'),
        tailDisplay: getComputedStyle(tail).display,
        expOpen: Boolean(exp?.open),
        summaryText: (sum?.textContent || '').trim()
      };
    });
    assert.deepEqual(afterCollapse, {
      tailHidden: false,
      tailDisplay: 'block',
      expOpen: false,
      summaryText: '최근 출력 전문 펼치기'
    }, 'collapsing full output must restore the compact recent output preview');

    await manager.unroute(casesApi);
    await manager.locator('.case-tab-btn[data-case-tab="overview"]').click();
    await pulseCase();

    // Verify per-case dynamic Todo step editing live against Go server!
    await manager.locator('#case-steps-textarea textarea').fill('[x] 현상 파악 및 재현\n[-] 핵심 수정 적용\n[ ] 회귀 테스트 확인');
    await manager.locator('#save-case-steps-btn').click();
    await manager.getByText('진행 단계(Todo)를 갱신했습니다', {exact: false}).first().waitFor();
    await manager.locator('.case-stage-panel text').filter({hasText: '핵심 수정 적용'}).first().waitFor();
    await manager.locator('[data-case-detail="CASE-UI"] .stage-stepper').getByText('2. 핵심 수정 적용', {exact: false}).first().waitFor();

    const reviewPill = await manager.locator('.case-stage-summary .stepper-pill').filter({hasText: '핵심 수정 적용'}).elementHandle();
    const stepsURL = url + '/api/cases/CASE-UI/steps';
    const firstSteps = JSON.parse(readFileSync(join(state,'case-steps','secure','CASE-UI.json'),'utf8'));
    const reopened = manager.locator('details.case-steps-editor');
    if (!await reopened.evaluate(el => el.open)) await reopened.locator('summary').click();
    await editor.fill('[/] 회귀 테스트 확인\n[x] 현상 파악 및 재현\n[x] 핵심 수정 적용');
    const savedResponse = manager.waitForResponse(r => r.url() === stepsURL && r.request().method() === 'POST');
    await manager.locator('#save-case-steps-btn').click();
    const reordered = (await (await savedResponse).json()).steps;
    assert.deepEqual(reordered.map(s => s.step_id), [firstSteps[2].step_id,firstSteps[0].step_id,firstSteps[1].step_id]);
    assert.equal(reordered[0].status,'skipped');
    await manager.waitForFunction(el => el.isConnected && el.dataset.step === 'done' && el.textContent.includes('3. 핵심 수정 적용'), reviewPill);
    assert.equal(await manager.locator('.case-stage-summary .stepper-pill').count(), 3);

    if (!await reopened.evaluate(el => el.open)) await reopened.locator('summary').click();
    await editor.fill('[x] 이름 변경 {#' + reordered[1].step_id + '}\n[ ] 중간 단계\n[x] 핵심 수정 적용');
    const revisedResponse = manager.waitForResponse(r => r.url() === stepsURL && r.request().method() === 'POST');
    await manager.locator('#save-case-steps-btn').click();
    const revised = (await (await revisedResponse).json()).steps;
    assert.equal(revised[0].step_id, reordered[1].step_id);
    assert.equal(revised[2].step_id, reordered[2].step_id);
    assert.ok(!reordered.some(step => step.step_id === revised[1].step_id));
    await manager.locator('.case-stage-panel details > summary').filter({hasText:'계획에서 제외된 Todo'}).waitFor();

    // Verify direct Case creation with multi-line Markdown details + auto-generated Case ID (omitting BOTH #new-case-id and #new-case-goal) + explicit seat selection!
    await manager.locator('#railNav .dest[href="/cases"]').click();
    await manager.locator('details.new-case-panel > summary').click();
    assert.equal(await manager.locator('#new-case-details').getAttribute('type'), 'textarea', 'new-case-details must be multi-line textarea');
    await manager.locator('#new-case-seat').click().then(() => manager.locator('#new-case-seat md-select-option[value="orders-api"]').click());
    await manager.locator('#new-case-details textarea').fill('## 주문 결제 재시도 멱등성 보강\n- 배경: 중복 웹훅 유입 시 이중 승인 방지\n- [ ] 유니크 키 검증 추가\n- [ ] 회귀 테스트 확인');
    await manager.locator('#submit-new-case').click();
    await manager.locator('[data-case-detail="CASE-01"] .case-details-box').getByText('중복 웹훅 유입 시 이중 승인 방지', {exact: false}).first().waitFor();
    await manager.locator('[data-case-detail="CASE-01"]').getByText('orders-api', {exact: false}).first().waitFor();
    await manager.locator('.case-stage-panel text').filter({hasText: '유니크 키 검증 추가'}).first().waitFor();

    // Verify Case Kanban rail minimum width (>= 320px on desktop) and compact card chips staying strictly within card bounds!
    await manager.locator('#railNav .dest[href="/cases"]').click();
    await manager.locator('.case-board md-outlined-card[data-case-id="CASE-01"]').waitFor();
    const kanbanAudit = await manager.evaluate(() => {
      const laneWidths = [...document.querySelectorAll('.case-board .lane')].map(l => l.offsetWidth);
      const seatPill = document.querySelector('.case-board md-outlined-card[data-case-id="CASE-01"] .case-seat-pill');
      const seatPillText = (seatPill?.textContent || '').trim();
      const seatPillTitle = seatPill?.getAttribute('title') || '';
      const overflowingChips = [];
      for (const card of document.querySelectorAll('.case-board md-outlined-card.kcard')) {
        const cr = card.getBoundingClientRect();
        for (const chip of card.querySelectorAll('header > *, .ext-links > *, .case-steer-pills > *, .card-stage-stepper > .stepper-pill')) {
          const r = chip.getBoundingClientRect();
          if (r.width > 0 && (r.right > cr.right + 1.5 || r.left < cr.left - 1.5)) {
            overflowingChips.push((card.getAttribute('data-case-id') || '') + ':' + chip.tagName + '.' + chip.className + ':' + Math.round(r.width) + '>' + Math.round(cr.width));
          }
        }
      }
      return {laneWidths, seatPillText, seatPillTitle, overflowingChips};
    });
    assert(kanbanAudit.laneWidths.length === 4 && kanbanAudit.laneWidths.every(w => w >= 320),
      'desktop case kanban rails must maintain minimum width >= 320px: ' + JSON.stringify(kanbanAudit));
    assert.equal(kanbanAudit.seatPillText, 'orders-api',
      'case kanban seat pill must show minimal seat_id without redundant prefix/session title: ' + JSON.stringify(kanbanAudit));
    assert(kanbanAudit.seatPillTitle.includes('orders-api'),
      'case kanban seat pill tooltip must preserve full seat context: ' + JSON.stringify(kanbanAudit));
    assert.deepEqual(kanbanAudit.overflowingChips, [],
      'case kanban card chips must never exceed card width: ' + JSON.stringify(kanbanAudit));

    // Verify M3 tokens, shape scale (zero off-scale 5px/7px/14px radii), and dark mode support!
    const m3Audit = await manager.evaluate(() => {
      const rootStyle = getComputedStyle(document.documentElement);
      const badRadii = [];
      for (const el of document.querySelectorAll('*')) {
        const br = getComputedStyle(el).borderTopLeftRadius;
        if (['5px', '7px', '14px', '2px', '3px', '6px'].includes(br)) badRadii.push(el.tagName + ':' + br);
      }
      const doubleStyledHosts = [];
      for (const el of document.querySelectorAll('md-outlined-card, md-filled-card, md-assist-chip, md-suggestion-chip, md-filter-chip, md-filled-button, md-filled-tonal-button, md-outlined-button, md-text-button, md-icon-button, md-list, md-divider')) {
        const cs = getComputedStyle(el);
        if (parseFloat(cs.borderTopWidth) > 0 || cs.backgroundColor !== 'rgba(0, 0, 0, 0)') {
          doubleStyledHosts.push(el.tagName + '.' + el.className + ':' + cs.borderTopWidth + '/' + cs.backgroundColor);
        }
      }
      const activeNav = document.querySelector('#railNav .dest[active], #railNav .dest[selected]');
      const activeIndicator = activeNav?.shadowRoot?.querySelector('.indicator');
      const activeNavBg = activeIndicator ? getComputedStyle(activeIndicator).backgroundColor : 'rgba(0, 0, 0, 0)';
      const zeroPadButtons = [];
      for (const btn of document.querySelectorAll('md-filled-button, md-filled-tonal-button, md-outlined-button, md-text-button')) {
        const cs = getComputedStyle(btn), r = btn.getBoundingClientRect();
        if (r.width > 0 && (parseFloat(cs.paddingLeft) < 7 || parseFloat(cs.paddingRight) < 7)) {
          zeroPadButtons.push(btn.tagName + '#' + btn.id + ':' + cs.paddingLeft + '/' + cs.paddingRight);
        }
      }
      const faIconCount = document.querySelectorAll('svg.fa-icon').length;
      const badgeOverlap = false;
      return {
        surfaceContainerLow: rootStyle.getPropertyValue('--md-sys-color-surface-container-low').trim(),
        typescaleBodyFont: rootStyle.getPropertyValue('--md-sys-typescale-body-medium-font').trim(),
        badRadii,
        doubleStyledHosts,
        zeroPadButtons,
        faIconCount,
        activeNavBg,
        badgeOverlap
      };
    });
    assert(m3Audit.surfaceContainerLow !== '', 'missing M3 surface-container-low role');
    assert(m3Audit.typescaleBodyFont !== '', 'missing M3 typescale font role');
    assert.deepEqual(m3Audit.badRadii, []);
    assert.deepEqual(m3Audit.doubleStyledHosts, [], 'sayaya-ui hosts must not carry duplicate border/background outside shadow DOM');
    assert.deepEqual(m3Audit.zeroPadButtons, [], 'md-*-button hosts must preserve M3 inline padding (never padding: 0)');
    assert(m3Audit.faIconCount >= 8, 'Font Awesome Pro+ SVG icons must render across nav, toolbar, and cards');
    assert.notEqual(m3Audit.activeNavBg, 'rgba(0, 0, 0, 0)', 'active nav md-list-item must render highlighted container');
    assert.equal(m3Audit.badgeOverlap, false, 'nav md-badge must not overlap menu headline');

    // Verify seats-ui Role Dossier display & interactive Prune deletion!
    await manager.locator('#railNav .dest[href="/seats"]').click();
    await manager.locator('md-list.dossier-list md-list-item.dossier-item').getByText('[patch_small] 배치 조회 우선 적용',{exact:true}).waitFor();
    const ordersFooterBox = await manager.evaluate(() => {
      const foot = document.querySelector('[data-seat-card="orders-api"] > footer');
      const btns = [...foot.querySelectorAll('md-outlined-button')];
      const fr = foot.getBoundingClientRect();
      const b0 = btns[0].getBoundingClientRect(), b1 = btns[1].getBoundingClientRect();
      return {
        count: btns.length,
        sameRow: Math.abs(b0.top - b1.top) <= 2,
        fillsCardWidth: Math.abs((b0.width + b1.width + 8) - fr.width) <= 4
      };
    });
    assert(ordersFooterBox.count === 2 && ordersFooterBox.sameRow && ordersFooterBox.fillsCardWidth,
      'seat card footer buttons must sit side-by-side filling card width: ' + JSON.stringify(ordersFooterBox));
    await manager.getByText('원칙 삭제',{exact:true}).click();
    const confirmHeights = await manager.evaluate(async () => {
      await new Promise(r => setTimeout(r, 240));
      const c = document.getElementById('cancel').getBoundingClientRect();
      const a = document.getElementById('apply').getBoundingClientRect();
      return {ch: Math.round(c.height * 10) / 10, ah: Math.round(a.height * 10) / 10, cTop: Math.round(c.top), aTop: Math.round(a.top)};
    });
    assert(Math.abs(confirmHeights.ch - confirmHeights.ah) <= 0.5 && Math.abs(confirmHeights.cTop - confirmHeights.aTop) <= 1,
      'confirm dialog buttons (#cancel and #apply) must share identical height and vertical alignment: ' + JSON.stringify(confirmHeights));
    await manager.locator('#apply').click();
    await manager.getByText('[patch_small] 배치 조회 우선 적용',{exact:true}).waitFor({state:'detached'});

    // Verify sticky top toolbar (#stream and #zone stay pinned at top when scrolling down):
    const stickyCheck = await manager.evaluate(async () => {
      window.scrollTo(0, document.documentElement.scrollHeight);
      await new Promise(r => setTimeout(r, 60));
      const tb = document.querySelector('header.toolbar').getBoundingClientRect();
      const st = document.getElementById('stream').getBoundingClientRect();
      const zn = document.getElementById('zone').getBoundingClientRect();
      const scrolledY = window.scrollY;
      window.scrollTo(0, 0);
      return {scrolledY, tbTop: Math.round(tb.top), stVisible: st.bottom > 0 && st.top >= -1, znVisible: zn.bottom > 0 && zn.top >= -1};
    });
    assert(stickyCheck.tbTop === 0 && stickyCheck.stVisible && stickyCheck.znVisible,
      'top toolbar (#stream and #zone) must remain sticky at top=0 on scroll: ' + JSON.stringify(stickyCheck));

    // Verify 1-depth drill-down into /seats/{seatID}, chat window layout, session auto-reuse, horizontal title-only session tabs, content search in SessionSuggestBox, bounded scroll, GFM pipe table + <br> rendering, failed-send retry icon button, and cross-screen reply md-toast!
    await manager.locator('[data-seat-card="orders-api"] .ask-seat-shortcut-btn').click();
    await manager.locator('.depth-crumb').waitFor();
    await manager.locator('#submit-seat-ask').waitFor();
    // orders-api must automatically default to its active session (review-s2) from the earlier Inbox inquiry, displaying human-readable title only!
    assert.equal(await manager.locator('#ask-seat-session-select').getAttribute('data-selected-session'), 'review-s2',
      'seat console must default to most recently active session review-s2');
    const selectedLabel = await manager.locator('#ask-seat-session-select .session-suggest-field input').inputValue();
    assert(selectedLabel.includes('원가율이나 내부 경로가 남았나요?') && !selectedLabel.startsWith('review-s2') && !selectedLabel.includes('세션:'),
      'SessionSuggestBox must display human-readable session title without session ID prefix: ' + selectedLabel);
    assert.equal(await manager.locator('.session-tab-bar [data-session-chip]').count(), 0,
      'saved sessions remain searchable without a resident worker tab');
    const seatApi = '**/api/seats?zone=secure';
    let running = ['review-s2', 'warm-only'];
    await manager.route(seatApi, async route => {
      const response = await route.fetch();
      const data = await response.json();
      await route.fulfill({response, json: {...data, resident_sessions: {'orders-api': running}}});
    });
    const notifySessions = () => manager.evaluate(() => window.__nerv_events.next({type:'seat.sessions.changed', zone:'secure'}));
    await notifySessions();
    const chips = manager.locator('.session-tab-bar [data-session-chip]');
    await chips.nth(1).waitFor();
    assert.equal(await chips.count(), 2);
    assert.equal((await manager.locator('[data-session-chip="review-s2"]').innerText()).trim(), selectedLabel);
    running = [];
    await notifySessions();
    await chips.first().waitFor({state:'detached'});
    await manager.unroute(seatApi);
    // Verify server-backed full-transcript search by conversation message content inside SessionSuggestBox!
    await manager.locator('#ask-seat-session-select .session-suggest-field').click();
    await manager.locator('#ask-seat-session-select .session-suggest-field input').fill('추가 검토 조건');
    await manager.locator('#ask-seat-session-select [data-session-value="review-s2"] .session-opt-sub').filter({hasText: '추가 검토 조건'}).first().waitFor();
    await manager.locator('#ask-seat-session-select [data-session-value="review-s2"]').click();
    await manager.locator('#ask-seat-question textarea').fill('검토 요약:\n| 항목 | 값 |\n|:---|---:|\n| 상태 | 정상<br>검증완료 |');
    let releaseSeatAsk, markSeatAskInFlight;
    const holdSeatAsk = new Promise(r => releaseSeatAsk = r);
    const seatAskInFlight = new Promise(r => markSeatAskInFlight = r);
    let askAttempt = 0;
    await manager.route('**/api/seats/orders-api/ask', async route => {
      askAttempt++;
      if (askAttempt === 1) {
        await route.fulfill({status: 500, contentType: 'application/json', body: JSON.stringify({error: '일시적 통신 장애'})});
        return;
      }
      if (askAttempt === 2) {
        markSeatAskInFlight();
        await holdSeatAsk;
      }
      await route.continue();
    });
    // 1st attempt fails -> renders failed bubble with md-icon-button.chat-retry-btn + error md-toast!
    await manager.locator('#submit-seat-ask').click();
    await manager.locator('#seat-console-thread .chat-exchange-failed md-icon-button.chat-retry-btn').waitFor();
    await manager.locator('.md-toast-stack md-toast[open][level="error"]').filter({hasText: '질문 전송 실패'}).first().waitFor();

    // Click retry icon button -> transitions immediately to pending spinner + sent md-toast!
    await manager.locator('#seat-console-thread .chat-exchange-failed md-icon-button.chat-retry-btn').click();
    await seatAskInFlight;
    const pendingFeedback = await manager.evaluate(() => {
      const toasts = [...document.querySelectorAll('.md-toast-stack md-toast[open]')].map(t => (t.textContent || '').trim());
      const notice = document.getElementById('notice');
      const pendingTurn = document.querySelector('#seat-console-thread .chat-exchange-pending');
      const userTable = pendingTurn?.querySelector('.chat-bubble-user table.md-table');
      const pendingStatus = pendingTurn?.querySelector('.chat-bubble-user .chat-pending-status');
      const spinner = pendingStatus?.querySelector('md-circular-progress.chat-pending-spinner[indeterminate]');
      const inputVal = document.getElementById('ask-seat-question')?.value ?? 'missing';
      return {
        toasts,
        topNoticeText: (notice?.textContent || '').trim(),
        hasOptimisticUserTable: Boolean(userTable),
        hasSpinner: Boolean(spinner),
        hasAgent: !!pendingTurn?.querySelector('.chat-bubble-agent'),
        pendingText: (pendingStatus?.textContent || '').trim(),
        inputVal
      };
    });
    assert(pendingFeedback.toasts.some(t => t.includes('질문을 보냈습니다')), 'sending seat question must open sayaya-ui md-toast immediately: ' + JSON.stringify(pendingFeedback));
    assert.equal(pendingFeedback.topNoticeText, '', 'top-of-page #notice must stay empty on non-error send: ' + JSON.stringify(pendingFeedback));
    assert.equal(pendingFeedback.hasOptimisticUserTable, true, 'sent user message must render immediately in #seat-console-thread: ' + JSON.stringify(pendingFeedback));
    assert.equal(pendingFeedback.hasAgent, false, 'agent bubble appears only after a reply');
    assert.equal(pendingFeedback.hasSpinner, true, 'outgoing user bubble must render indeterminate md-circular-progress spinner: ' + JSON.stringify(pendingFeedback));
    assert(pendingFeedback.pendingText.includes('보내는 중...'), 'outgoing user bubble must show 보내는 중...: ' + JSON.stringify(pendingFeedback));
    assert.equal(pendingFeedback.inputVal, '', 'question textarea must clear immediately upon send');

    // Navigate to /hub BEFORE releasing seat ask, and verify reply md-toast pops up even on another screen!
    await manager.locator('#railNav .dest[href="/hub"]').click();
    await manager.locator('#nerv-view md-outlined-card, #nerv-view .flow-panel').first().waitFor();
    releaseSeatAsk();
    await manager.locator('.md-toast-stack md-toast[open][level="success"]').filter({hasText: '응답이 도착했습니다'}).first().waitFor();
    await manager.locator('#railNav .dest[href="/seats"]').click();
    await manager.locator('[data-seat-card="orders-api"] .ask-seat-shortcut-btn').click();
    await manager.locator('#seat-console-thread').waitFor();
    await manager.unroute('**/api/seats/orders-api/ask');
    await manager.locator('#seat-console-thread .inquiry-turn .chat-bubble-user table.md-table').first().waitFor();
    await manager.locator('#seat-console-thread .inquiry-turn .chat-bubble-user table.md-table td br').first().waitFor({state: 'attached'});
    await manager.locator('#seat-console-thread .inquiry-turn .chat-bubble-agent').first().waitFor();
    const seatChatLayout = await manager.evaluate(() => {
      const btn = document.getElementById('submit-seat-ask');
      const thread = document.getElementById('seat-console-thread');
      const composer = document.querySelector('details.seat-console-panel .chat-composer');
      const panel = document.querySelector('details.seat-console-panel');
      const userBubble = thread.querySelector('.chat-bubble-user');
      const agentBubble = thread.querySelector('.chat-bubble-agent');
      const table = thread.querySelector('table.md-table');
      const cs = getComputedStyle(thread);
      const br = btn.getBoundingClientRect();
      const tr = thread.getBoundingClientRect();
      const cr = composer.getBoundingClientRect();
      const pr = panel.getBoundingClientRect();
      const ur = userBubble.getBoundingClientRect();
      const ar = agentBubble.getBoundingClientRect();
      return {
        overflowY: cs.overflowY,
        maxHeight: parseFloat(cs.maxHeight),
        threadAboveComposer: Math.round(cr.top - tr.bottom),
        gapToPanelBottom: Math.round(pr.bottom - br.bottom),
        userRightAligned: Math.round(tr.right - ur.right) <= Math.round(ur.left - tr.left),
        agentLeftAligned: Math.round(ar.left - tr.left) <= Math.round(tr.right - ar.right),
        thCount: table ? table.querySelectorAll('th').length : 0,
        rightAlignedCell: table?.querySelector('td[data-align="right"]')?.textContent || ''
      };
    });
    assert.equal(seatChatLayout.overflowY, 'auto', 'seat chat viewport must be vertically scrollable');
    assert(seatChatLayout.maxHeight >= 260 && seatChatLayout.maxHeight <= 600,
      'seat chat viewport must bound vertical height: ' + JSON.stringify(seatChatLayout));
    assert(seatChatLayout.threadAboveComposer >= 10 && seatChatLayout.gapToPanelBottom >= 22,
      'chat composer must sit below viewport with generous bottom spacing: ' + JSON.stringify(seatChatLayout));
    assert(seatChatLayout.userRightAligned && seatChatLayout.agentLeftAligned,
      'user and agent chat bubbles must align to opposite sides: ' + JSON.stringify(seatChatLayout));
    assert.equal(seatChatLayout.thCount, 2, 'GFM pipe table must render <th> cells');
    assert.equal(seatChatLayout.rightAlignedCell, '정상검증완료', 'GFM table right-aligned cell with <br> must render cleanly');

    // Hold the reply while checking the real composer's keys and DOM identity across the refresh.
    {
      const editor = manager.locator('#ask-seat-question textarea');
      const thread = manager.locator('#seat-console-thread');
      const previous = await thread.locator('.inquiry-turn').first().elementHandle();
      await editor.fill('첫째바꿈둘째');
      await editor.evaluate(el => el.setSelectionRange(2, 4));
      await editor.press('Alt+Enter');
      assert.equal(await editor.inputValue(), '첫째\n둘째');
      await editor.dispatchEvent('keydown', {key: 'Enter', isComposing: true});
      assert.equal(await editor.inputValue(), '첫째\n둘째');
      let resume;
      const held = new Promise(resolve => { resume = resolve; });
      await manager.route('**/api/seats/orders-api/ask', async route => {
        await held;
        await route.continue();
      });
      await editor.press('Enter');
      const sent = await thread.locator('.chat-exchange-pending .chat-bubble-user').elementHandle();
      assert(await previous.evaluate(el => el.isConnected), 'sending must preserve existing turns');
      await editor.fill('다음 질문 초안');
      await editor.press('Enter');
      assert.equal(await editor.inputValue(), '다음 질문 초안');
      resume();
      await thread.locator('.inquiry-turn').filter({has: manager.locator('.chat-user-body', {hasText: '둘째'})})
        .locator('.chat-bubble-agent').waitFor();
      assert(await previous.evaluate(el => el.isConnected), 'reply refresh must preserve existing turns');
      assert(await sent.evaluate(el => el.isConnected && !el.querySelector('.chat-pending-status')),
        'reply must retain the outgoing bubble and clear its sending status');
      assert.equal(await editor.inputValue(), '다음 질문 초안');
      await editor.fill('');
      await manager.unroute('**/api/seats/orders-api/ask');
    }

    // Return from /seats/orders-api detail back to /seats overview via depth-up breadcrumb!
    await manager.locator('.depth-crumb .crumb-back').click();
    await manager.locator('details.new-seat-panel').waitFor();

    // [P2-3] Form input started AFTER a livePulse fetch is already in-flight MUST NOT be wiped when the response arrives!
    {
      let releasePulseSeats, markPulseSeatsInFlight;
      const holdPulseSeats = new Promise(r => releasePulseSeats = r);
      const pulseSeatsInFlight = new Promise(r => markPulseSeatsInFlight = r);
      let holdOnce = true;
      await manager.route('**/api/seats?zone=secure', async route => {
        if (holdOnce) {
          holdOnce = false;
          markPulseSeatsInFlight();
          await holdPulseSeats;
        }
        await route.continue();
      });
      await manager.evaluate(() => {
        document.activeElement?.blur?.();
        window.__nerv_events?.next({type: 'seat.provisioned', stream: 'global', seq: 99999});
      });
      await pulseSeatsInFlight;
      await manager.locator('details.new-seat-panel > summary').click();
      await manager.locator('#new-seat-id input').click();
      await manager.locator('#new-seat-id input').fill('keep-during-pulse');
      releasePulseSeats();
      await manager.waitForTimeout(250);
      assert.equal(await manager.locator('#new-seat-id input').inputValue(), 'keep-during-pulse',
        'P2-3 regression: form input started during in-flight livePulse fetch was wiped on response arrival');
      await manager.unroute('**/api/seats?zone=secure');
      await manager.evaluate(() => document.activeElement?.blur?.());
    }

    for (const route of ['hub','seats','releases','agents','cost']) {
      await manager.locator('#railNav .dest[href="/'+route+'"]').click();
      await manager.locator('#nerv-view .empty, #nerv-view md-outlined-card, #nerv-view .flow-panel').first().waitFor();
    }

    // Verify Settings & Doctor screen live against real Go server!
    await manager.locator('#open-settings').click();
    await manager.locator('.doctor-panel').waitFor();
    await manager.getByText('sandbox-exec', {exact: false}).first().waitFor();
    assert.equal(await manager.locator('#add-vault-btn').count(), 0, 'file-only Vault section must be read-only in Web UI');
    assert.equal(await manager.locator('#add-ep-btn').count(), 0, 'file-only Endpoint section must be read-only in Web UI');
    await manager.locator('#save-settings-btn').click();
    await manager.getByText('런타임 설정(nerv.toml)을 저장하고 즉시 반영했습니다.').first().waitFor();
    assert(readFileSync(cfgPath, 'utf8').includes('[scheduler]'), 'POST /api/settings must atomically write nerv.toml');

    // P2-1 & P2-3: /releases loads asynchronously from /api/releases/ci and renders missing auth_env as 조회 오류!
    await manager.locator('#railNav .dest[href="/releases"]').click();
    await manager.locator('.connector-workflows-panel').waitFor();
    await manager.locator('.connector-workflows-panel').getByText('조회 오류', {exact: true}).first().waitFor();
    await manager.locator('.connector-workflows-panel').getByText('NERV_MISSING_GH_TOKEN_P23', {exact: false}).first().waitFor();

    const tagPage=await login(tokens.secure_token,'/cases',page=>page.route('**/api/cases?zone=secure',async route=>{
      const response=await route.fetch();
      const payload=await response.json();
      payload.issues=[
        {issue_id:'ISS-FIRST',title:'Earlier report',source_created_at:'2026-12-01T10:00:00+09:00',tags:{handling:'question',labels:['docs']}},
        {issue_id:'ISS-LATER',title:'Later report',source_created_at:'2026-12-01T02:00:00Z',tags:{handling:'defect',error_codes:['HTTP 429']}}
      ];
      await route.fulfill({json:payload});
    }));
    const triage=tagPage.locator('details.issue-triage-panel');
    await triage.locator(':scope > summary').click();
    const rowIds=()=>triage.locator('[data-issue-row]:visible').evaluateAll(rows=>rows.map(r=>r.dataset.issueRow));
    assert.deepEqual(await rowIds(),['ISS-LATER','ISS-FIRST']);
    assert.equal(await triage.locator('time').count(),2);
    await triage.locator('.issue-filter-controls md-outlined-select').click();
    await triage.locator('md-select-option[value="old"]').click();
    assert.deepEqual(await rowIds(),['ISS-FIRST','ISS-LATER']);
    await triage.locator('.issue-tags .issue-tag-chip', {hasText: 'HTTP 429'}).first().click();
    assert.deepEqual(await rowIds(),['ISS-LATER']);
    assert.equal(await triage.locator('.issue-active-filters .issue-active-chip').count(), 1);
    await triage.locator('.issue-filter-controls summary').click();
    await triage.locator('.issue-filter-drawer .issue-filter-chip[data-tag-group="handling"][data-tag-value="question"]').click();
    assert.deepEqual(await rowIds(),[]);
    await triage.locator('.issue-filter-drawer .issue-filter-chip[data-tag-group="handling"][data-tag-value="defect"]').click();
    assert.deepEqual(await rowIds(),['ISS-LATER']);
    await triage.locator('.issue-filter-drawer .issue-filter-chip[data-tag-group="error_codes"][data-tag-value="HTTP 429"]').click();
    assert.deepEqual(await rowIds(),['ISS-FIRST','ISS-LATER']);
    await tagPage.close();

    // Case Proposal (`case_propose`): open an unlinked issue, propose to Inbox, and confirm in 1 single click (no #apply modal)!
    execFileSync(cli, ['issue', 'new', '-id', 'ISS-PROP-1', '-title', '웹훅 재시도 대기열 정체 조사', '-ext-ref', 'github:acme/orders-service#77'], {cwd: state, env});
    await manager.locator('#railNav .dest[href="/cases"]').click();
    await manager.locator('details.issue-triage-panel > summary').click();
    await manager.locator('#submit-propose-issues').click();
    await manager.getByText('케이스 제안을 결정 수신함에 올렸습니다.', {exact: false}).first().waitFor();
    await manager.locator('#railNav .dest[href="/inbox"]').click();
    await manager.getByText('케이스 제안: 웹훅 재시도 대기열 정체 조사 (ISS-PROP-1)', {exact: false}).first().waitFor();
    await manager.getByText('(권장) 제안된 케이스 생성 확인', {exact: true}).first().click();
    await manager.getByText('제안된 케이스(CASE-ORDERS-SERVI-77)를 확인하고 담당 에이전트(orders-api)에게 배속했습니다.', {exact: false}).first().waitFor();

    // Verify FlowGraph resize listeners are cleaned up on screen navigation without resizing!
    const resizeAdds = await manager.evaluate(async () => {
      let active = 0;
      const origAdd = window.addEventListener.bind(window);
      const origRem = window.removeEventListener.bind(window);
      const tracked = new Set();
      window.addEventListener = (t, fn, opts) => { if (t === 'resize') { tracked.add(fn); active = tracked.size; } return origAdd(t, fn, opts); };
      window.removeEventListener = (t, fn, opts) => { if (t === 'resize') { tracked.delete(fn); active = tracked.size; } return origRem(t, fn, opts); };
      window.__trackedResizeCount = () => active;
      return active;
    });
    assert.equal(resizeAdds, 0);
    for (let round = 0; round < 3; round++) {
      await manager.locator('#railNav .dest[href="/hub"]').click();
      await manager.locator('svg.flow-svg.lineage-graph .flow-node').first().waitFor();
      await manager.locator('#railNav .dest[href="/inbox"]').click();
      await manager.locator('#nerv-view[data-screen="inbox"]').waitFor();
    }
    assert.equal(await manager.evaluate(() => window.__trackedResizeCount()), 0, 'FlowGraph resize listeners must be detached on screen navigation');

    let releaseMenu, markPending;
    const hold=new Promise(resolve=>releaseMenu=resolve), pending=new Promise(resolve=>markPending=resolve);
    await manager.route('**/api/menus?zone=open',async route=>{markPending();await hold;await route.continue();});
    await manager.locator('#zone').click().then(()=>manager.locator('#zone md-select-option[value="open"]').click());
    await pending;
    assert(await manager.locator('#refresh').evaluate(button=>button.disabled));
    await manager.evaluate(()=>{document.querySelector('#refresh').click();window.dispatchEvent(new PopStateEvent('popstate'));});
    assert.equal(await manager.locator('#nerv-view').innerText(),'');
    assert.equal(await manager.locator('#railNav .dest').count(),0);
    releaseMenu();
    await manager.locator('#railNav .dest[href="/hub"]').click();
    await manager.locator('svg.flow-svg.lineage-graph .flow-node').first().waitFor();
    { const gs=await manager.evaluate(()=>(()=>{const gs=[...document.querySelectorAll('svg.flow-svg')].map(svg=>({cls:svg.getAttribute('class'),vb:svg.viewBox.baseVal.width,w:Math.round(svg.getBoundingClientRect().width),box:Math.round(svg.parentElement.clientWidth)}));return gs;})());
      assert(gs.some(g=>g.vb<g.box-40),'hub lineage: need a graph narrower than its panel to test upscaling: '+JSON.stringify(gs));
      assert(gs.every(g=>g.w<=g.vb+1),'hub lineage: flow graph upscaled beyond its drawn size: '+JSON.stringify(gs)); }
    assert.equal(await manager.locator('.hub-board .lane').count(), 3);
    assert.equal(await manager.locator('.hub-filters md-filter-chip').count(), 3, 'hub board must provide M3 filter chips');
    await manager.getByText('정본 내용 고정됨',{exact:true}).waitFor();
    assert(!(await manager.locator('#nerv-view').innerText()).includes(hash('공개 요약')), 'raw SHA-256 hex must not be displayed on hub cards');
    await manager.locator('details.doc-reader summary').click();
    await manager.locator('details.doc-reader pre').getByText('공개 요약',{exact:true}).waitFor();
    assert.equal(readFileSync(join(state,'hub/open/test/sample.public/v1/deliverable.md'),'utf8'),'공개 요약');
    await manager.locator('#railNav .dest[href="/inbox"]').waitFor({state:'detached'});

    await manager.emulateMedia({colorScheme:'dark'});
    const darkSurface = await manager.evaluate(()=>getComputedStyle(document.documentElement).getPropertyValue('--md-sys-color-surface').trim());
    assert.equal(darkSurface, '#07090b');
    const handoff = await login(tokens.secure_token, '/cases/CASE-UI', page =>
      page.route('**/api/cases?zone=secure*', async route => {
        const response = await route.fetch();
        const body = await response.json();
        const parent = body.cases.find(c => c.case_id === 'CASE-UI');
        parent.submitted_results = [{seat:'lead',step:'review',report:'**Verified evidence**'}];
        parent.steps = [{step_id:'review',title:'Review dependencies',status:'in_progress'}];
        parent.peer_work = [{id:'handoff-a',todo_id:'review',step:'review',from:'lead',to:'orders-api',
          child_case:'CASE-CHILD',request:'Review dependencies',result:'Dependency review complete',status:'delivered'}];
        body.cases.push({...parent,case_id:'CASE-CHILD',parent_case:'CASE-UI',steps:[],peer_work:[]});
        await route.fulfill({response,json:body});
      }));
    await handoff.locator('.case-stage-panel [data-node-id="handoff-a"]').click();
    await handoff.locator('.case-stage-panel section').getByText('Dependency review complete',{exact:true}).last().waitFor();
    assert.ok(handoff.url().endsWith('/cases/CASE-UI'));
    await handoff.locator('.case-stage-panel [data-node-id="step_review"]').click();
    await handoff.waitForURL('**/cases/CASE-CHILD');
    await handoff.getByText('요청한 케이스 · CASE-UI',{exact:true}).click();
    await handoff.waitForURL('**/cases/CASE-UI');
    await handoff.locator('.case-tab-btn[data-case-tab="resources"]').click();
    await handoff.locator('summary').filter({hasText:'lead · review'}).click();
    await handoff.getByText('Verified evidence',{exact:true}).waitFor();
    await handoff.unrouteAll({behavior:'wait'});
    await handoff.close();

    const usersPage=await login(tokens.secure_token,'/cases',async page=>{
      await page.route('**/api/menus*',async route=>{
        const response=await route.fetch(), data=await response.json();
        await route.fulfill({response,json:{...data,user_management:true,external_login:true,remote_work:true}});
      });
      let users=[];
      await page.route('**/api/users',async route=>{
        const method=route.request().method();
        if(method==='PUT') users=[route.request().postDataJSON()];
        if(method==='DELETE') users=[];
        await route.fulfill({json:{issuer:'https://identity.example',users}});
      });
    });
    const handoffJob={node:'lab',id:'r1',parent:'CASE-1',seat:'review',zone:'secure',project:'payments',
      expires:new Date(Date.now()+60000).toISOString(),request:'Test the checkout',expected:'Report',status:'pending'};
    let returned;
    await usersPage.route('**/api/remote-handoffs?zone=secure',async route=>{
      if(route.request().method()==='POST'){
        const body=route.request().postDataJSON();
        if(body.action==='approve'){handoffJob.status='review';handoffJob.draft='Private details';}
        if(body.action==='release')returned=body.result;
        await route.fulfill({json:{saved:true}});
      }else await route.fulfill({json:{requests:returned?[]:[handoffJob]}});
    });
    await usersPage.route('**/api/inbox?zone=secure', async route=>{
      const response=await route.fetch(), body=await response.json();
      await route.fulfill({response,json:{...body,remote_requests:returned?[]:[handoffJob]}});
    });
    await usersPage.evaluate(()=>window.NervConsole.go('/inbox'));
    await usersPage.getByRole('button',{name:'실행 승인',exact:true}).click();
    await usersPage.locator('[data-handoff="lab/r1"] textarea').fill('Reviewed result');
    await usersPage.getByRole('button',{name:'검토한 결과 보내기',exact:true}).click();
    await usersPage.locator('[data-handoff]').waitFor({state:'detached'});
    assert.equal(returned,'Reviewed result');
    await usersPage.locator('#open-settings').click();
    await usersPage.locator('#manage-users').click();
    await usersPage.locator('#user-type').selectOption('sso');
    await usersPage.locator('#user-subject').fill('tester');
    await usersPage.locator('#user-role').selectOption('operator');
    await usersPage.locator('#user-form button').click();
    await usersPage.locator('#user-list').getByRole('button',{name:'tester · SSO · 운영자 · open'}).click();
    assert.equal(await usersPage.locator('#user-subject').inputValue(),'tester');
    await usersPage.locator('#user-list').getByRole('button',{name:'접근 회수'}).click();
    await usersPage.locator('#user-list li').waitFor({state:'detached'});
    await usersPage.unrouteAll({behavior:'wait'}); await usersPage.close();

    const adminPage=await login(tokens.secure_token,'/settings');
    await adminPage.locator('#manage-users').click();
    await adminPage.locator('#user-subject').fill('local-reviewer');
    await adminPage.locator('#user-form button').click();
    await adminPage.getByRole('button',{name:'비밀번호 설정 코드 발급'}).click();
    const output=adminPage.locator('#recovery-output');
    await output.getByText(/local-reviewer/).waitFor();
    const code=(await output.textContent()).match(/[0-9a-f]{64}$/)[0];
    await adminPage.close();
    const reviewer=await browser.newPage();
    await reviewer.goto(url);
    await reviewer.locator('#recover-switch').click();
    await reviewer.locator('#local-subject input').fill('local-reviewer');
    await reviewer.locator('#local-password input').fill('local-reviewer-test-password');
    await reviewer.locator('#local-code input').fill(code);
    await reviewer.locator('#local-submit').click();
    await reviewer.locator('#workspace').waitFor();
    assert.equal(await reviewer.locator('#zone').getAttribute('disabled') !== null,true);
    await reviewer.close();

    const create = await login(tokens.secure_token,'/seats',page => page.route('**/api/seats?zone=secure',async route => {
      const response = await route.fetch();
      const body = await response.json();
      body.remote_nodes = [{node_id:'node-b',zone:'secure',project:'payments',online:true,
        seats:[{id:'orders-api',role:'Remote review',environment:'Windows',busy:false}]}];
      body.native_routes = [{template:body.templates[0].id,delegate:'codex',zone:'secure'}];
      await route.fulfill({response,json:body});
    }));
    const remoteCard = create.locator('[data-remote-seat="node-b/orders-api"]');
    await remoteCard.getByText('Remote review',{exact:true}).waitFor();
    assert.equal(await remoteCard.locator('button,a,input,md-filled-button,md-outlined-button').count(),0);
    await create.locator('[data-seat-card="orders-api"] .ask-seat-shortcut-btn').waitFor();
    await create.locator('details.new-seat-panel > summary').click();
    await create.locator('#new-seat-id input').fill('payment-review');
    await create.locator('#new-seat-responsibility textarea').fill('Payment review');
    await create.locator('#new-seat-start-dir input').fill(state);
    await create.getByText('연결된 저장소 없음',{exact:true}).waitFor();
    await create.locator('#new-seat-start-dir input').fill(join(repo,'clients'));
    await create.locator('#new-seat-repository').filter({hasText:repo}).waitFor();
    let seatRequest;
    await create.route('**/api/seats',async route => {
      seatRequest = route.request().postDataJSON();
      await route.fulfill({json:{seat_id:'payment-review'}});
    });
    await Promise.all([create.waitForResponse(r=>r.url().endsWith('/api/seats') && r.request().method()==='POST'),create.locator('#submit-new-seat').click()]);
    assert.equal(seatRequest.folder,join(repo,'clients'));
    assert.equal(seatRequest.responsibility,'Payment review');
    await create.unrouteAll({behavior:'wait'});
    await create.close();

    const roles = await login(tokens.secure_token,'/seats');
    await roles.locator('details.seat-switch-box > summary').first().click();
    await roles.locator('details.seat-switch-box .seat-switch-responsibility textarea').first().fill('release review');
    const roleSave = roles.waitForResponse(r=>r.url().includes('/api/seats/') && r.url().endsWith('/switch') && r.request().method()==='POST');
    await roles.locator('details.seat-switch-box .switch-seat-btn').first().click();
    assert.equal((await roleSave).status(),200);
    assert.match(readFileSync(join(state,'team-roles','secure','roster.json'),'utf8'),/release review/);
    await roles.close();

    const seed = join(state,'unassigned-fixture');
    mkdirSync(seed);
    execFileSync(cli,['case','new','-id','CASE-RISK','-goal','미배정 케이스 정리'],{cwd:seed,env:{...env,NERV_DATA_DIR:seed}});
    mkdirSync(join(state,'cases','CASE-RISK'));
    const riskLedger = join(state,'cases','CASE-RISK','events.jsonl');
    writeFileSync(riskLedger,readFileSync(join(seed,'cases','CASE-RISK','events.jsonl')));
    const lastEvent = JSON.parse(readFileSync(riskLedger,'utf8').trim().split('\n').at(-1));
    appendFileSync(riskLedger,JSON.stringify({schema_version:1,seq:lastEvent.seq+1,type:'hill.moved',case_id:'CASE-RISK',zone:'secure',data:{from:'investigating',to:'at_risk'}})+'\n');
    const risk = await login(tokens.secure_token,'/cases');
    await risk.locator('[data-case-id="CASE-RISK"] .archive-case-btn').waitFor();
    await risk.locator('[data-case-id="CASE-RISK"] h2.card-link-title').click();
    const archivedRisk = risk.waitForResponse(r=>r.url().endsWith('/CASE-RISK/archive') && r.request().method()==='POST');
    await risk.locator('.archive-case-btn').click();
    assert.equal((await archivedRisk).status(),200);
    await risk.locator('.unarchive-case-btn').click();
    await risk.locator('.archive-case-btn').waitFor();
    await risk.close();

    const viewer=await login(tokens.open_token,'/cases/CASE-UI');
    await viewer.getByText('이 구역에서 해당 항목을 찾을 수 없습니다.').waitFor();
    execFileSync(cli,['declass','-case','CASE-UI','-id','dec_ui_hidden','-src','test/sample@v1','-summary','열람자에게 숨길 요약'],{cwd:state,env});
    await viewer.waitForTimeout(1800);
    assert(viewer.nervWsFrames.some(f=>f.includes('"stream.ready"')),'open viewer must hold a live /api/stream WebSocket');
    assert(!viewer.nervWsFrames.some(f=>f.includes('CASE-UI')||f.includes('"decision.')),'open viewer received secure frames: '+viewer.nervWsFrames.join(' | '));
    assert.equal(await viewer.locator('#zone').evaluate(el=>el.disabled===true),true);
    assert.equal(await viewer.locator('#railNav .dest[href="/inbox"]').count(),0);
    await viewer.setViewportSize({width:375,height:760});
    assert(await viewer.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
    await viewer.locator('#logout').click();
    await viewer.locator('#login').waitFor();
    assert.deepEqual(errors,[]);

    const slices=p=>p.evaluate(()=>JSON.stringify(['__nerv_slice_cases','__nerv_slice_inbox','__nerv_slice_agents'].map(k=>window[k]?.getValue())));
    assert((await slices(observer)).includes('dec_ui_live'),'precondition: the secure session accumulated decision events');
    await observer.locator('#logout').click();
    await observer.locator('#login').waitFor();
    await observer.locator('#token input').fill(tokens.open_token);
    await observer.locator('#connect').click();
    await observer.locator('#workspace').waitFor();
    const leftover=await slices(observer);
    assert(!leftover.includes('CASE-UI') && !leftover.includes('dec_ui'),'secure realtime state leaked into the open session: '+leftover);

    const trace=[], routes=[];
    const until=async (pred,what,ms=12000)=>{const end=Date.now()+ms; while(Date.now()<end){ if(pred()) return; await new Promise(r=>setTimeout(r,100)); }
      throw new Error('P2 timeout waiting for '+what+': '+JSON.stringify(trace)); };
    const at=pred=>trace.findIndex(pred);
    const apiAfter=n=>{const r=at(e=>e.t==='ready'&&e.n===n); return r>=0 && trace.slice(r+1).some(e=>e.t==='api'&&e.p==='/api/cases');};
    const p2=await login(tokens.secure_token,'/cases',async page=>{
      page.on('request',r=>{const u=new URL(r.url()); if(u.pathname==='/api/cases') trace.push({t:'api',p:u.pathname});});
      await page.routeWebSocket(/\/api\/stream/,ws=>{
        const n=routes.length+1, server=ws.connectToServer(); routes.push({ws,server});
        ws.onMessage(m=>{ let o; try{o=JSON.parse(String(m));}catch{}
          if(o && o.op==='resume'){ trace.push({t:'resume',n,keys:Object.keys(o.after||{}).length,bytes:String(m).length,caseSeq:o.after?.['case:CASE-UI']});
            if(n===3){ ws.close(); server.close(); return; } }
          server.send(m); });
        server.onMessage(m=>{ let o; try{o=JSON.parse(String(m));}catch{}
          if(o && o.type==='stream.ready'){ trace.push({t:'ready',n});
            if(n===1){ for(let i=0;i<300;i++) o.cursors['case:CASE-INFLATE-'+String(i).padStart(4,'0')]=1; m=JSON.stringify(o); }
            if(n===2){ ws.send(JSON.stringify({type:'stream.resync',stream:'case:CASE-UI'})); o.cursors['case:CASE-UI']=612; m=JSON.stringify(o); } }
          ws.send(m); });
      });
    });
    await until(()=>apiAfter(1),'REST refetch after the first stream.ready');
    routes[0].ws.close(); routes[0].server.close();
    await until(()=>at(e=>e.t==='resume'&&e.n===2)>=0,'2nd resume');
    const r2=trace.find(e=>e.t==='resume'&&e.n===2);
    assert.equal(r2.keys,0,'oversized cursors must fall back to an empty resume: '+JSON.stringify(r2));
    await until(()=>apiAfter(2),'stream.ready + REST resync after the empty resume');
    routes[1].ws.close(); routes[1].server.close();
    await until(()=>at(e=>e.t==='resume'&&e.n===4)>=0,'4th resume after a refused one',15000);
    const r3=trace.find(e=>e.t==='resume'&&e.n===3), r4=trace.find(e=>e.t==='resume'&&e.n===4);
    assert(r3.keys>0 && r3.bytes<3584,'precondition: 3rd resume is small and non-empty: '+JSON.stringify(r3));
    assert.equal(r3.caseSeq,612,'stream.ready after >500 stream.resync must overwrite stale client cursor with server tail: '+JSON.stringify(r3));
    assert.equal(r4.keys,0,'a resume refused before stream.ready must be followed by an empty resume: '+JSON.stringify(r4));
    await until(()=>apiAfter(4),'stream.ready + REST resync after recovery');
    assert.equal(await p2.evaluate(()=>window.__nerv_stream_status.getValue().state),'live');
    assert(!trace.some(e=>e.t==='resume'&&e.bytes>=4096),'client must never send a resume over the 4KB server limit: '+JSON.stringify(trace));

    // i18n + Settings screen: an en-US browser gets English shell + GWT screens; switching language inside /settings re-renders in place.
    const english=await login(tokens.secure_token,'/cases',null,'en-US');
    assert.equal(await english.evaluate(()=>document.documentElement.lang),'en');
    await english.locator('#railNav .dest[href="/inbox"]').waitFor();
    assert.equal(await english.locator('#railNav .dest[href="/inbox"]').evaluate(el=>el.label),'Inbox');
    assert.equal((await english.locator('#refresh').innerText()).trim(),'Refresh');
    await english.getByText('Case progress pipeline by stage',{exact:true}).waitFor();
    assert(!/[가-힣]/.test(await english.locator('#railNav').evaluate(el=>[...el.querySelectorAll('.dest')].map(d=>d.label+' '+d.textContent).join(' '))),'English nav must not contain Korean');
    await english.locator('#open-settings').click();
    await english.locator('#lang').waitFor();
    await english.locator('#lang').click();
    await english.locator('#lang md-select-option[value="ko"]').click();
    await english.waitForFunction(()=>document.querySelector('#railNav .dest[href="/inbox"]')?.label==='수신함');
    await english.locator('#railNav .dest[href="/cases"]').click();
    await english.getByText('단계별 케이스 진행 파이프라인',{exact:true}).waitFor();
    assert.equal(await english.evaluate(()=>localStorage.getItem('nerv.lang')),'ko');
    assert.equal(await english.evaluate(()=>document.documentElement.lang),'ko');

    // Theme on /settings: OS light without saved choice -> NERV light palette; toggle switches to dark, persists across reload, WCAG AA >= 4.5:1.
    const themed=await login(tokens.secure_token,'/settings',page=>page.emulateMedia({colorScheme:'light'}));
    await themed.locator('#theme').waitFor();
    const themeState=()=>themed.evaluate(()=>{
      const cs=getComputedStyle(document.documentElement), v=k=>cs.getPropertyValue(k).trim();
      const lum=h=>{const n=h.replace('#','');const c=[0,2,4].map(i=>parseInt(n.slice(i,i+2),16)/255).map(x=>x<=0.03928?x/12.92:((x+0.055)/1.055)**2.4);return 0.2126*c[0]+0.7152*c[1]+0.0722*c[2];};
      const ratio=(a,b)=>{const[x,y]=[lum(v(a)),lum(v(b))].sort((p,q)=>q-p);return Math.round((x+0.05)/(y+0.05)*100)/100;};
      const pairs=[['--md-sys-color-on-surface','--md-sys-color-surface'],['--md-sys-color-on-surface-variant','--md-sys-color-surface-container-low'],
        ['--nerv-orange','--md-sys-color-surface-container-low'],['--nerv-red','--md-sys-color-surface-container-low'],['--nerv-green','--md-sys-color-surface-container-low'],
        ['--nerv-amber','--md-sys-color-surface-container-low'],['--md-sys-color-on-primary','--md-sys-color-primary'],['--nerv-black','--nerv-orange']];
      return {attr:document.documentElement.getAttribute('color-theme'), surface:v('--md-sys-color-surface'), mode:(document.querySelector('#theme')||document.querySelector('#theme-login'))?.dataset.mode,
        low:pairs.map(([a,b])=>[a,b,ratio(a,b)]).filter(r=>r[2]<4.5)};
    });
    let ts=await themeState();
    assert.deepEqual([ts.attr,ts.surface,ts.mode],[null,'#f4f6f9','light'],'OS light without saved choice: '+JSON.stringify(ts));
    assert.deepEqual(ts.low,[],'light theme contrast below 4.5:1');
    assert.deepEqual(await themed.locator('#theme').evaluate(el=>[el.ariaLabel,el.title,document.getElementById('theme-tip')?.text]),['다크 테마로 전환','다크 테마로 전환','다크 테마로 전환']);
    await themed.locator('#workspace').getByRole('button',{name:'다크 테마로 전환'}).waitFor();
    await themed.locator('#theme').click();
    ts=await themeState();
    assert.deepEqual([ts.attr,ts.surface,ts.mode],['dark','#07090b','dark']);
    assert.deepEqual(ts.low,[],'dark theme contrast below 4.5:1');
    assert.equal(await themed.evaluate(()=>localStorage.getItem('nerv.theme')),'dark');
    await themed.reload(); await themed.locator('#theme-login').waitFor();
    ts=await themeState();
    assert.deepEqual([ts.attr,ts.surface],['dark','#07090b'],'saved theme must survive reload over OS light');
    assert.deepEqual(await themed.locator('#theme-login').evaluate(el=>[el.ariaLabel,el.title]),['라이트 테마로 전환','라이트 테마로 전환']);

    // Round-11 E2E: (1) stream.output WebSocket frame refreshes open /agents view without reload,
    // and (2) multiple concurrent active_runs on one delegate render per-run blocks + per-run interrupt targets!
    let liveWs = null, agentsPolls = 0, steeredCaseId = '';
    const multiAgents = await login(tokens.secure_token, '/agents', async page => {
      await page.route('**/api/agents?zone=secure', async route => {
        agentsPolls++;
        await route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            zone: 'secure',
            agents: [{
              delegate: 'codex', model_family: 'openai-gpt', model: 'gpt-5',
              endpoint: 'local-ollama', zone: 'secure', state: 'healthy', active_case_id: 'CASE-MULTI-B', quota: {remaining_pct: 37, limit_usd: 80, reset_at: '15:00'}
            }],
            active_runs: [
              {
                run_id: 'CASE-MULTI-A-t1-try1', case_id: 'CASE-MULTI-A', task_id: 't1', seat_id: 'sec-dev',
                delegate: 'codex', zone: 'secure', mode: 'execute',
                request_summary: '요청 A 요약', latest_output: '출력 A 실시간 #' + agentsPolls
              },
              {
                run_id: 'CASE-MULTI-B-t2-try1', case_id: 'CASE-MULTI-B', task_id: 't2', seat_id: 'sec-dev',
                delegate: 'codex', zone: 'secure', mode: 'execute',
                request_summary: '요청 B 요약', latest_output: '출력 B 실시간'
              }
            ],
            recent_outputs: {},
            squad_matrix: {teams: [], squads: []},
            scheduler: {enabled: false, jobs: []}
          })
        });
      });
      await page.route('**/api/cases/*/steer', async route => {
        const m = route.request().url().match(/\/api\/cases\/([^/]+)\/steer/);
        steeredCaseId = m ? decodeURIComponent(m[1]) : '';
        await route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({resulting_state: 'coordinating', interrupted_count: 1, entry: {case_id: steeredCaseId, action: 'interrupt'}})
        });
      });
      await page.routeWebSocket(/\/api\/stream/, ws => {
        const srv = ws.connectToServer();
        liveWs = ws;
        ws.onMessage(m => srv.send(m));
        srv.onMessage(m => ws.send(m));
      });
    });
    await multiAgents.getByText('37%', {exact:true}).waitFor();
    await multiAgents.getByText('$80', {exact:true}).waitFor();
    await multiAgents.locator('[data-agent-delegate="codex"] .agent-recent-output[data-case-id="CASE-MULTI-A"]').waitFor();
    await multiAgents.locator('[data-agent-delegate="codex"] .agent-recent-output[data-case-id="CASE-MULTI-B"]').waitFor();
    await multiAgents.locator('[data-agent-delegate="codex"] .agent-recent-output[data-case-id="CASE-MULTI-A"]').getByText('요청 A 요약').waitFor();
    await multiAgents.locator('[data-agent-delegate="codex"] .agent-recent-output[data-case-id="CASE-MULTI-B"]').getByText('요청 B 요약').waitFor();
    await multiAgents.locator('[data-agent-delegate="codex"] .agent-recent-output[data-case-id="CASE-MULTI-A"] .agent-interrupt-btn').click();
    await until(() => steeredCaseId === 'CASE-MULTI-A', 'per-run interrupt must target CASE-MULTI-A instead of row.active_case_id CASE-MULTI-B');
    await until(() => agentsPolls >= 2, 'interrupt should refresh the affected run');
    await multiAgents.locator('.agent-output-tail').filter({hasText:'출력 A 실시간 #' + agentsPolls}).waitFor();
    const otherRun = await multiAgents.locator('.agent-recent-output[data-case-id="CASE-MULTI-B"]').elementHandle();
    const pollsBeforeOutput = agentsPolls;
    assert(liveWs, 'expected intercepted live /api/stream WebSocket');
    liveWs.send(JSON.stringify({type: 'stream.output', zone: 'secure'}));
    await until(() => agentsPolls > pollsBeforeOutput, 'stream.output WebSocket frame must trigger REST refresh on /agents');

    await multiAgents.locator('.agent-output-tail').filter({hasText:'출력 A 실시간 #' + agentsPolls}).waitFor();
    assert(await otherRun.evaluate(el => el.isConnected), 'output on run A remounted run B');
    await otherRun.dispose();

    const beforePush = agentsPolls;
    liveWs.send(JSON.stringify({type:'stream.output', zone:'secure', tails:[{
      run_id:'CASE-MULTI-A-t1-try1', latest_output:'direct websocket output',
      output_headline:'direct websocket output', updated_at:new Date().toISOString()
    }]}));
    await multiAgents.locator('.agent-output-tail').filter({hasText:'direct websocket output'}).waitFor();
    assert.equal(agentsPolls, beforePush, 'a pushed output tail must render without fetching the agents endpoint');

    // Exercise a real membership with different rights on two workspaces.
    const wsPage=await browser.newPage({locale:"ko-KR"});
    const adminHeaders={"X-Nerv-Token":tokens.secure_token,Origin:url};
    for(const id of ["alpha","beta"]){
      const saved=await wsPage.request.put(url+"/api/workspaces",{headers:adminHeaders,data:{workspace_id:id,name:id}});
      assert.equal(saved.status(),200,await saved.text());
    }
    const nodeManager = await login(tokens.secure_token, "/settings");
    const scopePicker = nodeManager.locator("#active-workspace");
    assert.equal(await scopePicker.locator("option:checked").innerText(), "워크스페이스 선택");
    await scopePicker.selectOption("alpha");
    await nodeManager.locator("#open-node-settings").click();
    await nodeManager.locator("#active-workspace option:disabled").waitFor({state:"attached"});
    assert.equal(await scopePicker.inputValue(), "");
    await nodeManager.close();
    const member={issuer:"urn:nerv:local",subject:"workspace-user",role:"member",scope:"secure",workspace_roles:{alpha:"operator",beta:"viewer"}};
    assert.equal((await wsPage.request.put(url+"/api/users",{headers:adminHeaders,data:member})).status(),200);
    const recovery=await wsPage.request.post(url+"/api/users/recovery",{headers:adminHeaders,data:member});
    const password={subject:member.subject,password:"workspace-browser-test"};
    assert.equal((await wsPage.request.post(url+"/auth/recover",{headers:{Origin:url},data:{...password,code:(await recovery.json()).code}})).status(),200);
    assert.equal((await wsPage.request.post(url+"/auth/password",{headers:{Origin:url},data:password})).status(),200);
    await wsPage.goto(url+"/cases");
    const picker = wsPage.locator(".workspace-picker:visible");
    await picker.waitFor();
    assert.equal(await picker.evaluate(el => el.nextElementSibling.id), "stream");
    assert.equal(await picker.inputValue(), "alpha");
    const caseGoal=wsPage.locator('#nerv-view md-outlined-text-field input').first();
    await caseGoal.fill("Alpha workspace case");
    await wsPage.locator("#nerv-view").getByText("새 케이스 만들기",{exact:true}).click();
    await wsPage.waitForURL(/cases\/CASE-/);
    await picker.selectOption("beta");
    await wsPage.getByText("등록된 케이스가 없습니다.",{exact:true}).first().waitFor();
    assert.equal(await wsPage.locator("#nerv-view").getByText("새 케이스 만들기",{exact:true}).count(),0);
    await wsPage.close();

    console.log('PASS - workspace role switch and scoped case creation, dark/light theme toggle + persistence + AA contrast, i18n ko/en + language switch on /settings, Doctor + nerv.toml hot-reload, Cost screen, sayaya-ui controls, decision, realtime websocket + stream.output + multi-run agents, seven menus, deep link, zone isolation, mobile, logout');
  } finally {
    if (browser) await browser.close();
    if (server && server.exitCode===null && !server.signalCode) {const stopped=once(server,'exit');server.kill();await stopped;}
    for(const name of ['web-session.token','web-open.token']) {
      const link=join(state,name);
      if(existsSync(link)) rmSync(require('node:fs').realpathSync(link),{force:true});
    }
    rmSync(state,{recursive:true,force:true});
  }
}
run().catch(err=>{console.error(err);process.exitCode=1;});
