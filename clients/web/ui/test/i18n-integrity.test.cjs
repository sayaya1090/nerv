const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

function loadMergedLocales() {
  const ko = {};
  const en = {};
  const perModule = [];
  for (const mod of fs.readdirSync(uiRoot)) {
    const pKo = path.join(uiRoot, mod, 'src/main/i18n/language.ko.json');
    const pEn = path.join(uiRoot, mod, 'src/main/i18n/language.en.json');
    if (!fs.existsSync(pKo) && !fs.existsSync(pEn)) continue;
    assert.ok(fs.existsSync(pKo) && fs.existsSync(pEn), `${mod}: both locale files are required`);
    const mKo = JSON.parse(fs.readFileSync(pKo, 'utf8'));
    const mEn = JSON.parse(fs.readFileSync(pEn, 'utf8'));
    perModule.push({ mod, mKo, mEn });
    Object.assign(ko, mKo);
    Object.assign(en, mEn);
  }
  return { ko, en, perModule };
}

const { ko, en, perModule } = loadMergedLocales();

function walkJavaFiles(dir, out = []) {
  for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
    const p = path.join(dir, ent.name);
    if (ent.isDirectory()) walkJavaFiles(p, out);
    else if (p.endsWith('.java') && p.includes(`${path.sep}src${path.sep}main${path.sep}java${path.sep}`)) {
      out.push(p);
    }
  }
  return out;
}

test('language.ko.json and language.en.json maintain 100% key parity across all UI modules', () => {
  const discovered = new Set(perModule.map(({ mod }) => mod));
  for (const mod of ['agents-ui', 'cases-ui', 'cost-ui', 'hub-ui', 'inbox-ui', 'releases-ui', 'seats-ui', 'settings-ui', 'shell-ui', 'ui-components']) {
    assert.ok(discovered.has(mod), `missing locale bundles for ${mod}`);
  }
  for (const { mod, mKo, mEn } of perModule) {
    const koKeys = Object.keys(mKo).sort();
    const enKeys = Object.keys(mEn).sort();
    const missingEn = koKeys.filter((k) => !Object.hasOwn(mEn, k));
    const missingKo = enKeys.filter((k) => !Object.hasOwn(mKo, k));
    assert.deepEqual(missingEn, [], `${mod}: keys present in ko but missing in en`);
    assert.deepEqual(missingKo, [], `${mod}: keys present in en but missing in ko`);
  }
});

test('all Labels.t() and t() keys used in Java/JS exist in both language.ko.json and language.en.json', () => {
  const files = [
    ...walkJavaFiles(uiRoot),
    path.join(uiRoot, 'shell-ui/src/main/webapp/console.js'),
  ];
  const missing = [];
  for (const f of files) {
    const lines = fs.readFileSync(f, 'utf8').split('\n');
    for (const line of lines) {
      if (/^\s*(\/\/|\*|\/\*)/.test(line)) continue;
      const re = /(?:Labels\.t|\bt)\(\s*"([a-zA-Z0-9_.-]+)"\s*,\s*"([^"]*)"/g;
      let m;
      while ((m = re.exec(line)) !== null) {
        const key = m[1];
        if (!(key in ko) || !(key in en)) {
          missing.push(`${key} (${path.relative(uiRoot, f)})`);
        }
      }
    }
  }
  assert.deepEqual(missing, [], `i18n keys missing from language.ko/en.json: ${missing.slice(0, 20).join(', ')}`);
});

test('Korean i18n labels prefer natural English terms over awkward transliterations', () => {
  const forbidden = /(머지|카나리아|카나리|롤백|스모크|디스패치|프레이트|브랜치 푸시)/;
  const offenders = [];
  for (const [k, v] of Object.entries(ko)) {
    if (typeof v === 'string' && forbidden.test(v)) {
      offenders.push(`${k}=${v}`);
    }
  }
  assert.deepEqual(offenders, [], `found awkward transliterations in language.ko.json: ${offenders.join('; ')}`);
});

