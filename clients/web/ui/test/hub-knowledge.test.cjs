'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const fs = require('node:fs');
const path = require('node:path');
const src = fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/webapp/js/16c-hub-knowledge.js'), 'utf8');
const match = vm.runInNewContext(src + '\nhubKnowledgeMatches');
const rows = [
  {type:'release', candidate_sha:'abc', cases:['C-1']},
  {type:'qa', uri:'okf/qa@v1', candidate_sha:'def', status:'historical'},
  {type:'incident', fields:{error_code:'endpoint_missing',environment:'open'}},
  {type:'handoff', fields:{remaining:'OAuth setup'}},
  {type:'decision', fields:{contract:'SDK v2'}, content:'raw chat'},
  {type:'onboarding', fields:{role:'viewer',stage:'API'}}
];

test('Hub knowledge searches only the supplied projection and scopes links to visible versions', () => {
  for (const [mode,query,index] of [['release','abc C-1',0],['release','def',1],['incident','endpoint_missing OPEN',2],
    ['handoff','oauth',3],['decision','sdk v2',4],['onboarding','viewer api',5]]) {
    assert.deepEqual(match(rows,mode,query),[rows[index]]);
    assert.deepEqual(match(rows,mode,'raw chat'),[]);
  }
  assert.deepEqual(match(rows,'incident','endpoint_missing secure'),[]);
  assert.deepEqual(match(rows,'decision','', '', 'okf/qa@v1'),[rows[1]]);
  assert.deepEqual(match(rows,'decision','', '', 'okf/private@v1'),[]);
});

test('Hub duplicate suggestions require both component and symptom tokens plus an accessible issue', () => {
  const fields = {component:'codex', symptom:'startup: endpoint_missing'};
  const issue = {type:'issue', status:'current', fields, issues:[{id:'ISS-1',pr:'#31'}]};
  const items = [issue,...["historical","stale","unverified"].map(status=>({...issue,status})),{...issue,issues:[]},{...issue,fields:{...fields,component:'another'}},
    {...issue,fields:{...fields,symptom:'startup endpoint_mismatch'}}];
  assert.deepEqual(match(items,'issue','Startup, endpoint_missing!','Ｃｏｄｅｘ'),[issue]);
  for (const [symptom,component] of [['startup',''],['','codex'],['endpoint','codex'],['endpoint_missing','other']]) {
    assert.deepEqual(match(items,'issue',symptom,component),[]);
  }
});

test('Comparison fixture: repeated symptom across components and previous revisions', () => {
  const items = ['codex', 'runner', 'codex', 'codex'].map((component, i) => ({
    title: 'startup endpoint_missing', type: 'issue', status: i === 2 ? 'historical' : 'current',
    issues: i === 3 ? [] : [{id: 'ISS-' + i}],
    fields: {symptom: 'startup endpoint_missing', component}
  }));
  const byTitle = items.filter(row => row.title.includes('endpoint_missing'));
  const matches = match(items, 'issue', 'endpoint_missing', 'codex');
  assert.equal(byTitle.length, 4);
  assert.deepEqual(matches, [items[0]]);
});
