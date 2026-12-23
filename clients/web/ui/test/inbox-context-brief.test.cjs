const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { readModuleJava } = require("./_java_module_reader.cjs");

const uiRoot = path.resolve(__dirname, '..');

test('Inbox renders self-contained decision_contexts brief with release, cases, todos, PRs, and CSS styling', () => {
  const src = readModuleJava(uiRoot, "inbox-ui/src/main/java/dev/sayaya/nerv/inbox/Inbox.java");
  assert.match(src, /"decision_contexts"/);
  assert.match(src, /renderDecisionContextBrief\(c, obj\(decisionContextsMap, id\), kind\)/);
  assert.match(src, /brief\.className = "inbox-context-brief";/);
  assert.match(src, /values\(relObj, "stage_summaries"\)/);
  assert.match(src, /values\(relObj, "included_cases"\)/);
  assert.match(src, /values\(ctxObj, "todos"\)/);
  assert.match(src, /values\(ctxObj, "pull_requests"\)/);

  const css = fs.readFileSync(
    path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'),
    'utf8'
  );
  assert.match(css, /\.inbox-context-brief\s*\{/);
  assert.match(css, /\.inbox-ctx-stage-chip\.is-passed\s*\{/);
  assert.match(css, /\.inbox-ctx-path-chip\s*\{/);
});
