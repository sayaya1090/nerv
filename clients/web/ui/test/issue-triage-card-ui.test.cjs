const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const root = path.resolve(__dirname, '..', '..', '..', '..');
const panelPath = path.join(root, 'clients/web/ui/cases-ui/src/main/java/dev/sayaya/nerv/cases/IssueTriagePanel.java');
const cssPath = path.join(root, 'clients/web/ui/shell-ui/src/main/webapp/console.css');

test('CASE-244: IssueTriagePanel renders 3-line clamped markdown body excerpt with expand/collapse toggle', () => {
    const src = fs.readFileSync(panelPath, 'utf8');
    assert.match(src, /String issueBody = str\(iss, "body"\)\.trim\(\);/);
    assert.match(src, /excerpt\.className = "issue-triage-excerpt" \+ \(needsClamp \? " is-clamped" : ""\);/);
    assert.match(src, /renderMarkdown\(excerpt, issueBody\);/);
    assert.match(src, /toggleBtn\.className = "issue-triage-excerpt-toggle";/);
});

test('CASE-244: IssueTriagePanel replaces raw details select with inline one-click handling chip bar', () => {
    const src = fs.readFileSync(panelPath, 'utf8');
    assert.doesNotMatch(src, /cases\.issueTag\.edit/, 'raw <details> 처리 유형 지정 wrapper must be removed');
    assert.match(src, /handlingBar\.className = "issue-handling-bar";/);
    assert.match(src, /chip\.className = "issue-handling-chip" \+ \(active \? " is-active" : ""\);/);
    assert.match(src, /body\.put\("mode", new JSONString\("set_handling"\)\);/);

    const css = fs.readFileSync(cssPath, 'utf8');
    assert.match(css, /\.issue-triage-excerpt\.is-clamped/);
    assert.match(css, /\.issue-handling-bar/);
    assert.match(css, /\.issue-handling-chip\.is-active/);
});
