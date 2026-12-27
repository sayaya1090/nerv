'use strict';

const assert = require('node:assert/strict');

// Distinguish a misdirected keystroke from a draft lost on later navigation.
async function fillAndCheck(field, value) {
  await field.fill(value);
  assert.equal(await field.inputValue(), value, 'input did not reach ' + field);
}

// Observe the Material dialog's actual close, including its focus restoration.
async function closeDialog(dialog, action) {
  await dialog.evaluate(el => {
    el.__closedForTest = false;
    el.addEventListener('closed', () => { el.__closedForTest = true; }, {once: true});
  });
  await action();
  await dialog.page().waitForFunction(el => el.__closedForTest, await dialog.elementHandle());
}

// Reach the field during mount, before a deferred autofocus can steal input.
async function checkEarlyFocus(page, selector, enter) {
  const probe = await page.evaluateHandle(selector => {
    const state = {};
    state.observer = new MutationObserver(() => {
      const host = document.querySelector(selector);
      if (!host) return;
      state.observer.disconnect();
      Promise.resolve(host.updateComplete).then(() => {
        host.focus();
        requestAnimationFrame(() => { state.kept = document.activeElement === host; });
      });
    });
    state.observer.observe(document.getElementById('nerv-view'), {childList: true, subtree: true});
    return state;
  }, selector);
  try {
    await enter();
    await page.waitForFunction(state => state.kept !== undefined, probe);
    assert.equal(await probe.evaluate(state => state.kept), true, 'focus lost on mount: ' + selector);
  } finally {
    await probe.evaluate(state => state.observer.disconnect());
    await probe.dispose();
  }
}

module.exports = {fillAndCheck, closeDialog, checkEarlyFocus};
