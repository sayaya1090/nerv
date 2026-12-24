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

  function buildDockMessageNode(msg) {
    const item = document.createElement("div");
    item.className = `dock-msg ${msg.role}${msg.pending ? " pending" : ""}${msg.error ? " error" : ""}${(msg.status === "cancelled" || msg.status === "interrupted") ? " cancelled" : ""}`;
    if (msg.role === "user") {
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
          const steerBtn = document.createElement("button");
          steerBtn.type = "button";
          steerBtn.className = "dock-mini-btn is-icon-only";
          steerBtn.dataset.steerRun = msg.liveRunId;
          setDockIconBtn(steerBtn, "queue", t("dock.steer", "추가 지시"), t("dock.steer", "추가 지시"));
          steerBtn.onclick = () => selectDockDestination(msg.liveRunId);
          headActions.append(steerBtn);
        }
        const stopBtn = document.createElement("button");
        stopBtn.type = "button";
        stopBtn.className = "dock-mini-btn is-icon-only dock-stop-btn";
        if (msg.liveRunId) stopBtn.dataset.stopRun = msg.liveRunId;
        if (msg.requestId) stopBtn.dataset.stopRequest = msg.requestId;
        stopBtn.disabled = Boolean(msg._stopping);
        const stopLabel = msg._stopping ? t("dock.stopping", "중단 중…") : t("dock.stop", "중단");
        setDockIconBtn(stopBtn, msg._stopping ? "stopping" : "stop", stopLabel, stopLabel);
        stopBtn.onclick = () => stopDockMessage(dockSeatId, msg);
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
        const sourceBtn = document.createElement("button");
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
        const copyBtn = document.createElement("button");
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
        actions.append(sourceBtn, copyBtn);
        if (msg.caseId && msg.outputId && !msg.fullReportLoaded) {
          const reportBtn = document.createElement("button");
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
              if (!entry) throw new Error(t("dock.reportMissing", "이 보고서를 불러올 수 없습니다."));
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

      if (!msg._foldState || typeof msg._foldState !== "object") {
        msg._foldState = Object.create(null);
      }
      const foldState = msg._foldState;
      let thinkingIdx = 0;
      let toolIdx = 0;

      const appendThinkingBlock = (parent, thinkingText) => {
        if (!thinkingText) return;
        const firstLine = thinkingText.split("\n").map(s => s.trim()).find(Boolean) || "";
        const prev = firstLine.length > 68 ? firstLine.slice(0, 67) + "…" : firstLine;
        parent.append(createDockFold({
          kind: "thinking",
          title: t("dock.thinkingTitle", "생각 과정"),
          preview: prev,
          bodyText: thinkingText,
          isMarkdown: true,
          foldState,
          foldKey: `thinking:${thinkingIdx++}`
        }));
      };
      const appendToolCallsBlock = (parent, lines) => {
        if (!Array.isArray(lines) || lines.length === 0) return;
        const toolsWrap = document.createElement("div");
        toolsWrap.className = "dock-tools-list";
        for (const line of lines) {
          const tc = parseToolCallLine(line);
          const previewSrc = summarizeToolArgsPreview(tc.args) || tc.out || "";
          const preview = previewSrc.length > 68 ? previewSrc.slice(0, 67) + "…" : previewSrc;
          toolsWrap.append(createDockFold({
            kind: tc.failed ? "failed" : "tool",
            title: tc.name,
            preview,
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
                rawEl.textContent = tc.raw;
                bodyEl.append(rawEl);
              }
            },
            failed: tc.failed,
            foldState,
            foldKey: `tool:${toolIdx++}`
          }));
        }
        parent.append(toolsWrap);
      };

      const hasStreamBlocks = !msg.error && Array.isArray(msg.streamBlocks) && msg.streamBlocks.length > 0;
      if (hasStreamBlocks) {
        for (const blk of msg.streamBlocks) {
          if (!blk || !blk.kind) continue;
          if (blk.kind === "thinking") {
            appendThinkingBlock(item, blk.text);
          } else if (blk.kind === "tool") {
            appendToolCallsBlock(item, blk.lines);
          } else if (blk.kind === "compaction") {
            const isActiveCompaction = Boolean(blk.active && msg.pending);
            item.append(renderDockCompactionCard(isActiveCompaction, blk.detail || "", dockSeatId));
          } else if (blk.kind === "subagent") {
            const row = document.createElement("div");
            const st = blk.status === "fail" ? "fail" : (blk.status === "done" ? "done" : "running");
            row.className = `dock-subagent-row is-${st}`;
            const badge = document.createElement("span");
            badge.className = "dock-subagent-badge";
            badge.textContent = st === "fail"
              ? t("dock.subagentFail", "서브에이전트 실패")
              : (st === "done" ? t("dock.subagentDone", "서브에이전트 완료") : t("dock.subagentRunning", "서브에이전트 실행"));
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
            item.append(row);
          } else if (blk.kind === "text" && blk.text) {
            const segBody = document.createElement("div");
            segBody.className = "dock-msg-body";
            renderDockMarkdown(segBody, blk.text);
            item.append(segBody);
          }
        }
      } else {
        appendThinkingBlock(item, parsed.thinking);
        appendToolCallsBlock(item, msg.toolCalls);

        if (msg.pending || msg.error) {
          body.textContent = msg.text;
        } else {
          renderDockMarkdown(body, parsed.answer);
        }
        item.append(body);
      }

      if (msg.pending) {
        const bar = document.createElement("md-linear-progress");
        bar.setAttribute("indeterminate", "");
        bar.className = "dock-runbar";
        item.append(bar);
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
        const interactiveCmds = msg.uiCommands.filter(c => c && c.type !== "diagram");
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
          guideBtn.onclick = () => executeDockUICommands(interactiveCmds);
          item.append(guideBtn);
        }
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

  function replaceDockMessage(seatId, msg) {
    updateDockHeaderCounts();
    if (seatId !== dockSeatId) return;
    const box = $("dock-messages");
    if (!box) return;
    const wasPinned = dockPinnedToBottom;
    const prevScrollTop = box.scrollTop;
    withDockScrollGuard(() => {
      const prev = msg._el;
      const next = buildDockMessageNode(msg);
      if (prev?.isConnected) {
        prev.replaceWith(next);
      } else {
        box.append(next);
      }
      if (!wasPinned) {
        box.scrollTop = prevScrollTop;
      }
    });
    if (wasPinned) scrollDockToBottom(true);
    syncDockStopButton();
  }

  function renderDockMessages() {
    updateDockHeaderCounts();
    const box = $("dock-messages");
    const messages = getDockMessages();
    if (!box) return;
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
    });
    if (messages.length > 0) scrollDockToBottom(true);
    syncDockStopButton();
  }

  function extractFocusFromElement(target) {
    const view = $("nerv-view");
    if (!view || !target || !view.contains(target)) return null;
    const attrEl = target.closest("[data-release-id], [data-case-id], [data-issue-id], [data-issue-row], [data-handoff], [data-artifact-ref], [data-node-id]");
    if (attrEl) {
      if (attrEl.dataset.releaseId) return {kind: "release", id: attrEl.dataset.releaseId, label: attrEl.dataset.releaseId, path: appPath()};
      if (attrEl.dataset.caseId) return {kind: "case", id: attrEl.dataset.caseId, label: attrEl.dataset.caseId, path: appPath()};
      if (attrEl.dataset.issueId || attrEl.dataset.issueRow) {
        const iid = attrEl.dataset.issueId || attrEl.dataset.issueRow;
        const rowEl = attrEl.dataset.issueRow ? attrEl : attrEl.closest("[data-issue-row]");
        const titleEl = rowEl?.querySelector(".issue-triage-title");
        const title = (titleEl?.textContent || "").trim();
        return {kind: "issue", id: iid, label: title && title.length <= 48 ? title : iid, path: appPath()};
      }
      if (attrEl.dataset.handoff) return {kind: "handoff", id: attrEl.dataset.handoff, label: attrEl.dataset.handoff, path: appPath()};
      if (attrEl.dataset.artifactRef) {
        const ref = attrEl.dataset.artifactRef;
        const rawTitle = (attrEl.dataset.artifactTitle || attrEl.querySelector(".hub-wiki-item-title, .hub-wiki-doc-title")?.textContent || "").trim();
        return {kind: "artifact", id: ref, label: rawTitle && rawTitle.length <= 48 ? rawTitle : ref, path: appPath()};
      }
      if (attrEl.dataset.nodeId) return {kind: "node", id: attrEl.dataset.nodeId, label: attrEl.dataset.nodeId, path: appPath()};
    }
    const card = target.closest("md-outlined-card, .kanban-card, .issue-triage-row, tr, .fg-node, article");
    if (!card) return null;
    const text = (card.textContent || "").trim();
    const m = text.match(/\b(REL-[A-Za-z0-9._-]+|CASE-[A-Za-z0-9._-]+|ISS-[A-Za-z0-9._-]+|dec_[A-Za-z0-9._-]+)\b/);
    if (!m) {
      const projEl = target.closest("[data-project-id]");
      if (projEl?.dataset?.projectId) {
        const titleEl = projEl.querySelector("h3, h4, .title, strong");
        const title = (titleEl?.textContent || "").trim();
        return {kind: "stage", id: projEl.dataset.projectId, label: title && title.length <= 48 ? title : projEl.dataset.projectId, path: appPath()};
      }
      return null;
    }
    const id = m[1];
    const kind = id.startsWith("REL-") ? "release"
      : id.startsWith("CASE-") ? "case"
      : id.startsWith("ISS-") ? "issue"
      : "decision";
    const headingEl = card.querySelector("h2, h3, h4, .title, strong");
    const rawHeading = (headingEl?.textContent || "").replace(id, "").trim();
    const label = rawHeading && rawHeading.length <= 48 ? rawHeading : id;
    return {kind, id, label, path: appPath()};
  }

  function dockSteeringLabel(status) {
    switch (status) {
      case "applied": return t("dock.applied", "지시를 받은 턴 완료");
      case "delivered": return t("dock.delivered", "에이전트에 전달됨");
      case "unconfirmed": return t("dock.unconfirmed", "수신 미확인");
      default: return t("dock.registered", "지시 접수");
    }
  }

  // Pin a draft to its destination as soon as typing begins. A stream update
  // must never redirect a private question or move a directive to a new run.
  function syncDockDestination() {
    const sel = $("dock-destination");
    if (!sel) return;
    const runs = canOperate ? dockCaseRuns.filter(run => run.seat_id === dockSeatId) : [];
    const focused = dockFocused?.kind === "case" ? runs.filter(run => run.case_id === dockFocused.id) : runs;
    const shared = Boolean(dockPrivateSession);
    const bound = dockFocused?.kind === "case" ? dockCaseBindings.get(dockFocused.id) : null;
    const caseTarget = shared && bound?.assigned_seat === dockSeatId ? "case:" + bound.case_id : "";
    let value = dockDestination;
    if (value === null || (value === "" && !$("dock-input").value)) {
      if (dockPrivateSelected) value = "chat";
      else if (focused.length === 1) value = focused[0].run_id;
      else if (!focused.length && caseTarget) value = caseTarget;
      else value = runs.length ? "" : shared ? "workspace" : "chat";
    }
    const options = [];
    if (value === "") options.push(["", t("dock.choose", "받는 작업 선택")]);
    if (shared) options.push(["workspace", t("dock.shared", "워크스페이스 대화")]);
    options.push(["chat", shared ? t("dock.privateMode","개인 대화") : t("dock.private", "일반 대화")]);
    if (caseTarget) options.push([caseTarget, bound.case_id + " · " + t("dock.caseChat","케이스 대화")]);
    for (const run of runs) {
      const parts = [run.case_id, run.task_id, run.delegate].filter(Boolean);
      if (runs.some(other => other !== run && other.case_id === run.case_id && other.task_id === run.task_id && other.delegate === run.delegate)) parts.push(run.run_id);
      options.push([run.run_id, parts.join(" · ")]);
    }
    const expired = value && !options.some(([id]) => id === value);
    if (expired) options.push([value, t("dock.runEnded", "선택한 실행이 종료되었습니다.")]);
    const signature = JSON.stringify(options);
    if (sel.dataset.options !== signature) {
      sel.replaceChildren(...options.map(([id, label]) => makeDockMdSelectOption(id, label, id === value)));
      sel.dataset.options = signature;
    }
    syncDockMdSelectValue(sel, value);
    const activeOpt = options.find(([id]) => id === value);
    sel.title = activeOpt ? activeOpt[1] : "";
    sel.disabled = Boolean(dockSteerSubmission);
    sel.hidden = options.length === 1;
    const sendBtn = $("dock-send");
    sendBtn.disabled = Boolean(expired || dockSteerSubmission);
    $("dock-input").readOnly = Boolean(dockSteerSubmission);
    const isQueue = runs.some(r => r.run_id === value);
    const sendLabel = isQueue ? t("dock.queue", "지시 등록") : t("dock.send", "전송");
    sendBtn.classList.toggle("is-queue", isQueue);
    setDockIconBtn(sendBtn, isQueue ? "queue" : "send", sendLabel, sendLabel);
    syncDockStopButton();
  }

  function findDockStoppableMsg(seatId) {
    if (!seatId || !canOperate) return null;
    const thread = getDockMessages(seatId);
    const dest = $("dock-destination")?.value || "";
    if (dest && dest !== "chat" && dest !== "workspace" && !dest.startsWith("case:")) {
      const selected = thread.find(m => m.role === "assistant" && m.pending && m.liveRunId === dest);
      if (selected) return selected;
    }
    const activeConsult = thread.find(m => m.role === "assistant" && m.pending && !m.caseId && m.liveRunId);
    if (activeConsult) return activeConsult;
    const queuedConsult = thread.find(m => m.role === "assistant" && m.pending && !m.caseId);
    if (queuedConsult) return queuedConsult;
    return null;
  }

  function syncDockStopButton() {
    const stopBtn = $("dock-stop");
    const target = findDockStoppableMsg(dockSeatId);
    emitDockBusy(Boolean(target || dockSteerSubmission));
    if (!stopBtn) return;
    stopBtn.hidden = !target;
    stopBtn.disabled = Boolean(target?._stopping);
    const label = target?._stopping ? t("dock.stopping", "중단 중…") : t("dock.stop", "중단");
    setDockIconBtn(stopBtn, target?._stopping ? "stopping" : "stop", label, label);
  }

  async function stopDockMessage(seatId, msg) {
    if (!seatId || !msg || !msg.pending || msg._stopping || !canOperate) return;
    const current = epoch;
    msg._stopping = true;
    msg._stoppedByUser = true;
    replaceDockMessage(seatId, msg);
    syncDockStopButton();
    try {
      if (msg.caseId) {
        await request("/api/cases/" + encodeURIComponent(msg.caseId) + "/steer?zone=" + encodeURIComponent(zone), {
          method: "POST",
          headers: {"Content-Type": "application/json"},
          body: JSON.stringify({
            action: "interrupt",
            run_id: msg.liveRunId || "",
            seat_id: seatId,
            session_id: msg.runSession || ""
          })
        });
        if (current !== epoch) return;
        showToast(`${msg.caseId} · ${t("dock.stopped", "사용자에 의해 실행이 중단되었습니다.")}`);
        queueDockLiveRefresh(0);
        return;
      }
      const res = await request(`/api/seats/${encodeURIComponent(seatId)}/cancel`, {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: JSON.stringify({
          run_id: msg.liveRunId || "",
          request_id: msg.requestId || "",
          session_id: msg.runSession || dockSessionBySeat[seatId] || ""
        })
      });
      if (current !== epoch) return;
      if (!res?.interrupted_count && msg._abortController) {
        msg._abortController.abort();
      } else if (!msg._abortController) {
        queueDockLiveRefresh(0);
      }
      showToast(t("dock.stopped", "사용자에 의해 실행이 중단되었습니다."));
    } catch (err) {
      if (current !== epoch) return;
      if (msg._abortController) {
        msg._abortController.abort();
        showToast(t("dock.stopped", "사용자에 의해 실행이 중단되었습니다."));
      } else {
        msg._stopping = false;
        msg._stoppedByUser = false;
        replaceDockMessage(seatId, msg);
        showToast(err?.message || t("dock.stopFailed", "실행 중단에 실패했습니다."), {level: "error"});
      }
    } finally {
      if (current === epoch) syncDockStopButton();
    }
  }

  function dockDraftKey() {
    const session = dockPrivateSession || dockSessionBySeat[dockSeatId];
    return session ? JSON.stringify(["nerv.dock.draft", workspaceID, zone, dockSeatId, session]) : "";
  }

  function selectDockDestination(value) {
    if (dockSteerSubmission) return;
    dockDestination = value;
    dockPrivateSelected = Boolean(dockPrivateSession && value === "chat");
    syncDockDestination();
    emitDockTarget();
    const input = $("dock-input");
    const key = dockDraftKey();
    if (key && input.value) {
      if (value === "chat") localStorage.setItem(key, input.value);
      else localStorage.removeItem(key);
    }
    input.focus();
  }

  function resetDockDestination() {
    dockPrivateSelected = false;
    dockDestination = null;
    dockSteerSubmission = null;
  }

  async function sendDockSteering(run, directive) {
    const current = epoch;
    dockSteerSubmission = run;
    dockDestination = run.run_id;
    syncDockDestination();
    setDockDrawerOpen(true);
    try {
      const res = await request("/api/cases/" + encodeURIComponent(run.case_id) + "/steer?zone=" + encodeURIComponent(zone), {
        method:"POST", headers:{"Content-Type":"application/json"},
        body:JSON.stringify({action:"nudge", run_id:run.run_id, seat_id:run.seat_id, session_id:run.session_id, directive})
      });
      if (current !== epoch) return;
      const entry = res.entry;
      if (!entry?.steer_id) throw new Error(t("dock.noReceipt", "추가 지시의 접수를 확인할 수 없습니다."));
      const thread = getDockMessages(run.seat_id);
      if (!thread.some(m => m.inquiryId === entry.steer_id)) {
        const msg = {role:"user", inquiryId:entry.steer_id, steeringStatus:entry.delivery_status || "registered", text:entry.directive, contextLabel:run.case_id, createdAt:entry.created_at || new Date().toISOString()};
        thread.push(msg);
        appendDockMessage(run.seat_id, msg);
      }
      if (dockSteerSubmission === run) {
        $("dock-input").value = "";
        $("dock-input").dispatchEvent(new Event("input"));
        dockDestination = null;
      }
      showToast(run.case_id + " · " + dockSteeringLabel(entry.delivery_status));
    } catch (err) {
      if (current === epoch) {
        if (err.status === 409) {
          dockCaseRuns = dockCaseRuns.filter(r => r.run_id !== run.run_id);
          queueDockLiveRefresh(0);
        }
        showToast(err.status === 409 ? t("dock.runEnded", "선택한 실행이 종료되었습니다.") : err.message, {level:"error"});
      }
    } finally {
      if (dockSteerSubmission === run) {
        dockSteerSubmission = null;
        syncDockDestination();
      }
    }
  }

  let dockBoundOnce = false;
  function ensureDockBound() {
    if (dockBoundOnce) return;
    dockBoundOnce = true;
    setupAgentDock();
  }
  function syncSetupDockDisplay(bridge) {
    if (!bridge || !bridge.active) return;
    const dockEl = $("agent-dock");
    if (dockEl) dockEl.hidden = false;
    const seatSel = $("dock-seat");
    if (seatSel) {
      seatSel.replaceChildren(makeDockMdSelectOption(bridge.seatId, bridge.seatLabel, true));
      syncDockMdSelectValue(seatSel, bridge.seatId);
    }
    dockSeatId = bridge.seatId;
    const thread = getDockMessages(bridge.seatId);
    if (thread.length === 0) {
      thread.push({
        role: "assistant",
        seatLabel: bridge.seatLabel,
        text: bridge.mode === "workspace"
          ? t("setup.chatWelcomeWorkspace", "새 워크스페이스에 연결할 로컬 Git 저장소 경로를 입력해 주시면 커넥터·에이전트·스테이지 초안을 바로 채워드립니다.")
          : t("setup.chatWelcomeInitial", "안녕하세요! NERV 첫 프로비저닝을 도와드릴게요. 연결할 로컬 Git 저장소 경로(예: ~/IdeaProjects/my-app)를 알려주시면 구조를 분석해 단계별 구성 초안을 자동으로 채워드립니다."),
      });
    }
    renderDockMessages();
    setDockDrawerOpen(true);
  }

  function setupAgentDock() {
    dockBoundOnce = true;
    const toggle = $("dock-toggle");
    const collapse = $("dock-collapse");
    const posBtn = $("dock-position");
    const expandBtn = $("dock-expand");
    const resizeHandle = $("dock-resize-handle");
    const drawer = $("dock-drawer");
    const dockEl = $("agent-dock");
    const clearBtn = $("dock-clear");
    const seatSel = $("dock-seat");
    const ctxClear = $("dock-context-clear");
    const form = $("dock-form");
    const input = $("dock-input");
    const sendBtn = $("dock-send");
    const stopBtn = $("dock-stop");
    if (stopBtn) {
      stopBtn.onclick = () => {
        const target = findDockStoppableMsg(dockSeatId);
        if (target) stopDockMessage(dockSeatId, target);
      };
    }
    const scrollBottomBtn = $("dock-scroll-bottom");
    const msgBox = $("dock-messages");
    const view = $("nerv-view");

    const destination = $("dock-destination");
    if (destination && !destination.dataset.bound) {
      destination.dataset.bound = "1";
      destination.addEventListener("change", () => selectDockDestination(destination.value));
    }
    const mobileDockMQ = window.matchMedia?.("(max-width: 960px)");
    const syncDockPickerPositioning = () => {
      const mode = mobileDockMQ?.matches ? "fixed" : "popover";
      for (const picker of [seatSel, destination]) {
        if (!picker) continue;
        if (picker.getAttribute("menu-positioning") !== mode) {
          picker.setAttribute("menu-positioning", mode);
        }
        if ("menuPositioning" in picker && picker.menuPositioning !== mode) {
          picker.menuPositioning = mode;
        }
      }
    };
    syncDockPickerPositioning();
    mobileDockMQ?.addEventListener?.("change", syncDockPickerPositioning);
    const autoSizeInput = () => {
      if (!input) return;
      input.style.height = "auto";
      input.style.height = `${Math.min(140, Math.max(36, input.scrollHeight))}px`;
    };
    const restoreSeatDraft = () => {
      if (!input) return;
      const key = dockDraftKey();
      input.value = key ? (localStorage.getItem(key) || "") : "";
      if (input.value) {
        dockDestination = "chat";
        dockPrivateSelected = Boolean(dockPrivateSession);
      }
      syncDockDestination();
      autoSizeInput();
    };
    if (input) {
      input.addEventListener("input", () => {
        if (input.value && dockDestination === null) dockDestination = destination.value;
        if (!input.value && !dockSteerSubmission) {
          dockDestination = null;
          syncDockDestination();
        }
        const key = dockDraftKey();
        if (key) {
          if (!input.value) localStorage.removeItem(key);
          else if (destination.value === "chat") localStorage.setItem(key, input.value);
        }
        dockInputHistory.reset();
        autoSizeInput();
      });
      input.addEventListener("keydown", e => {
        if ((e.key === "ArrowUp" || e.key === "ArrowDown") && !e.shiftKey && !e.altKey && !e.ctrlKey && !e.metaKey && !e.isComposing) {
          const histKey = dockHistoryKey();
          const nextVal = dockInputHistory.navigate(
            histKey,
            e.key === "ArrowUp" ? "up" : "down",
            input.value,
            input.selectionStart ?? input.value.length,
            input.selectionEnd ?? input.value.length
          );
          if (nextVal !== null) {
            e.preventDefault();
            input.value = nextVal;
            const pos = nextVal.length;
            try { input.setSelectionRange(pos, pos); } catch {}
            autoSizeInput();
            return;
          }
        }
        if (e.key === "Enter" && e.altKey && !e.ctrlKey && !e.metaKey && !e.isComposing) {
          e.preventDefault();
          input.setRangeText("\n", input.selectionStart, input.selectionEnd, "end");
          input.dispatchEvent(new Event("input", {bubbles:true}));
          return;
        }
        if (e.key === "Enter" && !e.shiftKey && !e.altKey && !e.ctrlKey && !e.metaKey && !e.isComposing) {
          e.preventDefault();
          form.requestSubmit();
        }
      });
    }
    if (dockEl && !dockEl.dataset.clearanceObserved) {
      dockEl.dataset.clearanceObserved = "1";
      if (typeof ResizeObserver !== "undefined") {
        new ResizeObserver(() => syncDockClearance()).observe(dockEl);
      }
      window.addEventListener("resize", syncDockClearance, {passive: true});
    }
    if (msgBox && scrollBottomBtn) {
      msgBox.addEventListener("scroll", syncDockScrollButton, {passive: true});
      if (typeof ResizeObserver !== "undefined") {
        new ResizeObserver(() => {
          if (dockPinnedToBottom) msgBox.scrollTop = msgBox.scrollHeight;
          else syncDockScrollButton();
        }).observe(msgBox);
      }
      scrollBottomBtn.onclick = () => {
        dockPinnedToBottom = true;
        msgBox.scrollTo({top: msgBox.scrollHeight, behavior: "smooth"});
      };
    }

    let dockExpanded = false;
    const savedHeight = Number(localStorage.getItem("nerv.dock.height") || "0");
    if (drawer && savedHeight >= 180) {
      drawer.style.height = `${Math.min(savedHeight, Math.round(window.innerHeight * 0.84))}px`;
    }
    const savedWidth = Number(localStorage.getItem("nerv.dock.width") || "0");
    if (savedWidth >= 280) {
      document.documentElement.style.setProperty("--nerv-dock-w", `${Math.min(savedWidth, 680)}px`);
    }
    const syncExpandUI = () => {
      if (dockEl) dockEl.classList.toggle("expanded", dockExpanded);
      if (drawer) drawer.classList.toggle("expanded", dockExpanded);
      if (expandBtn) {
        setDockIconBtn(
          expandBtn,
          dockExpanded ? "compress" : "expand",
          dockExpanded ? t("dock.defaultSize", "기본 크기") : t("dock.expand", "크게 보기"),
          dockExpanded ? t("dock.restoreDefaultSize", "기본 크기로 복원") : t("dock.expand", "크게 보기")
        );
      }
    };
    setDockIconBtn(clearBtn, "clear", t("dock.clear", "대화 비우기"), t("dock.clear", "대화 비우기"));
    setDockIconBtn(collapse, "collapse", t("dock.collapse", "접기"), t("dock.collapseTitle", "대화창 접기"));
    syncExpandUI();
    if (posBtn) posBtn.onclick = () => {
      dockPosition = dockPosition === "right" ? "bottom" : "right";
      localStorage.setItem("nerv.dock.pos", dockPosition);
      dockExpanded = false;
      syncExpandUI();
      if (dockPosition === "right") setDockDrawerOpen(true);
      else syncDockPositionClasses();
    };
    if (expandBtn) expandBtn.onclick = () => {
      dockExpanded = !dockExpanded;
      if (drawer && dockExpanded && dockPosition === "bottom") drawer.style.height = "";
      syncExpandUI();
    };
    if (resizeHandle && drawer) {
      const startDrag = (startX, startY) => {
        const isRight = dockPosition === "right";
        const startRect = (isRight && dockEl ? dockEl : drawer).getBoundingClientRect();
        dockExpanded = false;
        syncExpandUI();
        drawer.classList.add("resizing");
        if (dockEl) dockEl.classList.add("resizing");
        document.body.classList.add("dock-resizing");
        const onMove = (clientX, clientY) => {
          if (isRight) {
            const nextW = Math.max(280, Math.min(Math.min(680, Math.round(window.innerWidth * 0.55)), Math.round(startRect.width + (startX - clientX))));
            document.documentElement.style.setProperty("--nerv-dock-w", `${nextW}px`);
          } else {
            const nextH = Math.max(180, Math.min(Math.round(window.innerHeight * 0.84), Math.round(startRect.height + (startY - clientY))));
            drawer.style.height = `${nextH}px`;
          }
        };
        const handleMouseMove = e => onMove(e.clientX, e.clientY);
        const handleTouchMove = e => { if (e.touches?.[0]) onMove(e.touches[0].clientX, e.touches[0].clientY); };
        const endDrag = () => {
          drawer.classList.remove("resizing");
          if (dockEl) dockEl.classList.remove("resizing");
          document.body.classList.remove("dock-resizing");
          if (isRight && dockEl) {
            const finalW = Math.round(dockEl.getBoundingClientRect().width);
            if (finalW >= 280) localStorage.setItem("nerv.dock.width", String(finalW));
          } else {
            const finalH = Math.round(drawer.getBoundingClientRect().height);
            if (finalH >= 180) localStorage.setItem("nerv.dock.height", String(finalH));
          }
          window.removeEventListener("mousemove", handleMouseMove);
          window.removeEventListener("mouseup", endDrag);
          window.removeEventListener("touchmove", handleTouchMove);
          window.removeEventListener("touchend", endDrag);
        };
        window.addEventListener("mousemove", handleMouseMove);
        window.addEventListener("mouseup", endDrag);
        window.addEventListener("touchmove", handleTouchMove, {passive: true});
        window.addEventListener("touchend", endDrag);
      };
      resizeHandle.addEventListener("mousedown", e => { e.preventDefault(); startDrag(e.clientX, e.clientY); });
      resizeHandle.addEventListener("touchstart", e => { if (e.touches?.[0]) startDrag(e.touches[0].clientX, e.touches[0].clientY); }, {passive: true});
    }
    syncDockPositionClasses();

    if (toggle) toggle.onclick = () => setDockDrawerOpen(!dockOpen);
    if (collapse) collapse.onclick = () => setDockDrawerOpen(false);
    if (clearBtn) clearBtn.onclick = () => {
      if (dockSeatId) {
        dockMessagesBySeat[dockSeatId] = [];
        dockUnreadBySeat[dockSeatId] = 0;
      }
      renderDockMessages();
    };
    if (seatSel && !seatSel.dataset.bound) {
      seatSel.dataset.bound = "1";
      seatSel.addEventListener("change", () => {
        resetDockDestination();
        dockSeatId = seatSel.value;
        if (dockOpen) markDockSeatRead(dockSeatId);
        updateDockSeatTitle();
        emitDockTarget();
        emitDockBusy();
        renderDockMessages();
        restoreSeatDraft();
      });
    }
    if (ctxClear) ctxClear.onclick = () => setContextFocus(null);

    if (view && !view.dataset.dockFocusBound) {
      view.dataset.dockFocusBound = "1";
      view.addEventListener("click", e => {
        const focus = extractFocusFromElement(e.target);
        if (focus) setContextFocus(focus);
      });
    }

    if (form) {
      form.onsubmit = async e => {
        e.preventDefault();
        if (!input || dockSteerSubmission || sendBtn.disabled) return;
        const question = input.value.trim();
        if (!question) { input.focus(); return; }
        dockInputHistory.push(dockHistoryKey(), question);
        if (setupDockBridge && setupDockBridge.active) {
          const bridge = setupDockBridge;
          input.value = "";
          autoSizeInput();
          setDockDrawerOpen(true);
          const thread = getDockMessages(bridge.seatId);
          const reqId = `setup_${Date.now()}`;
          const userMsg = {role: "user", requestId: reqId, text: question, contextLabel: bridge.seatLabel, createdAt: new Date().toISOString()};
          thread.push(userMsg);
          appendDockMessage(bridge.seatId, userMsg);
          const pendingMsg = {role: "assistant", requestId: reqId, seatLabel: bridge.seatLabel, text: t("setup.dock.thinking", "프로비저닝 초안을 분석하는 중…"), pending: true};
          thread.push(pendingMsg);
          appendDockMessage(bridge.seatId, pendingMsg);
          try {
            const reply = await bridge.send(question);
            pendingMsg.pending = false;
            pendingMsg.text = reply;
            pendingMsg.createdAt = new Date().toISOString();
            replaceDockMessage(bridge.seatId, pendingMsg);
          } catch (err) {
            pendingMsg.pending = false;
            pendingMsg.error = true;
            pendingMsg.text = err?.message || String(err);
            pendingMsg.createdAt = new Date().toISOString();
            replaceDockMessage(bridge.seatId, pendingMsg);
          }
          return;
        }
        if (!dockSeatId) {
          showToast(t("dock.selectSeatFirst", "대화할 에이전트를 먼저 선택해 주세요."));
          return;
        }
        if (!destination.value) {
          showToast(t("dock.choose", "받는 작업 선택"));
          destination.focus();
          return;
        }
        const recipient = destination.value;
        const caseID = recipient.startsWith("case:") ? recipient.slice(5) : "";
        const conversation = caseID ? "case" : recipient === "workspace" ? "workspace" : "private";
        if (!caseID && recipient !== "chat" && recipient !== "workspace") {
          const run = dockCaseRuns.find(r => r.run_id === destination.value && r.seat_id === dockSeatId);
          if (run && canOperate) await sendDockSteering(run, question);
          return;
        }
        const currentEpoch = epoch;
        const requestId = Array.from(crypto.getRandomValues(new Uint8Array(16)), b => b.toString(16).padStart(2, "0")).join("");
        const targetSeatId = dockSeatId;
        const requestSessionId = caseID ? dockCaseBindings.get(caseID)?.assigned_session : (conversation === "private" && dockPrivateSession) || dockSessionBySeat[targetSeatId] || "";
        const selectedSeat = dockSeats.find(s => s.seat_id === targetSeatId);
        const seatLabel = selectedSeat?.display_name || selectedSeat?.name || targetSeatId;
        const ctxPayload = {
          page: currentPageLabel(),
          path: appPath(),
          zone: zone || "secure",
          workspace_id: workspaceID || ""
        };
        if (dockFocused && dockFocused.id) {
          ctxPayload.focused_kind = dockFocused.kind;
          ctxPayload.focused_id = dockFocused.id;
          ctxPayload.focused_label = dockFocused.label;
        }
        if (dockLastChange?.seat_id === targetSeatId && dockLastChange.session_id === requestSessionId && dockLastChange.target) {
          ctxPayload.last_change_target = dockLastChange.target;
          ctxPayload.last_change_summary = dockLastChange.summary || "";
        }
        const audience = dockPrivateSession ? (destination.querySelector("md-select-option[selected]")?.textContent?.trim() || destination.title || "") : "";
        const contextChipText = [audience, dockFocused?.id || ctxPayload.page].filter(Boolean).join(" · ");
        input.value = "";
        const dKey = dockDraftKey();
        if (dKey) localStorage.removeItem(dKey);
        autoSizeInput();
        dockDestination = null;
        syncDockDestination();
        setDockDrawerOpen(true);

        const thread = getDockMessages(targetSeatId);
        const waitingForAnswer = thread.some(m => m.role === "assistant" && m.pending && !m.caseId);
        const abortController = new AbortController();
        const userMsg = {role: "user", requestId, text: question, contextLabel: contextChipText, createdAt: new Date().toISOString()};
        thread.push(userMsg);
        appendDockMessage(targetSeatId, userMsg);
        const pendingMsg = {role: "assistant", requestId, seatLabel, text: waitingForAnswer ? t("dock.waitTurn", "앞선 대화 턴의 응답을 기다리는 중…") : t("dock.preparingAnswer", "응답을 정리하는 중입니다..."), pending: true, _abortController: abortController};
        thread.push(pendingMsg);
        appendDockMessage(targetSeatId, pendingMsg);



        try {
          const res = await request(`/api/seats/${encodeURIComponent(targetSeatId)}/ask`, {
            method: "POST",
            signal: abortController.signal,
            headers: {"Content-Type": "application/json"},
            body: JSON.stringify({
              request_id: requestId, session_id: requestSessionId, conversation, ...(caseID ? {case_id:caseID} : {}),
              question,
              context: ctxPayload
            })
          });
          if (currentEpoch !== epoch) return;
          if (!dockSessionBySeat[targetSeatId] && res?.session_id) {
            dockSessionBySeat[targetSeatId] = String(res.session_id);
          }
          if (res?.inquiry_id) {
            userMsg.inquiryId = String(res.inquiry_id);
            pendingMsg.inquiryId = String(res.inquiry_id);
          }
          pendingMsg._abortController = null;
          pendingMsg._stopping = false;
          pendingMsg.liveRunId = "";
          pendingMsg.pending = false;
          pendingMsg.status = res?.status || "";
          pendingMsg.error = Boolean(res?.error);
          pendingMsg.createdAt = res?.completed_at || res?.updated_at || res?.created_at || new Date().toISOString();
          pendingMsg.text = res?.error || res?.answer || res?.message || t("dock.replyReceived", "응답을 받았습니다.");
          if (res?.thinking) pendingMsg.thinking = res.thinking;
          if (Array.isArray(res?.tool_calls) && res.tool_calls.length > 0) {
            pendingMsg.toolCalls = res.tool_calls;
          }
          pendingMsg.streamBlocks = Array.isArray(res?.stream_blocks) && res.stream_blocks.length > 0
            ? res.stream_blocks
            : null;
          if (res?.cache_usage) pendingMsg.cacheUsage = res.cache_usage;
          if (!dockOpen || dockSeatId !== targetSeatId) {
            dockUnreadBySeat[targetSeatId] = (dockUnreadBySeat[targetSeatId] || 0) + 1;
          }
          if (Array.isArray(res?.ui_commands) && res.ui_commands.length > 0) {
            pendingMsg.uiCommands = res.ui_commands;
          }
          if (res?.change_summary) {
            pendingMsg.changeSummary = res.change_summary;
            pendingMsg.changePath = res.change_path || ctxPayload.path;
            pendingMsg.changeTarget = res.change_target || ctxPayload.focused_id || "";
          }
          replaceDockMessage(targetSeatId, pendingMsg);
          if (dockSeatId === targetSeatId && pendingMsg.uiCommands) {
            maybeExecuteDockUICommands(pendingMsg, ctxPayload.path);
          }
          if (dockSeatId === targetSeatId && pendingMsg.changeSummary) {
            dockLastChange = {
              target: pendingMsg.changeTarget || ctxPayload.focused_id || "",
              summary: pendingMsg.changeSummary,
              path: pendingMsg.changePath || ctxPayload.path,
              seat_id: targetSeatId, session_id: requestSessionId
            };
            await refresh({silent: true});
          }
        } catch (err) {
          if (currentEpoch !== epoch || !pendingMsg.pending) return;
          pendingMsg._abortController = null;
          pendingMsg._stopping = false;
          const classified = classifyDockAskFailure(err, Boolean(pendingMsg._stoppedByUser));
          if (classified.recoverable) {
            pendingMsg._reconnecting = true;
            pendingMsg._reconnectMisses = 0;
            pendingMsg.status = "reconnecting";
            pendingMsg.error = false;
            if (!pendingMsg.liveRunId && !pendingMsg.preview) {
              pendingMsg.text = t("dock.reconnecting", "연결이 일시적으로 끊겼습니다. 서버에서 계속 실행 중이며 재연결되면 응답을 자동으로 복구합니다…");
            }
            replaceDockMessage(targetSeatId, pendingMsg);
            scheduleDockRecoverySync(currentEpoch, 2000);
            return;
          }
          pendingMsg.liveRunId = "";
          pendingMsg.pending = false;
          pendingMsg.status = classified.status;
          pendingMsg.error = classified.error;
          pendingMsg.createdAt = new Date().toISOString();
          pendingMsg.text = classified.text;
          replaceDockMessage(targetSeatId, pendingMsg);
        } finally {
          if (currentEpoch === epoch && dockSeatId === targetSeatId) syncDockDestination();
        }
      };
    }

    updateDockContextChip();
    renderDockMessages();
  }
  async function start() {
    installSingleLineInputGuards();
    await loadLabels(pickLang());
    for (const sel of document.querySelectorAll(".lang-select")) sel.addEventListener("change",()=>setLang(sel.value));
    for (const btn of document.querySelectorAll(".theme-toggle")) btn.addEventListener("click",toggleTheme);
    window.matchMedia?.("(prefers-color-scheme: dark)")?.addEventListener?.("change",renderThemeToggles);
    const submitLogin = async () => {
      if ($("connect").disabled) return;
      externalLogin=false;
      token=unwrapTokenInput($("token").value);
      if (!token) return;
      $("token").value=""; $("login-error").textContent=""; $("connect").disabled=true;
      try {await enter("");} finally {$("connect").disabled=false;}
    };
    $("connect").disabled=false;
    $("login-form").addEventListener("submit",e=>{
      e.preventDefault();
      submitLogin();
    });
    $("token").addEventListener("keydown",e=>{
      if (e.key==="Enter" && !e.isComposing) {
        e.preventDefault();
        submitLogin();
      }
    });
    $("zone").onchange=()=>enter($("zone").value);
    $("logout").onclick=async ()=>{
      if (externalLogin) {
        try {await request("/api/logout",{method:"POST"});} catch(err){if(err.status!==401){fail(err);return;}}
      }
      endSession();
    };
    setupUserManagement();
    setupAgentDock();
    $("recover-switch").onclick=()=>{
      const code=$("local-code");code.hidden=!code.hidden;
      $("local-password").setAttribute("autocomplete",code.hidden?"current-password":"new-password");
      $("local-submit").textContent=code.hidden?t("auth.signin","계정 로그인"):t("auth.reset","비밀번호 설정·복구");
    };
    const submitLocalLogin = async () => {
      if ($("local-submit").disabled) return;
      const subject = $("local-subject").value.trim();
      const password = $("local-password").value;
      const code = $("local-code").hidden ? "" : $("local-code").value;
      if (!subject) { $("local-subject").focus(); return; }
      if (!password) { $("local-password").focus(); return; }
      if (!$("local-code").hidden && !code) { $("local-code").focus(); return; }
      $("local-submit").disabled = true;
      $("local-error").textContent = "";
      try {
        await request($("local-code").hidden ? "/auth/password" : "/auth/recover", {
          credentials: "same-origin", method: "POST",
          headers: {"Content-Type": "application/json"},
          body: JSON.stringify({subject, password, code})
        });
        $("local-password").value = ""; $("local-code").value = ""; $("local-error").textContent = "";
        externalLogin = true; token = "";
        await enter("");
      } catch (err) {
        $("local-error").textContent = err.message;
      } finally {
        $("local-submit").disabled = false;
      }
    };
    $("local-login").onsubmit = e => {
      e.preventDefault();
      submitLocalLogin();
    };
    for (const id of ["local-subject", "local-password", "local-code"]) {
      $(id).addEventListener("keydown", e => {
        if (e.key === "Enter" && !e.isComposing) {
          e.preventDefault();
          submitLocalLogin();
        }
      });
    }
    $("external-login").onclick=()=>location.assign(BASE+"/auth/login");
    try {
      const options=await request("/auth/options");
      $("external-login").hidden=!options.oidc;
      $("local-login").hidden=!options.local;
      if (options.setup_required && typeof openProvisioningModal === "function") {
        openProvisioningModal("initial");
      } else if ((options.oidc || options.local) && !token && !$("login").hidden) {
        externalLogin=true;
        try {await request("/api/menus"); await enter("");} catch { externalLogin=false; }
      }
    } catch { /* A token-only server can still be used. */ }
    const openSettings = e => {
      e?.preventDefault?.();
      window.__nervRail?.close?.();
      go("/settings");
    };
    const settingsBtn = $("open-settings");
    if (settingsBtn) settingsBtn.addEventListener("click", openSettings);
    const mobSettingsBtn = $("mobile-settings");
    if (mobSettingsBtn) mobSettingsBtn.addEventListener("click", openSettings);
    $("refresh").onclick=()=>refresh({silent:false, forceExternalRefresh:true});
    const pageHelpBtn = $("page-help-tour");
    if (pageHelpBtn) pageHelpBtn.onclick = () => { if (typeof runScreenHelpTour === "function") runScreenHelpTour(); };
    $("cancel").onclick=()=>closeConfirm();
    $("confirm").addEventListener("cancel", e => { if (submitting) e.preventDefault(); });
    $("confirm").addEventListener("close",()=>{pending=null;});
    $("apply").onclick=submitDecision;
    window.addEventListener("online", () => {
      if ((token || externalLogin) && zone && hasReconnectingDockMessages()) {
        queueDockLiveRefresh(100);
      }
    });
    window.addEventListener("popstate",()=>{
      if (typeof syncProvisionRoute === "function") {
        syncProvisionRoute(appPath());
      }
      if (!(token || externalLogin)) return;
      const nextWS = urlWorkspaceID();
      if (nextWS !== workspaceID) {
        workspaceID = nextWS;
        saveWorkspaceID(workspaceID);
        evidenceInvalidated?.("*");
        enter(zone);
        return;
      }
      render();
    });
  }
  window.NervConsole=Object.freeze({
    register, renderPanel, onPageCleanup, start, go, syncURL, decideHandoff, openHandoffCase, openHandoffDock, consumePreferredCaseTab, manageUsers:()=>queueMicrotask(()=>{openUserManagement();}), configureOIDC,
    setContextFocus,
    goBack: () => go(lastMainPath || menus[0]?.path || "/cases"),
    openNodeSettings: () => { workspaceID = ""; saveWorkspaceID(""); syncWorkspaceURL(false, "/settings"); evidenceInvalidated?.("*"); enter(zone); },
    switchZone: z => { if ((token || externalLogin) && canSwitchZone) enter(String(z || "secure")); },
    canOperate: () => canOperate,
    canManage: () => Boolean(manager && zone === "secure"),
    currentZone: () => zone,
    getLang: () => lang,
    setLang,
    getTheme: () => effectiveTheme(),
    toggleTheme,
    getScanline,
    setScanline,
    getHazardBar: getScanline,
    setHazardBar: setScanline,
    syncPreferenceControls: () => { applyStaticLabels(); queueMicrotask(applyStaticLabels); },
    resolve, resolveQuick, resolveCaseProposal, resolveDirective, prune, deployRelease, deployReleaseStage: deployRelease, mergeReleasePRs, resolveCaseConflict, rollbackRelease, archiveRelease, archiveReleasesBatch,
    exportRetro, publishCaseReport, publishReleaseDoc,
    startReleaseTests:id=>postManagerAction("/api/releases/"+encodeURIComponent(id)+"/tests",{},{
      workspaceCreate:Boolean(workspaceID),
      onError:err=>{
        if (!err.confirm) return;
        pending={kind:"retry_release_tests",releaseId:id,confirm:err.confirm};
        $("confirm-body").textContent=err.workflow+" - "+t("releases.retryUnknown");
        openConfirm("releases.runTests","테스트 재시도","shell.apply","적용");
        return true;
      }
    }),
    rerunReleaseTest:(id,stageId,workflow,force)=>postManagerAction("/api/releases/"+encodeURIComponent(id)+"/tests",{
      stage_id:stageId||"",
      workflow:workflow||"",
      force:Boolean(force)
    },{
      workspaceCreate:Boolean(workspaceID),
      onError:err=>{
        if (!err.confirm) return;
        pending={kind:"retry_release_tests",releaseId:id,confirm:err.confirm};
        $("confirm-body").textContent=err.workflow+" - "+t("releases.retryUnknown");
        openConfirm("releases.runTests","테스트 재시도","shell.apply","적용");
        return true;
      }
    }),
    rerunReleaseScript:(id,stageId,milestoneId,force)=>postManagerAction("/api/releases/"+encodeURIComponent(id)+"/tests",{
      stage_id:stageId||"",
      milestone_id:milestoneId||"",
      force:Boolean(force)
    },{
      workspaceCreate:Boolean(workspaceID)
    }),
    recordTestEvidence:updateReleaseMilestone,
    createCase, archiveCase, extendCaseBudget, assignCaseWorkspace, updateCaseReleaseOptions, archiveCompletedCases, requestProtectedPaths, solveCase, updateCaseSteps, planCaseSteps, investigateCase, submitCasePact, ratifyCasePact, runCase,
    attachCaseDoc, requestDeclassify,
    proposeRelease, planRelease, updateReleasePlan, loadConnectorCI, updateReleaseMilestone, setMilestoneOwner, saveMilestoneChecklist, updateMilestoneMeta, uploadMilestoneAttachment, requestReleaseDeploy, requestMilestoneWaive,
    saveProject, deleteProject, validateProject,
    inspectSeatFolder, provisionSeat, saveTeamRoles, saveJudge, diagnoseRoleGaps, diagnoseOrgOptimization, submitOrgProposal, decideOrgProposal, provisionOrgProposal, loadOrgImpact, loadPeers, createPeerInvite, registerPeerInvite, updatePeerPublish, deletePeer, loadClusterUpgrade, updateClusterUpgradeConfig, checkClusterUpgradeFeed, triggerClusterUpgrade, actClusterUpgrade, switchSeat, deleteSeat, loadSeatSessionTranscript, searchSeatSessions, dreamSeat, restartSeat,
    runSchedulerJob, apiRequest, saveSchedulerRoutine, toggleSchedulerRoutine, deleteSchedulerRoutine, runSchedulerRoutine, saveSettings, runDoctor,
    steerCase, openCaseSteer, consumeSteerFocusCase,
    triageIssues, proposeIssues, syncWorkspaceIssues, closeIssue, askSeat,
    ask, inspectEvidence, onEvidenceInvalidated, renderMermaid, renderMarkdown
  });
  window.__nervRenderMarkdown = renderMarkdown;
})();
