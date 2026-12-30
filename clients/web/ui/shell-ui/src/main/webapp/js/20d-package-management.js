  window.NervPackageManagement = (() => {
    let refresh = () => {};
    const label = key => {
      const val = t("packageAdmin." + key, "");
      return val || key;
    };
    const VALID_KINDS = new Set(["builtin", "external"]);
    const VALID_RUNTIMES = new Set(["stopped", "starting", "running", "failed", "blocked"]);
    const VALID_SIGS = new Set(["verified", "unsigned", "invalid", "untrusted", "unknown"]);
    const REASON_KEYS = new Set([
      "migration_required", "dependent_features", "signature_invalid", "source_untrusted",
      "integrity_mismatch", "incompatible_version", "builtin_id_conflict",
      "rollback_failed", "activation_failed", "service_unavailable"
    ]);
    function el(tag, text, className) {
      const item = document.createElement(tag);
      if (text !== undefined && text !== null) item.textContent = String(text);
      if (className) item.className = className;
      return item;
    }
    function button(key, fn, opts = {}) {
      const b = el("md-outlined-button", label(key), opts.className || "");
      if (opts.disabled) b.disabled = true;
      if (opts.action) b.dataset.packageAction = opts.action;
      b.onclick = fn;
      return b;
    }
    function badge(text, tone, attrName, attrVal) {
      const b = el("span", text, "pkg-admin-badge" + (tone ? " is-" + tone : ""));
      if (attrName && attrVal) b.dataset[attrName] = attrVal;
      return b;
    }
    function normalizeKind(row) {
      return VALID_KINDS.has(row?.kind) ? row.kind : "builtin";
    }
    function normalizeRuntime(row) {
      if (VALID_RUNTIMES.has(row?.runtime_status)) return row.runtime_status;
      if (row?.active) return "running";
      if (row?.reason && ["node_denied", "scope_conflict", "signature_invalid", "source_untrusted", "integrity_mismatch", "incompatible_version", "builtin_id_conflict", "dependency_blocked"].includes(row.reason)) {
        return "blocked";
      }
      return "stopped";
    }
    function normalizeSig(sig) {
      return VALID_SIGS.has(sig) ? sig : "";
    }
    function listOfStrings(arr) {
      return Array.isArray(arr) ? arr.map(v => String(v || "").trim()).filter(Boolean) : [];
    }
    function reasonText(code) {
      const c = String(code || "").trim();
      if (!c) return label("blocked");
      if (c === "migration_required") return label("migration_required");
      if (REASON_KEYS.has(c)) return label("reason." + c);
      const direct = t("packageAdmin." + c, "");
      if (direct) return direct;
      return label("blocked");
    }
    function extractErrorCode(err, fallback) {
      const raw = String(err?.reason_code || err?.code || err?.body?.reason_code || err?.body?.error || err?.message || "").trim();
      for (const k of REASON_KEYS) {
        if (raw === k || raw.includes(k)) return k;
      }
      if (raw.includes("revision_conflict")) return "conflict";
      return fallback;
    }
    function sigTone(sig) {
      if (sig === "verified") return "ok";
      if (sig === "invalid" || sig === "untrusted") return "error";
      return "warn";
    }
    function runtimeTone(rt) {
      if (rt === "running") return "ok";
      if (rt === "failed" || rt === "blocked") return "error";
      if (rt === "starting") return "warn";
      return "neutral";
    }
    function renderPermChips(parent, titleKey, perms, chipClass) {
      const wrap = el("div", "", "settings-cap-perms pkg-admin-perms");
      wrap.append(el("span", label(titleKey), "settings-cap-meta-label"));
      if (!perms.length) {
        wrap.append(el("span", label("noPermissions"), "pkg-admin-muted"));
      } else {
        for (const p of perms) {
          wrap.append(el("span", p, "settings-cap-perm-chip" + (chipClass ? " " + chipClass : "")));
        }
      }
      parent.append(wrap);
    }
    function needsPreview(action, kind) {
      if (["update", "remove", "disable", "rollback"].includes(action)) return true;
      if (kind === "external" && action === "install") return true;
      return false;
    }
    function mount(root, ws) {
      const url = "/api/package-management?zone=secure" + (ws ? "&workspace_id=" + encodeURIComponent(ws) : "");
      let seq = 0;
      let busy = false;
      const live = () => zone === "secure" && (workspaceID || "") === ws;
      if (root && typeof root.setAttribute === "function") {
        root.setAttribute("role", "region");
        root.setAttribute("aria-label", label("title"));
      }
      async function load(change, notice, sourceRow) {
        if (!live()) return;
        const current = ++seq;
        busy = true;
        if (root && typeof root.setAttribute === "function") root.setAttribute("aria-busy", "true");
        try {
          const payload = change ? {
            id: change.id,
            action: change.action,
            expected_revision: change.expected_revision,
            preview: Boolean(change.preview),
            ...(change.confirmation ? { confirmation: change.confirmation } : {})
          } : null;
          const data = await request(url, payload ? {
            method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload)
          } : { skipEtag: true });
          if (current !== seq || !live()) return;
          busy = false;
          if (root && typeof root.removeAttribute === "function") root.removeAttribute("aria-busy");
          root.replaceChildren();
          if (data?.contract_version !== 1 || data.workspace_id !== ws || data.zone !== zone ||
              !data.revision) return;
          const packages = Array.isArray(data.packages) ? data.packages : [];
          if (!change?.preview && !packages.length) return;
          const heading = el("h3", label("title") + " · " + (ws || label("node")), "pkg-admin-heading");
          heading.tabIndex = -1;
          if (notice) {
            const noticeTone = notice === "conflict" || REASON_KEYS.has(notice) ? "error" : "info";
            const banner = el("p", REASON_KEYS.has(notice) ? reasonText(notice) : label(notice), "pkg-admin-notice is-" + noticeTone);
            banner.setAttribute("role", "status");
            banner.setAttribute("aria-live", "polite");
            banner.dataset.noticeCode = notice;
            root.append(banner);
          }
          root.append(heading);
          if (change?.preview) {
            if (data.revision !== change.expected_revision) return load(null, "conflict");
            const panel = el("section", "", "settings-cap-preview-panel pkg-admin-preview" + (data.blocked || data.valid !== true ? " is-blocked" : ""));
            panel.dataset.previewAction = change.action;
            panel.dataset.previewPackage = change.id;
            panel.append(el("h4", label(change.action) + " · " + change.id));

            // Target version / rollback version
            const targetVer = data.target_version || (change.action === "rollback" ? sourceRow?.rollback_version : "") || "";
            if (targetVer) {
              const verLine = el("p", label("targetVersion") + " · " + targetVer, "pkg-admin-meta-line");
              verLine.dataset.targetVersion = targetVer;
              panel.append(verLine);
            }

            // Source & Signature status (for external install / update / rollback preview)
            const previewSource = data.source || sourceRow?.source || "";
            const previewSig = normalizeSig(data.signature_status || sourceRow?.signature_status);
            if (previewSource || previewSig) {
              const trustRow = el("div", "", "pkg-admin-badges");
              if (previewSource) {
                trustRow.append(badge(label("source") + ": " + previewSource, "neutral", "packageSource", previewSource));
              }
              if (previewSig) {
                trustRow.append(badge(label("signature." + previewSig), sigTone(previewSig), "signatureStatus", previewSig));
              }
              panel.append(trustRow);
            }

            // Requested permissions (especially before install)
            const reqPerms = listOfStrings(data.requested_permissions ?? sourceRow?.requested_permissions);
            if (reqPerms.length || (sourceRow && normalizeKind(sourceRow) === "external" && change.action === "install")) {
              renderPermChips(panel, "requestedPermissions", reqPerms, "");
            }

            // Permission diff (before update / remove / rollback)
            const diff = data.permission_diff && typeof data.permission_diff === "object" ? data.permission_diff : null;
            const addedPerms = diff ? listOfStrings(diff.added) : [];
            const removedPerms = diff ? listOfStrings(diff.removed) : [];
            if (diff) {
              const diffBox = el("div", "", "pkg-admin-diff");
              diffBox.dataset.permissionDiff = "true";
              diffBox.append(el("strong", label("permissionDiff"), "pkg-admin-diff-title"));
              if (!addedPerms.length && !removedPerms.length) {
                diffBox.append(el("p", label("permissionUnchanged"), "pkg-admin-muted"));
              } else {
                if (addedPerms.length) {
                  renderPermChips(diffBox, "permissionAdded", addedPerms.map(p => "+ " + p), "is-added");
                }
                if (removedPerms.length) {
                  renderPermChips(diffBox, "permissionRemoved", removedPerms.map(p => "- " + p), "is-removed");
                }
              }
              panel.append(diffBox);
            }

            // Affected scopes & features
            const impacts = Array.isArray(data.impact) ? data.impact : [];
            panel.append(el("p", label("impact"), "pkg-admin-section-label"));
            for (const item of impacts) {
              const features = Array.isArray(item.features) ? item.features.join(", ") : "";
              panel.append(el("p", (item.workspace_name ? item.workspace_name + " (" + item.workspace_id + ")" : item.workspace_id || label("node")) + " · " + features));
            }
            if (!impacts.length) panel.append(el("p", label("none")));

            // Blocked / invalid check vs re-approval & confirm
            const actionsRow = el("div", "", "form-actions pkg-admin-actions");
            const isBlocked = Boolean(data.blocked) || data.valid !== true || Boolean(data.migration_required);
            if (isBlocked) {
              const code = data.migration_required ? "migration_required" : (data.reason_code || "blocked");
              const blockedMsg = el("p", reasonText(code), "pkg-admin-blocked-msg");
              blockedMsg.setAttribute("role", "alert");
              blockedMsg.dataset.reasonCode = code;
              panel.append(blockedMsg);
            } else {
              const needsReapproval = Boolean(data.requires_reapproval) || addedPerms.length > 0;
              const confirmBtn = button("confirm", () => {
                if (busy) return;
                load({ ...change, preview: false, confirmation: data.confirmation }, null, sourceRow);
              }, { action: "confirm", disabled: needsReapproval });
              if (needsReapproval) {
                const reapproveBox = el("label", "", "pkg-admin-reapprove");
                const chk = document.createElement("input");
                chk.type = "checkbox";
                chk.dataset.reapprovalCheckbox = "true";
                chk.onchange = () => { confirmBtn.disabled = !chk.checked; };
                const msgWrap = el("span", "", "pkg-admin-reapprove-text");
                msgWrap.append(el("strong", label("reapprovalNotice")), el("span", label("reapprovalCheck")));
                reapproveBox.append(chk, msgWrap);
                panel.append(reapproveBox);
              }
              actionsRow.append(confirmBtn);
            }
            actionsRow.append(button("cancel", () => load(), { action: "cancel" }));
            panel.append(actionsRow);
            root.append(panel);
            return;
          }

          // Group packages visually while preserving [data-package-id] cards
          const hasExternal = packages.some(r => normalizeKind(r) === "external");
          const groups = hasExternal
            ? [
                { key: "external", items: packages.filter(r => normalizeKind(r) === "external") },
                { key: "builtin", items: packages.filter(r => normalizeKind(r) !== "external") }
              ].filter(g => g.items.length > 0)
            : [{ key: "all", items: packages }];

          for (const group of groups) {
            if (group.key !== "all") {
              root.append(el("h4", label("group." + group.key), "pkg-admin-group-title"));
            }
            const grid = el("div", "", "settings-cap-list pkg-admin-grid");
            for (const row of group.items) {
              const kind = normalizeKind(row);
              const runtime = normalizeRuntime(row);
              const sig = normalizeSig(row.signature_status);
              const isBlockedRow = runtime === "blocked" || runtime === "failed" || Boolean(row.reason && !row.active && ["node_denied", "scope_conflict", "signature_invalid", "source_untrusted", "integrity_mismatch", "incompatible_version", "builtin_id_conflict", "dependency_blocked"].includes(row.reason));

              const card = el("article", "", "settings-cap-card pkg-admin-card" + (isBlockedRow ? " is-state-blocked" : ""));
              card.dataset.packageId = row.id;
              card.dataset.packageKind = kind;
              card.dataset.runtimeStatus = runtime;
              if (sig) card.dataset.signatureStatus = sig;

              const version = row.installed_version && row.installed_version !== row.version
                ? row.installed_version + " → " + row.version : row.version;
              const top = el("div", "", "settings-cap-card-top");
              const titleGroup = el("div", "", "settings-cap-title-group");
              const titleRow = el("div", "", "settings-cap-title-row");
              titleRow.append(el("h4", row.id + " · " + version));
              if (hasExternal || row.kind) {
                titleRow.append(badge(label("kind." + kind), kind === "external" ? "accent" : "neutral", "packageKind", kind));
              }
              titleGroup.append(titleRow);
              top.append(titleGroup);
              card.append(top);

              // Scopes & Manager
              const scopes = ["installation", "execution", "settings", "data"]
                .filter(k => row.scopes && row.scopes[k])
                .map(k => label(k) + " · " + label(row.scopes[k]));
              if (scopes.length) card.append(el("p", scopes.join(" / "), "pkg-admin-meta-line"));
              card.append(el("p", label("manager") + " · " + label(row.manager), "pkg-admin-meta-line"));

              // Rollback version (when provided by server)
              if (row.rollback_version) {
                const rb = el("p", label("rollbackVersion") + " · " + row.rollback_version, "pkg-admin-meta-line");
                rb.dataset.rollbackVersion = row.rollback_version;
                card.append(rb);
              }

              // Source & Signature status (for external or when provided)
              if (row.source || sig) {
                const trustRow = el("div", "", "pkg-admin-badges");
                if (row.source) {
                  trustRow.append(badge(label("source") + ": " + row.source, "neutral", "packageSource", row.source));
                }
                if (sig) {
                  trustRow.append(badge(label("signature." + sig), sigTone(sig), "signatureStatus", sig));
                }
                card.append(trustRow);
              }

              // Permissions (granted / requested)
              const granted = listOfStrings(row.granted_permissions);
              const requested = listOfStrings(row.requested_permissions);
              if (granted.length) renderPermChips(card, "grantedPermissions", granted, "is-granted");
              if (requested.length && (kind === "external" || !row.installed || requested.some(p => !granted.includes(p)))) {
                renderPermChips(card, "requestedPermissions", requested, "");
              }

              // Install / Runtime status & Block reason
              const statusParts = [label(row.installed ? "installed" : "not_installed")];
              if (row.runtime_status) {
                statusParts.push(label("runtime." + runtime));
              }
              const reasonPart = row.active
                ? label("active")
                : (row.reason ? (REASON_KEYS.has(row.reason) ? reasonText(row.reason) : label(row.reason)) : "");
              if (reasonPart && (!row.runtime_status || !row.active)) {
                statusParts.push(reasonPart);
              }
              const statusEl = el("strong", statusParts.join(" · "), "pkg-admin-status is-" + runtimeTone(runtime));
              card.append(statusEl);

              // Server-allowed actions ONLY
              const allowedActions = Array.isArray(row.actions) ? row.actions : [];
              const actions = el("div", "", "form-actions pkg-admin-actions");
              for (const action of allowedActions) {
                actions.append(button(action, () => {
                  if (busy) return;
                  load({
                    id: row.id,
                    action,
                    expected_revision: data.revision,
                    preview: needsPreview(action, kind)
                  }, null, row);
                }, { action }));
              }
              card.append(actions);
              grid.append(card);
            }
            root.append(grid);
          }

          if (change && typeof workspacePackages !== "undefined") await workspacePackages.reload();
        } catch (err) {
          if (!live() || seq !== current) return;
          busy = false;
          if (root && typeof root.removeAttribute === "function") root.removeAttribute("aria-busy");
          root.replaceChildren();
          if (err.status === 404) return;
          if (change && err.status === 409) return load(null, "conflict");
          if (change && err.status === 422) {
            const code = extractErrorCode(err, "failed");
            return load(null, code);
          }
          if (change && (err.status === 500 || err.status === 503)) {
            const fallback = change.action === "rollback" ? "rollback_failed" : (err.status === 503 ? "service_unavailable" : "failed");
            const code = extractErrorCode(err, fallback);
            return load(null, code);
          }
          const denied = err.status === 401 || err.status === 403;
          const errCode = denied ? "denied" : extractErrorCode(err, err.status === 503 ? "service_unavailable" : "failed");
          const errMsg = el("p", REASON_KEYS.has(errCode) ? reasonText(errCode) : label(errCode), "pkg-admin-notice is-error");
          errMsg.setAttribute("role", "alert");
          root.append(errMsg, button("reload", () => load(), { action: "reload" }));
          if (denied && typeof workspacePackages !== "undefined") await workspacePackages.reload();
        }
      }
      refresh = () => { if (root.isConnected && live()) load(); };
      return load();
    }
    return { mount, refresh: () => refresh() };
  })();
