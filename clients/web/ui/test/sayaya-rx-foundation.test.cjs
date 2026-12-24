const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

function readText(rel) {
  return fs.readFileSync(path.join(uiRoot, rel), 'utf8');
}

test('CASE-NERV-594: ui-components provides SubscriptionBag, RxHost, and RxBindings built on dev.sayaya.rx', () => {
  const bagSrc = readText('ui-components/src/main/java/dev/sayaya/nerv/components/SubscriptionBag.java');
  assert.match(bagSrc, /public static SubscriptionBag forCurrentPage\(\)/);
  assert.match(bagSrc, /Host\.onPageCleanup\(bag::unsubscribe\)/);

  const rxHostSrc = readText('ui-components/src/main/java/dev/sayaya/nerv/components/RxHost.java');
  assert.match(rxHostSrc, /Observable\.defer\(/);
  assert.match(rxHostSrc, /public static Observable<String> loadPeers\(\)/);
  assert.match(rxHostSrc, /public static Observable<String> runDoctor\(\)/);
  assert.match(rxHostSrc, /public static Observable<String> searchSeatSessions\(String seatId, String query\)/);
  assert.match(rxHostSrc, /public static Observable<String> inspectEvidence\(String caseId, String decisionId\)/);

  const bindingsSrc = readText('ui-components/src/main/java/dev/sayaya/nerv/components/RxBindings.java');
  assert.match(bindingsSrc, /public static SubscriptionBag bindTextField\(HTMLElement field, BehaviorSubject<String> state\)/);
  assert.match(bindingsSrc, /public static SubscriptionBag bindSelect\(HTMLElement select, BehaviorSubject<String> state\)/);
  assert.match(bindingsSrc, /View\.setFieldValue\(select, initial\);/);
  assert.match(bindingsSrc, /public static SubscriptionBag bindSwitch\(HTMLElement sw, BehaviorSubject<Boolean> state\)/);
  assert.match(bindingsSrc, /public static SubscriptionBag bindFilterChip\(HTMLElement chip, BehaviorSubject<Boolean> state\)/);
  assert.match(bindingsSrc, /public static Observable<String> searchInput\(HTMLElement input, int debounceMs\)/);
});

test('CASE-NERV-594: Live.java and shell-ui expose all WS domain slices, prefs$, session$, and evidenceInvalidations$', () => {
  const liveSrc = readText('ui-components/src/main/java/dev/sayaya/nerv/components/Live.java');
  for (const fn of [
    'streamStatus()',
    'casesSlice()',
    'inboxSlice()',
    'agentsSlice()',
    'releasesSlice()',
    'prefs()',
    'session()',
    'evidenceInvalidations()',
    'onDebounced(',
  ]) {
    assert.ok(liveSrc.includes(fn), `Live.java must expose ${fn}`);
  }

  const coreApiJs = readText('shell-ui/src/main/webapp/js/00-core-api-cache.js');
  const consoleJs = readText('shell-ui/src/main/webapp/console.js');
  for (const key of [
    'window.__nerv_slice_releases',
    'window.__nerv_prefs$',
    'window.__nerv_session$',
    'window.__nerv_evidence_invalidations$',
  ]) {
    assert.ok(coreApiJs.includes(key), `00-core-api-cache.js must publish ${key}`);
    assert.ok(consoleJs.includes(key), `assembled console.js must publish ${key}`);
  }
});

test('CASE-NERV-594: SessionSuggestBox and Carousel use sayaya-rx streams instead of manual debounce/index arrays', () => {
  const suggestSrc = readText('ui-components/src/main/java/dev/sayaya/nerv/components/SessionSuggestBox.java');
  assert.doesNotMatch(suggestSrc, /debounceTimer/, 'SessionSuggestBox must replace manual debounceTimer with sayaya-rx debounceTime');
  assert.doesNotMatch(suggestSrc, /searchSeq/, 'SessionSuggestBox must replace manual searchSeq with sayaya-rx switchMap');
  assert.match(suggestSrc, /\.debounceTime\(160\)/);
  assert.match(suggestSrc, /\.distinctUntilChanged\(\)/);
  assert.match(suggestSrc, /\.switchMap\(/);
  assert.match(suggestSrc, /RxHost\.searchSeatSessions\(/);
  assert.match(suggestSrc, /SubscriptionBag\.forCurrentPage\(\)/);

  const carouselSrc = readText('ui-components/src/main/java/dev/sayaya/nerv/components/Carousel.java');
  assert.match(carouselSrc, /BehaviorSubject<Integer> activeIndex\$/);
  assert.match(carouselSrc, /SubscriptionBag\.forCurrentPage\(\)/);
});
