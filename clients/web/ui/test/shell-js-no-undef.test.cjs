const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');
const consoleJsPath = path.join(uiRoot, 'shell-ui/src/main/webapp/console.js');

const JS_KEYWORDS = new Set([
  'await', 'break', 'case', 'catch', 'class', 'const', 'continue', 'debugger',
  'default', 'delete', 'do', 'else', 'enum', 'export', 'extends', 'false',
  'finally', 'for', 'function', 'if', 'import', 'in', 'instanceof', 'let',
  'new', 'null', 'of', 'return', 'static', 'super', 'switch', 'this', 'throw',
  'true', 'try', 'typeof', 'var', 'void', 'while', 'with', 'yield', 'async',
  'get', 'set', 'from', 'as'
]);

const ALLOWED_GLOBALS = new Set([
  'window', 'document', 'location', 'history', 'navigator', 'localStorage',
  'sessionStorage', 'console', 'fetch', 'URL', 'URLSearchParams',
  'AbortController', 'AbortSignal', 'WebSocket', 'BroadcastChannel', 'Event',
  'CustomEvent', 'MouseEvent', 'KeyboardEvent', 'FocusEvent', 'InputEvent',
  'HTMLElement', 'HTMLInputElement', 'HTMLTextAreaElement', 'HTMLSelectElement',
  'HTMLDetailsElement', 'Element', 'Node', 'NodeList', 'DOMTokenList',
  'DocumentFragment', 'CSS', 'CSSStyleSheet', 'MutationObserver', 'ResizeObserver',
  'IntersectionObserver', 'FormData', 'Blob', 'File', 'FileReader', 'Headers',
  'Request', 'Response', 'Promise', 'Map', 'Set', 'WeakMap', 'WeakSet',
  'Object', 'Array', 'String', 'Number', 'Boolean', 'Symbol', 'BigInt',
  'RegExp', 'Date', 'Math', 'JSON', 'Error', 'TypeError', 'RangeError',
  'SyntaxError', 'ReferenceError', 'DOMException', 'Intl', 'Reflect', 'Proxy',
  'Uint8Array', 'TextEncoder', 'TextDecoder', 'crypto', 'performance',
  'requestAnimationFrame', 'cancelAnimationFrame', 'setTimeout', 'clearTimeout',
  'setInterval', 'clearInterval', 'queueMicrotask', 'structuredClone', 'atob',
  'btoa', 'encodeURIComponent', 'decodeURIComponent', 'encodeURI', 'decodeURI',
  'parseInt', 'parseFloat', 'isNaN', 'isFinite', 'Infinity', 'NaN', 'undefined',
  'globalThis', 'self', 'top', 'parent', 'screen', 'innerWidth', 'innerHeight',
  'scrollX', 'scrollY', 'getComputedStyle', 'matchMedia', 'alert', 'confirm',
  'prompt', 'marked', 'rxjs', 'DOMParser', 'XMLSerializer', 'Range',
  'NodeFilter', 'getSelection', 'EventSource', 'Image', 'Audio', 'Option',
  'Function', 'arguments', 'eval', 'customElements', 'devicePixelRatio',
  'scrollTo', 'open', 'close', 'print', 'focus', 'blur', 'postMessage'
]);

function isIdentStart(ch) {
  return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch === '_' || ch === '$';
}

function isIdentPart(ch) {
  return isIdentStart(ch) || (ch >= '0' && ch <= '9');
}

const REGEX_PREV_KEYWORDS = new Set([
  'return', 'throw', 'case', 'in', 'instanceof', 'typeof', 'void', 'delete',
  'new', 'else', 'do', 'yield', 'await', 'of'
]);

function canPrecedeRegex(prev) {
  if (!prev) return true;
  if (prev.type === 'keyword' && REGEX_PREV_KEYWORDS.has(prev.value)) return true;
  if (prev.type === 'punct') {
    return ![')', ']', '}', '++', '--'].includes(prev.value);
  }
  return false;
}

/**
 * Lightweight zero-dependency JS tokenizer that strips comments, string literals,
 * regex literals, and template literal text while preserving ${...} expressions.
 */
