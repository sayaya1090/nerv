  // ============================================================================
  // CASE-NERV-1584: Shared Execution History Timeline Component
  // Renders chronological per-run request, stage/tool activity, live output,
  // final answer, versioned Hub artifacts, and failure/pause next actions
  // using the same visual language as Case execution history.
  // ============================================================================
  const NervRunHistoryTimeline = (() => {
    const ACTIVE_STATUSES = new Set(["running", "queued", "cell_running", "starting", "in_progress"]);
    const FAILURE_STATUSES = new Set(["failed", "error", "backoff", "aborted", "interrupted", "paused", "auto_paused"]);

    function sanitizePublicText(raw) {
      if (raw == null) return "";
      let s = String(raw);
      // Defensive client-side guard: never expose private reasoning tags if leaked.
      s = s.replace(/<(thought|thinking|reasoning)\b[^>]*>[\s\S]*?<\/\1>/gi, "").trim();
      return s;
    }

    function isRunActive(status) {
      return ACTIVE_STATUSES.has(String(status || "").toLowerCase());
    }

    function isRunFailure(status) {
      return FAILURE_STATUSES.has(String(status || "").toLowerCase());
    }

    function statusTone(status) {
      const s = String(status || "").toLowerCase();
      if (["failed", "error", "aborted", "interrupted"].includes(s)) return "error";
      if (["backoff", "paused", "auto_paused", "warn", "warning", "incomplete"].includes(s)) return "warn";
      if (["running", "cell_running", "starting", "in_progress"].includes(s)) return "info";
      if (["ok", "completed", "succeeded", "done", "verified"].includes(s)) return "success";
      return "neutral";
    }

    function statusLabel(status) {
      const s = String(status || "").toLowerCase();
      if (s === "running" || s === "in_progress" || s === "starting") return t("work.run.status.running", "실행 중");
      if (s === "queued") return t("work.run.status.queued", "대기 중");
      if (s === "ok" || s === "completed" || s === "succeeded") return t("work.run.status.ok", "완료");
      if (s === "backoff") return t("work.run.status.backoff", "재시도 대기");
      if (s === "paused" || s === "auto_paused") return t("work.run.status.paused", "일시정지");
      if (s === "aborted" || s === "interrupted") return t("work.run.status.aborted", "중단됨");
      if (s === "failed" || s === "error") return t("work.run.status.failed", "실패");
      return typeof workStatusLabel === "function" ? workStatusLabel(status) : (status || "-");
    }

    function triggerLabel(trigger) {
      const v = String(trigger || "").toLowerCase();
      if (v === "manual") return t("work.run.trigger.manual", "수동 실행");
      if (v === "scheduled") return t("work.run.trigger.scheduled", "예약 실행");
      return v ? v : "";
    }

    function stageLabel(stage) {
      const s = String(stage || "").toLowerCase();
      if (s === "queued") return t("work.run.stage.queued", "대기열 진입");
      if (s === "running") return t("work.run.stage.running", "작업 수행 중");
      if (s === "tool") return t("work.run.stage.tool", "도구 실행 중");
      if (s === "publishing") return t("work.run.stage.publishing", "산출물 발행 중");
      if (s === "completed") return t("work.run.stage.completed", "완료");
      if (s === "failed") return t("work.run.stage.failed", "실패");
      if (s === "aborted") return t("work.run.stage.aborted", "중단됨");
      if (s === "paused") return t("work.run.stage.paused", "일시정지");
      return stage ? String(stage) : "";
    }

    function activityKindLabel(kind) {
      const k = String(kind || "").toLowerCase();
      if (k === "tool") return t("work.run.activity.tool", "도구");
      if (k === "stage") return t("work.run.activity.stage", "단계");
      if (k === "artifact") return t("work.run.activity.artifact", "산출물");
      if (k === "status") return t("work.run.activity.status", "상태");
      return k || t("work.run.activity.event", "활동");
    }

    function formatTokens(tokensUsed, costUsd) {
      const parts = [];
      const tok = Number(tokensUsed);
      if (Number.isFinite(tok) && tok > 0) {
        parts.push(tok.toLocaleString() + " " + t("work.run.tokensUnit", "토큰"));
      }
      const cost = Number(costUsd);
      if (Number.isFinite(cost) && cost > 0) {
        parts.push("$" + (cost < 0.01 ? cost.toFixed(4) : cost.toFixed(3)));
      }
      return parts.join(" · ");
    }

    function formatTime(iso) {
      if (!iso) return "";
      if (typeof formatWorkRunTimestamp === "function") return formatWorkRunTimestamp(iso);
      return String(iso);
    }

    function formatDur(ms) {
      const n = Number(ms);
      if (!Number.isFinite(n) || n <= 0) return "";
      if (typeof formatRoutineDuration === "function") return formatRoutineDuration(n);
      if (n < 1000) return n + "ms";
      return (n / 1000).toFixed(1) + "s";
    }

    function normalizeRun(raw) {
      const r = raw && typeof raw === "object" ? raw : {};
      const runId = String(r.run_id || r.id || "").trim();
      const attemptNum = typeof r.attempt === "number"
        ? r.attempt
        : (r.attempt && typeof r.attempt === "object" ? Number(r.attempt.number || r.attempt.attempt || 0) : 0);
      const prevRunId = String(
        r.previous_run_id ||
        (r.attempt && typeof r.attempt === "object" ? (r.attempt.previous_run_id || r.attempt.parent_run_id || "") : "")
      ).trim();
      const requestSummary = sanitizePublicText(r.request_summary || "");
      const requestPrompt = sanitizePublicText(r.request_prompt || "");
      const latestOutput = sanitizePublicText(r.latest_output || "");
      const finalAnswer = sanitizePublicText(r.final_answer || "");
      const summary = sanitizePublicText(r.summary || r.excerpt || "");
      const error = sanitizePublicText(r.error || (r.diagnostic && r.diagnostic.summary) || "");
      const nextAction = sanitizePublicText(r.next_action || (r.diagnostic && r.diagnostic.next_action) || "");
      const activities = Array.isArray(r.activities)
        ? r.activities.filter(a => a && typeof a === "object").map((a, idx) => ({
            id: String(a.id || `act-${idx}`),
            at: String(a.at || ""),
            kind: String(a.kind || "stage"),
            label: sanitizePublicText(a.label || ""),
            detail: sanitizePublicText(a.detail || ""),
            status: String(a.status || "ok")
          })).filter(a => a.label || a.detail)
        : [];
      const artifacts = Array.isArray(r.artifacts)
        ? r.artifacts.filter(a => a && (a.uri || a.url))
        : (Array.isArray(r.published_docs) ? r.published_docs.filter(a => a && (a.uri || a.url)) : []);
      const hasRichHistory = Boolean(requestSummary || requestPrompt || activities.length || latestOutput || finalAnswer);
      return {
        raw: r,
        runId,
        routineId: String(r.routine_id || ""),
        status: String(r.status || ""),
        stage: String(r.stage || r.current_stage || ""),
        trigger: String(r.trigger || ""),
        attempt: attemptNum > 0 ? attemptNum : (prevRunId ? 2 : 1),
        previousRunId: prevRunId,
        startedAt: String(r.started_at || r.created_at || ""),
        finishedAt: String(r.finished_at || ""),
        durationMs: Number(r.duration_ms || 0),
        tokensUsed: Number(r.tokens_used || 0),
        costUsd: Number(r.cost_usd || 0),
        delegate: String(r.delegate || ""),
        model: String(r.model || ""),
        seatId: String(r.seat_id || ""),
        requestSummary,
        requestPrompt,
        activities,
        latestOutput,
        finalAnswer,
        summary,
        error,
        nextAction,
        artifacts,
        hasRichHistory
      };
    }

    function el(doc, parent, tag, textContent, className) {
      const node = doc.createElement(tag);
      if (className) node.className = className;
      if (textContent) node.textContent = textContent;
      if (parent) parent.append(node);
      return node;
    }

    function renderRequestBlock(parent, reqSummary, reqPrompt, opts = {}) {
      if (!parent) return null;
      const doc = opts.doc || parent.ownerDocument || (typeof document !== "undefined" ? document : null);
      if (!doc) return null;
      const cleanSum = sanitizePublicText(reqSummary || "");
      const cleanPrompt = sanitizePublicText(reqPrompt || "");
      const lead = cleanSum || (cleanPrompt ? cleanPrompt.split("\n")[0] : "");
      if (!lead) return null;

      const reqBox = el(doc, parent, "div", "", opts.boxClass || "agent-request-block nerv-run-section");
      reqBox.dataset.runSection = "request";
      reqBox.dataset.sharedTimeline = "nerv-run-history";
      const kickerLabel = opts.kickerLabel || t("work.run.section.request", "받은 요청");
      el(doc, reqBox, "span", kickerLabel + (opts.kickerSuffix || ""), "agent-io-kicker");
      el(doc, reqBox, "span", lead, opts.summaryClass || "agent-request-summary nerv-run-request-summary");

      const lines = cleanPrompt ? cleanPrompt.split("\n").length : 0;
      if (cleanPrompt && (lines > 1 || cleanPrompt.length > lead.length + 12)) {
        const promptDetails = el(doc, reqBox, "details", "", "agent-output-expand agent-request-expand nerv-run-prompt-details");
        el(doc, promptDetails, "summary", opts.expandLabel || t("work.run.showFullPrompt", "전체 요청 보기"));
        const fullBox = el(doc, promptDetails, "div", "", "agent-output-full");
        if (typeof opts.renderBody === "function") {
          opts.renderBody(fullBox, cleanPrompt);
        } else {
          el(doc, fullBox, "pre", cleanPrompt, "nerv-run-output-pre");
        }
      }
      return reqBox;
    }

    function renderRunCard(doc, rawRun, opts = {}) {
      const run = normalizeRun(rawRun);
      const isLatest = Boolean(opts.isLatest);
      const isOpen = opts.expanded != null ? Boolean(opts.expanded) : isLatest;
      const active = isRunActive(run.status);
      const failed = isRunFailure(run.status);
      const tone = statusTone(run.status);

      const details = el(doc, null, "details", "", "agent-output-item nerv-run-card");
      details.open = isOpen;
      details.dataset.runId = run.runId;
      details.dataset.runStatus = run.status;
      details.dataset.tone = tone;
      if (isLatest) details.dataset.latestRun = "true";
      if (typeof opts.onToggle === "function") {
        details.addEventListener("toggle", () => opts.onToggle(run.runId, details.open));
      }

      const summaryEl = el(doc, details, "summary", "", "nerv-run-card-head");
      const titleRow = el(doc, summaryEl, "div", "", "nerv-run-card-title-row");

      const statusBadge = el(doc, titleRow, "span", statusLabel(run.status), "nerv-run-badge");
      statusBadge.dataset.tone = tone;
      if (active) statusBadge.dataset.live = "true";

      if (run.runId) {
        el(doc, titleRow, "code", run.runId, "nerv-run-id");
      }
      const trig = triggerLabel(run.trigger);
      if (trig) {
        const trigEl = el(doc, titleRow, "span", trig, "nerv-run-pill");
        trigEl.dataset.trigger = run.trigger;
      }
      if (run.attempt > 1 || run.previousRunId) {
        const retryText = run.previousRunId
          ? t("work.run.retryOf", "재시도 #{attempt} ← {prev}", { attempt: run.attempt, prev: run.previousRunId })
          : t("work.run.retryNum", "재시도 #{attempt}", { attempt: run.attempt });
        const retryEl = el(doc, titleRow, "span", retryText, "nerv-run-pill nerv-run-retry-pill");
        retryEl.dataset.tone = "warn";
        if (run.previousRunId) retryEl.dataset.previousRunId = run.previousRunId;
      }
      if (isLatest) {
        const latestEl = el(doc, titleRow, "span", t("work.run.latestBadge", "최신"), "nerv-run-pill");
        latestEl.dataset.tone = "info";
      }

      const metaRow = el(doc, summaryEl, "div", "", "nerv-run-card-meta");
      if (run.startedAt) {
        const startTime = el(doc, metaRow, "time", t("work.run.startedAt", "시작") + " " + formatTime(run.startedAt), "nerv-run-meta-item");
        startTime.setAttribute("datetime", run.startedAt);
        startTime.title = run.startedAt;
      }
      if (run.finishedAt) {
        const endTime = el(doc, metaRow, "time", t("work.run.finishedAt", "종료") + " " + formatTime(run.finishedAt), "nerv-run-meta-item");
        endTime.setAttribute("datetime", run.finishedAt);
        endTime.title = run.finishedAt;
      }
      const dur = formatDur(run.durationMs);
      if (dur) el(doc, metaRow, "span", dur, "nerv-run-meta-item nerv-run-mono");
      const tok = formatTokens(run.tokensUsed, run.costUsd);
      if (tok) el(doc, metaRow, "span", tok, "nerv-run-meta-item nerv-run-mono");
      if (run.delegate || run.model) {
        el(doc, metaRow, "span", [run.delegate, run.model].filter(Boolean).join(" / "), "nerv-run-meta-item");
      }

      const body = el(doc, details, "div", "", "nerv-run-card-body");

      // 1. Received Request (isolated to this run_id, shared with Case Detail via renderRequestBlock)
      if (run.requestSummary || run.requestPrompt) {
        renderRequestBlock(body, run.requestSummary, run.requestPrompt, { doc });
      }

      // 2. Current Stage & Public Tool Activities
      if (active || run.stage || run.activities.length > 0) {
        const progBox = el(doc, body, "div", "", "nerv-run-section nerv-run-progress");
        progBox.dataset.runSection = "progress";
        const progHead = el(doc, progBox, "div", "", "nerv-run-section-head");
        el(doc, progHead, "span", t("work.run.section.progress", "진행 상황 · 도구 활동"), "agent-io-kicker");
        const stg = stageLabel(run.stage || (active ? "running" : ""));
        if (stg) {
          const stgBadge = el(doc, progHead, "span", stg, "nerv-run-stage-badge");
          stgBadge.dataset.tone = active ? "info" : tone;
        }
        if (run.activities.length > 0) {
          const ul = el(doc, progBox, "ul", "", "nerv-run-activities");
          for (const act of run.activities) {
            const li = el(doc, ul, "li", "", "nerv-run-activity-item");
            li.dataset.activityKind = act.kind;
            li.dataset.activityStatus = act.status;
            const kindEl = el(doc, li, "span", activityKindLabel(act.kind), "nerv-run-activity-kind");
            kindEl.dataset.tone = act.status === "error" ? "error" : (act.status === "running" ? "info" : "neutral");
            el(doc, li, "span", act.label || act.detail, "nerv-run-activity-label");
            if (act.label && act.detail) {
              el(doc, li, "span", act.detail, "nerv-run-activity-detail");
            }
            if (act.at) {
              const tEl = el(doc, li, "time", formatTime(act.at), "nerv-run-activity-time");
              tEl.setAttribute("datetime", act.at);
            }
          }
        }
      }

      // 3. Recent / Live Output (explicitly distinguishes empty output vs loading/error)
      if (active || (run.latestOutput && run.latestOutput !== run.finalAnswer)) {
        const outBox = el(doc, body, "div", "", "nerv-run-section nerv-run-output");
        outBox.dataset.runSection = "output";
        const outHead = el(doc, outBox, "div", "", "nerv-run-section-head");
        el(doc, outHead, "span", t("work.run.section.output", "최근 출력"), "agent-io-kicker");
        if (active) {
          const liveEl = el(doc, outHead, "span", t("work.run.liveUpdating", "실시간 갱신 중"), "nerv-run-live-pill");
          liveEl.dataset.tone = "info";
        }
        if (run.latestOutput) {
          outBox.dataset.outputState = "ready";
          el(doc, outBox, "pre", run.latestOutput, "agent-output-pre nerv-run-output-pre");
        } else {
          outBox.dataset.outputState = "empty";
          el(doc, outBox, "p", t("work.run.outputEmpty", "아직 수신된 출력이 없습니다."), "nerv-run-empty-output");
        }
      }

      // 4. Final Answer or Legacy Summary Fallback
      if (run.finalAnswer) {
        const ansBox = el(doc, body, "div", "", "nerv-run-section nerv-run-answer");
        ansBox.dataset.runSection = "answer";
        el(doc, ansBox, "span", t("work.run.section.answer", "최종 답변"), "agent-io-kicker");
        el(doc, ansBox, "pre", run.finalAnswer, "nerv-run-answer-body");
      } else if (run.summary) {
        const sumBox = el(doc, body, "div", "", "nerv-run-section nerv-run-summary");
        sumBox.dataset.runSection = run.hasRichHistory ? "summary" : "legacy-summary";
        el(doc, sumBox, "span", t("work.run.section.summary", "실행 요약"), "agent-io-kicker");
        el(doc, sumBox, "p", run.summary, "nerv-run-summary-text");
        if (!run.hasRichHistory && !active) {
          el(doc, sumBox, "p", t("work.run.legacyNote", "상세 실행 기록이 없는 과거 실행입니다."), "nerv-run-legacy-note");
        }
      } else if (!active && !failed && !run.hasRichHistory) {
        const legBox = el(doc, body, "div", "", "nerv-run-section nerv-run-summary");
        legBox.dataset.runSection = "legacy-summary";
        el(doc, legBox, "p", t("work.run.legacyNote", "상세 실행 기록이 없는 과거 실행입니다."), "nerv-run-legacy-note");
      }

      // 5. Versioned Hub Artifacts
      if (run.artifacts.length > 0) {
        const artBox = el(doc, body, "div", "", "nerv-run-section nerv-run-artifacts");
        artBox.dataset.runSection = "artifacts";
        el(doc, artBox, "span", t("work.run.section.artifacts", "발행 산출물"), "agent-io-kicker");
        const artList = el(doc, artBox, "div", "", "nerv-run-artifact-links");
        for (const art of run.artifacts) {
          if (art.uri) {
            const href = typeof opts.buildArtifactHref === "function"
              ? opts.buildArtifactHref(art)
              : (typeof buildRoutineHubLink === "function" ? buildRoutineHubLink(art) : ("/hub?uri=" + encodeURIComponent(art.uri) + (art.version ? "&version=" + encodeURIComponent(String(art.version)) : "")));
            const verSuffix = art.version ? " v" + art.version : "";
            const label = (art.title ? art.title + " · " : "") + art.uri + verSuffix;
            const a = el(doc, artList, "a", label, "routine-artifact-link nerv-run-artifact-link");
            a.href = href;
            a.dataset.artifactUri = String(art.uri);
            if (art.version) a.dataset.artifactVersion = String(art.version);
            if (typeof opts.onNavigate === "function") {
              a.onclick = (ev) => { ev.preventDefault(); opts.onNavigate(href); };
            }
          } else if (/^https?:\/\//i.test(art.url || "")) {
            const a = el(doc, artList, "a", art.title || art.url, "ext-link nerv-run-artifact-link");
            a.href = art.url;
            a.rel = "noopener noreferrer";
            a.target = "_blank";
          }
        }
      }

      // 6. Failure / Abort / Auto-Pause Reason & Next Action (strictly scoped to this run)
      if (failed || run.error) {
        const errBox = el(doc, body, "div", "", "nerv-run-section nerv-run-failure");
        errBox.dataset.runSection = "failure";
        errBox.dataset.tone = statusTone(run.status) === "warn" ? "warn" : "error";
        errBox.setAttribute("role", "alert");
        el(doc, errBox, "span", t("work.run.section.failure", "실패·중단 사유 및 다음 조치"), "agent-io-kicker");
        if (run.error) {
          el(doc, errBox, "p", run.error, "nerv-run-failure-reason");
        }
        const defaultNext = (run.status === "paused" || run.status === "auto_paused")
          ? t("work.run.nextAction.paused", "원인을 확인한 뒤 루틴을 재개하거나 수동 실행으로 다시 검증하세요.")
          : t("work.run.nextAction.failed", "오류 원인을 확인한 뒤 수동 실행으로 다시 시도하세요.");
        el(doc, errBox, "p", run.nextAction || defaultNext, "nerv-run-next-action");
        if (opts.canManage && (typeof opts.onRetryRun === "function" || typeof opts.onResumeRoutine === "function")) {
          const actRow = el(doc, errBox, "div", "", "nerv-run-failure-actions");
          if ((run.status === "paused" || run.status === "auto_paused") && typeof opts.onResumeRoutine === "function") {
            const resBtn = el(doc, actRow, "button", t("work.run.action.resume", "루틴 재개"), "nerv-run-action-btn");
            resBtn.type = "button";
            resBtn.onclick = () => opts.onResumeRoutine();
          }
          if (typeof opts.onRetryRun === "function") {
            const retryBtn = el(doc, actRow, "button", t("work.run.action.rerun", "다시 실행"), "nerv-run-action-btn");
            retryBtn.type = "button";
            retryBtn.onclick = () => opts.onRetryRun(run);
          }
        }
      }

      // 7. Footer link to individual run detail (preserving existing /work/runs/:id route)
      if (run.runId && !opts.hideDetailLink) {
        const foot = el(doc, body, "div", "", "nerv-run-card-footer");
        const href = "/work/runs/" + encodeURIComponent(run.runId);
        const a = el(doc, foot, "a", t("work.run.openDetail", "실행 상세 보기") + " →", "nerv-run-detail-link");
        a.href = href;
        if (typeof opts.onNavigate === "function") {
          a.onclick = (ev) => { ev.preventDefault(); opts.onNavigate(href); };
        }
      }

      return details;
    }

    function render(container, opts = {}) {
      if (!container) return;
      const doc = container.ownerDocument || document;
      const state = opts.state || "ready"; // "loading" | "error" | "ready"
      const runs = Array.isArray(opts.runs) ? opts.runs : [];
      const expandedMap = opts.expandedMap instanceof Map ? opts.expandedMap : null;

      container.replaceChildren();
      container.classList.add("nerv-run-timeline");
      container.dataset.timelineState = state === "ready" && runs.length === 0 ? "empty" : state;

      const header = el(doc, container, "div", "", "nerv-run-timeline-head");
      el(doc, header, "h3", opts.title || t("work.run.historyTitle", "실행 이력"), "nerv-run-timeline-title");
      const meta = el(doc, header, "div", "", "nerv-run-timeline-head-meta");
      if (runs.length > 0) {
        el(doc, meta, "span", t("work.run.totalCount", "총 {count}건", { count: opts.total || runs.length }), "nerv-run-count-badge");
      }
      if (typeof opts.onRefresh === "function") {
        const refBtn = el(doc, meta, "button", t("work.run.refresh", "새로고침"), "nerv-run-refresh-btn");
        refBtn.type = "button";
        refBtn.onclick = () => opts.onRefresh();
      }

      if (state === "loading" && runs.length === 0) {
        const box = el(doc, container, "p", t("work.runsLoading", "실행 이력 조회 중…"), "nerv-run-state-box");
        box.dataset.state = "loading";
        box.setAttribute("role", "status");
        return;
      }
      if (state === "error" && runs.length === 0) {
        const box = el(doc, container, "div", "", "nerv-run-state-box nerv-run-state-error");
        box.dataset.state = "error";
        box.setAttribute("role", "alert");
        el(doc, box, "span", opts.errorMessage || t("work.runsLoadFailed", "실행 이력을 불러오지 못했습니다."));
        if (typeof opts.onRefresh === "function") {
          const btn = el(doc, box, "button", t("work.runsRetry", "다시 시도"), "nerv-run-action-btn");
          btn.type = "button";
          btn.onclick = () => opts.onRefresh();
        }
        return;
      }
      if (runs.length === 0) {
        const box = el(doc, container, "p", t("work.runsEmpty", "실행 이력이 없습니다."), "nerv-run-state-box");
        box.dataset.state = "empty";
        return;
      }

      if (state === "error") {
        const warn = el(doc, container, "div", "", "nerv-run-state-box nerv-run-state-error");
        warn.dataset.state = "error";
        warn.setAttribute("role", "alert");
        el(doc, warn, "span", opts.errorMessage || t("work.runsLoadFailed", "실행 이력을 불러오지 못했습니다."));
      }

      const feed = el(doc, container, "div", "", "agent-output-feed nerv-run-feed");
      runs.forEach((rawRun, idx) => {
        const rid = String(rawRun?.run_id || rawRun?.id || "");
        const expanded = expandedMap && expandedMap.has(rid) ? expandedMap.get(rid) : idx === 0;
        const card = renderRunCard(doc, rawRun, {
          ...opts,
          isLatest: idx === 0,
          expanded,
          onToggle: (id, open) => {
            if (expandedMap && id) expandedMap.set(id, open);
            if (typeof opts.onToggle === "function") opts.onToggle(id, open);
          }
        });
        feed.append(card);
      });
    }

    return { render, renderRunCard, renderRequestBlock, sanitizePublicText, normalizeRun, formatTokens, isRunActive };
  })();
  if (typeof window !== "undefined") {
    window.NervRunHistoryTimeline = NervRunHistoryTimeline;
  }
