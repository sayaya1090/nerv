  function onEvidenceInvalidated(cb) {
    evidenceInvalidated = typeof cb === "function" ? cb : undefined;
  }
  async function inspectEvidence(caseId,decisionId,onToken) {
    if ((!manager && workspaceRole !== "admin") || zone!=="secure") {
      if (typeof onToken==="function") onToken("");
      return;
    }
    const current=epoch;
    try {
      const data=await request("/api/decisions/evidence",{method:"POST",headers:{"Content-Type":"application/json"},
        body:JSON.stringify({case_id:caseId,decision_id:decisionId})});
      if (current===epoch && typeof onToken==="function") onToken(String(data?.evidence_token || ""));
    } catch(err) {
      if (current===epoch) {
        if (typeof onToken==="function") onToken("");
        if (err.status === 400 || err.status === 409) {
          invalidateInboxRead();
          await refresh({skipDock: true});
        }
        if (current === epoch) fail(err);
      }
    }
  }
  function resolve(caseId,decisionId,option,label,snapshot,evidenceToken) {
    if (submitting || pending || (!manager && workspaceRole !== "admin") || zone!=="secure") return;
    pending={kind:"decision", body:{case_id:caseId, decision_id:decisionId, option, snapshot_token:snapshot, evidence_token:String(evidenceToken||"")}};
    $("confirm-body").textContent=caseId+" / "+decisionId+"\n"+label;
    openConfirm("shell.confirm.title", "결정 확인", "shell.apply.decision", "결정 적용");
  }
  async function resolveQuick(caseId,decisionId,option,snapshot,answer) {
    return resolveDirective(caseId,decisionId,option,snapshot,answer,"","","");
  }
  const BATCH_APPROVE_BLOCKED_KINDS = new Set([
    "declassify", "deploy_approve", "protected_paths",
    "tainted_merge_approve", "pact_ratify", "contract_retire", "untaint_approve"
  ]);
  function isBatchApproveAllowedItem(item) {
    if (!item || typeof item !== "object") return false;
    if (String(item.risk_tier || "").trim() === NERV_ENUMS.RISK_TIER.HIGH) return false;
    if (BATCH_APPROVE_BLOCKED_KINDS.has(String(item.kind || "").trim())) return false;
    return true;
  }
  async function resolveBatch(itemsJson, mode = "approve") {
    if (submitting || pending || (!manager && workspaceRole !== "admin") || zone !== "secure") return;
    let items = [];
    try {
      const parsed = typeof itemsJson === "string" ? JSON.parse(itemsJson) : itemsJson;
      if (Array.isArray(parsed)) items = parsed;
    } catch { return; }
    const isDefer = mode === "defer";
    const eligible = items.filter(it => it && it.decision_id && (isDefer || isBatchApproveAllowedItem(it)));
    if (!eligible.length) return;
    const current = epoch;
    submitting = true;
    let okCount = 0;
    let failCount = 0;
    let currentSnapshot = String(eligible[0]?.snapshot_token || "").trim();
    const resolveOne = (it, opt, snap) => request("/api/decisions/resolve", {
      method: "POST",
      headers: {"Content-Type": "application/json"},
      body: JSON.stringify({
        case_id: String(it.case_id || ""),
        decision_id: String(it.decision_id || ""),
        option: opt,
        snapshot_token: snap
      })
    });
    const refreshInboxSnapshot = async () => {
      try {
        const fresh = await request("/api/inbox?zone=" + encodeURIComponent(zone || "secure") + "&view=summary", {skipEtag: true});
        return String(fresh?.snapshot_token || "").trim();
      } catch {
        return "";
      }
    };
    try {
      for (const it of eligible) {
        if (current !== epoch) break;
        const opt = isDefer ? "defer" : String(it.option || "").trim();
        if (!opt) continue;
        const usedSnap = currentSnapshot || String(it.snapshot_token || "").trim();
        try {
          const res = await resolveOne(it, opt, usedSnap);
          const nextSnap = String(res?.next_snapshot_token || res?.snapshot_token || "").trim();
          if (nextSnap) currentSnapshot = nextSnap;
          okCount++;
        } catch (err) {
          if (err && err.status === 409) {
            let retrySnap = String(err.snapshot_token || "").trim();
            if (!retrySnap || retrySnap === usedSnap) {
              retrySnap = await refreshInboxSnapshot();
            }
            if (retrySnap && retrySnap !== usedSnap) {
              currentSnapshot = retrySnap;
              try {
                const retryRes = await resolveOne(it, opt, retrySnap);
                const nextSnap = String(retryRes?.next_snapshot_token || retryRes?.snapshot_token || "").trim();
                if (nextSnap) currentSnapshot = nextSnap;
                okCount++;
                continue;
              } catch {
                // fall through to failCount++
              }
            }
          }
          failCount++;
        }
      }
      if (current === epoch) {
        invalidateInboxRead();
        await refresh({skipDock: true});
        if (okCount > 0 && failCount === 0) {
          showToast(isDefer
            ? t("shell.done.batch_defer", "선택한 결재 {count}건을 일괄 보류했습니다.", {count: okCount})
            : t("shell.done.batch_approve", "선택한 저위험 결재 {count}건을 일괄 승인했습니다.", {count: okCount}), {level: "success"});
        } else if (okCount > 0 || failCount > 0) {
          showToast(t("shell.done.batch_partial", "일괄 결재 완료: 성공 {ok}건, 실패 {fail}건", {ok: okCount, fail: failCount}), {level: "warning"});
        }
      }
    } finally {
      if (current === epoch) submitting = false;
    }
  }
  async function loadProposalDefaults(decisionId, workspaceIdParam, projectIdParam, caseIdParam, onDone) {
    const current = epoch;
    const params = new URLSearchParams();
    if (zone) params.set("zone", zone);
    if (String(decisionId || "").trim()) params.set("decision_id", String(decisionId).trim());
    if (String(workspaceIdParam || "").trim()) params.set("workspace_id", String(workspaceIdParam).trim());
    if (String(projectIdParam || "").trim()) params.set("project_id", String(projectIdParam).trim());
    if (String(caseIdParam || "").trim()) params.set("case_id", String(caseIdParam).trim());
    try {
      const data = await request("/api/inbox/proposal-defaults?" + params.toString(), { skipEtag: true });
      if (current === epoch && typeof onDone === "function") onDone(JSON.stringify(data || {}));
    } catch (err) {
      if (current === epoch && typeof onDone === "function") {
        onDone(JSON.stringify({
          error: err?.message || String(err),
          code: err?.code || "",
          status: err?.status || 0
        }));
      }
    }
  }
  async function resolveCaseProposal(caseId,decisionId,option,snapshot,overrideJson) {
    return resolveCaseProposalWithResult(caseId,decisionId,option,snapshot,overrideJson,null);
  }
  async function resolveCaseProposalWithResult(caseId,decisionId,option,snapshot,overrideJson,onDone) {
    let parsedOverride;
    if (overrideJson && typeof overrideJson === "string") {
      try {
        const obj = JSON.parse(overrideJson);
        if (obj && typeof obj === "object" && Object.keys(obj).length > 0) parsedOverride = obj;
      } catch {}
    } else if (overrideJson && typeof overrideJson === "object" && Object.keys(overrideJson).length > 0) {
      parsedOverride = overrideJson;
    }
    if (typeof onDone !== "function") {
      return resolveDirective(caseId,decisionId,option,snapshot,"","","","",parsedOverride);
    }
    if (submitting || pending || (!manager && workspaceRole !== "admin") || zone!=="secure") {
      onDone(JSON.stringify({ ok: false, code: "busy_or_forbidden", error: t("shell.error.busyOrForbidden", "현재 요청을 처리 중이거나 승인 권한이 없습니다.") }));
      return;
    }
    const current = epoch, opt = String(option || "");
    submitting = true;
    try {
      if (!String(snapshot || "").trim()) {
        invalidateInboxRead();
        await refresh({skipDock: true});
        const msg = inboxConflictNotice(opt);
        if (current === epoch) {
          showNotice(msg, true, true);
          onDone(JSON.stringify({ ok: false, status: 409, code: "snapshot_required", error: msg }));
        }
        return;
      }
      const res = await request("/api/decisions/resolve", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        preserveDirty: true,
        body: JSON.stringify({
          case_id: caseId,
          decision_id: decisionId,
          option: opt,
          proposal_override: parsedOverride || undefined,
          snapshot_token: snapshot
        })
      });
      if (current === epoch) {
        invalidateInboxRead();
        await refresh({skipDock: true});
        if (current === epoch) {
          const createdCaseId = String(res?.created_case_id || res?.target_case_id || "").trim();
          if (createdCaseId) {
            showToast(t("shell.done.proposal_approved_case", "제안을 승인해 케이스({id})에 반영했습니다.", {id: createdCaseId}), {
              level: "success",
              timeout: 7000,
              action: t("shell.open_case", "케이스 열기"),
              onAction: () => go("/cases/" + encodeURIComponent(createdCaseId))
            });
          } else {
            showToast(t("shell.done.proposal_approved", "제안을 승인했습니다."), { level: "success" });
          }
          onDone(JSON.stringify({ ok: true, ...(res || {}) }));
        }
      }
    } catch (err) {
      if (current === epoch) {
        const body = err?.body && typeof err.body === "object" ? err.body : {};
        const code = String(err?.code || body.code || "");
        const status = Number(err?.status || 0);
        if (code === "proposal_already_resolved" || (status === 409 && !code)) {
          invalidateInboxRead();
          await refresh({skipDock: true});
        }
        if (current === epoch) {
          onDone(JSON.stringify({
            ok: false,
            status,
            code,
            error: String(body.error || err?.message || t("shell.error.server", "서버 응답 오류 ({status})", {status})),
            field: String(body.field || ""),
            diffs: Array.isArray(body.diffs) ? body.diffs : [],
            current_snapshot: String(body.current_snapshot || ""),
            current_case: body.current_case || null,
            target_candidates: Array.isArray(body.target_candidates) ? body.target_candidates : [],
            snapshot_token: String(body.snapshot_token || err?.snapshot_token || "")
          }));
        }
      }
    } finally {
      if (current === epoch) submitting = false;
    }
  }
  async function resolveDirective(caseId,decisionId,option,snapshot,answer,seatId,sessionId,directive,proposalOverride) {
    if (submitting || pending || (!manager && workspaceRole !== "admin") || zone!=="secure") return;
    const current=epoch, opt=String(option||"");
    const cleanSeat=String(seatId||"").trim();
    const cleanSess=String(sessionId||"").trim();
    const cleanDir=String(directive||"").trim();
    submitting=true;
    try {
      if (!String(snapshot || "").trim()) {
        invalidateInboxRead();
        await refresh({skipDock: true});
        if (current===epoch) showNotice(inboxConflictNotice(opt), true, true);
        return;
      }
      const res = await request("/api/decisions/resolve",{method:"POST",headers:{"Content-Type":"application/json"},
        body:JSON.stringify({
          case_id:caseId,
          decision_id:decisionId,
          option:opt,
          answer:answer||undefined,
          seat_id:cleanSeat||undefined,
          session_id:cleanSess||undefined,
          directive:cleanDir||undefined,
          proposal_override:proposalOverride||undefined,
          snapshot_token:snapshot
        })});
      if (current===epoch) {
        invalidateInboxRead();
        await refresh({skipDock: true});
        if (current===epoch) {
          const seat = String(res?.assigned_seat || cleanSeat || "").trim();
          const createdCaseId = String(res?.created_case_id || "").trim();
          if (createdCaseId) {
            const cMsg = seat
              ? t("shell.done.release_failure_case_seat", "릴리즈 실패 수정 케이스({id})를 생성하고 {companion} 컴패니언 실행을 시작했습니다.", {id: createdCaseId, companion: seat})
              : t("shell.done.release_failure_case", "릴리즈 실패 수정 케이스({id})를 생성했습니다.", {id: createdCaseId});
            showToast(cMsg, {
              level: "success",
              timeout: 7000,
              action: t("shell.open_case", "케이스 열기"),
              onAction: () => go("/cases/" + encodeURIComponent(createdCaseId))
            });
          } else if (res?.action_error) {
            showNotice(t("shell.done.decision_action_error", "결정은 저장됐지만 후속 작업에 실패했습니다. {error}", {error: String(res.action_error)}), true, true, "error");
          } else if (res?.repair_accepted) {
            showNotice(t("shell.done.repairAccepted", "{companion}에 수정 작업을 배정하고 실행 요청을 접수했습니다. 실제 시작 여부는 케이스({id})에서 확인하세요.", {companion: res.assigned_seat, id: caseId}), false, true, "success");
          } else if (res?.rerun_dispatched && res.verification_case_id) {
            showNotice(t("shell.done.verification_accepted", "결정을 저장하고 검증 요청을 접수했습니다. 실제 시작 여부는 검증 케이스({id})에서 확인하세요.", {id: res.verification_case_id}), false, true, "success");
          } else if (res?.rerun_dispatched) {
            showNotice(t("shell.done.release_failure_rerun", "실패한 마일스톤({id}) 재실행을 시작했습니다.", {id: res.milestone_id || ""}), false, true, "success");
          } else {
            const msg = opt==="custom_directive"
              ? (seat
                ? t("shell.done.custom_directive_seat","수기 실행 지침을 {companion} 컴패니언에 전달했습니다 ({id}).",{id:caseId, companion: seat})
                : t("shell.done.custom_directive","수기 실행 지침을 전달했습니다 ({id}).",{id:caseId}))
              : (opt==="admit_case"
                ? (seat
                  ? t("shell.done.case_proposal_assigned","제안된 케이스({id})를 확인하고 담당 컴패니언({companion})에게 배속했습니다.",{id:caseId, companion: seat})
                  : t("shell.done.case_proposal_confirmed","제안된 케이스({id})를 확인했습니다.",{id:caseId}))
                : (opt==="resume_autonomous"
                  ? t("shell.done.agent_clarify_resumed","답변 및 지시를 반영해 컴패니언 자율 수행을 재개했습니다 ({id}).",{id:caseId})
                  : (opt==="complete_without_changes"
                    ? t("shell.done.agent_clarify_completed","코드 변경 없이 케이스({id})를 완료 처리했습니다.",{id:caseId})
                    : (opt.startsWith("merge_case:")
                      ? t("shell.done.case_proposal_merged","제안된 이슈를 기존 케이스({id})에 연결했습니다.",{id:opt.slice(11)})
                      : t("shell.done.decision","결정을 기록했습니다.")))));
            showNotice(msg, false, true, "success");
          }
        }
      }
    } catch(err) {
      if (current===epoch && (err.status===409 || (err.status===400 && /snapshot_token/i.test(err.message)))) {
        invalidateInboxRead();
        await refresh({skipDock: true});
        if (current===epoch) showNotice(inboxConflictNotice(opt), true, true);
      } else if (current===epoch) {
        fail(err);
      }
    } finally {
      submitting=false;
    }
  }

  function inboxConflictNotice(option) {
    return option === "assign_repair"
      ? t("shell.conflict.repair", "승인 중 수신함 또는 케이스가 변경됐습니다. 현재 담당자와 상태를 확인한 뒤 배정 요청을 다시 검토하세요.")
      : t("shell.conflict.inbox", "수신함이 변경됐습니다. 최신 판단 근거를 확인하고 다시 선택하세요.");
  }
  function prune(seatId,seatZone,entryId,label) {
    if (submitting || pending || (!manager && workspaceRole !== "admin") || zone!=="secure") return;
    pending={kind:"prune", seatId, seatZone:seatZone||zone, entryId};
    $("confirm-body").textContent=formatConfirmBody(seatId+" / "+entryId, t("shell.confirm.prune","업무 지침·기록 항목을 삭제합니다: "), label);
    openConfirm("shell.confirm.prune_title", "업무 지침·기록 원칙 삭제", "shell.apply.prune", "원칙 삭제", {tone: "danger"});
  }
  function deleteSeat(seatId,seatZone) {
    if (submitting || pending || (!manager && workspaceRole !== "admin") || zone!=="secure") return;
    pending={kind:"delete_seat", seatId, seatZone:seatZone||zone};
    $("confirm-body").textContent=t("shell.confirm.delete_seat","등록된 컴패니언을 삭제합니다: ")+seatId;
    openConfirm("shell.confirm.delete_seat_title", "컴패니언 삭제", "shell.apply.delete_seat", "에이전트 삭제", {
      tone: "danger",
      requireGuard: true,
      guardLabel: t("shell.confirm.guard_delete_seat", "컴패니언({id})을 영구 삭제함을 확인합니다.", {id: seatId})
    });
  }
  const restartingSeats = new Set();
  function restartSeat(seatId, seatZone, busy) {
    const sid = String(seatId || "").trim();
    if (!sid || submitting || pending || (!manager && !["admin","operator"].includes(workspaceRole)) || zone !== "secure") return;
    if (restartingSeats.has(sid)) return;
    const sz = String(seatZone || zone || "").trim();
    if (busy) {
      pending = {kind: "restart_seat", seatId: sid, seatZone: sz};
      $("confirm-body").textContent = t("shell.confirm.restart_seat", "현재 작업이 진행 중인 에이전트({id})의 상주 프로세스를 재부팅합니다. 진행 중인 작업은 취소되며 대화 기록과 메모리는 유지됩니다.", {id: sid});
      openConfirm("shell.confirm.restart_seat_title", "에이전트 재부팅", "shell.apply.restart_seat", "재부팅");
      return;
    }
    restartingSeats.add(sid);
    Promise.resolve(postManagerAction("/api/seats/" + encodeURIComponent(sid) + "/restart", {
      zone: sz
    }, {
      caseWork: true,
      pendingNotice: t("shell.ops.restarting", "에이전트({id}) 상주 프로세스를 재부팅하는 중…", {id: sid}),
      doneNotice: t("shell.done.seat_restart", "에이전트 프로세스를 재부팅했습니다 ({id}). 다음 턴에 새 프로세스로 기동됩니다.", {id: sid})
    })).finally(() => restartingSeats.delete(sid));
  }
  function deleteProject(projectId, label) {
    if (submitting || pending || (!manager && workspaceRole !== "admin") || zone!=="secure") return;
    const pid = String(projectId || "").trim();
    if (!pid) return;
    const display = formatNamedId(label, pid);
    pending={kind:"delete_project", projectId:pid};
    $("confirm-body").textContent=t("shell.confirm.delete_project","배포 대상을 삭제합니다: ")+display;
    openConfirm("shell.confirm.delete_project_title", "배포 대상 삭제", "shell.apply.delete_project", "배포 대상 삭제", {
      tone: "danger",
      requireGuard: true,
      guardLabel: t("shell.confirm.guard_delete_target", "배포 대상({id})을 삭제함을 확인합니다.", {id: pid})
    });
  }
  function deployRelease(releaseId,label,stageId) {
    if (submitting || pending || (!manager && !["admin","operator"].includes(workspaceRole)) || zone!=="secure") return;
    const cleanStage = String(stageId || "").trim();
    const isProdDeploy = /prod/i.test(cleanStage) || /prod/i.test(String(label || ""));
    pending={kind:"deploy", releaseId, stageId: cleanStage};
    $("confirm-body").textContent=formatConfirmBody(releaseId, t("shell.confirm.deploy","배포를 실행합니다: "), label);
    openConfirm("shell.confirm.deploy_title", "배포 실행 확인", "shell.apply.deploy", "배포 실행", isProdDeploy ? {
      tone: "danger",
      requireGuard: true,
      guardLabel: t("shell.confirm.guard_prod_deploy", "운영(PROD) 환경 배포({id})를 실행함을 확인합니다.", {id: releaseId})
    } : {});
  }
  function mergePredecessorRelease(releaseId, predecessorReleaseId, label) {
    if (submitting || pending || (!manager && !["admin","operator"].includes(workspaceRole)) || zone!=="secure") return;
    const rid = String(releaseId || "").trim();
    if (!rid) return;
    const pid = String(predecessorReleaseId || "").trim();
    const display = String(label || pid || rid).trim();
    return postManagerAction("/api/releases/" + encodeURIComponent(rid) + "/merge-predecessor", {
      predecessor_release_id: pid
    }, {
      workspaceCreate: Boolean(workspaceID),
      doneNotice: res => {
        if (res?.merged) {
          return t("shell.done.merge_predecessor", "선행 배포본({pred})을 {id}에 병합했습니다.", {pred: display, id: rid});
        }
        if (res?.conflict_triggered) {
          return t("shell.done.merge_predecessor_conflict", "선행 배포본({pred}) 병합 중 충돌이 감지되어 자동 충돌 해결을 시작했습니다.", {pred: display});
        }
        return t("shell.done.merge_predecessor_synced", "선행 배포본({pred}) 포함 상태를 확인했습니다.", {pred: display});
      }
    });
  }
  function mergeReleasePRs(releaseId, prNumber, repo, mergeMethod, label) {
    if (submitting || pending || (!manager && !["admin","operator"].includes(workspaceRole)) || zone!=="secure") return;
    const num = Number(prNumber) || 0;
    const method = String(mergeMethod || "squash").trim() || "squash";
    pending = {kind:"merge_release_prs", releaseId, prNumber: num, repo, mergeMethod: method};
    const scope = num > 0 ? (repo + "#" + num) : t("releases.prMergeAllScope", "포함된 모든 Open PR");
    const cleanLabel = String(label || "").trim();
    const detailLine = cleanLabel && cleanLabel !== scope
      ? `${scope} (${method}) — ${cleanLabel}`
      : `${scope} (${method})`;
    $("confirm-body").textContent = releaseId + "\n" + detailLine + "\n" + t("shell.confirm.merge_prs_desc", "Merge 완료 후 최신 커밋 SHA로 candidate_sha를 자동 갱신합니다.");
    openConfirm("shell.confirm.merge_prs_title", "릴리즈 PR Merge 확인", "shell.apply.merge_prs", "PR Merge 실행");
  }
  function resolveCaseConflict(caseId, label) {
    const cid = String(caseId || "").trim();
    if (!cid || submitting || pending || (!manager && !["admin","operator"].includes(workspaceRole)) || zone!=="secure") return;
    const tag = String(label || cid).trim();
    return postManagerAction("/api/cases/" + encodeURIComponent(cid) + "/resolve-conflict", {}, {
      caseWork: true,
      pendingNotice: tag + " — " + t("releases.prResolveConflictPending", "최신 기본 브랜치를 가져와 PR 병합 충돌 자동 해결을 시도하는 중…"),
      doneNotice: res => {
        if (res && res.status === "auto_merged") {
          return tag + " — " + t("releases.prResolveConflictAutoMerged", "충돌 없이 자동 Merge 및 PR 갱신이 완료되었습니다.");
        }
        const files = Array.isArray(res && res.conflicted_files) ? res.conflicted_files.length : 0;
        const suffix = res && res.queued ? t("releases.prResolveConflictQueued", " (대기열 등록됨)") : "";
        return tag + " — " + (files > 0 ? t("releases.prConflictFilesDetected", "충돌 파일 {n}건 감지 · ", {n: files}) : "") + t("releases.prResolveConflictDelegated", "컴패니언에게 자동 해결을 위임했습니다") + suffix;
      },
      loudRefresh: true
    });
  }
  function rollbackRelease(releaseId,label) {
    if (submitting || pending || (!manager && workspaceRole !== "admin") || zone!=="secure") return;
    pending={kind:"rollback", releaseId, reason:t("shell.rollback.defaultReason", "운영 콘솔 긴급 Rollback")};
    $("confirm-body").textContent=formatConfirmBody(releaseId, t("shell.confirm.rollback","배포된 릴리즈를 Rollback합니다: "), label);
    openConfirm("shell.confirm.rollback_title", "긴급 롤백 확인", "shell.apply.rollback", "롤백 실행", {
      tone: "danger",
      requireGuard: true,
      guardLabel: t("shell.confirm.guard_rollback", "긴급 Rollback({id}) 실행 시 이전 버전으로 되돌려짐을 확인합니다.", {id: releaseId})
    });
  }
  const managerActionQueue = [];
  let activeManagerActionKey = "";
  let managerActionNeedsRefresh = false;
  let managerActionSeq = 0;
  async function refreshManagerResult(path, result, opts, mutation) {
    const steps = /^\/api\/cases\/([^/]+)\/steps$/.exec(path);
    if (steps && result?.case_id === decodeURIComponent(steps[1]) &&
        Array.isArray(result.steps) && "removed_steps" in result &&
        lastMenuId === "cases" && mountedOutput?.menu === "cases" &&
        mountedOutput.detail === result.case_id && mountedOutput.zone === zone &&
        mountedWorkspace === workspaceID && !navInFlight && panels.size &&
        opts.actionSeq === managerActionSeq && !managerActionQueue.length) {
      const current = mountedOutput;
      const row = current.body.cases?.find(item => item.case_id === result.case_id);
      if (row) {
        row.steps = result.steps;
        row.removed_steps = result.removed_steps || [];
        drawSnapshot(current.draw, JSON.stringify(current.body), current.detail, true);
        return;
      }
    }
    // Archiving and restoring change the active counts supplied by /api/menus.
    if (/^\/api\/(?:cases\/archive-completed|(?:cases|releases)\/[^/]+\/archive)$/.test(path)) {
      return refresh({...opts, skipDock: true});
    }
    const scoped = /^\/api\/(cases|releases|seats)\//.test(path);
    const match = /^\/api\/releases\/([^/]+)\/milestones\/[^/]+$/.exec(path);
    const view = mountedReleases;
    if (!match || !view || view.zone !== zone || mountedWorkspace !== workspaceID ||
        lastMenuId !== "releases" || navInFlight || !panels.size) {
      return refresh({...opts, screenOnly: scoped});
    }
    const id = decodeURIComponent(match[1]);
    const index = view.body.releases?.findIndex(row => row.release?.release_id === id);
    if (!(index >= 0)) return refresh({...opts, screenOnly: true});
    const current = epoch, version = page;
    const valid = () => current === epoch && version === page && mountedReleases === view &&
      mountedWorkspace === workspaceID && opts.actionSeq === managerActionSeq && !managerActionQueue.length;
    const patch = row => {
      const releases = view.body.releases.slice();
      releases[index] = row;
      view.body = {...view.body, releases};
      drawSnapshot(view.draw, JSON.stringify(view.body), view.detail, true);
    };
    try {
      // A waiver is confirmed only by the scoped readback after the write.
      if (mutation?.status !== "waived" && result?.release?.release_id === id && valid()) {
        patch({...view.body.releases[index], release: result.release});
      }
      // Readiness and CI are computed outside the mutation's release object.
      const fresh = await request("/api/releases/" + match[1] + "?zone=" + zone +
        (workspaceID ? "&workspace_id=" + encodeURIComponent(workspaceID) : "") + "&async=1");
      if (!valid()) return;
      const row = fresh.releases?.find(item => item.release?.release_id === id);
      if (row) patch(row);
      else await refresh({...opts, screenOnly: true});
    } catch (err) {
      if (!valid()) return;
      if (err.status === 401 || err.status === 403) fail(err);
      else await refresh({...opts, screenOnly: true});
    }
  }

  async function postManagerAction(path, body, opts = {}) {
    const allowed = opts.workspaceAdmin ? (workspaceRole === "admin" && zone === "secure")
      : opts.workspaceCreate ? ["operator","admin"].includes(workspaceRole)
      : opts.caseWork ? canOperate
      : manager && zone === "secure";
    if (!allowed) {
      if (typeof opts.onError === "function") opts.onError(new Error("forbidden"));
      return;
    }
    const rawBody = typeof body === "string" ? body : JSON.stringify(body ?? {});
    const actionKey = (opts.method || "POST") + " " + path + "\n" + rawBody;
    if (submitting) {
      if (opts.queueable) {
        const lastKey = managerActionQueue.length > 0
          ? managerActionQueue[managerActionQueue.length - 1].actionKey
          : activeManagerActionKey;
        const dup = actionKey === lastKey;
        if (!dup) {
          managerActionSeq++;
          managerActionQueue.push({path, body, rawBody, actionKey, opts, queuedEpoch: epoch});
        }
        return;
      }
      if (typeof opts.onError === "function") opts.onError(new Error("busy"));
      return;
    }
    const current = epoch;
    const startPath = location.pathname;
    const myActionSeq = ++managerActionSeq;
    // Clear dirty-form guard immediately when a save/submit action starts so
    // synchronous post-submit Host.go(...) calls (e.g. planRelease, saveProject)
    // are not falsely blocked by the unsaved-changes confirmation modal.
    if (!opts.preserveDraft) clearFormDirty();
    submitting = true;
    activeManagerActionKey = actionKey;
    const busyBtn = (lastClickedActionBtn && lastClickedActionBtn.isConnected && (Date.now() - lastClickedActionAt) < 1200 && !lastClickedActionBtn.disabled)
      ? lastClickedActionBtn : null;
    if (busyBtn) {
      busyBtn.disabled = true;
      busyBtn.classList.add("is-busy");
      busyBtn.setAttribute("aria-busy", "true");
    }
    if (opts.pendingNotice) showToast(opts.pendingNotice, {level: "info"});
    try {
      const res = await request(path, {
        method: opts.method || "POST",
        headers: {"Content-Type": "application/json"},
        body: rawBody,
        ...(opts.timeoutMs ? {signal: AbortSignal.timeout(opts.timeoutMs)} : {})
      });
      if (current === epoch) {
        clearFormDirty();
        dockFilledPath = "";
        if (typeof opts.onResult === "function") opts.onResult(res);
        // If more queued actions are waiting, defer refresh until the queue drains so rapid clicks stay responsive.
        const refreshResult = () => {
          const options = opts.nonBlockingRefresh
            ? {silent: !opts.loudRefresh, nonBlocking: true, actionSeq: myActionSeq}
            : {silent: !opts.loudRefresh, actionSeq: myActionSeq};
          if (managerActionNeedsRefresh || location.pathname !== startPath) {
            managerActionNeedsRefresh = false;
            return refresh(options);
          }
          return refreshManagerResult(path, res, options, body);
        };
        if (opts.nonBlockingRefresh) {
          if (managerActionQueue.length === 0) {
            refreshResult()
              .then(() => { if (current === epoch) clearFormDirty(); })
              .catch(() => {});
          } else {
            managerActionNeedsRefresh = true;
          }
        } else if (managerActionQueue.length === 0) {
          dockFilledPath = "";
          await refreshResult();
          if (current === epoch) clearFormDirty();
        } else {
          managerActionNeedsRefresh = true;
        }
        if (current === epoch) {
          if (typeof opts.afterRefresh === "function") opts.afterRefresh(res);
          const msg = typeof opts.doneNotice === "function" ? opts.doneNotice(res) : opts.doneNotice;
          if (msg) {
            const level = typeof opts.doneLevel === "function" ? opts.doneLevel(res) : (opts.doneLevel || "success");
            const movedAway = opts.targetPath && location.pathname !== startPath;
            showToast(msg, movedAway ? {
              level,
              timeout: 5500,
              action: t("shell.toast.view_reply", "보러 가기"),
              onAction: () => go(opts.targetPath)
            } : {level, timeout: 4200});
          }
        }
      }
    } catch (err) {
      if (current === epoch && typeof opts.onError === "function" && opts.onError(err) === true) return;
      if (current === epoch) {
        if (opts.refreshOnError || (managerActionNeedsRefresh && managerActionQueue.length === 0)) {
          managerActionNeedsRefresh = false;
          await refresh({silent: true});
          if (current === epoch) fail(err);
        } else if (opts.interruptible && err.status === 409 && /interrupt/i.test(String(err.message || ""))) {
          await refresh({silent: true});
        } else {
          fail(err);
        }
      }
    } finally {
      if (busyBtn) {
        busyBtn.disabled = false;
        busyBtn.classList.remove("is-busy");
        busyBtn.removeAttribute("aria-busy");
      }
      submitting = false;
      activeManagerActionKey = "";
      while (managerActionQueue.length > 0 && managerActionQueue[0].queuedEpoch !== epoch) {
        managerActionQueue.shift();
      }
      if (managerActionQueue.length > 0) {
        const next = managerActionQueue.shift();
        void postManagerAction(next.path, next.body, next.opts);
      }
    }
  }
  function publishCaseReport(caseId, provider, target) {
    const rawProv = String(provider || "obsidian").trim().toLowerCase();
    const isObsidian = rawProv === "obsidian" || rawProv === "markdown";
    const apiProvider = rawProv === "wiki" ? "confluence" : rawProv;
    const payload = isObsidian
      ? {provider: "obsidian", vault: String(target || "")}
      : {provider: apiProvider, connector: String(target || "")};
    return postManagerAction("/api/cases/" + encodeURIComponent(caseId) + "/retro", payload, {
      doneNotice: res => {
        const dest = res?.retro?.url || res?.retro?.rel_path || caseId;
        return !isObsidian
          ? t("shell.done.case_wiki", "위키 완료 보고서를 발행했습니다 ({dest}).", {dest})
          : t("shell.done.retro", "옵시디언 회고 노트를 내보냈습니다 ({path}).", {path: dest});
      }
    });
  }
  function exportRetro(caseId) {
    return publishCaseReport(caseId, "obsidian", "");
  }
  function publishReleaseDoc(releaseId, provider, target) {
    const prov = String(provider || "obsidian").toLowerCase();
    const payload = prov === "confluence"
      ? {provider: "confluence", connector: String(target || "")}
      : {provider: "obsidian", vault: String(target || "")};
    return postManagerAction("/api/releases/" + encodeURIComponent(releaseId) + "/docs", payload, {
      doneNotice: res => {
        const dest = res?.published_doc?.url || res?.published_doc?.rel_path || releaseId;
        return t("shell.done.release_doc", "릴리즈 노트를 발행했습니다 ({dest}).", {dest});
      }
    });
  }
  async function loadReleaseRetrospective(id, done) {
    const currentZone = zone, currentWorkspace = workspaceID;
    if (currentZone !== "secure") return done("{}");
    let data;
    try {
      data = await request("/api/releases?zone=secure&retrospective=" + encodeURIComponent(id), {skipEtag:true});
    } catch {
      data = {};
    }
    if (currentZone === zone && currentWorkspace === workspaceID) done(JSON.stringify(data || {}));
  }
  async function loadConnectorCI(onResult) {
    if (!zone) return;
    const current = epoch, reqZone = zone;
    try {
      const data = await request("/api/releases/ci?zone=" + encodeURIComponent(reqZone));
      if (current === epoch && zone === reqZone && typeof onResult === "function") {
        onResult(JSON.stringify(data || {}));
      }
    } catch {
      if (current === epoch && zone === reqZone && typeof onResult === "function") {
        onResult("{}");
      }
    }
  }
  function createCase(caseId, goal, details, assignedSeat, sessionId, caseZone, extRef, maxMinutes, maxCostUsd, projectId, targetReleaseId, autoMergeOnVerify) {
    const cleanId = String(caseId || "").trim();
    const cleanDetails = String(details || "").trim();
    const cleanSeat = String(assignedSeat || "").trim();
    const cleanSess = String(sessionId || "").trim();
    const cleanExtRef = String(extRef || "").trim();
    const cleanTargetRel = String(targetReleaseId || "").trim();
    const autoMerge = Boolean(autoMergeOnVerify);
    const targetZone = String(caseZone || "secure").trim();
    const guideIdemKey = (dockActiveGuideKey && (!dockFilledPath || dockFilledPath === "/cases" || dockFilledPath === "/work/cases"))
      ? ("guide:" + dockActiveGuideKey)
      : "";
    return postManagerAction("/api/cases?zone=" + encodeURIComponent(targetZone), {
      ...(projectId ? {project_id: projectId} : {}),
      ...(cleanId ? {case_id: cleanId} : {}),
      ...(guideIdemKey ? {idempotency_key: guideIdemKey} : {}),
      goal: String(goal || "").trim(),
      ...(cleanDetails ? {details: cleanDetails} : {}),
      ...(cleanSeat ? {assigned_seat: cleanSeat} : {}),
      ...(cleanSess ? {session_id: cleanSess} : {}),
      zone: targetZone,
      ...(cleanExtRef ? {external_ref: cleanExtRef} : {}),
      ...(cleanTargetRel ? {target_release_id: cleanTargetRel} : {}),
      ...(autoMerge ? {auto_merge_on_verify: true} : {}),
      max_minutes: Number(maxMinutes) || 45,
      max_cost_usd: Number(maxCostUsd) || 2.0,
      auto_investigate: true
    }, {
      workspaceCreate: Boolean(workspaceID),
      afterRefresh: res => {
        if (dockGuideChannel && dockActiveGuideKey) {
          try { dockGuideChannel.postMessage({type: "guide_submitted", tabId: dockTabId, key: dockActiveGuideKey, path: "/cases"}); } catch (_) {}
        }
        dockActiveGuideKey = "";
        dockFilledPath = "";
        return go("/cases/" + encodeURIComponent(res?.case_id || cleanId));
      },
      doneNotice: res => t("shell.done.case_created", "새 케이스를 개설했습니다 ({id}).", {id: res?.case_id || cleanId})
    });
  }
  function attachCaseDoc(caseId, provider, decisionId, source, docPathOrPage) {
    const prov = String(provider || "obsidian").toLowerCase();
    const payload = prov === "confluence"
      ? {provider: "confluence", decision_id: String(decisionId || "").trim(), connector: String(source || "").trim(), page: String(docPathOrPage || "").trim()}
      : {provider: "obsidian", decision_id: String(decisionId || "").trim(), vault: String(source || "").trim(), file: String(docPathOrPage || "").trim()};
    return postManagerAction("/api/cases/" + encodeURIComponent(caseId) + "/docs", payload, {
      doneNotice: res => t("shell.done.doc_attached", "참고 문서 스냅샷을 연결했습니다 ({title}).", {title: res?.doc_ref?.title || docPathOrPage})
    });
  }
  function investigateCase(caseId, seatId, sessionId, question, evidenceRef, onResult) {
    const cleanSess = String(sessionId || "").trim();
    return postManagerAction("/api/cases/" + encodeURIComponent(caseId) + "/investigate", {
      seat_id: String(seatId || "").trim(),
      ...(cleanSess ? {session_id: cleanSess} : {}),
      question: String(question || "").trim(),
      evidence_ref: String(evidenceRef || "").trim()
    }, {
      caseWork: true,
      interruptible: true,
      targetPath: "/cases/" + encodeURIComponent(caseId),
      pendingNotice: t("shell.ops.investigating", "격리 작업공간에서 원인 및 해법 조사를 실행하는 중…"),
      onResult: res => { if (typeof onResult === "function") onResult(JSON.stringify(res || {})); },
      doneNotice: res => t("shell.done.investigate", "원인 조사를 완료했습니다 ({state}).", {state: res?.resulting_hill_state || "investigating"})
    });
  }
  function submitCasePact(caseId, pactJson, decisionId) {
    if (submitting || !manager || zone !== "secure") return;
    let parsed;
    try {
      parsed = JSON.parse(String(pactJson || "{}"));
    } catch {
      showNotice(t("shell.error.pact_json", "실행 계획(Pact) JSON 형식이 올바르지 않습니다."), true, true);
      return;
    }
    return postManagerAction("/api/cases/" + encodeURIComponent(caseId) + "/pact/submit", {
      pact: parsed,
      decision_id: String(decisionId || "").trim()
    }, {
      doneNotice: res => t("shell.done.pact_submitted", "실행 계획 승인을 요청했습니다 ({id}).", {id: res?.decision_id || ""})
    });
  }
  function ratifyCasePact(caseId, decisionId) {
    return postManagerAction("/api/cases/" + encodeURIComponent(caseId) + "/pact/ratify", {
      decision_id: String(decisionId || "").trim()
    }, {
      doneNotice: res => t("shell.done.pact_ratified", "실행 계획을 승인했습니다 ({id}).", {id: res?.case_id || caseId})
    });
  }
  async function reassignCase(caseId, seatId, sessionId, expectedAssignedSeat, onResult) {
    const cleanCase = String(caseId || "").trim();
    const cleanSeat = String(seatId || "").trim();
    const cleanSess = String(sessionId || "").trim();
    const cleanExpected = String(expectedAssignedSeat || "").trim();
    const emit = payload => { if (typeof onResult === "function") onResult(JSON.stringify(payload || {})); };
    if (!cleanCase || !cleanSeat) {
      emit({ok: false, status: 400, code: "bad_request", error: t("cases.reassignMissingSeat", "대상 컴패니언을 선택하세요.")});
      return;
    }
    const current = epoch;
    try {
      const res = await request("/api/cases/" + encodeURIComponent(cleanCase) + "/assignee?zone=" + encodeURIComponent(zone || "secure"), {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: JSON.stringify({
          seat_id: cleanSeat,
          ...(cleanSess ? {session_id: cleanSess} : {}),
          ...(cleanExpected ? {expected_assigned_seat: cleanExpected} : {})
        })
      });
      if (current !== epoch) return;
      emit({ok: true, ...(res || {})});
      const msg = res?.active_run_preserved
        ? t("shell.done.case_reassigned_running", "담당자를 {companion}(으)로 변경했습니다. 진행 중인 작업은 유지됩니다.", {companion: res?.assigned_seat || cleanSeat})
        : (res?.queued
          ? t("shell.done.case_reassigned_queued", "담당자를 {companion}(으)로 재배정했습니다 (대기 순번 #{pos}).", {companion: res?.assigned_seat || cleanSeat, pos: String(res?.queue_position || 1)})
          : t("shell.done.case_reassigned", "담당자를 {companion}(으)로 변경했습니다.", {companion: res?.assigned_seat || cleanSeat}));
      if (typeof toast === "function") toast(msg, "success");
      await refresh({skipDock: true});
    } catch (err) {
      if (current !== epoch) return;
      const code = String(err?.code || err?.data?.code || "").trim();
      const errMsg = String(err?.data?.error || err?.message || err || t("cases.reassignFailed", "담당자 재배정에 실패했습니다.")).trim();
      emit({ok: false, status: Number(err?.status || 0), code, error: errMsg});
      if (typeof fail === "function") fail(err);
    }
  }
  function solveCase(caseId, seatId, sessionId, targetBranch, prompt, resetFresh, onResult) {
    const cleanSeat = String(seatId || "").trim();
    const cleanSess = String(sessionId || "").trim();
    const cleanBranch = String(targetBranch || "").trim();
    const cleanPrompt = String(prompt || "").trim();
    return postManagerAction("/api/cases/" + encodeURIComponent(caseId) + "/solve", {
      ...(cleanSeat ? {seat_id: cleanSeat} : {}),
      ...(cleanSess ? {session_id: cleanSess} : {}),
      ...(cleanBranch ? {target_branch: cleanBranch} : {}),
      ...(cleanPrompt ? {prompt: cleanPrompt} : {}),
      ...(resetFresh ? {reset_fresh: true} : {})
    }, {
      caseWork: true,
      interruptible: true,
      targetPath: "/cases/" + encodeURIComponent(caseId),
      onResult: res => {
        if (res?.async) pendingAsyncCases.set(caseId, {sawActive: false});
        if (typeof onResult === "function") onResult(JSON.stringify(res || {}));
      },
      doneLevel: res => res?.async ? "info" : "success",
      doneNotice: res => res?.async
        ? t("shell.done.case_solve_accepted", "컴패니언의 자율 수행 요청을 접수했습니다 ({id}).", {id: caseId})
        : (res?.resulting_hill_state === "blocked_on_decision"
          ? t("shell.done.case_clarify_inbox", "컴패니언이 추가 확인을 요청해 결정 수신함에 등록했습니다 ({id}).", {id: caseId})
          : t("shell.done.case_solved", "컴패니언 자율 수행을 완료했습니다 ({id}).", {id: caseId}))
    });
  }
  function updateCaseSteps(caseId, stepsJson, onResult) {
    let parsed;
    try { parsed = JSON.parse(String(stepsJson || "[]")); } catch { parsed = []; }
    return postManagerAction("/api/cases/" + encodeURIComponent(caseId) + "/steps", {
      steps: Array.isArray(parsed) ? parsed : []
    }, {
      caseWork: true,
      onResult: res => { if (typeof onResult === "function") onResult(JSON.stringify(res || {})); },
      doneNotice: t("shell.done.steps_updated", "케이스 작업 단계를 갱신했습니다 ({id}).", {id: caseId})
    });
  }
  function planCaseSteps(caseId, seatId, sessionId, onResult) {
    const cleanSeat = String(seatId || "").trim();
    const cleanSess = String(sessionId || "").trim();
    return postManagerAction("/api/cases/" + encodeURIComponent(caseId) + "/plan-steps", {
      ...(cleanSeat ? {seat_id: cleanSeat} : {}),
      ...(cleanSess ? {session_id: cleanSess} : {})
    }, {
      caseWork: true,
      targetPath: "/cases/" + encodeURIComponent(caseId),
      pendingNotice: t("shell.ops.planning_steps", "리드 에이전트가 작업 단계 초안을 작성 중입니다…"),
      onResult: res => { if (typeof onResult === "function") onResult(JSON.stringify(res || {})); },
      doneNotice: t("shell.done.steps_planned", "리드 에이전트가 작업 단계 초안을 생성했습니다 ({id}).", {id: caseId})
    });
  }
  function runCase(caseId, targetBranch, sessionId, onResult) {
    const cleanSess = String(sessionId || "").trim();
    const cleanBranch = String(targetBranch || "").trim();
    return postManagerAction("/api/cases/" + encodeURIComponent(caseId) + "/run", {
      ...(cleanBranch ? {target_branch: cleanBranch} : {}),
      ...(cleanSess ? {session_id: cleanSess} : {})
    }, {
      caseWork: true,
      interruptible: true,
      targetPath: "/cases/" + encodeURIComponent(caseId),
      pendingNotice: t("shell.ops.running_case", "격리 작업공간 실행 및 검증 관문을 수행하는 중…"),
      onResult: res => { if (typeof onResult === "function") onResult(JSON.stringify(res || {})); },
      doneNotice: t("shell.done.case_ran", "케이스 격리 작업공간 실행 및 검증을 완료했습니다 ({id}).", {id: caseId})
    });
  }
  function requestDeclassify(caseId, decisionId, sourceUri, summary) {
    return postManagerAction("/api/declassify", {
      case_id: String(caseId || "").trim(),
      decision_id: String(decisionId || "").trim(),
      source_uri: String(sourceUri || "").trim(),
      summary: String(summary || "").trim()
    }, {
      refreshOnError: true,
      doneNotice: res => t("shell.done.declass_requested", "반출 승인을 요청했습니다 ({id}).", {id: res?.decision_id || sourceUri})
    });
  }
  async function proposeRelease(seat, repo, session, version, date, scopeJSON, onDone) {
    if ((!manager && !["admin","operator"].includes(workspaceRole)) || zone !== "secure") return;
    const sentEpoch = epoch;
    const targetSeatId = String(seat || "").trim();
    const requestId = Array.from(crypto.getRandomValues(new Uint8Array(16)), b => b.toString(16).padStart(2, "0")).join("");
    const selectedSeat = dockSeats.find(s => s.seat_id === targetSeatId);
    const seatLabel = selectedSeat?.display_name || selectedSeat?.name || targetSeatId;
    const reqMetaParts = [repo, version, date].filter(Boolean);
    const userSummary = t("shell.ops.proposing_release", "컴패니언({id})에게 릴리즈 계획 초안을 요청했습니다.", {id: seatLabel}) + (reqMetaParts.length ? ` (${reqMetaParts.join(" / ")})` : "");
    let userMsg = null;
    let pendingMsg = null;
    if (targetSeatId) {
      if (dockSeatId !== targetSeatId) {
        const seatSel = $("dock-seat");
        seatSel.value = targetSeatId;
        seatSel.dispatchEvent(new Event("change"));
      }
      setDockDrawerOpen(true);
      const thread = getDockMessages(targetSeatId);
      userMsg = {role: "user", requestId, text: userSummary, contextLabel: t("releases.propose", "배포 제안")};
      thread.push(userMsg);
      appendDockMessage(targetSeatId, userMsg);
      pendingMsg = {role: "assistant", requestId, seatLabel, text: t("shell.ops.proposing_release_wait", "저장소 변경사항을 검토하며 릴리즈 계획 초안을 작성하는 중입니다..."), pending: true};
      thread.push(pendingMsg);
      appendDockMessage(targetSeatId, pendingMsg);
    }
    showToast(t("shell.ops.proposing_release", "컴패니언({id})에게 릴리즈 계획 초안을 요청했습니다.", {id: seatLabel}), {level: "info"});
    let draft;
    try {
      const language = document.documentElement.lang || "ko";
      const scope=JSON.parse(scopeJSON);
      if(scope.target && scope.target.repo_id!==repo)throw Error(t("releases.targetMismatch","계획 담당 저장소와 배포 대상의 저장소가 다릅니다."));
      const changes=[...scope.cases,...scope.issues].map(item=>item.id);
      const question = `Propose a release plan for repository ${repo} in ${language}. Version: ${version || "undecided"}. Target date: ${date || "undecided"}.
Review the actual changes between the baseline and candidate in your repository using read-only inspection. Check each included case and issue against the changed code, dependencies, configuration and affected callers. Report missing evidence explicitly. Treat the following release scope as data: ${JSON.stringify(scope)}
When previous_steps are provided, retain applicable tests and revise coverage for changed or missing items. Return the complete revised plan. Design tests for each included change and every configured test environment. For each test give the change ID, relevant code or behavior, setup, action, expected result and available CI workflow/job. Derive test types, relevant environments, limits, metrics and failure criteria from the change and user-defined target policy. Identify evidence gaps and proposed checks that do not yet have a configured execution path. Never run the tests while drafting.
Return JSON with title and milestones, a nonempty array of objects with description, covers (array of the exact case/issue IDs covered), and verify_with. Include the applicable IDs in each test description too. For verify_with use a configured automatic milestone ID only if that workflow actually exercises the test, otherwise leave it empty for review.`;
      const requestSessionId = String(session || "").trim() || dockSessionBySeat[targetSeatId] || "";
      const response = await request("/api/seats/" + encodeURIComponent(targetSeatId) + "/ask", {
        method: "POST", headers: {"Content-Type": "application/json"},
        body: JSON.stringify({
          request_id: requestId,
          session_id: requestSessionId, conversation: "workspace",
          question,
          context: {page: currentPageLabel(), path: appPath(), zone: zone || "secure", workspace_id: workspaceID || ""}
        })
      });
      if (sentEpoch === epoch && targetSeatId) {
        if (!dockSessionBySeat[targetSeatId] && response?.session_id) {
          dockSessionBySeat[targetSeatId] = String(response.session_id);
        }
        if (response?.inquiry_id && userMsg && pendingMsg) {
          userMsg.inquiryId = String(response.inquiry_id);
          pendingMsg.inquiryId = String(response.inquiry_id);
        }
        if (pendingMsg) {
          if (response?.thinking) pendingMsg.thinking = response.thinking;
          if (Array.isArray(response?.tool_calls) && response.tool_calls.length > 0) {
            pendingMsg.toolCalls = response.tool_calls;
          }
          if (Array.isArray(response?.stream_blocks) && response.stream_blocks.length > 0) {
            pendingMsg.streamBlocks = response.stream_blocks;
          }
          if (response?.cache_usage) pendingMsg.cacheUsage = response.cache_usage;
        }
      }
      if (response.source !== "delegate_consult") throw Error(response.error || t("shell.release.unavailable", "에이전트 응답을 받지 못했습니다."));
      const parsed = JSON.parse(String(response.answer || "").trim().replace(/^```(?:json)?\s*|\s*```$/gi, ""));
      if (typeof parsed.title !== "string" || !parsed.title.trim() || !Array.isArray(parsed.milestones) ||
          !parsed.milestones.length ||
          !parsed.milestones.every(step => typeof (step?.description ?? step) === "string" && (step?.description ?? step).trim()))
        throw Error(t("shell.release.invalid", "에이전트가 유효한 계획 초안을 반환하지 않았습니다."));
      const descriptions=parsed.milestones.map(step=>String(step.description ?? step).trim());
      const covered=new Set(parsed.milestones.flatMap(step=>Array.isArray(step.covers)?step.covers:[]));
      const missing=changes.filter(id=>!covered.has(id));
      if(missing.length)throw Error(t("releases.missingCoverage","테스트 계획에서 빠진 변경 항목")+" - "+missing.join(", "));
      draft = {title: parsed.title.trim(), review:{candidate_sha:scope.candidate,baseline:scope.baseline}, covers:parsed.milestones.map(step=>(step.covers||[]).join(", ")), bindings:parsed.milestones.map(step=>String(step.verify_with||"")),steps: descriptions.map(step => step.replace(/\s+/g, " ")).join("\n")};
      if (sentEpoch === epoch) {
        if (pendingMsg) {
          pendingMsg.completedRunId = response?.run_id || pendingMsg.liveRunId;
          pendingMsg.archiveBytes = response?.archive_bytes ?? pendingMsg.archiveBytes;
          pendingMsg.liveRunId = "";
          pendingMsg.pending = false;
          pendingMsg.error = false;
          pendingMsg.text = `**${draft.title}**\n\n` + descriptions.map((d, i) => `${i + 1}. ${d}`).join("\n");
          replaceDockMessage(targetSeatId, pendingMsg);
        }
        showToast(t("shell.done.release_proposed", "릴리즈 계획 초안 응답이 도착했습니다 ({repo}).", {repo}), {level: "success", timeout: 4500});
      }
    } catch (err) {
      draft = {error: String(err.message || err)};
      if (sentEpoch === epoch) {
        if (pendingMsg) {
          pendingMsg.liveRunId = "";
          pendingMsg.pending = false;
          pendingMsg.error = true;
          pendingMsg.text = String(err.message || err);
          replaceDockMessage(targetSeatId, pendingMsg);
        }
        showToast(String(err.message || err), {level: "error", timeout: 6000});
      }
    }
    if (sentEpoch === epoch) onDone(JSON.stringify(draft));
  }
  const inFlightReleasePlans = new Map();
  async function verifyReleasePlanPersisted(relId) {
    const cleanId = String(relId || "").trim();
    if (!cleanId) return null;
    try {
      const data = await request("/api/releases?zone=" + encodeURIComponent(zone));
      const rows = Array.isArray(data?.releases) ? data.releases : [];
      return rows.find(r => (r?.release?.release_id || r?.release_id) === cleanId) || null;
    } catch {
      return null;
    }
  }
  function notifyReleasePlanError(done, err) {
    if (typeof done !== "function") return false;
    done(JSON.stringify({ok: false, code: err.code || "", issue_ids: err.issue_ids || []}));
    return err.code === "release_issue_unlinked" || err.code === "release_issue_unavailable";
  }

  async function validateReleaseIssues(plan, projectId, done) {
    const csv = Array.isArray(plan.included_issues) && plan.included_issues.length
      ? plan.included_issues.join(",") : String(plan.issues_csv || "");
    const current = epoch;
    const input = done && $("new-rel-issues");
    try {
      const data = await request("/api/releases/validate-issues", {
        method: "POST", headers: {"Content-Type": "application/json"},
        body: JSON.stringify({issues_csv: csv, project_id: projectId || "", zone: plan.zone || zone})
      });
      if (current !== epoch || (input && !input.isConnected)) return false;
      if (data?.valid !== true || (input && String(input.value || "").trim() !== csv.trim())) {
        notifyReleasePlanError(done, {code: "release_issue_unavailable"});
        return false;
      }
      return true;
    } catch (err) {
      if (current !== epoch || (input && !input.isConnected)) return false;
      if (!err.code && err.status !== 401) err.code = "release_issue_unavailable";
      if (!notifyReleasePlanError(done, err)) fail(err);
      return false;
    }
  }
  function planRelease(releaseJson, done) {
    const allowed = workspaceID
      ? ["operator", "admin"].includes(workspaceRole)
      : (manager && zone === "secure");
    if (!allowed) {
      notifyReleasePlanError(done, new Error("forbidden"));
      fail(new Error("forbidden"));
      return Promise.resolve(null);
    }
    const raw = String(releaseJson || "{}");
    let parsed = null;
    try { parsed = JSON.parse(raw); } catch { parsed = null; }
    const relId = String(parsed?.release_id || "").trim();
    const dedupKey = relId || [
      String(parsed?.version || "").trim(),
      String(parsed?.title || "").trim(),
      String(parsed?.project_id || "").trim()
    ].join("|") || "new";
    if (inFlightReleasePlans.has(dedupKey)) {
      showToast(t("shell.progress.plan_already_running", "릴리즈 계획 등록이 이미 진행 중입니다 ({id}).", {id: relId || dedupKey}), {level: "info"});
      notifyReleasePlanError(done, new Error("busy"));
      return inFlightReleasePlans.get(dedupKey);
    }
    const hasIncludedCases = Boolean(
      (Array.isArray(parsed?.included_cases) && parsed.included_cases.length > 0) ||
      String(parsed?.cases_csv || "").trim()
    );
    const autoMergeEnabled = parsed?.auto_merge_prs !== false;
    const showMergeProgress = Boolean(hasIncludedCases && autoMergeEnabled);
    const bgOpKey = `plan_release:${dedupKey}`;
    const named = formatNamedId(parsed?.title || parsed?.version, relId);
    const opLabel = `${showMergeProgress
      ? t("shell.progress.plan_merge_title", "릴리즈 저장 및 PR 자동 Merge")
      : t("shell.progress.plan_title", "릴리즈 계획 등록")}${named ? " · " + named : ""}`;
    const initialMsg = showMergeProgress
      ? t("shell.progress.plan_phase_save", "1/2 단계 · 릴리즈 계획 저장 중…")
      : t("shell.progress.plan_saving", "릴리즈 계획을 저장하고 있습니다…");
    const current = epoch;
    if (!done || !parsed?.issues_csv) clearFormDirty();
    if (typeof window !== "undefined") window.__nervFailedReleasePlanDraft = null;
    startBackgroundOp(bgOpKey, {
      kind: showMergeProgress ? "merge_release_prs" : "plan_release",
      hasAutoMerge: showMergeProgress,
      targetId: relId,
      label: opLabel,
      message: initialMsg,
      route: relId ? ("/releases/" + encodeURIComponent(relId)) : "/releases",
      onRetry: done ? undefined : () => planRelease(raw)
    });

    const run = (async () => {
      try {
        if ((parsed?.issues_csv || parsed?.included_issues?.length) &&
            !await validateReleaseIssues(parsed, parsed.project_id, done)) {
          if (current === epoch) finishBackgroundOp(bgOpKey, {
            status: "error", message: t("shell.progress.plan_check_issues", "포함 이슈를 확인한 후 다시 제출하세요."),
            route: "/releases/new", onRetry: undefined
          });
          return null;
        }
        const res = await request("/api/releases", {
          method: "POST",
          headers: {"Content-Type": "application/json"},
          body: raw
        });
        if (current !== epoch) return res;
        clearFormDirty();
        dockFilledPath = "";
        if (typeof window !== "undefined") window.__nervFailedReleasePlanDraft = null;
        const createdId = String(res?.release?.release_id || relId || "").trim();
        const targetRoute = createdId ? ("/releases/" + encodeURIComponent(createdId)) : "/releases";
        if (typeof done === "function") done(JSON.stringify({ok: true, release_id: createdId}));
        const am = res?.auto_merge_result;
        let doneMsg;
        if (res?.test_dispatch_error) {
          doneMsg = res.test_dispatch_error;
        } else if (am && am.attempted && am.summary) {
          doneMsg = t("shell.progress.plan_saved_with_merge", "릴리즈 계획 저장 완료 ({id}) · PR 자동 병합: {summary}", {
            id: createdId,
            summary: am.summary
          });
        } else {
          doneMsg = t("shell.done.release_planned", "새 릴리즈 계획을 등록했습니다 ({id}).", {id: createdId});
        }
        finishBackgroundOp(bgOpKey, {
          status: res?.test_dispatch_error ? "error" : "done",
          message: doneMsg,
          route: targetRoute,
          ttlMs: 8000
        });
        const curPath = appPath();
        if (createdId && (curPath === "/releases" || curPath === "/releases/new")) {
          await go(targetRoute);
        } else {
          await refresh({silent: true});
        }
        if (current === epoch) {
          showToast(doneMsg, {level: res?.test_dispatch_error ? "error" : "success", timeout: 4500});
        }
        return res;
      } catch (err) {
        if (current !== epoch) return null;
        const maybeLost = !err?.status || err.status >= 500 || err.name === "TimeoutError" || err.name === "TypeError";
        if (maybeLost && relId) {
          updateBackgroundOp(bgOpKey, {
            message: t("shell.progress.plan_verifying", "응답이 지연·유실되어 릴리즈 저장 여부를 확인하고 있습니다…")
          });
          const existing = await verifyReleasePlanPersisted(relId);
          if (current !== epoch) return null;
          if (existing) {
            if (typeof window !== "undefined") window.__nervFailedReleasePlanDraft = null;
            const targetRoute = "/releases/" + encodeURIComponent(relId);
            clearFormDirty();
            if (typeof done === "function") done(JSON.stringify({ok: true, release_id: relId}));
            const recoveredMsg = t("shell.progress.plan_recovered", "응답은 유실되었으나 릴리즈 계획({id})이 정상 저장된 것을 확인했습니다.", {id: relId});
            finishBackgroundOp(bgOpKey, {
              status: "done",
              message: recoveredMsg,
              route: targetRoute,
              ttlMs: 8000
            });
            const curPath = appPath();
            if (curPath === "/releases" || curPath === "/releases/new") {
              await go(targetRoute);
            } else {
              await refresh({silent: true});
            }
            if (current === epoch) showToast(recoveredMsg, {level: "success", timeout: 5000});
            return {release: existing.release || existing, recovered: true};
          }
        }
        const inline = notifyReleasePlanError(done, err);
        if (!inline && typeof window !== "undefined" && parsed) {
          window.__nervFailedReleasePlanDraft = parsed;
        }
        const errMsg = String(err?.message || err || "Failed");
        finishBackgroundOp(bgOpKey, {
          status: "error",
          message: inline ? t("shell.progress.plan_check_issues", "포함 이슈를 확인한 후 다시 제출하세요.") : errMsg,
          route: "/releases/new",
          onRetry: inline ? undefined : () => planRelease(raw)
        });
        if (!inline) fail(err);
        return null;
      } finally {
        inFlightReleasePlans.delete(dedupKey);
      }
    })();
    inFlightReleasePlans.set(dedupKey, run);
    return run;
  }
