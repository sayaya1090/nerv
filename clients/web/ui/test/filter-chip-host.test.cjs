'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { readAllConsoleCss } = require("./read-all-css.cjs");
const test = require('node:test');

const css = readAllConsoleCss(path.resolve(__dirname, ".."))
  .replace(/\/\*[\s\S]*?\*\//g, '');
const hosts = ['workload-range-toggle', 'workload-range-btn', 'workload-mobile-filter-btn',
  'issue-handling-chip', 'issue-bulk-mode-chip', 'ms-label-chip'];

test('MD3 chips own their box and selection paint, including active and hover states', () => {
  const seen = new Set();
  for (const [, selectors, body] of css.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    for (const selector of selectors.split(',')) {
      const target = selector.trim().split(/[\s>+~]+/).pop();
      if (target.startsWith('span.ms-label-chip')) continue;
      const host = hosts.find(name => new RegExp('\\.' + name + '(?![\\w-])').test(target));
      if (!host && !/^md-filter-chip\b/.test(target)) continue;
      if (host) seen.add(host);
      assert.doesNotMatch(body, /(?:^|;)\s*(?:background|border|padding|box-shadow)(?:-[\w-]+)?\s*:/i,
        selector.trim() + ' must use MD3 tokens instead of styling the chip host');
    }
  }
  for (const name of hosts) assert.ok(seen.has(name), name);
});

test('milestone tones preserve card badges and use MD3 selected colors in editors', () => {
  for (const tone of ['error', 'blue', 'amber', 'purple', 'teal']) {
    const suffix = '\\.ms-label-chip\\.tone-' + tone + '\\s*\\{([^}]*)\\}';
    const badge = css.match(new RegExp('span' + suffix));
    const chip = css.match(new RegExp('md-filter-chip' + suffix));
    assert.match(badge?.[1] || '', /background:\s*color-mix\(/, tone);
    assert.match(chip?.[1] || '', /--md-filter-chip-selected-container-color:/, tone);
    assert.match(chip?.[1] || '', /--md-filter-chip-selected-label-text-color:/, tone);
  }
});