function scanHardcodedKorean(filePath) {
  const rel = path.relative(uiRoot, filePath).replace(/\\/g, '/');
  const isJs = rel.endsWith('.js');
  const lines = fs.readFileSync(filePath, 'utf8').split('\n');
  const hits = [];
  let inBlockComment = false;
  for (let i = 0; i < lines.length; i++) {
    const raw = lines[i];
    const trimmed = raw.trim();
    if (inBlockComment) {
      if (trimmed.includes('*/')) inBlockComment = false;
      continue;
    }
    if (trimmed.startsWith('/*')) {
      if (!trimmed.includes('*/')) inBlockComment = true;
      continue;
    }
    if (trimmed.startsWith('//') || trimmed.startsWith('*')) continue;
    const code = raw.replace(/\/\/.*$/, '');
    if (!/[가-힣]/.test(code)) continue;
    const ctx = [lines[i - 2] || '', lines[i - 1] || '', code].join('\n');
    if (isJs) {
      if (/(?:\b(?:t|depT)|openConfirm)\s*\(/.test(ctx)) continue;
    } else {
      if (/Labels\.t\s*\(/.test(ctx)) continue;
    }
    hits.push({ line: i + 1, text: trimmed });
  }
  return { rel, hits };
}

test('no new hardcoded non-i18n Korean UI strings are introduced in Java or console.js', () => {
  const baselinePath = path.join(__dirname, 'i18n-hardcoded-baseline.json');
  const baseline = JSON.parse(fs.readFileSync(baselinePath, 'utf8'));
  const files = [
    ...walkJavaFiles(uiRoot),
    path.join(uiRoot, 'shell-ui/src/main/webapp/console.js'),
  ];
  const violations = [];
  for (const f of files) {
    const { rel, hits } = scanHardcodedKorean(f);
    const allowed = new Set(baseline[rel] || []);
    for (const h of hits) {
      if (!allowed.has(h.text)) {
        violations.push(`${rel}:${h.line}: ${h.text}`);
      }
    }
  }
  assert.deepEqual(
    violations,
    [],
    `Found new hardcoded Korean UI strings without Labels.t()/t() — wrap them in i18n and add KO/EN keys:\n  ${violations.slice(0, 20).join('\n  ')}`
  );
});

test('CASE-NERV-377: user-facing KO/EN i18n labels use Companion/컴패니언, /companions route, and {companion} placeholder', () => {
  const koLegacy = [];
  for (const [k, v] of Object.entries(ko)) {
    if (typeof v === 'string' && (/좌석|\/seats\b|\{seat\}/.test(v))) {
      koLegacy.push(`${k}=${v}`);
    }
  }
  assert.deepEqual(koLegacy, [], `found legacy 좌석 / /seats / {seat} in language.ko.json: ${koLegacy.slice(0, 10).join('; ')}`);

  const enLegacy = [];
  for (const [k, v] of Object.entries(en)) {
    if (typeof v === 'string' && (/\bseats?\b|\/seats\b|\{seat\}/i.test(v))) {
      enLegacy.push(`${k}=${v}`);
    }
  }
  assert.deepEqual(enLegacy, [], `found legacy Seat / /seats / {seat} in language.en.json: ${enLegacy.slice(0, 10).join('; ')}`);

  // CASE-NERV-381: rail menu label for seats uses 컴패니언 / Companions
  assert.equal(ko['menu.seats'], '컴패니언');
  assert.equal(ko['menu.seats.short'], '컴패니언');
  assert.equal(en['menu.seats'], 'Companions');
  assert.equal(en['menu.seats.short'], 'Companions');

  // CASE-NERV-393: no legacy 담당 에이전트 / Assigned agent strings or AGENTS eyebrow for companions
  const koAssigned = [];
  for (const [k, v] of Object.entries(ko)) {
    if (typeof v === 'string' && v.includes('담당 에이전트')) {
      koAssigned.push(`${k}=${v}`);
    }
  }
  assert.deepEqual(koAssigned, [], `found legacy 담당 에이전트 in language.ko.json: ${koAssigned.slice(0, 10).join('; ')}`);

  const enAssigned = [];
  for (const [k, v] of Object.entries(en)) {
    if (typeof v === 'string' && /\bassigned agents?\b/i.test(v)) {
      enAssigned.push(`${k}=${v}`);
    }
  }
  assert.deepEqual(enAssigned, [], `found legacy Assigned agent in language.en.json: ${enAssigned.slice(0, 10).join('; ')}`);
  assert.equal(ko['seats.backToList'], '컴패니언');
  assert.equal(en['seats.backToList'], 'Companions');

  const coreJs = ['00-core-api-cache.js', '02-core-panel-engine.js', '05-core-routing-nav.js'].map(f => fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js', f), 'utf8')).join('\n');
  assert.match(coreJs, /seats:\s*"COMPANIONS"/, 'companions screen eyebrow must be COMPANIONS');
  assert.doesNotMatch(coreJs, /seats:\s*"AGENTS"/, 'legacy AGENTS eyebrow for seats must be removed');
});
