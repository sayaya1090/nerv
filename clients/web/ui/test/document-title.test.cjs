"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

function loadTitleHelpers(locale = "ko", initialTitle = "NERV - 운영 콘솔") {
  const i18nPath = path.resolve(__dirname, `../shell-ui/src/main/i18n/language.${locale}.json`);
  const labels = JSON.parse(fs.readFileSync(i18nPath, "utf8"));
  const regSrc = fs.readFileSync(path.resolve(__dirname, "../shell-ui/src/main/webapp/js/01b-ui-extension-registry.js"), "utf8");
  const navSrc = fs.readFileSync(path.resolve(__dirname, "../shell-ui/src/main/webapp/js/05-core-routing-nav.js"), "utf8");
  const start = navSrc.indexOf("  function safeDecodeURIComponent(");
  const end = navSrc.indexOf("  function makeRailIconSlot(");
  assert.ok(start > 0 && end > start, "title helper block must exist in 05-core-routing-nav.js");
  const block = regSrc + "\n" + navSrc.slice(start, end);
  const sandbox = {
    globalThis: {},
    document: {title: initialTitle},
    t: (key, fallback) => labels[key] || fallback,
    appPath: () => "/",
    isDemoConsole: () => /(?:데모|demo)/i.test(initialTitle),
  };
  sandbox.globalThis = sandbox;
  vm.runInNewContext(block + "\nthis.exports = {detailOf, sanitizeTitleDetailId, publicTitleDetailId, titleMenuLabel, formatDocumentTitle, syncDocumentTitle};", sandbox);
  return sandbox.exports;
}

test("CASE-NERV-964: formats menu, public detail ID, and demo suffix in ko and en without leaking body or tokens", () => {
  const koProd = loadTitleHelpers("ko", "NERV - 운영 콘솔");
  const koDemo = loadTitleHelpers("ko", "NERV - 운영 콘솔 데모");
  const enDemo = loadTitleHelpers("en", "NERV - 운영 콘솔 데모");

  assert.equal(koProd.formatDocumentTitle({signedOut: true}), "NERV - 운영 콘솔");
  assert.equal(koDemo.formatDocumentTitle({signedOut: true}), "NERV - 운영 콘솔 데모");
  assert.equal(enDemo.formatDocumentTitle({signedOut: true}), "NERV - Operations Console Demo");

  assert.equal(koDemo.formatDocumentTitle({menu: {id: "dashboard", title: "대시보드"}, path: "/dashboard"}), "대시보드 · NERV 데모");
  assert.equal(koDemo.formatDocumentTitle({menu: {id: "inbox", title: "수신함"}, path: "/inbox"}), "결정 수신함 · NERV 데모");
  assert.equal(koDemo.formatDocumentTitle({menu: {id: "cases", title: "업무"}, path: "/work/cases/CASE-18", detail: "CASE-18"}), "CASE-18 · 케이스 · NERV 데모");
  assert.equal(koDemo.formatDocumentTitle({menu: {id: "cases", title: "업무"}, path: "/work/runs/RRUN-42", detail: ""}), "RRUN-42 · 실행 이력 · NERV 데모");
  assert.equal(koDemo.formatDocumentTitle({menu: {id: "seats", title: "컴패니언"}, path: "/companions/orders-api/edit", detail: "orders-api/edit"}), "orders-api · 컴패니언 · NERV 데모");
  assert.equal(koDemo.formatDocumentTitle({menu: {id: "settings", title: "설정 및 진단"}, path: "/settings"}), "설정 및 진단 · NERV 데모");
  assert.equal(enDemo.formatDocumentTitle({menu: {id: "cases", title: "Work"}, path: "/work/cases/CASE-18", detail: "CASE-18"}), "CASE-18 · Cases · NERV Demo");
  assert.equal(enDemo.formatDocumentTitle({section: "Access denied"}), "Access denied · NERV Demo");

  // Privacy/security guard: tokens, secrets, whitespace/body text, and "new" action segments are excluded.
  assert.equal(koDemo.sanitizeTitleDetailId("ghp_1234567890abcdef"), "");
  assert.equal(koDemo.sanitizeTitleDetailId("eyJhbGciOiJIUzI1NiJ9.payload.sig"), "");
  assert.equal(koDemo.sanitizeTitleDetailId("secret_token_value"), "");
  assert.equal(koDemo.sanitizeTitleDetailId("질문 본문이 들어간 문장"), "");
  assert.equal(koDemo.publicTitleDetailId("releases", "/releases/stages/new", "stages/new"), "");
  assert.equal(koDemo.publicTitleDetailId("cases", "/work/cases/CASE-18?q=my+question&token=ghp_abc", "CASE-18"), "CASE-18");
});

test("CASE-NERV-964: shell updates document.title on route render, syncURL, language change, auth errors, and logout", () => {
  const read = p => fs.readFileSync(path.resolve(__dirname, p), "utf8");
  const apiCache = read("../shell-ui/src/main/webapp/js/00-core-api-cache.js");
  const nav = read("../shell-ui/src/main/webapp/js/05-core-routing-nav.js");
  const confirm = read("../shell-ui/src/main/webapp/js/08-confirm-and-toast.js");
  const ko = JSON.parse(read("../shell-ui/src/main/i18n/language.ko.json"));
  const en = JSON.parse(read("../shell-ui/src/main/i18n/language.en.json"));

  assert.match(apiCache, /isDemoConsole\(/);
  assert.match(apiCache, /syncDocumentTitle\(\{signedOut:\s*true\}\)/);
  assert.match(nav, /syncDocumentTitle\(\{menu,\s*path:\s*appPath\(\),\s*detail:\s*nextDetail\}\)/);
  assert.match(nav, /shell\.page\.forbidden/);
  assert.match(nav, /shell\.page\.not_found/);
  assert.match(confirm, /syncDocumentTitle\(\{signedOut:\s*true\}\)/);
  for (const key of ["shell.title.demo", "shell.page.forbidden", "shell.page.error"]) {
    assert.ok(ko[key] && ko[key].trim(), `missing ko key ${key}`);
    assert.ok(en[key] && en[key].trim(), `missing en key ${key}`);
  }
});
