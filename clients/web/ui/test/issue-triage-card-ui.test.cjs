const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { readAllConsoleCss } = require("./read-all-css.cjs");

const root = path.resolve(__dirname, '..', '..', '..', '..');
const panelPath = path.join(root, 'clients/web/ui/cases-ui/src/main/java/dev/sayaya/nerv/cases/IssueTriagePanel.java');
const cssSourcePath = path.join(root, 'clients/web/ui/shell-ui/src/main/webapp/css/35-cases-and-issues.css');
const cssPath = path.join(root, 'clients/web/ui/shell-ui/src/main/webapp/console.css');

test('CASE-244/247: IssueTriagePanel renders expanded clamped markdown body excerpt and moves external links into header', () => {
    const src = fs.readFileSync(panelPath, 'utf8');
    assert.match(src, /String issueBody = str\(iss, "body"\)\.trim\(\);/);
    assert.match(src, /issueBody\.length\(\) > 320 \|\| issueBody\.split\("\\n", -1\)\.length > 5/);
    assert.match(src, /excerpt\.className = "issue-triage-excerpt" \+ \(needsClamp \? " is-clamped" : ""\);/);
    assert.match(src, /excerpt\.setAttribute\("data-raw-md", issueBody\);/);
    assert.match(src, /toggleBtn\.className = "issue-triage-excerpt-toggle";/);
    assert.match(src, /externalLinks\(head, values\(iss, "external_links"\)\);/);
    assert.doesNotMatch(src, /externalLinks\(row, values\(iss, "external_links"\)\);/);
});

test('CASE-244/247: IssueTriagePanel uses inline handling chips with MD3 primary inversion and compact close accordion', () => {
    const src = fs.readFileSync(panelPath, 'utf8');
    assert.doesNotMatch(src, /cases\.issueTag\.edit/, 'raw <details> 처리 유형 지정 wrapper must be removed');
    assert.match(src, /handlingChips = add\(handlingBar, "md-chip-set", ""\)/);
    assert.match(src, /handlingBar\.className = "issue-handling-bar";/);
    assert.match(src, /chip\.className = "issue-handling-chip" \+ \(active \? " is-active" : ""\);/);
    assert.match(src, /body\.put\("mode", new JSONString\("set_handling"\)\);/);
    assert.match(src, /closeBox\.className = "close-issue-box";/);
    assert.match(src, /cSum\.className = "close-issue-summary";/);
    assert.match(src, /cBody\.className = "close-issue-body";/);
    assert.match(src, /cFooter\.className = "close-issue-footer";/);

    for (const [label, css] of [[path.basename(cssSourcePath), fs.readFileSync(cssSourcePath, 'utf8')], ['console.css+packages', readAllConsoleCss(path.resolve(__dirname, '..'))]]) {
        assert.doesNotMatch(
            css,
            /var\(--(?:accent|border|muted|text|surface-2)\b/,
            `${label} must not reference undefined CSS custom properties`
        );
        assert.match(css, /\.issue-triage-head \.ext-links\s*\{/);
        assert.match(css, /\.issue-triage-excerpt\.is-clamped\s*\{[^}]*calc\(1\.48em \* 7 \+ 8px\)[^}]*82%/s);
        assert.match(
            css,
            /md-filter-chip\.issue-handling-chip\s*\{[^}]*--md-filter-chip-selected-container-color:\s*var\(--md-sys-color-primary\)[^}]*--md-filter-chip-selected-label-text-color:\s*var\(--md-sys-color-on-primary\)/
        );
        assert.match(css, /\.close-issue-box\s*\{/);
        assert.match(css, /\.close-issue-footer\s*\{/);
    }
});
