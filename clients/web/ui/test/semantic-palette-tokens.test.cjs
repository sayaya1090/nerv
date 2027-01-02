'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');
const webappDir = path.join(uiRoot, 'shell-ui/src/main/webapp');
const cssDir = path.join(webappDir, 'css');
const jsDir = path.join(webappDir, 'js');

function walk(dir, exts, out = []) {
  if (!fs.existsSync(dir)) return out;
  for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
    const p = path.join(dir, e.name);
    if (e.isDirectory()) {
      if (['node_modules', 'build', 'dist', '.gradle'].includes(e.name)) continue;
      walk(p, exts, out);
    } else if (exts.some(ext => e.name.endsWith(ext))) {
      out.push(p);
    }
  }
  return out;
}

test('CASE-NERV-1578: 00-tokens.css defines unified 5-role semantic status palette and elevation/scrim tokens, and 23-dashboard.css delegates --dash-* to them', () => {
  const tokensCss = fs.readFileSync(path.join(cssDir, '00-tokens.css'), 'utf8');
  const dashCss = fs.readFileSync(path.join(cssDir, '23-dashboard.css'), 'utf8');

  const tones = ['info', 'success', 'warn', 'error', 'neutral'];
  const props = ['bg', 'fg', 'label', 'border', 'accent'];

  for (const tone of tones) {
    for (const prop of props) {
      const varName = `--nerv-status-${tone}-${prop}`;
      assert.match(tokensCss, new RegExp(`${varName}:`), `00-tokens.css must define ${varName}`);
      assert.match(
        dashCss,
        new RegExp(`--dash-${tone}-${prop}:\\s*var\\(${varName}\\)`),
        `23-dashboard.css must map --dash-${tone}-${prop} to var(${varName})`
      );
    }
  }

  for (const tok of [
    '--md-sys-color-shadow',
    '--nerv-scrim-light',
    '--nerv-scrim-medium',
    '--nerv-scrim-strong',
    '--nerv-elev-1',
    '--nerv-elev-2',
    '--nerv-elev-3',
    '--nerv-elev-4',
    '--nerv-elev-drawer',
    '--md-sys-elevation-level1',
    '--md-sys-elevation-level3'
  ]) {
    assert.match(tokensCss, new RegExp(`${tok}:`), `00-tokens.css must define ${tok}`);
  }

  assert.match(tokensCss, /:root\[color-theme="dark"\]\s*\{/, '00-tokens.css must define dark theme overrides for :root[color-theme="dark"]');
  assert.match(tokensCss, /@media\s*\(prefers-color-scheme:\s*dark\)\s*\{\s*:root:not\(\[color-theme="light"\]\)\s*\{/, '00-tokens.css must define prefers-color-scheme: dark overrides');
  assert.doesNotMatch(dashCss, /#[0-9a-fA-F]{3,8}\b/, '23-dashboard.css must not hardcode raw #hex colors');
});

test('CASE-NERV-1578: zero undefined CSS variables across shell CSS, JS, and Java UI sources', () => {
  const cssFiles = walk(cssDir, ['.css']);
  const htmlFiles = walk(webappDir, ['.html']);
  const jsFiles = walk(jsDir, ['.js']);
  const javaFiles = walk(uiRoot, ['.java']);

  const definedVars = new Set();
  for (const f of [...cssFiles, ...htmlFiles, ...jsFiles, ...javaFiles]) {
    const txt = fs.readFileSync(f, 'utf8');
    for (const m of txt.matchAll(/(--[a-zA-Z0-9_-]+)\s*:/g)) definedVars.add(m[1]);
    for (const m of txt.matchAll(/setProperty\(\s*["'](--[a-zA-Z0-9_-]+)["']/g)) definedVars.add(m[1]);
  }

  const undefinedRefs = [];
  for (const f of [...cssFiles, ...jsFiles, ...javaFiles]) {
    const rel = path.relative(uiRoot, f);
    const lines = fs.readFileSync(f, 'utf8').split('\n');
    lines.forEach((line, idx) => {
      for (const m of line.matchAll(/var\(\s*(--[a-zA-Z0-9_-]+)/g)) {
        if (!definedVars.has(m[1])) {
          undefinedRefs.push(`${rel}:${idx + 1} (${m[1]})`);
        }
      }
    });
  }

  assert.deepEqual(
    undefinedRefs,
    [],
    `Undefined CSS variable references found:\n${undefinedRefs.join('\n')}`
  );
});

test('CASE-NERV-1578: zero raw #hex or raw rgba(0,0,0,...) shadow/scrim literals in non-token component CSS and inline JS/Java styles', () => {
  const cssFiles = walk(cssDir, ['.css']);
  const jsFiles = walk(jsDir, ['.js']);
  const javaFiles = walk(uiRoot, ['.java']);

  const cssHexViolations = [];
  const cssRgbaViolations = [];
  for (const f of cssFiles) {
    const base = path.basename(f);
    if (base === '00-tokens.css') continue;
    const lines = fs.readFileSync(f, 'utf8').split('\n');
    lines.forEach((line, idx) => {
      const clean = line.replace(/\/\*.*?\*\//g, '');
      const trimmed = clean.trim();
      // Allow theme-layer custom property declarations (--nerv-*, --md-sys-*) inside 15-chips-markdown-overlays.css
      if (base === '15-chips-markdown-overlays.css' && /^--[a-zA-Z0-9_-]+\s*:/.test(trimmed)) return;
      // Only inspect property values (after ':') so CSS ID selectors (#foo) are never flagged
      const colonIdx = trimmed.indexOf(':');
      if (colonIdx === -1) return;
      const valuePart = trimmed.slice(colonIdx + 1);
      if (/#[0-9a-fA-F]{3,8}\b/.test(valuePart)) {
        cssHexViolations.push(`${base}:${idx + 1}: ${trimmed}`);
      }
      if (/rgba?\s*\(\s*0\s*[,\s]\s*0\s*[,\s]\s*0\b/.test(valuePart) || /rgba?\s*\(\s*15\s*,\s*23\s*,\s*42\b/.test(valuePart)) {
        cssRgbaViolations.push(`${base}:${idx + 1}: ${trimmed}`);
      }
    });
  }

  const inlineHexViolations = [];
  for (const f of [...jsFiles, ...javaFiles]) {
    const rel = path.relative(uiRoot, f);
    const lines = fs.readFileSync(f, 'utf8').split('\n');
    lines.forEach((line, idx) => {
      const trimmed = line.trim();
      if (trimmed.startsWith('//') || trimmed.startsWith('*')) return;
      if (!/(style|cssText|setAttribute\(\s*"style")/.test(line)) return;
      if (/#[0-9a-fA-F]{3,8}\b/.test(line)) {
        inlineHexViolations.push(`${rel}:${idx + 1}: ${trimmed.slice(0, 120)}`);
      }
    });
  }

  assert.deepEqual(cssHexViolations, [], `Raw #hex in non-token CSS:\n${cssHexViolations.join('\n')}`);
  assert.deepEqual(cssRgbaViolations, [], `Raw rgba shadow/scrim in non-token CSS:\n${cssRgbaViolations.join('\n')}`);
  assert.deepEqual(inlineHexViolations, [], `Raw #hex in inline JS/Java styles:\n${inlineHexViolations.join('\n')}`);
});
