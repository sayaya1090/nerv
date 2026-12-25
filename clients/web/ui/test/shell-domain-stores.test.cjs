'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const uiRoot = path.resolve(__dirname, '..');
const read = rel => fs.readFileSync(path.join(uiRoot, rel), 'utf8');

test('CASE-NERV-823: 01-domain-stores.js defines frozen NavStore, DockStore, DrawerStore, WorkspaceStore with working state APIs', () => {
  const src = read('shell-ui/src/main/webapp/js/01-domain-stores.js');
  const ctx = vm.createContext({});
  vm.runInContext(`${src}\n__out = { WorkspaceStore, NavStore, DrawerStore, DockStore, ShellStores };`, ctx);
  const { WorkspaceStore, NavStore, DrawerStore, DockStore, ShellStores } = ctx.__out;

  assert.equal(Object.isFrozen(ShellStores), true, 'ShellStores must be frozen');
  assert.equal(Object.isFrozen(WorkspaceStore), true, 'WorkspaceStore must be frozen');
  assert.equal(Object.isFrozen(NavStore), true, 'NavStore must be frozen');
  assert.equal(Object.isFrozen(DrawerStore), true, 'DrawerStore must be frozen');
  assert.equal(Object.isFrozen(DockStore), true, 'DockStore must be frozen');

  // WorkspaceStore transitions
  WorkspaceStore.setZone('secure');
  WorkspaceStore.setWorkspace('nerv', 'admin', 'NERV', true);
  WorkspaceStore.setCapabilities({ manager: true, canOperate: true, canSwitchZone: true });
  const wsSnap = WorkspaceStore.snapshot();
  assert.equal(wsSnap.workspaceID, 'nerv');
  assert.equal(wsSnap.workspaceRole, 'admin');
  assert.equal(wsSnap.zone, 'secure');
  assert.equal(wsSnap.nodeAdmin, true);
  WorkspaceStore.reset();
  assert.equal(WorkspaceStore.snapshot().workspaceID, '');

  // NavStore transitions
  NavStore.setMenus([{ id: 'cases', path: '/cases' }]);
  NavStore.setRoute({ menuId: 'cases', menuIdx: 1, detail: 'CASE-1', mainPath: '/cases' });
  NavStore.setInFlight(true);
  const navSnap = NavStore.snapshot();
  assert.equal(navSnap.menus.length, 1);
  assert.equal(navSnap.lastMenuId, 'cases');
  assert.equal(navSnap.navInFlight, true);
  NavStore.reset();
  assert.equal(NavStore.snapshot().menus.length, 0);

  // DrawerStore transitions
  DrawerStore.setInboxOpen(true);
  DrawerStore.setMobileContextOpen(true);
  assert.equal(DrawerStore.isInboxOpen(), true);
  assert.equal(DrawerStore.isMobileContextOpen(), true);
  DrawerStore.reset();
  assert.equal(DrawerStore.isInboxOpen(), false);
  assert.equal(DrawerStore.isMobileContextOpen(), false);

  // DockStore transitions
  DockStore.setOpen(true);
  DockStore.setSeat('operator');
  DockStore.setDestination('workspace');
  const dockSnap = DockStore.snapshot();
  assert.equal(dockSnap.open, true);
  assert.equal(dockSnap.seatId, 'operator');
  assert.equal(dockSnap.destination, 'workspace');
  DockStore.reset();
  assert.equal(DockStore.isOpen(), false);
});

test('CASE-NERV-823: 06-mobile-context-and-workspace.js splits workspace switcher & mobile context out of 05-core-routing-nav.js and exposes NervConsole.stores', () => {
  const navSrc = read('shell-ui/src/main/webapp/js/05-core-routing-nav.js');
  const mobileWsSrc = read('shell-ui/src/main/webapp/js/06-mobile-context-and-workspace.js');
  const bootSrc = read('shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js');
  const assembled = read('shell-ui/src/main/webapp/console.js');

  assert.doesNotMatch(navSrc, /function syncMobileContextChip\(/, 'syncMobileContextChip must be extracted from 05-core-routing-nav.js');
  assert.doesNotMatch(navSrc, /function applyMenu\(/, 'applyMenu must be extracted from 05-core-routing-nav.js');
  assert.match(mobileWsSrc, /function syncMobileContextChip\(/);
  assert.match(mobileWsSrc, /function applyMenu\(/);
  assert.match(mobileWsSrc, /WorkspaceStore\.setWorkspace\(/);
  assert.match(mobileWsSrc, /DrawerStore\.setMobileContextOpen\(/);
  assert.match(bootSrc, /stores:\s*ShellStores/);
  assert.ok(assembled.includes('const ShellStores = Object.freeze('), 'assembled console.js must include ShellStores');
});
