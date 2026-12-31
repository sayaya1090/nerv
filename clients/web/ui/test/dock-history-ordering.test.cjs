"use strict";

const { test } = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const UI_ROOT = path.resolve(__dirname, "..");
const CONSOLE_JS = path.join(UI_ROOT, "shell-ui/src/main/webapp/console.js");

function createMiniDom() {
  class MiniEl {
    constructor(tag) {
      this.tagName = String(tag).toUpperCase();
      this.children = [];
      this.parentNode = null;
      this.className = "";
      this.id = "";
      this.dataset = {};
      this.attrs = {};
      this.style = {};
      this.hidden = false;
      this.scrollTop = 0;
      this.clientHeight = 400;
      this._text = "";
    }
    get scrollHeight() {
      return this.children.length * 60;
    }
    get textContent() {
      return this.children.length ? this.children.map(c => c.textContent).join("") : this._text;
    }
    set textContent(v) {
      this.children = [];
      this._text = String(v);
    }
    get nextSibling() {
      if (!this.parentNode) return null;
      const idx = this.parentNode.children.indexOf(this);
      return idx >= 0 && idx + 1 < this.parentNode.children.length ? this.parentNode.children[idx + 1] : null;
    }
    setAttribute(k, v) { this.attrs[k] = String(v); }
    getAttribute(k) { return this.attrs[k] ?? null; }
    removeAttribute(k) { delete this.attrs[k]; }
    append(...nodes) {
      for (const n of nodes) {
        if (!n) continue;
        if (n.parentNode) n.remove();
        n.parentNode = this;
        this.children.push(n);
      }
    }
    insertBefore(node, ref) {
      if (node.parentNode) node.remove();
      node.parentNode = this;
      if (!ref) {
        this.children.push(node);
      } else {
        const idx = this.children.indexOf(ref);
        if (idx === -1) this.children.push(node);
        else this.children.splice(idx, 0, node);
      }
      return node;
    }
    remove() {
      if (!this.parentNode) return;
      const idx = this.parentNode.children.indexOf(this);
      if (idx !== -1) this.parentNode.children.splice(idx, 1);
      this.parentNode = null;
    }
    replaceChildren(...nodes) {
      for (const c of this.children) c.parentNode = null;
      this.children = [];
      this.append(...nodes);
    }
    querySelector(sel) {
      if (sel === ".dock-empty") return this.children.find(c => c.className === "dock-empty") || null;
      return null;
    }
  }
  return { MiniEl };
}

