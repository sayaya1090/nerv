  function formatElapsedDuration(startedAtIso) {
    const startMs = startedAtIso ? Date.parse(startedAtIso) : NaN;
    if (!Number.isFinite(startMs) || startMs <= 0) return "";
    const diffSec = Math.max(0, Math.floor((Date.now() - startMs) / 1000));
    if (diffSec < 60) return `${diffSec}s`;
    const min = Math.floor(diffSec / 60);
    const sec = diffSec % 60;
    return `${min}m ${String(sec).padStart(2, "0")}s`;
  }

  function turnProgressBarLabel(turnState) {
    const st = turnState && typeof turnState === "object" ? turnState : {phase: "answering", runningTools: []};
    const phase = st.phase || "answering";
    if (phase === "compacting") {
      return t("dock.turnbar.compacting", "컨텍스트 압축 중");
    }
    if (phase === "tool") {
      const toolName = st.activeToolName || (Array.isArray(st.runningTools) && st.runningTools[0]) || "tool";
      const extra = Array.isArray(st.runningTools) && st.runningTools.length > 1
        ? ` (+${st.runningTools.length - 1})`
        : "";
      return t("dock.turnbar.tool", "도구 실행 중 · {tool}", {tool: toolName + extra});
    }
    if (phase === "subagent") {
      return t("dock.turnbar.subagent", "서브에이전트 실행 중 · {role}", {role: st.activeSubagent || "subagent"});
    }
    if (phase === "thinking") {
      return t("dock.turnbar.thinking", "생각 중");
    }
    return t("dock.turnbar.answering", "응답 생성 중");
  }

  function patchTurnProgressBar(bar, turnState) {
    if (!bar) return;
    const st = turnState && typeof turnState === "object" ? turnState : {phase: "answering", runningTools: []};
    const phase = st.phase || "answering";
    const nextClass = `nerv-turnbar is-${phase}`;
    if (bar.className !== nextClass) bar.className = nextClass;
    if (bar.dataset.phase !== phase) bar.dataset.phase = phase;
    const label = bar.querySelector(".nerv-turnbar-label");
    const nextText = turnProgressBarLabel(st);
    if (label && label.textContent !== nextText) label.textContent = nextText;
  }

  function renderTurnProgressBar(turnState, startedAtIso) {
    const st = turnState && typeof turnState === "object" ? turnState : {phase: "answering", runningTools: []};
    const phase = st.phase || "answering";
    const bar = document.createElement("div");
    bar.className = `nerv-turnbar is-${phase}`;
    bar.dataset.phase = phase;
    bar.setAttribute("role", "status");
    bar.setAttribute("aria-live", "polite");

    const dot = document.createElement("span");
    dot.className = "nerv-turnbar-spinner";
    dot.setAttribute("aria-hidden", "true");

    const label = document.createElement("span");
    label.className = "nerv-turnbar-label";
    label.textContent = turnProgressBarLabel(st);
    bar.append(dot, label);

    const elapsedEl = document.createElement("span");
    elapsedEl.className = "nerv-turnbar-elapsed";
    const initialElapsed = formatElapsedDuration(startedAtIso);
    if (initialElapsed) {
      elapsedEl.textContent = initialElapsed;
      bar.append(elapsedEl);
      if (typeof setInterval === "function") {
        const timer = setInterval(() => {
          if (!bar.isConnected) {
            clearInterval(timer);
            return;
          }
          elapsedEl.textContent = formatElapsedDuration(startedAtIso);
        }, 1000);
      }
    }
    return bar;
  }

  function renderDockHarnessCard(blk) {
    const rawTag = String(blk?.tag || blk?.category || "harness").trim();
    const lowerTag = rawTag.toLowerCase();
    const category = blk?.category || (
      lowerTag.startsWith("council") ? "council"
        : (lowerTag === "permission" ? "permission"
          : (lowerTag === "warning" ? "warning"
            : (lowerTag === "note" ? "note" : "harness")))
    );
    const row = document.createElement("div");
    row.className = `dock-harness-row is-${category}`;
    row.dataset.harnessCategory = category;

    const badge = document.createElement("span");
    badge.className = "dock-harness-badge";
    if (category === "council") {
      badge.textContent = rawTag.includes("/") ? `COUNCIL · ${rawTag.slice(rawTag.indexOf("/") + 1)}` : "COUNCIL";
    } else if (category === "permission") {
      badge.textContent = "PERMISSION";
    } else if (category === "warning") {
      badge.textContent = "WARNING";
    } else if (category === "note") {
      badge.textContent = "NOTE";
    } else {
      badge.textContent = "HARNESS";
    }

    const body = document.createElement("span");
    body.className = "dock-harness-text";
    body.textContent = String(blk?.text || "");
    row.append(badge, body);
    return row;
  }

  function mergeToolBlockItems(blk) {
    if (Array.isArray(blk?.items) && blk.items.length > 0) return blk.items;
    const lines = Array.isArray(blk?.lines) ? blk.lines : [];
    const items = [];
    const byCallId = new Map();
    for (const line of lines) {
      const tc = parseToolCallLine(line);
      if (tc.status === "done" || tc.status === "fail") {
        let target = null;
        if (tc.callId && byCallId.has(tc.callId)) {
          target = byCallId.get(tc.callId);
          byCallId.delete(tc.callId);
        } else if (tc.name) {
          const low = tc.name.toLowerCase();
          for (let i = items.length - 1; i >= 0; i--) {
            if (items[i].status === "running" && items[i].name && items[i].name.toLowerCase() === low) {
              target = items[i];
              if (target.callId) byCallId.delete(target.callId);
              break;
            }
          }
        }
        if (target) {
          target.status = tc.status;
          target.failed = tc.failed;
          if (tc.out) target.out = tc.out;
          if (tc.duration) target.duration = tc.duration;
          continue;
        }
      }
      if (!tc.name) tc.name = tc.callId || "tool";
      items.push(tc);
      if (tc.status === "running" && tc.callId) byCallId.set(tc.callId, tc);
    }
    return items;
  }

  function normalizeActivityBlocks(blocks, {isLive = false, cancelled = false} = {}) {
    if (!Array.isArray(blocks) || blocks.length === 0) return [];
    const out = [];
    const allTools = [];
    const runningByCallId = new Map();
    const finishTools = ({onlyNoCallId = false} = {}) => {
      for (const tc of allTools) {
        if (tc.status !== "running") continue;
        if (onlyNoCallId && tc.callId) continue;
        tc.status = "done";
        tc.running = false;
        if (tc.callId) runningByCallId.delete(tc.callId);
      }
    };
    const finishCompactions = () => {
      for (const b of out) {
        if (b.kind === "compaction" && b.active) b.active = false;
      }
    };

    for (const blk of blocks) {
      if (!blk || !blk.kind) continue;
      if (blk.kind === "tool") {
        finishCompactions();
        const rawItems = Array.isArray(blk.items) && blk.items.length > 0
          ? blk.items.map(it => ({...it}))
          : mergeToolBlockItems(blk).map(it => ({...it}));
        const kept = [];
        for (const tc of rawItems) {
          const st = tc.status || (tc.failed ? "fail" : (tc.running ? "running" : "done"));
          tc.status = st;
          tc.failed = st === "fail" || Boolean(tc.failed);
          if (st === "done" || st === "fail") {
            let target = null;
            if (tc.callId && runningByCallId.has(tc.callId)) {
              target = runningByCallId.get(tc.callId);
              runningByCallId.delete(tc.callId);
            } else if (tc.name) {
              const low = String(tc.name).toLowerCase();
              for (let i = allTools.length - 1; i >= 0; i--) {
                const cand = allTools[i];
                if (cand.status === "running" && cand.name && String(cand.name).toLowerCase() === low) {
                  target = cand;
                  if (cand.callId) runningByCallId.delete(cand.callId);
                  break;
                }
              }
            }
            if (target) {
              target.status = st;
              target.failed = tc.failed;
              target.running = false;
              if (tc.out) target.out = tc.out;
              if (tc.duration) target.duration = tc.duration;
              if (!target.name && tc.name) target.name = tc.name;
              continue;
            }
          }
          if (!tc.name) tc.name = tc.callId || "tool";
          tc.running = st === "running";
          kept.push(tc);
          allTools.push(tc);
          if (st === "running" && tc.callId) {
            runningByCallId.set(tc.callId, tc);
          }
        }
        if (kept.length > 0) {
          out.push({...blk, items: kept});
        }
      } else if (blk.kind === "subagent") {
        finishCompactions();
        const st = blk.status || "done";
        const role = blk.role || "subagent";
        const detail = blk.detail || "";
        if (st === "done" || st === "fail") {
          const wantRole = role.toLowerCase();
          let matched = null;
          let runningCount = 0;
          let lastRunning = null;
          for (let i = out.length - 1; i >= 0; i--) {
            const b = out[i];
            if (b.kind !== "subagent" || b.status !== "running") continue;
            runningCount++;
            if (!lastRunning) lastRunning = b;
            if (!matched && b.role && b.role.toLowerCase() === wantRole) matched = b;
          }
          const target = matched || ((wantRole === "subagent" || runningCount === 1) ? lastRunning : null);
          if (target) {
            target.status = st;
            if (detail) target.detail = detail;
            if ((!target.role || target.role === "subagent") && role) target.role = role;
            continue;
          }
        }
        out.push({kind: "subagent", status: st, role, detail});
      } else if (blk.kind === "compaction") {
        if (blk.active) {
          finishCompactions();
          out.push({kind: "compaction", active: true, detail: blk.detail || "", cancelled: false});
        } else {
          let merged = false;
          for (let i = out.length - 1; i >= 0; i--) {
            if (out[i].kind === "compaction" && out[i].active) {
              out[i].active = false;
              if (blk.detail) out[i].detail = blk.detail;
              merged = true;
              break;
            }
          }
          finishCompactions();
          if (!merged) out.push({kind: "compaction", active: false, detail: blk.detail || "", cancelled: false});
        }
      } else if (blk.kind === "thinking") {
        finishCompactions();
        finishTools({onlyNoCallId: true});
        if (blk.text) out.push({...blk});
      } else if (blk.kind === "text") {
        if (blk.text && String(blk.text).trim()) {
          finishCompactions();
          finishTools({onlyNoCallId: false});
        }
        if (blk.text) out.push({...blk});
      } else {
        finishCompactions();
        out.push({...blk});
      }
    }

    for (const tc of allTools) {
      if (tc.status === "running") {
        if (!isLive) {
          tc.status = cancelled ? "cancelled" : "done";
          tc.cancelled = Boolean(cancelled);
          tc.running = false;
        } else {
          tc.running = true;
          tc.cancelled = false;
        }
      } else {
        tc.running = false;
        tc.cancelled = tc.status === "cancelled";
      }
    }
    for (const b of out) {
      if (b.kind === "subagent" && b.status === "running" && !isLive) {
        b.status = cancelled ? "cancelled" : "done";
      } else if (b.kind === "compaction" && b.active && !isLive) {
        b.active = false;
        if (cancelled) b.cancelled = true;
      }
    }
    return out;
  }

  function renderActivityBlocks(parent, blocks, opts = {}) {
    if (!parent || !Array.isArray(blocks) || blocks.length === 0) return;
    const foldState = opts.foldState || null;
    const isLive = Boolean(opts.isLive);
    const isCancelled = Boolean(opts.cancelled);
    const seatId = opts.seatId || (typeof dockSeatId !== "undefined" ? dockSeatId : "");
    const mdFn = typeof opts.markdownRenderer === "function" ? opts.markdownRenderer : renderDockMarkdown;
    const normalizedBlocks = normalizeActivityBlocks(blocks, {isLive, cancelled: isCancelled});
    let thinkingIdx = 0;
    let toolIdx = 0;

    for (const blk of normalizedBlocks) {
      if (!blk || !blk.kind) continue;
      if (blk.kind === "thinking" && blk.text) {
        const firstLine = blk.text.split("\n").map(s => s.trim()).find(Boolean) || "";
        const prev = firstLine.length > 68 ? firstLine.slice(0, 67) + "…" : firstLine;
        parent.append(createDockFold({
          kind: "thinking",
          title: t("dock.thinkingTitle", "생각 과정"),
          preview: prev,
          bodyText: blk.text,
          isMarkdown: true,
          foldState,
          foldKey: `thinking:${thinkingIdx++}`
        }));
      } else if (blk.kind === "tool") {
        const items = Array.isArray(blk.items) ? blk.items : [];
        if (items.length === 0) continue;
        const toolsWrap = document.createElement("div");
        toolsWrap.className = "dock-tools-list";
        for (const tc of items) {
          const effStatus = tc.status || (tc.failed ? "fail" : "done");
          const effFailed = effStatus === "fail" || Boolean(tc.failed);
          const effRunning = effStatus === "running" && isLive;
          const effCancelled = effStatus === "cancelled";
          const previewSrc = summarizeToolArgsPreview(tc.args) || tc.out || "";
          const preview = previewSrc.length > 68 ? previewSrc.slice(0, 67) + "…" : previewSrc;
          const foldKey = tc.callId ? `tool:${tc.callId}` : `tool:${toolIdx++}`;
          toolsWrap.append(createDockFold({
            kind: effFailed ? "failed" : (effRunning ? "running" : (effCancelled ? "cancelled" : "tool")),
            title: tc.name || "tool",
            preview,
            running: effRunning,
            cancelled: effCancelled,
            renderBody: (bodyEl) => {
              if (tc.args) {
                renderMdToolArgs(bodyEl, tc.args);
              }
              if (tc.out) {
                const resEl = document.createElement("pre");
                resEl.className = "md-tool-args";
                resEl.textContent = tc.out;
                bodyEl.append(resEl);
              }
              if (!tc.args && !tc.out) {
                const rawEl = document.createElement("pre");
                rawEl.className = "md-tool-args";
                rawEl.textContent = tc.raw || tc.name || "";
                bodyEl.append(rawEl);
              }
            },
            failed: effFailed,
            foldState,
            foldKey
          }));
        }
        parent.append(toolsWrap);
      } else if (blk.kind === "harness") {
        parent.append(renderDockHarnessCard(blk));
      } else if (blk.kind === "compaction") {
        const isActiveCompaction = Boolean(blk.active && isLive);
        parent.append(renderDockCompactionCard(isActiveCompaction, blk.detail || "", seatId));
      } else if (blk.kind === "subagent") {
        const row = document.createElement("div");
        const st = blk.status === "fail"
          ? "fail"
          : (blk.status === "cancelled" ? "cancelled" : (blk.status === "done" ? "done" : (isLive ? "running" : "done")));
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
        roleEl.textContent = blk.role || "subagent";
        row.append(badge, roleEl);
        if (blk.detail) {
          const detEl = document.createElement("span");
          detEl.className = "dock-subagent-detail";
          detEl.textContent = blk.detail;
          row.append(detEl);
        }
        parent.append(row);
      } else if (blk.kind === "text" && blk.text) {
        const segBody = document.createElement("div");
        segBody.className = "dock-msg-body";
        mdFn(segBody, blk.text);
        parent.append(segBody);
      }
    }
  }

  function reconcileLiveStreamChildren(container, nextNodes) {
    if (!container) return;
    const curNodes = Array.from(container.children);
    const maxLen = Math.max(curNodes.length, nextNodes.length);
    for (let i = 0; i < maxLen; i++) {
      const cur = curNodes[i];
      const next = nextNodes[i];
      if (!next) {
        if (cur) cur.remove();
        continue;
      }
      if (!cur) {
        container.append(next);
        continue;
      }
      if (cur.tagName === next.tagName && cur.className === next.className && cur.outerHTML === next.outerHTML) {
        continue;
      }
      // Patch plain text body in-place when both are non-markdown or simple text nodes
      if (cur.classList?.contains("dock-msg-body") && next.classList?.contains("dock-msg-body") &&
          !cur.classList.contains("dock-md") && !next.classList.contains("dock-md")) {
        if (cur.textContent !== next.textContent) cur.textContent = next.textContent;
        continue;
      }
      cur.replaceWith(next);
    }
  }

  function renderLiveActivityStream(container, rawOutput, isLive = true, startedAtIso = "") {
    if (!container) return;
    if (!container._nervFoldState) container._nervFoldState = Object.create(null);
    const raw = String(rawOutput || "");
    const liveFlag = Boolean(isLive);
    if (container._nervLastRaw === raw && container._nervLastLive === liveFlag) {
      return;
    }
    container._nervLastRaw = raw;
    container._nervLastLive = liveFlag;
    const stream = parseLiveRunStream(raw);
    container.classList.add("nerv-live-activity");

    let turnbar = container.querySelector(":scope > .nerv-turnbar");
    if (liveFlag) {
      if (turnbar) {
        patchTurnProgressBar(turnbar, stream.turnState);
      } else {
        turnbar = renderTurnProgressBar(stream.turnState, startedAtIso);
        container.prepend(turnbar);
      }
    } else if (turnbar) {
      turnbar.remove();
    }

    let bodyHost = container.querySelector(":scope > .nerv-live-blocks");
    if (!bodyHost) {
      bodyHost = document.createElement("div");
      bodyHost.className = "nerv-live-blocks";
      // Move any legacy direct children (other than turnbar) out cleanly once
      for (const ch of Array.from(container.children)) {
        if (ch !== turnbar && ch !== bodyHost) ch.remove();
      }
      container.append(bodyHost);
    }
    const staging = document.createElement("div");
    renderActivityBlocks(staging, stream.blocks, {
      foldState: container._nervFoldState,
      isLive: liveFlag,
      markdownRenderer: (el, txt) => renderMarkdown(el, txt, { className: "dock-md" })
    });
    reconcileLiveStreamChildren(bodyHost, Array.from(staging.children));
  }

  function parseCompactTok(raw) {
    const m = /^(\d+(?:\.\d+)?)([kKmM])?$/.exec(String(raw || "").trim());
    if (!m) return 0;
    const n = parseFloat(m[1]);
    if (!Number.isFinite(n) || n <= 0) return 0;
    const u = (m[2] || "").toLowerCase();
    if (u === "m") return Math.round(n * 1000000);
    if (u === "k") return Math.round(n * 1000);
    return Math.round(n);
  }

  function resolveCompactionContextLimit(seatId) {
    const seat = (typeof dockSeats !== "undefined" && Array.isArray(dockSeats))
      ? dockSeats.find(s => s && s.seat_id === seatId)
      : null;
    const explicit = Number(seat?.context_tokens || seat?.context_window || 0);
    if (explicit > 0) return explicit;
    const model = String(seat?.model || "").toLowerCase();
    if (!model) return 0;
    if (model.includes("gemini")) return 1000000;
    if (model.includes("claude") || model.includes("gpt-5") || model.includes("codex") || model.includes("o3") || model.includes("o4")) return 200000;
    if (model.includes("gpt-4") || model.includes("qwen") || model.includes("deepseek")) return 128000;
    return 0;
  }

  function renderDockCompactionCard(active, detail, seatId) {
    const row = document.createElement("div");
    row.className = "dock-compaction-row" + (active ? " is-active" : " is-done");
    const head = document.createElement("div");
    head.className = "dock-compaction-head";
    const title = document.createElement("span");
    title.className = "dock-compaction-title";
    if (active) {
      const dot = document.createElement("span");
      dot.className = "dock-compaction-dot";
      title.append(dot);
    }
    const labelText = active
      ? t("dock.compacting", "컨텍스트 압축 중")
      : t("dock.compacted", "컨텍스트 압축 완료");
    title.append(document.createTextNode(active ? labelText : "✓ " + labelText));
    head.append(title);

    const cleanDetail = String(detail || "").trim();
    if (active) {
      const pm = /part\s+(\d+)\/(\d+)/i.exec(cleanDetail);
      const cm = /(\d+)\s*chars/i.exec(cleanDetail);
      const em = /(\d+)s\b/i.exec(cleanDetail);
      const metaParts = [];
      let pct = 0;
      if (pm) {
        const part = Math.max(1, parseInt(pm[1], 10) || 1);
        const total = Math.max(part, parseInt(pm[2], 10) || part);
        pct = Math.max(8, Math.min(100, Math.round((part / total) * 100)));
        metaParts.push(`${part}/${total}`);
      }
      if (cm) metaParts.push(t("dock.compaction_chars", "{n}자", {n: Number(cm[1]).toLocaleString()}));
      if (em) metaParts.push(`${em[1]}s`);
      const meta = document.createElement("span");
      meta.className = "dock-compaction-meta";
      meta.textContent = metaParts.length > 0 ? metaParts.join(" · ") : cleanDetail;
      if (meta.textContent) head.append(meta);
      row.append(head);

      const prog = document.createElement("div");
      prog.className = "dock-compaction-progress" + (pct > 0 ? "" : " is-indeterminate");
      const fill = document.createElement("div");
      fill.className = "dock-compaction-progress-fill";
      if (pct > 0) fill.style.width = `${pct}%`;
      prog.append(fill);
      row.append(prog);
      return row;
    }

    const dm = /(\d+(?:\.\d+)?[kKmM]?)\s*(?:→|->)\s*(\d+(?:\.\d+)?[kKmM]?)(?:\s*\((-?\d+%)\))?/.exec(cleanDetail);
    if (dm) {
      const beforeTok = parseCompactTok(dm[1]);
      const afterTok = parseCompactTok(dm[2]);
      const pctBadge = dm[3] || (beforeTok > 0 && afterTok > 0 && beforeTok > afterTok
        ? `-${Math.round(((beforeTok - afterTok) / beforeTok) * 100)}%`
        : "");
      if (pctBadge) {
        const delta = document.createElement("span");
        delta.className = "dock-compaction-delta";
        delta.textContent = pctBadge;
        head.append(delta);
      }
      row.append(head);

      if (beforeTok > 0 && afterTok > 0) {
        const limit = resolveCompactionContextLimit(seatId);
        const hasWindow = limit >= beforeTok;
        const denom = hasWindow ? limit : Math.max(beforeTok, afterTok);
        const beforePct = Math.max(2, Math.min(100, Math.round((beforeTok / denom) * 100)));
        const afterPct = Math.max(2, Math.min(100, Math.round((afterTok / denom) * 100)));

        const meter = document.createElement("div");
        meter.className = "dock-compaction-meter";
        const track = document.createElement("div");
        track.className = "dock-compaction-track";
        const bBar = document.createElement("div");
        bBar.className = "dock-compaction-before";
        bBar.style.width = `${beforePct}%`;
        const aBar = document.createElement("div");
        aBar.className = "dock-compaction-after";
        aBar.style.width = `${afterPct}%`;
        track.append(bBar, aBar);

        const labels = document.createElement("div");
        labels.className = "dock-compaction-meter-labels";
        const left = document.createElement("span");
        const beforeStrong = document.createElement("strong");
        beforeStrong.textContent = hasWindow ? `${dm[1]} (${beforePct}%)` : dm[1];
        const afterStrong = document.createElement("strong");
        afterStrong.textContent = hasWindow ? `${dm[2]} (${afterPct}%)` : dm[2];
        left.append(document.createTextNode("Before "), beforeStrong, document.createTextNode(" → After "), afterStrong);
        labels.append(left);
        if (hasWindow) {
          const right = document.createElement("span");
          right.textContent = `Window ${fmtCompactTok(limit)}`;
          labels.append(right);
        }
        meter.append(track, labels);
        row.append(meter);
      }
      return row;
    }

    if (cleanDetail) {
      const meta = document.createElement("span");
      meta.className = "dock-compaction-meta";
      meta.textContent = cleanDetail;
      head.append(meta);
    }
    row.append(head);
    return row;
  }

  function formatDockMessageTime(rawIso, now = new Date()) {
    const raw = String(rawIso || "").trim();
    if (!raw) return {label: "", title: "", iso: ""};
    const d = new Date(raw);
    if (Number.isNaN(d.getTime())) return {label: "", title: "", iso: ""};
    const pad2 = n => String(n).padStart(2, "0");
    const yyyy = d.getFullYear();
    const mm = pad2(d.getMonth() + 1);
    const dd = pad2(d.getDate());
    const hh = pad2(d.getHours());
    const min = pad2(d.getMinutes());
    const ss = pad2(d.getSeconds());
    const ref = now instanceof Date && !Number.isNaN(now.getTime()) ? now : new Date();
    const sameDay = d.getFullYear() === ref.getFullYear()
      && d.getMonth() === ref.getMonth()
      && d.getDate() === ref.getDate();
    return {
      label: sameDay ? `${hh}:${min}` : `${mm}-${dd} ${hh}:${min}`,
      title: `${yyyy}-${mm}-${dd} ${hh}:${min}:${ss}`,
      iso: d.toISOString()
    };
  }

  // A reader owns its snapshot independently of the rapidly patched bubble.
  function openDockOutput(runId) {
    const current = epoch;
    const dialog = document.createElement("dialog");
    dialog.id = "dock-output-reader";
    dialog.setAttribute("aria-label", t("dock.archiveOpen"));
    const controls = document.createElement("div");
    const status = document.createElement("span");
    status.setAttribute("role", "status");
    const text = document.createElement("pre");
    text.tabIndex = 0;
    const button = (key, action) => {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.textContent = t(key);
      btn.onclick = action;
      controls.append(btn);
      return btn;
    };
    const offsets = [0];
    let index = 0, total = 0;
    const prev = button("dock.archivePrev", () => load(index - 1));
    const next = button("dock.archiveNext", () => load(index + 1));
    button("shell.close", () => dialog.close());
    dialog.append(controls, status, text);
    dialog.onclose = () => dialog.remove();
    document.body.append(dialog);
    dialog.showModal();
    async function load(page) {
      prev.disabled = next.disabled = true;
      const query = new URLSearchParams({zone, output_run:runId, offset:String(offsets[page])});
      if (total) query.set("total", String(total));
      try {
        const data = await request("/api/seats?" + query, {skipEtag:true});
        if (epoch !== current || !dialog.open) return dialog.remove();
        if (typeof data.text !== "string" || !(data.next > offsets[page] && data.next <= data.total)) throw Error();
        index = page;
        total = data.total;
        offsets[index + 1] = data.next;
        status.textContent = (offsets[index] + 1) + "–" + data.next + " / " + total + " B";
        text.textContent = data.text;
        text.scrollTop = 0;
        prev.disabled = index === 0;
        next.disabled = data.next === total;
      } catch {
        if (epoch !== current || !dialog.open) return dialog.remove();
        status.textContent = t("dock.archiveFailed");
        prev.disabled = index === 0;
        next.disabled = !total || offsets[index + 1] === total;
      }
    }
    load(0);
  }

  function syncDockOutputNotice(item, msg) {
    const archived = msg.archiveBytes || 0;
    const excerpt = msg.reportTruncated && !msg.fullReportLoaded;
    const prior = item.querySelector(":scope > .dock-output-notice");
    if (!archived && !excerpt) {
      prior?.remove();
      return;
    }
    const state = [Math.sign(archived), !!excerpt, !!msg.pending].join("/");
    if (prior?.dataset.state === state) return;
    prior?.remove();
    const notice = document.createElement("div");
    notice.className = "dock-output-notice";
    notice.dataset.state = state;
    if (archived < 0) notice.textContent = t("dock.archiveFailed");
    if (archived > 0) {
      const open = document.createElement("button");
      open.type = "button";
      open.textContent = t("dock.archiveOpen");
      open.onclick = () => openDockOutput(msg.liveRunId || msg.completedRunId);
      notice.append(t(msg.pending ? "dock.archiveTail" : "dock.archiveSaved"), " ", open);
    }
    if (excerpt) notice.append(" ", t("dock.reportExcerpt"));
    item.prepend(notice);
  }

  function buildDockMessageNode(msg) {
    const item = document.createElement("div");
    item.className = `dock-msg ${msg.role}${msg.pending ? " pending" : ""}${msg.error ? " error" : ""}${(msg.status === "cancelled" || msg.status === "interrupted") ? " cancelled" : ""}`;
    if (msg.role === "user") {
      if (msg.isSteer || msg.steeringStatus) {
        item.classList.add("is-steer");
        const steerBadge = document.createElement("span");
        steerBadge.className = "dock-steer-badge";
        steerBadge.textContent = "STEER";
        item.append(steerBadge);
      }
      if (msg.contextLabel) {
        const ctx = document.createElement("span");
        ctx.className = "dock-msg-ctx";
        ctx.textContent = msg.contextLabel;
        item.append(ctx);
      }
      if (msg.steeringStatus) {
        const status = document.createElement("span");
        status.className = "dock-msg-ctx";
        status.textContent = dockSteeringLabel(msg.steeringStatus);
        item.append(status);
      }
      const body = document.createElement("div");
      body.className = "dock-msg-body";
      renderDockMarkdown(body, msg.text);
      item.append(body);
    } else {
      const head = document.createElement("div");
      head.className = "dock-msg-head";
      const meta = document.createElement("div");
      meta.className = "dock-msg-meta";
      const metaLabel = document.createElement("span");
      metaLabel.textContent = [msg.caseId, msg.taskId, msg.seatLabel || dockSeatId || t("dock.agentDefault", "에이전트")].filter(Boolean).join(" / ");
      meta.append(metaLabel);
      const usageInfo = formatUsageInfo(msg.cacheUsage);
      if (usageInfo.label) {
        const chip = document.createElement("span");
        chip.className = "dock-usage-chip";
        chip.textContent = usageInfo.label;
        if (usageInfo.tooltip) chip.title = usageInfo.tooltip;
        meta.append(chip);
      }
      if (msg.status === "cancelled") {
        const badge = document.createElement("span");
        badge.className = "dock-status-chip";
        badge.textContent = t("dock.cancelledBadge", "중단됨");
        meta.append(badge);
      } else if (msg.status === "interrupted") {
        const badge = document.createElement("span");
        badge.className = "dock-status-chip";
        badge.textContent = t("dock.interruptedBadge", "연결 끊김");
        meta.append(badge);
      }
      head.append(meta);
      if (msg.pending && canOperate) {
        const headActions = document.createElement("div");
        headActions.className = "dock-head-actions";
        if (msg.caseId && msg.runSession) {
          const steerBtn = document.createElement("md-icon-button");
          steerBtn.type = "button";
          steerBtn.className = "dock-mini-btn is-icon-only";
          steerBtn.dataset.steerRun = msg.liveRunId;
          setDockIconBtn(steerBtn, "queue", t("dock.steer", "추가 지시"), t("dock.steer", "추가 지시"));
          steerBtn.onclick = () => selectDockDestination(msg.liveRunId);
          headActions.append(steerBtn);
        }
        const stopBtn = document.createElement("md-icon-button");
        stopBtn.type = "button";
        stopBtn.className = "dock-mini-btn is-icon-only dock-stop-btn";
        if (msg.liveRunId) stopBtn.dataset.stopRun = msg.liveRunId;
        if (msg.requestId) stopBtn.dataset.stopRequest = msg.requestId;
        stopBtn.disabled = Boolean(msg._stopping);
        const stopLabel = msg._stopping ? t("dock.stopping", "중단 중…") : t("dock.stop", "중단");
        setDockIconBtn(stopBtn, msg._stopping ? "stopping" : "stop", stopLabel, stopLabel);
        stopBtn.onclick = () => confirmStopDockMessage(dockSeatId, msg);
        headActions.append(stopBtn);
        if (msg.compacting) {
          const compactBadge = document.createElement("span");
          compactBadge.className = "dock-compacting-badge";
          const compactLabel = t("dock.compacting", "컨텍스트 압축 중");
          const partMatch = /part\s+(\d+\/\d+)/i.exec(msg.compactionNote || "");
          compactBadge.textContent = partMatch
            ? "↯ " + compactLabel + " " + partMatch[1]
            : "↯ " + compactLabel;
          if (msg.compactionNote) compactBadge.title = msg.compactionNote;
          head.append(compactBadge);
        }
        head.append(headActions);
      }

      const parsed = msg.pending || msg.error
        ? {thinking: msg.thinking || "", answer: msg.text}
        : splitThinkingFromText(msg.text, msg.thinking || "");

      const body = document.createElement("div");
      body.className = "dock-msg-body";

      if (!msg.pending && !msg.error) {
        const actions = document.createElement("div");
        actions.className = "dock-msg-actions";
        const sourceBtn = document.createElement("md-icon-button");
        sourceBtn.type = "button";
        sourceBtn.className = "dock-mini-btn is-icon-only";
        setDockIconBtn(sourceBtn, "code", t("dock.raw", "원문"), t("dock.viewRaw", "원문 보기"));
        let showRaw = false;
        sourceBtn.onclick = () => {
          showRaw = !showRaw;
          setDockIconBtn(sourceBtn, showRaw ? "doc" : "code", showRaw ? t("dock.formatted", "서식") : t("dock.raw", "원문"), showRaw ? t("dock.viewFormatted", "서식 보기") : t("dock.viewRaw", "원문 보기"));
          if (showRaw) {
            body.classList.remove("dock-md");
            body.replaceChildren();
            const pre = document.createElement("pre");
            pre.className = "dock-raw-pre";
            pre.textContent = parsed.answer;
            body.append(pre);
          } else {
            renderDockMarkdown(body, parsed.answer);
          }
        };
        const copyBtn = document.createElement("md-icon-button");
        copyBtn.type = "button";
        copyBtn.className = "dock-mini-btn is-icon-only";
        setDockIconBtn(copyBtn, "copy", t("dock.copy", "복사"), t("dock.copyReply", "응답 복사"));
        copyBtn.onclick = async () => {
          try {
            await navigator.clipboard.writeText(parsed.answer || msg.text || "");
            setDockIconBtn(copyBtn, "check", t("dock.copied", "복사됨"), t("dock.copied", "복사됨"));
            setTimeout(() => { setDockIconBtn(copyBtn, "copy", t("dock.copy", "복사"), t("dock.copyReply", "응답 복사")); }, 1400);
          } catch {
            showToast(t("dock.copyFailed", "클립보드에 복사하지 못했습니다."));
          }
        };
        const plainCopyBtn = document.createElement("md-icon-button");
        plainCopyBtn.type = "button";
        plainCopyBtn.className = "dock-mini-btn is-icon-only dock-copy-plain-btn";
        setDockIconBtn(plainCopyBtn, "copy-plain", t("dock.copyPlain", "서식 없이 복사"), t("dock.copyPlainTitle", "마크다운 서식을 제거한 순수 원문 복사"));
        plainCopyBtn.onclick = async () => {
          try {
            await navigator.clipboard.writeText(stripMarkdownToPlainText(parsed.answer || msg.text || ""));
            setDockIconBtn(plainCopyBtn, "check", t("dock.copied", "복사됨"), t("dock.copied", "복사됨"));
            setTimeout(() => { setDockIconBtn(plainCopyBtn, "copy-plain", t("dock.copyPlain", "서식 없이 복사"), t("dock.copyPlainTitle", "마크다운 서식을 제거한 순수 원문 복사")); }, 1400);
          } catch {
            showToast(t("dock.copyFailed", "클립보드에 복사하지 못했습니다."));
          }
        };
        actions.append(sourceBtn, copyBtn, plainCopyBtn);
        if (msg.caseId && msg.outputId && !msg.fullReportLoaded) {
          const reportBtn = document.createElement("md-icon-button");
          reportBtn.type = "button";
          reportBtn.className = "dock-mini-btn is-icon-only";
          const reportLabel = t("dock.report", "전체 보고서");
          setDockIconBtn(reportBtn, "report", reportLabel, reportLabel);
          reportBtn.onclick = async () => {
            reportBtn.disabled = true;
            const seat = dockSeatId, current = epoch;
            try {
              const data = await request("/api/cases?zone=" + encodeURIComponent(zone) + "&report_case=" + encodeURIComponent(msg.caseId));
              if (current !== epoch) return;
              const entry = data.cases?.find(c => c.case_id === msg.caseId)?.recent_outputs?.find(o => o.output_id === msg.outputId && o.seat_id === seat);
              if (!entry || (msg.reportTruncated && !entry.report)) throw new Error(t("dock.reportMissing", "이 보고서를 불러올 수 없습니다."));
              msg.text = entry.report || entry.excerpt || msg.text;
              msg.fullReportLoaded = true;
              replaceDockMessage(seat, msg);
            } catch (err) {
              if (current === epoch) showToast(err.message, {level:"error"});
              reportBtn.disabled = false;
            }
          };
          actions.prepend(reportBtn);
        }
        head.append(actions);
      }
      item.append(head);
      syncDockOutputNotice(item, msg);

      if (!msg._foldState || typeof msg._foldState !== "object") {
        msg._foldState = Object.create(null);
      }
      const isLive = Boolean(msg.pending && !msg._stopping);
      const isCancelled = Boolean(msg._stopping || msg.status === "cancelled" || msg.status === "interrupted" || msg.error);
      if (msg._stopping) item.dataset.stopping = "1";

      const contentHost = msg.pending ? document.createElement("div") : item;
      if (msg.pending) {
        contentHost.className = "dock-live-content";
      }
      if (msg.pending) {
        item.append(renderTurnProgressBar(msg.turnState || null, msg.startedAt || msg.createdAt || ""));
      }
      renderDockMessageStreamContent(contentHost, msg, {parsed, body, isLive, isCancelled});

      if (msg.pending) {
        item.append(contentHost);
        if (!msg._stopping) {
          const bar = document.createElement("md-linear-progress");
          bar.setAttribute("indeterminate", "");
          bar.className = "dock-runbar";
          item.append(bar);
        }
      }
      if (msg.changeSummary) {
        const banner = document.createElement("div");
        banner.className = "dock-change-banner";
        const summary = document.createElement("span");
        summary.className = "dock-change-summary";
        summary.textContent = msg.changeSummary;
        banner.append(summary);
        if (msg.changePath || msg.changeTarget) {
          const btn = document.createElement("button");
          btn.type = "button";
          btn.className = "dock-change-link";
          btn.textContent = t("dock.viewChange", "변경 보기");
          btn.onclick = async () => {
            const targetPath = msg.changePath || appPath();
            if (targetPath && targetPath !== appPath()) {
              go(targetPath);
              setTimeout(() => highlightTargetOnPage(msg.changeTarget), 350);
            } else {
              await refresh({silent: true});
              highlightTargetOnPage(msg.changeTarget);
            }
          };
          banner.append(btn);
        }
        item.append(banner);
      }
      if (Array.isArray(msg.uiCommands) && msg.uiCommands.length > 0) {
        for (const cmd of msg.uiCommands) {
          if (cmd && cmd.type === "diagram" && cmd.message) {
            item.append(createMermaidBlock(cmd.message, cmd.description || ""));
          }
        }
      }
      const rawReplayCmds = Array.isArray(msg.replayUiCommands) && msg.replayUiCommands.length > 0
        ? msg.replayUiCommands
        : (Array.isArray(msg.uiCommands) ? msg.uiCommands.filter(c => c && c.type !== "diagram") : []);
      const interactiveCmds = typeof sanitizeReplayUICommands === "function"
        ? sanitizeReplayUICommands(rawReplayCmds)
        : rawReplayCmds.filter(c => c && c.type && c.type !== "diagram");
      if (interactiveCmds.length > 0) {
        const hasFill = interactiveCmds.some(c => c.type === "fill");
        const attentionCount = interactiveCmds.filter(c => c.type === "attention" && (c.style || "coachmark") !== "pulse").length;
        const hasGuide = attentionCount > 0 || interactiveCmds.some(c => c.type === "highlight" || c.type === "scroll");
        const guideBtn = document.createElement("button");
        guideBtn.type = "button";
        guideBtn.className = "dock-guide-replay";
        if (attentionCount > 1) {
          guideBtn.textContent = hasFill
            ? t("dock.replayGuideAndFill", "단계별 안내 및 입력 다시 적용 ({n}단계)", {n: attentionCount})
            : t("dock.replayGuide", "단계별 화면 안내 다시 보기 ({n}단계)", {n: attentionCount});
        } else {
          guideBtn.textContent = hasFill
            ? (hasGuide ? t("dock.reapplyFillAndGuide", "입력값 및 화면 안내 다시 적용") : t("dock.reapplyFill", "입력값 다시 채우기"))
            : t("dock.replayScreenGuide", "화면 안내 다시 보기");
        }
        guideBtn.onclick = () => {
          if (typeof replayDockUICommands === "function") {
            replayDockUICommands(interactiveCmds, msg, guideBtn);
          } else {
            executeDockUICommands(interactiveCmds);
          }
        };
        item.append(guideBtn);
      }
    }
    const row = document.createElement("div");
    row.className = `dock-msg-row ${msg.role}`;
    const timeInfo = msg.pending ? {label: "", title: "", iso: ""} : formatDockMessageTime(msg.createdAt || msg.created_at || msg.ts);
    let timeEl = null;
    if (timeInfo.label) {
      timeEl = document.createElement("time");
      timeEl.className = "dock-msg-time";
      timeEl.setAttribute("datetime", timeInfo.iso);
      timeEl.title = timeInfo.title;
      timeEl.textContent = timeInfo.label;
    }
    if (msg.role === "user") {
      if (timeEl) row.append(timeEl);
      row.append(item);
    } else {
      row.append(item);
      if (timeEl) row.append(timeEl);
    }
    msg._el = row;
    return row;
  }

  function appendDockMessage(seatId, msg, before) {
    updateDockHeaderCounts();
    if (seatId !== dockSeatId) return;
    const box = $("dock-messages");
    if (!box) return;
    const wasPinned = dockPinnedToBottom;
    const prevScrollTop = box.scrollTop;
    const prevScrollHeight = box.scrollHeight;
    withDockScrollGuard(() => {
      box.querySelector(".dock-empty")?.remove();
      const node = buildDockMessageNode(msg);
      if (!dockPrefersReducedMotion()) {
        node.classList.add("is-entering");
        setTimeout(() => node.classList.remove("is-entering"), 200);
      }
      box.insertBefore(node, before?._el?.parentNode === box ? before._el : null);
      if (!wasPinned && before) {
        const delta = box.scrollHeight - prevScrollHeight;
        box.scrollTop = prevScrollTop + (delta > 0 ? delta : 0);
      }
    });
    if (!before || wasPinned) {
      scrollDockToBottom(!before && wasPinned);
    }
    syncDockStopButton();
  }

  function renderDockMessageStreamContent(contentHost, msg, {parsed = null, body = null, isLive = false, isCancelled = false} = {}) {
    if (!msg._foldState || typeof msg._foldState !== "object") {
      msg._foldState = Object.create(null);
    }
    const foldState = msg._foldState;
    const foldCounters = {thinking: 0, tool: 0};
    let activityGroupIdx = 0;
    const elapsedSec = msg.startedAt && msg.updatedAt
      ? Math.max(0, (Date.parse(msg.updatedAt) - Date.parse(msg.startedAt)) / 1000)
      : 0;
    const flushActivityEntries = (entries, isTrailing) => {
      if (!entries || entries.length === 0) return;
      const grp = createDockActivityGroup({
        entries,
        running: Boolean(isLive && isTrailing),
        cancelled: Boolean(!isLive && isCancelled),
        foldState,
        foldKey: `activity:${activityGroupIdx++}`,
        seatId: dockSeatId,
        elapsedSec: isTrailing ? elapsedSec : 0,
        counters: foldCounters
      });
      if (grp) contentHost.append(grp);
    };

    const hasStreamBlocks = !msg.error && Array.isArray(msg.streamBlocks) && msg.streamBlocks.length > 0;
    if (hasStreamBlocks) {
      const normalized = normalizeActivityBlocks(msg.streamBlocks, {isLive, cancelled: isCancelled});
      let pendingEntries = [];
      for (const blk of normalized) {
        if (!blk || !blk.kind) continue;
        if (blk.kind === "thinking") {
          if (blk.text) pendingEntries.push({kind: "thinking", text: blk.text});
        } else if (blk.kind === "tool") {
          if (Array.isArray(blk.items) && blk.items.length) {
            for (const tc of blk.items) {
              pendingEntries.push({kind: "tool", tool: tc});
            }
          }
        } else if (blk.kind === "compaction") {
          pendingEntries.push({
            kind: "compaction",
            active: Boolean(blk.active && isLive),
            cancelled: Boolean(blk.cancelled),
            detail: blk.detail || ""
          });
        } else if (blk.kind === "subagent") {
          pendingEntries.push({
            kind: "subagent",
            status: blk.status,
            role: blk.role || "subagent",
            detail: blk.detail || ""
          });
        } else if (blk.kind === "harness") {
          pendingEntries.push({kind: "harness", tag: blk.tag || "harness", detail: blk.detail || ""});
        } else if (blk.kind === "text" && blk.text) {
          flushActivityEntries(pendingEntries, false);
          pendingEntries = [];
          const segBody = document.createElement("div");
          segBody.className = "dock-msg-body";
          renderDockMarkdown(segBody, blk.text);
          contentHost.append(segBody);
        }
      }
      flushActivityEntries(pendingEntries, true);
    } else {
      const fallbackEntries = [];
      const thinkingText = parsed ? parsed.thinking : msg.thinking;
      if (thinkingText) fallbackEntries.push({kind: "thinking", text: thinkingText});
      if (Array.isArray(msg.toolCalls) && msg.toolCalls.length > 0) {
        const normTools = normalizeActivityBlocks([{kind: "tool", lines: msg.toolCalls}], {isLive, cancelled: isCancelled});
        for (const b of normTools) {
          if (b.kind === "tool" && Array.isArray(b.items)) {
            for (const tc of b.items) fallbackEntries.push({kind: "tool", tool: tc});
          }
        }
      }
      flushActivityEntries(fallbackEntries, true);

      const targetBody = body || (() => {
        const el = document.createElement("div");
        el.className = "dock-msg-body";
        return el;
      })();
      if (msg.pending || msg.error) {
        targetBody.textContent = msg.text;
      } else {
        renderDockMarkdown(targetBody, parsed ? parsed.answer : msg.text);
      }
      contentHost.append(targetBody);
    }
  }

  function patchPendingDockMessageInPlace(prevRow, msg) {
    if (!prevRow?.isConnected || !msg?.pending || msg.role !== "assistant" || msg.error) return false;
    const item = prevRow.querySelector(":scope > .dock-msg.pending");
    const contentHost = item?.querySelector(":scope > .dock-live-content");
    if (!item || !contentHost) return false;
    if (Boolean(item.dataset.stopping === "1") !== Boolean(msg._stopping)) return false;
    syncDockOutputNotice(item, msg);
    const turnbar = item.querySelector(":scope > .nerv-turnbar");
    if (turnbar) {
      patchTurnProgressBar(turnbar, msg.turnState || null);
    }
    const staging = document.createElement("div");
    const isLive = Boolean(msg.pending && !msg._stopping);
    const isCancelled = Boolean(msg._stopping || msg.status === "cancelled" || msg.status === "interrupted" || msg.error);
    renderDockMessageStreamContent(staging, msg, {isLive, isCancelled});
    reconcileLiveStreamChildren(contentHost, Array.from(staging.children));
    return true;
  }

  let lastDockMetaSyncSig = "";

  function replaceDockMessage(seatId, msg) {
    updateDockHeaderCounts();
    if (seatId !== dockSeatId) return;
    const box = $("dock-messages");
    if (!box) return;
    const wasPinned = dockPinnedToBottom;
    const prevScrollTop = box.scrollTop;
    let patchedInPlace = false;
    withDockScrollGuard(() => {
      const prev = msg._el;
      if (patchPendingDockMessageInPlace(prev, msg)) {
        patchedInPlace = true;
      } else {
        const next = buildDockMessageNode(msg);
        if (prev?.isConnected) {
          prev.replaceWith(next);
        } else {
          box.append(next);
        }
      }
      if (!wasPinned && Math.abs(box.scrollTop - prevScrollTop) > 1) {
        box.scrollTop = prevScrollTop;
      }
    });
    if (wasPinned) scrollDockToBottom(true);
    const metaSig = JSON.stringify([
      seatId, Boolean(msg.pending), msg.caseId || "", Number(msg.tokensUsed || 0),
      msg.turnState?.phase || "", msg.turnState?.activeToolName || "", Boolean(msg.compacting)
    ]);
    if (!patchedInPlace || metaSig !== lastDockMetaSyncSig) {
      lastDockMetaSyncSig = metaSig;
      syncDockStopButton();
      syncDockFactsBar();
      syncDockStageStrip();
      syncGlobalTurnbar();
    }
  }

  function renderDockMessages({forceBottom = false} = {}) {
    updateDockHeaderCounts();
    const box = $("dock-messages");
    const messages = getDockMessages();
    if (!box) return;
    const seatChanged = dockRenderedSeatId !== dockSeatId;
    dockRenderedSeatId = dockSeatId;
    const shouldStickToBottom = forceBottom || seatChanged || dockPinnedToBottom;
    const prevScrollTop = box.scrollTop;
    if (shouldStickToBottom) {
      dockPinnedToBottom = true;
    }
    withDockScrollGuard(() => {
      box.replaceChildren();
      if (messages.length === 0) {
        const empty = document.createElement("p");
        empty.className = "dock-empty";
        empty.textContent = t("dock.emptyHint", "현재 화면이나 선택한 항목에 대해 질문하거나 수정을 요청해 보세요.");
        box.append(empty);
        return;
      }
      for (const msg of messages) {
        box.append(buildDockMessageNode(msg));
      }
      if (shouldStickToBottom) {
        box.scrollTop = box.scrollHeight;
      } else {
        box.scrollTop = prevScrollTop;
      }
    });
    if (shouldStickToBottom && messages.length > 0) {
      scrollDockToBottom(true);
    } else if (messages.length === 0) {
      const btn = $("dock-scroll-bottom");
      if (btn) btn.hidden = true;
    }
    syncDockStopButton();
    syncDockSessionControlsBar();
    syncDockFactsBar();
    syncDockStageStrip();
    syncDockPendingInboxBanner();
    syncGlobalTurnbar();
  }

  // --- MAGI Session Context Compaction & Council Mode Controls (CASE-NERV-736) ---
  function stripMarkdownToPlainText(raw) {
    let text = String(raw || "");
    text = text.replace(/```[a-zA-Z0-9_-]*\n?([\s\S]*?)```/g, "$1");
    text = text.replace(/`([^`]+)`/g, "$1");
    text = text.replace(/!\[([^\]]*)\]\([^)]*\)/g, "$1");
    text = text.replace(/\[([^\]]+)\]\([^)]*\)/g, "$1");
    text = text.replace(/^#{1,6}\s+/gm, "");
    text = text.replace(/^\s*>\s?/gm, "");
    text = text.replace(/(\*\*|__)(.*?)\1/g, "$2");
    text = text.replace(/(\*|_)(.*?)\1/g, "$2");
    text = text.replace(/~~(.*?)~~/g, "$1");
    text = text.replace(/^\s*[-*+]\s+/gm, "• ");
    return text.replace(/\n{3,}/g, "\n\n").trim();
  }

  const sessionControlStateMap = new Map();
  let dockSessionControlsBound = false;

  function sessionControlKey(seatId, sessionId) {
    return JSON.stringify([typeof epoch === "number" ? epoch : 0, typeof workspaceID === "string" ? workspaceID : "", zone, seatId, sessionId]);
  }

  function getSessionControlEntry(seatId, sessionId) {
    const key = sessionControlKey(seatId, sessionId);
    let entry = sessionControlStateMap.get(key);
    if (!entry) {
      entry = {
        seatId: String(seatId || "").trim(),
        sessionId: String(sessionId || "").trim(),
        supported: false,
        loaded: false,
        contextPercent: 0,
        councilEnabled: null,
        councilReadable: false,
        compacting: false,
        togglingCouncil: false,
        error: ""
      };
      sessionControlStateMap.set(key, entry);
    }
    return entry;
  }

  async function loadSessionControls(seatId, sessionId, onUpdate) {
    const cleanSeat = String(seatId || "").trim();
    const cleanSess = String(sessionId || "").trim();
    if (!cleanSeat || !cleanSess) return null;
    const entry = getSessionControlEntry(cleanSeat, cleanSess);
    try {
      const url = "/api/seats/" + encodeURIComponent(cleanSeat) + "/sessions/" + encodeURIComponent(cleanSess)
        + "/controls?zone=" + encodeURIComponent(zone || "secure");
      entry.loading = true;
      const data = await request(url);
      entry.loaded = true;
      entry.supported = Boolean(data?.supported);
      entry.contextPercent = Number(data?.context_percent || 0);
      entry.councilReadable = Boolean(data?.council_readable);
      entry.councilEnabled = entry.councilReadable && typeof data?.council_enabled === "boolean"
        ? data.council_enabled
        : null;
      if (!entry.compacting && Boolean(data?.compacting)) {
        entry.compacting = true;
      }
      entry.error = data?.error ? String(data.error) : "";
    } catch (err) {
      entry.loaded = true;
      entry.error = String(err?.message || err || "");
    }
    entry.loading = false;
    if (typeof onUpdate === "function") onUpdate(entry);
    return entry;
  }

  async function triggerSessionCompact(seatId, sessionId, onUpdate) {
    const cleanSeat = String(seatId || "").trim();
    const cleanSess = String(sessionId || "").trim();
    if (!cleanSeat || !cleanSess) return false;
    const entry = getSessionControlEntry(cleanSeat, cleanSess);
    // In-flight guard keyed by (seatId, sessionId) survives panel re-renders.
    if (entry.compacting) return false;
    entry.compacting = true;
    entry.error = "";
    if (typeof onUpdate === "function") onUpdate(entry);
    try {
      const url = "/api/seats/" + encodeURIComponent(cleanSeat) + "/sessions/" + encodeURIComponent(cleanSess)
        + "/compact?zone=" + encodeURIComponent(zone || "secure");
      await request(url, {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: JSON.stringify({session_id: cleanSess})
      });
      showToast(t("dock.sessionControls.compactDone", "세션 컨텍스트를 압축했습니다."), {level: "success",timeout:2000});
      return true;
    } catch (err) {
      entry.error = String(err?.message || err || t("dock.sessionControls.compactFailed", "컨텍스트 압축에 실패했습니다."));
      showToast(entry.error, {level: "error"});
      return false;
    } finally {
      entry.compacting = false;
      if (typeof onUpdate === "function") onUpdate(entry);
    }
  }

  async function toggleSessionCouncilMode(seatId, sessionId, onUpdate) {
    const cleanSeat = String(seatId || "").trim();
    const cleanSess = String(sessionId || "").trim();
    if (!cleanSeat || !cleanSess) return false;
    const entry = getSessionControlEntry(cleanSeat, cleanSess);
    if (entry.togglingCouncil || !entry.councilReadable) return false;
    const nextEnabled = !Boolean(entry.councilEnabled);
    const confirmMsg = nextEnabled
      ? t("dock.sessionControls.councilEnableConfirm", "카운슬 중간 검토를 켜면 프롬프트·컨텍스트 캐시 적중률에 영향을 줄 수 있습니다. 계속할까요?")
      : t("dock.sessionControls.councilDisableConfirm", "카운슬 중간 검토를 끄면 프롬프트·컨텍스트 캐시 구성이 바뀝니다. 계속할까요?");
    if (typeof window !== "undefined" && typeof window.confirm === "function" && !window.confirm(confirmMsg)) {
      return false;
    }
    entry.togglingCouncil = true;
    entry.error = "";
    if (typeof onUpdate === "function") onUpdate(entry);
    try {
      const url = "/api/seats/" + encodeURIComponent(cleanSeat) + "/sessions/" + encodeURIComponent(cleanSess)
        + "/council-mode?zone=" + encodeURIComponent(zone || "secure");
      const res = await request(url, {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: JSON.stringify({session_id: cleanSess, enabled: nextEnabled})
      });
      entry.councilEnabled = typeof res?.council_enabled === "boolean" ? res.council_enabled : nextEnabled;
      entry.councilReadable = true;
      showToast(entry.councilEnabled
        ? t("dock.sessionControls.councilEnabledToast", "카운슬 모드를 켰습니다.")
        : t("dock.sessionControls.councilDisabledToast", "카운슬 모드를 껐습니다."), {level: "success",timeout:2000});
      return true;
    } catch (err) {
      entry.error = String(err?.message || err || t("dock.sessionControls.councilFailed", "카운슬 모드 변경에 실패했습니다."));
      showToast(entry.error, {level: "error"});
      return false;
    } finally {
      entry.togglingCouncil = false;
      if (typeof onUpdate === "function") onUpdate(entry);
    }
  }

  function applySessionControlsToElements(bar, ctxEl, compactBtn, councilBtn, errEl, entry) {
    if (!bar) return;
    if (!entry || !entry.supported) {
      bar.hidden = true;
      return;
    }
    bar.hidden = false;
    if (ctxEl) {
      const pct = Math.max(0, Math.min(100, Math.round(Number(entry.contextPercent || 0))));
      ctxEl.textContent = t("dock.sessionControls.contextPct", "컨텍스트 {pct}%", {pct});
    }
    if (compactBtn) {
      compactBtn.disabled = Boolean(entry.compacting);
      compactBtn.textContent = entry.compacting
        ? t("dock.sessionControls.compacting", "압축 중…")
        : t("dock.sessionControls.compact", "압축");
    }
    if (councilBtn) {
      councilBtn.disabled = Boolean(entry.togglingCouncil || !entry.councilReadable);
      if (entry.togglingCouncil) {
        councilBtn.textContent = t("dock.sessionControls.councilApplying", "카운슬 적용 중…");
      } else if (!entry.councilReadable) {
        councilBtn.textContent = t("dock.sessionControls.councilUnknown", "카운슬: 확인 불가");
      } else {
        councilBtn.textContent = entry.councilEnabled
          ? t("dock.sessionControls.councilOn", "카운슬: ON")
          : t("dock.sessionControls.councilOff", "카운슬: OFF");
      }
      councilBtn.classList.toggle("is-active", Boolean(entry.councilReadable && entry.councilEnabled));
    }
    if (errEl) {
      errEl.textContent = entry.error || "";
      errEl.hidden = !entry.error;
    }
  }

  function activeDockSessionIdForSeat(seatId) {
    const clean = String(seatId || "").trim();
    if (!clean) return "";
    const dest = $("dock-destination")?.value || "";
    if (dest.startsWith("case:")) return dockCaseBindings.get(dest.slice(5))?.assigned_session || "";
    if (dest && dest !== "chat" && dest !== "workspace") {
      return dockCaseRuns.find(run => run.run_id === dest && run.seat_id === clean)?.session_id || "";
    }
    if (currentDockConversation() === "private") return dockPrivateSession || "";
    return String(dockSessionBySeat?.[clean] || "").trim();
  }

  function syncDockSessionControlsBar() {
    const bar = $("dock-session-controls");
    const ctxEl = $("dock-ctx-usage");
    const compactBtn = $("dock-compact-btn");
    const councilBtn = $("dock-council-btn");
    const errEl = $("dock-session-ctrl-err");
    if (!bar) return;
    if (!dockSessionControlsBound) {
      dockSessionControlsBound = true;
      if (compactBtn) {
        compactBtn.addEventListener("click", () => {
          const sid = dockSeatId;
          const sess = activeDockSessionIdForSeat(sid);
          triggerSessionCompact(sid, sess, e => {
            if (sid === dockSeatId && sess === activeDockSessionIdForSeat(sid) && e === getSessionControlEntry(sid, sess)) {
              applySessionControlsToElements(bar, ctxEl, compactBtn, councilBtn, errEl, e);
            }
          });
        });
      }
      if (councilBtn) {
        councilBtn.addEventListener("click", () => {
          const sid = dockSeatId;
          const sess = activeDockSessionIdForSeat(sid);
          toggleSessionCouncilMode(sid, sess, e => {
            if (sid === dockSeatId && sess === activeDockSessionIdForSeat(sid) && e === getSessionControlEntry(sid, sess)) {
              applySessionControlsToElements(bar, ctxEl, compactBtn, councilBtn, errEl, e);
            }
          });
        });
      }
    }
    const sid = String(dockSeatId || "").trim();
    const sess = activeDockSessionIdForSeat(sid);
    if (!canOperate || zone !== "secure" || !sid || !sess) {
      bar.hidden = true;
      return;
    }
    const entry = getSessionControlEntry(sid, sess);
    applySessionControlsToElements(bar, ctxEl, compactBtn, councilBtn, errEl, entry);
    if (!entry.loaded && !entry.loading) {
      loadSessionControls(sid, sess, e => {
        if (dockSeatId === sid && activeDockSessionIdForSeat(sid) === sess && e === getSessionControlEntry(sid, sess)) {
          applySessionControlsToElements(bar, ctxEl, compactBtn, councilBtn, errEl, e);
        }
      });
    }
  }

  function mountCaseSessionControlsBar(hostEl, seatId, sessionId) {
    if (!hostEl) return;
    const sid = String(seatId || "").trim();
    const sess = String(sessionId || "").trim();
    hostEl.replaceChildren();
    if (!canOperate || zone !== "secure" || !sid || !sess) return;
    const bar = document.createElement("div");
    bar.className = "case-session-controls";
    bar.hidden = true;
    const ctxEl = document.createElement("span");
    ctxEl.className = "badge neutral dock-ctx-usage";
    const compactBtn = document.createElement("button");
    compactBtn.type = "button";
    compactBtn.className = "session-ctrl-btn";
    const councilBtn = document.createElement("button");
    councilBtn.type = "button";
    councilBtn.className = "session-ctrl-btn";
    const errEl = document.createElement("span");
    errEl.className = "session-ctrl-err";
    errEl.hidden = true;
    bar.append(ctxEl, compactBtn, councilBtn, errEl);
    hostEl.append(bar);

    const redraw = e => {
      if (!bar.isConnected) return;
      applySessionControlsToElements(bar, ctxEl, compactBtn, councilBtn, errEl, e);
    };
    compactBtn.addEventListener("click", () => triggerSessionCompact(sid, sess, redraw));
    councilBtn.addEventListener("click", () => toggleSessionCouncilMode(sid, sess, redraw));
    const entry = getSessionControlEntry(sid, sess);
    redraw(entry);
    loadSessionControls(sid, sess, redraw);
  }

  // --- CASE-NERV-738: StageStrip, Session Facts Bar, Global Turnbar, Pending Inbox Banner ---
  let caseTurnActive = false;
  let dockPendingBannerBound = false;

  function normalizeStageStepStatus(raw) {
    const s = String(raw || "").trim().toLowerCase();
    if (s === "done" || s === "completed" || s === "passed") return "done";
    if (s === "running" || s === "in_progress" || s === "active") return "running";
    if (s === "failed" || s === "error" || s === "blocked" || s === "alert") return "failed";
    return "waiting";
  }

  function patchStageStrip(container, stepsInput, caseState = "") {
    if (!container) return;
    let steps = [];
    if (typeof stepsInput === "string") {
      try {
        const parsed = JSON.parse(stepsInput);
        if (Array.isArray(parsed)) steps = parsed;
      } catch { steps = []; }
    } else if (Array.isArray(stepsInput)) {
      steps = stepsInput;
    }
    if (!steps.length) {
      container.hidden = true;
      return;
    }
    container.hidden = false;
    container.classList.add("nerv-stage-strip");

    const normalized = steps.map((st, idx) => ({
      key: String(st?.key || st?.step_id || st?.id || `step-${idx}`),
      title: String(st?.title || st?.content || st?.step || st?.text || `${idx + 1}`).trim(),
      status: normalizeStageStepStatus(st?.status || (st?.completed ? "done" : "waiting"))
    }));

    const anyStarted = normalized.some(s => s.status !== "waiting");
    const allDone = normalized.length > 0 && normalized.every(s => s.status === "done");
    const anyFailed = normalized.some(s => s.status === "failed");
    const endDone = allDone || caseState === "verified" || caseState === "closed";

    const flow = [
      {key: "__start__", title: t("dock.stageStrip.start", "시작"), status: anyStarted ? "done" : "waiting", boundary: true},
      ...normalized,
      {key: "__end__", title: t("dock.stageStrip.end", "끝"), status: endDone ? "done" : (anyFailed ? "failed" : "waiting"), boundary: true}
    ];

    if (!container._stageStripNodes) {
      container._stageStripNodes = new Map();
    }
    const nodeMap = container._stageStripNodes;
    const keepKeys = new Set(flow.map(f => f.key));
    for (const [k, rec] of nodeMap.entries()) {
      if (!keepKeys.has(k)) {
        rec.arrow?.remove();
        rec.node?.remove();
        nodeMap.delete(k);
      }
    }

    for (let i = 0; i < flow.length; i++) {
      const item = flow[i];
      let rec = nodeMap.get(item.key);
      if (!rec) {
        let arrow = null;
        if (i > 0) {
          arrow = document.createElement("span");
          arrow.className = "stage-strip-arrow";
          arrow.setAttribute("aria-hidden", "true");
          arrow.textContent = "→";
        }
        const node = document.createElement("span");
        node.className = item.boundary ? "stage-strip-node is-boundary" : "stage-strip-node";
        node.dataset.stepKey = item.key;
        const dot = document.createElement("span");
        dot.className = "stage-strip-dot";
        dot.setAttribute("aria-hidden", "true");
        const label = document.createElement("span");
        label.className = "stage-strip-label";
        node.append(dot, label);
        rec = {arrow, node, label};
        nodeMap.set(item.key, rec);
        if (arrow) container.append(arrow);
        container.append(node);
      }
      if (rec.node.dataset.status !== item.status) {
        rec.node.dataset.status = item.status;
      }
      if (rec.label.textContent !== item.title) {
        rec.label.textContent = item.title;
      }
      if (rec.node.title !== item.title) {
        rec.node.title = item.title;
      }
    }
  }

  function extractTodosFromStreamOutput(rawOutput) {
    if (!rawOutput) return [];
    const lines = String(rawOutput).split("\n");
    for (let i = lines.length - 1; i >= 0; i--) {
      const ln = lines[i].trim();
      if (!ln.startsWith("{") || !ln.endsWith("}")) continue;
      if (!ln.includes('"todos"') && !ln.includes('"plan"')) continue;
      try {
        const obj = JSON.parse(ln);
        const list = Array.isArray(obj?.todos) ? obj.todos : (Array.isArray(obj?.plan) ? obj.plan : null);
        if (list && list.length > 0) return list;
      } catch {}
    }
    return [];
  }

  function syncDockStageStrip() {
    const strip = $("dock-stage-strip");
    if (!strip) return;
    const thread = getDockMessages(dockSeatId);
    let steps = [];
    for (let i = thread.length - 1; i >= 0; i--) {
      const m = thread[i];
      if (m && m.liveOutput) {
        steps = extractTodosFromStreamOutput(m.liveOutput);
        if (steps.length > 0) break;
      }
    }
    patchStageStrip(strip, steps);
  }

  function shortFolderLabel(rawPath) {
    const clean = String(rawPath || "").trim().replace(/\/+$/, "");
    if (!clean) return "";
    const parts = clean.split("/").filter(Boolean);
    if (parts.length <= 2) return clean;
    return "…/" + parts.slice(-2).join("/");
  }

  function syncDockFactsBar() {
    const bar = $("dock-facts-bar");
    if (!bar) return;
    const sid = String(dockSeatId || "").trim();
    const seat = Array.isArray(dockSeats) ? dockSeats.find(s => s && s.seat_id === sid) : null;
    if (!seat) {
      bar.hidden = true;
      return;
    }
    bar.hidden = false;
    const sess = activeDockSessionIdForSeat(sid);
    const ctrl = sess ? getSessionControlEntry(sid, sess) : null;
    const thread = getDockMessages(sid);
    let usage = null;
    for (let i = thread.length - 1; i >= 0; i--) {
      if (thread[i]?.cacheUsage) { usage = thread[i].cacheUsage; break; }
    }

    const facts = [];
    const model = String(seat.model || seat.delegate || "").trim();
    if (model) {
      facts.push({key: "model", label: t("dock.facts.model", "모델"), value: model, title: model});
    }
    const ctxLimit = resolveCompactionContextLimit(sid);
    let ctxPct = null;
    if (ctrl && typeof ctrl.context_ratio === "number" && ctrl.context_ratio >= 0) {
      ctxPct = Math.round(ctrl.context_ratio * 100);
    } else if (usage?.last_input_tokens > 0 && ctxLimit > 0) {
      ctxPct = Math.min(100, Math.round((usage.last_input_tokens / ctxLimit) * 100));
    }
    if (ctxPct !== null) {
      facts.push({key: "context", label: t("dock.facts.context", "컨텍스트"), value: `${ctxPct}%`, tone: ctxPct >= 80 ? "warn" : ""});
    }
    const inp = Number(usage?.input_tokens || 0);
    const read = Number(usage?.read_tokens || 0);
    if (inp > 0 && read >= 0) {
      const cachePct = Math.round((read / inp) * 100);
      facts.push({key: "cache", label: t("dock.facts.cache", "캐시"), value: `${cachePct}%`});
    }
    const folder = String(seat.folder || seat.start_dir || "").trim();
    if (folder) {
      facts.push({key: "folder", label: t("dock.facts.folder", "폴더"), value: shortFolderLabel(folder), title: folder});
    }
    const isBusy = Boolean(typeof dockBusy$ !== "undefined" && dockBusy$ ? dockBusy$.getValue() : false);
    const streamEl = $("stream");
    const streamOffline = Boolean(streamEl && (streamEl.dataset?.state === "offline" || streamEl.dataset?.state === "reconnecting" || streamEl.classList?.contains("offline") || streamEl.classList?.contains("reconnecting")));
    const connVal = isBusy
      ? t("dock.facts.running", "실행 중")
      : (streamOffline ? t("dock.facts.reconnecting", "재연결 중") : t("dock.facts.connected", "연결됨"));
    facts.push({key: "conn", label: t("dock.facts.status", "상태"), value: connVal, tone: isBusy ? "active" : (streamOffline ? "warn" : "ok")});

    bar.replaceChildren();
    for (const f of facts) {
      const chip = document.createElement("span");
      chip.className = "dock-fact-chip" + (f.tone ? ` is-${f.tone}` : "");
      chip.dataset.fact = f.key;
      if (f.title) chip.title = f.title;
      const k = document.createElement("span");
      k.className = "dock-fact-key";
      k.textContent = f.label;
      const v = document.createElement("strong");
      v.className = "dock-fact-val";
      v.textContent = f.value;
      chip.append(k, v);
      bar.append(chip);
    }
  }

  function hasVisibleLocalProgressIndicator(dockActive) {
    const pageProg = $("page-progress");
    if (pageProg && !pageProg.hidden) return true;
    const confirmWrap = $("confirm-progress-wrap");
    if (confirmWrap && !confirmWrap.hidden) return true;
    const planBanner = $("release-plan-progress-banner");
    if (planBanner && !planBanner.hidden && planBanner.classList?.contains("is-running")) return true;
    const drawer = $("dock-drawer");
    const isDockVisible = typeof dockOpen !== "undefined"
      ? Boolean(dockOpen)
      : Boolean(drawer && !drawer.hidden && !drawer.classList?.contains("is-closing"));
    if (dockActive && isDockVisible) return true;
    const view = $("nerv-view");
    if (view && typeof view.querySelector === "function") {
      if (view.querySelector("md-linear-progress:not([hidden]), .dock-activity-spinner, .live-activity-stream, .workload-kcard.is-running")) {
        return true;
      }
      if (caseTurnActive && view.querySelector(".nerv-stage-strip, .case-live-output, .run-live-card")) {
        return true;
      }
    }
    return false;
  }

  function syncGlobalTurnbar() {
    const bar = $("global-turnbar");
    const dockActive = Boolean(typeof dockBusy$ !== "undefined" && dockBusy$ ? dockBusy$.getValue() : false);
    const active = dockActive || Boolean(caseTurnActive);
    const showBar = active && !hasVisibleLocalProgressIndicator(dockActive);
    if (bar) {
      bar.hidden = !showBar;
    }
    if (typeof document !== "undefined" && document.body) {
      document.body.classList.toggle("is-turn-active", showBar);
    }
  }

  function setCaseTurnActive(active) {
    caseTurnActive = Boolean(active);
    syncGlobalTurnbar();
  }

  function findMatchingPendingInboxItems(payloadText, seatId, focusedCaseId, activeCaseRuns) {
    if (!payloadText) return [];
    let data = null;
    try { data = JSON.parse(payloadText); } catch { return []; }
    const items = Array.isArray(data?.items) ? data.items.filter(it => it && !it.resolved) : [];
    if (!items.length) return [];
    const assignees = data?.assignees || {};
    const caseSeats = data?.case_seats || {};
    const activeCaseIds = new Set();
    if (focusedCaseId) activeCaseIds.add(focusedCaseId);
    for (const r of (activeCaseRuns || [])) {
      if (r && r.case_id && (!seatId || r.seat_id === seatId)) activeCaseIds.add(r.case_id);
    }
    return items.filter(it => {
      const cid = String(it.case_id || "");
      const did = String(it.decision_id || "");
      if (cid && activeCaseIds.has(cid)) return true;
      if (seatId) {
        const assigned = String(assignees[did] || caseSeats[cid] || it.seat_id || "");
        if (assigned && assigned === seatId) return true;
      }
      return false;
    });
  }

  function syncDockPendingInboxBanner() {
    const banner = $("dock-pending-inbox-banner");
    const textEl = $("dock-pending-inbox-text");
    const openBtn = $("dock-open-inbox-drawer-btn");
    if (!banner || !textEl) return;
    if (!dockPendingBannerBound && openBtn) {
      dockPendingBannerBound = true;
      openBtn.addEventListener("click", () => {
        const focusId = banner.dataset.focusDecisionId || "";
        if (typeof openInboxDrawer === "function") {
          openInboxDrawer(focusId);
        }
      });
    }
    const inboxSnap = inboxState$ ? inboxState$.getValue() : null;
    const payloadText = inboxSnap?.payloadText || "";
    const focusedCaseId = (dockFocused && dockFocused.kind === "case") ? String(dockFocused.id || "") : "";
    const matched = findMatchingPendingInboxItems(payloadText, dockSeatId, focusedCaseId, dockCaseRuns);
    if (!matched.length) {
      banner.hidden = true;
      banner.dataset.focusDecisionId = "";
      return;
    }
    const first = matched[0];
    const summary = String(first.title || first.summary || first.kind || "").trim();
    textEl.textContent = matched.length === 1
      ? t("dock.pendingInbox.single", "결재 대기 1건 · {summary}", {summary: summary || first.decision_id})
      : t("dock.pendingInbox.multi", "결재 대기 {count}건 · {summary}", {count: matched.length, summary: summary || first.decision_id});
    banner.dataset.focusDecisionId = String(first.decision_id || "");
    banner.hidden = false;
  }

  if (typeof dockBusy$ !== "undefined" && dockBusy$) {
    dockBusy$.subscribe(() => {
      syncGlobalTurnbar();
      syncDockFactsBar();
    });
  }
  if (typeof inboxState$ !== "undefined" && inboxState$) {
    inboxState$.subscribe(() => {
      syncDockPendingInboxBanner();
    });
  }

  if (typeof window !== "undefined") {
    window.__nervSessionControls = {
      load: loadSessionControls,
      compact: triggerSessionCompact,
      toggleCouncil: toggleSessionCouncilMode,
      getState: getSessionControlEntry,
      mountCaseControls: mountCaseSessionControlsBar,
      patchStageStrip,
      setCaseTurnActive,
      syncDockFactsBar,
      syncDockPendingInboxBanner,
      stripMarkdownToPlainText
    };
  }

