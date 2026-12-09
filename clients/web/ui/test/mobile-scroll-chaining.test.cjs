const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const cssPath = path.resolve(__dirname, '../shell-ui/src/main/webapp/console.css');
const css = fs.readFileSync(cssPath, 'utf8');

function extractRuleBody(source, selectorRegex) {
  const match = source.match(new RegExp(selectorRegex.source + '\\s*\\{([^}]*)\\}', 'm'));
  assert.ok(match, `expected CSS rule matching ${selectorRegex}`);
  return match[1];
}

test('inline scrollable containers allow vertical scroll chaining (not overscroll-behavior: contain)', () => {
  const inlineSelectors = [
    /^\.lane-body/m,
    /^\.doc-reader-body/m,
    /^\.inquiry-box \.inquiry-thread,\s*\n#case-steering-thread/m,
    /^#seat-console-thread\.chat-viewport/m,
  ];
  for (const sel of inlineSelectors) {
    const body = extractRuleBody(css, sel);
    assert.doesNotMatch(body, /overscroll-behavior\s*:\s*contain\b/, `${sel} must not block vertical scroll chaining`);
    assert.match(body, /overscroll-behavior\s*:\s*auto\b/, `${sel} should explicitly allow scroll chaining`);
  }
});

test('mobile viewport uncaps nested scroll traps on .lane-body and .doc-reader-body', () => {
  assert.match(
    css,
    /@media\s*\(max-width:\s*760px\)[\s\S]*?\.lane-body\s*\{[^}]*max-height:\s*none;[^}]*overflow-y:\s*visible;/,
    'mobile <=760px should uncap .lane-body vertical scroll trap'
  );
  assert.match(
    css,
    /@media\s*\(max-width:\s*760px\)[\s\S]*?\.doc-reader-body\s*\{[^}]*max-height:\s*none;[^}]*overflow-y:\s*visible;/,
    'mobile <=760px should uncap .doc-reader-body vertical scroll trap'
  );
});

test('overlay dock message drawer keeps overscroll-behavior: contain to prevent background scroll bleed', () => {
  const dockBody = extractRuleBody(css, /^\.dock-messages/m);
  assert.match(dockBody, /overscroll-behavior\s*:\s*contain\b/);
});
