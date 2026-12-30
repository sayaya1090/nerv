  function splitThinkingFromText(rawText, explicitThinking = "") {
    const chunks = [];
    if (explicitThinking && String(explicitThinking).trim()) {
      chunks.push(String(explicitThinking).trim());
    }
    let cleaned = String(rawText || "");
    cleaned = cleaned.replace(/<(think|thinking)>([\s\S]*?)<\/\1>/gi, (_, _tag, inner) => {
      if (inner && inner.trim()) chunks.push(inner.trim());
      return "";
    }).trim();
    return {
      thinking: chunks.join("\n\n").trim(),
      answer: cleaned || (chunks.length > 0 ? "" : String(rawText || ""))
    };
  }

  function createDockFold({kind, title, preview, bodyText, failed = false, running = false, cancelled = false, isMarkdown = false, renderBody = null, foldState = null, foldKey = ""}) {
    const det = document.createElement("details");
    det.className = "dock-fold";
    det.dataset.kind = kind;
    det.dataset.status = running ? "running" : (failed ? "failed" : (cancelled ? "cancelled" : "done"));
    const hasSaved = Boolean(foldState && foldKey && Object.prototype.hasOwnProperty.call(foldState, foldKey));
    const shouldOpen = hasSaved ? Boolean(foldState[foldKey]) : Boolean(failed);
    if (shouldOpen) det.open = true;
    let ready = false;
    det.addEventListener("toggle", () => {
      if (!ready) return;
      if (foldState && foldKey) {
        foldState[foldKey] = det.open;
      }
    });
    setTimeout(() => { ready = true; }, 0);

    const sum = document.createElement("summary");
    const mk = document.createElement("span");
    if (running) {
      mk.className = "dock-activity-spinner is-sm";
      mk.setAttribute("aria-hidden", "true");
    } else if (failed) {
      mk.className = "dock-mk fail";
      mk.setAttribute("aria-hidden", "true");
      const ic = typeof window !== "undefined" && window.__nervIcons?.svg("triangle-exclamation", { style: "solid", size: "xs" });
      if (ic) mk.append(ic);
      else mk.textContent = "!";
    } else if (cancelled) {
      mk.className = "dock-mk cancelled";
      mk.setAttribute("aria-hidden", "true");
      const ic = typeof window !== "undefined" && window.__nervIcons?.svg("ban", { style: "regular", size: "xs" });
      if (ic) mk.append(ic);
      else mk.textContent = "-";
    } else {
      mk.className = `dock-mk ${kind === "thinking" ? "think" : "ok"}`;
      mk.setAttribute("aria-hidden", "true");
      const ic = typeof window !== "undefined" && window.__nervIcons?.svg(kind === "thinking" ? "lightbulb" : "check", { style: kind === "thinking" ? "regular" : "solid", size: "xs" });
      if (ic) mk.append(ic);
      else mk.textContent = kind === "thinking" ? "*" : "+";
    }
    const titleEl = document.createElement("span");
    titleEl.className = "dock-fold-title";
    titleEl.textContent = title;
    sum.append(mk, titleEl);
    if (preview) {
      const prevEl = document.createElement("span");
      prevEl.className = "dock-fold-preview";
      prevEl.textContent = preview;
      sum.append(prevEl);
    }
    det.append(sum);

    const body = document.createElement("div");
    body.className = "dock-fold-body";
    if (typeof renderBody === "function") {
      renderBody(body);
    } else if (isMarkdown) {
      renderDockMarkdown(body, bodyText);
    } else {
      const pre = document.createElement("pre");
      const code = document.createElement("code");
      code.textContent = bodyText;
      pre.append(code);
      body.append(pre);
    }
    det.append(body);
    return det;
  }

  function createDockActivityGroup({entries, running = false, cancelled = false, foldState = null, foldKey = "", seatId = "", elapsedSec = 0, extraClass = "", counters = null}) {
    if (!Array.isArray(entries) || entries.length === 0) return null;
    const c = counters || {thinking: 0, tool: 0};

    let toolCount = 0;
    let failCount = 0;
    let cancelledCount = 0;
    let thinkingCount = 0;
    let subagentCount = 0;
    let harnessCount = 0;
    let hasRunningEntry = false;
    let latestLabel = "";
    const toolNames = [];

    for (const ent of entries) {
      if (!ent || !ent.kind) continue;
      if (ent.kind === "tool") {
        const tc = ent.tool || parseToolCallLine(ent.line);
        toolCount++;
        if (tc.failed) failCount++;
        if (tc.cancelled || tc.status === "cancelled") cancelledCount++;
        if (tc.running && !tc.cancelled && tc.status !== "cancelled") hasRunningEntry = true;
        if (tc.name && !toolNames.includes(tc.name)) toolNames.push(tc.name);
        latestLabel = tc.name || "tool";
      } else if (ent.kind === "thinking") {
        thinkingCount++;
        latestLabel = t("dock.thinkingTitle", "생각 과정");
      } else if (ent.kind === "subagent") {
        subagentCount++;
        if (ent.status === "fail") failCount++;
        if (ent.status === "cancelled") cancelledCount++;
        if (ent.status === "running") hasRunningEntry = true;
        latestLabel = ent.role || "subagent";
      } else if (ent.kind === "compaction") {
        harnessCount++;
        if (ent.cancelled) cancelledCount++;
        if (ent.active && !ent.cancelled) hasRunningEntry = true;
        latestLabel = t("dock.compacting", "컨텍스트 압축");
      } else if (ent.kind === "harness") {
        harnessCount++;
        latestLabel = ent.tag || "harness";
      }
    }

    const isRunning = Boolean(running || hasRunningEntry);
    const isCancelledGroup = !isRunning && failCount === 0 && (cancelledCount > 0 || Boolean(cancelled));
    const groupStatus = isRunning ? "running" : (failCount > 0 ? "failed" : (isCancelledGroup ? "cancelled" : "done"));

    const det = document.createElement("details");
    det.className = extraClass ? `dock-activity-group ${extraClass}` : "dock-activity-group";
    det.dataset.status = groupStatus;
    const hasSaved = Boolean(foldState && foldKey && Object.prototype.hasOwnProperty.call(foldState, foldKey));
    if (hasSaved && foldState[foldKey]) det.open = true;
    let ready = false;
    det.addEventListener("toggle", () => {
      if (!ready) return;
      if (foldState && foldKey) {
        foldState[foldKey] = det.open;
      }
    });
    setTimeout(() => { ready = true; }, 0);

    const sum = document.createElement("summary");
    sum.className = "dock-activity-summary";

    const mk = document.createElement("span");
    if (isRunning) {
      mk.className = "dock-activity-spinner";
      mk.setAttribute("aria-hidden", "true");
    } else if (groupStatus === "failed") {
      mk.className = "dock-mk fail";
      mk.setAttribute("aria-hidden", "true");
      const ic = typeof window !== "undefined" && window.__nervIcons?.svg("triangle-exclamation", { style: "solid", size: "xs" });
      if (ic) mk.append(ic);
      else mk.textContent = "!";
    } else if (groupStatus === "cancelled") {
      mk.className = "dock-mk cancelled";
      mk.setAttribute("aria-hidden", "true");
      const ic = typeof window !== "undefined" && window.__nervIcons?.svg("ban", { style: "regular", size: "xs" });
      if (ic) mk.append(ic);
      else mk.textContent = "-";
    } else {
      mk.className = "dock-mk ok";
      mk.setAttribute("aria-hidden", "true");
      const ic = typeof window !== "undefined" && window.__nervIcons?.svg("check", { style: "solid", size: "xs" });
      if (ic) mk.append(ic);
      else mk.textContent = "+";
    }

    const countParts = [];
    if (toolCount > 0) {
      countParts.push(failCount > 0 && !isRunning
        ? `${t("dock.activity.tools", "도구")} ${toolCount}${t("dock.activity.times", "회")} (${t("dock.activity.failed", "실패")} ${failCount})`
        : `${t("dock.activity.tools", "도구")} ${toolCount}${t("dock.activity.times", "회")}`);
    }
    if (thinkingCount > 0) {
      countParts.push(`${t("dock.activity.thinking", "생각")} ${thinkingCount}${t("dock.activity.times", "회")}`);
    }
    if (subagentCount > 0) {
      countParts.push(`${t("dock.activity.subagent", "서브에이전트")} ${subagentCount}${t("dock.activity.times", "회")}`);
    }
    if (harnessCount > 0) {
      countParts.push(`${t("dock.activity.harness", "개입")} ${harnessCount}${t("dock.activity.times", "회")}`);
    }

    const titleEl = document.createElement("span");
    titleEl.className = "dock-activity-title";
    if (isRunning) {
      titleEl.textContent = latestLabel
        ? `${t("dock.activity.working", "작업 중")} · ${latestLabel}`
        : t("dock.activity.working", "작업 중");
    } else if (groupStatus === "cancelled") {
      titleEl.textContent = countParts.length > 0
        ? `${t("dock.activity.cancelled", "작업 중단됨")} · ${countParts.join(" · ")}`
        : t("dock.activity.cancelled", "작업 중단됨");
    } else {
      titleEl.textContent = countParts.join(" · ") || t("dock.activity.completed", "작업 완료");
    }

    const metaParts = [];
    if (isRunning && countParts.length > 0) {
      metaParts.push(countParts.join(" · "));
    } else if (!isRunning && toolNames.length > 0) {
      const preview = toolNames.slice(0, 3).join(", ") + (toolNames.length > 3 ? " …" : "");
      metaParts.push(preview);
    }
    if (elapsedSec > 0) {
      metaParts.push(`${elapsedSec.toFixed(1)}s`);
    }

    sum.append(mk, titleEl);
    if (metaParts.length > 0) {
      const metaEl = document.createElement("span");
      metaEl.className = "dock-activity-meta";
      metaEl.textContent = metaParts.join(" · ");
      sum.append(metaEl);
    }
    const chev = document.createElement("span");
    chev.className = "dock-activity-chevron";
    chev.setAttribute("aria-hidden", "true");
    chev.textContent = "▸";
    sum.append(chev);
    det.append(sum);

    const body = document.createElement("div");
    body.className = "dock-activity-body";
    for (const ent of entries) {
      if (!ent || !ent.kind) continue;
      if (ent.kind === "thinking") {
        const firstLine = String(ent.text || "").split("\n").map(s => s.trim()).find(Boolean) || "";
        const prev = firstLine.length > 68 ? firstLine.slice(0, 67) + "…" : firstLine;
        body.append(createDockFold({
          kind: "thinking",
          title: t("dock.thinkingTitle", "생각 과정"),
          preview: prev,
          bodyText: ent.text,
          isMarkdown: true,
          foldState,
          foldKey: `thinking:${c.thinking++}`
        }));
      } else if (ent.kind === "tool") {
        const tc = ent.tool || parseToolCallLine(ent.line);
        const isCancelledTool = Boolean(tc.cancelled || tc.status === "cancelled");
        const isRunningTool = Boolean(tc.running && !isCancelledTool);
        const previewSrc = summarizeToolArgsPreview(tc.args) || tc.out || "";
        const preview = previewSrc.length > 68 ? previewSrc.slice(0, 67) + "…" : previewSrc;
        body.append(createDockFold({
          kind: tc.failed ? "failed" : (isRunningTool ? "running" : (isCancelledTool ? "cancelled" : "tool")),
          title: tc.name,
          preview,
          failed: tc.failed,
          running: isRunningTool,
          cancelled: isCancelledTool,
          renderBody: (bodyEl) => {
            if (tc.args) renderMdToolArgs(bodyEl, tc.args);
            if (tc.out) {
              const resEl = document.createElement("pre");
              resEl.className = "md-tool-args";
              resEl.textContent = tc.out;
              bodyEl.append(resEl);
            }
            if (!tc.args && !tc.out) {
              const rawEl = document.createElement("pre");
              rawEl.className = "md-tool-args";
              rawEl.textContent = tc.raw;
              bodyEl.append(rawEl);
            }
          },
          foldState,
          foldKey: `tool:${c.tool++}`
        }));
      } else if (ent.kind === "compaction") {
        const isActiveCompaction = Boolean(ent.active && isRunning && !ent.cancelled);
        if (typeof renderDockCompactionCard === "function") {
          body.append(renderDockCompactionCard(isActiveCompaction, ent.detail || "", seatId));
        } else {
          const row = document.createElement("div");
          row.className = "dock-harness-row";
          const ic = typeof window !== "undefined" && window.__nervIcons?.svg(isActiveCompaction ? "bolt" : "circle-check", { style: "solid", size: "xs" });
          if (ic) row.append(ic, document.createTextNode(" "));
          row.append(document.createTextNode(`${isActiveCompaction ? t("dock.compacting", "컨텍스트 압축 중") : t("dock.compacted", "컨텍스트 압축 완료")}${ent.detail ? " · " + ent.detail : ""}`));
          body.append(row);
        }
      } else if (ent.kind === "subagent") {
        const row = document.createElement("div");
        const st = ent.status === "fail"
          ? "fail"
          : (ent.status === "cancelled" ? "cancelled" : (ent.status === "done" ? "done" : "running"));
        row.className = `dock-subagent-row is-${st}`;
        const badge = document.createElement("span");
        badge.className = "dock-subagent-badge";
        badge.textContent = st === "fail"
          ? t("dock.subagentFail", "서브에이전트 실패")
          : (st === "cancelled"
            ? t("dock.subagentCancelled", "서브에이전트 중단")
            : (st === "done" ? t("dock.subagentDone", "서브에이전트 완료") : t("dock.subagentRunning", "서브에이전트 실행")));
        const roleEl = document.createElement("strong");
        roleEl.className = "dock-subagent-role";
        roleEl.textContent = ent.role || "subagent";
        row.append(badge, roleEl);
        if (ent.detail) {
          const detEl = document.createElement("span");
          detEl.className = "dock-subagent-detail";
          detEl.textContent = ent.detail;
          row.append(detEl);
        }
        body.append(row);
      } else if (ent.kind === "harness") {
        const row = document.createElement("div");
        row.className = "dock-harness-row";
        const badge = document.createElement("span");
        badge.className = "dock-harness-badge";
        badge.textContent = ent.tag || "harness";
        row.append(badge);
        if (ent.detail) {
          const detEl = document.createElement("span");
          detEl.className = "dock-harness-detail";
          detEl.textContent = ent.detail;
          row.append(detEl);
        }
        body.append(row);
      }
    }
    det.append(body);
    return det;
  }

  function parseToolCallLine(line) {
    const raw = String(line || "").trim();
    const failed = raw.startsWith("[tool:fail] ");
    const running = raw.startsWith("[tool:start] ");
    const isCmd = /^\[cmd\]\s*/i.test(raw);
    const cleaned = raw.replace(/^\[(tool:start|tool:done|tool:fail|tool|cmd)\]\s*/i, "");
    let arrowIdx = -1;
    if (!isCmd) {
      let depth = 0;
      let inDoubleQuote = false;
      let escaped = false;
      for (let i = 0; i < cleaned.length; i++) {
        const ch = cleaned[i];
        if (inDoubleQuote) {
          if (escaped) {
            escaped = false;
          } else if (ch === "\\") {
            escaped = true;
          } else if (ch === "\"") {
            inDoubleQuote = false;
          }
          continue;
        }
        if (ch === "\"") {
          inDoubleQuote = true;
          continue;
        }
        if (ch === "{" || ch === "[") {
          depth++;
          continue;
        }
        if (ch === "}" || ch === "]") {
          if (depth > 0) depth--;
          continue;
        }
        if (depth === 0 && cleaned.startsWith(" => ", i)) {
          arrowIdx = i;
          break;
        }
      }
    }
    const left = arrowIdx >= 0 ? cleaned.slice(0, arrowIdx).trim() : cleaned;
    const out = arrowIdx >= 0 ? cleaned.slice(arrowIdx + 4).trim() : "";
    const pipeIdx = left.indexOf(" | ");
    let name = left;
    let args = "";
    if (pipeIdx > 0) {
      name = left.slice(0, pipeIdx).trim();
      args = left.slice(pipeIdx + 3).trim();
    } else {
      const spaceIdx = left.indexOf(" ");
      if (spaceIdx > 0) {
        name = left.slice(0, spaceIdx).trim();
        args = left.slice(spaceIdx + 1).trim();
      }
    }
    let callId = "";
    const hashIdx = name.indexOf("#");
    if (hashIdx >= 0 && (running || failed || raw.startsWith("[tool:done] "))) {
      const afterHash = name.slice(hashIdx + 1);
      const sp = afterHash.indexOf(" ");
      callId = (sp >= 0 ? afterHash.slice(0, sp) : afterHash).trim();
      const trailing = sp >= 0 ? afterHash.slice(sp).trim() : "";
      name = (name.slice(0, hashIdx).trim() + (trailing ? " " + trailing : "")).trim();
    }
    const status = failed ? "fail" : (running ? "running" : "done");
    return {name: name || (callId ? "" : "tool"), callId, args, out, status, failed, running, raw};
  }

  function summarizeToolArgsPreview(rawArgs) {
    const trimmed = String(rawArgs || "").trim();
    if (!trimmed) return "";
    if (trimmed.startsWith("{") && trimmed.endsWith("}")) {
      try {
        const parsed = JSON.parse(trimmed);
        if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
          const priority = ["path", "Path", "file_path", "filePath", "command", "CommandLine", "cmd", "query", "pattern", "url", "case_id", "artifact_uri", "release_id", "toolSummary"];
          for (const key of priority) {
            if (Object.prototype.hasOwnProperty.call(parsed, key) && parsed[key] != null && String(parsed[key]).trim() !== "") {
              const v = typeof parsed[key] === "string" ? parsed[key] : JSON.stringify(parsed[key]);
              return `${key}: ${v}`;
            }
          }
          const keys = Object.keys(parsed);
          if (keys.length > 0) {
            const firstKey = keys[0];
            const v = typeof parsed[firstKey] === "string" ? parsed[firstKey] : JSON.stringify(parsed[firstKey]);
            return `${firstKey}: ${v}`;
          }
        }
      } catch {}
    }
    return trimmed;
  }

  function fmtCompactTok(n) {
    const v = Math.max(0, Math.round(Number(n) || 0));
    if (v >= 1000000) return `${(v / 1000000).toFixed(1).replace(/\.0$/, "")}M`;
    if (v >= 100000) return `${Math.round(v / 1000)}k`;
    if (v >= 10000) return `${(v / 1000).toFixed(1).replace(/\.0$/, "")}k`;
    if (v >= 1000) return `${(v / 1000).toFixed(1)}k`;
    return v.toLocaleString();
  }

  function formatUsageInfo(u) {
    if (!u || typeof u !== "object") return {label: "", tooltip: ""};
    const inp = Number(u.input_tokens || u.prompt_tokens || 0);
    const read = Number(u.read_tokens || u.cache_read_tokens || 0);
    const out = Number(u.output_tokens || u.completion_tokens || 0);
    const lastIn = Number(u.last_input_tokens || 0);
    if (!inp && !out && !lastIn) return {label: "", tooltip: ""};

    const uncached = Math.max(0, inp - read);
    const cachePct = inp > 0 && read > 0 ? Math.round((read / inp) * 100) : 0;

    const parts = [];
    if (lastIn > 0) {
      parts.push(t("dock.usage.context", "컨텍스트 {n}", {n: fmtCompactTok(lastIn)}));
      if (out > 0) parts.push(t("dock.usage.output", "출력 {n}", {n: fmtCompactTok(out)}));
      if (cachePct > 0) parts.push(t("dock.usage.cache", "캐시 {pct}%", {pct: cachePct}));
    } else {
      if (inp > 0) parts.push(t("dock.usage.totalInput", "누적 입력 {n}", {n: fmtCompactTok(inp)}));
      if (out > 0) parts.push(t("dock.usage.output", "출력 {n}", {n: fmtCompactTok(out)}));
      if (cachePct > 0) parts.push(t("dock.usage.cache", "캐시 {pct}%", {pct: cachePct}));
    }

    const tip = [];
    if (lastIn > 0) tip.push(t("dock.usage.tipContext", "현재 컨텍스트(마지막 스텝): {n} tok", {n: lastIn.toLocaleString()}));
    if (out > 0) tip.push(t("dock.usage.tipOutput", "응답 출력: {n} tok", {n: out.toLocaleString()}));
    if (inp > 0 && (lastIn === 0 || inp > lastIn)) {
      tip.push(t("dock.usage.tipTotalInput", "이번 턴 누적 입력(스텝 합계): {n} tok", {n: inp.toLocaleString()}));
    }
    if (read > 0) {
      tip.push(t("dock.usage.tipCacheRead", "캐시 재사용: {n} tok ({pct}%)", {n: read.toLocaleString(), pct: cachePct}));
      tip.push(t("dock.usage.tipUncached", "비캐시 신규 입력(누적): {n} tok", {n: uncached.toLocaleString()}));
    }
    return {label: parts.join(" / "), tooltip: tip.join("\n")};
  }

  function syncDockSeatUnreadBadges() {
    const sel = $("dock-seat");
    if (!sel || typeof sel.querySelectorAll !== "function") return;
    const opts = Array.from(sel.querySelectorAll("md-select-option"));
    let otherUnread = 0;
    for (const opt of opts) {
      const seatId = opt.getAttribute("value") || "";
      const count = Math.max(0, Math.floor(Number(dockUnreadBySeat[seatId] || 0)));
      if (seatId && seatId !== dockSeatId) otherUnread += count;
      const baseLabel = (opt.getAttribute("display-text") || opt.querySelector?.('[slot="headline"]')?.textContent || "").trim();
      let badgeEl = opt.querySelector(".dock-seat-unread-badge");
      if (count > 0) {
        const badgeText = formatDockUnreadCount(count);
        if (!badgeEl) {
          badgeEl = document.createElement("span");
          badgeEl.setAttribute("slot", "end");
          badgeEl.className = "dock-seat-unread-badge";
          badgeEl.setAttribute("aria-hidden", "true");
          opt.append(badgeEl);
        }
        badgeEl.textContent = badgeText;
        badgeEl.hidden = false;
        if (badgeEl.dataset) badgeEl.dataset.unreadCount = String(count);
        const ariaLabel = t("dock.seatUnreadOptionAria", "{companion}, 읽지 않은 메시지 {count}건", {companion: baseLabel || seatId, count: badgeText});
        opt.setAttribute("aria-label", ariaLabel);
        opt.title = ariaLabel;
      } else {
        if (badgeEl) badgeEl.remove();
        opt.removeAttribute("aria-label");
        if (baseLabel) opt.title = baseLabel;
      }
      if (baseLabel) {
        if (opt.getAttribute("display-text") !== baseLabel) opt.setAttribute("display-text", baseLabel);
        if ("displayText" in opt && opt.displayText !== baseLabel) {
          try { opt.displayText = baseLabel; } catch {}
        }
      }
    }
    const otherText = formatDockUnreadCount(otherUnread);
    sel.classList.toggle("has-unread-others", otherUnread > 0);
    if (otherUnread > 0) {
      sel.setAttribute("data-other-unread", otherText);
      sel.setAttribute("aria-label", t("dock.selectSeatUnread", "대화할 에이전트 선택 (다른 컴패니언 미읽음 {count}건)", {count: otherText}));
    } else {
      sel.removeAttribute("data-other-unread");
      sel.setAttribute("aria-label", t("dock.selectSeat", "대화할 에이전트 선택"));
    }
  }

  function updateDockHeaderCounts() {
    const badge = $("dock-badge");
    const count = $("dock-drawer-count");
    const messages = getDockMessages();
    if (dockOpen) markDockSeatRead(dockSeatId);
    if (badge) {
      const unread = totalUnreadDockCount();
      badge.textContent = formatDockUnreadCount(unread) || "0";
      badge.hidden = unread === 0;
    }
    syncDockSeatUnreadBadges();
    if (count) count.textContent = String(messages.length);
  }

  function classifyDockAskFailure(err, stoppedByUser) {
    if (stoppedByUser) {
      return {
        status: "cancelled",
        error: false,
        recoverable: false,
        text: t("dock.stopped", "사용자에 의해 실행이 중단되었습니다.")
      };
    }
    const msg = String(err?.message || "");
    if (err?.name === "AbortError" || /failed to fetch|networkerror|load failed|network request failed|connection reset|econnreset|\beof\b/i.test(msg)) {
      return {
        status: "interrupted",
        error: false,
        recoverable: true,
        text: t("dock.interrupted", "서버 재시작 또는 연결 끊김으로 응답이 중단되었습니다. 다시 시도해 주세요.")
      };
    }
    return {
      status: "",
      error: true,
      recoverable: false,
      text: msg || t("dock.loadFailed", "에이전트 응답을 불러오지 못했습니다.")
    };
  }

