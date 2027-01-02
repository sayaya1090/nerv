const messages = {
  ko: {
    title: "조직 분석",
    loading: "조직 분석 결과를 불러오고 있습니다.",
    failure: "조직 분석 결과를 불러올 수 없습니다. 설치 상태와 권한을 확인하세요.",
    empty: "표시할 조직 분석 데이터가 없습니다.",
    insufficient: "표본이 부족해 결과를 확정할 수 없습니다. 추가 데이터가 수집된 뒤 다시 확인하세요.",
    missing: "측정 불가",
    kindImpact: "변경 영향 분석",
    kindDiagnosis: "조직 구조 진단",
    modeStandalone: "영향 평가 전용 (조직 분석 단독 설치)",
    modeCoupled: "영향 평가 · 조직 구조 진단 (분석·결합도 동시 설치)",
    verdict: "판정",
    recommendation: "권장 조치",
    before: "변경 전",
    after: "변경 후",
    delta: "변화",
    metricCompletedCases: "완료 케이스",
    metricCycleTimeHours: "평균 처리 시간(h)",
    metricReworkRate: "재작업률",
    metricCrossDomainRatio: "교차 영역 비율",
    metricHandoffCount: "인계 횟수",
    metricConfidence: "신뢰도",
    recommendedAction: "권장 실행",
    alternatives: "대안 목록",
    noAlternatives: "제시된 추가 대안이 없습니다.",
    details: "상세 근거",
    verdictImproved: "개선됨",
    verdictRegressed: "악화됨",
    verdictNeutral: "변화 없음",
    verdictInsufficient: "표본 부족",
    recKeep: "유지",
    recRollback: "되돌리기",
    recMonitor: "관찰",
    recAdjust: "조정",
    actKeepCurrent: "현행 유지",
    verdictInconclusive: "판단 유보",
    recReview: "현행 유지 또는 재배치 검토",
    actMulti: "여러 세션 사용",
    actProvision: "전담 좌석 추가",
    actMergeScope: "담당 영역 통합",
    actReassignScope: "담당 영역 재배치",
    actSplitDomain: "영역 분리",
    actMergeDomains: "영역 통합",
    actAddInterface: "경계 인터페이스 추가",
    actCollectMoreData: "추가 표본 수집"
  },
  en: {
    title: "Organization analysis",
    loading: "Loading organization analysis…",
    failure: "Analysis unavailable. Check installation and permissions.",
    empty: "No organization analysis data available.",
    insufficient: "Insufficient samples to reach a conclusive result. Collect more data and re-evaluate.",
    missing: "Unavailable",
    kindImpact: "Impact analysis",
    kindDiagnosis: "Organization diagnosis",
    modeStandalone: "Impact evaluation only (standalone analysis)",
    modeCoupled: "Impact evaluation & organization diagnosis (analysis + coupling)",
    verdict: "Verdict",
    recommendation: "Recommendation",
    before: "Before",
    after: "After",
    delta: "Delta",
    metricCompletedCases: "Completed cases",
    metricCycleTimeHours: "Cycle time (h)",
    metricReworkRate: "Rework rate",
    metricCrossDomainRatio: "Cross-domain ratio",
    metricHandoffCount: "Handoffs",
    metricConfidence: "Confidence",
    recommendedAction: "Recommended action",
    alternatives: "Alternatives",
    noAlternatives: "No additional alternatives.",
    details: "Supporting details",
    verdictImproved: "Improved",
    verdictRegressed: "Regressed",
    verdictNeutral: "Unchanged",
    verdictInsufficient: "Insufficient samples",
    recKeep: "Keep",
    recRollback: "Rollback",
    recMonitor: "Monitor",
    recAdjust: "Adjust",
    actKeepCurrent: "Keep current",
    verdictInconclusive: "Inconclusive",
    recReview: "Review retention or reassignment",
    actMulti: "Use multiple sessions",
    actProvision: "Provision a seat",
    actMergeScope: "Merge scope",
    actReassignScope: "Reassign scope",
    actSplitDomain: "Split domain",
    actMergeDomains: "Merge domains",
    actAddInterface: "Add boundary interface",
    actCollectMoreData: "Collect more data"
  }
};

const VERDICT_MAP = {
  improved: {key: "verdictImproved", tone: "ok"},
  degraded: {key: "verdictRegressed", tone: "err"},
  inconclusive: {key: "verdictInconclusive", tone: "neutral"},
  regressed: {key: "verdictRegressed", tone: "err"},
  neutral: {key: "verdictNeutral", tone: "neutral"},
  unchanged: {key: "verdictNeutral", tone: "neutral"},
  insufficient_data: {key: "verdictInsufficient", tone: "warn"},
  insufficient_samples: {key: "verdictInsufficient", tone: "warn"}
};

