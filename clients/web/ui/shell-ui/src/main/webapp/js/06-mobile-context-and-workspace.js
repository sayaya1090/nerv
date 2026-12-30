  // ============================================================================
  // CASE-NERV-823: Workspace Switcher, Menu Application & Mobile Context Chip/Popover
  // Extracted from 05-core-routing-nav.js; state owned by WorkspaceStore, NavStore & DrawerStore.
  // ============================================================================
  function computeWorkspacePickerWidthPx(label) {
    const text = String(label || "").trim();
    if (!text) return 160;
    let units = 0;
    for (const ch of text) {
      const cp = ch.codePointAt(0) || 0;
      units += cp > 0x2e7f ? 1.85 : 1;
    }
    return Math.round(Math.max(160, Math.min(380, units * 8.5 + 72)));
  }

  function syncWorkspacePickerWidth(selector, label) {
    if (!selector) return;
    selector.style.setProperty("--ws-picker-width", computeWorkspacePickerWidthPx(label) + "px");
  }

  function workspaceSwitchResetPath(curPath = appPath()) {
    const p = String(curPath || "");
    if (typeof NervExtensionRegistry !== "undefined") {
      return NervExtensionRegistry.resolveWorkspaceSwitchReset(p);
    }
    if (p.startsWith("/work/")) return "/work";
    if (p.startsWith("/cases/")) return "/cases";
    if (p.startsWith("/releases/")) return "/releases";
    if (p.startsWith("/companions/") || p.startsWith("/seats/")) return "/companions";
    if (p.startsWith("/projects/")) return "/projects";
    if (p.startsWith("/hub/")) return "/hub";
    return null;
  }

  function applyMenu(data) {
    zone = data.zone;
    workspaceID = data.workspace?.workspace_id || "";
    workspaceRole = data.workspace?.role || "";
    nodeAdmin = Boolean(data.node_admin);
    activeWorkspaceName = data.workspace?.name || "";
    WorkspaceStore.setZone(zone);
    WorkspaceStore.setWorkspace(workspaceID, workspaceRole, activeWorkspaceName, nodeAdmin);
    saveWorkspaceID(workspaceID);
    syncWorkspaceURL(true);
    syncScopeContextBadge();
    const selector = $("active-workspace");
    if (selector) {
      const options = (data.workspaces || []).map(ws => [ws.workspace_id, ws.name]);
      const placeholder = t("auth.selectWorkspace", "워크스페이스 선택");
      const allLabel = t("auth.nodeScope", "노드 전체");
      const canResetAll = Boolean(data.node_admin);
      const signature = JSON.stringify([placeholder, allLabel, options, Boolean(workspaceID), canResetAll]);
      if (selector.dataset.options !== signature) {
        const makeMdOpt = (value, label, disabled = false) => {
          const opt = document.createElement("md-select-option");
          opt.setAttribute("value", value);
          if (disabled) opt.setAttribute("disabled", "");
          if (value === workspaceID) {
            opt.setAttribute("selected", "");
            opt.selected = true;
          }
          const headline = document.createElement("div");
          headline.setAttribute("slot", "headline");
          headline.textContent = label;
          opt.append(headline);
          return opt;
        };
        const choices = options.map(([id, name]) => makeMdOpt(id, name));
        if (canResetAll) {
          choices.unshift(makeMdOpt("", workspaceID ? allLabel : placeholder));
        } else if (!workspaceID) {
          choices.unshift(makeMdOpt("", placeholder, true));
        }
        selector.replaceChildren(...choices);
        selector.dataset.options = signature;
      }
      selector.hidden = options.length === 0;
      selector.value = workspaceID;
      const selectedWs = options.find(([id]) => id === workspaceID);
      const activeWsLabel = selectedWs ? selectedWs[1] : (canResetAll ? (workspaceID ? allLabel : placeholder) : placeholder);
      syncWorkspacePickerWidth(selector, activeWsLabel);
      if (!selector.dataset.bound) {
        selector.dataset.bound = "1";
        selector.addEventListener("change", () => {
          const nextWS = selector.value;
          if (hasActiveDirtyForm() && nextWS !== workspaceID && !pending) {
            selector.value = workspaceID;
            pending = {kind: "leave_dirty", targetWorkspace: nextWS};
            $("confirm-body").textContent = t("shell.confirm.leave_dirty_body", "저장하지 않은 변경 사항이 있습니다. 페이지를 이동하면 입력 내용이 사라집니다.");
            openConfirm("shell.confirm.leave_dirty_title", "저장되지 않은 변경 사항", "shell.apply.leave_dirty", "저장하지 않고 이동", {tone: "danger"});
            return;
          }
          clearFormDirty();
          workspaceID = nextWS;
          WorkspaceStore.setWorkspace(workspaceID, workspaceRole, activeWorkspaceName, nodeAdmin);
          emitSessionState();
          const chosenOpt = selector.querySelector(`md-select-option[value="${CSS.escape(workspaceID)}"]`);
          if (chosenOpt) syncWorkspacePickerWidth(selector, chosenOpt.textContent || workspaceID);
          saveWorkspaceID(workspaceID);
          const nextPath = workspaceSwitchResetPath(appPath());
          syncWorkspaceURL(false, nextPath);
          evidenceInvalidated?.("*");
          emitEvidenceInvalidated("*");
          enter(zone);
        });
      }
    }
    document.documentElement.setAttribute("data-zone", zone || "");
    onboardingStatus = data?.onboarding || null;
    menus = typeof NervExtensionRegistry !== "undefined"
      ? NervExtensionRegistry.filterAcceptedServerMenus(data.menus || [], endpoints)
      : (data.menus || []).filter(m => Object.hasOwn(endpoints, m.id) && m.path === "/" + m.id);
    if (typeof NervExtensionRegistry !== "undefined" && typeof NervExtensionRegistry.applyHostPackageManifest === "function") {
      NervExtensionRegistry.applyHostPackageManifest({ menus, zone, workspace_id: workspaceID }, { strictRevoke: false });
    }
    if (typeof syncHostCapabilitiesManifest === "function") {
      syncHostCapabilitiesManifest();
    }
    NavStore.setMenus(menus);
    if ($("zone").value !== zone) $("zone").value = zone;
    manager = Boolean(data.can_manage);
    canSwitchZone = Boolean(data.can_switch_zone ?? manager);
    canOperate = Boolean(data.can_operate ?? manager) && (!manager || zone === "secure");
    WorkspaceStore.setCapabilities({ manager, canOperate, canSwitchZone, onboardingStatus });
    $("zone").disabled = !canSwitchZone;
    $("zone").hidden = !canSwitchZone;
    syncMobileContextChip(data);
    emitSessionState();
    syncAgentDockVisibility();
  }

  function bindMobileContextControls() {
    if (DrawerStore.isMobileContextBound()) return;
    const chip = $("mobile-context-chip");
    const pop = $("mobile-context-popover");
    if (!chip || !pop) return;
    DrawerStore.setMobileContextBound(true);
    chip.addEventListener("click", evt => {
      evt.stopPropagation();
      toggleMobileContextPopover();
    });
    const zoneList = $("mobile-context-zone-list");
    if (zoneList) {
      zoneList.addEventListener("click", evt => {
        const btn = evt.target && evt.target.closest ? evt.target.closest(".mobile-context-zone-btn") : null;
        if (!btn || btn.disabled) return;
        const nextZone = btn.getAttribute("data-zone-value") || "";
        closeMobileContextPopover();
        if (!nextZone || nextZone === zone) return;
        const zoneSel = $("zone");
        if (zoneSel) zoneSel.value = nextZone;
        enter(nextZone);
      });
    }
    document.addEventListener("click", evt => {
      if (!DrawerStore.isMobileContextOpen()) return;
      const anchor = chip.closest ? chip.closest(".mobile-context-anchor") : null;
      if (anchor && anchor.contains(evt.target)) return;
      closeMobileContextPopover();
    });
    document.addEventListener("keydown", evt => {
      if (evt.key === "Escape" && DrawerStore.isMobileContextOpen()) closeMobileContextPopover();
    });
  }

  function openMobileContextPopover() {
    const pop = $("mobile-context-popover");
    const chip = $("mobile-context-chip");
    if (!pop) return;
    if (typeof closeBgOpsPopover === "function") closeBgOpsPopover();
    if (typeof closeInboxDrawer === "function") closeInboxDrawer({skipDockRestore: true});
    if (typeof dockOpen !== "undefined" && dockOpen && typeof setDockDrawerOpen === "function" && window.innerWidth <= 960) {
      setDockDrawerOpen(false);
    }
    DrawerStore.setMobileContextOpen(true);
    pop.hidden = false;
    pop.setAttribute("data-popover-state", NERV_ENUMS.POPOVER_STATE.OPEN);
    if (chip) {
      chip.setAttribute("aria-expanded", "true");
      chip.setAttribute("data-popover-state", NERV_ENUMS.POPOVER_STATE.OPEN);
    }
  }

  function closeMobileContextPopover() {
    const pop = $("mobile-context-popover");
    const chip = $("mobile-context-chip");
    DrawerStore.setMobileContextOpen(false);
    if (pop) {
      pop.hidden = true;
      pop.setAttribute("data-popover-state", NERV_ENUMS.POPOVER_STATE.CLOSED);
    }
    if (chip) {
      chip.setAttribute("aria-expanded", "false");
      chip.setAttribute("data-popover-state", NERV_ENUMS.POPOVER_STATE.CLOSED);
    }
  }

  function toggleMobileContextPopover() {
    if (DrawerStore.isMobileContextOpen()) closeMobileContextPopover();
    else openMobileContextPopover();
  }

  function syncMobileContextChip(data) {
    bindMobileContextControls();
    const chip = $("mobile-context-chip");
    const iconEl = $("mobile-context-zone-icon");
    const labelEl = $("mobile-context-label");
    const wsSec = $("mobile-context-ws-section");
    const wsList = $("mobile-context-ws-list");
    const zoneSec = $("mobile-context-zone-section");
    const zoneList = $("mobile-context-zone-list");
    if (!chip) return;

    const workspaces = Array.isArray(data?.workspaces) ? data.workspaces : [];
    const hasWorkspaces = workspaces.length > 0;
    const canResetAll = Boolean(data?.node_admin);
    const activeZone = zone === NERV_ENUMS.ZONE.OPEN ? NERV_ENUMS.ZONE.OPEN : NERV_ENUMS.ZONE.SECURE;
    const zoneLabel = activeZone === NERV_ENUMS.ZONE.OPEN
      ? t("shell.zone.open", "개방 구역")
      : t("shell.zone.secure", "보안 구역");
    const allLabel = t("auth.nodeScope", "노드 전체");
    const selectedWs = workspaces.find(ws => ws.workspace_id === workspaceID);
    const chipLabel = selectedWs
      ? selectedWs.name
      : (hasWorkspaces ? (canResetAll ? allLabel : t("auth.selectWorkspace", "워크스페이스 선택")) : zoneLabel);

    chip.hidden = !hasWorkspaces && !canSwitchZone;
    chip.setAttribute("data-zone", activeZone);
    chip.setAttribute("data-workspace-id", workspaceID || "");
    const popState = DrawerStore.isMobileContextOpen() ? NERV_ENUMS.POPOVER_STATE.OPEN : NERV_ENUMS.POPOVER_STATE.CLOSED;
    chip.setAttribute("data-popover-state", popState);
    const pop = $("mobile-context-popover");
    if (pop) pop.setAttribute("data-popover-state", popState);
    if (labelEl) labelEl.textContent = chipLabel;
    if (iconEl) {
      iconEl.innerHTML = activeZone === "open"
        ? '<svg class="fa-icon" viewBox="0 0 512 512" aria-hidden="true"><path fill="currentColor" d="M352 256c0 22.2-1.2 43.6-3.3 64l-185.4 0c-2.2-20.4-3.3-41.8-3.3-64s1.2-43.6 3.3-64l185.4 0c2.2 20.4 3.3 41.8 3.3 64zm28.8-64l123.1 0c5.3 20.5 8.1 41.9 8.1 64s-2.8 43.5-8.1 64l-123.1 0c2.1-20.6 3.2-42 3.2-64s-1.1-43.4-3.2-64zm112.6-32l-116.7 0c-10-63.9-29.8-117.4-55.3-151.6c78.3 20.7 142 77.5 171.9 151.6zm-149.1 0l-176.6 0c6.1-36.4 15.5-68.6 27-94.7c10.5-23.6 22.2-40.7 33.5-51.5C239.4 3.2 248.7 0 256 0s16.6 3.2 27.8 13.8c11.3 10.8 23 27.9 33.5 51.5c11.6 26 20.9 58.2 27 94.7zm-209 0L18.6 160C48.6 85.9 112.2 29.1 190.6 8.4C165.1 42.6 145.3 96.1 135.3 160zM8.1 192l123.1 0c-2.1 20.6-3.2 42-3.2 64s1.1 43.4 3.2 64L8.1 320C2.8 299.5 0 278.1 0 256s2.8-43.5 8.1-64zM194.7 446.6c-11.6-26-20.9-58.2-27-94.6l176.6 0c-6.1 36.4-15.5 68.6-27 94.6c-10.5 23.6-22.2 40.7-33.5 51.5C272.6 508.8 263.3 512 256 512s-16.6-3.2-27.8-13.8c-11.3-10.8-23-27.9-33.5-51.5zM135.3 352c10 63.9 29.8 117.4 55.3 151.6C112.2 482.9 48.6 426.1 18.6 352l116.7 0zm358.1 0c-30 74.1-93.6 130.9-171.9 151.6c25.5-34.2 45.2-87.7 55.3-151.6l116.7 0z"/></svg>'
        : '<svg class="fa-icon" viewBox="0 0 512 512" aria-hidden="true"><path fill="currentColor" d="M267.6 4.5L256 0 244.5 4.5 37 85 17.8 92.5 16.6 113c-2.9 49.9 4.9 126.3 37.3 200.9 32.7 75.3 91 150 189.4 192.6l12.7 5.5 12.7-5.5c98.4-42.6 156.7-117.3 189.4-192.6 32.4-74.7 40.2-151 37.3-200.9L494.3 92.5 475.1 85 267.6 4.5zM256 68.7l0 0 176 68.3c-.5 40.9-8.8 96.8-32.6 151.5-26.2 60.3-70.6 118-143.5 153.5l0-373.2z"/></svg>';
    }

    if (wsSec && wsList) {
      wsSec.hidden = !hasWorkspaces;
      wsList.replaceChildren();
      if (hasWorkspaces) {
        const makeWsBtn = (val, text, selected) => {
          const btn = document.createElement("button");
          btn.type = "button";
          btn.className = "mobile-context-ws-btn" + (selected ? " is-active" : "");
          btn.setAttribute("role", "option");
          btn.setAttribute("aria-selected", selected ? "true" : "false");
          btn.setAttribute("data-workspace-value", val);
          const lbl = document.createElement("span");
          lbl.className = "mobile-context-ws-name";
          lbl.textContent = text;
          btn.append(lbl);
          if (selected) {
            const chk = document.createElement("span");
            chk.className = "mobile-context-ws-check";
            const ic = typeof window !== "undefined" && window.__nervIcons?.svg("check", { style: "solid", size: "xs" });
            if (ic) chk.append(ic);
            else chk.textContent = "✓";
            btn.append(chk);
          }
          btn.addEventListener("click", () => {
            closeMobileContextPopover();
            const selector = $("active-workspace");
            if (selector && val !== workspaceID) {
              selector.value = val;
              selector.dispatchEvent(new Event("change", {bubbles: true}));
            }
          });
          return btn;
        };
        if (canResetAll) {
          wsList.append(makeWsBtn("", allLabel, !workspaceID));
        }
        for (const ws of workspaces) {
          wsList.append(makeWsBtn(ws.workspace_id, ws.name || ws.workspace_id, ws.workspace_id === workspaceID));
        }
        if (nodeAdmin || manager) {
          const addBtn = document.createElement("button");
          addBtn.type = "button";
          addBtn.className = "mobile-context-ws-btn is-action";
          addBtn.textContent = t("shell.mobileContext.newWorkspace", "+ 새 워크스페이스");
          addBtn.addEventListener("click", () => {
            closeMobileContextPopover();
            go("/workspaces/new");
          });
          wsList.append(addBtn);
        }
      }
    }

    if (zoneSec && zoneList) {
      zoneSec.hidden = !canSwitchZone;
      for (const btn of zoneList.querySelectorAll(".mobile-context-zone-btn")) {
        const val = btn.getAttribute("data-zone-value") || "";
        const isCurrent = val === activeZone;
        btn.classList.toggle("is-active", isCurrent);
        btn.setAttribute("aria-checked", isCurrent ? "true" : "false");
        btn.disabled = !canSwitchZone;
      }
    }
  }
