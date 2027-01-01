'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const UI_ROOT = path.resolve(__dirname, '..');
const REPO_ROOT = path.resolve(UI_ROOT, '../../..');

function loadHostRenderer() {
  const src = fs.readFileSync(path.join(UI_ROOT, 'shell-ui/src/main/webapp/js/01e-host-plugin-renderer.js'), 'utf8');
  const sandbox = { window: {}, document: { documentElement: { getAttribute: () => 'dark' } } };
  vm.runInNewContext(src, sandbox);
  return sandbox.window.NervHostPluginRenderer;
}

test('NervHostPluginRenderer validates schema, version, and block types strictly', () => {
  const r = loadHostRenderer();
  assert.equal(r.SCHEMA, 'nerv.host-ui.v1');
  assert.equal(r.SCHEMA_VERSION, 1);

  assert.equal(r.validatePayload({ schema: 'nerv.host-ui.v1', version: 1, blocks: [{ type: 'table' }, { type: 'chart' }, { type: 'form' }] }).ok, true);
  assert.equal(r.validatePayload({ schema: 'nerv.host-ui.v2', version: 2, blocks: [] }).code, 'unsupported_host_ui_schema');
  assert.equal(r.validatePayload({ schema: 'nerv.host-ui.v1', version: 1, blocks: [{ type: 'raw_html' }] }).code, 'unsupported_host_ui_block');
  assert.equal(r.validatePayload(null).code, 'invalid_host_ui_payload');
});

test('NervHostPluginRenderer validates form inputs (required, number bounds, select options, pattern, max_length)', () => {
  const r = loadHostRenderer();
  assert.equal(r.validateFormField({ name: 'a', label: 'A', type: 'text', required: true }, '   ', 'ko').ok, false);
  assert.equal(r.validateFormField({ name: 'n', label: 'N', type: 'number', min: 10, max: 100 }, '5', 'en').ok, false);
  assert.equal(r.validateFormField({ name: 'n', label: 'N', type: 'number', min: 10, max: 100 }, '50', 'en').value, 50);
  assert.equal(r.validateFormField({ name: 's', label: 'S', type: 'select', options: [{ value: 'a' }, { value: 'b' }] }, 'c', 'en').ok, false);
  assert.equal(r.validateFormField({ name: 't', label: 'T', type: 'text', max_length: 3 }, 'abcd', 'ko').ok, false);
});

test('sdk/plugin/ui.js applies design_system tokens and notifies theme changes', () => {
  const src = fs.readFileSync(path.join(REPO_ROOT, 'sdk/plugin/ui.js'), 'utf8');
  const props = {};
  const attrs = {};
  const root = {
    lang: '',
    attrs,
    setAttribute(k, v) { attrs[k] = v; },
    replaceChildren() {},
    ownerDocument: {
      documentElement: {
        setAttribute(k, v) { attrs['html:' + k] = v; },
        style: { setProperty(k, v) { props[k] = v; } }
      },
      createElement() { return { append() {}, replaceChildren() {}, setAttribute() {} }; }
    }
  };
  let portHandler = null;
  const fakePort = {
    set onmessage(fn) { portHandler = fn; },
    get onmessage() { return portHandler; },
    postMessage() {},
    close() {}
  };
  let msgHandler = null;
  const win = {
    parent: {},
    addEventListener(type, fn) { if (type === 'message') msgHandler = fn; },
    removeEventListener() {}
  };
  const ctx = { console, setTimeout, clearTimeout };
  vm.runInNewContext(src, ctx);

  let observedTheme = '';
  let receivedMode = '';
  ctx.connectPlugin(win, root, { id: 'ext-ds', version: '1.0.0', command: false }, { ko: {}, en: {} }, (view, api) => {
    receivedMode = api.uiMode;
    observedTheme = api.theme;
    api.onThemeChange(({ theme }) => { observedTheme = theme; });
  });

  msgHandler({
    source: win.parent,
    ports: [fakePort],
    data: {
      type: 'nerv:init',
      featureId: 'ext-ds',
      workspaceId: 'ws-a',
      revision: 'rev-1',
      lang: 'ko',
      uiMode: 'design_system',
      theme: 'dark',
      designTokens: { '--accent': '#ff6b00', '--bad;inject': 'evil', '--surface': '#111111' }
    }
  });

  assert.equal(receivedMode, 'design_system');
  assert.equal(observedTheme, 'dark');
  assert.equal(props['--accent'], '#ff6b00');
  assert.equal(props['--surface'], '#111111');
  assert.equal(props['--bad;inject'], undefined);
  assert.equal(attrs['html:color-theme'], 'dark');

  portHandler({ data: { type: 'nerv:theme', theme: 'light', designTokens: { '--surface': '#ffffff' } } });
  assert.equal(observedTheme, 'light');
  assert.equal(props['--surface'], '#ffffff');
  assert.equal(attrs['html:color-theme'], 'light');
});

test('examples and package.json registration exist for #1552 UI modes', () => {
  const hostManifest = JSON.parse(fs.readFileSync(path.join(REPO_ROOT, 'examples/ext-host-ui/manifest.json'), 'utf8'));
  const dsManifest = JSON.parse(fs.readFileSync(path.join(REPO_ROOT, 'examples/ext-design-system/manifest.json'), 'utf8'));
  assert.equal(hostManifest.ui_mode, 'host_data');
  assert.ok(hostManifest.extensions.includes('ui.host_data'));
  assert.equal(dsManifest.ui_mode, 'design_system');
  assert.ok(dsManifest.extensions.includes('ui.design_system'));
  assert.ok(dsManifest.extensions.includes('ui.iframe'));

  const pkg = JSON.parse(fs.readFileSync(path.join(__dirname, 'package.json'), 'utf8'));
  assert.equal((pkg.scripts.test.match(/plugin-ui-modes-browser\.cjs/g) || []).length, 1);
  assert.equal((pkg.scripts['test:e2e'].match(/plugin-ui-modes-browser\.cjs/g) || []).length, 1);
});
