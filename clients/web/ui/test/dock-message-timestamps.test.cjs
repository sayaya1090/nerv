'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-566: formatDockMessageTime formats same-day HH:mm, prior-day MM-DD HH:mm, and full title timestamp', () => {
  const modelJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/47-agent-dock-model.js'), 'utf8');
  const bootJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/48-agent-dock-render.js'), 'utf8');
  const startIdx = bootJs.indexOf('function formatDockMessageTime(');
  const endIdx = bootJs.indexOf('function buildDockMessageNode(');
  assert.ok(startIdx > 0 && endIdx > startIdx, 'must locate formatDockMessageTime helper');
  const formatDockMessageTime = new Function(modelJs + '\n' + bootJs.slice(startIdx, endIdx) + '\nreturn formatDockMessageTime;')();

  const refNow = new Date(2026, 11, 24, 11, 30, 0);
  const sameDay = new Date(2026, 11, 24, 9, 5, 12);
  const prevDay = new Date(2026, 11, 23, 18, 40, 7);

  const r1 = formatDockMessageTime(sameDay.toISOString(), refNow);
  assert.equal(r1.label, '09:05');
  assert.equal(r1.title, '2026-12-24 09:05:12');
  assert.equal(r1.iso, sameDay.toISOString());

  const r2 = formatDockMessageTime(prevDay.toISOString(), refNow);
  assert.equal(r2.label, '12-23 18:40');
  assert.equal(r2.title, '2026-12-23 18:40:07');

  const rEmpty = formatDockMessageTime('', refNow);
  assert.equal(rEmpty.label, '');
  const rBad = formatDockMessageTime('not-a-date', refNow);
  assert.equal(rBad.label, '');
});

test('CASE-NERV-566: dock messages render .dock-msg-row with <time class="dock-msg-time"> beside user and assistant bubbles', () => {
  const coreJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/30-agent-dock-core.js'), 'utf8');
  const bootJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/48-agent-dock-render.js'), 'utf8');
  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/40-agent-dock.css'), 'utf8');
  const consoleJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.js'), 'utf8');
  const consoleCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');

  assert.match(coreJs, /createdAt:\s*inq\.created_at/, 'history hydration must preserve user createdAt');
  assert.match(coreJs, /createdAt:\s*inq\.completed_at/, 'history hydration must preserve assistant completed_at/created_at');
  assert.match(bootJs, /row\.className\s*=\s*`dock-msg-row \$\{msg\.role\}`/, 'buildDockMessageNode must wrap bubble in .dock-msg-row');
  assert.match(bootJs, /timeEl\.className\s*=\s*"dock-msg-time"/, 'buildDockMessageNode must render <time class="dock-msg-time">');
  assert.match(bootJs, /if \(msg\.role === "user"\) \{\s*if \(timeEl\) row\.append\(timeEl\);\s*row\.append\(item\);/s, 'user timestamp must sit to the left of user bubble');
  assert.match(bootJs, /else \{\s*row\.append\(item\);\s*if \(timeEl\) row\.append\(timeEl\);/s, 'assistant timestamp must sit to the right of assistant bubble');

  assert.match(css, /\.dock-msg-time\s*\{[^}]*flex:\s*0 0 auto;[^}]*white-space:\s*nowrap;/s, '.dock-msg-time must stay non-wrapping and fixed width');
  assert.ok(consoleJs.includes('formatDockMessageTime'), 'assembled console.js must include formatDockMessageTime');
  assert.ok(consoleCss.includes('.dock-msg-time'), 'assembled console.css must include .dock-msg-time');
});