function createDockHarness() {
  const { MiniEl } = createMiniDom();
  const coreSrc = fs.readFileSync(path.join(UI_ROOT, "shell-ui/src/main/webapp/js/30-agent-dock-core.js"), "utf8");
  const syncSrc = fs.readFileSync(path.join(UI_ROOT, "shell-ui/src/main/webapp/js/31-agent-dock-sync.js"), "utf8");

  const extractFn = (src, name) => {
    const start = src.indexOf(`function ${name}(`);
    assert.ok(start !== -1, `Missing function ${name}`);
    let p = src.indexOf("(", start);
    let pDepth = 0;
    for (; p < src.length; p++) {
      if (src[p] === "(") pDepth++;
      else if (src[p] === ")") {
        pDepth--;
        if (pDepth === 0) break;
      }
    }
    let i = src.indexOf("{", p);
    let depth = 0;
    for (; i < src.length; i++) {
      if (src[i] === "{") depth++;
      else if (src[i] === "}") {
        depth--;
        if (depth === 0) return src.slice(start, i + 1);
      }
    }
    throw new Error(`Unclosed function ${name}`);
  };

  const fns = [
    extractFn(coreSrc, "getDockMessages"),
    extractFn(coreSrc, "parseStoredDockQuestion"),
    extractFn(coreSrc, "hydrateDockSeatHistory"),
    extractFn(syncSrc, "isDockMessageInFlight"),
    extractFn(syncSrc, "bindDockLocalKeysFromIndex"),
    extractFn(syncSrc, "sortDockThreadByServerRank"),
    extractFn(syncSrc, "reconcileDockDomOrder"),
    extractFn(syncSrc, "syncDockIndex"),
    extractFn(syncSrc, "insertDockPage")
  ].join("\n\n");

  const box = new MiniEl("div");
  box.id = "dock-messages";
  let scrollToBottomCalls = 0;

  const sandbox = {
    Map, Set, Array, Object, Number, Date, JSON, String, Boolean, Math,
    dockPages: new Map(),
    dockSeats: [{ seat_id: "core-system", name: "코어 시스템", display_name: "코어 시스템", zone: "secure" }],
    dockMessagesBySeat: Object.create(null),
    dockSessionBySeat: Object.create(null),
    dockUnreadBySeat: Object.create(null),
    dockPrivateSession: "dock-u-op",
    dockSeatId: "core-system",
    dockRenderedSeatId: "core-system",
    dockOpen: true,
    dockPinnedToBottom: true,
    epoch: 1,
    zone: "secure",
    workspaceID: "nerv",
    $: (id) => (id === "dock-messages" ? box : null),
    t: (_k, fb) => fb || _k,
    appendDockMessage: () => {},
    replaceDockMessage: () => {},
    maybeExecuteDockUICommands: () => {},
    updateDockHeaderCounts: () => {},
    withDockScrollGuard: (fn) => fn(),
    scrollDockToBottom: () => {
      scrollToBottomCalls++;
      box.scrollTop = Math.max(0, box.scrollHeight - box.clientHeight);
    },
    buildDockMessageNode: (msg) => {
      const el = new MiniEl("article");
      el.className = "dock-msg";
      el.dataset.role = msg.role;
      el.dataset.key = msg.historyKey || "";
      el.dataset.req = msg.requestId || "";
      el.textContent = `[${msg.role}] ${msg.text || ""}`;
      msg._el = el;
      return el;
    }
  };

  vm.createContext(sandbox);
  vm.runInContext(fns, sandbox);
  return { sandbox, box, getScrollToBottomCalls: () => scrollToBottomCalls };
}

