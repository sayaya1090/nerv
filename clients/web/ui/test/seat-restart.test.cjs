const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const uiRoot = path.resolve(__dirname, "..");

test("CASE-NERV-295: Seats.java renders restart-seat-btn wired to Host.restartSeat", () => {
  const seatsJava = fs.readFileSync(
    path.join(uiRoot, "seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java"),
    "utf8"
  );
  assert.match(seatsJava, /Labels\.t\("seats\.restart",\s*"재부팅"\)/);
  assert.match(seatsJava, /restartBtn\.classList\.add\("restart-seat-btn"\)/);
  assert.match(seatsJava, /restartBtn\.setAttribute\("data-seat-restart",\s*seatId\)/);
  assert.match(seatsJava, /Host\.restartSeat\(seatId,\s*seatZone,\s*seatBusy\)/);
  assert.match(seatsJava, /Icons\.ARROWS_ROTATE/);

  const hostJava = fs.readFileSync(
    path.join(uiRoot, "nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java"),
    "utf8"
  );
  assert.match(hostJava, /public static native void restartSeat\(String seatId, String zone, boolean busy\);/);
});

test("CASE-NERV-295: shell-ui wires restartSeat to POST /api/seats/{seatID}/restart with busy confirm and dedup guard", () => {
  const coreJs = fs.readFileSync(
    path.join(uiRoot, "shell-ui/src/main/webapp/js/08-confirm-and-actions.js"),
    "utf8"
  );
  const wsJs = fs.readFileSync(
    path.join(uiRoot, "shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js"),
    "utf8"
  );
  const bootJs = fs.readFileSync(
    path.join(uiRoot, "shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js"),
    "utf8"
  );

  assert.match(coreJs, /const restartingSeats = new Set\(\)/);
  assert.match(coreJs, /function restartSeat\(seatId,\s*seatZone,\s*busy\)/);
  assert.match(coreJs, /pending = \{kind: "restart_seat"/);
  assert.match(coreJs, /\/api\/seats\/"\s*\+\s*encodeURIComponent\(sid\)\s*\+\s*"\/restart"/);
  assert.match(wsJs, /action\.kind==="restart_seat"/);
  assert.match(wsJs, /\/api\/seats\/"\+encodeURIComponent\(action\.seatId\)\+"\/restart"/);
  assert.match(bootJs, /\brestartSeat\b/);
});

test("CASE-NERV-295: seats-ui and shell-ui KO/EN i18n keys for seat restart are symmetric", () => {
  const seatsKo = JSON.parse(fs.readFileSync(path.join(uiRoot, "seats-ui/src/main/i18n/language.ko.json"), "utf8"));
  const seatsEn = JSON.parse(fs.readFileSync(path.join(uiRoot, "seats-ui/src/main/i18n/language.en.json"), "utf8"));
  assert.ok(seatsKo["seats.restart"] && seatsEn["seats.restart"]);

  const shellKo = JSON.parse(fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/i18n/language.ko.json"), "utf8"));
  const shellEn = JSON.parse(fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/i18n/language.en.json"), "utf8"));
  for (const key of [
    "shell.confirm.restart_seat",
    "shell.confirm.restart_seat_title",
    "shell.apply.restart_seat",
    "shell.ops.restarting",
    "shell.done.seat_restart",
  ]) {
    assert.ok(shellKo[key], `missing ko key ${key}`);
    assert.ok(shellEn[key], `missing en key ${key}`);
  }
});
