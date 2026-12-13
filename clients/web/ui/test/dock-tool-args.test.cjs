const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const uiRoot = path.resolve(__dirname, '..');

test('parseToolCallLine and summarizeToolArgsPreview strip pipe separator and extract key preview', () => {
  const src = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/40-ui-guide-and-modals.js'), 'utf8');
  const parseMatch = src.match(/function parseToolCallLine\(line\)\s*\{[\s\S]*?\n  \}/);
  const sumMatch = src.match(/function summarizeToolArgsPreview\(rawArgs\)\s*\{[\s\S]*?\n  \}/);
  assert.ok(parseMatch, 'parseToolCallLine must exist');
  assert.ok(sumMatch, 'summarizeToolArgsPreview must exist');

  const ctx = {};
  vm.runInNewContext(`${parseMatch[0]}\n${sumMatch[0]}\nthis.parseToolCallLine = parseToolCallLine; this.summarizeToolArgsPreview = summarizeToolArgsPreview;`, ctx);

  const piped = ctx.parseToolCallLine('[tool] read_file | {"path":"internal/app/steering.go","start":10} => ok');
  assert.equal(piped.name, 'read_file');
  assert.equal(piped.args, '{"path":"internal/app/steering.go","start":10}');
  assert.equal(piped.out, 'ok');
  assert.equal(piped.failed, false);
  assert.equal(ctx.summarizeToolArgsPreview(piped.args), 'path: internal/app/steering.go');

  const spaced = ctx.parseToolCallLine('[tool:fail] bash {"command":"go test ./..."} => FAIL');
  assert.equal(spaced.name, 'bash');
  assert.equal(spaced.args, '{"command":"go test ./..."}');
  assert.equal(spaced.out, 'FAIL');
  assert.equal(spaced.failed, true);
  assert.equal(ctx.summarizeToolArgsPreview(spaced.args), 'command: go test ./...');

  // JSON arguments containing single quotes and JS arrow (" => ") must NOT be split inside JSON.
  const arrowInJson = ctx.parseToolCallLine(`[tool] bash | {"command":"node -e 'arr.map(x => x + 1)'"} => ok`);
  assert.equal(arrowInJson.name, 'bash');
  assert.equal(arrowInJson.args, `{"command":"node -e 'arr.map(x => x + 1)'"}`);
  assert.equal(arrowInJson.out, 'ok');
  assert.equal(ctx.summarizeToolArgsPreview(arrowInJson.args), `command: node -e 'arr.map(x => x + 1)'`);

  // [cmd] lines with single quotes and " => " must preserve the full command without splitting.
  const cmdArrow = ctx.parseToolCallLine(`[cmd] node -e 'const f = x => x * 2'`);
  assert.equal(cmdArrow.name, 'node');
  assert.equal(cmdArrow.args, `-e 'const f = x => x * 2'`);
  assert.equal(cmdArrow.out, '');
});

test('console.js renders expanded dock tool calls via renderMdToolArgs', () => {
  const js = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.js'), 'utf8');
  assert.match(js, /summarizeToolArgsPreview\(tc\.args\)/);
  assert.match(js, /renderBody:\s*\(bodyEl\)\s*=>\s*\{[\s\S]*?renderMdToolArgs\(bodyEl,\s*tc\.args\)/);
});