test("CASE-NERV-1431: past workspace questions stay in server index order before newer case/QA/PR records across close/reopen, pagination, and duplicate wording", () => {
  const { sandbox, box } = createDockHarness();
  const seat = "core-system";
  const pref = { [seat]: "default" };

  // 1) User sends 3 workspace questions across screens (Q2 & Q3 have identical wording, distinct requestId)
  const thread = sandbox.getDockMessages(seat);
  const localTurns = [
    { req: "req-1", inq: "inq-1890", q: "#1401 완료 보류 관련 질문", a: "#1401 보류 사유 안내", qAt: "2026-12-31T08:01:20+09:00", aAt: "2026-12-31T08:01:22+09:00" },
    { req: "req-2", inq: "inq-1934", q: "조직 결합도 이슈 등록 요청", a: "이슈 #1423 등록 완료", qAt: "2026-12-31T08:38:55+09:00", aAt: "2026-12-31T08:38:58+09:00" },
    { req: "req-3", inq: "inq-1967", q: "조직 결합도 이슈 등록 요청", a: "이슈 #1425 등록 완료", qAt: "2026-12-31T09:09:50+09:00", aAt: "2026-12-31T09:09:56+09:00" }
  ];
  for (const lt of localTurns) {
    thread.push({ role: "user", requestId: lt.req, inquiryId: lt.inq, text: lt.q, createdAt: lt.qAt });
    thread.push({ role: "assistant", requestId: lt.req, inquiryId: lt.inq, text: lt.a, pending: false, _delivered: true, createdAt: lt.aAt });
  }

  // 2) Server dock_index has Q1/A1, Q2/A2, Q3/A3 followed by 20 newer case/QA/PR records ending with PR #1430
  const index = [
    { k: "q1890", v: "v1" },
    { k: "a1890", v: "v1", r: "req-1" },
    { k: "q1934", v: "v1" },
    { k: "a1934", v: "v1", r: "req-2" },
    { k: "q1967", v: "v1" },
    { k: "a1967", v: "v1", r: "req-3" }
  ];
  const caseRows = [];
  for (let i = 0; i < 16; i++) {
    const k = `a198${i}`;
    index.push({ k, v: "v1" });
    caseRows.push({
      k, v: "v1",
      inquiry: {
        inquiry_id: `case-inq-${i}`,
        case_id: "CASE-NERV-1426",
        status: "completed",
        answer: i === 13 ? "CASE-NERV-1426 QA 결과" : i === 14 ? "자동 PR 시작" : i === 15 ? "PR #1430 생성 완료" : `실행 단계 ${i}`,
        completed_at: `2026-12-31T09:${25 + i}:00+09:00`
      }
    });
  }

  // Dock closed during long absence -> >10 new entries reset started=false
  sandbox.dockOpen = false;
  sandbox.syncDockIndex({ private_session: "dock-u-op", dock_index: { [seat]: index } }, pref);
  const state = sandbox.dockPages.get(seat);

  // Verify syncDockIndex eagerly bound both q* and a* historyKeys from entry.r
  assert.equal(thread[0].historyKey, "q1890");
  assert.equal(thread[1].historyKey, "a1890");
  assert.equal(thread[2].historyKey, "q1934");
  assert.equal(thread[3].historyKey, "a1934");
  assert.equal(thread[4].historyKey, "q1967");
  assert.equal(thread[5].historyKey, "a1967");

  // 3) User re-opens dock and loads only the latest 10 rows (ending with PR #1430)
  sandbox.dockOpen = true;
  sandbox.insertDockPage(seat, state, caseRows.slice(-10), false);

  // PR #1430 MUST be the very last message, and all 3 past workspace Q/A pairs must precede the case records
  const texts = thread.map(m => m.text);
  assert.equal(texts[texts.length - 1], "PR #1430 생성 완료");
  assert.equal(texts[texts.length - 2], "자동 PR 시작");
  assert.equal(texts[texts.length - 3], "CASE-NERV-1426 QA 결과");
  assert.equal(texts[0], "#1401 완료 보류 관련 질문");
  assert.equal(texts[2], "조직 결합도 이슈 등록 요청");
  assert.equal(texts[4], "조직 결합도 이슈 등록 요청");
  assert.equal(thread.filter(m => m.text === "조직 결합도 이슈 등록 요청").length, 2, "identical wording separate requests must both be preserved");

  // DOM order must match thread order exactly
  assert.equal(box.children.length, thread.length);
  assert.equal(box.children[box.children.length - 1].textContent, "[assistant] PR #1430 생성 완료");

  // 4) Scrolling up to load older page containing q1967/a1967 must NOT duplicate existing messages and must preserve scroll anchor
  sandbox.dockPinnedToBottom = false;
  box.scrollTop = 120;
  const prevHeight = box.scrollHeight;
  sandbox.insertDockPage(seat, state, [
    { k: "q1967", v: "v1", inquiry: { inquiry_id: "inq-1967", request_id: "req-3", question: "조직 결합도 이슈 등록 요청", asked_at: "2026-12-31T09:09:50+09:00" } },
    { k: "a1967", v: "v1", inquiry: { inquiry_id: "inq-1967", request_id: "req-3", status: "completed", answer: "이슈 #1425 등록 완료", completed_at: "2026-12-31T09:09:56+09:00" } },
    ...caseRows.slice(0, 6)
  ], true);

  assert.equal(thread.filter(m => m.historyKey === "q1967").length, 1, "no duplicate q1967 after older page load");
  assert.equal(thread.filter(m => m.historyKey === "a1967").length, 1, "no duplicate a1967 after older page load");
  assert.equal(thread[thread.length - 1].text, "PR #1430 생성 완료");
  assert.equal(box.scrollTop, 120 + (box.scrollHeight - prevHeight), "scroll anchor must be preserved on older page load");
});

