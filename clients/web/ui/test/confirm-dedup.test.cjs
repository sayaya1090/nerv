const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const consoleJsPath = path.resolve(__dirname, '../shell-ui/src/main/webapp/console.js');
const consoleSrc = fs.readFileSync(consoleJsPath, 'utf8');

function extractHelpers() {
  const m = consoleSrc.match(/function formatNamedId\(name, id\)[\s\S]*?function formatConfirmBody\(headerId, actionPrefix, label\)[\s\S]*?\n  \}/);
  assert.ok(m, 'expected formatNamedId and formatConfirmBody helpers in console.js');
  const ctx = {};
  vm.runInNewContext(`${m[0]}; this.formatNamedId = formatNamedId; this.formatConfirmBody = formatConfirmBody;`, ctx);
  return ctx;
}

test('formatNamedId avoids duplicating identical name and id', () => {
  const { formatNamedId } = extractHelpers();
  assert.equal(formatNamedId('nerv-prod', 'nerv-prod'), 'nerv-prod');
  assert.equal(formatNamedId('AGY', 'agy'), 'AGY');
  assert.equal(formatNamedId('운영 스테이지', 'nerv-prod'), '운영 스테이지 (nerv-prod)');
  assert.equal(formatNamedId('운영 스테이지 (nerv-prod)', 'nerv-prod'), '운영 스테이지 (nerv-prod)');
  assert.equal(formatNamedId('', 'agy'), 'agy');
  assert.equal(formatNamedId('agy', ''), 'agy');
});

test('formatConfirmBody avoids duplicating releaseId when label already contains it', () => {
  const { formatConfirmBody } = extractHelpers();
  assert.equal(
    formatConfirmBody('REL-2026.12.10-v0.10.4', '배포를 실행합니다: ', 'REL-2026.12.10-v0.10.4 [nerv-prod]'),
    '배포를 실행합니다: REL-2026.12.10-v0.10.4 [nerv-prod]'
  );
  assert.equal(
    formatConfirmBody('REL-2026.12.10-v0.10.4', '배포를 실행합니다: ', '[nerv-prod]'),
    'REL-2026.12.10-v0.10.4\n배포를 실행합니다: [nerv-prod]'
  );
  assert.equal(
    formatConfirmBody('REL-2026.12.10-v0.10.4', '배포를 실행합니다: ', ''),
    '배포를 실행합니다: REL-2026.12.10-v0.10.4'
  );
});

test('console.js openConfirm callers and dock header use deduplicated helpers', () => {
  assert.match(consoleSrc, /formatConfirmBody\(releaseId,\s*t\("shell\.confirm\.deploy"/);
  assert.match(consoleSrc, /formatConfirmBody\(releaseId,\s*t\("shell\.confirm\.rollback"/);
  assert.match(consoleSrc, /formatNamedId\(label,\s*pid\)/);
  assert.match(consoleSrc, /formatNamedId\(project\.name,\s*pid\)/);
  assert.match(consoleSrc, /formatNamedId\(selected\.name,\s*selected\.seat_id\)/);
});
