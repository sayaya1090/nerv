  // CASE-NERV-1251: Pure Agent Dock domain model (zero DOM dependencies).
  // Separates stream block normalization, duration/time formatting, markdown stripping, token parsing,
  // todo extraction, and inbox matching from 48-agent-dock-render.js DOM rendering.
  const NervAgentDockModel = (() => {
    function formatElapsedDuration(startedAtIso, nowMs = Date.now()) {
      const startMs = startedAtIso ? Date.parse(startedAtIso) : NaN;
      if (!Number.isFinite(startMs) || startMs <= 0) return "";
      const diffSec = Math.max(0, Math.floor((nowMs - startMs) / 1000));
      if (diffSec < 60) return `${diffSec}s`;
      const min = Math.floor(diffSec / 60);
      const sec = diffSec % 60;
      return `${min}m ${String(sec).padStart(2, "0")}s`;
    }

    function mergeToolBlockItems(blk, parseToolCallLineFn) {
      if (Array.isArray(blk?.items) && blk.items.length > 0) return blk.items;
      const lines = Array.isArray(blk?.lines) ? blk.lines : [];
      const parser = typeof parseToolCallLineFn === "function" ? parseToolCallLineFn : (line => ({ name: String(line || "tool"), status: "done" }));
      const items = [];
      const byCallId = new Map();
      for (const line of lines) {
        const tc = parser(line);
        if (tc.status === "done" || tc.status === "fail") {
          let target = null;
          if (tc.callId && byCallId.has(tc.callId)) {
            target = byCallId.get(tc.callId);
            byCallId.delete(tc.callId);
          } else if (tc.name) {
            const low = tc.name.toLowerCase();
            for (let i = items.length - 1; i >= 0; i--) {
              if (items[i].status === "running" && items[i].name && items[i].name.toLowerCase() === low) {
                target = items[i];
                if (target.callId) byCallId.delete(target.callId);
                break;
              }
            }
          }
          if (target) {
            target.status = tc.status;
            target.failed = tc.failed;
            if (tc.out) target.out = tc.out;
            if (tc.duration) target.duration = tc.duration;
            continue;
          }
        }
        if (!tc.name) tc.name = tc.callId || "tool";
        items.push(tc);
        if (tc.status === "running" && tc.callId) byCallId.set(tc.callId, tc);
      }
      return items;
    }

    function normalizeActivityBlocks(blocks, { isLive = false, cancelled = false, parseToolCallLine } = {}) {
      if (!Array.isArray(blocks) || blocks.length === 0) return [];
      const out = [];
      const allTools = [];
      const runningByCallId = new Map();
      const finishTools = ({ onlyNoCallId = false } = {}) => {
        for (const tc of allTools) {
          if (tc.status !== "running") continue;
          if (onlyNoCallId && tc.callId) continue;
          tc.status = "done";
          tc.running = false;
          if (tc.callId) runningByCallId.delete(tc.callId);
        }
      };
      const finishCompactions = () => {
        for (const b of out) {
          if (b.kind === "compaction" && b.active) b.active = false;
        }
      };

      for (const blk of blocks) {
        if (!blk || !blk.kind) continue;
        if (blk.kind === "tool") {
          finishCompactions();
          const rawItems = Array.isArray(blk.items) && blk.items.length > 0
            ? blk.items.map(it => ({ ...it }))
            : mergeToolBlockItems(blk, parseToolCallLine).map(it => ({ ...it }));
          const kept = [];
          for (const tc of rawItems) {
            const st = tc.status || (tc.failed ? "fail" : (tc.running ? "running" : "done"));
            tc.status = st;
            tc.failed = st === "fail" || Boolean(tc.failed);
            if (st === "done" || st === "fail") {
              let target = null;
              if (tc.callId && runningByCallId.has(tc.callId)) {
                target = runningByCallId.get(tc.callId);
                runningByCallId.delete(tc.callId);
              } else if (tc.name) {
                const low = String(tc.name).toLowerCase();
                for (let i = allTools.length - 1; i >= 0; i--) {
                  const cand = allTools[i];
                  if (cand.status === "running" && cand.name && String(cand.name).toLowerCase() === low) {
                    target = cand;
                    if (cand.callId) runningByCallId.delete(cand.callId);
                    break;
                  }
                }
              }
              if (target) {
                target.status = st;
                target.failed = tc.failed;
                target.running = false;
                if (tc.out) target.out = tc.out;
                if (tc.duration) target.duration = tc.duration;
                if (!target.name && tc.name) target.name = tc.name;
                continue;
              }
            }
            if (!tc.name) tc.name = tc.callId || "tool";
            tc.running = st === "running";
            kept.push(tc);
            allTools.push(tc);
            if (st === "running" && tc.callId) {
              runningByCallId.set(tc.callId, tc);
            }
          }
          if (kept.length > 0) {
            out.push({ ...blk, items: kept });
          }
        } else if (blk.kind === "subagent") {
          finishCompactions();
          const st = blk.status || "done";
          const role = blk.role || "subagent";
          const detail = blk.detail || "";
          if (st === "done" || st === "fail") {
            const wantRole = role.toLowerCase();
            let matched = null;
            let runningCount = 0;
            let lastRunning = null;
            for (let i = out.length - 1; i >= 0; i--) {
              const b = out[i];
              if (b.kind !== "subagent" || b.status !== "running") continue;
              runningCount++;
              if (!lastRunning) lastRunning = b;
              if (!matched && b.role && b.role.toLowerCase() === wantRole) matched = b;
            }
            const target = matched || ((wantRole === "subagent" || runningCount === 1) ? lastRunning : null);
            if (target) {
              target.status = st;
              if (detail) target.detail = detail;
              if ((!target.role || target.role === "subagent") && role) target.role = role;
              continue;
            }
          }
          out.push({ kind: "subagent", status: st, role, detail });
        } else if (blk.kind === "compaction") {
          if (blk.active) {
            finishCompactions();
            out.push({ kind: "compaction", active: true, detail: blk.detail || "", cancelled: false });
          } else {
            let merged = false;
            for (let i = out.length - 1; i >= 0; i--) {
              if (out[i].kind === "compaction" && out[i].active) {
                out[i].active = false;
                if (blk.detail) out[i].detail = blk.detail;
                merged = true;
                break;
              }
            }
            finishCompactions();
            if (!merged) out.push({ kind: "compaction", active: false, detail: blk.detail || "", cancelled: false });
          }
        } else if (blk.kind === "thinking") {
          finishCompactions();
          finishTools({ onlyNoCallId: true });
          if (blk.text) out.push({ ...blk });
        } else if (blk.kind === "text") {
          if (blk.text && String(blk.text).trim()) {
            finishCompactions();
            finishTools({ onlyNoCallId: false });
          }
          if (blk.text) out.push({ ...blk });
        } else {
          finishCompactions();
          out.push({ ...blk });
        }
      }

      for (const tc of allTools) {
        if (tc.status === "running") {
          if (!isLive) {
            tc.status = cancelled ? "cancelled" : "done";
            tc.cancelled = Boolean(cancelled);
            tc.running = false;
          } else {
            tc.running = true;
            tc.cancelled = false;
          }
        } else {
          tc.running = false;
          tc.cancelled = tc.status === "cancelled";
        }
      }
      for (const b of out) {
        if (b.kind === "subagent" && b.status === "running" && !isLive) {
          b.status = cancelled ? "cancelled" : "done";
        } else if (b.kind === "compaction" && b.active && !isLive) {
          b.active = false;
          if (cancelled) b.cancelled = true;
        }
      }
      return out;
    }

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

    function resolveCompactionContextLimit(seat) {
      if (!seat || typeof seat !== "object") return 0;
      const explicit = Number(seat.context_tokens || seat.context_window || 0);
      if (explicit > 0) return explicit;
      const model = String(seat.model || "").toLowerCase();
      if (!model) return 0;
      if (model.includes("gemini")) return 1000000;
      if (model.includes("claude") || model.includes("gpt-5") || model.includes("codex") || model.includes("o3") || model.includes("o4")) return 200000;
      if (model.includes("gpt-4") || model.includes("qwen") || model.includes("deepseek")) return 128000;
      return 0;
    }

    function formatDockMessageTime(rawIso, now = new Date()) {
      const raw = String(rawIso || "").trim();
      if (!raw) return { label: "", title: "", iso: "" };
      const d = new Date(raw);
      if (Number.isNaN(d.getTime())) return { label: "", title: "", iso: "" };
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

    function normalizeStageStepStatus(raw) {
      const s = String(raw || "").trim().toLowerCase();
      if (s === "done" || s === "completed" || s === "passed") return "done";
      if (s === "running" || s === "in_progress" || s === "active") return "running";
      if (s === "failed" || s === "error" || s === "blocked" || s === "alert") return "failed";
      return "waiting";
    }

    function extractTodosFromStreamOutput(rawOutput) {
      if (!rawOutput) return [];
      const lines = String(rawOutput).split("\n");
      for (let i = lines.length - 1; i >= 0; i--) {
        const ln = lines[i].trim();
        if (!ln.startsWith("{") || !ln.endsWith("}")) continue;
        if (!ln.includes('"todos"') && !ln.includes('"plan"')) continue;
        try {
          const obj = JSON.parse(ln);
          const list = Array.isArray(obj?.todos) ? obj.todos : (Array.isArray(obj?.plan) ? obj.plan : null);
          if (list && list.length > 0) return list;
        } catch {}
      }
      return [];
    }

    function shortFolderLabel(rawPath) {
      const clean = String(rawPath || "").trim().replace(/\/+$/, "");
      if (!clean) return "";
      const parts = clean.split("/").filter(Boolean);
      if (parts.length <= 2) return clean;
      return "…/" + parts.slice(-2).join("/");
    }

    function findMatchingPendingInboxItems(payloadText, seatId, focusedCaseId, activeCaseRuns) {
      if (!payloadText) return [];
      let data = null;
      try { data = JSON.parse(payloadText); } catch { return []; }
      const items = Array.isArray(data?.items) ? data.items.filter(it => it && !it.resolved) : [];
      if (!items.length) return [];
      const assignees = data?.assignees || {};
      const caseSeats = data?.case_seats || {};
      const activeCaseIds = new Set();
      if (focusedCaseId) activeCaseIds.add(focusedCaseId);
      for (const r of (activeCaseRuns || [])) {
        if (r && r.case_id && (!seatId || r.seat_id === seatId)) activeCaseIds.add(r.case_id);
      }
      return items.filter(it => {
        const cid = String(it.case_id || "");
        const did = String(it.decision_id || "");
        if (cid && activeCaseIds.has(cid)) return true;
        if (seatId) {
          const assigned = String(assignees[did] || caseSeats[cid] || it.seat_id || "");
          if (assigned && assigned === seatId) return true;
        }
        return false;
      });
    }

    return Object.freeze({
      formatElapsedDuration,
      mergeToolBlockItems,
      normalizeActivityBlocks,
      parseCompactTok,
      resolveCompactionContextLimit,
      formatDockMessageTime,
      stripMarkdownToPlainText,
      normalizeStageStepStatus,
      extractTodosFromStreamOutput,
      shortFolderLabel,
      findMatchingPendingInboxItems
    });
  })();
  if (typeof globalThis !== "undefined") globalThis.NervAgentDockModel = NervAgentDockModel;
