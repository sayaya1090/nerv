const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { readModuleJava } = require("./_java_module_reader.cjs");

const root = path.resolve(__dirname, '..', '..', '..', '..');
const casesJavaPath = path.join(root, 'clients/web/ui/cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java');
const hostJavaPath = path.join(root, 'clients/web/ui/nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java');
const consoleJsPath = path.join(root, 'clients/web/ui/shell-ui/src/main/webapp/console.js');

test('CASE-242: Cases.java exposes #new-case-minutes with one-click presets outside advanced details and detail extend bar', () => {
    const src = readModuleJava(path.join(root, 'clients/web/ui'), 'cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java');
    const minIdx = src.indexOf('minInput.id = "new-case-minutes";');
    const advIdx = src.indexOf('HTMLDetailsElement advPanel =');
    assert.ok(minIdx > 0 && advIdx > 0, 'both #new-case-minutes and advPanel must exist');
    assert.ok(minIdx < advIdx, '#new-case-minutes must be rendered in the primary form before collapsed advPanel');

    assert.match(src, /presetBar\.id = "new-case-minutes-presets";/);
    for (const val of ['"45"', '"120"', '"240"', '"480"']) {
        assert.ok(src.includes(val), `expected time preset ${val} in Cases.java`);
    }

    assert.match(src, /extBar\.className = "case-budget-extend-bar";/);
    assert.match(src, /Host\.extendCaseBudget\(cid, addMin\)/);
});

test('CASE-242: Host.java and console.js wire extendCaseBudget to POST /api/cases/{id}/extend-budget', () => {
    const hostSrc = fs.readFileSync(hostJavaPath, 'utf8');
    const jsSrc = fs.readFileSync(consoleJsPath, 'utf8');

    assert.match(hostSrc, /public static native void extendCaseBudget\(String caseId, int addMinutes\);/);
    assert.match(jsSrc, /function extendCaseBudget\(caseId, addMinutes\)/);
    assert.match(jsSrc, /\/extend-budget/);
});
