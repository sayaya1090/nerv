'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('30-agent-dock-core.js isolates reply_operator and in_flight_chat bubbles from active liveRunId stream', () => {
  const js = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/30-agent-dock-core.js'), 'utf8');
  assert.match(js, /inq\.source === "reply_operator"/, 'must handle reply_operator source');
  assert.match(js, /inq\.source === "in_flight_chat"/, 'must handle in_flight_chat source');
  assert.match(js, /inq\.source === "steering_queued"/, 'must handle steering_queued source');
  assert.match(js, /!isMidTurnReply && inq\.run_id && m\.liveRunId === inq\.run_id/, 'must not overwrite active liveRunId bubble on mid-turn replies');
});

test('50-agent-dock-ui-and-boot.js and console.js render unconfirmed steering label', () => {
  for (const rel of [
    'shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js',
    'shell-ui/src/main/webapp/console.js',
  ]) {
    const js = fs.readFileSync(path.join(uiRoot, rel), 'utf8');
    assert.match(js, /case "unconfirmed": return t\("dock\.unconfirmed", "수신 미확인"\);/, `${rel} must map unconfirmed steering status to dock.unconfirmed`);
  }
});
