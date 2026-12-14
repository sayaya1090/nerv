const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const uiRoot = path.resolve(__dirname, "..");
const read = (rel) => fs.readFileSync(path.join(uiRoot, rel), "utf8");

test("CASE-218: /settings remote peer pairing UI and /seats per-seat remote publish toggles are wired", () => {
  const settingsJava = read("settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java");
  assert.match(settingsJava, /peer-pairing-panel/);
  assert.match(settingsJava, /peer-invite-btn/);
  assert.match(settingsJava, /peer-register-btn/);
  assert.match(settingsJava, /peer-register-create-ws/);
  assert.match(settingsJava, /Host\.createPeerInvite/);
  assert.match(settingsJava, /Host\.registerPeerInvite/);
  assert.match(settingsJava, /Host\.updatePeerPublish/);
  assert.match(settingsJava, /Host\.deletePeer/);

  const seatsJava = read("seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java");
  assert.match(seatsJava, /configured_peers/);
  assert.match(seatsJava, /seat-remote-publish-bar/);
  assert.match(seatsJava, /seat-remote-publish-chip/);
  assert.match(seatsJava, /Host\.updatePeerPublish/);

  const hostJava = read("nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java");
  assert.match(hostJava, /void\s+loadPeers/);
  assert.match(hostJava, /void\s+createPeerInvite/);
  assert.match(hostJava, /void\s+registerPeerInvite/);
  assert.match(hostJava, /void\s+updatePeerPublish/);
  assert.match(hostJava, /void\s+deletePeer/);

  const shellJs = read("shell-ui/src/main/webapp/console.js");
  assert.match(shellJs, /\/api\/peers\/invite/);
  assert.match(shellJs, /\/api\/peers\/register/);
  assert.match(shellJs, /\/publish/);

  const css = read("shell-ui/src/main/webapp/console.css");
  assert.match(css, /\.peer-pairing-panel/);
  assert.match(css, /\.seat-remote-publish-bar/);
});

test("CASE-218: KO/EN i18n keys for peer pairing and remote publish are symmetric", () => {
  for (const mod of ["settings-ui", "seats-ui"]) {
    const ko = JSON.parse(read(`${mod}/src/main/i18n/language.ko.json`));
    const en = JSON.parse(read(`${mod}/src/main/i18n/language.en.json`));
    assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort(), `${mod} KO/EN keys must match`);
  }
});

test("CASE-222: demo-mock.js provides enabled peer catalog, pairing APIs, and seats configured_peers", () => {
  const demoJs = read("demo/demo-mock.js");
  assert.match(demoJs, /const configuredPeers\s*=/);
  assert.match(demoJs, /path === "\/api\/peers"/);
  assert.match(demoJs, /enabled:\s*true/);
  assert.match(demoJs, /path === "\/api\/peers\/invite"/);
  assert.match(demoJs, /nerv-peer-v1:/);
  assert.match(demoJs, /path === "\/api\/peers\/register"/);
  assert.match(demoJs, /create_workspace/);
  assert.match(demoJs, /\\\/api\\\/peers\\\/\(\[\^\/\]\+\)\\\/publish/);
  assert.match(demoJs, /method === "DELETE" && peerDelMatch/);
  assert.match(demoJs, /configured_peers:/);
});
