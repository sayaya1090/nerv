'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { readModuleJava } = require('./_java_module_reader.cjs');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-476: Danger confirm tone, 2-step guard, peer delete confirm, Undo snackbar, dirty form guard, open-zone/PROD cues, and button busy state', () => {
  const indexHtml = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/index.html'), 'utf8');
  const navJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/05-core-routing-nav.js'), 'utf8');
  const wsJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/10-workspace-and-releases.js'), 'utf8');
  const baseCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/00-base-and-shell.css'), 'utf8');
  const relCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/30-releases.css'), 'utf8');
  const relJava = readModuleJava(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/Releases.java');

  // 1. Danger confirm tone & 2-step guard + deletePeer confirm
  assert.match(indexHtml, /id="confirm-guard"/, 'index.html must include #confirm-guard container');
  assert.match(indexHtml, /id="confirm-guard-check"/, 'index.html must include #confirm-guard-check checkbox');
  assert.match(navJs, /DANGER_WARN_ICON/, 'openConfirm must switch icon for danger tone');
  assert.match(navJs, /opts\.tone === "danger"/, 'openConfirm must support danger tone');
  assert.match(navJs, /requireGuard:\s*true/, 'high-risk actions must enable 2-step confirmation guard');
  assert.match(wsJs, /kind:\s*"delete_peer"/, 'deletePeer must route through danger confirm dialog');
  assert.match(baseCss, /#apply\.is-danger/, 'CSS must style danger confirm apply button');

  // 2. Undo snackbar on single-item archive actions
  assert.match(wsJs, /archiveCase[\s\S]*?shell\.undo[\s\S]*?archiveCase\(cid,\s*false\)/, 'archiveCase must expose Undo snackbar action');
  assert.match(wsJs, /archiveRelease[\s\S]*?shell\.undo[\s\S]*?archiveRelease\(rid,\s*false\)/, 'archiveRelease must expose Undo snackbar action');

  // 3. Dirty Form Guard (beforeunload + in-app navigation guard)
  assert.match(navJs, /window\.addEventListener\("beforeunload"/, 'shell must register beforeunload dirty form guard');
  assert.match(navJs, /kind:\s*"leave_dirty"/, 'go() must prompt before discarding dirty form edits');
  assert.match(wsJs, /action\.kind==="leave_dirty"/, 'submitDecision must handle leave_dirty confirmation');
  assert.match(
    navJs,
    /async function postManagerAction[\s\S]*?clearFormDirty\(\);[\s\S]*?submitting = true;[\s\S]*?await request\(/,
    'postManagerAction must clearFormDirty() synchronously before await request() so post-submit Host.go() is not blocked'
  );

  // 4. Open-zone amber toolbar accent, PROD stage badge, and button busy state
  assert.match(navJs, /classList\.toggle\("is-open-zone",\s*zone === "open"\)/, 'drawMenu must toggle .is-open-zone on toolbar');
  assert.match(baseCss, /header\.toolbar\.is-open-zone/, 'CSS must style open-zone amber toolbar accent');
  assert.match(relJava, /is-prod-stage/, 'ReleaseDetailCard must mark PROD stages with .is-prod-stage');
  assert.match(relJava, /rel-prod-badge/, 'ReleaseDetailCard must render .rel-prod-badge');
  assert.match(relCss, /\.rel-prod-badge/, 'releases CSS must style .rel-prod-badge');
  assert.match(navJs, /busyBtn\.classList\.add\("is-busy"\)/, 'postManagerAction must mark clicked button .is-busy');
  assert.match(baseCss, /\.is-busy::after/, 'CSS must render inline spinner on .is-busy buttons');
});

test('CASE-NERV-498: PROD badge excludes post-prod and waits for deployable/inFlight state, and duplicate open-PR merge CTA is removed from top bar', () => {
  const detailCardJava = fs.readFileSync(
    path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseDetailCard.java'),
    'utf8'
  );
  const prPanelJava = fs.readFileSync(
    path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePRAndCIPanel.java'),
    'utf8'
  );

  // 1. PROD stage excludes post_release / post-prod and only shows when deployable or inFlight
  assert.match(detailCardJava, /"post_release"\.equalsIgnoreCase\(stageEnv\)/, 'isPostRelease must exclude post_release env');
  assert.match(detailCardJava, /cardStage\.toLowerCase\(\)\.contains\("post-prod"\)/, 'isPostRelease must exclude post-prod stage names');
  assert.doesNotMatch(detailCardJava, /cardStage\.toLowerCase\(\)\.contains\("prod"\)/, 'isProdStage must not naively match any stage containing prod');
  assert.match(detailCardJava, /boolean showProdCue = isProdStage && \(canDeploy \|\| inFlight\);/, 'PROD cue must only render when deployable or inFlight');

  // 2. Duplicate open-PR batch merge CTA removed from top bar while PR panel keeps batch merge
  assert.doesNotMatch(detailCardJava, /releases\.cta\.mergeOpenPRs/, 'top CTA bar must not duplicate open PR batch merge');
  assert.match(prPanelJava, /Host\.mergeReleasePRs\(relId,\s*0,/, 'ReleasePRAndCIPanel must retain PR batch merge button');
});
