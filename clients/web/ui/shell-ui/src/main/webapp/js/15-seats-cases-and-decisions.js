  async function inspectSeatFolder(path, callback) {
    try {
      const data = await request("/api/seat-folder?path=" + encodeURIComponent(path));
      callback(data.repo_root ? t("seats.s004", "저장소") + " · " + data.repo_root : t("seats.noRepository", "연결된 저장소 없음"));
    } catch (err) { callback(err.message); }
  }
  function provisionSeat(seatId, archetypeId, seatZone, delegate, endpointProfile, model, namespacesCsv, instructions, repoId, requiredCapabilitiesCsv, responsibility, startDir, folder, consultWritablePathsCsv) {
    const ns = String(namespacesCsv || "").split(",").map(s => s.trim()).filter(Boolean);
    const reqCaps = String(requiredCapabilitiesCsv || "").split(",").map(s => s.trim()).filter(Boolean);
    const consultWritable = String(consultWritablePathsCsv || "").split(/[,\n]+/).map(s => s.trim()).filter(Boolean);
    const cleanRepo = String(repoId || "").trim();
    const cleanStartDir = String(startDir || "").trim();
    const cleanFolder = String(folder || "").trim();
    return postManagerAction("/api/seats", {
      display_name: String(seatId || "").trim(),
      archetype_id: String(archetypeId || "").trim(),
      zone: String(seatZone || "").trim(),
      delegate: String(delegate || "").trim(),
      endpoint_profile: String(endpointProfile || "").trim(),
      model: String(model || "").trim(),
      repo_id: cleanFolder ? "" : cleanRepo,
      required_capabilities: reqCaps,
      ...(seatZone === "secure" ? (cleanFolder ? {folder: cleanFolder} : (cleanStartDir ? {start_dir: cleanStartDir} : {})) : {}),
      responsibility: String(responsibility || "").trim(),
      instructions: String(instructions || "").trim(),
      allowed_namespaces: ns,
      ...(consultWritable.length > 0 ? {consult_writable_paths: consultWritable} : {})
    }, {
      workspaceAdmin: Boolean(workspaceID),
      doneNotice: res => t("shell.done.seat_provisioned", "컴패니언을 등록했습니다 ({id}).", {id: res?.display_name || seatId})
    });
  }
  function switchSeat(seatId, seatZone, newDelegate, newEndpoint, newModel, reason, instructions, responsibility, startDir, folder, newDisplayName, newArchetypeId, newRepoId, newNamespacesCsv, newConsultWritablePathsCsv, newRequiredCapabilitiesCsv) {
    const displayName = String(newDisplayName || "").trim();
    const cleanArch = String(newArchetypeId || "").trim();
    const body = {
      zone: String(seatZone || "").trim(),
      new_delegate: String(newDelegate || "").trim(),
      new_endpoint: String(newEndpoint || "").trim(),
      ...(displayName ? {display_name: displayName} : {}),
      ...(cleanArch ? {new_archetype_id: cleanArch} : {}),
      ...(newRepoId !== null && newRepoId !== undefined ? {new_repo_id: String(newRepoId).trim()} : {}),
      ...(folder !== null && folder !== undefined ? {new_folder: String(folder).trim()} : {}),
      ...(startDir !== null && startDir !== undefined ? {new_start_dir: String(startDir).trim()} : {}),
      new_responsibility: String(responsibility || "").trim(),
      new_instructions: instructions,
      new_model: String(newModel || "").trim(),
      reason: String(reason || "").trim()
    };
    if (newNamespacesCsv !== null && newNamespacesCsv !== undefined) {
      const ns = String(newNamespacesCsv).split(",").map(s => s.trim()).filter(Boolean);
      if (ns.length > 0) body.new_allowed_namespaces = ns;
    }
    if (newConsultWritablePathsCsv !== null && newConsultWritablePathsCsv !== undefined) {
      body.new_consult_writable_paths = String(newConsultWritablePathsCsv).split(/[,\n]+/).map(s => s.trim()).filter(Boolean);
    }
    if (newRequiredCapabilitiesCsv !== null && newRequiredCapabilitiesCsv !== undefined) {
      body.new_required_capabilities = String(newRequiredCapabilitiesCsv).split(",").map(s => s.trim()).filter(Boolean);
    }
    return postManagerAction("/api/seats/" + encodeURIComponent(seatId) + "/switch", body, {
      workspaceAdmin: Boolean(workspaceID),
      onResult: () => {
        const detail = "/companions/" + encodeURIComponent(seatId);
        if (appPath() === detail + "/edit" || appPath() === "/seats/" + encodeURIComponent(seatId) + "/edit") {
          syncURL(detail, true);
        }
      },
      doneNotice: res => {
        return t("shell.done.seat_switched", "컴패니언 구성을 변경했습니다 ({id}).", {id: res?.display_name || seatId});
      }
    });
  }
  async function loadSeatSessionTranscript(seatId, sessionId, onDone) {
    if ((!manager && !workspaceID) || zone !== "secure") {
      if (typeof onDone === "function") onDone("{}");
      return;
    }
    const sid = String(seatId || "").trim(), sess = String(sessionId || "").trim();
    if (!sid || !sess) {
      if (typeof onDone === "function") onDone("{}");
      return;
    }
    const current = epoch;
    try {
      const rep = await request("/api/seats/" + encodeURIComponent(sid) + "/sessions/" + encodeURIComponent(sess));
      if (current === epoch && typeof onDone === "function") onDone(JSON.stringify(rep || {}));
    } catch {
      if (current === epoch && typeof onDone === "function") onDone("{}");
    }
  }
  async function searchSeatSessions(seatId, query, onDone) {
    const sid = String(seatId || "").trim();
    if (!sid) {
      if (typeof onDone === "function") onDone("{\"sessions\":[]}");
      return;
    }
    const q = String(query || "").trim();
    const current = epoch;
    try {
      const rep = await request("/api/seats/" + encodeURIComponent(sid) + "/sessions?zone=" + encodeURIComponent(zone)
        + (q ? "&q=" + encodeURIComponent(q) : ""));
      if (current === epoch && typeof onDone === "function") onDone(JSON.stringify(rep || {sessions: []}));
    } catch {
      if (current === epoch && typeof onDone === "function") onDone("{\"sessions\":[]}");
    }
  }
  function changeSeatMemory(seatId, operation) {
    if (!workspaceID) return;
    return postManagerAction("/api/seats/" + encodeURIComponent(seatId) + "/memory", {operation}, {
      workspaceAdmin: true
    });
  }
  function dreamSeat(seatId, seatZone) {
    return postManagerAction("/api/seats/" + encodeURIComponent(seatId) + "/dream", {
      zone: String(seatZone || "").trim()
    }, {
      caseWork: true,
      pendingNotice: t("shell.ops.dreaming", "에이전트({id}) 지식 정리를 실행하는 중…", {id: seatId}),
      doneNotice: t("shell.done.seat_dream", "업무 기록을 정리했습니다 ({id}).", {id: seatId})
    });
  }
  function runSchedulerJob(job) {
    return postManagerAction("/api/scheduler/run", {
      job: String(job || "").trim()
    }, {
      pendingNotice: t("shell.ops.scheduler_running", "스케줄러 작업({job})을 실행하는 중…", {job}),
      doneNotice: res => res?.job_status?.last_summary || t("shell.done.scheduler", "스케줄러 작업을 실행했습니다 ({job}).", {job})
    });
  }
  const quotaRefreshInFlight = new Map();
  const quotaRefreshSeq = new Map();
  async function refreshAgentQuota(runtimeId, onDone) {
    const id = String(runtimeId || "").trim();
    if (!id) {
      if (typeof onDone === "function") onDone(JSON.stringify({ok: false, http_status: 400}));
      return;
    }
    const reqZone = String(zone || "");
    const reqWs = String(workspaceID || "");
    const scopeKey = `${reqZone}|${reqWs}|${id}`;
    const existing = quotaRefreshInFlight.get(scopeKey);
    if (existing) {
      if (typeof onDone === "function") existing.callbacks.push(onDone);
      return existing.promise;
    }
    const currentEpoch = epoch;
    const seq = (quotaRefreshSeq.get(scopeKey) || 0) + 1;
    quotaRefreshSeq.set(scopeKey, seq);
    const callbacks = typeof onDone === "function" ? [onDone] : [];
    const qs = new URLSearchParams();
    if (reqZone) qs.set("zone", reqZone);
    if (reqWs) qs.set("workspace_id", reqWs);
    const reqUrl = `${BASE}/api/agents/quota/refresh${qs.toString() ? "?" + qs.toString() : ""}`;
    const headers = {
      "Content-Type": "application/json",
      ...(reqWs ? {"X-Nerv-Workspace": reqWs} : {}),
      ...(token ? {"X-Nerv-Token": token} : {})
    };
    const promise = (async () => {
      let payload;
      try {
        const res = await fetch(reqUrl, {
          method: "POST",
          credentials: externalLogin ? "same-origin" : "omit",
          cache: "no-store",
          headers,
          body: JSON.stringify({runtime_id: id})
        });
        if (res.status === 200) {
          const data = await res.json().catch(() => null);
          if (data && typeof data === "object" && data.provider_quota && typeof data.provider_quota === "object") {
            payload = {
              ok: true,
              http_status: 200,
              runtime_id: String(data.runtime_id || id),
              provider_quota: data.provider_quota
            };
          } else {
            payload = {ok: false, http_status: 500};
          }
        } else {
          const retryRaw = res.headers && typeof res.headers.get === "function" ? res.headers.get("Retry-After") : null;
          const retrySec = retryRaw && /^\d+$/.test(String(retryRaw).trim()) ? Number.parseInt(String(retryRaw).trim(), 10) : null;
          payload = {ok: false, http_status: res.status, retry_after_seconds: retrySec};
        }
      } catch {
        payload = {ok: false, http_status: 0};
      } finally {
        if (quotaRefreshInFlight.get(scopeKey)?.seq === seq) {
          quotaRefreshInFlight.delete(scopeKey);
        }
      }
      const isStaleScope = currentEpoch !== epoch || String(zone || "") !== reqZone || String(workspaceID || "") !== reqWs;
      const isSuperseded = quotaRefreshSeq.get(scopeKey) !== seq;
      const finalJson = JSON.stringify(isStaleScope || isSuperseded ? {ignored: true} : payload);
      for (const cb of callbacks) {
        try { cb(finalJson); } catch { /* ignore */ }
      }
      return payload;
    })();
    quotaRefreshInFlight.set(scopeKey, {seq, callbacks, promise});
    return promise;
  }
  async function apiRequest(method, path, bodyJson, onDone, opts = {}) {
    if (opts.requireSecureManager && (!manager || zone !== "secure")) {
      if (typeof onDone === "function") onDone(JSON.stringify({error: "manager in secure zone required"}));
      return;
    }
    try {
      if (opts.pendingNotice) showNotice(opts.pendingNotice, false, false);
      const reqOpts = {method: String(method || "GET").toUpperCase()};
      if (opts.preserveDirty) reqOpts.preserveDirty = true;
      if (bodyJson !== undefined && bodyJson !== null && reqOpts.method !== "GET" && reqOpts.method !== "DELETE") {
        reqOpts.body = typeof bodyJson === "string" ? bodyJson : JSON.stringify(bodyJson);
      }
      const res = await request(String(path || ""), reqOpts);
      if (typeof opts.doneNotice === "function") {
        const msg = opts.doneNotice(res);
        if (msg) showNotice(msg, false, true, "success");
      } else if (opts.doneNotice) {
        showNotice(opts.doneNotice, false, true, "success");
      }
      if (opts.refresh !== false) await refresh();
      if (!opts.preserveDirty && typeof clearFormDirty === "function") clearFormDirty();
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      if (/^\/api\/releases\/[^/]+\/back-merge\/(observe|retry)$/.test(path)) {
        if (err.status === 409) await refresh({silent: true});
        if (typeof onDone === "function") onDone(JSON.stringify({
          error: "back_merge_request_failed", http_status: err.status || 0, retry_after: err.retryAfter || 8
        }));
        return;
      }
      fail(err);
      if (typeof onDone === "function") onDone(JSON.stringify({error: err?.message || String(err)}));
    }
  }
  function manageOpenCodex(bodyJson, onDone) {
    return apiRequest("POST", "/api/settings/open-codex", String(bodyJson || "{}"), onDone, {
      requireSecureManager: true,
      preserveDirty: true,
      refresh: false
    });
  }
  function saveSchedulerRoutine(routineJson, isUpdate, routineId, onDone) {
    const url = isUpdate && routineId
      ? "/api/scheduler/routines/" + encodeURIComponent(String(routineId).trim())
      : "/api/scheduler/routines";
    return apiRequest(isUpdate ? "PUT" : "POST", url, String(routineJson || "{}"), onDone, {
      requireSecureManager: true,
      doneNotice: t("shell.done.routine_saved", "컴패니언 자율 루틴을 저장했습니다.")
    });
  }
  function toggleSchedulerRoutine(routineId, enabled, onDone) {
    return apiRequest("PUT", "/api/scheduler/routines/" + encodeURIComponent(String(routineId || "").trim()), {
      enabled: Boolean(enabled)
    }, onDone, {requireSecureManager: true});
  }
  function deleteSchedulerRoutine(routineId, onDone) {
    return apiRequest("DELETE", "/api/scheduler/routines/" + encodeURIComponent(String(routineId || "").trim()), null, onDone, {
      requireSecureManager: true,
      doneNotice: t("shell.done.routine_deleted", "컴패니언 자율 루틴을 삭제했습니다.")
    });
  }
  function runSchedulerRoutine(routineId, onDone) {
    return apiRequest("POST", "/api/scheduler/routines/" + encodeURIComponent(String(routineId || "").trim()) + "/run", "{}", onDone, {
      requireSecureManager: true,
      pendingNotice: t("shell.ops.routine_running", "컴패니언 자율 루틴({id})을 실행하는 중…", {id: routineId}),
      doneNotice: res => res?.routine?.last_summary || t("shell.done.routine_run", "컴패니언 자율 루틴을 실행했습니다 ({id}).", {id: routineId})
    });
  }
  function saveSettings(settingsJson) {
    return postManagerAction("/api/settings", String(settingsJson || "{}"), {
      doneNotice: t("shell.done.settings_saved", "런타임 설정(nerv.toml)을 저장하고 즉시 반영했습니다.")
    });
  }
  async function runDoctor(onResult) {
    if (!manager || zone !== "secure") {
      if (typeof onResult === "function") onResult("{}");
      return;
    }
    const current = epoch;
    try {
      const rep = await request("/api/doctor");
      if (current === epoch && typeof onResult === "function") onResult(JSON.stringify(rep));
    } catch (err) {
      if (current === epoch) fail(err);
    }
  }
  // `steering` uses its own independent lock (NOT `submitting`) so Interrupt / Steer buttons
  // remain responsive while a long-running `investigateCase` or `runCase` holds `submitting`.
  let steering = false;
  let pendingSteerCase = "";
  function openCaseSteer(caseId) {
    const cid = String(caseId || "").trim();
    if (!cid) return;
    pendingSteerCase = cid;
    go("/cases/" + encodeURIComponent(cid));
  }
  function consumeSteerFocusCase() {
    const v = pendingSteerCase;
    pendingSteerCase = "";
    return v;
  }
  async function steerCase(caseId, bodyJson, onDone) {
    const cid = String(caseId || "").trim();
    if (!cid || steering || !canOperate) return;
    let parsed = {};
    try { parsed = JSON.parse(String(bodyJson || "{}")); } catch { /* ignore */ }
    const act = String(parsed.action || "nudge");
    const current = epoch;
    steering = true;
    showToast(
      act === "interrupt"
        ? t("shell.ops.interrupting", "실행을 중단하는 중…")
        : t("shell.ops.steering", "에이전트에 추가 지시를 보내는 중…"),
      {level: "info"}
    );
    try {
      const res = await request("/api/cases/" + encodeURIComponent(cid) + "/steer", {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: String(bodyJson || "{}")
      });
      if (current === epoch) {
        if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
        await refresh({silent: true});
        if (current === epoch) {
          let msg;
          if (res && res.entry && (res.entry.ack_source === "already_completed" || res.resulting_state === "blocked_on_decision") && res.entry.agent_ack) {
            msg = res.entry.agent_ack;
          } else {
            msg = act === "interrupt"
              ? t("shell.done.case_interrupted", "실행을 중단했습니다 ({id}).", {id: cid})
              : (act === "interrupt_and_steer"
                ? t("shell.done.case_interrupt_steered", "실행을 중단하고 새 지시를 적용했습니다 ({id}).", {id: cid})
                : t("shell.done.case_steered", "다음 턴에 반영할 지시를 등록했습니다 ({id}).", {id: cid}));
          }
          showNotice(msg, false, true, "success");
        }
      }
    } catch (err) {
      if (current === epoch) fail(err);
    } finally {
      steering = false;
    }
  }
  function triageIssues(bodyJson) {
    return postManagerAction("/api/issues/triage", String(bodyJson || "{}"), {
      workspaceCreate: Boolean(workspaceID),
      doneNotice: res => res.mode === "set_handling" ? t("shell.issue_handling_saved","처리 유형을 저장했습니다.") : res.mode === "bundle_new_case"
        ? t("shell.done.issues_bundled", "선택한 이슈 {n}건으로 케이스({id})를 만들었습니다.", {n: res.count || 0, id: res.case_id || ""})
        : t("shell.done.issues_assigned", "선택한 이슈 {n}건을 기존 케이스({id})에 연결했습니다.", {n: res.count || 0, id: res.case_id || ""})
    });
  }
  function proposeIssues(bodyJson) {
    return postManagerAction("/api/issues/propose", String(bodyJson || "{}"), {
      workspaceCreate: Boolean(workspaceID),
      doneNotice: res => res?.case_id
        ? t("shell.done.issue_proposed_one", "케이스 제안({id})을 결정 수신함에 올렸습니다.", {id: res.case_id})
        : ((res?.count || 0) > 0
          ? t("shell.done.issues_proposed", "미연결 이슈 {n}건의 케이스 제안을 결정 수신함에 올렸습니다.", {n: res.count})
          : t("shell.done.issues_proposed_none", "새로 케이스를 제안할 미연결 이슈가 없습니다."))
    });
  }
  function syncWorkspaceIssues() {
    const clearOptimisticSyncBtn = () => {
      const btn = document.getElementById("sync-issues-btn");
      if (!btn || btn.getAttribute("data-optimistic-sync") !== "true") return;
      btn.removeAttribute("data-optimistic-sync");
      btn.removeAttribute("disabled");
      btn.removeAttribute("aria-busy");
      const idleLabel = btn.getAttribute("data-idle-label");
      if (idleLabel) {
        for (const node of btn.childNodes) {
          if (node.nodeType === 3) {
            node.textContent = idleLabel;
            break;
          }
        }
      }
    };
    const p = !workspaceID
      ? runSchedulerJob("connector_sync")
      : postManagerAction("/api/workspace/sync-issues", {}, {
        workspaceCreate: true,
        pendingNotice: t("shell.ops.syncing_ws_issues", "워크스페이스 소속 저장소의 외부 이슈를 동기화하는 중…"),
        doneNotice: res => {
          const synced = res?.synced || 0;
          const opened = res?.opened || 0;
          const updated = res?.updated || 0;
          const proposed = res?.proposed || 0;
          if (proposed > 0) {
            return t("shell.done.ws_issues_synced_proposed", "커넥터 {s}개 동기화 완료 (신규 {o}건, 갱신 {u}건, 케이스 제안 {p}건)", {s: synced, o: opened, u: updated, p: proposed});
          }
          return t("shell.done.ws_issues_synced", "커넥터 {s}개 동기화 완료 (신규 {o}건, 갱신 {u}건)", {s: synced, o: opened, u: updated});
        }
      });
    return Promise.resolve(p).finally(clearOptimisticSyncBtn);
  }
  function closeIssue(issueId, bodyJson) {
    const iid = String(issueId || "").trim();
    if (!iid) return;
    return postManagerAction("/api/issues/" + encodeURIComponent(iid) + "/close", String(bodyJson || "{}"), {
      workspaceCreate: Boolean(workspaceID),
      pendingNotice: t("shell.ops.closing_issue", "에이전트 종결 댓글 작성 및 이슈 닫기를 처리하는 중…"),
      doneNotice: res => res.pushed_external
        ? t("shell.done.issue_closed_ext", "이슈({id})에 종결 댓글을 남기고 외부 트래커까지 닫았습니다.", {id: iid})
        : t("shell.done.issue_closed", "이슈({id})를 종결 댓글과 함께 닫았습니다.", {id: iid})
    });
  }
  function archiveCase(caseId, archived = true) {
    const cid = String(caseId || "").trim();
    if (!cid) return;
    const arch = Boolean(archived);
    return postManagerAction("/api/cases/" + encodeURIComponent(cid) + "/archive", {archived: arch}, {
      caseWork: true,
      doneNotice: arch ? "" : t("shell.done.case_unarchived", "케이스({id}) 아카이브를 해제했습니다.", {id: cid}),
      afterRefresh: () => {
        if (!arch) return;
        showToast(t("shell.done.case_archived", "케이스({id})를 아카이브했습니다.", {id: cid}), {
          level: "info",
          timeout: 6000,
          action: t("shell.undo", "실행 취소"),
          onAction: () => archiveCase(cid, false)
        });
      }
    });
  }
  function extendCaseBudget(caseId, addMinutes) {
    const cid = String(caseId || "").trim();
    const mins = Number(addMinutes) || 0;
    if (!cid || mins <= 0) return;
    return postManagerAction("/api/cases/" + encodeURIComponent(cid) + "/extend-budget", {add_minutes: mins}, {
      caseWork: true,
      doneNotice: () => t("shell.done.case_budget_extended", "케이스({id}) 시간 한도를 +{mins}분 연장했습니다.", {id: cid, mins})
    });
  }
  function assignCaseWorkspace(caseId, workspaceId) {
    const cid = String(caseId || "").trim();
    const ws = String(workspaceId || "").trim();
    if (!cid || !ws) return;
    return postManagerAction("/api/cases/" + encodeURIComponent(cid) + "/workspace", {workspace_id: ws}, {
      doneNotice: () => t("shell.done.case_workspace_assigned", "케이스({id})를 워크스페이스({ws})에 할당했습니다.", {id: cid, ws})
    });
  }
  function updateCaseReleaseOptions(caseId, targetReleaseId, autoMergeOnVerify) {
    const cid = String(caseId || "").trim();
    if (!cid) return;
    const rel = String(targetReleaseId || "").trim();
    const autoMerge = Boolean(autoMergeOnVerify);
    return postManagerAction("/api/cases/" + encodeURIComponent(cid) + "/release-options", {
      target_release_id: rel,
      auto_merge_on_verify: autoMerge
    }, {
      workspaceCreate: Boolean(workspaceID),
      doneNotice: () => t("shell.done.case_release_options_updated", "케이스({id}) 릴리즈·자동 Merge 옵션을 저장했습니다.", {id: cid})
    });
  }
  function normalizeArchiveProgress(res, requestedArchived) {
    const prog = res && typeof res === "object" && res.archive_progress && typeof res.archive_progress === "object"
      ? res.archive_progress : null;
    const pending = Array.isArray(prog?.pending) ? prog.pending.filter(item => item && typeof item === "object") : [];
    const processed = Number.isFinite(Number(prog?.processed)) ? Number(prog.processed) : 0;
    const total = Number.isFinite(Number(prog?.total)) ? Number(prog.total) : 0;
    const retry = prog?.retry === "restore" ? "restore" : "archive";
    const hasPending = pending.length > 0 || (prog !== null && (requestedArchived ? res?.archived === false : res?.archived === true));
    return { raw: prog, pending, processed, total, retry, hasPending };
  }
  function formatArchiveReason(reason) {
    const key = String(reason || "").trim();
    if (key === "running") return t("shell.archive.reason.running", "실행 중");
    if (key === "state") return t("shell.archive.reason.state", "상태 변경 불가");
    if (key === "write_failed") return t("shell.archive.reason.write_failed", "저장 실패");
    if (key === "peer_pending") return t("shell.archive.reason.peer_pending", "협업 작업 진행 중");
    return key || t("shell.archive.reason.unknown", "보류");
  }
  function formatArchivePendingList(pending) {
    const items = Array.isArray(pending) ? pending : [];
    const shown = items.slice(0, 3).map(it => {
      const id = String(it?.id || "").trim() || "-";
      return `${id} (${formatArchiveReason(it?.reason)})`;
    });
    if (items.length > 3) {
      shown.push(t("shell.archive.pending_more", "외 {count}건", {count: items.length - 3}));
    }
    return shown.join(", ");
  }
  function syncArchivedReleaseStorage(rid, archivedNow) {
    try {
      const raw = localStorage.getItem("nerv.archivedReleases") || "";
      const set = new Set(raw.split(",").map(s => s.trim()).filter(Boolean));
      if (archivedNow) set.add(rid);
      else set.delete(rid);
      localStorage.setItem("nerv.archivedReleases", Array.from(set).join(","));
    } catch { /* ignore storage errors */ }
  }
  function archiveRelease(releaseId, archived = true) {
    const rid = String(releaseId || "").trim();
    if (!rid) return;
    const arch = Boolean(archived);
    let lastRes = null;
    return postManagerAction("/api/releases/" + encodeURIComponent(rid) + "/archive", {archived: arch}, {
      workspaceCreate: Boolean(workspaceID),
      onResult: res => {
        lastRes = res;
        const ap = normalizeArchiveProgress(res, arch);
        syncArchivedReleaseStorage(rid, arch && !ap.hasPending && res?.archived !== false);
      },
      doneNotice: "",
      afterRefresh: () => {
        const ap = normalizeArchiveProgress(lastRes, arch);
        if (ap.hasPending) {
          const isRestore = ap.retry === "restore";
          const detail = formatArchivePendingList(ap.pending);
          const msg = isRestore
            ? t(
                "shell.done.release_restore_pending",
                "릴리즈({id}) 복원 보류 ({processed}/{total} 처리, 보류 {pending}건: {items}). 사유 해소 후 재시도하세요.",
                {id: rid, processed: ap.processed, total: ap.total, pending: ap.pending.length, items: detail}
              )
            : t(
                "shell.done.release_archive_pending",
                "릴리즈({id}) 아카이브 보류 ({processed}/{total} 처리, 보류 {pending}건: {items}). 사유 해소 후 재시도하세요.",
                {id: rid, processed: ap.processed, total: ap.total, pending: ap.pending.length, items: detail}
              );
          showToast(msg, {
            level: "warn",
            timeout: 9000,
            action: isRestore
              ? t("shell.archive.retry_restore", "복원 재시도")
              : t("shell.archive.retry_archive", "아카이브 재시도"),
            onAction: () => archiveRelease(rid, !isRestore)
          });
          return;
        }
        if (!arch) {
          showNotice(t("shell.done.release_unarchived", "릴리즈({id}) 아카이브를 해제했습니다.", {id: rid}), false, true, "success");
          return;
        }
        showToast(t("shell.done.release_archived", "릴리즈({id})와 연결된 케이스·이슈·피드백을 아카이브했습니다.", {id: rid}), {
          level: "info",
          timeout: 6000,
          action: t("shell.undo", "실행 취소"),
          onAction: () => archiveRelease(rid, false)
        });
      }
    });
  }
  function archiveReleasesBatch(releaseIdsCsv) {
    const ids = String(releaseIdsCsv || "").split(",").map(s => s.trim()).filter(Boolean);
    if (ids.length === 0) return;
    if (ids.length === 1) return archiveRelease(ids[0], true);
    pending = {kind: "archive_releases_batch", releaseIds: ids};
    $("confirm-body").textContent = t(
      "shell.confirm.archive_releases_batch",
      "릴리즈 {count}건({list})을 순차 아카이브하고 연결된 케이스·이슈·피드백을 함께 정리합니다.",
      {count: ids.length, list: ids.slice(0, 4).join(", ") + (ids.length > 4 ? " 외 " + (ids.length - 4) + "건" : "")}
    );
    openConfirm("shell.confirm.archive_batch.title", "릴리즈 일괄 아카이브", "shell.confirm.archive_batch.apply", "일괄 아카이브");
  }
  function archiveCompletedCases() {
    return postManagerAction("/api/cases/archive-completed", {zone: String(zone || "secure")}, {
      caseWork: true,
      doneNotice: res => t("shell.done.cases_archived_bulk", "완료 및 종결된 케이스 {n}건을 아카이브했습니다.", {n: res?.count ?? 0})
    });
  }
  function requestProtectedPaths(caseId, reason = "") {
    const cid = String(caseId || "").trim();
    if (!cid) return;
    return postManagerAction("/api/cases/" + encodeURIComponent(cid) + "/protected-paths/request", {reason: String(reason || "").trim()}, {
      caseWork: true,
      doneNotice: () => t("shell.done.protected_paths_requested", "수신함에 케이스({id})의 보호 경로 쓰기 승인(고위험) 요청을 올렸습니다.", {id: cid})
    });
  }
  async function runAsyncInquiry(spec) {
    if ((!manager && !canOperate) || zone !== "secure") {
      if (typeof spec.onError === "function") spec.onError(new Error(t("shell.session.check_token", "권한을 확인하세요.")));
      return;
    }
    const sentEpoch = epoch;
    if (spec.sentMsg) showToast(spec.sentMsg, {level: "info"});
    try {
      const res = await request(spec.path, {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: JSON.stringify(spec.body ?? {})
      });
      if (sentEpoch !== epoch) return;
      if (typeof spec.onResult === "function") spec.onResult(res);
      const onTargetScreen = lastMenuId === spec.targetMenu;
      if (onTargetScreen) {
        await refresh(spec.loudRefresh ? {} : {silent: true});
      } else {
        lastBody = "";
      }
      if (sentEpoch !== epoch) return;
      if (typeof spec.onAfterRefresh === "function") spec.onAfterRefresh(res);
      if (spec.replyMsg) {
        showToast(spec.replyMsg, !onTargetScreen && spec.targetPath ? {
          level: "success",
          timeout: 5500,
          action: t("shell.toast.view_reply", "보러 가기"),
          onAction: () => go(spec.targetPath)
        } : {level: "success", timeout: 4200});
      }
    } catch (err) {
      if (typeof spec.onError === "function") spec.onError(err);
      if (sentEpoch === epoch) {
        if (err && err.status === 401) {
          fail(err);
        } else {
          const errText = String(err?.message || err || "error");
          showToast(t("shell.error.ask_failed", "컴패니언({id}) 질문 전송 실패: {err}", {
            id: spec.agentLabel || "agent",
            err: errText
          }), {level: "error", timeout: 6000});
        }
      }
    }
  }
  function askSeat(seatId, sessionId, question, onDone) {
    const sid = String(seatId || "").trim(), q = String(question || "").trim();
    if (!sid || !q) {
      if (typeof onDone === "function") onDone(JSON.stringify({__nerv_error: "empty"}));
      return;
    }
    return runAsyncInquiry({
      path: "/api/seats/" + encodeURIComponent(sid) + "/ask",
      body: {
        session_id: String(sessionId || "").trim(),
        question: q
      },
      agentLabel: sid,
      targetMenu: "seats",
      targetPath: "/companions",
      sentMsg: t("shell.ask.sent", "컴패니언({id})에게 질문을 보냈습니다.", {id: sid}),
      replyMsg: t("shell.done.seat_asked", "컴패니언({id})의 응답이 도착했습니다.", {id: sid}),
      onAfterRefresh: inq => { if (typeof onDone === "function") onDone(JSON.stringify(inq)); },
      onError: err => {
        if (typeof onDone === "function") {
          onDone(JSON.stringify({__nerv_error: String(err?.message || err || "error")}));
        }
      }
    });
  }
  function ask(caseId, decisionId, targetSeat, sessionIdOrQuestion, maybeQuestion, maybeOnDone) {
    const hasExplicitSession = maybeQuestion !== undefined && typeof maybeQuestion !== "function";
    const sess = hasExplicitSession ? String(sessionIdOrQuestion || "").trim() : "";
    const q = String(hasExplicitSession ? maybeQuestion : sessionIdOrQuestion || "").trim();
    const onDone = typeof maybeQuestion === "function" ? maybeQuestion : maybeOnDone;
    if (!q) {
      if (typeof onDone === "function") onDone(JSON.stringify({__nerv_error: "empty"}));
      return;
    }
    const seatLabel = String(targetSeat || "").trim() || "coordinator";
    return runAsyncInquiry({
      path: "/api/decisions/ask",
      body: {
        case_id: caseId,
        decision_id: decisionId,
        target_seat: targetSeat,
        session_id: sess,
        question: q
      },
      loudRefresh: true,
      agentLabel: seatLabel,
      targetMenu: "inbox",
      targetPath: "/inbox",
      sentMsg: t("shell.ask.sent_inbox", "수신함 결정 건에 대해 컴패니언({id})에게 질문을 보냈습니다.", {id: seatLabel}),
      replyMsg: t("shell.ask.recorded", "수신함 질문에 대한 컴패니언({id})의 응답이 도착했습니다.", {id: seatLabel}),
      onResult: inq => { if (typeof onDone === "function") onDone(JSON.stringify(inq)); },
      onError: err => {
        if (typeof onDone === "function") {
          onDone(JSON.stringify({__nerv_error: String(err?.message || err || "error")}));
        }
      }
    });
  }
  const CONFIRM_ACTION_HANDLERS = Object.freeze({
    __proto__: null,
    unlock_shared_workspace_edit(action) {
      const cb = action.onConfirm;
      closeConfirm();
      pending = null;
      submitting = false;
      if (typeof cb === "function") cb();
    },
    leave_dirty(action) {
      clearFormDirty();
      const nextPath = action.targetPath;
      const nextWS = action.targetWorkspace;
      closeConfirm();
      pending = null;
      submitting = false;
      if (nextWS !== undefined) {
        workspaceID = nextWS;
        const sel = $("active-workspace");
        if (sel) {
          sel.value = workspaceID;
          const chosenOpt = sel.querySelector(`md-select-option[value="${CSS.escape(workspaceID)}"]`);
          if (chosenOpt) syncWorkspacePickerWidth(sel, chosenOpt.textContent || workspaceID);
        }
        saveWorkspaceID(workspaceID);
        const resetPath = workspaceSwitchResetPath(appPath());
        syncWorkspaceURL(false, resetPath);
        evidenceInvalidated?.("*");
        enter(zone);
      } else if (nextPath) {
        go(nextPath, {force: true});
      }
    },
    async delete_peer(action, current) {
      const res = await request("/api/peers/" + encodeURIComponent(action.peerId), {method: "DELETE"});
      if (current===epoch) {
        await refresh();
        if (current===epoch) showNotice(t("shell.done.peer_deleted", "피어 노드를 삭제했습니다 ({id}).", {id: action.peerId}), false, true, "success");
        if (typeof action.onDone === "function") action.onDone(JSON.stringify(res || {}));
      }
    },
    async prune(action, current) {
      await request("/api/seats/"+encodeURIComponent(action.seatId)+"/dossier/"+encodeURIComponent(action.entryId)+"?zone="+encodeURIComponent(action.seatZone),{method:"DELETE"});
      if (current===epoch) {await refresh(); if(current===epoch) showNotice(t("shell.done.prune","업무 지침·기록 항목을 삭제했습니다 ({id}).",{id:action.entryId}), false, true, "success");}
    },
    async delete_seat(action, current) {
      await request("/api/seats/"+encodeURIComponent(action.seatId)+"?zone="+encodeURIComponent(action.seatZone),{method:"DELETE"});
      if (current===epoch) {
        if (location.pathname === "/companions/" + encodeURIComponent(action.seatId) || location.pathname === "/seats/" + encodeURIComponent(action.seatId)) {
          history.replaceState(null, "", "/companions");
        }
        await refresh();
        if(current===epoch) showNotice(t("shell.done.seat_deleted","컴패니언을 삭제했습니다 ({id}).",{id:action.seatId}), false, true, "success");
      }
    },
    async restart_seat(action, current) {
      await request("/api/seats/"+encodeURIComponent(action.seatId)+"/restart",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({zone:action.seatZone})});
      if (current===epoch) {
        await refresh();
        if(current===epoch) showNotice(t("shell.done.seat_restart","에이전트 프로세스를 재부팅했습니다 ({id}). 다음 턴에 새 프로세스로 기동됩니다.",{id:action.seatId}), false, true, "success");
      }
    },
    async delete_project(action, current) {
      await request("/api/projects/"+encodeURIComponent(action.projectId),{method:"DELETE"});
      if (current===epoch) {await refresh(); if(current===epoch) showNotice(t("shell.done.project_deleted","배포 대상을 삭제했습니다 ({id}).",{id:action.projectId}), false, true, "success");}
    },
    async retry_release_tests(action, current) {
      await request("/api/releases/"+encodeURIComponent(action.releaseId)+"/tests",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({confirm:action.confirm})});
      if (current===epoch) await refresh();
    },
    async deploy(action, current) {
      const body = action.stageId ? {stage_id: action.stageId} : {};
      const result=await request("/api/releases/"+encodeURIComponent(action.releaseId)+"/deploy",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(body)});
      if (current===epoch) {await refresh(); if(current===epoch) showNotice(result.released === false ? t("releases.deploying","배포 반영 확인 중") : (action.stageId ? t("shell.done.deploy_stage","스테이지 배포를 완료했습니다 ({id} / {stage}).",{id:action.releaseId, stage:action.stageId}) : t("shell.done.deploy","릴리즈 배포를 기록했습니다 ({id}).",{id:action.releaseId})), false, true, "success");}
    },
    async archive_releases_batch(action, current) {
      const ids = Array.isArray(action.releaseIds) ? action.releaseIds : [];
      const total = ids.length;
      updateConfirmProgress(0, total, t("shell.progress.archive_batch_start", "릴리즈 {count}건 일괄 아카이브 준비 중…", {count: total}));
      const completedIds = [];
      const pendingResults = [];
      for (let idx = 0; idx < total; idx++) {
        const rid = ids[idx];
        updateConfirmProgress(idx, total, t("shell.progress.archive_batch_item", "{id} 아카이브 중…", {id: rid}));
        const res = await request("/api/releases/" + encodeURIComponent(rid) + "/archive", {
          method: "POST",
          headers: {"Content-Type": "application/json"},
          body: JSON.stringify({archived: true})
        });
        const ap = normalizeArchiveProgress(res, true);
        if (ap.hasPending) {
          pendingResults.push({rid, ap});
          syncArchivedReleaseStorage(rid, false);
          updateConfirmProgress(idx + 1, total, t(
            "shell.progress.archive_batch_item_pending",
            "{id} 아카이브 보류 ({processed}/{total})",
            {id: rid, processed: ap.processed, total: ap.total}
          ));
        } else {
          completedIds.push(rid);
          syncArchivedReleaseStorage(rid, true);
          updateConfirmProgress(idx + 1, total, t("shell.progress.archive_batch_item_done", "{id} 아카이브 완료", {id: rid}));
        }
      }
      if (current===epoch) {
        await refresh();
        if (current===epoch) {
          if (pendingResults.length === 0) {
            showNotice(t("shell.done.release_archived_batch", "릴리즈 {count}건을 일괄 아카이브했습니다.", {count: completedIds.length}), false, true, "success");
          } else {
            const pendingIds = pendingResults.map(p => p.rid);
            const allPendingItems = pendingResults.flatMap(p => p.ap.pending);
            const summary = formatArchivePendingList(allPendingItems);
            const msg = t(
              "shell.done.release_archived_batch_partial",
              "일괄 아카이브 완료 {done}건 · 보류 {pending}건 ({items}). 보류 사유 해소 후 재시도하세요.",
              {done: completedIds.length, pending: pendingResults.length, items: summary}
            );
            showToast(msg, {
              level: "warn",
              timeout: 10000,
              action: t("shell.archive.retry_archive", "아카이브 재시도"),
              onAction: () => archiveReleasesBatch(pendingIds.join(","))
            });
          }
        }
      }
    },
    async merge_release_prs(action, current) {
      const body = {merge_method: action.mergeMethod || "squash"};
      if (action.prNumber > 0) { body.pr_number = action.prNumber; body.repo = action.repo; }
      const result = await request("/api/releases/"+encodeURIComponent(action.releaseId)+"/merge-prs",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(body)});
      if (current===epoch) {
        await refresh();
        if (current===epoch) {
          const count = Array.isArray(result.merged) ? result.merged.filter(m => m && m.merged).length : 0;
          const sha = result.candidate_sha ? String(result.candidate_sha).slice(0, 7) : "";
          const msg = !count && !result.updated_sha
            ? t("shell.done.merge_prs_sync", "PR 병합 상태를 확인했습니다.")
            : result.updated_sha && sha
            ? t("shell.done.merge_prs_sha", "PR {count}건 Merge 완료 · candidate_sha 갱신 ({sha})", {count, sha})
            : t("shell.done.merge_prs", "PR {count}건 Merge를 완료했습니다.", {count});
          showNotice(result.test_dispatch_error || msg, !!result.test_dispatch_error, true);
        }
      }
    },
    async rollback(action, current) {
      const result=await request("/api/releases/"+encodeURIComponent(action.releaseId)+"/rollback",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({reason:action.reason})});
      if (current===epoch) {await refresh(); if(current===epoch) showNotice(result.rolled_back === false ? t("releases.rollingBack","롤백 반영 확인 중") : t("shell.done.rollback","릴리즈 롤백을 기록했습니다 ({id}).",{id:action.releaseId}), false, true, "success");}
    },
    async decision(action, current) {
      const waiver = action.body.option === "approve_waive";
      const result = await request("/api/decisions/resolve", {
        method: "POST",
        headers: {"Content-Type":"application/json"},
        body: JSON.stringify(action.body),
        ...(waiver ? {signal: AbortSignal.timeout(30000)} : {})
      });
      if (waiver && current === epoch) {
        if (!result?.resolved || result.decision_id !== action.body.decision_id) throw new Error(waiverNotice("decisionUnknown"));
        showNotice(waiverNotice("approved"), false, true, "success");
        await refresh();
        return;
      }
      if (current===epoch) {
        await refresh();
        if (current===epoch) {
          const createdCaseId = String(result?.created_case_id || "").trim();
          if (createdCaseId) {
            const seat = String(result?.assigned_seat || "").trim();
            const cMsg = seat
              ? t("shell.done.release_failure_case_seat", "릴리즈 실패 수정 케이스({id})를 생성하고 {companion} 컴패니언 실행을 시작했습니다.", {id: createdCaseId, companion: seat})
              : t("shell.done.release_failure_case", "릴리즈 실패 수정 케이스({id})를 생성했습니다.", {id: createdCaseId});
            showToast(cMsg, {
              level: "success",
              timeout: 7000,
              action: t("shell.open_case", "케이스 열기"),
              onAction: () => go("/cases/" + encodeURIComponent(createdCaseId))
            });
          } else if (result?.action_error) {
            showNotice(t("shell.done.decision_action_error", "결정은 저장됐지만 후속 작업에 실패했습니다. {error}", {error: String(result.action_error)}), true, true, "error");
          } else if (result?.repair_accepted) {
            showNotice(t("shell.done.repairAccepted", "{companion}에 수정 작업을 배정하고 실행 요청을 접수했습니다. 실제 시작 여부는 케이스({id})에서 확인하세요.", {companion: result.assigned_seat, id: action.body.case_id}), false, true, "success");
          } else if (result?.rerun_dispatched && result.verification_case_id) {
            showNotice(t("shell.done.verification_accepted", "결정을 저장하고 검증 요청을 접수했습니다. 실제 시작 여부는 검증 케이스({id})에서 확인하세요.", {id: result.verification_case_id}), false, true, "success");
          } else if (result?.rerun_dispatched) {
            showNotice(t("shell.done.release_failure_rerun", "실패한 마일스톤({id}) 재실행을 시작했습니다.", {id: result.milestone_id || ""}), false, true, "success");
          } else {
            showNotice(result.published?t("shell.done.published","산출물을 개방 구역에 게시했습니다."):t("shell.done.decision","결정을 기록했습니다."), false, true, "success");
          }
        }
      }
    },
  });

  async function submitDecision() {
    if (!pending || submitting) return;
    const action=pending, current=epoch;
    submitting=true; $("apply").disabled=true;
    startConfirmProgress(action);
    const trackBgOp = action.kind !== "unlock_shared_workspace_edit" && action.kind !== "leave_dirty";
    const bgOpKey = trackBgOp ? bgOpKeyForAction(action) : "";
    if (trackBgOp) {
      const targetId = String(action.releaseId || action.seatId || action.projectId || action.peerId || action.body?.decision_id || "");
      startBackgroundOp(bgOpKey, {
        kind: action.kind,
        targetId,
        label: bgOpLabelForAction(action)
      });
    }
    let bgOpFailed = false;
    let bgOpErrMsg = "";
    try {
      const handler = CONFIRM_ACTION_HANDLERS[action.kind];
      if (!handler) throw new Error("Unknown confirmation action: " + action.kind);
      await handler(action, current);
    } catch(err) {
      bgOpFailed = true;
      if (action.kind === "decision" && action.body.option === "approve_waive") {
        const key = err.status === 403 ? "forbidden" : err.name === "TimeoutError" ? "decisionTimeout" : "decisionUnknown";
        err = Object.assign(new Error(waiverNotice(key)), {status: err.status});
      }
      bgOpErrMsg = String(err?.message || err || "");
      if (current===epoch && (err.status===409 || (err.status===400 && /snapshot_token/i.test(err.message))) && action.kind==="decision") {
        invalidateInboxRead();
        await refresh();
        if (current===epoch) showNotice(inboxConflictNotice(action.body.option), true, true);
      }
      else if (current===epoch && err.status===400 && action.kind==="decision") {
        const key = action.body.case_id+"/"+action.body.decision_id;
        evidenceInvalidated?.(key);
        emitEvidenceInvalidated(key);
        const card = panels.get("decision/" + key);
        if (card) card.inputs = null;
        lastBody = "";
        await refresh({silent:true});
        if(current===epoch) fail(err);
      }
      else if(current===epoch) fail(err);
    } finally {
      if (trackBgOp && bgOpKey) {
        finishBackgroundOp(bgOpKey, {
          status: bgOpFailed ? "error" : "done",
          message: bgOpFailed ? bgOpErrMsg : ""
        });
      }
      submitting = false;
      // Local handlers close before navigating or invoking callbacks. A second
      // Material close animation can dismiss the next confirmation.
      if (pending === action) {
        $("apply").disabled = false;
        pending = null;
        closeConfirm();
      }
    }
  }
  function unwrapTokenInput(raw) {
    const trimmed = String(raw || "").trim();
    if (!trimmed.startsWith("{")) return trimmed;
    try {
      const obj = JSON.parse(trimmed);
      if (obj && typeof obj === "object") {
        return String(obj.secure_token || obj.open_token || obj.token || trimmed).trim();
      }
    } catch { /* keep raw string */ }
    return trimmed;
  }
  function installSingleLineInputGuards() {
    if (typeof CSSStyleSheet === "undefined") return;
    const attachShadowRule = (tagName, cssText) => {
      const apply = () => {
        const Ctor = customElements.get(tagName);
        if (!Ctor) return;
        const sheet = new CSSStyleSheet();
        sheet.replaceSync(cssText);
        if (Array.isArray(Ctor.elementStyles) && !Ctor.__nervNoWrapApplied) {
          Ctor.elementStyles.push(sheet);
          Ctor.__nervNoWrapApplied = true;
        }
        for (const el of document.querySelectorAll(tagName)) {
          const sr = el.shadowRoot;
          if (sr && Array.isArray(sr.adoptedStyleSheets) && !sr.adoptedStyleSheets.includes(sheet)) {
            sr.adoptedStyleSheets = [...sr.adoptedStyleSheets, sheet];
          }
        }
      };
      if (customElements.get(tagName)) apply();
      else customElements.whenDefined(tagName).then(apply);
    };
    const selectCSS = `
      :host,
      .select,
      .field {
        resize: none !important;
      }
      :host(.dock-seat),
      :host(.workspace-picker) {
        min-width: 0 !important;
      }
      :host(.dock-seat) .select,
      :host(.dock-seat) .field {
        min-width: 0 !important;
        width: 100% !important;
        max-width: 100% !important;
        height: 36px !important;
        min-height: 36px !important;
      }
      @media (max-width: 720px) {
        :host(.dock-seat) .select,
        :host(.dock-seat) .field {
          height: var(--nerv-touch-size, 44px) !important;
          min-height: var(--nerv-touch-size, 44px) !important;
        }
      }
      :host(.dock-seat) .field {
        overflow: hidden !important;
      }
      :host(.workspace-picker) .select,
      :host(.workspace-picker) .field {
        min-width: 0 !important;
        width: 100% !important;
        max-width: 100% !important;
      }
      #label {
        box-sizing: border-box !important;
        white-space: nowrap !important;
        overflow: hidden !important;
        text-overflow: ellipsis !important;
        display: block !important;
        width: 100% !important;
        max-width: 100% !important;
        min-width: 0 !important;
      }
      :host(.dock-seat) #label {
        padding-inline-end: 8px !important;
      }
      :host(.dock-seat.has-unread-others) #label {
        padding-inline-end: 20px !important;
      }
      md-menu {
        min-width: max(var(--__menu-min-width, 100%), min(max-content, 92vw)) !important;
        max-width: min(92vw, 760px) !important;
      }
      :host(.dock-seat) md-menu {
        min-width: var(--__menu-min-width, 100%) !important;
        max-width: min(360px, calc(100vw - 24px)) !important;
        --md-menu-item-leading-space: 14px;
        --md-menu-item-trailing-space: 16px;
      }
      @media (max-width: 960px) {
        :host(.dock-seat) md-menu {
          min-width: var(--__menu-min-width, 100%) !important;
          max-width: var(--__menu-max-width, min(360px, calc(100vw - 24px))) !important;
          --md-menu-container-max-height: min(44dvh, 280px);
          max-height: min(44dvh, 280px) !important;
          z-index: 80 !important;
        }
      }
    `;
    attachShadowRule("md-outlined-select", selectCSS);
    attachShadowRule("md-filled-select", selectCSS);
    attachShadowRule("md-select-option", `
      md-item {
        white-space: nowrap !important;
        max-width: 100% !important;
      }
      [slot="headline"], [slot="supporting-text"] {
        overflow: hidden !important;
        text-overflow: ellipsis !important;
        white-space: nowrap !important;
      }
    `);
    const fieldLabelCSS = `
      .field, .container-overflow, .container, .middle, .content, .content-slot {
        min-width: 0 !important;
        max-width: 100% !important;
      }
      .middle, .content, .content-slot {
        overflow: hidden !important;
      }
      .label.resting, .label.floating {
        white-space: nowrap !important;
        overflow: hidden !important;
        text-overflow: ellipsis !important;
        max-width: 100% !important;
      }
      .supporting-text {
        white-space: normal !important;
        overflow-wrap: anywhere !important;
        word-break: break-word !important;
        min-width: 0 !important;
        max-width: 100% !important;
      }
    `;
    attachShadowRule("md-outlined-field", fieldLabelCSS);
    attachShadowRule("md-filled-field", fieldLabelCSS);
    const textFieldResizeCSS = `
      :host(:not([type="textarea"])),
      :host(:not([type="textarea"])) .text-field,
      :host(:not([type="textarea"])) .field {
        resize: none !important;
      }
    `;
    attachShadowRule("md-outlined-text-field", textFieldResizeCSS);
    attachShadowRule("md-filled-text-field", textFieldResizeCSS);
  }
  async function decideHandoff(node,id,action,result) {
    try {
      await request("/api/remote-handoffs?zone="+encodeURIComponent(zone), {method:"POST", headers:{"Content-Type":"application/json"},body:JSON.stringify({node,id,action,result})});
      await refresh({silent:true});
    } catch(err){fail(err);}
  }

  // CASE-NERV-1276: Register Companions (seats) as an independent Feature Plugin module
  // owning seat inquiry live-tail merging and deactivation cleanup via explicit context.
  if (typeof NervExtensionRegistry !== "undefined") {
    NervExtensionRegistry.attachFeatureModule("seats", {
      routeHooks: {
        mergeOutput(body, tails) {
          let changed = false;
          for (const turns of Object.values(body?.inquiries || {})) for (const turn of turns) {
            const tail = tails.get(turn.run_id);
            if (tail && turn.status === "running" && tail.latest_output && turn.answer !== tail.latest_output) {
              turn.answer = tail.latest_output;
              changed = true;
            }
          }
          return changed;
        }
      },
      onDeactivate(ctx) {
        if (ctx?.state?.getMountedOutput?.()?.menu === "seats") {
          ctx.state.setMountedOutput(undefined);
        }
      }
    });
  }