test("CASE-NERV-1431: split Q/A pages bind paired user historyKey and keep in-flight streaming turn at bottom", () => {
  const { sandbox } = createDockHarness();
  const seat = "core-system";
  const pref = { [seat]: "default" };
  const thread = sandbox.getDockMessages(seat);

  // Completed local Q/A whose dock_index entry has NO entry.r (simulates missing r or cross-session edge)
  const oldUser = { role: "user", requestId: "req-old", inquiryId: "inq-old", text: "과거 질문", createdAt: "2026-12-31T08:00:00+09:00" };
  const oldAsst = { role: "assistant", requestId: "req-old", inquiryId: "inq-old", text: "과거 답변", pending: false, createdAt: "2026-12-31T08:00:05+09:00" };
  // In-flight streaming question & pending answer
  const liveUser = { role: "user", requestId: "req-live", text: "지금 전송 중인 질문", createdAt: "2026-12-31T09:50:00+09:00" };
  const liveAsst = { role: "assistant", requestId: "req-live", text: "응답을 정리하는 중입니다...", pending: true };
  thread.push(oldUser, oldAsst, liveUser, liveAsst);

  const index = [
    { k: "qOLD", v: "v1" },
    { k: "aOLD", v: "v1" },
    { k: "aNEW", v: "v1" }
  ];
  sandbox.syncDockIndex({ private_session: "dock-u-op", dock_index: { [seat]: index } }, pref);
  const state = sandbox.dockPages.get(seat);

  // Only aOLD (question="") and aNEW arrive on the current page (qOLD is on an older page!)
  sandbox.insertDockPage(seat, state, [
    { k: "aOLD", v: "v1", inquiry: { inquiry_id: "inq-old", request_id: "req-old", question: "", status: "completed", answer: "과거 답변", completed_at: "2026-12-31T08:00:05+09:00" } },
    { k: "aNEW", v: "v1", inquiry: { inquiry_id: "inq-new", case_id: "CASE-NERV-1426", status: "completed", answer: "최신 PR 완료", completed_at: "2026-12-31T09:40:00+09:00" } }
  ], false);

  // Paired user message must have its historyKey bound to qOLD and appear BEFORE aOLD and aNEW
  assert.equal(oldUser.historyKey, "qOLD");
  assert.equal(oldAsst.historyKey, "aOLD");
  assert.deepEqual(
    Array.from(thread.map(m => m.text)),
    ["과거 질문", "과거 답변", "최신 PR 완료", "지금 전송 중인 질문", "응답을 정리하는 중입니다..."]
  );
});

test("CASE-NERV-1431: completed local question without historyKey yet anchors by timestamp before newer server record", () => {
  const { sandbox } = createDockHarness();
  const seat = "core-system";
  const pref = { [seat]: "default" };
  const thread = sandbox.getDockMessages(seat);

  // Completed local message whose historyKey hasn't appeared in dock_index yet
  thread.push(
    { role: "user", requestId: "req-early", text: "08시 질문", createdAt: "2026-12-31T08:00:00+09:00" },
    { role: "assistant", requestId: "req-early", text: "08시 답변", pending: false, createdAt: "2026-12-31T08:00:10+09:00" }
  );
  const index = [{ k: "aPR", v: "v1" }];
  sandbox.syncDockIndex({ private_session: "dock-u-op", dock_index: { [seat]: index } }, pref);
  const state = sandbox.dockPages.get(seat);
  sandbox.insertDockPage(seat, state, [
    { k: "aPR", v: "v1", inquiry: { inquiry_id: "inq-pr", case_id: "CASE-NERV-1426", status: "completed", answer: "09시 40분 PR 완료", completed_at: "2026-12-31T09:40:00+09:00" } }
  ], false);

  assert.deepEqual(Array.from(thread.map(m => m.text)), ["08시 질문", "08시 답변", "09시 40분 PR 완료"]);
});

test("CASE-NERV-1431: assembled console.js contains local key binding and server-rank sorting helpers", () => {
  const src = fs.readFileSync(CONSOLE_JS, "utf8");
  assert.match(src, /function bindDockLocalKeysFromIndex\(/);
  assert.match(src, /function sortDockThreadByServerRank\(/);
  assert.match(src, /function reconcileDockDomOrder\(/);
});
