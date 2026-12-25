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
  const surfaceJava = read('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxSurface.java');
  const inboxJava = read('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/Inbox.java');
  const cardJava = read('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxDecisionCard.java');
  const cssPart = read('shell-ui/src/main/webapp/css/18-domain-hubs-and-drawers.css');
  const consoleCss = read('shell-ui/src/main/webapp/console.css');

  assert.match(indexHtml, /id="inbox-drawer-toggle"/, 'index.html must include toolbar #inbox-drawer-toggle button');
  assert.match(indexHtml, /id="inbox-drawer"/, 'index.html must include slide-over #inbox-drawer container');
  assert.match(indexHtml, /id="inbox-drawer-open-full"/, 'drawer must link to full /inbox batch triage view');

  assert.match(navJs, /syncInboxDrawerToggle/, 'drawMenu must sync global inbox drawer badge count');
  assert.match(navJs, /window\.__nervInboxDrawer\s*=/, 'shell-ui must expose window.__nervInboxDrawer controller');
  assert.match(navJs, /window\.__nerv_inbox_state\$\s*=\s*inboxState\$/, 'shell-ui must expose shared inboxState$ reactive store');
  assert.match(navJs, /screens\.get\("inbox_drawer"\)/, 'drawer must delegate rendering to unified inbox-ui inbox_drawer presenter');
  assert.doesNotMatch(navJs, /inspectEvidence\(caseId,\s*decId,\s*tok\s*=>\s*resolve\(/, 'drawer must not duplicate vanilla JS resolve handler');
  assert.ok(consoleJs.includes('syncInboxDrawerToggle'), 'assembled console.js must include inbox drawer controller');
  assert.ok(consoleJs.includes('__nerv_inbox_state$'), 'assembled console.js must include shared inboxState$');

  assert.match(surfaceJava, /enum InboxSurface\s*\{[\s\S]*PAGE[\s\S]*DRAWER/, 'InboxSurface must define PAGE and DRAWER strategies');
  assert.match(inboxJava, /Host\.register\("inbox_drawer",\s*this::renderDrawer\)/, 'Inbox must register inbox_drawer surface renderer');
  assert.match(inboxJava, /renderSurface\(.*InboxSurface\.DRAWER/, 'Inbox must share renderSurface with InboxSurface.DRAWER');
  assert.match(
    inboxJava,
    /panel\("decision\/"\s*\+\s*cardKey,\s*\(\)\s*->\s*decisionCard\.renderDecision\([^)]*surface,\s*root\(\)\)/,
    'Inbox page panel() lambda must mount into active panel root() so resolved cards are cleanly removed on refresh'
  );
  assert.match(cardJava, /InboxSurface surface,\s*HTMLElement mountParent/, 'InboxDecisionCard must accept InboxSurface and mountParent');

  assert.match(cssPart, /\.inbox-drawer\s*\{/, '18-domain-hubs-and-drawers.css must style .inbox-drawer');
  assert.match(cssPart, /\.inbox-drawer-gwt-card/, 'CSS must style unified .inbox-drawer-gwt-card inside drawer');
  assert.match(cssPart, /@media\s*\(max-width:\s*720px\)\s*\{[^}]*\.inbox-drawer/s, 'mobile layout must present drawer as bottom sheet');
  assert.ok(consoleCss.includes('.inbox-drawer'), 'assembled console.css must include .inbox-drawer styles');
});
