const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

function read(rel) {
  return fs.readFileSync(path.join(uiRoot, rel), 'utf8');
}

test('CASE-NERV-652: global approval queue drawer markup, controller, and styles are wired without breaking /inbox', () => {
  const indexHtml = read('shell-ui/src/main/webapp/index.html');
  const navJs = read('shell-ui/src/main/webapp/js/05-core-routing-nav.js') + '\n' + read('shell-ui/src/main/webapp/js/07-inbox-drawer.js');
  const consoleJs = read('shell-ui/src/main/webapp/console.js');
  const cssPart = read('shell-ui/src/main/webapp/css/18-domain-hubs-and-drawers.css');
  const consoleCss = read('shell-ui/src/main/webapp/console.css');

  assert.match(indexHtml, /id="inbox-drawer-toggle"/, 'index.html must include toolbar #inbox-drawer-toggle button');
  assert.match(indexHtml, /id="inbox-drawer"/, 'index.html must include slide-over #inbox-drawer container');
  assert.match(indexHtml, /id="inbox-drawer-open-full"/, 'drawer must link to full /inbox batch triage view');

  assert.match(navJs, /syncInboxDrawerToggle/, 'drawMenu must sync global inbox drawer badge count');
  assert.match(navJs, /window\.__nervInboxDrawer\s*=/, 'shell-ui must expose window.__nervInboxDrawer controller');
  assert.match(navJs, /inspectEvidence\(caseId,\s*decId,/, 'drawer quick actions must use governed inspectEvidence + resolve');
  assert.ok(consoleJs.includes('syncInboxDrawerToggle'), 'assembled console.js must include inbox drawer controller');

  assert.match(cssPart, /\.inbox-drawer\s*\{/, '15-chips-markdown-overlays.css must style .inbox-drawer');
  assert.match(cssPart, /@media\s*\(max-width:\s*720px\)\s*\{[^}]*\.inbox-drawer/s, 'mobile layout must present drawer as bottom sheet');
  assert.ok(consoleCss.includes('.inbox-drawer'), 'assembled console.css must include .inbox-drawer styles');
});

test('CASE-NERV-707: inbox drawer syncs body.inbox-drawer-open, smart CSS offsets, and narrow mutual exclusion with agent dock', () => {
  const drawerJs = read('shell-ui/src/main/webapp/js/07-inbox-drawer.js');
  const dockJs = read('shell-ui/src/main/webapp/js/30-agent-dock-core.js');
  const drawerCss = read('shell-ui/src/main/webapp/css/18-domain-hubs-and-drawers.css');
  const dockCss = read('shell-ui/src/main/webapp/css/40-agent-dock.css');
  const consoleCss = read('shell-ui/src/main/webapp/console.css');

  assert.match(drawerJs, /document\.body\.classList\.toggle\("inbox-drawer-open",\s*true\)/);
  assert.match(drawerJs, /document\.body\.classList\.toggle\("inbox-drawer-open",\s*false\)/);
  assert.match(drawerJs, /DrawerStore\.setDockCollapsedByInbox/);
  assert.match(dockJs, /onDockDrawerOpenChanged\(nextOpen\)/);

  // Desktop bottom-dock smart offset + reduced-motion guard
  assert.match(
    dockCss,
    /@media\s*\(min-width:\s*961px\)\s*\{\s*body\.inbox-drawer-open:not\(\.dock-side-right\)\s+\.agent-dock\s*\{\s*right:\s*calc\(var\(--inbox-drawer-w,\s*420px\)\s*\+\s*16px\);/s,
    '40-agent-dock.css must offset bottom dock left of open inbox drawer on desktop'
  );
  assert.match(dockCss, /@media\s*\(prefers-reduced-motion:\s*reduce\)[\s\S]*body\.inbox-drawer-open:not\(\.dock-side-right\)\s+\.agent-dock/s);

  // Wide right-docked side-by-side offset
  assert.match(
    drawerCss,
    /@media\s*\(min-width:\s*1440px\)\s*\{\s*body\.inbox-drawer-open\.dock-side-right:not\(\.dock-collapsed\)\s+\.inbox-drawer\s*\{\s*right:\s*var\(--nerv-dock-w,\s*var\(--dock-side-w,\s*420px\)\);/s,
    '18-domain-hubs-and-drawers.css must place inbox drawer beside right-docked agent dock on wide viewports'
  );
  assert.ok(consoleCss.includes('body.inbox-drawer-open:not(.dock-side-right) .agent-dock'));
  assert.ok(consoleCss.includes('body.inbox-drawer-open.dock-side-right:not(.dock-collapsed) .inbox-drawer'));

  // Behavioral simulation of mutual exclusion and restore logic
  const makeClassList = () => {
    const set = new Set();
    return {
      add: (c) => set.add(c),
      remove: (c) => set.delete(c),
      contains: (c) => set.has(c),
      toggle: (c, force) => {
        const next = force !== undefined ? Boolean(force) : !set.has(c);
        if (next) set.add(c);
        else set.delete(c);
        return next;
      }
    };
  };

  const bodyClassList = makeClassList();
  const drawerEl = { hidden: true, classList: makeClassList() };
  const toggleBtn = { attrs: {}, setAttribute(k, v) { this.attrs[k] = v; } };
  const win = { innerWidth: 800 };
  const doc = { body: { classList: bodyClassList } };
  let dockOpen = true;
  const dockCalls = [];

  const storesJs = read('shell-ui/src/main/webapp/js/01-domain-stores.js');
  const start = drawerJs.indexOf('  function isInboxDrawerMutuallyExclusiveWithDock()');
  const end = drawerJs.indexOf('  function toggleInboxDrawer()', start);
  assert.ok(start >= 0 && end > start, 'inbox drawer state block not found');
  // Extract only the state + mutual exclusion + open/close functions (skip RxJS subscription and bindInboxDrawerControls)
  const helperBlock = storesJs + '\n' +
    drawerJs.slice(start, drawerJs.indexOf('  if (rx && contextSubject', start)) +
    '\n' + drawerJs.slice(drawerJs.indexOf('  function openInboxDrawer()', start), end);

  const factory = new Function(
    'window', 'document', '$', 'getDockOpen', 'setDockDrawerOpen', 'refreshInboxDrawer',
    helperBlock
      .replace(/\bdockOpen\b/g, 'getDockOpen()')
      .replace(/typeof getDockOpen\(\) !== "undefined"/g, 'true') +
    '\nreturn { openInboxDrawer, closeInboxDrawer, onDockDrawerOpenChanged, isInboxDrawerMutuallyExclusiveWithDock, isOpen: () => DrawerStore.isInboxOpen() };'
  );

  let api;
  const setDockDrawerOpen = (open) => {
    dockOpen = Boolean(open);
    dockCalls.push(dockOpen);
    api.onDockDrawerOpenChanged(dockOpen);
  };
  api = factory(
    win,
    doc,
    (id) => (id === 'inbox-drawer' ? drawerEl : id === 'inbox-drawer-toggle' ? toggleBtn : null),
    () => dockOpen,
    setDockDrawerOpen,
    () => {}
  );

  // 1. Mobile (<= 960px): opening drawer collapses dock, closing restores dock
  win.innerWidth = 800;
  dockOpen = true;
  api.openInboxDrawer();
  assert.equal(bodyClassList.contains('inbox-drawer-open'), true);
  assert.equal(dockOpen, false, 'narrow viewport must collapse open dock when drawer opens');
  api.closeInboxDrawer();
  assert.equal(bodyClassList.contains('inbox-drawer-open'), false);
  assert.equal(dockOpen, true, 'closing drawer must restore previously collapsed dock');

  // 2. Narrow right-dock (< 1440px + dock-side-right): manual dock open closes drawer
  win.innerWidth = 1280;
  bodyClassList.add('dock-side-right');
  dockOpen = false;
  api.openInboxDrawer();
  assert.equal(api.isOpen(), true);
  setDockDrawerOpen(true);
  assert.equal(api.isOpen(), false, 'opening dock under mutual exclusion must auto-close inbox drawer');
  assert.equal(bodyClassList.contains('inbox-drawer-open'), false);

  // 3. Wide right-dock (>= 1440px) & desktop bottom-dock (1280px): both stay open simultaneously
  win.innerWidth = 1600;
  dockOpen = true;
  api.openInboxDrawer();
  assert.equal(api.isOpen(), true);
  assert.equal(dockOpen, true, 'wide right-dock viewport must allow side-by-side dock + drawer');
  api.closeInboxDrawer();

  bodyClassList.remove('dock-side-right');
  win.innerWidth = 1280;
  dockOpen = true;
  api.openInboxDrawer();
  assert.equal(api.isOpen(), true);
  assert.equal(dockOpen, true, 'desktop bottom-dock viewport must allow offset dock + drawer');
});

test('CASE-NERV-708: inbox drawer lazy-loads inbox module, includes remote handoffs/org proposals, compacts cards, and polishes mobile UX', () => {
  const indexHtml = read('shell-ui/src/main/webapp/index.html');
  const drawerJs = read('shell-ui/src/main/webapp/js/07-inbox-drawer.js');
  const drawerCss = read('shell-ui/src/main/webapp/css/18-domain-hubs-and-drawers.css');
  const inboxJava = read('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/Inbox.java');
  const cardJava = read('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxDecisionCard.java');
  const remoteJava = read('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxRemotePanel.java');

  // 1. Lazy-load inbox GWT module on drawer open + unified pending count
  assert.match(drawerJs, /!modules\.has\("inbox_drawer"\)/, 'refreshInboxDrawer must check whether inbox_drawer surface is registered');
  assert.match(drawerJs, /screen\("inbox"\)/, 'refreshInboxDrawer must lazy-load inbox GWT module when inbox_drawer is not yet registered');
  assert.match(drawerJs, /mountInboxDrawerSurface\(data\)/, 'refreshInboxDrawer must mount unified inbox_drawer surface');
  assert.match(drawerJs, /countInboxPendingItems\(data\)/, 'drawer badge/count must aggregate items, remote_requests, org_proposals, and org_provisions');

  // 2. Inbox.java registers inbox_drawer and renders remote_requests + org_proposals + org_provisions in DRAWER mode
  assert.match(inboxJava, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.register\("inbox_drawer",\s*this::renderDrawer\)/);
  assert.match(inboxJava, /enum InboxSurface/);
  assert.match(inboxJava, /remotePanel\.renderHandoff\(container,\s*job,\s*hKey\)/);
  assert.match(inboxJava, /remotePanel\.renderOrgProposal\(container,\s*prop,\s*pid,\s*canApproveOrg\)/);
  assert.match(inboxJava, /remotePanel\.renderOrgProvision\(container,\s*prov,\s*provId,\s*canApproveOrg\)/);
  assert.match(remoteJava, /void renderHandoff\(HTMLElement mountParent,/);
  assert.match(remoteJava, /void renderOrgProposal\(HTMLElement mountParent,/);
  assert.match(remoteJava, /void renderOrgProvision\(HTMLElement mountParent,/);

  // 3. Compact drawer card density preserving high-risk inspectEvidence contract
  assert.match(cardJava, /boolean compactDrawer = effSurface\.isDrawer\(\);/);
  assert.match(cardJava, /inbox-card is-drawer-card/);
  assert.match(cardJava, /drawerDetails\.className = "inbox-drawer-details"/);
  assert.match(cardJava, /if \(compactDrawer\) evGate\.open = false;/);
  assert.match(cardJava, /Rx(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.inspectEvidence\(caseId,\s*id\)/);

  // 4. Mobile (<= 720px) toolbar compactness, scrim backdrop click-to-close, and safe-area-inset-bottom
  assert.match(indexHtml, /id="inbox-drawer-scrim"/);
  assert.match(drawerJs, /scrim\.addEventListener\("click",\s*\(\)\s*=>\s*closeInboxDrawer\(\)\)/);
  assert.match(drawerCss, /@media\s*\(max-width:\s*720px\)[\s\S]*\.inbox-drawer-toggle-label\s*\{\s*display:\s*none;/s);
  assert.match(drawerCss, /@media\s*\(max-width:\s*720px\)[\s\S]*\.inbox-drawer-scrim\s*\{/s);
  assert.match(drawerCss, /padding-bottom:\s*calc\(12px\s*\+\s*env\(safe-area-inset-bottom,\s*0px\)\);/);
});

test('CASE-NERV-765: refreshInboxDrawer and mountInboxDrawerSurface execute without ReferenceError: screens/screen is not defined', async () => {
  const vm = require('node:vm');
  const drawerJs = read('shell-ui/src/main/webapp/js/07-inbox-drawer.js');
  const navJs = read('shell-ui/src/main/webapp/js/05-core-routing-nav.js');
  const consoleJs = read('shell-ui/src/main/webapp/console.js');

  assert.doesNotMatch(drawerJs, /\bscreens\.get\s*\(/, '07-inbox-drawer.js must never reference undeclared screens.get(...)');
  assert.doesNotMatch(navJs, /\bscreens\.get\s*\(/, '05-core-routing-nav.js must never reference undeclared screens.get(...)');
  assert.doesNotMatch(consoleJs, /\bscreens\.get\s*\(/, 'assembled console.js must never reference undeclared screens.get(...)');

  const start = drawerJs.indexOf('  function countInboxPendingItems(');
  assert.ok(start >= 0, 'countInboxPendingItems not found in 07-inbox-drawer.js');
  const readStart = drawerJs.indexOf('  let inboxRead,');
  const readEnd = drawerJs.indexOf('  if (rx && contextSubject', readStart);
  const snippet = drawerJs.slice(readStart, readEnd) + drawerJs.slice(start);

  const makeEl = () => {
    const cls = new Set();
    return {
      textContent: '',
      className: '',
      children: [],
      classList: {
        toggle(c, f) { if (f) cls.add(c); else cls.delete(c); },
        contains(c) { return cls.has(c); }
      },
      replaceChildren(...nodes) { this.children = nodes; },
      append(...nodes) { this.children.push(...nodes); },
      setAttribute() {}
    };
  };

  // 1) Lazy-load path: modules initially lacks inbox_drawer -> screen("inbox") loads & registers it, zero ReferenceError.
  const bodyEl = makeEl();
  const countEl = makeEl();
  const badgeEl = makeEl();
  const toggleBtn = makeEl();
  const modules = new Map();
  let screenCalls = 0;
  let mountedPayload = null;

  const sandbox = {
    epoch: 1, workspaceID: "demo",
    inboxState$: null,
    DrawerStore: { isInboxOpen: () => true },
    zone: 'secure',
    modules,
    $: (id) => ({
      'inbox-drawer-body': bodyEl,
      'inbox-drawer-count': countEl,
      'inbox-drawer-badge': badgeEl,
      'inbox-drawer-toggle': toggleBtn
    }[id] || null),
    document: { createElement: () => makeEl() },
    t: (_k, fb) => fb,
    request: async () => ({
      items: [{ decision_id: 'dec_1', case_id: 'CASE-1', resolved: false, headline: '승인 요청' }],
      remote_requests: [],
      org_proposals: [],
      org_provisions: [],
      snapshot_token: 'snap-1',
      case_goals: { 'CASE-1': '목표' }
    }),
    screen: async (id) => {
      screenCalls++;
      assert.equal(id, 'inbox');
      modules.set('inbox_drawer', (jsonStr, targetId) => {
        mountedPayload = { jsonStr, targetId };
      });
    },
    inspectEvidence: async () => ({}),
    resolve: async () => ({}),
    go: () => {},
    closeInboxDrawer: () => {}
  };
  vm.runInNewContext(`${snippet}\nthis.__run = refreshInboxDrawer;`, sandbox);
  await sandbox.__run();

  assert.equal(screenCalls, 1, 'refreshInboxDrawer must lazily call screen("inbox") once');
  assert.ok(mountedPayload, 'inbox_drawer renderer must be mounted after lazy load');
  assert.equal(mountedPayload.targetId, 'inbox-drawer-body');
  assert.equal(countEl.textContent, '1');
  assert.equal(badgeEl.textContent, '1');

  // 2) Defensive path: even when screen loader is absent, refreshInboxDrawer must fall back cleanly without ReferenceError.
  const fallbackBody = makeEl();
  const fallbackSandbox = {
    ...sandbox,
    modules: new Map(),
    $: (id) => (id === 'inbox-drawer-body' ? fallbackBody : makeEl()),
    screen: undefined
  };
  delete fallbackSandbox.screen;
  vm.runInNewContext(`${snippet}\nthis.__run = refreshInboxDrawer;`, fallbackSandbox);
  await fallbackSandbox.__run();
  assert.ok(fallbackBody.children.length > 0, 'fallback drawer renderer must render items without throwing');
});

test('CASE-NERV-970: mobile inbox drawer traps Tab/Shift+Tab, inerts background, restores focus on close, and desktop allows non-modal keyboard entry', () => {
  const vm = require('node:vm');
  const drawerJs = read('shell-ui/src/main/webapp/js/07-inbox-drawer.js');
  const storesJs = read('shell-ui/src/main/webapp/js/01-domain-stores.js');
  const indexHtml = read('shell-ui/src/main/webapp/index.html');
  const ko = JSON.parse(read('shell-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('shell-ui/src/main/i18n/language.en.json'));

  assert.match(indexHtml, /id="inbox-drawer-title"[^>]*tabindex="-1"/, 'drawer title must be programmatically focusable');
  assert.match(indexHtml, /id="inbox-drawer"[^>]*aria-labelledby="inbox-drawer-title"/, 'drawer must reference #inbox-drawer-title');
  assert.ok(ko['shell.inboxDrawer.title'] && en['shell.inboxDrawer.title']);
  assert.ok(ko['shell.inboxDrawer.close'] && en['shell.inboxDrawer.close']);

  const makeNode = (id, opts = {}) => {
    const attrs = {};
    const classes = new Set();
    return {
      id,
      hidden: Boolean(opts.hidden),
      disabled: false,
      isConnected: true,
      inert: false,
      attrs,
      children: opts.children || [],
      classList: {
        add: c => classes.add(c),
        remove: c => classes.delete(c),
        toggle: (c, f) => (f ? classes.add(c) : classes.delete(c)),
      },
      setAttribute(k, v) { attrs[k] = String(v); },
      getAttribute(k) { return attrs[k] ?? null; },
      removeAttribute(k) { delete attrs[k]; },
      hasAttribute(k) { return k in attrs; },
      getClientRects() { return this.hidden ? [] : [{width: 40, height: 40}]; },
      focus() { doc.activeElement = this; focusLog.push(id); },
      contains(target) { return target === this || this.children.includes(target); },
      querySelectorAll() { return this.children.filter(c => c.id !== 'inbox-drawer-title'); },
    };
  };

  const focusLog = [];
  const toggleBtn = makeNode('inbox-drawer-toggle');
  const titleEl = makeNode('inbox-drawer-title');
  const openFullBtn = makeNode('inbox-drawer-open-full');
  const closeBtn = makeNode('inbox-drawer-close');
  const drawerEl = makeNode('inbox-drawer', {hidden: true, children: [titleEl, openFullBtn, closeBtn]});
  const scrimEl = makeNode('inbox-drawer-scrim', {hidden: true});
  const railEl = makeNode('rail');
  const mainEl = makeNode('main');
  const headingEl = makeNode('heading');
  const workspaceEl = makeNode('workspace', {children: [railEl, mainEl, scrimEl, drawerEl]});
  const bodyEl = {classList: {toggle() {}, contains() { return false; }}};
  const doc = {body: bodyEl, activeElement: toggleBtn};
  const win = {innerWidth: 360};
  const navPaths = [];
  const byId = {
    'inbox-drawer': drawerEl,
    'inbox-drawer-toggle': toggleBtn,
    'inbox-drawer-title': titleEl,
    'inbox-drawer-open-full': openFullBtn,
    'inbox-drawer-close': closeBtn,
    'inbox-drawer-scrim': scrimEl,
    workspace: workspaceEl,
    heading: headingEl,
  };

  const start = drawerJs.indexOf('  const INBOX_DRAWER_FOCUSABLE_SELECTOR');
  const midEnd = drawerJs.indexOf('  if (rx && contextSubject', start);
  const openStart = drawerJs.indexOf('  function openInboxDrawer()', midEnd);
  const openEnd = drawerJs.indexOf('  function toggleInboxDrawer()', openStart);
  const snippet = storesJs + '\n' + drawerJs.slice(start, midEnd) + '\n' + drawerJs.slice(openStart, openEnd);
  const sandbox = {
    window: win,
    document: doc,
    $: id => byId[id] || null,
    refreshInboxDrawer: () => {},
    go: p => { navPaths.push(p); return Promise.resolve(); },
    requestAnimationFrame: fn => fn(),
  };
  vm.runInNewContext(
    `${snippet}\nthis.api = { openInboxDrawer, closeInboxDrawer, handleInboxDrawerKeydown, navigateInboxFullFromDrawer, isInboxDrawerModalMode };`,
    sandbox
  );

  // 1) Mobile 360px modal: opens with role=dialog, aria-modal=true, background inert, focuses close button
  sandbox.api.openInboxDrawer();
  assert.equal(drawerEl.getAttribute('role'), 'dialog');
  assert.equal(drawerEl.getAttribute('aria-modal'), 'true');
  assert.equal(railEl.inert, true);
  assert.equal(mainEl.inert, true);
  assert.equal(doc.activeElement, closeBtn);

  // Tab from last focusable wraps to first; Shift+Tab from first wraps to last
  let prevented = false;
  sandbox.api.handleInboxDrawerKeydown({key: 'Tab', shiftKey: false, preventDefault() { prevented = true; }});
  assert.equal(prevented, true);
  assert.equal(doc.activeElement, openFullBtn);

  prevented = false;
  sandbox.api.handleInboxDrawerKeydown({key: 'Tab', shiftKey: true, preventDefault() { prevented = true; }});
  assert.equal(prevented, true);
  assert.equal(doc.activeElement, closeBtn);

  // Escape closes drawer, clears background inert, and restores focus to toggleBtn
  sandbox.api.handleInboxDrawerKeydown({key: 'Escape', preventDefault() {}});
  assert.equal(drawerEl.hidden, true);
  assert.equal(railEl.inert, false);
  assert.equal(mainEl.inert, false);
  assert.equal(doc.activeElement, toggleBtn);

  // Open full /inbox skips toggle restore and focuses destination #heading
  sandbox.api.openInboxDrawer();
  sandbox.api.navigateInboxFullFromDrawer();
  assert.equal(drawerEl.hidden, true);
  assert.deepEqual(navPaths, ['/inbox']);
  // Promise.resolve microtask settles heading focus; verify non-modal desktop mode next
  win.innerWidth = 1440;
  doc.activeElement = toggleBtn;
  sandbox.api.openInboxDrawer();
  assert.equal(drawerEl.getAttribute('role'), 'complementary');
  assert.equal(drawerEl.getAttribute('aria-modal'), null);
  assert.equal(railEl.inert, false);
  assert.equal(mainEl.inert, false);
  assert.equal(doc.activeElement, titleEl, 'desktop non-modal drawer should move focus to drawer entry for immediate keyboard access');
  sandbox.api.closeInboxDrawer();
  assert.equal(doc.activeElement, toggleBtn);
});
