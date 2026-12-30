  // CASE-NERV-1251: Pure Companion Workload domain model (zero DOM dependencies).
  // Single Source of Truth shared by /dashboard (16-dashboard.js) and /agents (AgentsWorkloadMatrix.java via WorkloadModel JsInterop).
  const NervWorkloadModel = (() => {
    function scopeKey(z, ws) {
      const zz = String(z || "").trim() || "default";
      const ww = String(ws || "").trim() || "default";
      return zz + "." + ww;
    }

    function sortWorkloads(rows, customOrder) {
      const list = Array.isArray(rows) ? rows : [];
      const rank = new Map();
      if (Array.isArray(customOrder)) {
        for (let i = 0; i < customOrder.length; i++) {
          const sid = String(customOrder[i] || "").trim();
          if (sid && !rank.has(sid)) rank.set(sid, i);
        }
      }
      return [...list].sort((a, b) => {
        const sa = String(a?.seat_id || "");
        const sb = String(b?.seat_id || "");
        const ra = rank.has(sa) ? rank.get(sa) : Number.MAX_SAFE_INTEGER;
        const rb = rank.has(sb) ? rank.get(sb) : Number.MAX_SAFE_INTEGER;
        if (ra !== rb) return ra - rb;
        return sa < sb ? -1 : (sa > sb ? 1 : 0);
      });
    }

    function sortUpcomingItems(items) {
      if (!Array.isArray(items) || items.length < 2) return items;
      return items
        .map((item, idx) => ({ item, idx }))
        .sort((a, b) => {
          const qa = Number(a.item?.queue_position);
          const qb = Number(b.item?.queue_position);
          const hasQa = Number.isFinite(qa) && qa > 0;
          const hasQb = Number.isFinite(qb) && qb > 0;
          if (hasQa !== hasQb) return hasQa ? -1 : 1;
          if (hasQa && hasQb && qa !== qb) return qa - qb;
          const ra = a.item?.kind === "routine" ? 1 : 0;
          const rb = b.item?.kind === "routine" ? 1 : 0;
          if (ra !== rb) return ra - rb;
          return a.idx - b.idx;
        })
        .map(entry => entry.item);
    }

    function deduplicateBuckets(wl) {
      const rawCurrent = Array.isArray(wl?.current_work) ? wl.current_work.filter(x => x && typeof x === "object") : [];
      const rawRecent = Array.isArray(wl?.recent_work) ? wl.recent_work.filter(x => x && typeof x === "object") : [];
      const rawUpcoming = Array.isArray(wl?.upcoming_work) ? wl.upcoming_work.filter(x => x && typeof x === "object") : [];
      const seenCaseIds = new Set();
      const currentItems = [];
      for (const item of rawCurrent) {
        if (item.kind === "case") {
          const cid = String(item.id || "");
          if (cid && seenCaseIds.has(cid)) continue;
          if (cid) seenCaseIds.add(cid);
        }
        currentItems.push(item);
      }
      let removedRecent = 0;
      const recentItems = [];
      for (const item of rawRecent) {
        if (item.kind === "case") {
          const cid = String(item.id || "");
          if (cid && seenCaseIds.has(cid)) { removedRecent++; continue; }
          if (cid) seenCaseIds.add(cid);
        }
        recentItems.push(item);
      }
      let removedUpcoming = 0;
      const upcomingItems = [];
      for (const item of rawUpcoming) {
        if (item.kind === "case") {
          const cid = String(item.id || "");
          if (cid && seenCaseIds.has(cid)) { removedUpcoming++; continue; }
          if (cid) seenCaseIds.add(cid);
        }
        upcomingItems.push(item);
      }
      const sortedUpcomingItems = sortUpcomingItems(upcomingItems);
      const rawRecentTotal = Math.max(rawRecent.length, Number(wl?.recent_total) || 0);
      const rawUpcomingTotal = Math.max(rawUpcoming.length, Number(wl?.upcoming_total) || 0);
      return {
        upcomingItems: sortedUpcomingItems,
        currentItems,
        recentItems,
        upcomingTotal: Math.max(sortedUpcomingItems.length, rawUpcomingTotal - removedUpcoming),
        recentTotal: Math.max(recentItems.length, rawRecentTotal - removedRecent)
      };
    }

    function normalizeOutputSnippet(raw) {
      if (raw == null) return "";
      const s = String(raw).replace(/\r\n?/g, "\n");
      const lines = s.split("\n")
        .map(line => line.trim())
        .filter(line => line && !/^```/.test(line) && !/^---+$/.test(line))
        .map(line => line
          .replace(/^#{1,6}\s+/, "")
          .replace(/^[>*+-]\s+/, "")
          .replace(/`([^`]+)`/g, "$1")
          .replace(/\*\*([^*]+)\*\*/g, "$1")
          .replace(/__([^_]+)__/g, "$1")
          .replace(/\s+/g, " ")
          .trim())
        .filter(Boolean);
      if (!lines.length) return "";
      const tail = lines.slice(-2).join(" · ");
      const compact = tail.replace(/\s+/g, " ").trim();
      return compact.length > 180 ? (compact.slice(0, 179).trimEnd() + "…") : compact;
    }

    function resolveItemOutput(item) {
      if (!item || typeof item !== "object") return "";
      return normalizeOutputSnippet(
        item.latest_output || item.output_preview || item.output_headline || ""
      );
    }

    function attachActiveRunOutputs(workloads, activeRuns) {
      if (!Array.isArray(workloads) || !workloads.length || !Array.isArray(activeRuns) || !activeRuns.length) {
        return workloads;
      }
      const bySeatAndId = new Map();
      const bySeatRuns = new Map();
      for (const run of activeRuns) {
        if (!run || typeof run !== "object") continue;
        const sid = String(run.seat_id || "").trim();
        const rawOut = String(run.latest_output || run.output_headline || "").trim();
        if (!sid || !rawOut) continue;
        if (!bySeatRuns.has(sid)) bySeatRuns.set(sid, []);
        bySeatRuns.get(sid).push(rawOut);
        const cid = String(run.case_id || "").trim();
        const tid = String(run.task_id || "").trim();
        const rid = String(run.run_id || "").trim();
        if (cid) bySeatAndId.set(sid + "|" + cid, rawOut);
        if (tid) {
          bySeatAndId.set(sid + "|" + tid, rawOut);
          if (tid.startsWith("routine:")) bySeatAndId.set(sid + "|" + tid.slice("routine:".length), rawOut);
        }
        if (rid) bySeatAndId.set(sid + "|" + rid, rawOut);
      }
      if (!bySeatRuns.size) return workloads;
      return workloads.map(wl => {
        if (!wl || !Array.isArray(wl.current_work) || !wl.current_work.length) return wl;
        const sid = String(wl.seat_id || "").trim();
        const seatRuns = bySeatRuns.get(sid) || [];
        let changed = false;
        const nextCurrent = wl.current_work.map(it => {
          if (!it || it.latest_output || it.output_preview || it.output_headline) return it;
          const id = String(it.id || "").trim();
          const matched = bySeatAndId.get(sid + "|" + id) || (seatRuns.length === 1 ? seatRuns[0] : "");
          if (!matched) return it;
          changed = true;
          return { ...it, latest_output: matched };
        });
        return changed ? { ...wl, current_work: nextCurrent } : wl;
      });
    }

    function outputSignature(colKey, cellItems) {
      if (colKey !== "running" || !cellItems || !cellItems.length) return "";
      return cellItems.map(it => `${it.id || ""}:${resolveItemOutput(it)}`).join("|");
    }

    function cellSignature(cellItems) {
      if (!cellItems || !cellItems.length) return "";
      return cellItems.map(it => {
        let s = JSON.stringify([it.progress, it.queue_position]) + `${it.kind || ""}:${it.id || ""}@${it.status || ""}~${it.title || ""}|${it.at || ""}`;
        const tt = Number(it.todo_total) || 0;
        if (tt > 0) s += `#${Number(it.todo_current_index) || 0}/${tt}:${it.todo_current_title || ""}`;
        return s;
      }).join(",");
    }

    function cardMode(colKey, item) {
      const st = String(item?.status || "");
      if (colKey === "running") return "running";
      if (colKey === "queued") return "queued";
      return st === "error" ? "error" : "done";
    }

    function compactIsoStamp(iso) {
      const s = String(iso || "").trim();
      if (s.length >= 16 && s[10] === "T") return s.slice(5, 10) + " " + s.slice(11, 16);
      return s;
    }

    // JSON-string bridges for GWT JsInterop (AgentsWorkloadMatrix.java)
    function cardModeByFields(colKey, status, kind) {
      return cardMode(colKey, { status, kind });
    }

    function deduplicateBucketsJson(workloadJson) {
      try {
        const wl = JSON.parse(String(workloadJson || "{}"));
        return JSON.stringify(deduplicateBuckets(wl));
      } catch (_) {
        return JSON.stringify({ upcomingItems: [], currentItems: [], recentItems: [], upcomingTotal: 0, recentTotal: 0 });
      }
    }

    function sortSeatIdsJson(seatIdsJson, customOrderJson) {
      try {
        const ids = JSON.parse(String(seatIdsJson || "[]"));
        const order = JSON.parse(String(customOrderJson || "[]"));
        const rows = (Array.isArray(ids) ? ids : []).map(seat_id => ({ seat_id }));
        return JSON.stringify(sortWorkloads(rows, order).map(r => String(r.seat_id || "")));
      } catch (_) {
        return "[]";
      }
    }

    function cellSignatureJson(itemsJson) {
      try {
        const items = JSON.parse(String(itemsJson || "[]"));
        return cellSignature(Array.isArray(items) ? items : []);
      } catch (_) {
        return "";
      }
    }

    return Object.freeze({
      scopeKey,
      sortWorkloads,
      deduplicateBuckets,
      normalizeOutputSnippet,
      resolveItemOutput,
      attachActiveRunOutputs,
      outputSignature,
      cellSignature,
      cardMode,
      cardModeByFields,
      compactIsoStamp,
      deduplicateBucketsJson,
      sortSeatIdsJson,
      cellSignatureJson
    });
  })();
  if (typeof globalThis !== "undefined") globalThis.NervWorkloadModel = NervWorkloadModel;
