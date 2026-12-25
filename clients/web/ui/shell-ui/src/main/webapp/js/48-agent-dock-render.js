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
        const plainCopyBtn = document.createElement("button");
        plainCopyBtn.type = "button";
        plainCopyBtn.className = "dock-mini-btn dock-copy-plain-btn";
        plainCopyBtn.textContent = t("dock.copyPlain", "서식 없이 복사");
        plainCopyBtn.title = t("dock.copyPlainTitle", "마크다운 서식을 제거한 순수 원문 복사");
        plainCopyBtn.onclick = async () => {
          try {
            await navigator.clipboard.writeText(stripMarkdownToPlainText(parsed.answer || msg.text || ""));
            plainCopyBtn.textContent = t("dock.copied", "복사됨");
            setTimeout(() => { plainCopyBtn.textContent = t("dock.copyPlain", "서식 없이 복사"); }, 1400);
          } catch {
            showToast(t("dock.copyFailed", "클립보드에 복사하지 못했습니다."));
          }
        };
        actions.append(sourceBtn, copyBtn, plainCopyBtn);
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
    syncDockSessionControlsBar();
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
    return String(seatId || "").trim() + "::" + String(sessionId || "").trim();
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
      showToast(t("dock.sessionControls.compactDone", "세션 컨텍스트를 압축했습니다."), {level: "success"});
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
        : t("dock.sessionControls.councilDisabledToast", "카운슬 모드를 껐습니다."), {level: "success"});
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
    return String(dockSessionBySeat?.[clean] || dockPrivateSession || "").trim();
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
          triggerSessionCompact(sid, sess, e => applySessionControlsToElements(bar, ctxEl, compactBtn, councilBtn, errEl, e));
        });
      }
      if (councilBtn) {
        councilBtn.addEventListener("click", () => {
          const sid = dockSeatId;
          const sess = activeDockSessionIdForSeat(sid);
          toggleSessionCouncilMode(sid, sess, e => applySessionControlsToElements(bar, ctxEl, compactBtn, councilBtn, errEl, e));
        });
      }
    }
    const sid = String(dockSeatId || "").trim();
    const sess = activeDockSessionIdForSeat(sid);
    if (!sid || !sess) {
      bar.hidden = true;
      return;
    }
    const entry = getSessionControlEntry(sid, sess);
    applySessionControlsToElements(bar, ctxEl, compactBtn, councilBtn, errEl, entry);
    if (!entry.loaded) {
      loadSessionControls(sid, sess, e => {
        if (dockSeatId === sid && activeDockSessionIdForSeat(sid) === sess) {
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
    if (!sid || !sess) return;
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

  if (typeof window !== "undefined") {
    window.__nervSessionControls = {
      load: loadSessionControls,
      compact: triggerSessionCompact,
      toggleCouncil: toggleSessionCouncilMode,
      getState: getSessionControlEntry,
      mountCaseControls: mountCaseSessionControlsBar,
      stripMarkdownToPlainText
    };
  }