function tokenizeJs(src) {
  const tokens = [];
  const len = src.length;
  let i = 0;
  let line = 1;
  const tplBraceStack = [];

  const prevToken = () => (tokens.length ? tokens[tokens.length - 1] : null);

  function scanTemplateChunk() {
    while (i < len) {
      const ch = src[i];
      if (ch === '\\') {
        if (src[i + 1] === '\n') line++;
        i += 2;
        continue;
      }
      if (ch === '`') {
        i++;
        tokens.push({ type: 'literal', value: '``', line });
        return;
      }
      if (ch === '$' && src[i + 1] === '{') {
        i += 2;
        tplBraceStack.push(0);
        tokens.push({ type: 'punct', value: '(', line });
        return;
      }
      if (ch === '\n') line++;
      i++;
    }
  }

  while (i < len) {
    const ch = src[i];
    if (ch === '\n') { line++; i++; continue; }
    if (ch === ' ' || ch === '\t' || ch === '\r' || ch === '\f' || ch === '\v') { i++; continue; }

    // Single-line comment
    if (ch === '/' && src[i + 1] === '/') {
      i += 2;
      while (i < len && src[i] !== '\n') i++;
      continue;
    }
    // Block comment
    if (ch === '/' && src[i + 1] === '*') {
      i += 2;
      while (i < len && !(src[i] === '*' && src[i + 1] === '/')) {
        if (src[i] === '\n') line++;
        i++;
      }
      i += 2;
      continue;
    }
    // String literal
    if (ch === '"' || ch === "'") {
      const quote = ch;
      const startLine = line;
      i++;
      while (i < len && src[i] !== quote) {
        if (src[i] === '\\') {
          if (src[i + 1] === '\n') line++;
          i += 2;
          continue;
        }
        if (src[i] === '\n') line++;
        i++;
      }
      i++;
      tokens.push({ type: 'literal', value: quote + quote, line: startLine });
      continue;
    }
    // Template literal
    if (ch === '`') {
      i++;
      scanTemplateChunk();
      continue;
    }
    // Template expression closing brace
    if (ch === '}' && tplBraceStack.length > 0 && tplBraceStack[tplBraceStack.length - 1] === 0) {
      tplBraceStack.pop();
      i++;
      tokens.push({ type: 'punct', value: ')', line });
      scanTemplateChunk();
      continue;
    }
    if (ch === '{' && tplBraceStack.length > 0) {
      tplBraceStack[tplBraceStack.length - 1]++;
    } else if (ch === '}' && tplBraceStack.length > 0) {
      tplBraceStack[tplBraceStack.length - 1]--;
    }

    // Regex literal
    if (ch === '/' && canPrecedeRegex(prevToken())) {
      const startLine = line;
      i++;
      let inClass = false;
      while (i < len) {
        const c = src[i];
        if (c === '\\') { i += 2; continue; }
        if (c === '[') { inClass = true; i++; continue; }
        if (c === ']') { inClass = false; i++; continue; }
        if (c === '/' && !inClass) { i++; break; }
        if (c === '\n') { line++; break; }
        i++;
      }
      while (i < len && isIdentPart(src[i])) i++;
      tokens.push({ type: 'literal', value: '//', line: startLine });
      continue;
    }

    // Number literal
    if ((ch >= '0' && ch <= '9') || (ch === '.' && src[i + 1] >= '0' && src[i + 1] <= '9')) {
      const start = i;
      while (i < len && (isIdentPart(src[i]) || src[i] === '.')) i++;
      tokens.push({ type: 'literal', value: src.slice(start, i), line });
      continue;
    }

    // Identifier or keyword
    if (isIdentStart(ch)) {
      const start = i;
      while (i < len && isIdentPart(src[i])) i++;
      const val = src.slice(start, i);
      tokens.push({ type: JS_KEYWORDS.has(val) ? 'keyword' : 'ident', value: val, line });
      continue;
    }

    // Multi-char punctuators
    const two = src.slice(i, i + 2);
    const three = src.slice(i, i + 3);
    if (three === '...' || three === '===' || three === '!==' || three === '>>>' || three === '??=') {
      tokens.push({ type: 'punct', value: three, line });
      i += 3;
      continue;
    }
    if (['=>', '?.', '++', '--', '&&', '||', '??', '==', '!=', '<=', '>=', '+=', '-=', '*=', '/=', '%=', '**'].includes(two)) {
      tokens.push({ type: 'punct', value: two, line });
      i += 2;
      continue;
    }

    tokens.push({ type: 'punct', value: ch, line });
    i++;
  }
  return tokens;
}

