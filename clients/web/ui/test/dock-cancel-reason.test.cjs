"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const consolePath = path.resolve(__dirname, "../shell-ui/src/main/webapp/console.js");
const src = fs.readFileSync(consolePath, "utf8");

function extractFunction(name) {
  const sig = `  function ${name}(`;
  const start = src.indexOf(sig);
  assert(start > 0, `function ${name} not found in console.js`);
  let depth = 0;
  let inBrace = false;
  for (let i = start; i < src.length; i++) {
    const ch = src[i];
    if (ch === "{") {
      depth++;
      inBrace = true;
    } else if (ch === "}") {
      depth--;
      if (inBrace && depth === 0) {
        return src.slice(start, i + 1);
      }
    }
  }
  throw new Error(`unterminated function ${name}`);
}

const classifyDockAskFailure = new Function(
  "t",
  `${extractFunction("classifyDockAskFailure")}\nreturn classifyDockAskFailure;`
)((_key, fallback) => fallback);

test("classifyDockAskFailure distinguishes user stop vs AbortError/network disconnect vs generic error", () => {
  const userStopped = classifyDockAskFailure(Object.assign(new Error("aborted"), { name: "AbortError" }), true);
  assert.equal(userStopped.status, "cancelled");
  assert.equal(userStopped.error, false);
  assert.match(userStopped.text, /사용자에 의해/);

  const abortWithoutStop = classifyDockAskFailure(Object.assign(new Error("aborted"), { name: "AbortError" }), false);
  assert.equal(abortWithoutStop.status, "interrupted");
  assert.equal(abortWithoutStop.error, false);
  assert.match(abortWithoutStop.text, /서버 재시작 또는 연결 끊김/);

  const networkDrop = classifyDockAskFailure(new TypeError("Failed to fetch"), false);
  assert.equal(networkDrop.status, "interrupted");
  assert.equal(networkDrop.error, false);
  assert.match(networkDrop.text, /서버 재시작 또는 연결 끊김/);

  const serverErr = classifyDockAskFailure(new Error("internal error"), false);
  assert.equal(serverErr.status, "");
  assert.equal(serverErr.error, true);
  assert.equal(serverErr.text, "internal error");
});