const RECOMMENDATION_MAP = {
  keep_current: "recKeep",
  review_keep_or_reassign: "recReview",
  keep: "recKeep",
  rollback: "recRollback",
  revert: "recRollback",
  monitor: "recMonitor",
  observe: "recMonitor",
  adjust: "recAdjust"
};

const ACTION_MAP = {
  keep: "actKeepCurrent",
  multi_session: "actMulti",
  provision_seat: "actProvision",
  merge_scope: "actMergeScope",
  reassign_scope: "actReassignScope",
  keep_current: "actKeepCurrent",
  split_domain: "actSplitDomain",
  merge_domains: "actMergeDomains",
  add_interface: "actAddInterface",
  collect_more_data: "actCollectMoreData",
  insufficient_data: "verdictInsufficient"
};

const METRIC_LABEL_MAP = {
  completed_cases: "metricCompletedCases",
  cycle_time_hours: "metricCycleTimeHours",
  rework_rate: "metricReworkRate",
  cross_domain_ratio: "metricCrossDomainRatio",
  handoff_count: "metricHandoffCount",
  confidence: "metricConfidence"
};

function isRecord(value) {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function isFiniteMetric(val) {
  return typeof val === "number" && Number.isFinite(val);
}

function formatMetricValue(key, val, t) {
  if (val === null || val === undefined) return t("missing");
  if (typeof val === "number") {
    if (!Number.isFinite(val)) return t("missing");
    if ((key.endsWith("_rate") || key.endsWith("_ratio") || key === "confidence") && val >= 0 && val <= 1) {
      return Math.round(val * 1000) / 10 + "%";
    }
    return String(Math.round(val * 100) / 100);
  }
  const s = String(val).trim();
  return s || t("missing");
}

function formatDelta(key, beforeVal, afterVal, t) {
  if (!isFiniteMetric(beforeVal) || !isFiniteMetric(afterVal)) return t("missing");
  const diff = afterVal - beforeVal;
  const sign = diff > 0 ? "+" : "";
  if ((key.endsWith("_rate") || key.endsWith("_ratio") || key === "confidence") &&
      beforeVal >= 0 && beforeVal <= 1 && afterVal >= 0 && afterVal <= 1) {
    return sign + (Math.round(diff * 1000) / 10) + "%p";
  }
  return sign + String(Math.round(diff * 100) / 100);
}

async function mount(root, {read, t, onCleanup, capabilities}) {
  let live = true;
  onCleanup(() => { live = false; root.replaceChildren(); });
  const hasCaps = Array.isArray(capabilities);
  const canDiagnosis = !hasCaps || capabilities.includes("org.coupling.read");

  function add(parent, tag, text = "", className = "") {
    const el = root.ownerDocument.createElement(tag);
    if (className) el.className = className;
    if (text) el.textContent = text;
    parent.append(el);
    return el;
  }

  add(root, "style", `
    :host, section { color-scheme: light dark; }
    section {
      margin: auto; max-width: 56rem; padding: clamp(.6rem, 3vw, 1.75rem);
      overflow-wrap: anywhere; font-variant-numeric: tabular-nums;
      font-family: system-ui, -apple-system, sans-serif;
    }
    h1 { font-size: 1.35rem; margin: 0 0 .35rem; }
    h2 { font-size: 1rem; margin: 0 0 .55rem; }
    .sub { margin: 0 0 .9rem; font-size: .9rem; opacity: .8; }
    .status-msg, .notice {
      margin: .75rem 0; padding: .7rem .9rem; border-radius: .65rem;
      border: 1px solid color-mix(in srgb, CanvasText 20%, transparent);
      font-size: .9rem;
    }
    .notice[data-tone="warn"] {
      border-color: var(--nerv-status-warn-border, light-dark(#e3d3b8, #473b27));
      color: var(--nerv-status-warn-fg, light-dark(#8a4b08, #f2c97d));
    }
    .status-msg[data-analysis-state="failure"] {
      border-color: var(--nerv-status-error-border, light-dark(#e6c7c7, #4e2f31));
      color: var(--nerv-status-error-fg, light-dark(#9e2424, #ffb4ab));
    }
    .cards { display: flex; flex-wrap: wrap; gap: .65rem; margin: .8rem 0 1rem; }
    .card, article, details {
      border: 1px solid color-mix(in srgb, CanvasText 20%, transparent);
      border-radius: .75rem; padding: .8rem .95rem;
    }
    .cards .card { flex: 1 1 9rem; min-width: 0; font-size: .84rem; }
    .cards strong { display: block; font-size: 1.15rem; margin-top: .25rem; }
    .badge {
      display: inline-block; margin-top: .25rem; padding: .18rem .55rem;
      border-radius: 999px; font-size: .82rem; font-weight: 600;
      border: 1px solid color-mix(in srgb, CanvasText 24%, transparent);
    }
    .badge[data-tone="ok"] { color: var(--nerv-status-success-fg, light-dark(#175c35, #8ee3a8)); border-color: currentColor; }
    .badge[data-tone="warn"] { color: var(--nerv-status-warn-fg, light-dark(#8a4b08, #f2c97d)); border-color: currentColor; }
    .badge[data-tone="err"] { color: var(--nerv-status-error-fg, light-dark(#9e2424, #ffb4ab)); border-color: currentColor; }
    .compare-grid {
      display: grid; grid-template-columns: minmax(0, 1.4fr) repeat(3, minmax(0, 1fr));
      gap: .45rem .7rem; align-items: center; font-size: .88rem;
    }
    .compare-head { font-weight: 600; opacity: .78; font-size: .8rem; }
    article { margin: .7rem 0; }
    details { margin-top: .85rem; }
    summary { cursor: pointer; font-weight: 600; padding-block: .25rem; }
    ul { margin: .5rem 0 0; padding-left: 1.2rem; font-size: .88rem; }
    li { margin-block: .3rem; }
    @media (max-width: 480px) {
      .compare-grid { column-gap: .35rem; overflow-wrap: anywhere; }
    }
  `);

  add(root, "h1", t("title"));
  if (hasCaps) {
    const modeNote = add(root, "p", canDiagnosis ? t("modeCoupled") : t("modeStandalone"), "sub");
    modeNote.dataset.analysisMode = canDiagnosis ? "coupled" : "standalone";
  }
  const statusEl = add(root, "p", t("loading"), "status-msg");
  statusEl.setAttribute("role", "status");
  statusEl.dataset.analysisState = "loading";

  try {
    const data = await read();
    if (!live) return;
    if (!data || typeof data !== "object" || data.v !== 1 ||
        (data.kind !== "impact" && data.kind !== "diagnosis")) {
      throw Error("invalid_result");
    }

    if (data.kind === "impact") {
      const impact = data.impact;
      if (!isRecord(impact)) throw Error("invalid_impact");
      const {before, after} = impact;
      if ((before != null && !isRecord(before)) || (after != null && !isRecord(after))) {
        throw Error("invalid_metrics");
      }
      const metricKeys = Array.from(new Set([...Object.keys(before ?? {}), ...Object.keys(after ?? {})]));
      const verdictRaw = String(impact.verdict || "").trim();
      if (impact.confounders != null && !Array.isArray(impact.confounders)) throw Error("invalid_confounders");
      const insufficient = Boolean(data.insufficient_samples || impact.insufficient_samples) ||
        impact.confounders?.some(item => item?.kind === "low_sample_size") ||
        verdictRaw === "insufficient_data" || verdictRaw === "insufficient_samples";
      const zeroCounts = metricKeys.length === 1 && metricKeys[0] === "completed_cases" &&
        before?.completed_cases === 0 && after?.completed_cases === 0;
      if (!insufficient && !verdictRaw && !impact.recommendation && !impact.reason &&
          !impact.notes?.length && (metricKeys.length === 0 || zeroCounts)) {
        statusEl.dataset.analysisState = "empty";
        statusEl.textContent = t("empty");
        return;
      }

      statusEl.textContent = "";
      statusEl.hidden = true;
      add(root, "p", t("kindImpact"), "sub");

      if (insufficient) {
        const warn = add(root, "p", t("insufficient"), "notice");
        warn.dataset.tone = "warn";
        warn.dataset.analysisState = "insufficient";
        warn.setAttribute("role", "status");
      }

      const cards = add(root, "div", "", "cards");
      const vCard = add(cards, "div", t("verdict"), "card");
      const vInfo = VERDICT_MAP[verdictRaw];
      const vBadge = add(vCard, "span", vInfo ? t(vInfo.key) : (verdictRaw || t("missing")), "badge");
      if (vInfo) vBadge.dataset.tone = vInfo.tone;

      const recRaw = String(impact.recommendation || "").trim();
      const rCard = add(cards, "div", t("recommendation"), "card");
      add(rCard, "strong", RECOMMENDATION_MAP[recRaw] ? t(RECOMMENDATION_MAP[recRaw]) : (recRaw || t("missing")));

      if (metricKeys.length) {
        const box = add(root, "article");
        add(box, "h2", t("kindImpact"));
        const grid = add(box, "div", "", "compare-grid");
        add(grid, "span", "", "compare-head");
        add(grid, "span", t("before"), "compare-head");
        add(grid, "span", t("after"), "compare-head");
        add(grid, "span", t("delta"), "compare-head");
        for (const key of metricKeys) {
          const label = METRIC_LABEL_MAP[key] ? t(METRIC_LABEL_MAP[key]) : key;
          const bVal = before ? before[key] : undefined;
          const aVal = after ? after[key] : undefined;
          add(grid, "span", label);
          add(grid, "b", formatMetricValue(key, bVal, t));
          add(grid, "b", formatMetricValue(key, aVal, t));
          add(grid, "span", formatDelta(key, bVal, aVal, t));
        }
      }

      const notes = Array.isArray(impact.notes) ? impact.notes : (impact.reason ? [impact.reason] : []);
      if (notes.length) {
        const det = add(root, "details");
        add(det, "summary", t("details"));
        const ul = add(det, "ul");
        for (const n of notes) add(ul, "li", String(n));
      }
      return;
    }

    // kind === "diagnosis"
    if (!canDiagnosis) throw Error("diagnosis_requires_coupling");
    const diag = data.diagnosis;
    if (!isRecord(diag) || (diag.alternatives != null && !Array.isArray(diag.alternatives))) throw Error("invalid_diagnosis");
    const actionRaw = String(diag.recommended_action || "").trim();
    const alternatives = Array.isArray(diag.alternatives) ? diag.alternatives : [];
    const hasDetails = Boolean(diag.reason || diag.summary || isFiniteMetric(diag.confidence));
    const insufficient = Boolean(data.insufficient_samples || diag.insufficient_samples) ||
      actionRaw === "collect_more_data" || actionRaw === "insufficient_data";
    if (!insufficient && !actionRaw && !alternatives.length && !hasDetails) {
      statusEl.dataset.analysisState = "empty";
      statusEl.textContent = t("empty");
      return;
    }

    statusEl.textContent = "";
    statusEl.hidden = true;
    add(root, "p", t("kindDiagnosis"), "sub");

    if (insufficient) {
      const warn = add(root, "p", t("insufficient"), "notice");
      warn.dataset.tone = "warn";
      warn.dataset.analysisState = "insufficient";
      warn.setAttribute("role", "status");
    }

    const cards = add(root, "div", "", "cards");
    const aCard = add(cards, "div", t("recommendedAction"), "card");
    add(aCard, "strong", ACTION_MAP[actionRaw] ? t(ACTION_MAP[actionRaw]) : (actionRaw || t("missing")));

    if ("confidence" in diag) {
      const cCard = add(cards, "div", t("metricConfidence"), "card");
      add(cCard, "strong", formatMetricValue("confidence", diag.confidence, t));
    }

    const altBox = add(root, "details");
    altBox.open = alternatives.length > 0;
    add(altBox, "summary", t("alternatives") + " (" + alternatives.length + ")");
    if (!alternatives.length) {
      add(altBox, "p", t("noAlternatives"));
    } else {
      const ul = add(altBox, "ul");
      for (const alt of alternatives) {
        if (typeof alt === "string") {
          add(ul, "li", alt);
        } else if (alt && typeof alt === "object") {
          const act = String(alt.option || alt.action || alt.title || alt.label || "");
          const actText = ACTION_MAP[act] ? t(ACTION_MAP[act]) : (act || t("missing"));
          const extra = [alt.summary || alt.rationale || alt.reason || "", "score" in alt ? formatMetricValue("score", alt.score, t) : ""]
            .filter(Boolean).join(" · ");
          add(ul, "li", extra ? actText + " — " + extra : actText);
        }
      }
    }

    if (diag.summary || diag.reason) {
      const det = add(root, "details");
      add(det, "summary", t("details"));
      if (diag.summary) add(det, "p", String(diag.summary));
      if (diag.reason) add(det, "p", String(diag.reason));
    }
  } catch {
    if (live) {
      statusEl.hidden = false;
      statusEl.dataset.analysisState = "failure";
      statusEl.setAttribute("role", "alert");
      statusEl.textContent = t("failure");
    }
  }
}