function collectPatternBindings(tokens, idx, endIdx, declared) {
  let i = idx;
  let depth = 0;
  while (i < endIdx) {
    const t = tokens[i];
    if (t.type === 'punct' && (t.value === '{' || t.value === '[')) {
      depth++;
      i++;
      continue;
    }
    if (t.type === 'punct' && (t.value === '}' || t.value === ']')) {
      depth--;
      i++;
      continue;
    }
    if (t.type === 'punct' && t.value === '=') {
      // Skip default value expression until comma or closing bracket at current depth
      let exprDepth = 0;
      i++;
      while (i < endIdx) {
        const cur = tokens[i];
        if (cur.type === 'punct' && (cur.value === '(' || cur.value === '[' || cur.value === '{')) exprDepth++;
        else if (cur.type === 'punct' && (cur.value === ')' || cur.value === ']' || cur.value === '}')) {
          if (exprDepth === 0) break;
          exprDepth--;
        } else if (exprDepth === 0 && cur.type === 'punct' && (cur.value === ',' || cur.value === ';')) {
          break;
        }
        i++;
      }
      continue;
    }
    if (t.type === 'ident') {
      const next = tokens[i + 1];
      // In destructuring `{ prop: localName }`, `prop` is a property key, not a binding
      if (next && next.type === 'punct' && next.value === ':') {
        i += 2;
        continue;
      }
      declared.add(t.value);
    }
    i++;
  }
}

function findMatching(tokens, openIdx, openChar, closeChar) {
  let depth = 0;
  for (let i = openIdx; i < tokens.length; i++) {
    const t = tokens[i];
    if (t.type === 'punct' && t.value === openChar) depth++;
    else if (t.type === 'punct' && t.value === closeChar) {
      depth--;
      if (depth === 0) return i;
    }
  }
  return tokens.length - 1;
}

/**
 * Finds free function calls (`foo(...)`) and free member-access bases (`foo.bar`)
 * that are not declared anywhere in the script and not in ALLOWED_GLOBALS.
 */
