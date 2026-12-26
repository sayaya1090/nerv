  // ============================================================================
  // CASE-NERV-861: Routine Execution History (/routines & /routines/<id>?run=RRUN-...)
  // ============================================================================
  function formatRoutineDuration(ms) {
    const n = Number(ms || 0);
    if (!Number.isFinite(n) || n <= 0) return "—";
    if (n < 1000) return `${n}ms`;
    const secs = Math.round(n / 1000);
    if (secs < 60) return `${secs}s`;
    const mins = Math.floor(secs / 60);
    const rem = secs % 60;
    return rem > 0 ? `${mins}m ${rem}s` : `${mins}m`;
  }

  function routineStatusMeta(status) {
    const s = String(status || "").toLowerCase();
    if (s === NERV_ENUMS.ROUTINE_STATUS.OK) return {label: t("routines.status.ok", "성공"), tone: "done"};
    if (s === NERV_ENUMS.ROUTINE_STATUS.RUNNING) return {label: t("routines.status.running", "실행 중"), tone: "active"};
    if (s === NERV_ENUMS.ROUTINE_STATUS.PAUSED) return {label: t("work.paused", "일시 중지"), tone: "neutral"};
    if (s === NERV_ENUMS.ROUTINE_STATUS.BACKOFF || s === "error") return {label: t("routines.status.error", "오류"), tone: "danger"};
    return {label: s || NERV_ENUMS.ROUTINE_STATUS.IDLE, tone: "neutral"};
  }

  function buildRoutineHubLink(art) {
    const uri = String(art?.uri || "").trim();
    if (!uri) return "/hub";
    const encoded = uri.split("/").map(encodeURIComponent).join("/");
    const ver = Number(art?.version || 0);
    return ver > 0 ? `/hub/${encoded}?v=${encodeURIComponent(String(ver))}` : `/hub/${encoded}`;
  }

  function updateRoutinesPaletteCache(data) {
    if (!data || typeof data !== "object") return;
    window.__nervRoutinesCache = {
      routines: Array.isArray(data.routines) ? data.routines : [],
      runs: Array.isArray(data.runs) ? data.runs : [],
    };
  }
