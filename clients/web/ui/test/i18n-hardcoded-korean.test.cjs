const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');
const KO_RE = /[가-힣]/;

function walk(dir, out = []) {
  for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
    if (['build', 'node_modules', 'demo', 'test', 'vendor'].includes(ent.name)) continue;
    const p = path.join(dir, ent.name);
    if (ent.isDirectory()) walk(p, out);
    else out.push(p);
  }
  return out;
}

function stripCommentsAndI18nCalls(src, ext) {
  let s = src.replace(/\/\*[\s\S]*?\*\//g, m => m.replace(/[^\n]/g, ' '));
  s = s.replace(/<!--[\s\S]*?-->/g, m => m.replace(/[^\n]/g, ' '));
  if (ext !== '.html') {
    s = s.replace(/(^|[^:\\])\/\/[^\n]*/g, (m, p1) => p1 + ' '.repeat(m.length - p1.length));
  }
  // Labels.t("key", "fallback", ...args)
  s = s.replace(
    /Labels\.t\(\s*"[^"]+"\s*,\s*(?:"(?:[^"\\]|\\.)*"(?:\s*\+\s*"(?:[^"\\]|\\.)*")*)(?:\s*,[\s\S]*?)?\)/g,
    m => m.replace(/[^\n]/g, ' '),
  );
  // JS t("key", "fallback", {vars})
  s = s.replace(
    /\bt\(\s*"[^"]+"\s*,\s*"(?:[^"\\]|\\.)*"\s*(?:,\s*\{[\s\S]*?\})?\s*\)/g,
    m => m.replace(/[^\n]/g, ' '),
  );
  s = s.replace(
    /\bt\(\s*'[^']+'\s*,\s*'(?:[^'\\]|\\.)*'\s*(?:,\s*\{[\s\S]*?\})?\s*\)/g,
    m => m.replace(/[^\n]/g, ' '),
  );
  // JS openConfirm(titleKey, titleFallback, applyKey, applyFallback, ...)
  s = s.replace(
    /\bopenConfirm\(\s*"[^"]+"\s*,\s*"(?:[^"\\]|\\.)*"\s*,\s*"[^"]+"\s*,\s*"(?:[^"\\]|\\.)*"/g,
    m => m.replace(/[^\n]/g, ' '),
  );
  return s;
}

// Explicitly allowed non-UI-display Korean literals (language self-names, keyword matchers, protocol markers).
const ALLOWLIST_PATTERNS = [
  /appendOption\(langSelect,\s*"ko",\s*"한국어"/,
  /l\.contains\("보안"\)|l\.contains\("테스트"\)|l\.contains\("마이그레이션"\)|l\.contains\("성능"\)|l\.contains\("인프라"\)/,
  /!"현재 에이전트 호출에 답변"\.equals\(outcome\)/,
  /!"기본 세션"\.equals\(t\)/,
  /const marker = "\\n\\n\[사용자 요청\]\\n";/,
  /header\.match\(\/(가리키는 항목|현재 화면):/,
];

test('CASE-NERV-553: all UI language.ko.json and language.en.json bundles have symmetric keys and English values contain no Korean', () => {
  const files = walk(uiRoot).filter(f => path.basename(f) === 'language.ko.json');
  assert.ok(files.length >= 6, 'expected at least 6 UI i18n bundles');
  for (const koPath of files) {
    const enPath = path.join(path.dirname(koPath), 'language.en.json');
    assert.ok(fs.existsSync(enPath), `missing language.en.json next to ${path.relative(uiRoot, koPath)}`);
    const ko = JSON.parse(fs.readFileSync(koPath, 'utf8'));
    const en = JSON.parse(fs.readFileSync(enPath, 'utf8'));
    const missingInEn = Object.keys(ko).filter(k => !(k in en));
    const missingInKo = Object.keys(en).filter(k => !(k in ko));
    const koreanInEn = Object.entries(en)
      .filter(([, v]) => typeof v === 'string' && KO_RE.test(v))
      .map(([k]) => k);
    assert.deepEqual(missingInEn, [], `${path.relative(uiRoot, enPath)} missing keys`);
    assert.deepEqual(missingInKo, [], `${path.relative(uiRoot, koPath)} missing keys`);
    assert.deepEqual(koreanInEn, [], `${path.relative(uiRoot, enPath)} contains untranslated Korean`);
  }
});

test('CASE-NERV-553: UI Java and JS sources contain no unwrapped hardcoded Korean strings', () => {
  const sources = walk(uiRoot).filter(
    f => (f.endsWith('.java') || f.endsWith('.js')) && path.basename(f) !== 'console.js',
  );
  const violations = [];
  for (const file of sources) {
    const orig = fs.readFileSync(file, 'utf8');
    const cleaned = stripCommentsAndI18nCalls(orig, path.extname(file));
    const clLines = cleaned.split('\n');
    const origLines = orig.split('\n');
    for (let i = 0; i < clLines.length; i++) {
      if (!KO_RE.test(clLines[i])) continue;
      const trimmed = origLines[i].trim();
      if (ALLOWLIST_PATTERNS.some(re => re.test(trimmed))) continue;
      violations.push(`${path.relative(uiRoot, file)}:${i + 1}: ${trimmed}`);
    }
  }
  assert.deepEqual(violations, [], `found hardcoded Korean outside i18n wrappers:\n${violations.join('\n')}`);
});

test('CASE-NERV-553: index.html dock/toolbar static labels wire data-i18n attributes and applyStaticLabels supports data-i18n-title', () => {
  const html = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/index.html'), 'utf8');
  const apiJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/00-core-api-cache.js'), 'utf8');

  assert.match(apiJs, /\["title",\s*"i18nTitle"\]/, 'applyStaticLabels must support data-i18n-title');
  for (const attr of [
    'data-i18n-aria-label="dock.aria"',
    'data-i18n-title="dock.resizeTitle"',
    'data-i18n="dock.title"',
    'data-i18n-title="dock.dockRightTitle"',
    'data-i18n-title="dock.clear"',
    'data-i18n-title="dock.collapseTitle"',
    'data-i18n-aria-label="dock.selectSeat"',
    'data-i18n="dock.currentScreen"',
    'data-i18n-placeholder="dock.inputPlaceholder"',
    'data-i18n-title="dock.stopTitle"',
    'data-i18n-title="dock.send"',
    'data-i18n-title="shell.help.aria"',
  ]) {
    assert.ok(html.includes(attr), `index.html must include ${attr}`);
  }
});
