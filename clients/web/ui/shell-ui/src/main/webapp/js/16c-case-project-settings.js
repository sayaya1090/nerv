  // CASE-NERV-1336: Case-scoped Project Settings Admin Delegation, Diff, Approval & Restore UI
  const CPS_ALL_FIELDS = [
    "stages",
    "order",
    "dependencies",
    "milestones",
    "scripts",
    "workflows",
    "release_policy",
    "back_merge"
  ];

  function cpsT(key, fallback, vars) {
    if (typeof t === "function") {
      const resolved = t(key, fallback, vars);
      if (resolved && resolved !== key) return resolved;
    }
    let out = String(fallback || key || "");
    if (vars && typeof vars === "object") {
      for (const [k, v] of Object.entries(vars)) {
        out = out.replaceAll("{" + k + "}", String(v ?? ""));
      }
    }
    return out;
  }

  function cpsFieldLabel(field) {
    const map = {
      stages: cpsT("cps.field.stages", "Stages"),
      order: cpsT("cps.field.order", "Stage Order"),
      dependencies: cpsT("cps.field.dependencies", "Upstream Dependencies"),
      milestones: cpsT("cps.field.milestones", "Milestones"),
      scripts: cpsT("cps.field.scripts", "Scripts"),
      workflows: cpsT("cps.field.workflows", "Workflows"),
      release_policy: cpsT("cps.field.release_policy", "Release Branch Policy"),
      back_merge: cpsT("cps.field.back_merge", "Back-merge Policy")
    };
    return map[field] || String(field || "");
  }

  function cpsActionLabel(action) {
    const map = {
      grant: cpsT("cps.action.grant", "Granted"),
      revoke: cpsT("cps.action.revoke", "Revoked"),
      preview: cpsT("cps.action.preview", "Proposed"),
      approve: cpsT("cps.action.approve", "Approved"),
      reject: cpsT("cps.action.reject", "Rejected"),
      apply: cpsT("cps.action.apply", "Applied"),
      restore: cpsT("cps.action.restore", "Restore Preview")
    };
    return map[String(action || "").toLowerCase()] || String(action || "");
  }

  function cpsEscapeScope(opts) {
    const z = String(opts?.zone ?? (typeof zone === "string" ? zone : "secure")).trim();
    const ws = String(opts?.workspaceId ?? (typeof workspaceID === "string" ? workspaceID : "")).trim();
    return { zone: z, workspaceId: ws };
  }

  function buildProjectSettingsUrl(caseId, opts) {
    const { zone: z, workspaceId: ws } = cpsEscapeScope(opts);
    const params = new URLSearchParams();
    params.set("zone", z || "secure");
    if (ws) params.set("workspace_id", ws);
    return "/api/cases/" + encodeURIComponent(String(caseId || "")) + "/project-settings?" + params.toString();
  }

  function cpsMilestoneKey(m, idx) {
    return String(m?.milestone_id || ("#" + idx));
  }

  function cpsFormatMilestone(m) {
    if (!m || typeof m !== "object") return "";
    const parts = [m.title || m.milestone_id || ""];
    if (m.mode) parts.push("[" + m.mode + "]");
    if (m.script) parts.push("script: " + m.script);
    if (m.workflow) parts.push("workflow: " + m.workflow);
    return parts.filter(Boolean).join(" · ");
  }

  function diffMilestones(beforeList, afterList) {
    const bArr = Array.isArray(beforeList) ? beforeList : [];
    const aArr = Array.isArray(afterList) ? afterList : [];
    const bMap = new Map(bArr.map((m, i) => [cpsMilestoneKey(m, i), m]));
    const aMap = new Map(aArr.map((m, i) => [cpsMilestoneKey(m, i), m]));
    const seen = new Set();
    const out = [];
    for (const key of [...bMap.keys(), ...aMap.keys()]) {
      if (seen.has(key)) continue;
      seen.add(key);
      const b = bMap.get(key);
      const a = aMap.get(key);
      if (!b && a) {
        out.push({ id: key, status: "added", before: "", after: cpsFormatMilestone(a) });
      } else if (b && !a) {
        out.push({ id: key, status: "removed", before: cpsFormatMilestone(b), after: "" });
      } else if (b && a) {
        const bs = cpsFormatMilestone(b);
        const as = cpsFormatMilestone(a);
        if (bs !== as) {
          out.push({ id: key, status: "changed", before: bs, after: as });
        }
      }
    }
    return out;
  }

  function diffStages(beforeStages, afterStages) {
    const bList = Array.isArray(beforeStages) ? beforeStages : [];
    const aList = Array.isArray(afterStages) ? afterStages : [];
    const bMap = new Map();
    const aMap = new Map();
    bList.forEach((s, i) => { if (s && s.id) bMap.set(String(s.id), { stage: s, index: i }); });
    aList.forEach((s, i) => { if (s && s.id) aMap.set(String(s.id), { stage: s, index: i }); });

    const seen = new Set();
    const orderedIds = [];
    for (const s of aList) { if (s && s.id && !seen.has(String(s.id))) { seen.add(String(s.id)); orderedIds.push(String(s.id)); } }
    for (const s of bList) { if (s && s.id && !seen.has(String(s.id))) { seen.add(String(s.id)); orderedIds.push(String(s.id)); } }

    const entries = [];
    for (const id of orderedIds) {
      const bEntry = bMap.get(id);
      const aEntry = aMap.get(id);
      if (!bEntry && aEntry) {
        entries.push({
          id,
          name: aEntry.stage.name || id,
          status: "added",
          changes: [{
            field: "stage",
            before: "",
            after: [
              aEntry.stage.name || id,
              aEntry.stage.repo_id ? ("repo: " + aEntry.stage.repo_id) : "",
              (aEntry.stage.upstream_targets || []).length ? ("upstream: " + aEntry.stage.upstream_targets.join(", ")) : "",
              aEntry.stage.release_branch_prefix ? ("branch: " + aEntry.stage.release_branch_prefix) : "",
              aEntry.stage.back_merge_mode ? ("back_merge: " + aEntry.stage.back_merge_mode) : ""
            ].filter(Boolean).join(" · ")
          }],
          milestoneDiffs: diffMilestones([], aEntry.stage.milestones)
        });
        continue;
      }
      if (bEntry && !aEntry) {
        entries.push({
          id,
          name: bEntry.stage.name || id,
          status: "removed",
          changes: [{
            field: "stage",
            before: [
              bEntry.stage.name || id,
              bEntry.stage.repo_id ? ("repo: " + bEntry.stage.repo_id) : "",
              (bEntry.stage.upstream_targets || []).length ? ("upstream: " + bEntry.stage.upstream_targets.join(", ")) : ""
            ].filter(Boolean).join(" · "),
            after: ""
          }],
          milestoneDiffs: diffMilestones(bEntry.stage.milestones, [])
        });
        continue;
      }
      const b = bEntry.stage;
      const a = aEntry.stage;
      const changes = [];
      if (bEntry.index !== aEntry.index) {
        changes.push({ field: "order", before: "#" + (bEntry.index + 1), after: "#" + (aEntry.index + 1) });
      }
      if (String(b.name || "") !== String(a.name || "")) {
        changes.push({ field: "name", before: String(b.name || ""), after: String(a.name || "") });
      }
      if (String(b.repo_id || "") !== String(a.repo_id || "")) {
        changes.push({ field: "repo_id", before: String(b.repo_id || ""), after: String(a.repo_id || "") });
      }
      const bUp = (Array.isArray(b.upstream_targets) ? b.upstream_targets : []).join(", ");
      const aUp = (Array.isArray(a.upstream_targets) ? a.upstream_targets : []).join(", ");
      if (bUp !== aUp) {
        changes.push({ field: "dependencies", before: bUp || "—", after: aUp || "—" });
      }
      if (String(b.release_branch_prefix || "") !== String(a.release_branch_prefix || "")) {
        changes.push({
          field: "release_policy",
          before: String(b.release_branch_prefix || "—"),
          after: String(a.release_branch_prefix || "—")
        });
      }
      if (String(b.back_merge_mode || "") !== String(a.back_merge_mode || "")) {
        changes.push({
          field: "back_merge",
          before: String(b.back_merge_mode || "—"),
          after: String(a.back_merge_mode || "—")
        });
      }
      const milestoneDiffs = diffMilestones(b.milestones, a.milestones);
      const status = (changes.length > 0 || milestoneDiffs.length > 0) ? "changed" : "unchanged";
      entries.push({
        id,
        name: a.name || b.name || id,
        status,
        changes,
        milestoneDiffs
      });
    }
    return entries;
  }

  function normalizeProjectSettingsPayload(raw) {
    const data = raw && typeof raw === "object" ? raw : {};
    return {
      case_id: String(data.case_id || ""),
      workspace_id: String(data.workspace_id || ""),
      project_id: String(data.project_id || ""),
      revision: String(data.revision || ""),
      fields: Array.isArray(data.fields) ? data.fields.map(String) : [],
      allowed_fields: Array.isArray(data.allowed_fields) && data.allowed_fields.length
        ? data.allowed_fields.map(String)
        : CPS_ALL_FIELDS.slice(),
      stages: Array.isArray(data.stages) ? data.stages : [],
      active_releases: Array.isArray(data.active_releases) ? data.active_releases.map(String) : [],
      effective: String(data.effective || "next_release"),
      pending: data.pending && typeof data.pending === "object" && data.pending.id ? data.pending : null,
      history: Array.isArray(data.history) ? data.history : []
    };
  }

  function cpsEl(parent, tag, text, cls) {
    const el = document.createElement(tag);
    if (cls) el.className = cls;
    if (text != null && text !== "") el.textContent = String(text);
    if (parent) parent.appendChild(el);
    return el;
  }

  async function cpsFetchJson(url, opts) {
    const fetcher = typeof opts?.fetcher === "function"
      ? opts.fetcher
      : (typeof request === "function"
        ? async (u, init) => {
          const data = await request(u, init);
          return { ok: true, status: 200, data };
        }
        : async (u, init) => {
          const res = await fetch(u, init);
          let data = null;
          try { data = await res.json(); } catch (_) {}
          return { ok: res.ok, status: res.status, data };
        });
    try {
      return await fetcher(url, opts?.init);
    } catch (err) {
      const status = Number(err?.status || err?.statusCode || 0);
      return { ok: false, status, error: err?.message || String(err || ""), data: err?.body || err?.data || null };
    }
  }

  function mountCaseProjectSettings(container, caseId, opts) {
    if (!container || !caseId) return null;
    const scope = cpsEscapeScope(opts);
    if (scope.zone && scope.zone !== "secure") {
      container.hidden = true;
      container.replaceChildren();
      return { reload: async () => {}, destroy: () => {} };
    }
    if (typeof opts?.canManage === "boolean" && !opts.canManage) {
      container.hidden = true;
      container.replaceChildren();
      return { reload: async () => {}, destroy: () => {} };
    }

    let destroyed = false;
    let state = {
      loading: true,
      busy: false,
      hidden: false,
      error: "",
      notice: "",
      data: null,
      selectedFields: new Set(),
      grantReason: "",
      decisionReason: "",
      restoreReason: ""
    };

    const url = () => buildProjectSettingsUrl(caseId, opts);

    async function load(noticeAfterReload) {
      if (destroyed) return;
      state.loading = true;
      state.error = "";
      render();
      const res = await cpsFetchJson(url(), { fetcher: opts?.fetcher });
      if (destroyed) return;
      state.loading = false;
      if (res.status === 403 || res.status === 404) {
        state.hidden = true;
        state.data = null;
        container.hidden = true;
        container.replaceChildren();
        return;
      }
      if (!res.ok) {
        state.error = res.error || cpsT("cps.err.load", "Failed to load project settings delegation.");
        render();
        return;
      }
      state.hidden = false;
      container.hidden = false;
      state.data = normalizeProjectSettingsPayload(res.data);
      state.selectedFields = new Set(state.data.fields);
      if (noticeAfterReload) state.notice = noticeAfterReload;
      render();
    }

    async function submitAction(payload, successMsg) {
      if (destroyed || state.busy || !state.data) return;
      if (!payload.reason) {
        state.error = cpsT("cps.err.reasonRequired", "Please enter a reason.");
        render();
        return;
      }
      state.busy = true;
      state.error = "";
      state.notice = "";
      render();
      const body = Object.assign({ expected_revision: state.data.revision }, payload);
      const res = await cpsFetchJson(url(), {
        fetcher: opts?.fetcher,
        init: {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(body)
        }
      });
      if (destroyed) return;
      state.busy = false;
      if (res.status === 403 || res.status === 404) {
        state.hidden = true;
        state.data = null;
        container.hidden = true;
        container.replaceChildren();
        return;
      }
      if (res.status === 409) {
        await load(cpsT(
          "cps.err.conflict",
          "Another change was applied first. Reloaded the latest state; please review before retrying."
        ));
        return;
      }
      if (!res.ok) {
        state.error = (res.data && (res.data.error || res.data.message)) || res.error ||
          cpsT("cps.err.action", "Failed to process request.");
        render();
        return;
      }
      state.data = normalizeProjectSettingsPayload(res.data);
      state.selectedFields = new Set(state.data.fields);
      state.notice = successMsg || "";
      if (payload.action === "grant" || payload.action === "revoke") state.grantReason = "";
      if (payload.action === "approve" || payload.action === "reject" || payload.action === "apply") state.decisionReason = "";
      if (payload.action === "restore") state.restoreReason = "";
      render();
    }

    function render() {
      if (destroyed || state.hidden) return;
      container.replaceChildren();
      const root = cpsEl(container, "section", "", "cps-panel");
      root.setAttribute("aria-label", cpsT("cps.title", "Project Settings Delegation"));
      root.dataset.caseId = String(caseId);

      // Header
      const head = cpsEl(root, "div", "", "cps-head");
      const titleGroup = cpsEl(head, "div", "", "cps-title-group");
      cpsEl(titleGroup, "h3", cpsT("cps.title", "Project Settings Delegation"), "cps-title");
      if (state.data) {
        const meta = cpsEl(titleGroup, "div", "", "cps-meta-row");
        if (state.data.project_id) {
          cpsEl(meta, "span", cpsT("cps.project", "Project: {id}", { id: state.data.project_id }), "cps-chip");
        }
        if (state.data.revision) {
          cpsEl(meta, "span", "rev " + state.data.revision, "cps-chip cps-chip-mono");
        }
        cpsEl(meta, "span", state.data.fields.length > 0
          ? cpsT("cps.delegatedCount", "Delegated ({count} fields)", { count: state.data.fields.length })
          : cpsT("cps.notDelegated", "Not delegated"),
          "cps-chip " + (state.data.fields.length > 0 ? "is-active" : "is-muted")
        );
      }
      const reloadBtn = cpsEl(head, "button", cpsT("cps.reload", "Refresh"), "cps-btn cps-btn-ghost");
      reloadBtn.type = "button";
      reloadBtn.disabled = state.loading || state.busy;
      reloadBtn.addEventListener("click", () => load(""));

      if (state.notice) {
        const noticeEl = cpsEl(root, "div", state.notice, "cps-banner is-notice");
        noticeEl.setAttribute("role", "status");
      }
      if (state.error) {
        const errEl = cpsEl(root, "div", state.error, "cps-banner is-error");
        errEl.setAttribute("role", "alert");
      }

      if (state.loading && !state.data) {
        const loadingEl = cpsEl(root, "p", cpsT("cps.loading", "Loading project settings delegation…"), "cps-empty");
        loadingEl.setAttribute("role", "status");
        return;
      }
      if (!state.data) {
        const retryWrap = cpsEl(root, "div", "", "cps-empty-wrap");
        cpsEl(retryWrap, "p", cpsT("cps.empty", "No project settings data available."), "cps-empty");
        return;
      }

      const d = state.data;

      // 1. Impact Banner (effective: next_release & active_releases)
      const impact = cpsEl(root, "div", "", "cps-impact");
      cpsEl(impact, "strong", cpsT("cps.impactTitle", "Effective Scope & Impact"), "cps-impact-title");
      const effText = d.effective === "next_release"
        ? cpsT("cps.effectiveNext", "Approved changes take effect starting with the next release.")
        : cpsT("cps.effectiveCustom", "Effective: {eff}", { eff: d.effective });
      cpsEl(impact, "p", effText, "cps-impact-desc");
      if (d.active_releases.length > 0) {
        const relRow = cpsEl(impact, "div", "", "cps-active-releases");
        cpsEl(relRow, "span", cpsT("cps.activeReleases", "Active releases (unaffected):"), "cps-active-label");
        for (const relId of d.active_releases) {
          cpsEl(relRow, "span", relId, "cps-chip cps-chip-mono");
        }
      } else {
        cpsEl(impact, "p", cpsT("cps.noActiveReleases", "No active releases in progress."), "cps-impact-sub");
      }

      // 2. Delegation Grant / Revoke Section
      const delSec = cpsEl(root, "div", "", "cps-section");
      cpsEl(delSec, "h4", cpsT("cps.delegationTitle", "Delegated Fields for Agent"), "cps-section-title");
      const fieldGrid = cpsEl(delSec, "div", "", "cps-field-grid");
      for (const f of d.allowed_fields) {
        const lbl = cpsEl(fieldGrid, "label", "", "cps-field-option");
        const cb = document.createElement("input");
        cb.type = "checkbox";
        cb.value = f;
        cb.checked = state.selectedFields.has(f);
        cb.disabled = state.busy;
        cb.setAttribute("data-cps-field", f);
        cb.addEventListener("change", () => {
          if (cb.checked) state.selectedFields.add(f);
          else state.selectedFields.delete(f);
        });
        lbl.appendChild(cb);
        cpsEl(lbl, "span", cpsFieldLabel(f), "cps-field-label");
      }

      const grantControls = cpsEl(delSec, "div", "", "cps-action-bar");
      const grantReasonInput = document.createElement("input");
      grantReasonInput.type = "text";
      grantReasonInput.className = "cps-reason-input";
      grantReasonInput.value = state.grantReason;
      grantReasonInput.disabled = state.busy;
      grantReasonInput.placeholder = cpsT("cps.grantReasonPlaceholder", "Enter reason for delegation or revocation");
      grantReasonInput.setAttribute("aria-label", cpsT("cps.grantReasonLabel", "Delegation reason"));
      grantReasonInput.setAttribute("data-cps-input", "grant-reason");
      grantReasonInput.addEventListener("input", () => { state.grantReason = grantReasonInput.value; });
      grantControls.appendChild(grantReasonInput);

      const grantBtn = cpsEl(grantControls, "button", cpsT("cps.grantBtn", "Save Delegation"), "cps-btn cps-btn-primary");
      grantBtn.type = "button";
      grantBtn.disabled = state.busy;
      grantBtn.setAttribute("data-cps-action", "grant");
      grantBtn.addEventListener("click", () => {
        const selected = Array.from(state.selectedFields);
        if (selected.length === 0) {
          state.error = cpsT("cps.err.selectFields", "Select at least one field to delegate.");
          render();
          return;
        }
        submitAction(
          { action: "grant", fields: selected, reason: state.grantReason.trim() },
          cpsT("cps.msg.granted", "Saved project settings delegation.")
        );
      });

      if (d.fields.length > 0) {
        const revokeBtn = cpsEl(grantControls, "button", cpsT("cps.revokeBtn", "Revoke Delegation"), "cps-btn cps-btn-danger");
        revokeBtn.type = "button";
        revokeBtn.disabled = state.busy;
        revokeBtn.setAttribute("data-cps-action", "revoke");
        revokeBtn.addEventListener("click", () => {
          submitAction(
            { action: "revoke", reason: state.grantReason.trim() },
            cpsT("cps.msg.revoked", "Revoked project settings delegation.")
          );
        });
      }

      // 3. Pending Proposal Diff & Approve / Reject / Apply
      const pendSec = cpsEl(root, "div", "", "cps-section");
      cpsEl(pendSec, "h4", cpsT("cps.pendingTitle", "Pending Change Proposal"), "cps-section-title");
      if (!d.pending) {
        cpsEl(pendSec, "p", cpsT("cps.noPending", "No pending project settings proposals."), "cps-empty");
      } else {
        const p = d.pending;
        const pHead = cpsEl(pendSec, "div", "", "cps-pending-head");
        cpsEl(pHead, "span", p.id, "cps-chip cps-chip-mono");
        cpsEl(pHead, "span", p.approval_required && !p.approver
          ? cpsT("cps.approvalRequired", "Admin approval required")
          : cpsT("cps.readyToApply", "Ready to apply"),
          "cps-chip " + (p.approval_required && !p.approver ? "is-warn" : "is-active")
        );
        if (p.stale) {
          cpsEl(pendSec, "p", cpsT("cps.err.stale", "Settings changed. Submit a new preview."), "cps-banner is-error");
        }
        if (p.reason) {
          cpsEl(pendSec, "p", cpsT("cps.proposalReason", "Proposal reason: {reason}", { reason: p.reason }), "cps-proposal-reason");
        }

        // Diff table / list
        const diffs = diffStages(p.before, p.after);
        const diffList = cpsEl(pendSec, "div", "", "cps-diff-list");
        diffList.setAttribute("data-cps-diff", "true");
        if (diffs.length === 0) {
          cpsEl(diffList, "p", cpsT("cps.noStageDiff", "No stage configuration changes"), "cps-empty");
        } else {
          for (const entry of diffs) {
            const card = cpsEl(diffList, "div", "", "cps-diff-card is-" + entry.status);
            card.setAttribute("data-diff-stage", entry.id);
            card.setAttribute("data-diff-status", entry.status);
            const cHead = cpsEl(card, "div", "", "cps-diff-card-head");
            cpsEl(cHead, "strong", entry.name + " (" + entry.id + ")", "cps-diff-stage-name");
            const badgeText = entry.status === "added"
              ? cpsT("cps.diff.added", "Added")
              : entry.status === "removed"
                ? cpsT("cps.diff.removed", "Removed")
                : entry.status === "changed"
                  ? cpsT("cps.diff.changed", "Changed")
                  : cpsT("cps.diff.unchanged", "Unchanged");
            cpsEl(cHead, "span", badgeText, "cps-diff-badge is-" + entry.status);

            if (entry.changes.length > 0) {
              const ul = cpsEl(card, "ul", "", "cps-diff-rows");
              for (const ch of entry.changes) {
                const li = cpsEl(ul, "li", "", "cps-diff-row");
                cpsEl(li, "span", cpsFieldLabel(ch.field), "cps-diff-key");
                if (ch.before) cpsEl(li, "del", ch.before, "cps-diff-before");
                if (ch.before && ch.after) cpsEl(li, "span", "→", "cps-diff-arrow");
                if (ch.after) cpsEl(li, "ins", ch.after, "cps-diff-after");
              }
            }
            if (entry.milestoneDiffs.length > 0) {
              const msBox = cpsEl(card, "div", "", "cps-diff-milestones");
              cpsEl(msBox, "div", cpsT("cps.diff.milestones", "Milestone Changes"), "cps-diff-subhead");
              const ul = cpsEl(msBox, "ul", "", "cps-diff-rows");
              for (const m of entry.milestoneDiffs) {
                const li = cpsEl(ul, "li", "", "cps-diff-row is-" + m.status);
                cpsEl(li, "span", m.id, "cps-diff-key");
                if (m.before) cpsEl(li, "del", m.before, "cps-diff-before");
                if (m.before && m.after) cpsEl(li, "span", "→", "cps-diff-arrow");
                if (m.after) cpsEl(li, "ins", m.after, "cps-diff-after");
              }
            }
          }
        }

        // Decision controls (approve / reject / apply)
        const decControls = cpsEl(pendSec, "div", "", "cps-action-bar");
        const decReasonInput = document.createElement("input");
        decReasonInput.type = "text";
        decReasonInput.className = "cps-reason-input";
        decReasonInput.value = state.decisionReason;
        decReasonInput.disabled = state.busy;
        decReasonInput.placeholder = cpsT("cps.decisionReasonPlaceholder", "Enter approval, rejection, or apply reason");
        decReasonInput.setAttribute("aria-label", cpsT("cps.decisionReasonLabel", "Decision reason"));
        decReasonInput.setAttribute("data-cps-input", "decision-reason");
        decReasonInput.addEventListener("input", () => { state.decisionReason = decReasonInput.value; });
        decControls.appendChild(decReasonInput);

        if (p.approval_required && !p.approver) {
          const approveBtn = cpsEl(decControls, "button", cpsT("cps.approveBtn", "Approve"), "cps-btn cps-btn-primary");
          approveBtn.type = "button";
          approveBtn.disabled = state.busy || Boolean(p.stale);
          approveBtn.setAttribute("data-cps-action", "approve");
          approveBtn.addEventListener("click", () => {
            if (!state.decisionReason.trim()) {
              state.error = cpsT("cps.err.reasonRequired", "Please enter a reason.");
              render();
              return;
            }
            submitAction(
              { action: "approve", proposal_id: p.id, reason: state.decisionReason.trim() },
              cpsT("cps.msg.approved", "Approved the proposal.")
            );
          });
        } else {
          const applyBtn = cpsEl(decControls, "button", cpsT("cps.applyBtn", "Apply"), "cps-btn cps-btn-primary");
          applyBtn.type = "button";
          applyBtn.disabled = state.busy || Boolean(p.stale);
          applyBtn.setAttribute("data-cps-action", "apply");
          applyBtn.addEventListener("click", () => {
            submitAction(
              { action: "apply", proposal_id: p.id, reason: state.decisionReason.trim() },
              cpsT("cps.msg.applied", "Applied the proposal.")
            );
          });
        }

        const rejectBtn = cpsEl(decControls, "button", cpsT("cps.rejectBtn", "Reject"), "cps-btn cps-btn-danger");
        rejectBtn.type = "button";
        rejectBtn.disabled = state.busy;
        rejectBtn.setAttribute("data-cps-action", "reject");
        rejectBtn.addEventListener("click", () => {
          if (!state.decisionReason.trim()) {
            state.error = cpsT("cps.err.reasonRequired", "Please enter a reason.");
            render();
            return;
          }
          submitAction(
            { action: "reject", proposal_id: p.id, reason: state.decisionReason.trim() },
            cpsT("cps.msg.rejected", "Rejected the proposal.")
          );
        });
      }

      // 4. History & Restore Preview
      const histSec = cpsEl(root, "div", "", "cps-section");
      cpsEl(histSec, "h4", cpsT("cps.historyTitle", "Change History & Restore"), "cps-section-title");
      if (d.history.length === 0) {
        cpsEl(histSec, "p", cpsT("cps.noHistory", "No project settings change history recorded."), "cps-empty");
      } else {
        const restoreReasonRow = cpsEl(histSec, "div", "", "cps-restore-reason-row");
        const restoreReasonInput = document.createElement("input");
        restoreReasonInput.type = "text";
        restoreReasonInput.className = "cps-reason-input";
        restoreReasonInput.value = state.restoreReason;
        restoreReasonInput.disabled = state.busy;
        restoreReasonInput.placeholder = cpsT("cps.restoreReasonPlaceholder", "Reason for restore preview (optional)");
        restoreReasonInput.setAttribute("aria-label", cpsT("cps.restoreReasonLabel", "Restore reason"));
        restoreReasonInput.setAttribute("data-cps-input", "restore-reason");
        restoreReasonInput.addEventListener("input", () => { state.restoreReason = restoreReasonInput.value; });
        restoreReasonRow.appendChild(restoreReasonInput);

        const list = cpsEl(histSec, "ul", "", "cps-history-list");
        for (const h of d.history) {
          const li = cpsEl(list, "li", "", "cps-history-item");
          const hHead = cpsEl(li, "div", "", "cps-history-head");
          cpsEl(hHead, "span", cpsActionLabel(h.action), "cps-chip");
          if (h.proposal_id) cpsEl(hHead, "span", h.proposal_id, "cps-chip cps-chip-mono");
          if (h.actor) cpsEl(hHead, "span", h.actor, "cps-history-actor");
          if (h.approver) cpsEl(hHead, "span", cpsT("cps.approver", "Approver: {name}", { name: h.approver }), "cps-history-actor");
          if (h.at) cpsEl(hHead, "span", h.at, "cps-history-at");

          if (h.reason) cpsEl(li, "p", h.reason, "cps-history-reason");

          if (String(h.action || "").toLowerCase() === "apply" && h.proposal_id) {
            const restoreBtn = cpsEl(li, "button", cpsT("cps.restoreBtn", "Create Restore Preview"), "cps-btn cps-btn-ghost");
            restoreBtn.type = "button";
            restoreBtn.disabled = state.busy;
            restoreBtn.setAttribute("data-cps-action", "restore");
            restoreBtn.setAttribute("data-proposal-id", h.proposal_id);
            restoreBtn.addEventListener("click", () => {
              submitAction(
                {
                  action: "restore",
                  proposal_id: h.proposal_id,
                  reason: state.restoreReason.trim() || cpsT("cps.defaultRestoreReason", "Restore preview from applied proposal {id}", { id: h.proposal_id })
                },
                cpsT("cps.msg.restoreCreated", "Created restore preview. Review the diff above before approving or applying.")
              );
            });
          }
        }
      }
    }

    load("");
    return {
      reload: () => load(""),
      destroy: () => { destroyed = true; }
    };
  }

  if (typeof globalThis !== "undefined") {
    globalThis.__nervCaseProjectSettings = Object.freeze({
      CPS_ALL_FIELDS,
      buildProjectSettingsUrl,
      diffStages,
      diffMilestones,
      normalizeProjectSettingsPayload,
      mountCaseProjectSettings
    });
  }
