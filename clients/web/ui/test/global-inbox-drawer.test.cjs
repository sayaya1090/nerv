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
  const cssPart = read('shell-ui/src/main/webapp/css/15-chips-markdown-overlays.css');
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
