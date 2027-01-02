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
    const runs = canOperate && zone === "secure" ? dockCaseRuns.filter(run => run.seat_id === dockSeatId) : [];
    const focused = dockFocused?.kind === "case" ? runs.filter(run => run.case_id === dockFocused.id) : runs;
    const shared = Boolean(dockPrivateSession);
    const bound = dockFocused?.kind === "case" ? dockCaseBindings.get(dockFocused.id) : null;
    const caseTarget = shared && bound?.assigned_seat === dockSeatId ? "case:" + bound.case_id : "";
    let value = dockDestination;
    if (value === null || (value === "" && !$("dock-input").value)) {
      if (dockPinnedDestination === "workspace" && shared) value = "workspace";
      else if (dockPinnedDestination === "chat" || dockPrivateSelected) value = "chat";
      else if (typeof dockPinnedDestination === "string" && dockPinnedDestination.startsWith("case:") && dockPinnedDestination === caseTarget) value = caseTarget;
      else if (focused.length === 1) value = focused[0].run_id;
      else if (!focused.length && caseTarget) value = caseTarget;
      else value = runs.length ? "" : shared ? "workspace" : "chat";
    }
    const options = [];
    if (value === "") options.push(["", t("dock.choose", "받는 작업 선택"), ""]);
    if (shared) options.push(["workspace", t("dock.shared", "워크스페이스 대화"), ""]);
    options.push(["chat", shared ? t("dock.privateMode","개인 대화") : t("dock.private", "일반 대화"), ""]);
    if (caseTarget) options.push([caseTarget, bound.case_id, t("dock.caseChat","케이스 대화")]);
    for (const run of runs) {
      const headline = run.case_id || run.task_id || run.run_id;
      const meta = [run.case_id ? run.task_id : "", run.delegate].filter(Boolean);
      if (runs.some(other => other !== run && other.case_id === run.case_id && other.task_id === run.task_id && other.delegate === run.delegate)) meta.push(run.run_id);
      options.push([run.run_id, headline, meta.join(" · ")]);
    }
    const expired = value && !options.some(([id]) => id === value);
    if (expired) options.push([value, t("dock.runEnded", "선택한 실행이 종료되었습니다."), ""]);
    const signature = JSON.stringify(options);
    if (sel.dataset.options !== signature) {
      sel.replaceChildren(...options.map(([id, label, sup]) => makeDockMdSelectOption(id, label, id === value, sup)));
      sel.dataset.options = signature;
    }
    syncDockMdSelectValue(sel, value);
    const drawer = $("dock-drawer");
    if (drawer) {
      drawer.setAttribute("data-dock-seat", dockSeatId || "");
      drawer.setAttribute("data-dock-destination", value || "");
    }
    const activeOpt = options.find(([id]) => id === value);
    sel.title = activeOpt ? (activeOpt[2] ? `${activeOpt[1]} · ${activeOpt[2]}` : activeOpt[1]) : "";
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
    stopBtn.hidden = !target || !canOperate || zone !== "secure";
    stopBtn.disabled = Boolean(target?._stopping);
    const label = target?._stopping ? t("dock.stopping", "중단 중…") : t("dock.stop", "중단");
    setDockIconBtn(stopBtn, target?._stopping ? "stopping" : "stop", label, label);
  }

  let stopTurnConfirmHandler = null;
  let stopTurnDialogBound = false;

  function describeTurnPhaseForStop(turnState) {
    if (!turnState || typeof turnState !== "object") {
      return t("dock.stopDialog.phaseRunning", "실행 중");
    }
    if (turnState.phase === "compacting") return t("dock.turnbar.compacting", "컨텍스트 압축 중");
    if (turnState.phase === "tool") {
      const toolName = turnState.activeToolName || (Array.isArray(turnState.runningTools) && turnState.runningTools[0]) || "tool";
      return t("dock.turnbar.tool", "도구 실행 중 · {tool}", {tool: toolName});
    }
    if (turnState.phase === "subagent") {
      return t("dock.turnbar.subagent", "서브에이전트 실행 중 · {role}", {role: turnState.activeSubagent || "subagent"});
    }
    if (turnState.phase === "thinking") return t("dock.turnbar.thinking", "생각 중");
    return t("dock.turnbar.answering", "응답 생성 중");
  }

  function openStopTurnDialog({seatLabel = "", phase = "", startedAt = "", onConfirm = null} = {}) {
    const dlg = $("stop-turn-dialog");
    if (!dlg || dlg.open) return;
    if (!stopTurnDialogBound) {
      stopTurnDialogBound = true;
      const cancelBtn = $("stop-turn-cancel");
      const confirmBtn = $("stop-turn-confirm");
      if (cancelBtn) {
        cancelBtn.addEventListener("click", () => {
          stopTurnConfirmHandler = null;
          if (typeof dlg.close === "function") dlg.close();
          else dlg.open = false;
        });
      }
      if (confirmBtn) {
        confirmBtn.addEventListener("click", () => {
          const fn = stopTurnConfirmHandler;
          stopTurnConfirmHandler = null;
          if (typeof dlg.close === "function") dlg.close();
          else dlg.open = false;
          if (typeof fn === "function") fn();
        });
      }
    }
    const seatEl = $("stop-turn-seat");
    const phaseEl = $("stop-turn-phase");
    const elapsedEl = $("stop-turn-elapsed");
    if (seatEl) seatEl.textContent = seatLabel || dockSeatId || t("dock.agentDefault", "에이전트");
    if (phaseEl) phaseEl.textContent = phase || t("dock.stopDialog.phaseRunning", "실행 중");
    if (elapsedEl) {
      const elapsed = typeof formatElapsedDuration === "function" ? formatElapsedDuration(startedAt) : "";
      elapsedEl.textContent = elapsed || "0s";
    }
    const openedAt = typeof epoch === "number" ? epoch : 0;
    stopTurnConfirmHandler = () => {
      if (typeof epoch === "number" && openedAt !== epoch) return;
      onConfirm?.();
    };
    if (typeof dlg.show === "function") dlg.show();
    else dlg.open = true;
  }

  function confirmStopDockMessage(seatId, msg) {
    if (!seatId || !msg || !msg.pending || msg._stopping || !canOperate) return;
    const seatObj = Array.isArray(dockSeats) ? dockSeats.find(s => s && s.seat_id === seatId) : null;
    const seatLabel = [msg.caseId, msg.seatLabel || seatObj?.display_name || seatObj?.name || seatId].filter(Boolean).join(" · ");
    const originalRun = msg.liveRunId;
    const originalRequest = msg.requestId;
    openStopTurnDialog({
      seatLabel,
      phase: describeTurnPhaseForStop(msg.turnState),
      startedAt: msg.startedAt || msg.createdAt || "",
      onConfirm: () => {
        if (msg.liveRunId === originalRun && msg.requestId === originalRequest && zone === "secure") return stopDockMessage(seatId, msg);
      }
    });
  }

  function requestStopRun(runId, caseId, seatId, seatLabel, phase, startedAtIso) {
    if (!canOperate || !runId || zone !== "secure") return;
    const label = [caseId, seatLabel || seatId].filter(Boolean).join(" · ");
    openStopTurnDialog({
      seatLabel: label,
      phase: phase || t("dock.stopDialog.phaseRunning", "실행 중"),
      startedAt: startedAtIso || "",
      onConfirm: async () => {
        const current = epoch;
        try {
          if (runId) {
            await request("/api/runs/" + encodeURIComponent(runId) + "/interrupt", {
              method: "POST",
              headers: {"Content-Type": "application/json"},
              body: JSON.stringify({reason: "operator_stop_dialog"})
            });
          }
          if (current !== epoch) return;
          setCaseTurnActive(false);
          if (typeof hideProgress === "function") hideProgress();
          showToast((caseId ? `${caseId} · ` : "") + t("dock.stopped", "사용자에 의해 실행이 중단되었습니다."));
          queueDockLiveRefresh(0);
          await refresh({silent: true});
        } catch (err) {
          if (current === epoch) {
            showToast(err?.message || t("dock.stopFailed", "실행 중단에 실패했습니다."), {level: "error"});
          }
        }
      }
    });
  }

  async function stopDockMessage(seatId, msg) {
    if (!seatId || !msg || !msg.pending || msg._stopping || !canOperate) return;
    const current = epoch;
    msg._stopping = true;
    msg._stoppedByUser = true;
    replaceDockMessage(seatId, msg);
    syncDockStopButton();
    try {
      if (msg.liveRunId) {
        const res = await request("/api/runs/" + encodeURIComponent(msg.liveRunId) + "/interrupt", {
          method: "POST",
          headers: {"Content-Type": "application/json"},
          body: JSON.stringify({reason: "operator_stop_dialog"})
        });
        if (current !== epoch) return;
        msg.pending = false;
        msg._stopping = false;
        msg.status = "cancelled";
        replaceDockMessage(seatId, msg);
        emitDockBusy();
        if (msg.caseId) setCaseTurnActive(false);
        if (typeof syncGlobalTurnbar === "function") syncGlobalTurnbar();
        if (typeof hideProgress === "function") hideProgress();
        if (!msg.caseId && !res?.interrupted_count && msg._abortController) {
          msg._abortController.abort();
        } else if (!msg._abortController) {
          queueDockLiveRefresh(0);
        }
        showToast((msg.caseId ? `${msg.caseId} · ` : "") + t("dock.stopped", "사용자에 의해 실행이 중단되었습니다."));
        return;
      }
      if (msg.caseId || !msg.requestId) throw new Error(t("dock.stopFailed", "실행을 확인할 수 없습니다."));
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
      if (!res?.interrupted_count) {
        throw new Error(t("dock.stopFailed", "실행 중단에 실패했습니다."));
      }
      msg.pending = false;
      msg._stopping = false;
      msg.status = "cancelled";
      replaceDockMessage(seatId, msg);
      emitDockBusy();
      if (typeof syncGlobalTurnbar === "function") syncGlobalTurnbar();
      if (typeof hideProgress === "function") hideProgress();
      if (!msg._abortController) {
        queueDockLiveRefresh(0);
      }
      showToast(t("dock.stopped", "사용자에 의해 실행이 중단되었습니다."));
    } catch (err) {
      if (current !== epoch) return;
      msg._stopping = false;
      msg._stoppedByUser = false;
      replaceDockMessage(seatId, msg);
      showToast(err?.message || t("dock.stopFailed", "실행 중단에 실패했습니다."), {level: "error"});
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
    dockPinnedDestination = (value === "workspace" || value === "chat" || (typeof value === "string" && value.startsWith("case:")))
      ? value
      : null;
    syncDockSessionControlsBar();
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
    dockPinnedDestination = null;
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
      const res = await request("/api/runs/" + encodeURIComponent(run.run_id) + "/steer?zone=" + encodeURIComponent(zone), {
        method:"POST", headers:{"Content-Type":"application/json"},
        body:JSON.stringify({directive})
      });
      if (current !== epoch) return;
      const entry = res.entry;
      const steerId = entry?.steer_id || `steer_${Date.now()}`;
      const deliveryStatus = entry?.delivery_status || res.delivery_status || "registered";
      const thread = getDockMessages(run.seat_id);
      if (!thread.some(m => m.inquiryId === steerId)) {
        const msg = {role:"user", isSteer:true, inquiryId:steerId, steeringStatus:deliveryStatus, text:entry?.directive || directive, contextLabel:run.case_id || "", createdAt:entry?.created_at || new Date().toISOString()};
        thread.push(msg);
        appendDockMessage(run.seat_id, msg);
      }
      if (dockSteerSubmission === run) {
        $("dock-input").value = "";
        $("dock-input").dispatchEvent(new Event("input"));
        dockDestination = null;
      }
      showToast((run.case_id ? run.case_id + " · " : "") + dockSteeringLabel(deliveryStatus));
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
        if (target) confirmStopDockMessage(dockSeatId, target);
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
    const syncDockPickerMenuGeometry = picker => {
      if (!picker || picker.hidden) return;
      if (dockEl?.classList.contains("is-opening")) {
        dockEl.classList.remove("is-opening");
      }
      const rect = picker.getBoundingClientRect();
      if (!rect || rect.width <= 0) return;
      const vw = Math.round(window.visualViewport?.width || window.innerWidth || 0);
      const isMobile = Boolean(mobileDockMQ?.matches);
      if (isMobile && vw > 0) {
        const rightSpace = Math.max(160, Math.floor(vw - Math.max(12, rect.left) - 12));
        const triggerW = Math.round(rect.width);
        const minW = Math.min(triggerW, rightSpace);
        const maxW = Math.min(360, Math.max(minW, rightSpace));
        picker.style.setProperty("--__menu-min-width", `${minW}px`);
        picker.style.setProperty("--__menu-max-width", `${maxW}px`);
      } else {
        picker.style.setProperty("--__menu-min-width", `${Math.round(rect.width)}px`);
        picker.style.removeProperty("--__menu-max-width");
      }
    };
    const repositionOpenDockPickers = () => {
      for (const picker of [seatSel, destination]) {
        if (!picker || !picker.open) continue;
        syncDockPickerMenuGeometry(picker);
        const menu = picker.shadowRoot?.querySelector?.("md-menu");
        if (menu && typeof menu.reposition === "function") {
          menu.reposition();
        }
      }
    };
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
        if (!picker.dataset.dockMenuGeoBound) {
          picker.dataset.dockMenuGeoBound = "1";
          picker.addEventListener("pointerdown", () => syncDockPickerMenuGeometry(picker), { passive: true });
          picker.addEventListener("focus", () => syncDockPickerMenuGeometry(picker));
          picker.addEventListener("opening", () => syncDockPickerMenuGeometry(picker));
        }
      }
      repositionOpenDockPickers();
    };
    syncDockPickerPositioning();
    mobileDockMQ?.addEventListener?.("change", syncDockPickerPositioning);
    window.addEventListener("scroll", repositionOpenDockPickers, { passive: true });
    window.visualViewport?.addEventListener?.("resize", repositionOpenDockPickers);
    window.visualViewport?.addEventListener?.("scroll", repositionOpenDockPickers);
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
        dockPinnedDestination = "chat";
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
      msgBox.addEventListener("scroll", () => {
        if (dockOpen && msgBox.scrollTop <= 32 && !dockPinnedToBottom) loadDockPage(true);
      }, {passive:true});
      if (typeof ResizeObserver !== "undefined") {
        new ResizeObserver(() => {
          if (dockPinnedToBottom) {
            withDockScrollGuard(() => {
              if (Math.abs(msgBox.scrollHeight - msgBox.clientHeight - msgBox.scrollTop) > 1) {
                msgBox.scrollTop = msgBox.scrollHeight;
              }
            });
          } else {
            syncDockScrollButton();
          }
        }).observe(msgBox);
      }
      scrollBottomBtn.onclick = () => {
        dockPinnedToBottom = true;
        msgBox.scrollTo({top: msgBox.scrollHeight, behavior: "smooth"});
      };
    }

    let dockExpanded = false;
    const resizeRange = right => right
      ? {min: 280, max: Math.min(680, Math.round(window.innerWidth * 0.55)), axis: "width"}
      : {min: 180, max: Math.max(180, Math.round(window.innerHeight * 0.84)), axis: "height"};
    const setSize = (right, requested) => {
      const {min, max} = resizeRange(right);
      const value = Math.max(min, Math.min(max, Math.round(requested)));
      if (right) document.documentElement.style.setProperty("--nerv-dock-w", value + "px");
      else drawer.style.height = value + "px";
      return value;
    };
    const restoreSize = () => {
      if (!drawer || window.innerWidth <= 760) return;
      for (const right of [false, true]) {
        const {min, axis} = resizeRange(right);
        const saved = Number(localStorage.getItem("nerv.dock." + axis));
        if (saved >= min && (right || !dockExpanded)) setSize(right, saved);
      }
    };
    restoreSize();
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
    if (resizeHandle && drawer && dockEl) {
      const currentSize = right => right ? dockEl.offsetWidth : drawer.offsetHeight;
      const saveSize = (right, value) => {
        const {min, axis} = resizeRange(right);
        if (value >= min) localStorage.setItem("nerv.dock." + axis, String(value));
      };
      const describeSize = () => {
        const right = dockPosition === "right";
        const {min, max} = resizeRange(right);
        const value = currentSize(right);
        if (!dockOpen || !value || window.innerWidth <= 760) return;
        resizeHandle.setAttribute("aria-valuemin", min);
        resizeHandle.setAttribute("aria-valuemax", max);
        resizeHandle.setAttribute("aria-valuenow", value);
        resizeHandle.setAttribute("aria-valuetext", value + " px");
      };
      if (typeof ResizeObserver !== "undefined") {
        const observer = new ResizeObserver(describeSize);
        observer.observe(drawer);
        observer.observe(dockEl);
      }
      window.addEventListener("resize", () => {
        restoreSize();
        describeSize();
      });
      resizeHandle.addEventListener("focus", describeSize);
      resizeHandle.addEventListener("keydown", e => {
        if (e.altKey || e.ctrlKey || e.metaKey || e.isComposing) return;
        const right = dockPosition === "right";
        const {min, max} = resizeRange(right);
        let next = currentSize(right);
        if (e.key === (right ? "ArrowLeft" : "ArrowUp")) next += 10;
        else if (e.key === (right ? "ArrowRight" : "ArrowDown")) next -= 10;
        else if (e.key === "Home") next = min;
        else if (e.key === "End") next = max;
        else return;
        e.preventDefault();
        // Suppress transitions so repeated key presses start at the applied size.
        const panel = right ? dockEl : drawer;
        panel.classList.add("resizing");
        dockExpanded = false;
        syncExpandUI();
        saveSize(right, setSize(right, next));
        describeSize();
        panel.classList.remove("resizing");
      });
      const startDrag = (startX, startY) => {
        const isRight = dockPosition === "right";
        const initial = currentSize(isRight);
        dockExpanded = false;
        syncExpandUI();
        drawer.classList.add("resizing");
        if (dockEl) dockEl.classList.add("resizing");
        document.body.classList.add("dock-resizing");
        const onMove = (clientX, clientY) => {
          setSize(isRight, initial + (isRight ? startX - clientX : startY - clientY));
        };
        const handleMouseMove = e => onMove(e.clientX, e.clientY);
        const handleTouchMove = e => { if (e.touches?.[0]) onMove(e.touches[0].clientX, e.touches[0].clientY); };
        const endDrag = () => {
          drawer.classList.remove("resizing");
          if (dockEl) dockEl.classList.remove("resizing");
          document.body.classList.remove("dock-resizing");
          saveSize(isRight, currentSize(isRight));
          describeSize();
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

    if (toggle) toggle.onclick = () => {
      const opening = !dockOpen;
      if (opening && !dockSeats.length && zone && (canOperate || manager)) {
        refreshDockSeats();
      }
      setDockDrawerOpen(opening);
    };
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
        dockPinnedToBottom = true;
        if (dockOpen) markDockSeatRead(dockSeatId);
        updateDockSeatTitle();
        emitDockTarget();
        emitDockBusy();
        renderDockMessages({forceBottom: true});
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
          locale: lang,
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
        const userMsg = {role: "user", isSteer: waitingForAnswer, steeringStatus: waitingForAnswer ? "queued_next_turn" : "", requestId, text: question, contextLabel: contextChipText, createdAt: new Date().toISOString()};
        thread.push(userMsg);
        appendDockMessage(targetSeatId, userMsg);
        const pendingMsg = {role: "assistant", requestId, seatLabel, text: waitingForAnswer ? t("dock.waitTurn", "앞선 대화 턴의 응답을 기다리는 중…") : t("dock.preparingAnswer", "응답을 정리하는 중입니다..."), pending: true, _abortController: abortController};
        thread.push(pendingMsg);
        appendDockMessage(targetSeatId, pendingMsg);



        try {
          const askZone = workspaceID && zone === "open" ? "?zone=open" : "";
          const res = await request(`/api/seats/${encodeURIComponent(targetSeatId)}/ask${askZone}`, {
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
          pendingMsg.completedRunId = res?.run_id || pendingMsg.liveRunId;
          pendingMsg.archiveBytes = res?.archive_bytes ?? pendingMsg.archiveBytes;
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
          pendingMsg._delivered = dockOpen && dockSeatId === targetSeatId;
          if (!pendingMsg._delivered && !dockPages.has(targetSeatId)) {
            dockUnreadBySeat[targetSeatId] = (dockUnreadBySeat[targetSeatId] || 0) + 1;
          }
          if (Array.isArray(res?.ui_commands) && res.ui_commands.length > 0) {
            pendingMsg.uiCommands = res.ui_commands;
          }
          pendingMsg.seatId = targetSeatId;
          pendingMsg.zone = res?.zone || ctxPayload.zone || zone || "";
          pendingMsg.workspaceId = res?.workspace_id || ctxPayload.workspace_id || workspaceID || "";
          pendingMsg.replayUiCommands = Array.isArray(res?.replay_ui_commands) ? res.replay_ui_commands : [];
          pendingMsg.replayContextPath = res?.replay_context_path || ctxPayload.path || "";
          if (res?.change_summary) {
            pendingMsg.changeSummary = res.change_summary;
            pendingMsg.changePath = res.change_path || ctxPayload.path;
            pendingMsg.changeTarget = res.change_target || ctxPayload.focused_id || "";
          }
          replaceDockMessage(targetSeatId, pendingMsg);
          const completedDockState = dockPages.get(targetSeatId);
          if (completedDockState) {
            bindDockLocalKeysFromIndex(targetSeatId, completedDockState);
            if (sortDockThreadByServerRank(thread, completedDockState) && dockSeatId === targetSeatId && dockOpen) {
              reconcileDockDomOrder(targetSeatId, thread, { older: false, stick: dockPinnedToBottom });
            }
          }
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
          const completedDockState = dockPages.get(targetSeatId);
          if (completedDockState) {
            bindDockLocalKeysFromIndex(targetSeatId, completedDockState);
            if (sortDockThreadByServerRank(thread, completedDockState) && dockSeatId === targetSeatId && dockOpen) {
              reconcileDockDomOrder(targetSeatId, thread, { older: false, stick: dockPinnedToBottom });
            }
          }
        } finally {
          if (currentEpoch === epoch) {
            emitDockBusy();
            if (typeof syncGlobalTurnbar === "function") syncGlobalTurnbar();
            if (!pendingMsg.pending && typeof hideProgress === "function") hideProgress();
            if (dockSeatId === targetSeatId) syncDockDestination();
          }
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
        if (typeof NervPackageLoader !== "undefined") {
          await NervPackageLoader.ensureFeaturePackage("onboarding").catch(() => null);
        }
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
      if (typeof cancelActiveGuide === "function") cancelActiveGuide("history");
      // Browser history bypasses go(). Keep an unsaved companion editor mounted
      // when the operator declines to leave, before switching workspace or view.
      const editor = document.querySelector("#seat-hub-body .seat-switch-box[open]");
      if (editor && mountedOutput?.menu === "seats" && hasActiveDirtyForm()) {
        if (!window.confirm(t("shell.confirm.leave_dirty_body", "저장하지 않은 변경 사항이 있습니다. 페이지를 이동하면 입력 내용이 사라집니다."))) {
          const seat = mountedOutput.detail.replace(/\/edit$/, "");
          history.pushState(null, "", buildAppURL("/companions/" + encodeURIComponent(seat) + "/edit"));
          return;
        }
        clearFormDirty();
      }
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
      if (typeof workPendingFocus !== "undefined") workPendingFocus = {kind: "history"};
      render({fromHistory: true});
    });
  }
  window.NervConsole=Object.freeze({
    ENUMS: NERV_ENUMS,
    stores: ShellStores,
    register, renderPanel, onPageCleanup, start, go, syncURL, buildAppURL, decideHandoff, openHandoffCase, openHandoffDock, consumePreferredCaseTab, manageUsers:()=>queueMicrotask(()=>{openUserManagement();}), configureOIDC,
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
    resolve, resolveQuick, resolveCaseProposal, resolveDirective, resolveCaseProposalWithResult, loadProposalDefaults, resolveBatch, prune, deployRelease, deployReleaseStage: deployRelease, mergeReleasePRs, mergePredecessorRelease, resolveCaseConflict, rollbackRelease, archiveRelease, archiveReleasesBatch,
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
    createCase, archiveCase, extendCaseBudget, assignCaseWorkspace, updateCaseReleaseOptions, archiveCompletedCases, requestProtectedPaths, reassignCase, solveCase, updateCaseSteps, planCaseSteps, investigateCase, submitCasePact, ratifyCasePact, runCase,
    attachCaseDoc, requestDeclassify, mountHubKnowledge,
    proposeRelease, planRelease, updateReleasePlan, loadReleaseRetrospective, loadConnectorCI, updateReleaseMilestone, setMilestoneOwner, saveMilestoneChecklist, updateMilestoneMeta, uploadMilestoneAttachment, requestReleaseDeploy, requestMilestoneWaive,
    saveProject, deleteProject, validateProject,
    inspectSeatFolder, provisionSeat, saveTeamRoles, saveJudge, diagnoseRoleGaps, submitOrgProposal, decideOrgProposal, provisionOrgProposal, loadPeers, createPeerInvite, registerPeerInvite, updatePeerPublish, deletePeer, loadClusterUpgrade, updateClusterUpgradeConfig, checkClusterUpgradeFeed, triggerClusterUpgrade, actClusterUpgrade, switchSeat, deleteSeat, loadSeatSessionTranscript, searchSeatSessions, changeSeatMemory, dreamSeat, restartSeat,
    runSchedulerJob, refreshAgentQuota, apiRequest, manageOpenCodex, saveSchedulerRoutine, toggleSchedulerRoutine, deleteSchedulerRoutine, runSchedulerRoutine, saveSettings, runDoctor,
    reloadWorkspacePackages: () => workspacePackages.reload(),
    steerCase, openCaseSteer, consumeSteerFocusCase,
    triageIssues, proposeIssues, syncWorkspaceIssues, closeIssue, askSeat,
    ask, inspectEvidence, onEvidenceInvalidated, renderMermaid, renderMarkdown, renderLiveActivity: renderLiveActivityStream, patchStageStrip, setCaseTurnActive, requestStopRun, openStopTurnDialog,
    animateHeightChange: (el, mutate) => {
      if (typeof mutate !== "function") return;
      if (el && typeof NervSectionMotion !== "undefined" && typeof NervSectionMotion.animateHeightChange === "function") {
        NervSectionMotion.animateHeightChange(el, mutate, { allowDuringFormEdit: true });
      } else {
        mutate();
      }
    },
    getCompanionOrderState: (z, ws, knownJson) => {
      let known = null;
      try { known = knownJson ? JSON.parse(knownJson) : null; } catch (_) {}
      return JSON.stringify(CompanionOrderStore.snapshot(z || zone, (ws == null || ws === "") ? workspaceID : ws, known));
    },
    loadCompanionOrder: (z, ws) => {
      CompanionOrderStore.load(z || zone, (ws == null || ws === "") ? workspaceID : ws).catch(() => {});
    },
    saveCompanionOrder: (z, ws, idsJson, knownJson) => {
      let ids = [], known = null;
      try { ids = JSON.parse(idsJson || "[]"); } catch (_) {}
      try { known = knownJson ? JSON.parse(knownJson) : null; } catch (_) {}
      CompanionOrderStore.save(z || zone, (ws == null || ws === "") ? workspaceID : ws, ids, known).catch(() => {});
    },
    resetCompanionOrder: (z, ws) => {
      CompanionOrderStore.reset(z || zone, (ws == null || ws === "") ? workspaceID : ws).catch(() => {});
    },
    importLegacyCompanionOrder: (z, ws, knownJson) => {
      let known = null;
      try { known = knownJson ? JSON.parse(knownJson) : null; } catch (_) {}
      CompanionOrderStore.importLegacy(z || zone, (ws == null || ws === "") ? workspaceID : ws, known).catch(() => {});
    },
    dismissLegacyCompanionOrder: (z, ws) => {
      CompanionOrderStore.dismissLegacy(z || zone, (ws == null || ws === "") ? workspaceID : ws);
    },
    sortCompanionIds: (z, ws, idsJson) => {
      let ids = [];
      try { ids = JSON.parse(idsJson || "[]"); } catch (_) {}
      const effZ = z || zone;
      const effWs = (ws == null || ws === "") ? workspaceID : ws;
      CompanionOrderStore.load(effZ, effWs).catch(() => {});
      return JSON.stringify(CompanionOrderStore.sortIds(effZ, effWs, ids));
    },
    reorderCompanionIds: (z, ws, allJson, visJson, movedId, targetOrDelta) => {
      let all = [], vis = [];
      try { all = JSON.parse(allJson || "[]"); } catch (_) {}
      try { vis = JSON.parse(visJson || "[]"); } catch (_) {}
      const parsedTarget = (targetOrDelta === "-1" || targetOrDelta === "1") ? Number(targetOrDelta) : String(targetOrDelta || "");
      return JSON.stringify(CompanionOrderStore.reorderIds(z || zone, (ws == null || ws === "") ? workspaceID : ws, all, vis, movedId, parsedTarget));
    },
    onCompanionOrderChange: (cb) => {
      if (typeof cb !== "function") return;
      const unsub = CompanionOrderStore.subscribe(() => { try { cb(); } catch (_) {} });
      if (typeof onPageCleanup === "function") onPageCleanup(unsub);
    }
  });
  // CASE-NERV-1502: Global companion order sync — when async load finishes or order changes,
  // re-render the active view immediately when idle, or defer and flush once form edit / progressive load ends
  // so no companion-order update is ever dropped.
  let lastCompanionOrderSig = "";
  let hadCustomCompanionOrder = false;
  let pendingCompanionOrderRerender = false;
  let companionOrderFlushTimer = null;
  const isProgressiveLoadingActive = () =>
    typeof document !== "undefined" && Boolean(document.querySelector?.('[data-work-loading="true"], [data-work-loading-partial="true"], [data-progressive-shell]'));
  const shouldGlobalOrderRerenderPath = () => {
    const curPath = typeof appPath === "function" ? appPath() : "";
    return Boolean(curPath && !curPath.startsWith("/companions") && !curPath.startsWith("/agents") && !curPath.startsWith("/dashboard"));
  };
  const flushPendingCompanionOrderRerender = (attempt = 0) => {
    if (!pendingCompanionOrderRerender) return;
    if (!shouldGlobalOrderRerenderPath()) {
      pendingCompanionOrderRerender = false;
      return;
    }
    const busy = isProgressiveLoadingActive() || (typeof hasActiveFormInteractionInView === "function" && hasActiveFormInteractionInView());
    if (busy) {
      if (attempt < 40 && !companionOrderFlushTimer) {
        companionOrderFlushTimer = setTimeout(() => {
          companionOrderFlushTimer = null;
          flushPendingCompanionOrderRerender(attempt + 1);
        }, 250);
      }
      return;
    }
    pendingCompanionOrderRerender = false;
    if (companionOrderFlushTimer) { clearTimeout(companionOrderFlushTimer); companionOrderFlushTimer = null; }
    if (typeof render === "function") {
      try { render({ refreshing: false }); } catch (_) {}
    }
  };
  if (typeof document !== "undefined" && typeof document.addEventListener === "function") {
    document.addEventListener("focusout", () => {
      if (!pendingCompanionOrderRerender) return;
      setTimeout(() => flushPendingCompanionOrderRerender(0), 60);
    }, true);
  }
  CompanionOrderStore.subscribe((st) => {
    if (!st || !st.loaded) return;
    const effWs = String(workspaceID || "").trim();
    if (st.zone !== zone || st.workspaceId !== effWs) return;
    const ids = Array.isArray(st.seat_ids) ? st.seat_ids : [];
    const sig = st.key + ":" + ids.join(",") + ":" + (st.revision || "");
    if (sig === lastCompanionOrderSig) return;
    const hadCustom = hadCustomCompanionOrder;
    const hasCustom = ids.length > 0;
    lastCompanionOrderSig = sig;
    hadCustomCompanionOrder = hasCustom;
    if (typeof window !== "undefined" && typeof window.dispatchEvent === "function" && typeof CustomEvent === "function") {
      try { window.dispatchEvent(new CustomEvent("nerv:companion-order-changed", { detail: { zone: st.zone, workspaceId: st.workspaceId, seat_ids: ids } })); } catch (_) {}
    }
    if (!hasCustom && !hadCustom) return;
    if (!shouldGlobalOrderRerenderPath()) return;
    pendingCompanionOrderRerender = true;
    flushPendingCompanionOrderRerender(0);
  });
  window.__nervRenderMarkdown = renderMarkdown;
})();
