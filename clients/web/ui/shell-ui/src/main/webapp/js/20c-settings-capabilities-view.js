  // CASE-NERV-1263: Post-Install Settings Capability Management & Impact Preview View.
  // Renders allowed features, effective states, required permissions, explicit provider choices,
  // server impact preview before save/disable, and live #1252 NervExtensionRegistry refresh after apply.
  const NervSettingsCapabilities = (() => {
    let activeMount = null;

    function syncRegistryFromCatalog(catalog) {
      if (typeof NervSettingsCapabilitiesModel === "undefined" || typeof NervExtensionRegistry === "undefined") return [];
      const plan = NervSettingsCapabilitiesModel.computeExtensionSyncPlan(catalog);
      for (const item of plan) {
        NervExtensionRegistry.setPluginEnabled(item.extensionId, item.enabled);
      }
      return plan;
    }

    function mount(container, opts = {}) {
      if (!container || typeof NervSettingsCapabilitiesModel === "undefined") return null;
      const model = NervSettingsCapabilitiesModel;
      const scopeZone = String(opts.zone || (typeof zone !== "undefined" ? zone : "secure") || "secure").trim();
      const scopeWs = String(opts.workspaceId || (typeof workspaceID !== "undefined" ? workspaceID : "") || "").trim();
      const canManage = Boolean(opts.canManage);

      const state = {
        catalog: null,
        preview: null,
        draftChanges: Object.create(null), // featureId -> { enabled, providers?, options? }
        loading: false,
        previewing: false,
        saving: false,
        errorKind: "",
        errorText: "",
        noticeText: "",
        previewSeq: 0,
      };

      const hasPendingDraft = () => Object.keys(state.draftChanges).length > 0;

      const endpoints = () => model.buildEndpoints({ zone: scopeZone, workspaceId: scopeWs, mode: "workspace" });

      const buildEffectivePatch = (feat, overrides = {}) => {
        const existing = state.draftChanges[feat.id];
        const baseEnabled = existing ? existing.enabled : model.isFeatureEnabled(feat);
        const baseProviders = existing?.providers
          ? { ...existing.providers }
          : { ...(feat.current_providers || {}) };
        return {
          enabled: typeof overrides.enabled === "boolean" ? overrides.enabled : baseEnabled,
          providers: overrides.providers ? { ...baseProviders, ...overrides.providers } : baseProviders,
        };
      };

      const runPreview = async () => {
        if (!state.catalog?.supported || !hasPendingDraft()) {
          state.preview = null;
          render();
          return;
        }
        const seq = ++state.previewSeq;
        state.previewing = true;
        state.errorKind = "";
        state.errorText = "";
        render();
        try {
          const payload = model.buildChangePayload({
            revision: state.catalog.revision,
            draftChanges: state.draftChanges,
          });
          const raw = await request(endpoints().preview, {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(payload),
          });
          if (seq !== state.previewSeq) return;
          const parsed = model.parseCatalog(raw);
          state.preview = parsed.supported ? parsed : null;
        } catch (err) {
          if (seq !== state.previewSeq) return;
          const cls = model.classifyError(err);
          state.errorKind = cls.kind;
          state.errorText = t(cls.messageKey, err?.message || String(err));
          if (cls.shouldRefetch) {
            state.draftChanges = Object.create(null);
            state.preview = null;
            await loadCatalog({ preserveError: true });
            return;
          }
        } finally {
          if (seq === state.previewSeq) state.previewing = false;
        }
        render();
      };

      const applyDraft = async () => {
        if (!canManage || !state.catalog?.supported || !hasPendingDraft() || state.saving) return;
        if (state.preview && !state.preview.valid) return;
        state.saving = true;
        state.errorKind = "";
        state.errorText = "";
        state.noticeText = "";
        render();
        try {
          const payload = model.buildChangePayload({
            revision: state.catalog.revision,
            draftChanges: state.draftChanges,
          });
          const raw = await request(endpoints().apply, {
            method: "PUT",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(payload),
          });
          const parsed = model.parseCatalog(raw);
          if (parsed.supported && parsed.applied) {
            state.draftChanges = Object.create(null);
            state.preview = null;
            state.noticeText = t("settings.cap.appliedNotice", "기능 구성을 저장하고 메뉴·라우트·위젯을 갱신했습니다.");
            await loadCatalog({ preserveNotice: true, syncExtensions: true });
            if (typeof showToast === "function") showToast(state.noticeText);
            return;
          }
          // Server returned valid=false / applied=false -> show preview diagnostics, do not clear user visibility
          state.preview = parsed.supported ? parsed : null;
          state.errorKind = "validation";
          state.errorText = t("settings.cap.err.blockedApply", "의존성 검증을 통과하지 못해 저장이 중단되었습니다.");
        } catch (err) {
          const cls = model.classifyError(err);
          state.errorKind = cls.kind;
          state.errorText = t(cls.messageKey, err?.message || String(err));
          state.draftChanges = Object.create(null);
          state.preview = null;
          if (cls.shouldRefetch) {
            await loadCatalog({ preserveError: true });
            return;
          }
        } finally {
          state.saving = false;
        }
        render();
      };

      const cancelDraft = async () => {
        state.draftChanges = Object.create(null);
        state.preview = null;
        state.errorKind = "";
        state.errorText = "";
        state.noticeText = t("settings.cap.cancelledNotice", "변경 초안을 취소하고 서버 설정을 다시 불러왔습니다.");
        await loadCatalog({ preserveNotice: true });
      };

      const loadCatalog = async ({ preserveError = false, preserveNotice = false, syncExtensions = false } = {}) => {
        state.loading = true;
        if (!preserveError) {
          state.errorKind = "";
          state.errorText = "";
        }
        if (!preserveNotice) state.noticeText = "";
        render();
        try {
          const raw = await request(endpoints().catalog);
          const parsed = model.parseCatalog(raw);
          state.catalog = parsed;
          if (!parsed.supported) {
            state.errorKind = "unsupported";
            state.errorText = t("settings.cap.err.unsupported", "현재 서버는 기능 카탈로그 계약을 지원하지 않습니다. 기존 설정 화면을 그대로 사용하세요.");
          } else if (syncExtensions) {
            syncRegistryFromCatalog(parsed);
            if (typeof refreshMenus === "function") {
              try { await refreshMenus(); } catch { /* ignore menu refresh error */ }
            }
          }
        } catch (err) {
          const cls = model.classifyError(err);
          state.catalog = null;
          state.errorKind = cls.kind;
          state.errorText = t(cls.messageKey, err?.message || String(err));
        } finally {
          state.loading = false;
        }
        render();
      };

      const render = () => {
        if (!container.isConnected) return;
        container.replaceChildren();

        const head = document.createElement("header");
        head.className = "panel-head settings-cap-head";
        const headCopy = document.createElement("div");
        const eyebrow = document.createElement("p");
        eyebrow.className = "eyebrow";
        eyebrow.textContent = "CAPABILITIES";
        const title = document.createElement("h3");
        title.textContent = t("settings.cap.title", "선택 기능 · 의존성 및 제공자 관리");
        headCopy.append(eyebrow, title);

        const headActions = document.createElement("div");
        headActions.className = "settings-cap-head-actions";
        const reloadBtn = document.createElement("md-outlined-button");
        reloadBtn.id = "settings-cap-reload-btn";
        reloadBtn.type = "button";
        const reloadIc = window.__nervIcons?.svg?.("arrows-rotate", { size: "sm", slot: "icon" });
        if (reloadIc) reloadBtn.append(reloadIc);
        const reloadLbl = document.createElement("span");
        reloadLbl.textContent = t("settings.cap.reloadBtn", "다시 조회");
        reloadBtn.append(reloadLbl);
        reloadBtn.disabled = state.loading || state.saving;
        reloadBtn.onclick = () => loadCatalog();
        headActions.append(reloadBtn);
        head.append(headCopy, headActions);
        container.append(head);

        const sub = document.createElement("p");
        sub.className = "panel-sub";
        sub.textContent = t("settings.cap.desc", "허용된 기능의 활성 상태, 필요 권한, 제공자 선택을 확인하고 비활성화·교체 전 영향 미리보기를 검증한 뒤 적용합니다.");
        container.append(sub);

        if (state.errorText) {
          const errEl = document.createElement("div");
          errEl.id = "settings-cap-error";
          errEl.className = `settings-cap-alert is-${state.errorKind || "error"}`;
          errEl.setAttribute("role", "alert");
          errEl.textContent = state.errorText;
          container.append(errEl);
        }
        if (state.noticeText) {
          const noticeEl = document.createElement("div");
          noticeEl.id = "settings-cap-notice";
          noticeEl.className = "settings-cap-notice";
          noticeEl.setAttribute("role", "status");
          noticeEl.textContent = state.noticeText;
          container.append(noticeEl);
        }

        if (state.loading && !state.catalog) {
          const loadingP = document.createElement("p");
          loadingP.className = "panel-sub";
          loadingP.textContent = t("settings.cap.loading", "기능 카탈로그를 불러오는 중…");
          container.append(loadingP);
          return;
        }

        if (!state.catalog || !state.catalog.supported) {
          return;
        }

        const grantedSet = new Set(state.catalog.granted_permissions || []);
        const previewById = state.preview?.featureById || null;
        const previewDiags = state.preview?.diagnostics || [];

        const list = document.createElement("div");
        list.id = "settings-cap-list";
        list.className = "settings-cap-list";

        if (state.catalog.features.length === 0) {
          const emptyP = document.createElement("p");
          emptyP.className = "panel-sub";
          emptyP.textContent = t("settings.cap.empty", "현재 범위에서 표시할 허용된 기능이 없습니다.");
          list.append(emptyP);
        }

        for (const feat of state.catalog.features) {
          const previewFeat = previewById ? previewById.get(feat.id) : null;
          const draft = state.draftChanges[feat.id];
          const displayState = previewFeat ? previewFeat.effective_state : feat.effective_state;
          const isChecked = draft ? draft.enabled : model.isFeatureEnabled(feat);

          const card = document.createElement("article");
          card.className = `settings-cap-card is-state-${displayState}${draft ? " is-dirty" : ""}`;
          card.dataset.featureId = feat.id;
          card.dataset.effectiveState = displayState;

          const top = document.createElement("div");
          top.className = "settings-cap-card-top";
          const titleGroup = document.createElement("div");
          titleGroup.className = "settings-cap-title-group";
          const titleRow = document.createElement("div");
          titleRow.className = "settings-cap-title-row";
          const fid = String(feat.id || "").toLowerCase();
          const capIconName = fid.includes("gitlab") ? "gitlab"
            : (fid.includes("github") ? "github"
            : (fid.includes("jira") ? "jira"
            : (fid.includes("slack") ? "slack"
            : (fid.includes("repo") || fid.includes("git") ? "code-branch"
            : (fid.includes("seat") || fid.includes("companion") ? "users"
            : (fid.includes("connector") || fid.includes("remote") ? "globe"
            : (fid.includes("release") || fid.includes("stage") || fid.includes("deploy") ? "rocket" : "cubes")))))));
          const capIc = window.__nervIcons?.svg?.(capIconName, { size: "sm" });
          if (capIc) titleRow.append(capIc);
          const h4 = document.createElement("strong");
          h4.textContent = t(feat.title_key, feat.id);
          const idTag = document.createElement("code");
          idTag.className = "settings-cap-id";
          idTag.textContent = feat.version ? `${feat.id}@${feat.version}` : feat.id;
          const badge = document.createElement("span");
          badge.className = `provision-cap-state-badge is-${displayState}`;
          badge.dataset.capState = displayState;
          badge.textContent = t(`setup.cap.state.${displayState}`, displayState);
          titleRow.append(h4, idTag, badge);

          const summaryP = document.createElement("p");
          summaryP.className = "settings-cap-summary";
          summaryP.textContent = t(feat.summary_key, "");
          titleGroup.append(titleRow, summaryP);

          const toggleWrap = document.createElement("div");
          toggleWrap.className = "settings-cap-toggle-wrap";
          const sw = document.createElement("md-switch");
          const checked = Boolean(isChecked);
          const isDisabled = !canManage || !feat.configurable || state.saving;
          sw.id = `settings-cap-toggle-${feat.id}`;
          sw.toggleAttribute("selected", checked);
          sw.selected = checked;
          sw.toggleAttribute("disabled", isDisabled);
          sw.disabled = isDisabled;
          sw.setAttribute("aria-label", t("settings.cap.toggleAria", "{id} 기능 전환", { id: feat.id }));
          sw.addEventListener("change", () => {
            const nextEnabled = Boolean(sw.selected);
            sw.toggleAttribute("selected", nextEnabled);
            const origEnabled = model.isFeatureEnabled(feat);
            const nextPatch = buildEffectivePatch(feat, { enabled: nextEnabled });
            const hasProvChange = JSON.stringify(nextPatch.providers || {}) !== JSON.stringify(feat.current_providers || {});
            if (nextEnabled === origEnabled && !hasProvChange) {
              delete state.draftChanges[feat.id];
            } else {
              state.draftChanges[feat.id] = nextPatch;
            }
            runPreview();
          });
          toggleWrap.append(sw);
          top.append(titleGroup, toggleWrap);
          card.append(top);

          // Permissions chips
          if (feat.permissions.length > 0) {
            const permRow = document.createElement("div");
            permRow.className = "settings-cap-perms";
            const permLbl = document.createElement("span");
            permLbl.className = "settings-cap-meta-label";
            permLbl.textContent = t("settings.cap.permissionsLabel", "필요 권한");
            permRow.append(permLbl);
            for (const perm of feat.permissions) {
              const chip = document.createElement("span");
              const ok = grantedSet.has(perm);
              chip.className = `settings-cap-perm-chip ${ok ? "is-granted" : "is-missing"}`;
              chip.textContent = perm;
              permRow.append(chip);
            }
            card.append(permRow);
          }

          // Multi-provider explicit selector (never auto-selected)
          const provGroups = model.providerGroupsForFeature(feat, previewDiags);
          if (provGroups.length > 0) {
            const provBox = document.createElement("div");
            provBox.className = "settings-cap-providers";
            for (const pg of provGroups) {
              const curProv = (draft?.providers && draft.providers[pg.capability]) || feat.current_providers?.[pg.capability] || "";
              const sel = document.createElement("md-outlined-select");
              sel.id = `settings-cap-provider-${feat.id}-${pg.capability.replace(/[^a-zA-Z0-9_-]/g, "_")}`;
              sel.dataset.featureId = feat.id;
              sel.dataset.capability = pg.capability;
              sel.setAttribute("label", `${t("settings.cap.providerLabel", "제공자")}: ${pg.capability}`);
              sel.disabled = !canManage || state.saving;

              const emptyOpt = document.createElement("md-select-option");
              emptyOpt.value = "";
              emptyOpt.setAttribute("value", "");
              if (!curProv) { emptyOpt.selected = true; emptyOpt.setAttribute("selected", ""); }
              const emptyHl = document.createElement("div");
              emptyHl.slot = "headline";
              emptyHl.textContent = t("setup.cap.provider.placeholder", "제공자를 직접 선택하세요 (필수)");
              emptyOpt.append(emptyHl);
              sel.append(emptyOpt);

              for (const cand of pg.candidates) {
                const o = document.createElement("md-select-option");
                o.value = cand.id;
                o.setAttribute("value", cand.id);
                if (cand.id === curProv) { o.selected = true; o.setAttribute("selected", ""); }
                const hl = document.createElement("div");
                hl.slot = "headline";
                hl.textContent = cand.label !== cand.id ? `${cand.label} (${cand.id})` : cand.id;
                o.append(hl);
                sel.append(o);
              }
              sel.value = curProv;
              sel.setAttribute("value", curProv);
              sel.addEventListener("change", () => {
                const chosen = String(sel.value || "").trim();
                const nextPatch = buildEffectivePatch(feat, { providers: { [pg.capability]: chosen } });
                state.draftChanges[feat.id] = nextPatch;
                runPreview();
              });
              provBox.append(sel);
            }
            card.append(provBox);
          }

          // Feature reasons
          const reasons = previewFeat ? previewFeat.reasons : feat.reasons;
          if (reasons && reasons.length > 0) {
            const rBox = document.createElement("div");
            rBox.className = "provision-cap-reasons";
            for (const r of reasons) {
              const rRow = document.createElement("div");
              rRow.className = `provision-cap-reason is-${displayState}`;
              if (r.code) rRow.dataset.reasonCode = r.code;
              const txt = document.createElement("span");
              txt.className = "provision-cap-reason-text";
              txt.textContent = r.message || r.code;
              rRow.append(txt);
              rBox.append(rRow);
            }
            card.append(rBox);
          }

          list.append(card);
        }
        container.append(list);

        // Impact preview & explicit confirmation bar (never auto-saves or auto-cascades)
        if (hasPendingDraft()) {
          const previewPanel = document.createElement("section");
          previewPanel.id = "settings-cap-preview-panel";
          previewPanel.className = `settings-cap-preview-panel${state.preview && !state.preview.valid ? " is-blocked" : " is-ready"}`;

          const pHead = document.createElement("div");
          pHead.className = "settings-cap-preview-head";
          const pTitle = document.createElement("strong");
          pTitle.textContent = state.previewing
            ? t("settings.cap.previewLoading", "변경 영향 미리보기 계산 중…")
            : (state.preview?.valid === false
              ? t("settings.cap.previewBlockedTitle", "변경 영향 미리보기 — 저장 전 확인이 필요합니다")
              : t("settings.cap.previewReadyTitle", "변경 영향 미리보기 — 확인 후 적용할 수 있습니다"));
          pHead.append(pTitle);
          previewPanel.append(pHead);

          if (state.preview) {
            if (state.preview.affected.length > 0) {
              const affBox = document.createElement("div");
              affBox.id = "settings-cap-affected";
              affBox.className = "settings-cap-affected";
              const affLbl = document.createElement("strong");
              affLbl.textContent = t("settings.cap.affectedLabel", "영향받는 기능") + ": ";
              affBox.append(affLbl, document.createTextNode(state.preview.affected.join(", ")));
              previewPanel.append(affBox);
            }

            // Explicit generic-stage preservation note when Git (`repo`) is being disabled
            if (state.draftChanges.repo && state.draftChanges.repo.enabled === false) {
              const genNote = document.createElement("p");
              genNote.id = "settings-cap-generic-preserved-note";
              genNote.className = "settings-cap-generic-note";
              genNote.textContent = t("settings.cap.genericPreservedNote", "Git 저장소 기능을 해제하면 PR·역병합 등 저장소 의존 기능은 영향을 받지만, Git을 사용하지 않는 범용 단계(generic stage)는 그대로 유지됩니다.");
              previewPanel.append(genNote);
            }

            if (state.preview.diagnostics.length > 0) {
              const dList = document.createElement("div");
              dList.id = "settings-cap-preview-diags";
              dList.className = "provision-diag-list";
              for (const d of state.preview.diagnostics) {
                const dRow = document.createElement("div");
                dRow.className = `provision-diag-item is-${d.severity === "error" ? "fail" : "unknown"}`;
                dRow.dataset.diagCode = d.code;
                const dTop = document.createElement("div");
                dTop.className = "provision-diag-top";
                const codeEl = document.createElement("code");
                codeEl.className = "provision-diag-code";
                codeEl.textContent = d.feature_id ? `${d.feature_id} · ${d.code}` : d.code;
                dTop.append(codeEl);
                if (d.capability) {
                  const capEl = document.createElement("code");
                  capEl.className = "provision-diag-field";
                  capEl.textContent = d.capability;
                  dTop.append(capEl);
                }
                dRow.append(dTop);

                if (d.message) {
                  const msgEl = document.createElement("p");
                  msgEl.className = "provision-diag-detail";
                  msgEl.textContent = d.message;
                  dRow.append(msgEl);
                }

                if (d.candidates.length > 0 && d.feature_id && d.capability && canManage) {
                  const candRow = document.createElement("div");
                  candRow.className = "settings-cap-candidates";
                  const candLbl = document.createElement("span");
                  candLbl.textContent = t("settings.cap.altProvidersLabel", "대체 제공자") + ": ";
                  candRow.append(candLbl);
                  for (const cid of d.candidates) {
                    const btn = document.createElement("button");
                    btn.type = "button";
                    btn.className = "provision-cap-reason-action";
                    btn.dataset.altProvider = cid;
                    btn.textContent = cid;
                    btn.onclick = () => {
                      const targetFeat = state.catalog.featureById.get(d.feature_id);
                      if (!targetFeat) return;
                      state.draftChanges[d.feature_id] = buildEffectivePatch(targetFeat, {
                        providers: { [d.capability]: cid },
                      });
                      runPreview();
                    };
                    candRow.append(btn);
                  }
                  dRow.append(candRow);
                }
                dList.append(dRow);
              }
              previewPanel.append(dList);
            }
          }

          const actions = document.createElement("div");
          actions.className = "settings-cap-preview-actions";
          const cancelBtn = document.createElement("md-outlined-button");
          cancelBtn.id = "settings-cap-cancel-btn";
          cancelBtn.type = "button";
          cancelBtn.textContent = t("settings.cap.cancelBtn", "변경 취소");
          cancelBtn.disabled = state.saving;
          cancelBtn.onclick = () => cancelDraft();

          const applyBtn = document.createElement("md-filled-button");
          applyBtn.id = "settings-cap-apply-btn";
          applyBtn.type = "button";
          applyBtn.textContent = state.saving
            ? t("settings.cap.applyingBtn", "적용 중…")
            : t("settings.cap.applyBtn", "영향 확인 후 적용");
          applyBtn.disabled = !canManage || state.previewing || state.saving || !state.preview || !state.preview.valid;
          applyBtn.onclick = () => applyDraft();

          actions.append(cancelBtn, applyBtn);
          previewPanel.append(actions);
          container.append(previewPanel);
        }
      };

      const ctrl = {
        zone: scopeZone,
        workspaceId: scopeWs,
        reload: () => loadCatalog({ syncExtensions: true }),
      };
      activeMount = ctrl;
      loadCatalog();
      return ctrl;
    }

    function handleCapabilityUpdatedEvent(ev) {
      if (!ev || typeof ev !== "object") return;
      if (activeMount && (!ev.zone || ev.zone === activeMount.zone) && (!ev.workspace_id || ev.workspace_id === activeMount.workspaceId)) {
        activeMount.reload();
      } else if (typeof NervSettingsCapabilitiesModel !== "undefined" && typeof request === "function") {
        const ep = NervSettingsCapabilitiesModel.buildEndpoints({
          zone: ev.zone || (typeof zone !== "undefined" ? zone : "secure"),
          workspaceId: ev.workspace_id || (typeof workspaceID !== "undefined" ? workspaceID : ""),
          mode: "workspace",
        });
        request(ep.catalog)
          .then(raw => {
            const parsed = NervSettingsCapabilitiesModel.parseCatalog(raw);
            if (parsed.supported) syncRegistryFromCatalog(parsed);
          })
          .catch(() => { /* ignore background sync error */ });
      }
    }

    return Object.freeze({
      mount,
      syncRegistryFromCatalog,
      handleCapabilityUpdatedEvent,
    });
  })();

  if (typeof globalThis !== "undefined") {
    globalThis.NervSettingsCapabilities = NervSettingsCapabilities;
  }
