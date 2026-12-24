const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { readModuleJava } = require("./_java_module_reader.cjs");

const uiRoot = path.resolve(__dirname, "..");
const read = (rel) => fs.readFileSync(path.join(uiRoot, rel), "utf8");

test("CASE-218: /settings remote peer pairing UI and /seats per-seat remote publish toggles are wired", () => {
  const settingsJava = readModuleJava(uiRoot, "settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java");
  assert.match(settingsJava, /peer-pairing-panel/);
  assert.match(settingsJava, /peer-invite-btn/);
  assert.match(settingsJava, /peer-register-btn/);
  assert.match(settingsJava, /peer-register-create-ws/);
  assert.match(settingsJava, /Host\.createPeerInvite/);
  assert.match(settingsJava, /Host\.registerPeerInvite/);
  assert.match(settingsJava, /Host\.updatePeerPublish/);
  assert.match(settingsJava, /Host\.deletePeer/);

  const seatsJava = readModuleJava(uiRoot, "seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java");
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

test("CASE-NERV-372: live peer status/version badges and cluster upgrade UI panel are wired end-to-end", () => {
  const settingsJava = readModuleJava(uiRoot, "settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java");
  assert.match(settingsJava, /peer-probe-refresh-btn/);
  assert.match(settingsJava, /peer-status-badge/);
  assert.match(settingsJava, /peer-version-badge/);
  assert.match(settingsJava, /cluster-upgrade-panel/);
  assert.match(settingsJava, /upgrade-feed-url/);
  assert.match(settingsJava, /upgrade-save-feed-btn/);
  assert.match(settingsJava, /upgrade-check-btn/);
  assert.match(settingsJava, /upgrade-trigger-btn/);
  assert.match(settingsJava, /(Host|RxHost)\.loadClusterUpgrade/);
  assert.match(settingsJava, /Host\.updateClusterUpgradeConfig/);
  assert.match(settingsJava, /Host\.checkClusterUpgradeFeed/);
  assert.match(settingsJava, /Host\.triggerClusterUpgrade/);
  assert.match(settingsJava, /Host\.actClusterUpgrade/);

  const hostJava = read("nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java");
  for (const fn of ["loadClusterUpgrade", "updateClusterUpgradeConfig", "checkClusterUpgradeFeed", "triggerClusterUpgrade", "actClusterUpgrade"]) {
    assert.match(hostJava, new RegExp(`void\\s+${fn}\\b`), `Host.java must expose ${fn}`);
  }

  const shellJs = read("shell-ui/src/main/webapp/console.js");
  assert.match(shellJs, /\/api\/peers\/upgrade/);
  assert.match(shellJs, /\/api\/peers\/upgrade\/config/);
  assert.match(shellJs, /\/api\/peers\/upgrade\/check/);
  assert.match(shellJs, /\/api\/peers\/upgrade\/trigger/);

  const css = read("shell-ui/src/main/webapp/console.css");
  assert.match(css, /\.peer-status-badge/);
  assert.match(css, /\.peer-version-badge/);
  assert.match(css, /\.upgrade-state-badge/);

  const demoJs = read("demo/demo-mock.js");
  assert.match(demoJs, /path === "\/api\/peers\/upgrade"/);
  assert.match(demoJs, /path === "\/api\/peers\/upgrade\/config"/);
  assert.match(demoJs, /path === "\/api\/peers\/upgrade\/check"/);
  assert.match(demoJs, /path === "\/api\/peers\/upgrade\/trigger"/);
  assert.match(demoJs, /version_relation/);
});

test("CASE-NERV-389: peer invite form uses workspace/zone dropdowns and one-click invite key copy button", () => {
  const settingsJava = readModuleJava(uiRoot, "settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java");
  assert.match(settingsJava, /add\(invBox,\s*"md-outlined-select",\s*""\);\s*scopeInput\.id = "peer-invite-scope";/, "#peer-invite-scope must use md-outlined-select when workspaces exist");
  assert.match(settingsJava, /zoneSelect\.id = "peer-invite-zone";/, "#peer-invite-zone select must be rendered");
  assert.match(settingsJava, /appendOption\(zoneSelect,\s*"secure"/, "#peer-invite-zone must include secure option");
  assert.match(settingsJava, /appendOption\(zoneSelect,\s*"open"/, "#peer-invite-zone must include open option");
  assert.match(settingsJava, /req\.put\("zone",\s*new JSONString\(chosenZone\)\);/, "invite request must use selected zone");
  assert.match(settingsJava, /inviteKeyText\.id = "peer-invite-key-text";/, "#peer-invite-key-text must display issued key");
  assert.match(settingsJava, /copyBtn\.id = "peer-invite-copy-btn";/, "#peer-invite-copy-btn must be rendered");
  assert.match(settingsJava, /copyToClipboard\(keyVal\);/, "copy button must copy invite key to clipboard");

  const css = read("shell-ui/src/main/webapp/console.css");
  assert.match(css, /\.peer-invite-key-text\s*\{/);
  assert.match(css, /\.peer-invite-copy-btn\s*\{/);

  const ko = JSON.parse(read("settings-ui/src/main/i18n/language.ko.json"));
  const en = JSON.parse(read("settings-ui/src/main/i18n/language.en.json"));
  assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort());
  for (const k of ["settings.peersInviteZone", "settings.peersInviteZoneSecure", "settings.peersInviteZoneOpen", "settings.peersCopyBtn", "settings.peersCopied"]) {
    assert.ok(ko[k] && en[k], `missing symmetric i18n key ${k}`);
  }
});

test("CASE-NERV-391: workspace settings renders scoped workspace resources and filtered remote peer pairing", () => {
  const settingsJava = readModuleJava(uiRoot, "settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java");
  assert.match(settingsJava, /panel\("settings-ws-resources",\s*\(\)\s*->\s*(?:nodeConfigPanel\.)?renderWorkspaceConfigPanel\(wsScopeId\)/);
  assert.match(settingsJava, /panel\("settings-ws-peers",\s*\(\)\s*->\s*(?:peersPanel\.)?renderPeerPairingPanel\(wsScopeId\)/);
  assert.match(settingsJava, /wsForm\.setAttribute\("data-scoped-workspace-id",\s*scopedWorkspaceId\.trim\(\)\);/);
  assert.match(settingsJava, /if \(isScoped && !wsFilter\.equals\(str\(p,\s*"project"\)\)\) continue;/);
  assert.match(settingsJava, /copyBtn\.id = "peer-invite-copy-btn";/);

  const authJs = read("shell-ui/src/main/webapp/js/20-settings-auth.js");
  assert.match(authJs, /data-scoped-workspace-id/);
  assert.match(authJs, /if\(!hasUserAdmin && !edit\)return;/);

  const ko = JSON.parse(read("settings-ui/src/main/i18n/language.ko.json"));
  const en = JSON.parse(read("settings-ui/src/main/i18n/language.en.json"));
  assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort());
  for (const k of ["settings.wsScopeDesc", "settings.wsResourcesTitle", "settings.wsResourcesDesc", "settings.peersEmptyWorkspace", "settings.peersCopied"]) {
    assert.ok(ko[k] && en[k], `missing symmetric i18n key ${k}`);
  }
});