function findUndeclaredSymbols(src) {
  const tokens = tokenizeJs(src);
  const declared = new Set();

  // Pass 1: collect all declared identifiers (functions, classes, var/let/const, params, catch)
  for (let i = 0; i < tokens.length; i++) {
    const t = tokens[i];

    // function foo(a, b) / class Foo
    if (t.type === 'keyword' && (t.value === 'function' || t.value === 'class')) {
      let j = i + 1;
      if (tokens[j]?.type === 'punct' && tokens[j].value === '*') j++;
      if (tokens[j]?.type === 'ident') {
        declared.add(tokens[j].value);
        j++;
      }
      if (t.value === 'function' && tokens[j]?.type === 'punct' && tokens[j].value === '(') {
        const closeParen = findMatching(tokens, j, '(', ')');
        collectPatternBindings(tokens, j + 1, closeParen, declared);
      }
      continue;
    }

    // catch (err)
    if (t.type === 'keyword' && t.value === 'catch' && tokens[i + 1]?.type === 'punct' && tokens[i + 1].value === '(') {
      const closeParen = findMatching(tokens, i + 1, '(', ')');
      collectPatternBindings(tokens, i + 2, closeParen, declared);
      continue;
    }

    // Arrow function single param: `x =>`
    if (t.type === 'ident' && tokens[i + 1]?.type === 'punct' && tokens[i + 1].value === '=>') {
      declared.add(t.value);
      continue;
    }

    // Arrow function parenthesized params: `(a, b = 1, {c}) =>`
    if (t.type === 'punct' && t.value === '(') {
      const closeParen = findMatching(tokens, i, '(', ')');
      if (tokens[closeParen + 1]?.type === 'punct' && tokens[closeParen + 1].value === '=>') {
        collectPatternBindings(tokens, i + 1, closeParen, declared);
      }
      continue;
    }

    // Object/class method shorthand: `foo(a, b) {`
    if (t.type === 'ident' && tokens[i + 1]?.type === 'punct' && tokens[i + 1].value === '(') {
      const prev = tokens[i - 1];
      const closeParen = findMatching(tokens, i + 1, '(', ')');
      if (tokens[closeParen + 1]?.type === 'punct' && tokens[closeParen + 1].value === '{'
          && (!prev || (prev.type === 'punct' && ['{', ',', ';', '}'].includes(prev.value)) || (prev.type === 'keyword' && ['async', 'static', 'get', 'set'].includes(prev.value)))) {
        collectPatternBindings(tokens, i + 2, closeParen, declared);
      }
      continue;
    }

    // var / let / const declarations (including comma lists and destructuring)
    if (t.type === 'keyword' && (t.value === 'var' || t.value === 'let' || t.value === 'const')) {
      let j = i + 1;
      while (j < tokens.length) {
        const cur = tokens[j];
        if (!cur) break;
        if (cur.type === 'ident') {
          declared.add(cur.value);
          j++;
        } else if (cur.type === 'punct' && (cur.value === '{' || cur.value === '[')) {
          const close = findMatching(tokens, j, cur.value, cur.value === '{' ? '}' : ']');
          collectPatternBindings(tokens, j + 1, close, declared);
          j = close + 1;
        } else {
          break;
        }
        // Skip initializer `= ...`
        if (tokens[j]?.type === 'punct' && tokens[j].value === '=') {
          j++;
          let d = 0;
          while (j < tokens.length) {
            const c = tokens[j];
            if (c.type === 'punct' && (c.value === '(' || c.value === '[' || c.value === '{')) d++;
            else if (c.type === 'punct' && (c.value === ')' || c.value === ']' || c.value === '}')) {
              if (d === 0) break;
              d--;
            } else if (d === 0 && c.type === 'punct' && (c.value === ',' || c.value === ';')) {
              break;
            } else if (d === 0 && c.type === 'keyword' && (c.value === 'in' || c.value === 'of')) {
              break;
            }
            j++;
          }
        }
        if (tokens[j]?.type === 'punct' && tokens[j].value === ',') {
          j++;
          continue;
        }
        break;
      }
    }
  }

  // Pass 1b: collect identifiers explicitly guarded via `typeof Foo !== "undefined"` or `typeof Foo === "function"`
  const typeofGuarded = new Set();
  for (let i = 0; i < tokens.length - 1; i++) {
    if (tokens[i].type === 'keyword' && tokens[i].value === 'typeof' && tokens[i + 1].type === 'ident') {
      typeofGuarded.add(tokens[i + 1].value);
    }
  }

  // Pass 2: check free function calls `ident(...)` and free member bases `ident.prop` / `ident?.prop`
  const undeclared = [];
  for (let i = 0; i < tokens.length; i++) {
    const t = tokens[i];
    if (t.type !== 'ident') continue;
    const prev = tokens[i - 1];
    const next = tokens[i + 1];
    if (!next || next.type !== 'punct') continue;

    const isCall = next.value === '(';
    const isMemberBase = next.value === '.' || next.value === '?.';
    if (!isCall && !isMemberBase) continue;

    // Skip property access (`obj.foo()` or `obj?.foo.bar`)
    if (prev && prev.type === 'punct' && (prev.value === '.' || prev.value === '?.')) continue;
    // Skip `function foo()`, `class Foo`, `typeof x.y`
    if (prev && prev.type === 'keyword' && (prev.value === 'function' || prev.value === 'class' || prev.value === 'typeof')) continue;
    // Skip object/class method definition `foo(a) {`
    if (isCall) {
      const closeParen = findMatching(tokens, i + 1, '(', ')');
      if (tokens[closeParen + 1]?.type === 'punct' && tokens[closeParen + 1].value === '{') continue;
    }

    if (!declared.has(t.value) && !ALLOWED_GLOBALS.has(t.value) && !typeofGuarded.has(t.value)) {
      undeclared.push({ name: t.value, line: t.line, kind: isCall ? 'call' : 'member' });
    }
  }

  return undeclared;
}

test('CASE-NERV-701: static no-undef checker detects removed helper calls and undefined member bases (CASE-318 / #708 regression guard)', () => {
  const sample = `
    (() => {
      const modules = new Map();
      function openConfirm() {
        stopConfirmProgress();
      }
      function mountDrawer() {
        const fn = screens.get("inbox_drawer");
        return fn;
      }
      openConfirm();
      mountDrawer();
    })();
  `;
  const issues = findUndeclaredSymbols(sample);
  const names = issues.map(x => x.name);
  assert.ok(names.includes('stopConfirmProgress'), 'must catch undeclared call stopConfirmProgress()');
  assert.ok(names.includes('screens'), 'must catch undeclared member base screens.get(...)');
  assert.ok(!names.includes('modules'), 'must not flag declared local const modules');
});

test('CASE-NERV-701: assembled shell-ui console.js has zero undeclared function calls or member bases', () => {
  const src = fs.readFileSync(consoleJsPath, 'utf8');
  const issues = findUndeclaredSymbols(src);
  assert.deepEqual(
    issues,
    [],
    'console.js contains undeclared symbols (possible ReferenceError at runtime): ' + JSON.stringify(issues.slice(0, 20), null, 2)
  );
});
