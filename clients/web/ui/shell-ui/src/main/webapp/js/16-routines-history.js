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
    if (s === NERV_ENUMS.ROUTINE_STATUS.BACKOFF || s === NERV_ENUMS.ROUTINE_STATUS.PAUSED || s === "error") return {label: t("routines.status.error", "오류"), tone: "danger"};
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

  register("routines", (source, detail) => {
    let initialData = {};
    try {
      initialData = typeof source === "string" ? JSON.parse(source || "{}") : (source || {});
    } catch {
      initialData = {};
    }
    updateRoutinesPaletteCache(initialData);

    const urlParams = new URLSearchParams(location.search || "");
    const state = {
      routineId: String(detail || "").trim(),
      selectedRunId: String(urlParams.get("run") || "").trim(),
      query: String(urlParams.get("q") || "").trim(),
      status: String(urlParams.get("status") || "all").trim() || "all",
      range: String(urlParams.get("range") || "7d").trim() || "7d",
      seatId: String(urlParams.get("seat_id") || "").trim(),
      runs: Array.isArray(initialData.runs) ? initialData.runs.slice() : [],
      total: Number(initialData.total || 0),
      nextCursor: String(initialData.next_cursor || ""),
      routines: Array.isArray(initialData.routines) ? initialData.routines : [],
      seats: Array.isArray(initialData.seats) ? initialData.seats : [],
      selectedRunDetail: null,
      loading: false,
    };

    const view = $("nerv-view");
    if (!view) return;
    renderPanel(view, "routines-history", JSON.stringify([zone, workspaceID, state.routineId, state.selectedRunId, state.runs.length]), (root) => {
      root.replaceChildren();
      const wrap = document.createElement("section");
      wrap.id = "routines-history-view";
      wrap.className = "routines-view";
      root.append(wrap);

      const head = document.createElement("div");
      head.className = "routines-head";
      const titleBox = document.createElement("div");
      const h2 = document.createElement("h2");
      h2.className = "routines-title";
      h2.textContent = t("routines.title", "루틴 실행 이력");
      const sub = document.createElement("p");
      sub.className = "routines-subtitle";
      sub.textContent = t("routines.subtitle", "정기·수동 컴패니언 루틴 실행 ID(RRUN), 소요시간, 요약, 발행 산출물(/hub)을 조회합니다.");
      titleBox.append(h2, sub);
      head.append(titleBox);

      const countBadge = document.createElement("span");
      countBadge.id = "routine-runs-count";
      countBadge.className = "badge neutral";
      head.append(countBadge);
      wrap.append(head);

      // Active routine deep-link filter banner
      const routineBanner = document.createElement("div");
      routineBanner.className = "routines-active-filter";
      routineBanner.hidden = !state.routineId;
      const renderRoutineBanner = () => {
        routineBanner.replaceChildren();
        routineBanner.hidden = !state.routineId;
        if (!state.routineId) return;
        const matched = state.routines.find(r => r.id === state.routineId);
        const lbl = document.createElement("span");
        lbl.textContent = matched ? `${matched.title} (${state.routineId})` : state.routineId;
        const clearBtn = document.createElement("md-text-button");
        clearBtn.textContent = t("routines.clearRoutineFilter", "전체 루틴 보기");
        clearBtn.addEventListener("click", () => {
          state.routineId = "";
          state.selectedRunId = "";
          state.selectedRunDetail = null;
          history.replaceState(null, "", buildAppURL("/routines"));
          renderRoutineBanner();
          fetchRuns(false);
        });
        routineBanner.append(lbl, clearBtn);
      };
      renderRoutineBanner();
      wrap.append(routineBanner);

      // MD3 Filter Bar: search field + status chips + range chips + companion select
      const filters = document.createElement("div");
      filters.className = "routines-filter-bar";

      const searchField = document.createElement("md-outlined-text-field");
      searchField.id = "routine-runs-search";
      searchField.className = "routines-search-field";
      searchField.setAttribute("label", t("routines.searchLabel", "실행 ID(RRUN) · 루틴명 · 산출물 검색"));
      searchField.setAttribute("placeholder", "RRUN-20261226-... / docs/...");
      searchField.value = state.query;
      let searchTimer = null;
      searchField.addEventListener("input", () => {
        state.query = String(searchField.value || "").trim();
        if (searchTimer) clearTimeout(searchTimer);
        searchTimer = setTimeout(() => fetchRuns(false), 220);
      });
      filters.append(searchField);

      const seatSelect = document.createElement("md-outlined-select");
      seatSelect.id = "routine-runs-seat";
      seatSelect.className = "routines-seat-select";
      seatSelect.setAttribute("label", t("routines.seatFilter", "컴패니언"));
      const allOpt = document.createElement("md-select-option");
      allOpt.value = "";
      if (!state.seatId) allOpt.selected = true;
      const allSpan = document.createElement("div");
      allSpan.setAttribute("slot", "headline");
      allSpan.textContent = t("routines.allSeats", "전체 컴패니언");
      allOpt.append(allSpan);
      seatSelect.append(allOpt);
      for (const s of state.seats) {
        const opt = document.createElement("md-select-option");
        opt.value = s.seat_id || "";
        if (state.seatId && state.seatId === opt.value) opt.selected = true;
        const sp = document.createElement("div");
        sp.setAttribute("slot", "headline");
        sp.textContent = s.seat_id || "";
        opt.append(sp);
        seatSelect.append(opt);
      }
      seatSelect.addEventListener("change", () => {
        state.seatId = String(seatSelect.value || "").trim();
        fetchRuns(false);
      });
      filters.append(seatSelect);

      const chipRow = document.createElement("div");
      chipRow.className = "routines-chip-row";

      const statusSet = document.createElement("md-chip-set");
      statusSet.className = "routines-status-chips";
      const statusDefs = [
        ["all", t("routines.filter.all", "전체")],
        ["ok", t("routines.status.ok", "성공")],
        ["running", t("routines.status.running", "실행 중")],
        ["error", t("routines.status.error", "오류")],
      ];
      const statusChips = [];
      for (const [val, label] of statusDefs) {
        const chip = document.createElement("md-filter-chip");
        chip.setAttribute("label", label);
        chip.dataset.routineStatusFilter = val;
        chip.selected = state.status === val;
        chip.addEventListener("click", () => {
          state.status = val;
          for (const c of statusChips) c.selected = c.dataset.routineStatusFilter === val;
          fetchRuns(false);
        });
        statusChips.push(chip);
        statusSet.append(chip);
      }

      const rangeSet = document.createElement("md-chip-set");
      rangeSet.className = "routines-range-chips";
      const rangeDefs = [
        ["24h", "24h"],
        ["7d", "7d"],
        ["30d", "30d"],
        ["all", t("routines.range.all", "전체 기간")],
      ];
      const rangeChips = [];
      for (const [val, label] of rangeDefs) {
        const chip = document.createElement("md-filter-chip");
        chip.setAttribute("label", label);
        chip.dataset.routineRangeFilter = val;
        chip.selected = state.range === val;
        chip.addEventListener("click", () => {
          state.range = val;
          for (const c of rangeChips) c.selected = c.dataset.routineRangeFilter === val;
          fetchRuns(false);
        });
        rangeChips.push(chip);
        rangeSet.append(chip);
      }

      chipRow.append(statusSet, rangeSet);
      filters.append(chipRow);
      wrap.append(filters);

      const detailHost = document.createElement("div");
      detailHost.id = "routine-run-detail";
      detailHost.className = "routine-run-detail";
      detailHost.hidden = true;
      wrap.append(detailHost);

      const listHost = document.createElement("div");
      listHost.id = "routine-runs-list";
      listHost.className = "routine-runs-list";
      wrap.append(listHost);

      const pager = document.createElement("div");
      pager.className = "routines-pager";
      const moreBtn = document.createElement("md-outlined-button");
      moreBtn.id = "routine-runs-more";
      moreBtn.textContent = t("routines.loadMore", "이전 실행 더 보기");
      moreBtn.hidden = true;
      moreBtn.addEventListener("click", () => fetchRuns(true));
      pager.append(moreBtn);
      wrap.append(pager);

      function renderDetail(rec) {
        detailHost.replaceChildren();
        if (!rec) {
          detailHost.hidden = true;
          return;
        }
        detailHost.hidden = false;
        const st = routineStatusMeta(rec.status);
        const top = document.createElement("div");
        top.className = "routine-detail-head";
        const idEl = document.createElement("code");
        idEl.className = "routine-run-id";
        idEl.textContent = rec.run_id || "";
        const titleEl = document.createElement("strong");
        titleEl.textContent = rec.routine_title || rec.routine_id || "";
        const badge = document.createElement("span");
        badge.className = "badge " + st.tone;
        badge.textContent = st.label;
        const closeBtn = document.createElement("md-text-button");
        closeBtn.textContent = t("shell.close", "닫기");
        closeBtn.addEventListener("click", () => {
          state.selectedRunId = "";
          state.selectedRunDetail = null;
          const base = state.routineId ? `/routines/${encodeURIComponent(state.routineId)}` : "/routines";
          history.replaceState(null, "", buildAppURL(base));
          renderDetail(null);
          renderRows();
        });
        top.append(idEl, titleEl, badge, closeBtn);
        detailHost.append(top);

        const meta = document.createElement("div");
        meta.className = "routine-detail-meta";
        const trigLabel = rec.trigger === "scheduled" ? t("routines.trigger.scheduled", "정기") : t("routines.trigger.manual", "수동");
        meta.textContent = `${trigLabel} · ${rec.seat_id || "—"} · ${formatRoutineDuration(rec.duration_ms)} · ${rec.started_at || ""}`
          + (rec.tokens_used > 0 ? ` · ${rec.tokens_used.toLocaleString()} tok` : "")
          + (rec.cost_usd > 0 ? ` · $${Number(rec.cost_usd).toFixed(3)}` : "");
        detailHost.append(meta);

        if (rec.summary) {
          const p = document.createElement("p");
          p.className = "routine-detail-summary";
          p.textContent = rec.summary;
          detailHost.append(p);
        }
        if (rec.error) {
          const errP = document.createElement("p");
          errP.className = "routine-detail-error";
          errP.textContent = rec.error;
          detailHost.append(errP);
        }
        if (Array.isArray(rec.artifacts) && rec.artifacts.length > 0) {
          const artRow = document.createElement("div");
          artRow.className = "routine-run-artifacts";
          for (const art of rec.artifacts) {
            const a = document.createElement("a");
            a.className = "routine-artifact-link";
            const href = buildRoutineHubLink(art);
            a.href = buildAppURL(href);
            a.textContent = `${art.uri}@v${art.version}`;
            a.addEventListener("click", (e) => {
              e.preventDefault();
              go(href);
            });
            artRow.append(a);
          }
          detailHost.append(artRow);
        }
      }

      function renderRows() {
        countBadge.textContent = t("routines.countBadge", "{n}건", {n: state.total || state.runs.length});
        moreBtn.hidden = !state.nextCursor;
        listHost.replaceChildren();
        if (!state.runs.length) {
          const empty = document.createElement("div");
          empty.className = "empty";
          empty.textContent = state.loading
            ? t("routines.loading", "실행 이력을 불러오는 중...")
            : t("routines.empty", "조건에 해당하는 루틴 실행 이력이 없습니다.");
          listHost.append(empty);
          return;
        }
        for (const rec of state.runs) {
          const row = document.createElement("article");
          row.className = "routine-run-row" + (state.selectedRunId && rec.run_id === state.selectedRunId ? " is-selected" : "");
          row.dataset.routineRunId = rec.run_id || "";
          row.dataset.routineId = rec.routine_id || "";
          row.dataset.runStatus = rec.status || "";

          const top = document.createElement("div");
          top.className = "routine-run-row-head";

          const idBtn = document.createElement("button");
          idBtn.type = "button";
          idBtn.className = "routine-run-id-btn";
          idBtn.textContent = rec.run_id || "";
          idBtn.addEventListener("click", () => selectRun(rec));

          const title = document.createElement("span");
          title.className = "routine-run-title";
          title.textContent = rec.routine_title || rec.routine_id || "";

          const st = routineStatusMeta(rec.status);
          const stBadge = document.createElement("span");
          stBadge.className = "badge " + st.tone;
          stBadge.textContent = st.label;

          const trigBadge = document.createElement("span");
          trigBadge.className = "badge neutral";
          trigBadge.textContent = rec.trigger === "scheduled" ? t("routines.trigger.scheduled", "정기") : t("routines.trigger.manual", "수동");

          top.append(idBtn, title, stBadge, trigBadge);
          row.append(top);

          const meta = document.createElement("div");
          meta.className = "routine-run-row-meta";
          if (rec.seat_id) {
            const seatLink = document.createElement("a");
            seatLink.className = "routine-seat-link";
            const seatHref = `/companions/${encodeURIComponent(rec.seat_id)}`;
            seatLink.href = buildAppURL(seatHref);
            seatLink.textContent = rec.seat_id;
            seatLink.addEventListener("click", (e) => {
              e.preventDefault();
              go(seatHref);
            });
            meta.append(seatLink);
          }
          const metaText = document.createElement("span");
          metaText.textContent = `· ${formatRoutineDuration(rec.duration_ms)} · ${rec.started_at || ""}`;
          meta.append(metaText);
          row.append(meta);

          if (rec.summary || rec.error) {
            const bodyP = document.createElement("p");
            bodyP.className = rec.error ? "routine-run-error" : "routine-run-summary";
            bodyP.textContent = rec.error || rec.summary;
            row.append(bodyP);
          }

          if (Array.isArray(rec.artifacts) && rec.artifacts.length > 0) {
            const artRow = document.createElement("div");
            artRow.className = "routine-run-artifacts";
            for (const art of rec.artifacts) {
              const a = document.createElement("a");
              a.className = "routine-artifact-link";
              const href = buildRoutineHubLink(art);
              a.href = buildAppURL(href);
              a.textContent = `${art.uri}@v${art.version}`;
              a.addEventListener("click", (e) => {
                e.preventDefault();
                go(href);
              });
              artRow.append(a);
            }
            row.append(artRow);
          }

          listHost.append(row);
        }
      }

      function selectRun(rec) {
        if (!rec || !rec.run_id) return;
        state.selectedRunId = rec.run_id;
        state.selectedRunDetail = rec;
        const target = rec.routine_id
          ? `/routines/${encodeURIComponent(rec.routine_id)}?run=${encodeURIComponent(rec.run_id)}`
          : `/routines?run=${encodeURIComponent(rec.run_id)}`;
        history.replaceState(null, "", buildAppURL(target));
        renderDetail(rec);
        renderRows();
      }

      async function fetchRuns(append) {
        state.loading = true;
        if (!append) renderRows();
        const params = new URLSearchParams();
        params.set("zone", zone || "secure");
        if (workspaceID) params.set("workspace_id", workspaceID);
        if (state.routineId) params.set("routine_id", state.routineId);
        if (state.seatId) params.set("seat_id", state.seatId);
        if (state.status && state.status !== "all") params.set("status", state.status);
        if (state.range && state.range !== "all") params.set("range", state.range);
        if (state.query) params.set("q", state.query);
        if (append && state.nextCursor) params.set("cursor", state.nextCursor);
        params.set("limit", "50");
        try {
          const data = await request(`/api/routines/runs?${params.toString()}`);
          const incoming = Array.isArray(data?.runs) ? data.runs : [];
          state.runs = append ? state.runs.concat(incoming) : incoming;
          state.total = Number(data?.total ?? state.runs.length);
          state.nextCursor = String(data?.next_cursor || "");
          if (Array.isArray(data?.routines)) state.routines = data.routines;
          updateRoutinesPaletteCache({routines: state.routines, runs: state.runs});
        } catch {
          // Keep current view on transient fetch errors.
        } finally {
          state.loading = false;
          renderRows();
        }
      }

      // Resolve deep-linked ?run=RRUN-... either from initial runs or via GET /api/routines/runs/{run_id}
      if (state.selectedRunId) {
        const hit = state.runs.find(r => r.run_id === state.selectedRunId);
        if (hit) {
          state.selectedRunDetail = hit;
          renderDetail(hit);
        } else {
          const wsQ = workspaceID ? `&workspace_id=${encodeURIComponent(workspaceID)}` : "";
          request(`/api/routines/runs/${encodeURIComponent(state.selectedRunId)}?zone=${encodeURIComponent(zone || "secure")}${wsQ}`)
            .then(data => {
              if (data?.run) {
                state.selectedRunDetail = data.run;
                renderDetail(data.run);
              }
            })
            .catch(() => {});
        }
      }
      renderRows();
    });
  });
