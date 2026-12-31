  function saveProject(projectJson, isUpdate, projectId, onDone) {
    const pid = String(projectId || "").trim();
    const path = isUpdate && pid ? ("/api/projects/" + encodeURIComponent(pid)) : "/api/projects";
    return postManagerAction(path, String(projectJson || "{}"), {
      workspaceAdmin: Boolean(workspaceID),
      method: isUpdate && pid ? "PUT" : "POST",
      onResult: res => { if (typeof onDone === "function") onDone(JSON.stringify(res || {})); },
      onError: err => { if (typeof onDone === "function") onDone(JSON.stringify({__nerv_error: String(err?.message || err || "error")})); },
      doneNotice: res => isUpdate
        ? t("shell.done.project_updated", "배포 대상을 수정했습니다 ({id}).", {id: res?.project?.project_id || pid})
        : t("shell.done.project_created", "새 배포 대상을 추가했습니다 ({id}).", {id: res?.project?.project_id || pid})
    });
  }
  async function validateProject(projectId, onResult) {
    const pid = String(projectId || "").trim();
    if (!pid || (!manager && workspaceRole !== "admin") || zone !== "secure") {
      if (typeof onResult === "function") onResult("{}");
      return;
    }
    const current = epoch;
    try {
      const rep = await request("/api/projects/" + encodeURIComponent(pid) + "/validate", {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: "{}"
      });
      if (current === epoch && typeof onResult === "function") onResult(JSON.stringify(rep || {}));
    } catch (err) {
      if (current === epoch) {
        fail(err);
        if (typeof onResult === "function") onResult(JSON.stringify({__nerv_error: String(err?.message || err || "error")}));
      }
    }
  }
  async function updateReleasePlan(releaseId, patchJson, projectId, done) {
    const patch = JSON.parse(patchJson || "{}");
    if ((patch.issues_csv || patch.included_issues?.length) &&
        !await validateReleaseIssues(patch, projectId, done)) return;
    return postManagerAction("/api/releases/" + encodeURIComponent(releaseId), String(patchJson || "{}"), {
      workspaceCreate:Boolean(workspaceID), method: "PATCH", preserveDraft: true,
      onResult: () => { if (typeof done === "function") done(JSON.stringify({ok: true})); },
      onError: err => notifyReleasePlanError(done, err),
      doneNotice: res => t("shell.done.release_updated", "릴리즈 계획을 수정했습니다 ({id}).", {id: res?.release?.release_id || releaseId})
    });
  }
  function applyOptimisticMilestonePatch(row, milestoneId, patch) {
    const rel = row?.release || row;
    if (!rel) return false;
    const sched = Array.isArray(rel.test_schedule) ? rel.test_schedule : [];
    let changed = false;
    let targetMilestone = null;
    for (const m of sched) {
      if (!m || m.milestone_id !== milestoneId) continue;
      targetMilestone = m;
      if (patch.status && m.status !== patch.status) { m.status = patch.status; changed = true; }
      if (patch.artifact_uri) { m.artifact_uri = patch.artifact_uri; changed = true; }
      if (patch.waive_decision_id) { m.waive_decision_id = patch.waive_decision_id; changed = true; }
      if (Array.isArray(patch.checklist)) {
        m.checklist = patch.checklist.map((item, idx) => ({
          id: String(item?.id || `chk-${idx + 1}`),
          label: String(item?.label || ""),
          checked: Boolean(item?.checked)
        }));
        changed = true;
        const anyChecked = m.checklist.some(it => it.checked);
        const curStatus = String(m.status || "").trim();
        if (!String(m.workflow || "").trim() && anyChecked && (!curStatus || curStatus === NERV_ENUMS.MILESTONE_STATUS.PENDING)) {
          m.status = NERV_ENUMS.MILESTONE_STATUS.RUNNING;
        }
      }
      break;
    }
    if (!changed || !targetMilestone) return false;
    const relProj = String(rel.project_id || "").trim();
    const targetStage = String(targetMilestone.stage_id || relProj).trim();
    const isPassed = st => st === NERV_ENUMS.MILESTONE_STATUS.PASSED || st === NERV_ENUMS.MILESTONE_STATUS.WAIVED;
    let allPassed = 0, allTotal = 0, allFailed = 0;
    let stagePassed = 0, stageTotal = 0, stageFailed = 0;
    for (const m of sched) {
      if (!m) continue;
      const st = String(m.status || "").trim();
      allTotal++;
      if (isPassed(st)) allPassed++;
      else if (st === NERV_ENUMS.MILESTONE_STATUS.FAILED) allFailed++;
      const mStage = String(m.stage_id || "").trim();
      if (targetStage && (mStage === targetStage || (!mStage && targetStage === relProj))) {
        stageTotal++;
        if (isPassed(st)) stagePassed++;
        else if (st === NERV_ENUMS.MILESTONE_STATUS.FAILED) stageFailed++;
      }
    }
    if (rel.state === NERV_ENUMS.RELEASE_STATE.PLANNING && [NERV_ENUMS.MILESTONE_STATUS.RUNNING, NERV_ENUMS.MILESTONE_STATUS.PASSED, NERV_ENUMS.MILESTONE_STATUS.FAILED, NERV_ENUMS.MILESTONE_STATUS.WAIVED].includes(String(targetMilestone.status || "").trim())) {
      rel.state = NERV_ENUMS.RELEASE_STATE.TESTING;
    }
    if (row && typeof row === "object") {
      if (row.readiness && typeof row.readiness === "object") {
        row.readiness.milestones_passed = allPassed;
        row.readiness.milestones_total = allTotal;
        if (allPassed < allTotal || allFailed > 0) row.readiness.ready = false;
      }
      if (targetStage && row.stage_readiness && typeof row.stage_readiness === "object") {
        const sr = row.stage_readiness[targetStage];
        if (sr && typeof sr === "object") {
          sr.milestones_passed = stagePassed;
          sr.milestones_total = stageTotal;
          if (stagePassed < stageTotal || stageFailed > 0) sr.ready = false;
        }
      }
    }
    return true;
  }
  function optimisticUpdateReleaseMilestone(releaseId, milestoneId, patch) {
    const view = mountedReleases;
    if (!view || view.zone !== zone || $("nerv-view")?.dataset?.screen !== "releases") return;
    const rows = Array.isArray(view.body?.releases) ? view.body.releases : [];
    let changed = false;
    for (const row of rows) {
      const rel = row?.release || row;
      if (!rel || rel.release_id !== releaseId) continue;
      changed = applyOptimisticMilestonePatch(row, milestoneId, patch);
      break;
    }
    if (!changed) return;
    const source = JSON.stringify(view.body);
    const update = panels.size > 0;
    if (!update) {
      runPageCleanups();
      $("nerv-view").replaceChildren();
    }
    $("nerv-view").dataset.screen = "releases";
    drawSnapshot(view.draw, source, view.detail, false);
    mountedReleases = view;
  }
  function releaseGate(releaseId, milestoneId) {
    const rel = mountedReleases?.body?.releases?.map(row => row.release || row).find(r => r.release_id === releaseId);
    return rel?.test_schedule?.find(m => m.milestone_id === milestoneId);
  }
  function waiverNotice(key, vars) {
    const messages = {
      approved: () => t("shell.waiver.approved", "면제 승인 저장 완료 · 적용 대기. 릴리즈 및 배포에서 해당 관문의 「승인된 관문 면제 적용」을 선택하세요."),
      decisionTimeout: () => t("shell.waiver.decisionTimeout", "면제 승인 응답 시간이 초과됐습니다. 결정 수신함을 새로고침한 후 승인 대기 중일 때만 다시 시도하세요."),
      decisionUnknown: () => t("shell.waiver.decisionUnknown", "면제 승인 응답을 확인하지 못했습니다. 결정 수신함과 릴리즈를 새로고침하고 승인 대기 중일 때만 다시 시도하세요."),
      timeout: () => t("shell.waiver.timeout", "면제 적용 응답 시간이 초과됐습니다. 릴리즈를 새로고침하고 미적용인 경우에만 다시 시도하세요."),
      delayed: () => t("shell.waiver.delayed", "면제 적용 요청이 접수됐습니다. 재조회가 지연되면 릴리즈를 새로고침해 저장 결과를 확인하세요."),
      busy: () => t("shell.waiver.busy", "다른 요청을 처리 중입니다. 완료 후 면제 상태를 확인하세요."),
      missing: () => t("shell.waiver.missing", "면제 대상이나 승인을 확인할 수 없습니다. 릴리즈를 새로고침하세요."),
      reason: () => t("shell.waiver.reason", "사유가 비어 있어 전송하지 않았습니다. 면제 적용을 다시 선택하고 사유를 입력하세요."),
      pending: () => t("shell.waiver.pending", "{ms} 면제 적용과 저장 결과를 확인하고 있습니다.", {ms: vars.ms}),
      saved: () => t("shell.waiver.saved", "{ms} 면제 적용을 확인했습니다. 관문 카드에서 사유를 확인하세요.", {ms: vars.ms}),
      network: () => t("shell.waiver.network", "통신 오류로 면제 응답을 받지 못했습니다. 연결을 확인한 후 릴리즈를 새로고침하고 미적용인 경우에만 다시 시도하세요."),
      unknown: () => t("shell.waiver.unknown", "면제 저장 결과를 확인하지 못했습니다. 릴리즈를 새로고침하고 미적용인 경우에만 다시 시도하세요."),
      rejected: () => t("shell.waiver.rejected", "면제 적용 오류 (HTTP {code}). 릴리즈를 새로고침한 뒤 권한과 대상 관문의 승인 상태를 확인하세요.", {code: vars.code}),
      forbidden: () => t("shell.waiver.forbidden", "면제 적용 권한이 없습니다. 워크스페이스 운영 권한을 확인하세요.")
    };
    return messages[key]();
  }
  function updateReleaseMilestone(releaseId, milestoneId, status, artifactUri, waiveDecisionId, evidenceJSON) {
    const nextStatus = String(status || "").trim();
    const nextArtifact = String(artifactUri || "").trim();
    const nextWaive = String(waiveDecisionId || "").trim();
    const canAct = Boolean(workspaceID) ? ["operator","admin"].includes(workspaceRole) : (manager && zone === "secure");
    const waiver = nextStatus === "waived";
    const ms = releaseGate(releaseId, milestoneId);
    if (waiver) {
      if (!canAct) return showNotice(waiverNotice("forbidden"), true);
      if (submitting) return showNotice(waiverNotice("busy"), true);
      if (!ms || !nextWaive || ms.status === "waived") return showNotice(waiverNotice("missing"), true);
    }
    let reason;
    if (canAct && (nextStatus === "passed" || nextStatus === "waived")) {
      if (ms?.mode === "agent_auto" && ms.status !== nextStatus) {
        reason = window.prompt(t("shell.milestone.reason", "자동 검증과 별도로 마감합니다. 처리 사유를 입력하세요."));
        if (reason == null) return;
        reason = reason.trim();
        if (!reason) {
          if (waiver) showNotice(waiverNotice("reason"), true);
          return;
        }
      }
    }
    // Never move a waiver card before the server accepts the decision.
    if (canAct && nextStatus && !waiver) {
      optimisticUpdateReleaseMilestone(releaseId, milestoneId, {
        status: nextStatus,
        artifact_uri: nextArtifact,
        waive_decision_id: nextWaive
      });
    }
    return postManagerAction("/api/releases/" + encodeURIComponent(releaseId) + "/milestones/" + encodeURIComponent(milestoneId), {
      add_comment: reason,
      evidence: evidenceJSON ? JSON.parse(evidenceJSON) : undefined,
      status: nextStatus,
      artifact_uri: nextArtifact,
      waive_decision_id: nextWaive
    }, {
      workspaceCreate:Boolean(workspaceID), queueable: !waiver, nonBlockingRefresh: !waiver, refreshOnError: true,
      ...(waiver ? {
        timeoutMs: 30000,
        pendingNotice: waiverNotice("pending", {ms: milestoneId}),
        onResult: () => showNotice(waiverNotice("delayed")),
        onError: err => {
          if (err.status === 401) return false;
          // Only expose status and local guidance, never the raw response body.
          let message;
          if (err.status) message = waiverNotice("rejected", {code: err.status});
          else if (err.name === "TimeoutError") message = waiverNotice("timeout");
          else if (err.message === "busy" || err.message === "forbidden") message = waiverNotice(err.message);
          else message = waiverNotice("network");
          showNotice(message, true);
          if (err.status || (err.message !== "busy" && err.message !== "forbidden")) void refresh({silent:true});
          return true;
        },
        afterRefresh: () => {
          const saved = releaseGate(releaseId, milestoneId);
          const confirmed = saved?.status === "waived" && saved.waive_decision_id === nextWaive &&
            (ms.mode !== "agent_auto" || saved.completion_reason === reason);
          showNotice(waiverNotice(confirmed ? "saved" : "unknown", {ms: milestoneId}), !confirmed, true, confirmed ? "success" : "error");
        }
      } : {}),
      doneNotice: waiver ? "" : t("shell.done.milestone_updated", "검증 항목 상태를 갱신했습니다 ({ms}: {st}).", {ms: milestoneId, st: status})
    });
  }
  function setMilestoneOwner(releaseId, milestoneId, ownerSeat) {
    return postManagerAction("/api/releases/" + encodeURIComponent(releaseId) + "/milestones/" + encodeURIComponent(milestoneId), {
      owner_seat: String(ownerSeat || "").trim()
    }, {
      workspaceCreate:Boolean(workspaceID), queueable: true, nonBlockingRefresh: true, doneNotice: t("shell.done.milestone_owner", "검증 담당자를 지정했습니다 ({ms}).", {ms: milestoneId})
    });
  }
  function saveMilestoneChecklist(releaseId, milestoneId, checklistJson) {
    const items = checklistJson ? JSON.parse(checklistJson) : [];
    const canAct = Boolean(workspaceID) ? ["operator","admin"].includes(workspaceRole) : (manager && zone === "secure");
    if (canAct && Array.isArray(items)) {
      optimisticUpdateReleaseMilestone(releaseId, milestoneId, {checklist: items});
    }
    return postManagerAction("/api/releases/" + encodeURIComponent(releaseId) + "/milestones/" + encodeURIComponent(milestoneId), {
      checklist: items
    }, {
      workspaceCreate:Boolean(workspaceID), queueable: true, nonBlockingRefresh: true, refreshOnError: true, doneNotice: ""
    });
  }
  function updateMilestoneMeta(releaseId, milestoneId, patchJson) {
    const body = patchJson ? JSON.parse(patchJson) : {};
    return postManagerAction("/api/releases/" + encodeURIComponent(releaseId) + "/milestones/" + encodeURIComponent(milestoneId), body, {
      workspaceCreate:Boolean(workspaceID), queueable: !body.publication_scope, nonBlockingRefresh: true, doneNotice: ""
    });
  }
  function uploadMilestoneAttachment(releaseId, milestoneId, file, onDone) {
    if (!file) return;
    const fd = new FormData();
    fd.append("file", file);
    const headers = {};
    if (token) headers["Authorization"] = "Bearer " + token;
    if (workspaceID) headers["X-Nerv-Workspace"] = workspaceID;
    const url = (BASE || "") + "/api/releases/" + encodeURIComponent(releaseId) + "/milestones/" + encodeURIComponent(milestoneId) + "/attachments";
    fetch(url, {method: "POST", body: fd, headers, credentials: "same-origin"})
      .then(async res => {
        const data = await res.json().catch(() => ({}));
        if (!res.ok) {
          toast(data.error || t("shell.upload.failed", "파일 업로드 실패 ({status})", {status: res.status}), true);
          if (typeof onDone === "function") onDone(JSON.stringify({__nerv_error: data.error || "upload failed"}));
          return;
        }
        toast(t("shell.upload.done", "파일을 첨부했습니다."));
        if (typeof onDone === "function") onDone(JSON.stringify(data));
        refresh();
      })
      .catch(err => {
        toast(t("shell.upload.error", "파일 업로드 오류: {err}", {err: (err && err.message) || err}), true);
        if (typeof onDone === "function") onDone(JSON.stringify({__nerv_error: String(err)}));
      });
  }
  function requestReleaseDeploy(releaseId, caseId, candidateSha) {
    const cleanCase = String(caseId || "").trim();
    return postManagerAction("/api/releases/" + encodeURIComponent(releaseId) + "/request-deploy", {
      ...(cleanCase ? {case_id: cleanCase} : {}),
      candidate_sha: String(candidateSha || "").trim()
    }, {
      workspaceCreate:Boolean(workspaceID), nonBlockingRefresh: true, doneNotice: res => t("shell.done.deploy_requested", "배포 승인을 요청했습니다 ({id}).", {id: res?.decision_id || releaseId})
    });
  }
  function requestMilestoneWaive(releaseId, milestoneId, caseId, reason) {
    const cleanCase = String(caseId || "").trim();
    return postManagerAction("/api/releases/" + encodeURIComponent(releaseId) + "/request-waive", {
      milestone_id: String(milestoneId || "").trim(),
      ...(cleanCase ? {case_id: cleanCase} : {}),
      reason: String(reason || "").trim()
    }, {
      workspaceCreate:Boolean(workspaceID), doneNotice: res => t("shell.done.waive_requested", "검증 관문 면제를 요청했습니다 ({id}).", {id: res?.decision_id || milestoneId})
    });
  }
  function saveTeamRoles(zone, revision, text) { return postManagerAction("/api/team-roles", {zone, revision, text}, {doneNotice:t("roles.saved","업무 분장을 저장했습니다.")}); }
  function saveJudge(judgeZone, delegate, model, issueFeaturesCsv, del) {
    const cleanZone = String(judgeZone || "secure").trim() || "secure";
    const cleanDel = String(delegate || "").trim();
    const cleanModel = String(model || "").trim();
    const features = String(issueFeaturesCsv || "").split(",").map(s => s.trim()).filter(Boolean);
    return postManagerAction("/api/judges", {
      zone: cleanZone,
      ...(del ? {delete: true} : {
        delegate: cleanDel,
        model: cleanModel,
        ...(features.length ? {issue_features: features} : {})
      })
    }, {
      doneNotice: del
        ? t("shell.done.judge_deleted", "판정 에이전트 설정을 제거했습니다 ({zone}).", {zone: cleanZone})
        : t("shell.done.judge_saved", "판정 에이전트를 저장했습니다 ({zone} / {model}).", {zone: cleanZone, model: cleanModel || cleanDel})
    });
  }
  async function loadPeers(onDone) {
    try {
      // The settings panel sorts chips synchronously when it receives the peers.
      const [res] = await Promise.all([
        request("/api/peers", {method: "GET"}),
        CompanionOrderStore.load(zone, workspaceID).catch(() => {})
      ]);
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      if (typeof onDone === "function") onDone(JSON.stringify({enabled: false, error: err?.message || String(err)}));
    }
  }
  async function createPeerInvite(bodyJson, onDone) {
    try {
      const res = await request("/api/peers/invite", {method: "POST", headers: {"Content-Type": "application/json"}, body: bodyJson || "{}"});
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      fail(err);
      if (typeof onDone === "function") onDone(JSON.stringify({error: err?.message || String(err)}));
    }
  }
  async function registerPeerInvite(bodyJson, onDone) {
    try {
      const res = await request("/api/peers/register", {method: "POST", headers: {"Content-Type": "application/json"}, body: bodyJson || "{}"});
      await refresh();
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      fail(err);
      if (typeof onDone === "function") onDone(JSON.stringify({error: err?.message || String(err)}));
    }
  }
  async function updatePeerPublish(peerId, bodyJson, onDone) {
    try {
      const res = await request("/api/peers/" + encodeURIComponent(String(peerId || "")) + "/publish", {method: "PUT", headers: {"Content-Type": "application/json"}, body: bodyJson || "{}"});
      await refresh();
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      fail(err);
      if (typeof onDone === "function") onDone(JSON.stringify({error: err?.message || String(err)}));
    }
  }
  async function deletePeer(peerId, onDone) {
    const pid = String(peerId || "").trim();
    if (!pid || submitting || pending) return;
    pending = {kind: "delete_peer", peerId: pid, onDone};
    $("confirm-body").textContent = t("shell.confirm.delete_peer", "등록된 피어 노드를 삭제합니다: {id}", {id: pid});
    openConfirm("shell.confirm.delete_peer_title", "피어 노드 삭제", "shell.apply.delete_peer", "피어 삭제", {
      tone: "danger",
      requireGuard: true,
      guardLabel: t("shell.confirm.guard_delete_peer", "피어 노드({id}) 연결을 해제하고 삭제함을 확인합니다.", {id: pid})
    });
  }
  async function loadClusterUpgrade(onDone) {
    try {
      const res = await request("/api/peers/upgrade", {method: "GET"});
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      if (typeof onDone === "function") onDone(JSON.stringify({error: err?.message || String(err)}));
    }
  }
  async function updateClusterUpgradeConfig(bodyJson, onDone) {
    try {
      const res = await request("/api/peers/upgrade/config", {method: "PUT", headers: {"Content-Type": "application/json"}, body: bodyJson || "{}"});
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      fail(err);
      if (typeof onDone === "function") onDone(JSON.stringify({error: err?.message || String(err)}));
    }
  }
  async function checkClusterUpgradeFeed(bodyJson, onDone) {
    try {
      const res = await request("/api/peers/upgrade/check", {method: "POST", headers: {"Content-Type": "application/json"}, body: bodyJson || "{}"});
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      fail(err);
      if (typeof onDone === "function") onDone(JSON.stringify({error: err?.message || String(err)}));
    }
  }
  async function triggerClusterUpgrade(bodyJson, onDone) {
    try {
      const res = await request("/api/peers/upgrade/trigger", {method: "POST", headers: {"Content-Type": "application/json"}, body: bodyJson || "{}"});
      await refresh();
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      fail(err);
      if (typeof onDone === "function") onDone(JSON.stringify({error: err?.message || String(err)}));
    }
  }
  async function actClusterUpgrade(upgradeId, action, onDone) {
    try {
      const rawAction = String(action || "").trim();
      const cleanAction = rawAction === "cancel" ? "cancel" : (rawAction === "apply-local" ? "apply-local" : "approve");
      const res = await request("/api/peers/upgrade/" + encodeURIComponent(String(upgradeId || "")) + "/" + cleanAction, {method: "POST", headers: {"Content-Type": "application/json"}, body: "{}"});
      await refresh();
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      fail(err);
      if (typeof onDone === "function") onDone(JSON.stringify({error: err?.message || String(err)}));
    }
  }
  async function loadOrgImpact(provisionId, windowDays, onDone) {
    const cleanZone = String(zone || "secure").trim() || "secure";
    const params = new URLSearchParams();
    params.set("zone", cleanZone);
    if (workspaceID) params.set("workspace_id", String(workspaceID));
    if (provisionId) params.set("provision_id", String(provisionId).trim());
    if (windowDays && Number(windowDays) > 0) params.set("window_days", String(Math.round(Number(windowDays))));
    const current = epoch;
    try {
      const res = await request("/api/telemetry/org-impact?" + params.toString(), {method: "GET"});
      if (current === epoch && typeof onDone === "function") {
        onDone(JSON.stringify(res || {}));
      }
    } catch (err) {
      if (current === epoch && typeof onDone === "function") {
        onDone("{}");
      }
    }
  }
  async function diagnoseRoleGaps(judgeZone, onDone) {
    if (!manager) {
      if (typeof onDone === "function") onDone("{}");
      return;
    }
    const cleanZone = String(judgeZone || zone || "secure").trim() || "secure";
    const current = epoch;
    showToast(t("shell.ops.diagnosing_roles", "판정 에이전트가 팀 빈 역할을 진단하는 중…"), {level: "info"});
    try {
      const res = await request("/api/judges/diagnose-roles", {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: JSON.stringify({zone: cleanZone})
      });
      if (current === epoch) {
        showToast(
          res?.verdict === "balanced"
            ? t("shell.done.diagnose_roles_balanced", "팀 역할 구성이 균형 잡혀 있습니다.")
            : t("shell.done.diagnose_roles_gaps", "팀 빈 역할 진단이 완료되었습니다."),
          {level: "success", timeout: 4500}
        );
        if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
      }
    } catch (err) {
      if (current === epoch) {
        fail(err);
        if (typeof onDone === "function") onDone("{}");
      }
    }
  }
  async function diagnoseOrgOptimization(bodyJson, onDone) {
    const current = epoch;
    try {
      const res = await request("/api/org-optimization/diagnose", {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: String(bodyJson || "{}")
      });
      if (current === epoch && typeof onDone === "function") {
        onDone(JSON.stringify(res || {}));
      }
    } catch (err) {
      if (current === epoch) {
        fail(err);
        if (typeof onDone === "function") onDone("{}");
      }
    }
  }
  async function submitOrgProposal(bodyJson, onDone) {
    const current = epoch;
    try {
      const res = await request("/api/org-optimization/proposals", {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: String(bodyJson || "{}")
      });
      if (current === epoch) {
        showToast(res?.title || res?.proposal_id || "OK", {level: "success", timeout: 4000});
        if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
      }
    } catch (err) {
      if (current === epoch) {
        fail(err);
        if (typeof onDone === "function") onDone("{}");
      }
    }
  }
  async function decideOrgProposal(proposalId, bodyJson, onDone) {
    const pid = encodeURIComponent(String(proposalId || "").trim());
    if (!pid) return;
    const current = epoch;
    try {
      const res = await request(`/api/org-optimization/proposals/${pid}/decide`, {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: String(bodyJson || "{}")
      });
      if (current === epoch) {
        if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
        refresh(true);
      }
    } catch (err) {
      if (current === epoch) {
        fail(err);
        if (typeof onDone === "function") onDone("{}");
      }
    }
  }
  async function provisionOrgProposal(proposalId, bodyJson, onDone) {
    const pid = encodeURIComponent(String(proposalId || "").trim());
    if (!pid) return;
    const current = epoch;
    try {
      const res = await request(`/api/org-optimization/proposals/${pid}/provision`, {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: String(bodyJson || "{}")
      });
      if (current === epoch) {
        if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
        refresh(true);
      }
    } catch (err) {
      if (current === epoch) {
        fail(err);
        if (typeof onDone === "function") onDone("{}");
      }
    }
  }

  // CASE-NERV-1276: Register Releases & Peers as an independent Feature Plugin module
  // receiving explicit Shell Plugin Context ports for snapshot & deactivation lifecycle.
  if (typeof NervExtensionRegistry !== "undefined") {
    NervExtensionRegistry.attachFeatureModule("releases", {
      onSnapshot({ body, draw, detail, zone: activeZone, ctx }) {
        if (ctx?.state?.setMountedReleases) {
          ctx.state.setMountedReleases({ body, draw, detail, zone: activeZone });
        } else {
          mountedReleases = { body, draw, detail, zone: activeZone };
        }
        const host = typeof $ === "function" ? $("nerv-view") : null;
        if (host && detail && detail !== "stages" && detail !== "new" && !detail.includes("/")) {
          let slot = host.querySelector(".rel-dep-slot");
          if (!slot) {
            slot = document.createElement("div");
            slot.className = "rel-dep-slot";
            host.appendChild(slot);
          }
          mountReleaseDependencies(slot, detail);
        }
      },
      onDeactivate(ctx) {
        if (ctx?.state?.setMountedReleases) ctx.state.setMountedReleases(undefined);
        else mountedReleases = undefined;
      }
    });
  }
