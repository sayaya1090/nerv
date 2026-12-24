const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-625: ReleasePlanForm wires #new-rel-branch with auto-sync to version and sends release_branch/base_branch', () => {
  const formJava = fs.readFileSync(
    path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePlanForm.java'),
    'utf8'
  );
  assert.match(formJava, /static String defaultReleaseBranchFor\(String version\)/);
  assert.match(formJava, /"new-rel-branch"/);
  assert.match(formJava, /host\.draftRelBranch\$/);
  assert.match(formJava, /host\.draftRelBranchManual/);
  assert.match(formJava, /host\.draftRelVersion\$\.subscribe/);
  assert.match(formJava, /body\.put\("release_branch"/);
  assert.match(formJava, /body\.put\("base_branch"/);
  assert.match(formJava, /patch\.put\("release_branch"/);
  assert.match(formJava, /patch\.put\("base_branch"/);
});

test('CASE-NERV-625: ReleaseDetailCard displays dedicated release_branch chip or direct base branch badge', () => {
  const cardJava = fs.readFileSync(
    path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseDetailCard.java'),
    'utf8'
  );
  assert.match(cardJava, /str\(r, "release_branch"\)/);
  assert.match(cardJava, /str\(r, "base_branch"\)/);
  assert.match(cardJava, /rel-branch-copy/);
  assert.match(cardJava, /rel-branch-direct/);
  assert.match(cardJava, /releases\.directBranch/);
});

test('CASE-NERV-625: releases-ui i18n defines symmetric KO and EN keys for release branch UI', () => {
  const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, 'releases-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(uiRoot, 'releases-ui/src/main/i18n/language.en.json'), 'utf8'));
  for (const key of ['releases.plan.releaseBranch', 'releases.copyReleaseBranchTip', 'releases.directBranch']) {
    assert.ok(ko[key], `missing KO i18n key: ${key}`);
    assert.ok(en[key], `missing EN i18n key: ${key}`);
  }
});
