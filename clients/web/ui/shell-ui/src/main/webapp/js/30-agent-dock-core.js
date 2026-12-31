  let dockSeatId = "";
  let pendingDockSeatTarget = "";
  let dockSeats = [];
  let dockMessagesBySeat = Object.create(null);
  let dockSessionBySeat = Object.create(null);
  let dockPrivateSession = "";
  let dockPrivateSelected = false;
  let dockCaseBindings = new Map();
  const dockUnknownTailRefreshedIds = new Set();
  let dockUnreadBySeat = Object.create(null);
  let dockOpen = false;
  let dockFocused = null;
  let dockLastChange = null;
  let dockCaseRuns = [];
  let dockDestination = null;
  let dockPinnedDestination = null;
  let dockSteerSubmission = null;

  // CASE-NERV-631: Unified RxJS state streams for Agent Dock (open, target seat/session/conversation, busy)
  const dockHasRx = typeof rx !== "undefined" && rx && typeof rx.BehaviorSubject === "function";
  const dockOpen$ = dockHasRx ? new rx.BehaviorSubject(false) : null;
  const dockTarget$ = dockHasRx ? new rx.BehaviorSubject({ seatId: "", sessionId: "", conversation: "private" }) : null;
  const dockBusy$ = dockHasRx ? new rx.BehaviorSubject(false) : null;
  const dockState$ = (dockHasRx && typeof rx.combineLatest === "function")
    ? rx.combineLatest([dockOpen$, dockTarget$, dockBusy$]).pipe(
        rx.map(([open, target, busy]) => ({
          open: Boolean(open),
          seatId: target.seatId || "",
          sessionId: target.sessionId || "",
          conversation: target.conversation || "private",
          busy: Boolean(busy)
        }))
      )
    : null;
  if (dockState$ && typeof window !== "undefined") {
    window.__nerv_dock_open$ = dockOpen$;
    window.__nerv_dock_target$ = dockTarget$;
    window.__nerv_dock_busy$ = dockBusy$;
    window.__nerv_dock_state$ = dockState$;
  }

  function currentDockConversation() {
    const active = dockDestination ?? dockPinnedDestination;
    if (typeof active === "string" && active.startsWith("case:")) return "case";
    if (active === "workspace") return "workspace";
    if (dockPrivateSelected || active === "chat") return "private";
    return dockPrivateSession ? "private" : "workspace";
  }

  function emitDockTarget(patch) {
    if (!dockTarget$) return;
    const seatId = patch && "seatId" in patch ? String(patch.seatId || "") : String(dockSeatId || "");
    const sessionId = patch && "sessionId" in patch
      ? String(patch.sessionId || "")
      : String((dockPrivateSelected && dockPrivateSession) ? dockPrivateSession : (dockSessionBySeat[seatId] || ""));
    const conversation = patch && "conversation" in patch
      ? String(patch.conversation || "private")
      : currentDockConversation();
    const prev = dockTarget$.getValue();
    if (!prev || prev.seatId !== seatId || prev.sessionId !== sessionId || prev.conversation !== conversation) {
      dockTarget$.next({ seatId, sessionId, conversation });
    }
  }

  function emitDockBusy(explicitBusy) {
    if (!dockBusy$) return;
    const busy = typeof explicitBusy === "boolean"
      ? explicitBusy
      : Boolean((typeof findDockStoppableMsg === "function" && findDockStoppableMsg(dockSeatId)) || dockSteerSubmission);
    if (dockBusy$.getValue() !== busy) dockBusy$.next(busy);
  }

  // CASE-NERV-478: Terminal-style ArrowUp/ArrowDown input history for #dock-input
  function createDockInputHistory(storage = (typeof localStorage !== "undefined" ? localStorage : null), maxEntries = 50) {
    let cursor = -1;
    let draft = "";
    let activeKey = "";
    const storageKey = key => "nerv.dock.history." + String(key || "global");
    const load = key => {
      if (!storage || typeof storage.getItem !== "function") return [];
      try {
        const raw = storage.getItem(storageKey(key));
        const parsed = raw ? JSON.parse(raw) : [];
        return Array.isArray(parsed) ? parsed.filter(v => typeof v === "string" && v.trim()) : [];
      } catch { return []; }
    };
    const save = (key, list) => {
      if (!storage || typeof storage.setItem !== "function") return;
      try { storage.setItem(storageKey(key), JSON.stringify(list)); } catch {}
    };
    const isOnFirstLine = (val, selStart, selEnd) => selStart === selEnd && !String(val || "").slice(0, selStart).includes("\n");
    const isOnLastLine = (val, selStart, selEnd) => selStart === selEnd && !String(val || "").slice(selEnd).includes("\n");
    return {
      push(key, text) {
        const clean = String(text || "").trim();
        if (!clean) return;
        const list = load(key);
        if (list[list.length - 1] !== clean) {
          list.push(clean);
          while (list.length > maxEntries) list.shift();
          save(key, list);
        }
        cursor = -1;
        draft = "";
        activeKey = key;
      },
      navigate(key, direction, currentValue, selStart, selEnd) {
        const val = String(currentValue || "");
        const list = load(key);
        if (!list.length) return null;
        if (activeKey !== key) { cursor = -1; draft = ""; activeKey = key; }
        if (direction === "up") {
          if (val && !isOnFirstLine(val, selStart, selEnd)) return null;
          if (cursor === -1) {
            draft = val;
            cursor = list.length - 1;
          } else if (cursor > 0) {
            cursor--;
          }
          return list[cursor];
        }
        if (direction === "down") {
          if (cursor === -1) return null;
          if (val && !isOnLastLine(val, selStart, selEnd)) return null;
          if (cursor < list.length - 1) {
            cursor++;
            return list[cursor];
          }
          cursor = -1;
          const restored = draft;
          draft = "";
          return restored;
        }
        return null;
      },
      reset() {
        cursor = -1;
        draft = "";
      },
      list(key) { return load(key); }
    };
  }
  const dockInputHistory = createDockInputHistory();
  function dockHistoryKey() {
    return [workspaceID || "node", dockSeatId || "default"].join(":");
  }

  function formatDockUnreadCount(count) {
    const n = Math.max(0, Math.floor(Number(count) || 0));
    if (n <= 0) return "";
    return n > 99 ? "99+" : String(n);
  }

  function totalUnreadDockCount() {
    let total = 0;
    for (const k of Object.keys(dockUnreadBySeat)) {
      total += Math.max(0, Number(dockUnreadBySeat[k] || 0));
    }
    return total;
  }

  function markDockSeatRead(seatId = dockSeatId) {
    if (!seatId) return;
    if (dockUnreadBySeat[seatId]) {
      dockUnreadBySeat[seatId] = 0;
    }
  }

  function getDockMessages(seatId = dockSeatId) {
    if (!seatId) return [];
    if (!Array.isArray(dockMessagesBySeat[seatId])) {
      dockMessagesBySeat[seatId] = [];
    }
    return dockMessagesBySeat[seatId];
  }

  function parseStoredDockQuestion(raw) {
    const text = String(raw || "").trim();
    const marker = "\n\n[사용자 요청]\n";
    const idx = text.indexOf(marker);
    if (idx === -1) return {text, contextLabel: ""};
    const header = text.slice(0, idx);
    const body = text.slice(idx + marker.length).trim();
    const focusMatch = header.match(/가리키는 항목:\s*([^|\n]+)/);
    const pageMatch = header.match(/현재 화면:\s*([^(\n|]+)/);
    const contextLabel = (focusMatch?.[1] || pageMatch?.[1] || "").trim();
    return {text: body || text, contextLabel};
  }

  function hydrateDockSeatHistory(inquiriesMap, preferredSessions, incremental = false, paged = false) {
    if (!inquiriesMap || typeof inquiriesMap !== "object") return;
    let unreadChanged = false;
    for (const s of dockSeats) {
      const id = s.seat_id;
      const thread = getDockMessages(id);
      const targetSession = dockSessionBySeat[id] || preferredSessions?.[id];
      const items = paged ? (inquiriesMap[id] || []) : (inquiriesMap[id] || []).filter(it => it && (it.case_id || (targetSession && it.session_id === targetSession) || (dockPrivateSession && it.session_id === dockPrivateSession) || (it.request_id && it.session_id?.startsWith(targetSession + "-"))));
      for (const inq of items.slice(-20)) {
        if (!inq.inquiry_id) continue;
        const isMidTurnReply = inq.source === "reply_operator" || inq.source === "in_flight_chat" || inq.source === "steering_queued";
        const matches = m => paged && m.historyKey ? m.historyKey === inq.historyKey : m.inquiryId === inq.inquiry_id ||
          (inq.request_id && m.requestId === inq.request_id) ||
          (!isMidTurnReply && inq.run_id && m.liveRunId === inq.run_id);
        const user = paged && !inq.question ? null : thread.find(m => m.role === "user" && matches(m));
        if (!user && paged && !inq.question && typeof inq.historyKey === "string" && inq.historyKey.startsWith("a")) {
          const pairedQKey = "q" + inq.historyKey.slice(1);
          const pageState = typeof dockPages !== "undefined" ? dockPages.get(id) : null;
          if (pageState?.rank?.has(pairedQKey)) {
            const pairedUser = thread.find(m => m.role === "user" && !m.historyKey && matches(m));
            if (pairedUser) {
              pairedUser.historyKey = pairedQKey;
              pairedUser.completedRunId = inq.run_id || pairedUser.completedRunId;
              if (!pairedUser.inquiryId) pairedUser.inquiryId = inq.inquiry_id;
              if (!pairedUser.createdAt && (inq.created_at || inq.asked_at)) {
                pairedUser.createdAt = inq.created_at || inq.asked_at;
              }
            }
          }
        }
        if (user) {
          if (paged) {
            user.historyKey = inq.historyKey;
            user.completedRunId = inq.run_id;
          }
          if (!user.inquiryId) user.inquiryId = inq.inquiry_id;
          if (!user.createdAt && (inq.created_at || inq.asked_at)) {
            user.createdAt = inq.created_at || inq.asked_at;
          }
          if (user.liveRunId && inq.run_id && user.liveRunId === inq.run_id) user.liveRunId = "";
          if (inq.steering_status && user.steeringStatus !== inq.steering_status) {
            user.steeringStatus = inq.steering_status;
            replaceDockMessage(id, user);
          }
        }
        const audience = dockPrivateSession && !inq.case_id ? (inq.session_id === dockPrivateSession ? t("dock.privateMode","개인 대화") : t("dock.shared","워크스페이스 대화")) : "";
        const question = inq.case_id ? {text:inq.question} : parseStoredDockQuestion(inq.question);
        if (paged && user && question.text && question.text !== user.text) {
          user.text = question.text;
          user._historyDirty = true;
        }
        if (!user && question.text) {
          const msg = {
            role:"user", historyKey:inq.historyKey, completedRunId:inq.run_id,
            inquiryId:inq.inquiry_id,
            steeringStatus:inq.steering_status,
            text:question.text,
            contextLabel:[audience,question.contextLabel || inq.case_id].filter(Boolean).join(" · "),
            createdAt:inq.created_at || inq.asked_at || inq.updated_at || ""
          };
          const response = thread.find(m => m.role === "assistant" && matches(m));
          if (response) thread.splice(thread.indexOf(response), 0, msg);
          else thread.push(msg);
          if (!paged) appendDockMessage(id, msg, response);
        }
        // Live output belongs to active_runs. Its matching history entry can precede the final answer.
        if (inq.status === "running" || !(inq.answer || inq.error)) continue;
        let msg = thread.find(m => m.role === "assistant" && matches(m));
        if (paged && msg) msg.historyKey = inq.historyKey;
        const nextReplayCount = Array.isArray(inq.replay_ui_commands) ? inq.replay_ui_commands.length : 0;
        const curReplayCount = Array.isArray(msg?.replayUiCommands) ? msg.replayUiCommands.length : 0;
        if (!paged && msg && !msg.pending && msg.inquiryId === inq.inquiry_id &&
            msg.archiveBytes === inq.archive_bytes && msg.preview === (inq.error || inq.answer) && msg.status === inq.status &&
            curReplayCount === nextReplayCount) continue;
        const fresh = !msg;
        const wasPending = Boolean(msg && msg.pending);
        if (fresh) { msg = {role:"assistant"}; thread.push(msg); }
        Object.assign(msg, {
          seatId:id, seatLabel:s.display_name || s.name || id, inquiryId:inq.inquiry_id, historyKey:inq.historyKey, status:inq.status,
          zone:inq.zone || s.zone || "", workspaceId:inq.workspace_id || "",
          text:inq.error || inq.answer, preview:inq.error || inq.answer, pending:false, liveRunId:"",
          createdAt:inq.completed_at || inq.answered_at || inq.updated_at || inq.created_at || msg.createdAt || new Date().toISOString(),
          _reconnecting:false, _reconnectMisses:0,
          caseId:inq.case_id, outputId:inq.output_id, archiveBytes:inq.archive_bytes, reportTruncated:inq.report_truncated, completedRunId:inq.run_id, thinking:inq.thinking || msg.thinking || "",
          toolCalls:inq.tool_calls || msg.toolCalls || [],
          streamBlocks:Array.isArray(inq.stream_blocks) && inq.stream_blocks.length > 0 ? inq.stream_blocks : null,
          uiCommands:inq.ui_commands || [],
          replayUiCommands:Array.isArray(inq.replay_ui_commands) ? inq.replay_ui_commands : [],
          replayContextPath:inq.replay_context_path || "",
          changeSummary:inq.change_summary || "", changeTarget:inq.change_target || "", changePath:inq.change_path || "",
          cacheUsage:inq.cache_usage || msg.cacheUsage, error:Boolean(inq.error)
        });
        if (paged) msg._historyDirty = true;
        else if (fresh) appendDockMessage(id, msg);
        else replaceDockMessage(id, msg);
        if (incremental && wasPending && dockSeatId === id && Array.isArray(msg.uiCommands) && msg.uiCommands.length > 0) {
          maybeExecuteDockUICommands(msg, "");
        }
        if (!paged && incremental && !msg.requestId && (!dockOpen || dockSeatId !== id)) {
          dockUnreadBySeat[id] = (dockUnreadBySeat[id] || 0) + 1;
          unreadChanged = true;
        }
      }
    }
    if (unreadChanged && typeof updateDockHeaderCounts === "function") {
      updateDockHeaderCounts();
    }
  }

  function parseLiveRunStream(rawOutput) {
    const toolCalls = [];
    const thinkingLines = [];
    const textLines = [];
    const blocks = [];
    let curKind = "";
    let curBuf = [];
    let curToolItems = [];
    const runningByCallId = new Map();
    const allToolItems = [];

    const parseToolInline = (raw) => {
      const isStart = raw.startsWith("[tool:start] ");
      const isDone = raw.startsWith("[tool:done] ");
      const failed = raw.startsWith("[tool:fail] ");
      const isCmd = /^\[cmd\]\s*/i.test(raw);
      const status = isStart ? "running" : (failed ? "fail" : "done");
      const cleaned = raw.replace(/^\[(tool:start|tool:done|tool:fail|tool|cmd)\]\s*/i, "");
      let arrowIdx = -1;
      if (!isCmd) {
        let depth = 0, inQ = false, esc = false;
        for (let i = 0; i < cleaned.length; i++) {
          const ch = cleaned[i];
          if (inQ) {
            if (esc) esc = false;
            else if (ch === "\\") esc = true;
            else if (ch === "\"") inQ = false;
            continue;
          }
          if (ch === "\"") { inQ = true; continue; }
          if (ch === "{" || ch === "[") { depth++; continue; }
          if (ch === "}" || ch === "]") { if (depth > 0) depth--; continue; }
          if (depth === 0 && cleaned.startsWith(" => ", i)) { arrowIdx = i; break; }
        }
      }
      const left = arrowIdx >= 0 ? cleaned.slice(0, arrowIdx).trim() : cleaned;
      const out = arrowIdx >= 0 ? cleaned.slice(arrowIdx + 4).trim() : "";
      const pipeIdx = left.indexOf(" | ");
      let name = left, args = "", duration = "", callId = "";
      if (pipeIdx > 0) {
        name = left.slice(0, pipeIdx).trim();
        args = left.slice(pipeIdx + 3).trim();
      } else {
        if (!isCmd && (isDone || failed)) {
          const durMatch = name.match(/\s+\((\d+(?:\.\d+)?(?:ms|s)|\d+m\d{2}s)\)\s*$/);
          if (durMatch) {
            duration = durMatch[1];
            name = name.slice(0, durMatch.index).trim();
          }
        }
        const sp = name.indexOf(" ");
        if (sp > 0 && !/^\(exit\s+\d+\)$/.test(name.slice(sp + 1).trim())) {
          args = name.slice(sp + 1).trim();
          name = name.slice(0, sp).trim();
        }
      }
      if (isStart || isDone || failed) {
        const hashIdx = name.indexOf("#");
        if (hashIdx >= 0) {
          const afterHash = name.slice(hashIdx + 1);
          const sp = afterHash.indexOf(" ");
          callId = (sp >= 0 ? afterHash.slice(0, sp) : afterHash).trim();
          const trailing = sp >= 0 ? afterHash.slice(sp).trim() : "";
          name = (name.slice(0, hashIdx).trim() + (trailing ? " " + trailing : "")).trim();
        }
      }
      return {name: name || (callId ? "" : "tool"), callId, args, out, duration, status, failed, raw};
    };

    const flushBlock = () => {
      if (!curKind || (curBuf.length === 0 && curToolItems.length === 0)) {
        curKind = "";
        curBuf = [];
        curToolItems = [];
        return;
      }
      if (curKind === "tool") {
        blocks.push({kind: "tool", lines: curBuf.slice(), items: curToolItems.slice()});
      } else if (curKind === "thinking") {
        const joined = curBuf.join("\n").trim();
        if (joined) blocks.push({kind: "thinking", text: joined});
      } else {
        const joined = curBuf.join("\n").trim();
        if (joined) blocks.push({kind: "text", text: joined});
      }
      curKind = "";
      curBuf = [];
      curToolItems = [];
    };
    const splitLines = [];
    let inFence = false;
    for (const ln of String(rawOutput || "").replace(/\r\n/g, "\n").replace(/\r/g, "\n").split("\n")) {
      if (/^(`{3,}|~{3,})/.test(ln.trim())) {
        inFence = !inFence;
        splitLines.push(ln);
        continue;
      }
      if (!inFence) {
        const unglued = ln.replace(
          /([^\n])(\[(?:tool:start|tool:done|tool:fail|tool|cmd|thinking|harness|council(?:\/[^\]]+)?|permission|warning|note)\]\s|\[(?:subagent:(?:start|done|fail)|compaction:(?:start|done))\])/g,
          "$1\n$2"
        );
        for (const sub of unglued.split("\n")) splitLines.push(sub);
      } else {
        splitLines.push(ln);
      }
    }
    const finishActiveCompactions = () => {
      for (const b of blocks) {
        if (b.kind === "compaction" && b.active) b.active = false;
      }
    };
    const finishRunningTools = ({onlyNoCallId = false} = {}) => {
      for (const it of allToolItems) {
        if (it.status !== "running") continue;
        if (onlyNoCallId && it.callId) continue;
        it.status = "done";
        if (it.callId) runningByCallId.delete(it.callId);
      }
    };
    for (const rawLine of splitLines) {
      const line = rawLine.trim();
      if (line.startsWith("[tool:start] ") || line.startsWith("[tool:done] ") || line.startsWith("[tool:fail] ") || line.startsWith("[tool] ") || line.startsWith("[cmd] ")) {
        finishActiveCompactions();
        toolCalls.push(line);
        const parsedTool = parseToolInline(line);
        if (parsedTool.status === "done" || parsedTool.status === "fail") {
          let target = null;
          if (parsedTool.callId && runningByCallId.has(parsedTool.callId)) {
            target = runningByCallId.get(parsedTool.callId);
            runningByCallId.delete(parsedTool.callId);
          } else if (parsedTool.name) {
            const wantLower = parsedTool.name.toLowerCase();
            for (let i = allToolItems.length - 1; i >= 0; i--) {
              const cand = allToolItems[i];
              if (cand.status === "running" && cand.name && cand.name.toLowerCase() === wantLower) {
                target = cand;
                if (cand.callId) runningByCallId.delete(cand.callId);
                break;
              }
            }
          }
          if (target) {
            target.status = parsedTool.status;
            target.failed = parsedTool.failed;
            if (parsedTool.out) target.out = parsedTool.out;
            if (parsedTool.duration) target.duration = parsedTool.duration;
            if (!target.name && parsedTool.name) target.name = parsedTool.name;
            continue;
          }
        }
        if (curKind !== "tool") { flushBlock(); curKind = "tool"; }
        if (curBuf[curBuf.length - 1] !== line) curBuf.push(line);
        if (!parsedTool.name) parsedTool.name = parsedTool.callId || "tool";
        curToolItems.push(parsedTool);
        allToolItems.push(parsedTool);
        if (parsedTool.status === "running" && parsedTool.callId) {
          runningByCallId.set(parsedTool.callId, parsedTool);
        }
      } else if (line.startsWith("[harness] ") || line.startsWith("[council] ") || line.startsWith("[council/") || line.startsWith("[permission] ") || line.startsWith("[warning] ") || line.startsWith("[note] ")) {
        finishActiveCompactions();
        flushBlock();
        const closeIdx = line.indexOf("]");
        const rawTag = closeIdx > 1 ? line.slice(1, closeIdx).trim() : "harness";
        const body = closeIdx > 1 ? line.slice(closeIdx + 1).trim() : line;
        const lowerTag = rawTag.toLowerCase();
        const category = lowerTag.startsWith("council") ? "council"
          : (lowerTag === "permission" ? "permission"
            : (lowerTag === "warning" ? "warning"
              : (lowerTag === "note" ? "note" : "harness")));
        if (body) {
          blocks.push({kind: "harness", category, tag: rawTag, text: body, detail: body});
        }
      } else if (line.startsWith("[compaction:start]") || line.startsWith("[compaction:done]")) {
        flushBlock();
        const active = line.startsWith("[compaction:start]");
        const detail = line.slice(active ? "[compaction:start]".length : "[compaction:done]".length).trim();
        const prev = blocks[blocks.length - 1];
        if (active) {
          if (prev && prev.kind === "compaction" && prev.active) {
            prev.detail = detail;
          } else {
            finishActiveCompactions();
            blocks.push({kind: "compaction", active: true, detail});
          }
        } else {
          let merged = false;
          for (let i = blocks.length - 1; i >= 0; i--) {
            if (blocks[i].kind === "compaction" && blocks[i].active) {
              blocks[i].active = false;
              if (detail) blocks[i].detail = detail;
              merged = true;
              break;
            }
          }
          finishActiveCompactions();
          if (!merged) blocks.push({kind: "compaction", active: false, detail});
        }
      } else if (line.startsWith("[subagent:start]") || line.startsWith("[subagent:done]") || line.startsWith("[subagent:fail]")) {
        finishActiveCompactions();
        flushBlock();
        const status = line.startsWith("[subagent:start]") ? "running" : (line.startsWith("[subagent:fail]") ? "fail" : "done");
        const prefixLen = status === "running" ? "[subagent:start]".length : (status === "fail" ? "[subagent:fail]".length : "[subagent:done]".length);
        const rest = line.slice(prefixLen).trim();
        const pipe = rest.indexOf(" | ");
        const role = (pipe > 0 ? rest.slice(0, pipe) : rest).trim() || "subagent";
        const detail = pipe > 0 ? rest.slice(pipe + 3).trim() : "";
        if (status === "done" || status === "fail") {
          const wantRole = role.toLowerCase();
          let matched = null;
          let runningCount = 0;
          let lastRunning = null;
          for (let i = blocks.length - 1; i >= 0; i--) {
            const b = blocks[i];
            if (b.kind !== "subagent" || b.status !== "running") continue;
            runningCount++;
            if (!lastRunning) lastRunning = b;
            if (!matched && b.role && b.role.toLowerCase() === wantRole) {
              matched = b;
            }
          }
          const target = matched || ((wantRole === "subagent" || runningCount === 1) ? lastRunning : null);
          if (target) {
            target.status = status;
            if (detail) target.detail = detail;
            if ((!target.role || target.role === "subagent") && role) target.role = role;
          } else {
            blocks.push({kind: "subagent", status, role, detail});
          }
        } else {
          blocks.push({kind: "subagent", status, role, detail});
        }
      } else if (line.startsWith("[thinking] ")) {
        finishActiveCompactions();
        finishRunningTools({onlyNoCallId: true});
        const tLine = line.slice("[thinking] ".length);
        thinkingLines.push(tLine);
        if (curKind !== "thinking") { flushBlock(); curKind = "thinking"; }
        curBuf.push(tLine);
      } else {
        textLines.push(rawLine);
        if (line === "" && curKind !== "text") continue;
        if (line !== "") {
          finishActiveCompactions();
          finishRunningTools({onlyNoCallId: false});
        }
        if (curKind !== "text") { flushBlock(); curKind = "text"; }
        curBuf.push(rawLine);
      }
    }
    flushBlock();

    const runningTools = allToolItems.filter(it => it.status === "running").map(it => it.name || it.callId || "tool");
    const activeCompaction = blocks.some(b => b.kind === "compaction" && b.active);
    let activeSubagent = "";
    for (let i = blocks.length - 1; i >= 0; i--) {
      if (blocks[i].kind === "subagent" && blocks[i].status === "running") {
        activeSubagent = blocks[i].role || "subagent";
        break;
      }
    }
    const lastBlock = blocks[blocks.length - 1];
    let phase = "answering";
    if (activeCompaction) phase = "compacting";
    else if (runningTools.length > 0) phase = "tool";
    else if (activeSubagent) phase = "subagent";
    else if (lastBlock && lastBlock.kind === "thinking") phase = "thinking";

    return {
      blocks,
      toolCalls,
      thinking: thinkingLines.join("\n"),
      text: textLines.join("\n"),
      turnState: {
        phase,
        runningTools,
        activeToolName: runningTools[runningTools.length - 1] || "",
        activeCompaction,
        activeSubagent
      }
    };
  }

  function updateLiveDockMessage(seatId, msg, run, fresh = false) {
    if (msg.updatedAt && Date.parse(run.updated_at) < Date.parse(msg.updatedAt)) return;
    if (run.updated_at) msg.updatedAt = run.updated_at;
    const raw = run.latest_output || "";
    const usage = run.cache_usage || msg.cacheUsage;
    const used = Number(run.tokens_used ?? msg.tokensUsed ?? 0);
    const compacting = Boolean(run.compacting);
    const compactionNote = run.compaction_note || "";
    if (!fresh && msg.archiveBytes === run.archive_bytes && msg.liveOutput === raw && msg.liveHeadline === run.output_headline &&
        Number(msg.tokensUsed || 0) === used &&
        Boolean(msg.compacting) === compacting && (msg.compactionNote || "") === compactionNote &&
        msg.cacheUsage?.input_tokens === usage?.input_tokens && msg.cacheUsage?.read_tokens === usage?.read_tokens &&
        msg.cacheUsage?.output_tokens === usage?.output_tokens &&
        msg.cacheUsage?.last_input_tokens === usage?.last_input_tokens) return;
    const stream = parseLiveRunStream(raw);
    if (!msg.startedAt) msg.startedAt = run.started_at || new Date().toISOString();
    Object.assign(msg, {archiveBytes:run.archive_bytes, liveOutput:raw, liveHeadline:run.output_headline, tokensUsed:used, compacting, compactionNote,
      text:stream.text || run.output_headline || (run.case_id ? t("dock.caseProcessing", "{id} 처리 중입니다...", {id: run.case_id}) : t("dock.preparingAnswer", "응답을 정리하는 중입니다...")),
      toolCalls:stream.toolCalls, thinking:stream.thinking, streamBlocks:stream.blocks, turnState:stream.turnState, cacheUsage:usage});
    if (fresh) appendDockMessage(seatId, msg);
    else replaceDockMessage(seatId, msg);
  }

  function processDockLiveTails(tails) {
    if (!tails || typeof tails.entries !== "function") return;
    const trackedLiveIds = new Set();
    const completedIds = new Set();
    for (const [id, thread] of Object.entries(dockMessagesBySeat)) {
      for (const msg of thread) {
        if (msg.completedRunId) completedIds.add(msg.completedRunId);
        if (!msg.pending || !msg.liveRunId) continue;
        trackedLiveIds.add(msg.liveRunId);
        const tail = tails.get(msg.liveRunId);
        if (tail) updateLiveDockMessage(id, msg, tail);
      }
    }
    let needsRefresh = false;
    for (const [runId] of tails.entries()) {
      if (!runId || trackedLiveIds.has(runId) || completedIds.has(runId) || dockUnknownTailRefreshedIds.has(runId)) continue;
      if (dockUnknownTailRefreshedIds.size > 200) dockUnknownTailRefreshedIds.clear();
      dockUnknownTailRefreshedIds.add(runId);
      needsRefresh = true;
    }
    if (needsRefresh && typeof queueDockLiveRefresh === "function") {
      queueDockLiveRefresh();
    }
    emitDockBusy();
  }

  const dockLiveTail$ = dockHasRx ? new rx.Subject() : null;
  if (dockLiveTail$) {
    dockLiveTail$.subscribe(tails => processDockLiveTails(tails));
  }

  let dockPendingLiveTails = null;
  let dockLiveTailRaf = 0;

  function applyDockLiveTails(tails) {
    if (!tails || typeof tails.entries !== "function") return;
    if (typeof requestAnimationFrame !== "function") {
      if (dockLiveTail$) dockLiveTail$.next(tails);
      else processDockLiveTails(tails);
      return;
    }
    if (!dockPendingLiveTails) dockPendingLiveTails = new Map();
    for (const [runId, tail] of tails.entries()) {
      dockPendingLiveTails.set(runId, tail);
    }
    if (!dockLiveTailRaf) {
      dockLiveTailRaf = requestAnimationFrame(() => {
        dockLiveTailRaf = 0;
        const batch = dockPendingLiveTails;
        dockPendingLiveTails = null;
        if (!batch) return;
        if (dockLiveTail$) dockLiveTail$.next(batch);
        else processDockLiveTails(batch);
      });
    }
  }

  function syncDockLiveRuns(activeRuns, preferredSessions) {
    const runs = activeRuns || [];
    dockCaseRuns = runs.filter(run => run.case_id && run.session_id);
    const activeIds = new Set(runs.map(r => r.run_id));
    for (const seat of dockSeats) {
      const id = seat.seat_id;
      const thread = getDockMessages(id);
      for (let i = thread.length - 1; i >= 0; i--) {
        const msg = thread[i];
        if (msg.role === "assistant" && msg.pending && msg.liveRunId && !msg.requestId && !activeIds.has(msg.liveRunId)) {
          msg._el?.remove();
          thread.splice(i, 1);
        }
      }
      const session = dockSessionBySeat[id] || preferredSessions?.[id];
      for (const run of runs) {
        if (run.seat_id !== id) continue;
        if (!run.case_id && (!session || run.session_id !== session) && run.session_id !== dockPrivateSession && !run.session_id?.startsWith(session + "-") &&
            !(run.request_id && thread.some(m => m.requestId === run.request_id))) continue;
        let msg = thread.find(m => m.role === "assistant" &&
          (m.liveRunId === run.run_id || m.completedRunId === run.run_id || (run.request_id && m.requestId === run.request_id)));
        if (msg && !msg.pending) continue;
        const rawQuestion = String(run.question || "").trim();
        if (rawQuestion) {
          const hasUser = thread.some(m => m.role === "user" &&
            (m.liveRunId === run.run_id || m.completedRunId === run.run_id || (run.request_id && m.requestId === run.request_id)));
          if (!hasUser) {
            const audience = dockPrivateSession && !run.case_id
              ? (run.session_id === dockPrivateSession ? t("dock.privateMode", "개인 대화") : t("dock.shared", "워크스페이스 대화"))
              : "";
            const parsed = run.case_id ? {text: rawQuestion, contextLabel: ""} : parseStoredDockQuestion(rawQuestion);
            if (parsed.text) {
              const userMsg = {
                role: "user",
                requestId: run.request_id || "",
                liveRunId: run.run_id,
                text: parsed.text,
                contextLabel: [audience, parsed.contextLabel || run.case_id].filter(Boolean).join(" · "),
                createdAt: run.started_at || run.created_at || ""
              };
              if (msg) {
                thread.splice(thread.indexOf(msg), 0, userMsg);
                appendDockMessage(id, userMsg, msg);
              } else {
                thread.push(userMsg);
                appendDockMessage(id, userMsg);
              }
            }
          }
        }
        const fresh = !msg;
        if (fresh) {
          msg = {role:"assistant", seatLabel:seat.display_name || seat.name || id, pending:true};
          thread.push(msg);
        }
        msg.liveRunId = run.run_id;
        msg.caseId = run.case_id || "";
        msg.runSession = run.session_id;
        msg.taskId = run.task_id;
        updateLiveDockMessage(id, msg, run, fresh);
      }
    }
    syncDockStopButton();
  }

  function currentPageLabel() {
    const p = appPath();
    const matched = (menus || []).find(m => m.path === p || (m.path && m.path !== "/" && p.startsWith(m.path + "/")));
    if (matched) return t("shell.companionTabs." + matched.id, t("menu." + matched.id, p));
    const h = $("heading")?.textContent?.trim();
    return h || p || "/";
  }

  function updateDockContextChip() {
    syncDockDestination();
    const labelEl = $("dock-context-label");
    const clearEl = $("dock-context-clear");
    const boxEl = $("dock-context");
    if (!labelEl) return;
    if (dockFocused && dockFocused.id) {
      const lbl = dockFocused.label && dockFocused.label !== dockFocused.id ? dockFocused.label : "";
      const shortLbl = lbl.length > 18 ? lbl.slice(0, 17) + "…" : lbl;
      labelEl.textContent = shortLbl ? `${dockFocused.id} - ${shortLbl}` : dockFocused.id;
      if (boxEl) boxEl.title = `${dockFocused.id}${lbl ? " - " + lbl : ""} (${currentPageLabel()})`;
      if (clearEl) clearEl.hidden = false;
      if (boxEl) boxEl.classList.add("has-focus");
    } else {
      const page = currentPageLabel();
      labelEl.textContent = page;
      if (boxEl) boxEl.title = t("dock.contextPageHint", "{page} (항목을 선택하면 해당 항목까지 맥락으로 전달합니다)", {page});
      if (clearEl) clearEl.hidden = true;
      if (boxEl) boxEl.classList.remove("has-focus");
    }
  }

  function setContextFocus(focus, id, label) {
    if (typeof focus === "string") {
      focus = (focus && id) ? {kind: focus, id, label: label || id, path: appPath()} : null;
    }
    if (focus && focus.id) {
      dockFocused = {
        kind: String(focus.kind || "item"),
        id: String(focus.id),
        label: String(focus.label || focus.id),
        path: String(focus.path || appPath())
      };
    } else {
      dockFocused = null;
    }
    updateDockContextChip();
  }

  function syncDockRouteContext() {
    hideGuideOverlay();
    const p = appPath();
    const caseMatch = p.match(/^\/(?:work\/)?cases\/([^/?#]+)/);
    if (caseMatch) {
      const id = decodeURIComponent(caseMatch[1]);
      setContextFocus({kind: "case", id, label: id, path: p});
      return;
    }
    const seatMatch = p.match(/^\/seats\/([^/?#]+)/);
    if (seatMatch) {
      const id = decodeURIComponent(seatMatch[1]);
      setContextFocus({kind: "seat", id, label: id, path: p});
      return;
    }
    const stageNewMatch = p.match(/^\/releases\/stages\/new(?:$|[?#])/);
    if (stageNewMatch) {
      setContextFocus({kind: "stage", id: "new", label: t("releases.proj.createTitle", "새 배포 스테이지"), path: p});
      return;
    }
    const stageEditMatch = p.match(/^\/releases\/stages\/([^/?#]+)/);
    if (stageEditMatch) {
      const id = decodeURIComponent(stageEditMatch[1]);
      setContextFocus({kind: "stage", id, label: id, path: p});
      return;
    }
    const relNewMatch = p.match(/^\/releases\/new(?:$|[?#])/);
    if (relNewMatch) {
      setContextFocus({kind: "release", id: "new", label: t("releases.plan", "새 릴리즈 계획"), path: p});
      return;
    }
    const relEditMatch = p.match(/^\/releases\/([^/?#]+)\/edit(?:$|[?#])/);
    if (relEditMatch) {
      const id = decodeURIComponent(relEditMatch[1]);
      setContextFocus({kind: "release", id, label: id, path: p});
      return;
    }
    if (dockFocused && dockFocused.path && dockFocused.path !== p) {
      dockFocused = null;
    }
    updateDockContextChip();
  }

  let dockPosition = (localStorage.getItem("nerv.dock.pos") === "right" || localStorage.getItem("nerv.dock.pos") === "left") ? "right" : "bottom";

  function syncDockClearance() {
    const dock = $("agent-dock");
    const rootStyle = document.documentElement.style;
    const isMobile = window.innerWidth <= 760;
    const isSideRight = document.body.classList.contains("dock-side-right") && !document.body.classList.contains("dock-collapsed") && window.innerWidth > 960;
    if (!dock || dock.hidden || isSideRight) {
      rootStyle.setProperty("--nerv-dock-clearance", isMobile ? "96px" : "32px");
      return;
    }
    const rect = dock.getBoundingClientRect();
    if (rect.height <= 0) {
      rootStyle.setProperty("--nerv-dock-clearance", isMobile ? "144px" : "96px");
      return;
    }
    const bottomOccupied = Math.max(0, Math.ceil(window.innerHeight - rect.top));
    const clamped = Math.min(Math.round(window.innerHeight * 0.65), bottomOccupied + 24);
    rootStyle.setProperty("--nerv-dock-clearance", `${Math.max(isMobile ? 140 : 96, clamped)}px`);
  }

  const DOCK_ICONS = {
    send: '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M22 2L11 13"/><path d="M22 2l-7 20-4-9-9-4 20-7z"/></svg>',
    queue: '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z"/><path d="M12 7v6"/><path d="M9 10h6"/></svg>',
    stop: '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><rect x="6" y="6" width="12" height="12" rx="2.5"/></svg>',
    stopping: '<svg class="dock-btn-svg is-spinning" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" aria-hidden="true"><path d="M21 12a9 9 0 1 1-6.22-8.56"/></svg>',
    "dock-right": '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3" y="3" width="18" height="18" rx="2"/><path d="M15 3v18"/></svg>',
    "dock-bottom": '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3" y="3" width="18" height="18" rx="2"/><path d="M3 15h18"/></svg>',
    expand: '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="15 3 21 3 21 9"/><polyline points="9 21 3 21 3 15"/><line x1="21" y1="3" x2="14" y2="10"/><line x1="3" y1="21" x2="10" y2="14"/></svg>',
    compress: '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="4 14 10 14 10 20"/><polyline points="20 10 14 10 14 4"/><line x1="14" y1="10" x2="21" y2="3"/><line x1="3" y1="21" x2="10" y2="14"/></svg>',
    clear: '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="3 6 5 6 21 6"/><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6"/><path d="M10 11v6"/><path d="M14 11v6"/><path d="M9 6V4a1 1 0 0 1 1-1h4a1 1 0 0 1 1 1v2"/></svg>',
    collapse: '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="6 9 12 15 18 9"/></svg>',
    code: '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="16 18 22 12 16 6"/><polyline points="8 6 2 12 8 18"/></svg>',
    doc: '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><polyline points="14 2 14 8 20 8"/><line x1="16" y1="13" x2="8" y2="13"/><line x1="16" y1="17" x2="8" y2="17"/></svg>',
    copy: '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>',
    "copy-plain": '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M16 4h2a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2h2"/><rect x="8" y="2" width="8" height="4" rx="1"/><line x1="8" y1="11" x2="16" y2="11"/><line x1="8" y1="15" x2="13" y2="15"/></svg>',
    check: '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="20 6 9 17 4 12"/></svg>',
    report: '<svg class="dock-btn-svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><polyline points="14 2 14 8 20 8"/><line x1="12" y1="18" x2="12" y2="12"/><line x1="9" y1="15" x2="15" y2="15"/></svg>'
  };

  const DOCK_FA_MAP = {
    send: ["paper-plane", "solid", ""],
    queue: ["plus", "regular", ""],
    stop: ["ban", "regular", ""],
    stopping: ["arrows-rotate", "regular", "is-spinning"],
    "dock-right": ["arrow-right", "regular", ""],
    "dock-bottom": ["arrow-left", "regular", ""],
    expand: ["arrow-up-right-from-square", "regular", ""],
    compress: ["arrow-left", "regular", ""],
    clear: ["trash-can", "regular", ""],
    collapse: ["right-from-bracket", "regular", ""],
    code: ["code-branch", "regular", ""],
    doc: ["file-lines", "regular", ""],
    copy: ["file-lines", "regular", ""],
    "copy-plain": ["file-lines", "regular", ""],
    check: ["check", "solid", ""],
    report: ["box-archive", "regular", ""]
  };

  function setDockIconBtn(btn, iconName, label, titleText) {
    if (!btn) return;
    if (btn.dataset.icon !== iconName) {
      const fa = DOCK_FA_MAP[iconName];
      const svg = fa && window.__nervIcons ? window.__nervIcons.svg(fa[0], {
        style: fa[1],
        size: "sm",
        className: fa[2] ? ("dock-btn-svg " + fa[2]) : "dock-btn-svg"
      }) : null;
      if (svg) {
        btn.innerHTML = "";
        btn.appendChild(svg);
      } else {
        btn.innerHTML = DOCK_ICONS[iconName] || "";
      }
      btn.dataset.icon = iconName;
    }
    if (label) btn.setAttribute("aria-label", label);
    if (titleText || label) btn.title = titleText || label;
  }

  function syncDockPositionClasses() {
    const dock = $("agent-dock");
    const posBtn = $("dock-position");
    const visible = Boolean(dock && !dock.hidden);
    const isRight = dockPosition === "right";
    if (dock) {
      dock.classList.toggle("pos-right", isRight);
      dock.classList.toggle("collapsed", !dockOpen);
    }
    document.body.classList.toggle("dock-side-right", visible && isRight);
    document.body.classList.toggle("dock-collapsed", !dockOpen);
    const handle = $("dock-resize-handle");
    if (handle) {
      handle.setAttribute("aria-orientation", isRight ? "vertical" : "horizontal");
      handle.dataset.i18nAriaLabel = isRight ? "dock.resizeWidthAria" : "dock.resizeAria";
      handle.dataset.i18nTitle = isRight ? "dock.resizeWidthTitle" : "dock.resizeTitle";
      handle.setAttribute("aria-label", t(handle.dataset.i18nAriaLabel, handle.getAttribute("aria-label")));
      handle.title = t(handle.dataset.i18nTitle, handle.title);
    }
    if (posBtn) {
      setDockIconBtn(
        posBtn,
        isRight ? "dock-bottom" : "dock-right",
        isRight ? t("dock.dockBottom", "하단 도킹") : t("dock.dockRight", "우측 도킹"),
        isRight ? t("dock.dockBottomTitle", "하단 고정 도크로 전환") : t("dock.dockRightTitle", "우측 사이드 패널로 도킹 (본문과 나란히 보기)")
      );
    }
    requestAnimationFrame(syncDockClearance);
  }

  let dockAnimTimer = 0;
  const DOCK_OPEN_ANIM_MS = 350;
  const DOCK_CLOSE_ANIM_MS = 260;

  function dockPrefersReducedMotion() {
    try {
      return Boolean(window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches);
    } catch (_) {
      return false;
    }
  }

  const dockAnimReq$ = dockHasRx ? new rx.Subject() : null;
  const dockAnimCancel$ = dockHasRx ? new rx.Subject() : null;
  if (dockAnimReq$ && dockAnimCancel$) {
    dockAnimReq$
      .pipe(rx.switchMap(({ms, onDone}) => rx.timer(ms).pipe(rx.takeUntil(dockAnimCancel$), rx.map(() => onDone))))
      .subscribe(onDone => { if (typeof onDone === "function") onDone(); });
  }

  function clearDockAnimState(dock, drawer) {
    if (dockAnimCancel$) dockAnimCancel$.next();
    if (dockAnimTimer) {
      clearTimeout(dockAnimTimer);
      dockAnimTimer = 0;
    }
    if (dock) dock.classList.remove("is-opening", "is-closing");
    if (drawer) drawer.classList.remove("is-opening", "is-closing");
  }

  function scheduleDockAnim(ms, onDone) {
    if (dockAnimReq$) {
      dockAnimReq$.next({ms, onDone});
      return;
    }
    dockAnimTimer = setTimeout(() => {
      dockAnimTimer = 0;
      onDone();
    }, ms);
  }

  function setDockDrawerOpen(open) {
    const nextOpen = Boolean(open);
    const dock = $("agent-dock");
    const drawer = $("dock-drawer");
    const toggle = $("dock-toggle");
    const wasVisible = Boolean(drawer && !drawer.hidden && !drawer.classList.contains("is-closing"));

    dockOpen = nextOpen;
    if (dockOpen && typeof loadDockPage === "function" && dockPages.has(dockSeatId)) {
      renderDockMessages({forceBottom:true});
    }
    if (typeof DockStore !== "undefined") DockStore.setOpen(nextOpen);
    const dockStateAttr = dockOpen ? NERV_ENUMS.DOCK_STATE.OPEN : NERV_ENUMS.DOCK_STATE.CLOSED;
    if (dock) dock.setAttribute("data-dock-state", dockStateAttr);
    if (drawer) drawer.setAttribute("data-dock-state", dockStateAttr);
    if (dockOpen$ && dockOpen$.getValue() !== nextOpen) dockOpen$.next(nextOpen);
    if (typeof onDockDrawerOpenChanged === "function") onDockDrawerOpenChanged(nextOpen);
    if (typeof syncGlobalTurnbar === "function") syncGlobalTurnbar();
    clearDockAnimState(dock, drawer);

    if (dockOpen) {
      if (drawer) drawer.hidden = false;
      if (toggle) toggle.setAttribute("aria-expanded", "true");
      syncDockPositionClasses();
      ensureDockSelectionSynced();
      if (typeof requestAnimationFrame === "function") {
        requestAnimationFrame(() => {
          if (dockOpen) ensureDockSelectionSynced();
        });
      }
      if (!wasVisible && !dockPrefersReducedMotion()) {
        if (dock) {
          void dock.offsetWidth;
          dock.classList.add("is-opening");
        }
        if (drawer) {
          void drawer.offsetWidth;
          drawer.classList.add("is-opening");
        }
        scheduleDockAnim(DOCK_OPEN_ANIM_MS, () => {
          if (dock) dock.classList.remove("is-opening");
          if (drawer) drawer.classList.remove("is-opening");
        });
      }
      if (typeof updateDockHeaderCounts === "function") {
        updateDockHeaderCounts();
      } else {
        markDockSeatRead(dockSeatId);
        const badge = $("dock-badge");
        if (badge) {
          const unread = totalUnreadDockCount();
          badge.textContent = formatDockUnreadCount(unread) || "0";
          badge.hidden = unread === 0;
        }
      }
      scrollDockToBottom(true);
      return;
    }

    if (toggle) toggle.setAttribute("aria-expanded", "false");
    if (!drawer || drawer.hidden || dockPrefersReducedMotion()) {
      if (drawer) drawer.hidden = true;
      syncDockPositionClasses();
      return;
    }

    if (dock) dock.classList.add("is-closing");
    drawer.classList.add("is-closing");
    scheduleDockAnim(DOCK_CLOSE_ANIM_MS, () => {
      if (dock) dock.classList.remove("is-closing");
      drawer.classList.remove("is-closing");
      if (!dockOpen) {
        drawer.hidden = true;
        syncDockPositionClasses();
      }
    });
  }

  function isDockOverlayCoveringViewport() {
    if (!dockOpen) return false;
    const dock = $("agent-dock");
    const drawer = $("dock-drawer");
    if (!dock || !drawer || drawer.hidden || drawer.classList.contains("is-closing")) return false;
    const isNarrowViewport = Boolean(window.matchMedia && window.matchMedia("(max-width: 960px)").matches);
    const isSideDockedDesktop = dock.classList.contains("pos-right") && !isNarrowViewport;
    return !isSideDockedDesktop;
  }

  async function collapseOverlayDockForGuide() {
    if (!isDockOverlayCoveringViewport()) return false;
    const drawer = $("dock-drawer");
    setDockDrawerOpen(false);
    if (!dockPrefersReducedMotion()) {
      const waitMs = DOCK_CLOSE_ANIM_MS + 20;
      const abort$ = (typeof activeGuideRun !== "undefined" && activeGuideRun) ? activeGuideRun.abort$ : null;
      if (typeof guideWaitDockClose === "function") {
        await guideWaitDockClose(drawer, waitMs, abort$);
      } else {
        await new Promise(r => setTimeout(r, waitMs));
      }
    }
    return true;
  }

  function restoreDockAfterGuide() {
    if (dockOpen) return;
    const active = document.activeElement;
    const tag = String(active?.tagName || "").toUpperCase();
    const editingForm = Boolean(active && (
      tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" ||
      tag === "MD-OUTLINED-TEXT-FIELD" || tag === "MD-FILLED-TEXT-FIELD" ||
      tag === "MD-OUTLINED-SELECT" || active.isContentEditable
    ));
    if (editingForm) return;
    setDockDrawerOpen(true);
  }

  let dockPinnedToBottom = true;
  let dockRenderedSeatId = "";
  let dockScrollRaf = 0;
  let dockForceScrollPending = false;
  let dockSuppressScrollSync = 0;

  function withDockScrollGuard(fn) {
    dockSuppressScrollSync++;
    try {
      fn();
    } finally {
      if (typeof requestAnimationFrame === "function") {
        requestAnimationFrame(() => {
          requestAnimationFrame(() => {
            dockSuppressScrollSync = Math.max(0, dockSuppressScrollSync - 1);
          });
        });
      } else {
        dockSuppressScrollSync = Math.max(0, dockSuppressScrollSync - 1);
      }
    }
  }

  function syncDockScrollButton() {
    if (dockSuppressScrollSync > 0 || dockForceScrollPending) return;
    const box = $("dock-messages");
    const btn = $("dock-scroll-bottom");
    if (!box) return;
    const gap = box.scrollHeight - box.scrollTop - box.clientHeight;
    dockPinnedToBottom = gap < 64;
    if (btn) btn.hidden = gap < 120;
  }

  function scrollDockToBottom(force = false) {
    const box = $("dock-messages");
    if (!box) return;
    if (!force && !dockPinnedToBottom) return;
    dockPinnedToBottom = true;
    if (force) dockForceScrollPending = true;
    const apply = () => {
      if (!dockForceScrollPending && !dockPinnedToBottom) return;
      withDockScrollGuard(() => {
        if (Math.abs(box.scrollHeight - box.clientHeight - box.scrollTop) > 1) {
          box.scrollTop = box.scrollHeight;
        }
      });
      const btn = $("dock-scroll-bottom");
      if (btn) btn.hidden = true;
    };
    if (force) apply();
    if (typeof requestAnimationFrame !== "function") {
      apply();
      dockForceScrollPending = false;
      return;
    }
    if (!dockScrollRaf) {
      dockScrollRaf = requestAnimationFrame(() => {
        dockScrollRaf = 0;
        apply();
        dockForceScrollPending = false;
      });
    }
  }

  function syncAgentDockVisibility() {
    const dock = $("agent-dock");
    if (!dock) return;
    const authed = Boolean(token || externalLogin);
    const allowed = Boolean(canOperate || manager);
    const visible = authed && allowed && dockSeats.length > 0 && $("login")?.hidden;
    dock.hidden = !visible;
    if (!visible) setDockDrawerOpen(false);
    else syncDockPositionClasses();
  }

