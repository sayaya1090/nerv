  // CASE-NERV-1263: Pure Settings Capability Management, Impact Preview & Extension Sync Model (zero DOM).
  // Reuses #1258/#1259/#1261 contracts and shares display semantics with #1262 (NervOnboardingCapabilities) and #1252 (NervExtensionRegistry).
  const NervSettingsCapabilitiesModel = (() => {
    const CONTRACT_VERSION = 1;
    const PROTECTED_UI_IDS = new Set(["settings", "onboarding", "dashboard"]);
    const VALID_STATES = new Set(["unknown", "enabled", "disabled", "blocked"]);

    function buildEndpoints({ zone = "secure", workspaceId = "", mode = "workspace" } = {}) {
      const q = new URLSearchParams();
      if (zone) q.set("zone", String(zone));
      if (workspaceId) q.set("workspace_id", String(workspaceId));
      if (mode) q.set("mode", String(mode));
      const suffix = q.toString() ? `?${q.toString()}` : "";

      const pq = new URLSearchParams();
      if (zone) pq.set("zone", String(zone));
      if (workspaceId) pq.set("workspace_id", String(workspaceId));
      const pSuffix = pq.toString() ? `?${pq.toString()}` : "";
      return {
        catalog: `/api/capabilities${suffix}`,
        preview: `/api/capabilities/preview${pSuffix}`,
        apply: `/api/capabilities${pSuffix}`
      };
    }

    function normalizeDiag(raw) {
      if (!raw || typeof raw !== "object") return null;
      const code = String(raw.code || "").trim();
      const message = String(raw.message || raw.detail || "").trim();
      if (!code && !message) return null;
      return {
        code,
        severity: String(raw.severity || "error").trim().toLowerCase(),
        feature_id: String(raw.feature_id || raw.target_id || "").trim(),
        capability: String(raw.capability || "").trim(),
        field: String(raw.field || "").trim(),
        path: Array.isArray(raw.path) ? raw.path.map(String) : [],
        candidates: Array.isArray(raw.candidates) ? raw.candidates.map(s => String(s || "").trim()).filter(Boolean) : [],
        action_path: String(raw.action_path || "").trim(),
        message,
        message_key: String(raw.message_key || "").trim()
      };
    }

    function normalizeFeature(raw) {
      if (!raw || typeof raw !== "object") return null;
      const id = String(raw.id || "").trim();
      if (!id) return null;
      const eff = String(raw.effective_state || "unknown").trim().toLowerCase();
      const desired = String(raw.desired_state || "").trim().toLowerCase();
      const i18n = raw.i18n && typeof raw.i18n === "object" ? raw.i18n : {};
      const providers = Array.isArray(raw.providers)
        ? raw.providers
          .filter(p => p && typeof p === "object" && String(p.id || "").trim())
          .flatMap(p => {
            const caps = Array.isArray(p.capabilities) && p.capabilities.length > 0
              ? p.capabilities.map(c => String(c || "").trim()).filter(Boolean)
              : [String(p.capability || "").trim()];
            return caps.map(cap => ({
              id: String(p.id).trim(),
              label: String(p.label || p.name || p.id).trim(),
              capability: cap,
              version: String(p.version || "").trim(),
              selected: Boolean(p.selected)
            }));
          })
        : [];
      return {
        id,
        version: String(raw.version || "").trim(),
        order: Number.isFinite(Number(raw.order)) ? Number(raw.order) : 100,
        configurable: raw.configurable !== false,
        effective_state: VALID_STATES.has(eff) ? eff : "unknown",
        desired_state: desired === "enabled" || desired === "disabled" ? desired : "",
        permissions: Array.isArray(raw.permissions) ? raw.permissions.map(s => String(s || "").trim()).filter(Boolean) : [],
        provides: Array.isArray(raw.provides) ? raw.provides : [],
        requires: Array.isArray(raw.requires) ? raw.requires : [],
        optional: Array.isArray(raw.optional) ? raw.optional : [],
        conflicts: Array.isArray(raw.conflicts) ? raw.conflicts : [],
        conditional_requires: Array.isArray(raw.conditional_requires) ? raw.conditional_requires : [],
        ui_extension_ids: Array.isArray(raw.ui_extension_ids) ? raw.ui_extension_ids.map(s => String(s || "").trim()).filter(Boolean) : [],
        later_path: String(raw.later_path || "").trim(),
        title_key: String(i18n.title_key || raw.title_key || `setup.sec.${id}.title`).trim(),
        summary_key: String(i18n.summary_key || raw.summary_key || `setup.mod.${id}.summary`).trim(),
        reasons: (Array.isArray(raw.reasons) ? raw.reasons : []).map(normalizeDiag).filter(Boolean),
        providers,
        current_providers: raw.current_providers && typeof raw.current_providers === "object" ? { ...raw.current_providers } : {}
      };
    }

    function parseCatalog(raw) {
      if (!raw || typeof raw !== "object" || Number(raw.contract_version) !== CONTRACT_VERSION || !Array.isArray(raw.features)) {
        return {
          supported: false,
          contract_version: 0,
          revision: "",
          zone: "",
          workspace_id: "",
          mode: "",
          features: [],
          featureById: new Map(),
          granted_permissions: [],
          valid: true,
          applied: false,
          affected: [],
          diagnostics: []
        };
      }
      const features = raw.features
        .map(normalizeFeature)
        .filter(Boolean)
        .sort((a, b) => a.order - b.order || a.id.localeCompare(b.id));
      const featureById = new Map(features.map(f => [f.id, f]));
      const diagnostics = (Array.isArray(raw.diagnostics) ? raw.diagnostics : []).map(normalizeDiag).filter(Boolean);
      const affected = Array.isArray(raw.affected) ? raw.affected.map(s => String(s || "").trim()).filter(Boolean) : [];
      return {
        supported: true,
        contract_version: CONTRACT_VERSION,
        revision: String(raw.revision || "").trim(),
        zone: String(raw.zone || "").trim(),
        workspace_id: String(raw.workspace_id || "").trim(),
        mode: String(raw.mode || "workspace").trim(),
        features,
        featureById,
        granted_permissions: Array.isArray(raw.granted_permissions) ? raw.granted_permissions.map(s => String(s || "").trim()).filter(Boolean) : [],
        valid: raw.valid !== undefined ? Boolean(raw.valid) : diagnostics.every(d => d.severity !== "error"),
        applied: Boolean(raw.applied),
        affected,
        diagnostics
      };
    }

    function isFeatureEnabled(feat) {
      if (!feat) return false;
      if (feat.desired_state === "enabled") return true;
      if (feat.desired_state === "disabled") return false;
      return feat.effective_state === "enabled";
    }

    // Builds #1259 preview / #1261 apply request body.
    // Never cascades other features automatically — only sends explicit user draft changes.
    function buildChangePayload({ revision = "", draftChanges = {} } = {}) {
      const changes = {};
      for (const [id, patch] of Object.entries(draftChanges || {})) {
        const key = String(id || "").trim();
        if (!key || !patch || typeof patch !== "object" || typeof patch.enabled !== "boolean") continue;
        const entry = { enabled: patch.enabled };
        if (patch.options && typeof patch.options === "object" && Object.keys(patch.options).length > 0) {
          entry.options = { ...patch.options };
        }
        if (patch.providers && typeof patch.providers === "object") {
          const cleanProv = {};
          for (const [cap, provId] of Object.entries(patch.providers)) {
            const c = String(cap || "").trim();
            const p = String(provId || "").trim();
            if (c && p) cleanProv[c] = p;
          }
          if (Object.keys(cleanProv).length > 0) entry.providers = cleanProv;
        }
        changes[key] = entry;
      }
      const payload = {
        contract_version: CONTRACT_VERSION,
        changes
      };
      if (revision) payload.expected_revision = String(revision);
      return payload;
    }

    // Computes provider groups for a feature from feature.providers + preview diagnostic candidates.
    function providerGroupsForFeature(feat, diagnostics = []) {
      const byCap = new Map();
      const add = (cap, id, label) => {
        if (!cap || !id) return;
        if (!byCap.has(cap)) byCap.set(cap, new Map());
        const m = byCap.get(cap);
        if (!m.has(id)) m.set(id, { id, label: label || id });
      };
      for (const p of (feat?.providers || [])) {
        add(p.capability || feat.id, p.id, p.label);
      }
      for (const d of (diagnostics || [])) {
        if (d.feature_id && d.feature_id !== feat?.id) continue;
        if (d.capability && Array.isArray(d.candidates) && d.candidates.length > 0) {
          for (const cid of d.candidates) add(d.capability, cid, cid);
        }
      }
      const groups = [];
      for (const [capability, map] of byCap.entries()) {
        const candidates = [...map.values()];
        if (candidates.length >= 2) {
          groups.push({ capability, candidates });
        }
      }
      return groups.sort((a, b) => a.capability.localeCompare(b.capability));
    }

    // Computes #1252 NervExtensionRegistry toggle operations from committed catalog.
    // Follows #1258 rule:
    // - Never disable protected core routes (settings, onboarding, dashboard)
    // - Never disable extensions owned by features still in `unknown` state
    // - If multiple features own the same ui_extension_id, enable only when ALL owning features are `enabled`
    function computeExtensionSyncPlan(catalog) {
      if (!catalog || !catalog.supported) return [];
      const owners = new Map(); // uiExtId -> Feature[]
      for (const feat of catalog.features) {
        for (const extId of feat.ui_extension_ids) {
          if (!extId || PROTECTED_UI_IDS.has(extId)) continue;
          if (!owners.has(extId)) owners.set(extId, []);
          owners.get(extId).push(feat);
        }
      }
      const plan = [];
      for (const [extId, feats] of owners.entries()) {
        // Do not alter menu/route/widget when ownership state is unevaluated (`unknown`)
        if (feats.some(f => f.effective_state === "unknown")) continue;
        const allEnabled = feats.every(f => f.effective_state === "enabled");
        plan.push({ extensionId: extId, enabled: allEnabled });
      }
      return plan.sort((a, b) => a.extensionId.localeCompare(b.extensionId));
    }

    // Classifies HTTP/API error responses for safe recovery & re-fetch guidance.
    function classifyError(err) {
      const status = Number(err?.status || err?.statusCode || 0);
      const code = String(err?.code || err?.body?.code || "").trim().toLowerCase();
      const msg = String(err?.message || err || "");
      if (status === 404 || status === 405 || status === 501 || /\b(404|405|501)\b/.test(msg)) {
        return { kind: "unsupported", shouldRefetch: false, messageKey: "settings.cap.err.unsupported" };
      }
      if (status === 401 || /\b401\b/.test(msg)) {
        return { kind: "unauthenticated", shouldRefetch: true, messageKey: "settings.cap.err.unauthenticated" };
      }
      if (status === 403 || /\b403\b/.test(msg)) {
        return { kind: "forbidden", shouldRefetch: true, messageKey: "settings.cap.err.forbidden" };
      }
      if (status === 409 || code === "revision_conflict" || /\b409\b/.test(msg)) {
        return { kind: "conflict", shouldRefetch: true, messageKey: "settings.cap.err.conflict" };
      }
      return { kind: "save_failed", shouldRefetch: true, messageKey: "settings.cap.err.saveFailed" };
    }

    return Object.freeze({
      CONTRACT_VERSION,
      PROTECTED_UI_IDS,
      buildEndpoints,
      parseCatalog,
      isFeatureEnabled,
      buildChangePayload,
      providerGroupsForFeature,
      computeExtensionSyncPlan,
      classifyError
    });
  })();

  if (typeof globalThis !== "undefined") {
    globalThis.NervSettingsCapabilitiesModel = NervSettingsCapabilitiesModel;
  }
