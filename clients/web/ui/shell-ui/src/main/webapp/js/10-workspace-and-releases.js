  function renderWorkspaceProjects(holder, source, detail = "") {
    const data = JSON.parse(source);
    const scope = data.project_workspace || "";
    const projects = data.workspace_projects || [];
    const targets = data.projects || [];
    const canEdit = Boolean(data.can_manage_workspace_projects);
    const projectCasesMap = data.project_cases || {};
    const targetById = new Map(targets.map(item => [item.project_id, item]));

    if (wpUiState.scope !== scope) {
      wpUiState.scope = scope;
      wpUiState.formOpen = false;
      wpUiState.editingId = "";
      wpUiState.search = "";
      wpUiState.expandedCases = new Set();
    }
    const routeDetail = String(detail || "").replace(/^\/+|\/+$/g, "");
    if (routeDetail === "new") {
      wpUiState.formOpen = canEdit;
      wpUiState.editingId = "";
    } else if (routeDetail.endsWith("/edit")) {
      const targetId = safeDecodeURIComponent(routeDetail.slice(0, -5));
      if (canEdit && projects.some(p => p.project_id === targetId)) {
        wpUiState.formOpen = true;
        wpUiState.editingId = targetId;
      } else {
        wpUiState.formOpen = false;
        wpUiState.editingId = "";
      }
    } else {
      wpUiState.formOpen = false;
      wpUiState.editingId = "";
    }

    const add = (parent, tag, label, cls) => {
      const el = document.createElement(tag);
      if (cls) el.className = cls;
      if (label !== undefined && label !== null && label !== "") el.textContent = label;
      parent.append(el);
      return el;
    };
    const svgIcon = (viewBox, pathD, cls = "fa-icon") => {
      const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
      svg.setAttribute("class", cls);
      svg.setAttribute("viewBox", viewBox);
      svg.setAttribute("aria-hidden", "true");
      const path = document.createElementNS("http://www.w3.org/2000/svg", "path");
      path.setAttribute("fill", "currentColor");
      path.setAttribute("d", pathD);
      svg.append(path);
      return svg;
    };
    const ICON_PLUS = ["0 0 448 512", "M256 64c0-17.7-14.3-32-32-32s-32 14.3-32 32l0 160-160 0c-17.7 0-32 14.3-32 32s14.3 32 32 32l160 0 0 160c0 17.7 14.3 32 32 32s32-14.3 32-32l0-160 160 0c17.7 0 32-14.3 32-32s-14.3-32-32-32l-160 0 0-160z"];
    const ICON_EDIT = ["0 0 512 512", "M441 58.9L453.1 71c9.4 9.4 9.4 24.6 0 33.9L424 134.1 377.9 88 407 58.9c9.4-9.4 24.6-9.4 33.9 0zM209.8 256.2L344 121.9 390.1 168 255.8 302.2c-2.9 2.9-6.5 5-10.4 6.1l-58.5 16.7 16.7-58.5c1.1-3.9 3.2-7.5 6.1-10.4zM373.1 25L175.8 222.2c-8.7 8.7-15 19.4-18.3 31.1l-28.6 100c-2.4 8.4-.1 17.4 6.1 23.6s15.2 8.5 23.6 6.1l100-28.6c11.8-3.4 22.5-9.7 31.1-18.3L487 138.9c28.1-28.1 28.1-73.7 0-101.8L474.9 25C446.8-3.1 401.2-3.1 373.1 25zM88 64C39.4 64 0 103.4 0 152L0 424c0 48.6 39.4 88 88 88l272 0c48.6 0 88-39.4 88-88l0-112c0-13.3-10.7-24-24-24s-24 10.7-24 24l0 112c0 22.1-17.9 40-40 40L88 464c-22.1 0-40-17.9-40-40l0-272c0-22.1 17.9-40 40-40l112 0c13.3 0 24-10.7 24-24s-10.7-24-24-24L88 64z"];
    const ICON_TRASH = ["0 0 448 512", "M170.5 51.6L151.5 80l145 0-19-28.4c-1.5-2.2-4-3.6-6.7-3.6l-93.7 0c-2.7 0-5.2 1.3-6.7 3.6zm147-26.6L354.2 80 368 80l48 0 8 0c13.3 0 24 10.7 24 24s-10.7 24-24 24l-8 0 0 304c0 44.2-35.8 80-80 80l-224 0c-44.2 0-80-35.8-80-80l0-304-8 0c-13.3 0-24-10.7-24-24S10.7 80 24 80l8 0 48 0 13.8 0 36.7-55.1C140.9 9.4 158.4 0 177.1 0l93.7 0c18.7 0 36.2 9.4 46.6 24.9zM80 128l0 304c0 17.7 14.3 32 32 32l224 0c17.7 0 32-14.3 32-32l0-304L80 128zm80 64l0 208c0 8.8-7.2 16-16 16s-16-7.2-16-16l0-208c0-8.8 7.2-16 16-16s16 7.2 16 16zm80 0l0 208c0 8.8-7.2 16-16 16s-16-7.2-16-16l0-208c0-8.8 7.2-16 16-16s16 7.2 16 16zm80 0l0 208c0 8.8-7.2 16-16 16s-16-7.2-16-16l0-208c0-8.8 7.2-16 16-16s16 7.2 16 16z"];
    const ICON_FOLDER = ["0 0 576 512", "M88.7 223.8L0 375.8 0 96C0 60.7 28.7 32 64 32l117.5 0c17 0 33.3 6.7 45.3 18.7l26.5 26.5c12 12 28.3 18.7 45.3 18.7L416 96c35.3 0 64 28.7 64 64l0 32-336 0c-22.8 0-43.8 12.1-55.3 31.8zm27.6 16.1C122.1 230 132.6 224 144 224l400 0c11.5 0 22 6.2 27.7 16.1s5.7 22.2-.1 32.1l-112 192C453.9 474 443.4 480 432 480L32 480c-11.5 0-22-6.2-27.7-16.1s-5.7-22.2 .1-32.1l112-192z"];
    const ICON_SEARCH = ["0 0 512 512", "M416 208c0 45.9-14.9 88.3-40 122.7L502.6 457.4c12.5 12.5 12.5 32.8 0 45.3s-32.8 12.5-45.3 0L330.7 376c-34.4 25.2-76.8 40-122.7 40C93.1 416 0 322.9 0 208S93.1 0 208 0S416 93.1 416 208zM208 352a144 144 0 1 0 0-288 144 144 0 1 0 0 288z"];

    const section = add(holder, "section", "", "proj-manager wp-manager");
    const head = add(section, "div", "", "proj-manager-head");
    const titleBox = add(head, "div", "", "proj-manager-title");
    const titleRow = add(titleBox, "div", "", "wp-title-row");
    add(titleRow, "h2", t("releases.workProjects", "프로젝트"));
    add(titleRow, "span", t("projects.count", "{count}개", {count: projects.length}), "badge neutral");
    add(titleBox, "p", t("projects.subtitle", "프로젝트별 저장소, 외부 자원, 배포 대상 및 연결된 케이스를 한눈에 보고 관리합니다."), "proj-manager-desc");

    const headActions = add(head, "div", "", "wp-head-actions");
    const formSlot = add(section, "div", "", "wp-form-slot");
    const gridSlot = add(section, "div", "", "wp-grid-slot");

    let searchInput = null;
    if (projects.length >= 2) {
      const searchWrap = add(headActions, "div", "", "wp-search-wrap");
      searchInput = add(searchWrap, "md-outlined-text-field", "", "wp-search-input");
      searchInput.setAttribute("type", "search");
      searchInput.id = "wp-search";
      const searchLbl = t("projects.searchPlaceholder", "프로젝트 이름, ID, 저장소로 검색…");
      searchInput.setAttribute("label", searchLbl);
      searchInput.setAttribute("placeholder", searchLbl);
      searchInput.setAttribute("aria-label", searchLbl);
      const sIcon = svgIcon(ICON_SEARCH[0], ICON_SEARCH[1], "fa-icon wp-search-icon");
      sIcon.setAttribute("slot", "leading-icon");
      searchInput.append(sIcon);
      searchInput.value = wpUiState.search;
      searchInput.addEventListener("input", () => {
        wpUiState.search = searchInput.value;
        renderCards();
      });
    }

    const newBtnSlot = add(headActions, "div", "", "wp-new-btn-slot");
    function renderNewButton() {
      newBtnSlot.replaceChildren();
      if (!canEdit || wpUiState.formOpen) return;
      const btn = add(newBtnSlot, "md-filled-button");
      btn.id = "wp-new-btn";
      btn.type = "button";
      const ic = svgIcon(ICON_PLUS[0], ICON_PLUS[1]);
      ic.setAttribute("slot", "icon");
      btn.append(ic, document.createTextNode(t("projects.new", "새 프로젝트")));
      btn.onclick = () => openEditor("");
    }

    function openEditor(projectId) {
      wpUiState.formOpen = true;
      wpUiState.editingId = projectId || "";
      syncURL(projectId ? ("/projects/" + encodeURIComponent(projectId) + "/edit") : "/projects/new", false);
      renderNewButton();
      renderForm();
      renderCards();
      formSlot.scrollIntoView?.({behavior: "smooth", block: "nearest"});
      const focusTarget = formSlot.querySelector(projectId ? "#wp-name" : "#wp-name");
      focusTarget?.focus?.();
    }
    function closeEditor() {
      wpUiState.formOpen = false;
      wpUiState.editingId = "";
      syncURL("/projects", false);
      renderNewButton();
      renderForm();
      renderCards();
    }

    function renderForm() {
      formSlot.replaceChildren();
      if (!canEdit || !wpUiState.formOpen) return;
      const p = wpUiState.editingId ? projects.find(item => item.project_id === wpUiState.editingId) : null;
      const linkedCases = p ? (projectCasesMap[p.project_id] || []) : [];

      const card = add(formSlot, "div", "", "proj-form-card wp-form-card");
      const fHead = add(card, "div", "", "wp-form-head");
      const fTitle = add(fHead, "div", "", "wp-form-title");
      add(fTitle, "h3", p
        ? `${t("projects.editTitle", "프로젝트 편집")} · ${p.name}`
        : t("projects.createTitle", "새 프로젝트 만들기"));
      if (p) add(fTitle, "code", p.project_id, "proj-id-chip");
      const closeBtn = add(fHead, "md-text-button", t("projects.cancel", "취소"));
      closeBtn.type = "button";
      closeBtn.onclick = closeEditor;

      const form = add(card, "form", "", "workspace-project-editor");
      const grid = add(form, "div", "", "user-form-grid wp-form-grid");

      const makeField = (id, label, tag, value, opts = {}) => {
        const wrap = add(grid, "label", "", opts.full ? "form-span-full" : "");
        add(wrap, "span", label);
        const control = add(wrap, tag);
        control.id = id;
        control.value = value || "";
        if (opts.placeholder) control.placeholder = opts.placeholder;
        if (opts.required) control.required = true;
        if (opts.pattern) control.pattern = opts.pattern;
        if (opts.readOnly) control.readOnly = true;
        if (opts.rows) control.rows = opts.rows;
        if (opts.hint) add(wrap, "small", opts.hint, "wp-field-hint");
        return control;
      };

      const name = makeField("wp-name", t("projects.name", "프로젝트 이름"), "input", p?.name, {
        required: true,
        placeholder: t("projects.namePlaceholder", "예: 결제 서비스")
      });
      const id = makeField("wp-id", t("projects.id", "프로젝트 ID"), "input", p?.project_id, {
        required: true,
        pattern: "[a-z0-9][a-z0-9_\\-]{0,63}",
        readOnly: Boolean(p),
        placeholder: "payments-service",
        hint: p
          ? t("projects.idLocked", "생성 후 ID는 변경할 수 없습니다")
          : t("projects.idHint", "소문자, 숫자, 하이픈(-), 밑줄(_)만 사용 (생성 후 변경 불가)")
      });

      if (!p) {
        let manualId = false;
        id.addEventListener("input", () => { manualId = id.value.trim().length > 0; });
        name.addEventListener("input", () => {
          if (manualId) return;
          const slug = name.value.trim().toLowerCase()
            .replace(/[^a-z0-9_-]+/g, "-")
            .replace(/^-+|-+$/g, "")
            .slice(0, 64);
          if (/^[a-z0-9]/.test(slug)) id.value = slug;
        });
      }

      const description = makeField("wp-description", t("projects.description", "프로젝트 설명"), "textarea", p?.description, {
        full: true,
        rows: 3,
        placeholder: t("projects.descriptionPlaceholder", "프로젝트의 목적, 담당 서비스 범위, 릴리즈 시 참고할 컨텍스트를 입력하세요.")
      });

      const makeChipSection = (sectionId, label, items, selectedValues, emptyText, extraHint) => {
        const box = add(form, "div", "", "wp-chip-section");
        box.id = sectionId;
        const headRow = add(box, "div", "", "wp-section-head");
        add(headRow, "span", label, "wp-section-label");
        const countBadge = add(headRow, "span", "", "badge neutral");
        const chips = [];
        const syncCount = () => {
          const picked = chips.filter(c => c.selected).length;
          countBadge.textContent = items.length ? `${picked} / ${items.length}` : "0";
        };
        if (!items.length) {
          add(box, "p", emptyText, "panel-sub");
        } else {
          const chipSet = add(box, "md-chip-set");
          for (const [val, title] of items) {
            const chip = add(chipSet, "md-filter-chip");
            chip.setAttribute("label", title);
            chip.label = title;
            chip.dataset.value = val;
            chip.selected = (selectedValues || []).includes(val);
            chip.addEventListener("click", () => setTimeout(syncCount, 0));
            chips.push(chip);
          }
        }
        syncCount();
        if (extraHint) add(box, "p", extraHint, "wp-field-hint");
        return () => chips.filter(c => c.selected).map(c => c.dataset.value);
      };

      const repoOptions = (data.project_repositories || []).map(r => [r, r]);
      const getRepos = makeChipSection(
        "wp-repos",
        t("projects.repositories", "저장소"),
        repoOptions,
        p?.repositories,
        t("projects.repositoriesEmpty", "워크스페이스에 할당된 저장소가 없습니다.")
      );

      const ownerByTarget = new Map();
      for (const proj of projects) {
        if (proj === p) continue;
        for (const tid of proj.deployment_targets || []) ownerByTarget.set(tid, proj.name || proj.project_id);
      }
      const availableTargets = targets.filter(target => !ownerByTarget.has(target.project_id));
      const assignedOtherNote = targets
        .filter(target => ownerByTarget.has(target.project_id))
        .map(target => `${target.name || target.project_id} → ${ownerByTarget.get(target.project_id)}`);
      const getTargets = makeChipSection(
        "wp-targets",
        t("releases.tab.projects", "배포 대상"),
        availableTargets.map(target => [target.project_id, formatNamedId(target.name || target.project_id, target.repo_id)]),
        p?.deployment_targets,
        t("projects.targetsEmpty", "선택 가능한 배포 대상이 없습니다."),
        assignedOtherNote.length
          ? t("projects.targetsAssignedElsewhere", "다른 프로젝트에 이미 연결된 배포 대상: {items}", {items: assignedOtherNote.join(", ")})
          : ""
      );

      const resBox = add(form, "div", "", "wp-chip-section wp-resources-section");
      const resHead = add(resBox, "div", "", "wp-section-head");
      const resTitleWrap = add(resHead, "div", "", "wp-section-title-wrap");
      add(resTitleWrap, "span", t("projects.resources", "외부 자원"), "wp-section-label");
      add(resTitleWrap, "small", t("projects.resourcesHint", "커넥터와 외부 자원 ID(예: org/repo, PROJ-KEY)를 연결합니다."), "wp-field-hint");
      const connectors = data.project_connectors || [];
      const resourceRows = add(resBox, "div", "", "wp-resource-list");
      function addResource(connector, ref) {
        const row = add(resourceRows, "div", "", "project-resource-row");
        const select = add(row, "md-outlined-select", "", "wp-input wp-resource-select");
        const connLbl = t("projects.connector", "커넥터");
        select.setAttribute("label", connLbl);
        select.setAttribute("aria-label", connLbl);
        const connChoices = [...connectors];
        if (connector && !connChoices.includes(connector)) connChoices.push(connector);
        const chosenConn = connector || connChoices[0] || "";
        for (const key of connChoices) {
          const opt = add(select, "md-select-option", "");
          opt.setAttribute("value", key);
          if (key === chosenConn) {
            opt.setAttribute("selected", "");
            opt.selected = true;
          }
          add(opt, "div", key).setAttribute("slot", "headline");
        }
        select.value = chosenConn;
        const input = add(row, "md-outlined-text-field", "", "wp-input wp-resource-input");
        const resLbl = t("projects.resourceId", "자원 ID");
        input.setAttribute("label", resLbl);
        input.setAttribute("aria-label", resLbl);
        input.setAttribute("placeholder", t("projects.resourceIdPlaceholder", "예: org/repo 또는 PROJ-KEY"));
        input.setAttribute("required", "");
        input.value = ref || "";
        const removeBtn = add(row, "md-text-button", t("projects.removeResource", "삭제"), "wp-resource-remove");
        removeBtn.type = "button";
        removeBtn.onclick = () => row.remove();
      }
      for (const item of p?.resources || []) {
        const split = item.indexOf(":");
        if (split > 0) addResource(item.slice(0, split), item.slice(split + 1));
      }
      if (connectors.length) {
        const addResBtn = add(resHead, "md-outlined-button");
        addResBtn.type = "button";
        addResBtn.id = "wp-add-resource";
        const ic = svgIcon(ICON_PLUS[0], ICON_PLUS[1]);
        ic.setAttribute("slot", "icon");
        addResBtn.append(ic, document.createTextNode(t("projects.addResource", "자원 추가")));
        addResBtn.onclick = () => {
          addResource(connectors[0] || "", "");
          resourceRows.lastElementChild?.querySelector(".wp-resource-input")?.focus?.();
        };
      } else if (!resourceRows.children.length) {
        add(resBox, "p", t("projects.resourcesEmpty", "워크스페이스에 연결된 커넥터가 없습니다."), "panel-sub");
      }

      const status = add(form, "div", "", "wp-form-error");
      status.setAttribute("role", "alert");
      status.hidden = true;

      const actions = add(form, "div", "", "wp-form-actions");
      const saveBtn = add(actions, "md-filled-button", p ? t("projects.save", "저장") : t("projects.create", "프로젝트 생성"));
      saveBtn.setAttribute("type", "submit");
      saveBtn.type = "submit";
      saveBtn.id = "wp-save-btn";
      const cancelBtn = add(actions, "md-outlined-button", t("projects.cancel", "취소"));
      cancelBtn.type = "button";
      cancelBtn.id = "wp-cancel-btn";
      cancelBtn.onclick = closeEditor;

      if (p) {
        const deleteBtn = add(actions, "md-outlined-button", t("projects.delete", "프로젝트 삭제"), "proj-btn-danger");
        deleteBtn.type = "button";
        deleteBtn.id = "wp-delete-btn";
        if (linkedCases.length > 0) {
          deleteBtn.disabled = true;
          deleteBtn.title = t("projects.deleteBlockedByCases", "연결된 케이스({count}건)가 있어 삭제할 수 없습니다.", {count: linkedCases.length});
        } else {
          deleteBtn.onclick = () => deleteWorkspaceProject(p, scope);
        }
      }

      form.onsubmit = async e => {
        e.preventDefault();
        if (workspaceID !== scope || !form.isConnected || saveBtn.disabled) return;
        status.hidden = true;
        status.textContent = "";
        if (!form.reportValidity()) return;
        const body = {
          project_id: id.value.trim(),
          name: name.value.trim(),
          description: description.value.trim(),
          repositories: getRepos(),
          resources: Array.from(resourceRows.children)
            .map(row => {
              const c = row.querySelector(".wp-resource-select")?.value?.trim() || "";
              const r = row.querySelector(".wp-resource-input")?.value?.trim() || "";
              return c && r ? `${c}:${r}` : "";
            })
            .filter(Boolean),
          deployment_targets: getTargets()
        };
        saveBtn.disabled = true;
        const prevLabel = saveBtn.textContent;
        saveBtn.textContent = t("projects.saving", "저장 중…");
        try {
          await request("/api/workspace/projects", {
            method: p ? "PUT" : "POST",
            headers: {"Content-Type": "application/json"},
            body: JSON.stringify(body)
          });
          if (workspaceID === scope) {
            wpUiState.formOpen = false;
            wpUiState.editingId = "";
            syncURL("/projects", true);
            await refresh();
            showToast(t("projects.saved", "프로젝트에 반영했습니다."));
          }
        } catch (err) {
          status.textContent = err.message;
          status.hidden = false;
        } finally {
          saveBtn.disabled = false;
          saveBtn.textContent = prevLabel;
        }
      };
    }

    function renderCards() {
      gridSlot.replaceChildren();
      if (!projects.length && !wpUiState.formOpen) {
        const empty = add(gridSlot, "div", "", "proj-empty");
        empty.append(svgIcon(ICON_FOLDER[0], ICON_FOLDER[1], "fa-icon wp-empty-icon"));
        add(empty, "h3", t("projects.empty", "등록된 프로젝트가 없습니다."));
        add(empty, "p", t("projects.emptyDesc", "프로젝트를 등록하면 저장소, 외부 자원, 배포 대상을 묶어 케이스와 릴리즈 계획에 자동으로 연결할 수 있습니다."));
        if (canEdit) {
          const cta = add(empty, "md-filled-button");
          cta.id = "wp-empty-new-btn";
          cta.type = "button";
          const ic = svgIcon(ICON_PLUS[0], ICON_PLUS[1]);
          ic.setAttribute("slot", "icon");
          cta.append(ic, document.createTextNode(t("projects.new", "새 프로젝트")));
          cta.onclick = () => openEditor("");
        }
        return;
      }
      if (!projects.length) return;

      const q = (wpUiState.search || "").trim().toLowerCase();
      const filtered = q ? projects.filter(p => {
        const hay = [
          p.project_id, p.name, p.description,
          ...(p.repositories || []),
          ...(p.resources || []),
          ...(p.deployment_targets || []).map(tid => {
            const tgt = targetById.get(tid);
            return tgt ? `${tid} ${tgt.name || ""} ${tgt.repo_id || ""}` : tid;
          })
        ].join(" ").toLowerCase();
        return hay.includes(q);
      }) : projects;

      if (!filtered.length) {
        const empty = add(gridSlot, "div", "", "proj-empty wp-search-empty");
        add(empty, "p", t("projects.searchEmpty", "검색 조건에 맞는 프로젝트가 없습니다."));
        return;
      }

      const grid = add(gridSlot, "div", "", "proj-grid wp-grid");
      for (const p of filtered) {
        const cases = projectCasesMap[p.project_id] || [];
        const isEditing = wpUiState.formOpen && wpUiState.editingId === p.project_id;
        const card = add(grid, "article", "", "proj-card wp-card" + (isEditing ? " is-editing" : ""));
        card.dataset.projectId = p.project_id;

        const cHead = add(card, "div", "", "proj-card-head");
        const cTitle = add(cHead, "div", "", "proj-card-title");
        add(cTitle, "h3", p.name || p.project_id);
        add(cTitle, "code", p.project_id, "proj-id-chip");

        const badges = add(cHead, "div", "", "proj-card-badges");
        if ((p.repositories || []).length) {
          add(badges, "span", `${t("projects.repositories", "저장소")} ${p.repositories.length}`, "badge neutral");
        }
        if ((p.deployment_targets || []).length) {
          add(badges, "span", `${t("releases.tab.projects", "배포 대상")} ${p.deployment_targets.length}`, "badge neutral");
        }
        if (cases.length) {
          add(badges, "span", `${t("menu.cases", "케이스")} ${cases.length}`, "badge");
        }

        if (p.description) {
          const desc = add(card, "div", "", "proj-card-desc");
          renderMarkdown(desc, p.description);
        } else {
          add(card, "p", t("projects.noDescription", "등록된 설명이 없습니다."), "proj-card-desc is-muted");
        }

        const metaWrap = add(card, "div", "", "wp-meta-rows");
        const addMetaRow = (label, items, renderItem) => {
          const row = add(metaWrap, "div", "", "wp-meta-row");
          add(row, "span", label, "wp-meta-label");
          const list = add(row, "div", "", "wp-tag-list");
          if (!items.length) {
            add(list, "span", t("projects.noneLinked", "미지정"), "wp-meta-empty");
          } else {
            for (const item of items) renderItem(list, item);
          }
        };

        addMetaRow(t("projects.repositories", "저장소"), p.repositories || [], (list, repo) => {
          add(list, "code", repo, "wp-tag is-mono");
        });
        addMetaRow(t("releases.tab.projects", "배포 대상"), p.deployment_targets || [], (list, tid) => {
          const tgt = targetById.get(tid);
          const text = tgt ? formatNamedId(tgt.name || tid, tgt.repo_id) : tid;
          add(list, "span", text, "wp-tag");
        });
        if ((p.resources || []).length) {
          addMetaRow(t("projects.resources", "외부 자원"), p.resources, (list, res) => {
            add(list, "code", res, "wp-tag is-mono is-resource");
          });
        }

        if (cases.length) {
          const caseBox = add(card, "div", "", "wp-cases-box");
          const caseHead = add(caseBox, "div", "", "wp-cases-head");
          add(caseHead, "span", t("projects.casesTitle", "연결된 케이스"), "wp-meta-label");
          add(caseHead, "span", String(cases.length), "badge neutral");
          const caseList = add(caseBox, "div", "", "wp-cases-list");
          const expanded = wpUiState.expandedCases.has(p.project_id);
          const visible = expanded ? cases : cases.slice(0, 4);
          for (const item of visible) {
            const link = add(caseList, "a", "", "wp-case-link");
            link.href = BASE + "/cases/" + encodeURIComponent(item.id);
            link.onclick = e => {
              if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) return;
              e.preventDefault();
              go("/cases/" + encodeURIComponent(item.id));
            };
            add(link, "code", item.id, "wp-case-id");
            add(link, "span", item.goal || "", "wp-case-goal");
            if (item.state) add(link, "span", item.state, "wp-case-state");
          }
          if (cases.length > 4) {
            const toggle = add(caseBox, "button", expanded
              ? t("projects.casesLess", "접기")
              : t("projects.casesMore", "더 보기 (+{count}건)", {count: cases.length - 4}), "wp-cases-toggle");
            toggle.type = "button";
            toggle.onclick = () => {
              if (expanded) wpUiState.expandedCases.delete(p.project_id);
              else wpUiState.expandedCases.add(p.project_id);
              renderCards();
            };
          }
        }

        if (canEdit) {
          const footer = add(card, "div", "", "proj-card-actions");
          const editBtn = add(footer, "md-outlined-button");
          editBtn.type = "button";
          editBtn.dataset.wpEdit = p.project_id;
          const eIc = svgIcon(ICON_EDIT[0], ICON_EDIT[1]);
          eIc.setAttribute("slot", "icon");
          editBtn.append(eIc, document.createTextNode(t("projects.edit", "편집")));
          editBtn.onclick = () => openEditor(p.project_id);

          const delBtn = add(footer, "md-text-button", "", "proj-btn-danger");
          delBtn.type = "button";
          delBtn.dataset.wpDelete = p.project_id;
          const dIc = svgIcon(ICON_TRASH[0], ICON_TRASH[1]);
          dIc.setAttribute("slot", "icon");
          delBtn.append(dIc, document.createTextNode(t("projects.removeResource", "삭제")));
          if (cases.length > 0) {
            delBtn.disabled = true;
            delBtn.title = t("projects.deleteBlockedByCases", "연결된 케이스({count}건)가 있어 삭제할 수 없습니다.", {count: cases.length});
          } else {
            delBtn.onclick = () => deleteWorkspaceProject(p, scope);
          }
        }
      }
    }

    renderNewButton();
    renderForm();
    renderCards();
  }

  function saveProject(projectJson, isUpdate, projectId, onDone) {
    const pid = String(projectId || "").trim();
    const path = isUpdate && pid ? ("/api/projects/" + encodeURIComponent(pid)) : "/api/projects";
    return postManagerAction(path, String(projectJson || "{}"), {
      workspaceAdmin: Boolean(workspaceID),
      method: isUpdate && pid ? "PUT" : "POST",
      onResult: res => { if (typeof onDone === "function") onDone(JSON.stringify(res || {})); },
      onError: err => { if (typeof onDone === "function") onDone(JSON.stringify({__nerv_error: String(err?.message || err || "error")})); },
      doneNotice: res => isUpdate
        ? t("shell.done.project_updated", "배포 대상을 수정했습니다 ({id}).", {id: res?.project?.project_id || pid})
        : t("shell.done.project_created", "새 배포 대상을 추가했습니다 ({id}).", {id: res?.project?.project_id || pid})
    });
  }
  async function validateProject(projectId, onResult) {
    const pid = String(projectId || "").trim();
    if (!pid || (!manager && workspaceRole !== "admin") || zone !== "secure") {
      if (typeof onResult === "function") onResult("{}");
      return;
    }
    const current = epoch;
    try {
      const rep = await request("/api/projects/" + encodeURIComponent(pid) + "/validate", {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: "{}"
      });
      if (current === epoch && typeof onResult === "function") onResult(JSON.stringify(rep || {}));
    } catch (err) {
      if (current === epoch) {
        fail(err);
        if (typeof onResult === "function") onResult(JSON.stringify({__nerv_error: String(err?.message || err || "error")}));
      }
    }
  }
  function updateReleasePlan(releaseId, patchJson) {
    return postManagerAction("/api/releases/" + encodeURIComponent(releaseId), String(patchJson || "{}"), {
      workspaceCreate:Boolean(workspaceID), method: "PATCH",
      doneNotice: res => t("shell.done.release_updated", "릴리즈 계획을 수정했습니다 ({id}).", {id: res?.release?.release_id || releaseId})
    });
  }
  function applyOptimisticMilestonePatch(row, milestoneId, patch) {
    const rel = row?.release || row;
    if (!rel) return false;
    const sched = Array.isArray(rel.test_schedule) ? rel.test_schedule : [];
    let changed = false;
    let targetMilestone = null;
    for (const m of sched) {
      if (!m || m.milestone_id !== milestoneId) continue;
      targetMilestone = m;
      if (patch.status && m.status !== patch.status) { m.status = patch.status; changed = true; }
      if (patch.artifact_uri) { m.artifact_uri = patch.artifact_uri; changed = true; }
      if (patch.waive_decision_id) { m.waive_decision_id = patch.waive_decision_id; changed = true; }
      if (Array.isArray(patch.checklist)) {
        m.checklist = patch.checklist.map((item, idx) => ({
          id: String(item?.id || `chk-${idx + 1}`),
          label: String(item?.label || ""),
          checked: Boolean(item?.checked)
        }));
        changed = true;
        const anyChecked = m.checklist.some(it => it.checked);
        const curStatus = String(m.status || "").trim();
        if (!String(m.workflow || "").trim() && anyChecked && (!curStatus || curStatus === "pending")) {
          m.status = "running";
        }
      }
      break;
    }
    if (!changed || !targetMilestone) return false;
    const relProj = String(rel.project_id || "").trim();
    const targetStage = String(targetMilestone.stage_id || relProj).trim();
    const isPassed = st => st === "passed" || st === "waived";
    let allPassed = 0, allTotal = 0, allFailed = 0;
    let stagePassed = 0, stageTotal = 0, stageFailed = 0;
    for (const m of sched) {
      if (!m) continue;
      const st = String(m.status || "").trim();
      allTotal++;
      if (isPassed(st)) allPassed++;
      else if (st === "failed") allFailed++;
      const mStage = String(m.stage_id || "").trim();
      if (targetStage && (mStage === targetStage || (!mStage && targetStage === relProj))) {
        stageTotal++;
        if (isPassed(st)) stagePassed++;
        else if (st === "failed") stageFailed++;
      }
    }
    if (rel.state === "planning" && ["running", "passed", "failed", "waived"].includes(String(targetMilestone.status || "").trim())) {
      rel.state = "testing";
    }
    if (row && typeof row === "object") {
      if (row.readiness && typeof row.readiness === "object") {
        row.readiness.milestones_passed = allPassed;
        row.readiness.milestones_total = allTotal;
        if (allPassed < allTotal || allFailed > 0) row.readiness.ready = false;
      }
      if (targetStage && row.stage_readiness && typeof row.stage_readiness === "object") {
        const sr = row.stage_readiness[targetStage];
        if (sr && typeof sr === "object") {
          sr.milestones_passed = stagePassed;
          sr.milestones_total = stageTotal;
          if (stagePassed < stageTotal || stageFailed > 0) sr.ready = false;
        }
      }
    }
    return true;
  }
  function optimisticUpdateReleaseMilestone(releaseId, milestoneId, patch) {
    const view = mountedReleases;
    if (!view || view.zone !== zone || $("nerv-view")?.dataset?.screen !== "releases") return;
    const rows = Array.isArray(view.body?.releases) ? view.body.releases : [];
    let changed = false;
    for (const row of rows) {
      const rel = row?.release || row;
      if (!rel || rel.release_id !== releaseId) continue;
      changed = applyOptimisticMilestonePatch(row, milestoneId, patch);
      break;
    }
    if (!changed) return;
    const source = JSON.stringify(view.body);
    const update = panels.size > 0;
    if (!update) {
      runPageCleanups();
      $("nerv-view").replaceChildren();
    }
    $("nerv-view").dataset.screen = "releases";
    drawSnapshot(view.draw, source, view.detail, false);
    mountedReleases = view;
  }
  function updateReleaseMilestone(releaseId, milestoneId, status, artifactUri, waiveDecisionId, evidenceJSON) {
    const nextStatus = String(status || "").trim();
    const nextArtifact = String(artifactUri || "").trim();
    const nextWaive = String(waiveDecisionId || "").trim();
    const canAct = Boolean(workspaceID) ? ["operator","admin"].includes(workspaceRole) : (manager && zone === "secure");
    if (canAct && nextStatus) {
      optimisticUpdateReleaseMilestone(releaseId, milestoneId, {
        status: nextStatus,
        artifact_uri: nextArtifact,
        waive_decision_id: nextWaive
      });
    }
    return postManagerAction("/api/releases/" + encodeURIComponent(releaseId) + "/milestones/" + encodeURIComponent(milestoneId), {
      evidence: evidenceJSON ? JSON.parse(evidenceJSON) : undefined,
      status: nextStatus,
      artifact_uri: nextArtifact,
      waive_decision_id: nextWaive
    }, {
      workspaceCreate:Boolean(workspaceID), queueable: true, nonBlockingRefresh: true, refreshOnError: true,
      doneNotice: t("shell.done.milestone_updated", "검증 항목 상태를 갱신했습니다 ({ms}: {st}).", {ms: milestoneId, st: status})
    });
  }
  function setMilestoneOwner(releaseId, milestoneId, ownerSeat) {
    return postManagerAction("/api/releases/" + encodeURIComponent(releaseId) + "/milestones/" + encodeURIComponent(milestoneId), {
      owner_seat: String(ownerSeat || "").trim()
    }, {
      workspaceCreate:Boolean(workspaceID), queueable: true, nonBlockingRefresh: true, doneNotice: t("shell.done.milestone_owner", "검증 담당자를 지정했습니다 ({ms}).", {ms: milestoneId})
    });
  }
  function saveMilestoneChecklist(releaseId, milestoneId, checklistJson) {
    const items = checklistJson ? JSON.parse(checklistJson) : [];
    const canAct = Boolean(workspaceID) ? ["operator","admin"].includes(workspaceRole) : (manager && zone === "secure");
    if (canAct && Array.isArray(items)) {
      optimisticUpdateReleaseMilestone(releaseId, milestoneId, {checklist: items});
    }
    return postManagerAction("/api/releases/" + encodeURIComponent(releaseId) + "/milestones/" + encodeURIComponent(milestoneId), {
      checklist: items
    }, {
      workspaceCreate:Boolean(workspaceID), queueable: true, nonBlockingRefresh: true, refreshOnError: true, doneNotice: ""
    });
  }
  function updateMilestoneMeta(releaseId, milestoneId, patchJson) {
    const body = patchJson ? JSON.parse(patchJson) : {};
    return postManagerAction("/api/releases/" + encodeURIComponent(releaseId) + "/milestones/" + encodeURIComponent(milestoneId), body, {
      workspaceCreate:Boolean(workspaceID), queueable: true, nonBlockingRefresh: true, doneNotice: ""
    });
  }
  function uploadMilestoneAttachment(releaseId, milestoneId, file, onDone) {
    if (!file) return;
    const fd = new FormData();
    fd.append("file", file);
    const headers = {};
    if (token) headers["Authorization"] = "Bearer " + token;
    if (workspaceID) headers["X-Nerv-Workspace"] = workspaceID;
    const url = (BASE || "") + "/api/releases/" + encodeURIComponent(releaseId) + "/milestones/" + encodeURIComponent(milestoneId) + "/attachments";
    fetch(url, {method: "POST", body: fd, headers, credentials: "same-origin"})
      .then(async res => {
        const data = await res.json().catch(() => ({}));
        if (!res.ok) {
          toast(data.error || t("shell.upload.failed", "파일 업로드 실패 ({status})", {status: res.status}), true);
          if (typeof onDone === "function") onDone(JSON.stringify({__nerv_error: data.error || "upload failed"}));
          return;
        }
        toast(t("shell.upload.done", "파일을 첨부했습니다."));
        if (typeof onDone === "function") onDone(JSON.stringify(data));
        refreshCurrentView();
      })
      .catch(err => {
        toast(t("shell.upload.error", "파일 업로드 오류: {err}", {err: (err && err.message) || err}), true);
        if (typeof onDone === "function") onDone(JSON.stringify({__nerv_error: String(err)}));
      });
  }
  function requestReleaseDeploy(releaseId, caseId, candidateSha) {
    const cleanCase = String(caseId || "").trim();
    return postManagerAction("/api/releases/" + encodeURIComponent(releaseId) + "/request-deploy", {
      ...(cleanCase ? {case_id: cleanCase} : {}),
      candidate_sha: String(candidateSha || "").trim()
    }, {
      workspaceCreate:Boolean(workspaceID), nonBlockingRefresh: true, doneNotice: res => t("shell.done.deploy_requested", "배포 승인을 요청했습니다 ({id}).", {id: res?.decision_id || releaseId})
    });
  }
  function requestMilestoneWaive(releaseId, milestoneId, caseId, reason) {
    const cleanCase = String(caseId || "").trim();
    return postManagerAction("/api/releases/" + encodeURIComponent(releaseId) + "/request-waive", {
      milestone_id: String(milestoneId || "").trim(),
      ...(cleanCase ? {case_id: cleanCase} : {}),
      reason: String(reason || "").trim()
    }, {
      workspaceCreate:Boolean(workspaceID), doneNotice: res => t("shell.done.waive_requested", "검증 관문 면제를 요청했습니다 ({id}).", {id: res?.decision_id || milestoneId})
    });
  }
  function saveTeamRoles(zone, revision, text) { return postManagerAction("/api/team-roles", {zone, revision, text}, {doneNotice:t("roles.saved","업무 분장을 저장했습니다.")}); }
  function saveJudge(judgeZone, delegate, model, issueFeaturesCsv, del) {
    const cleanZone = String(judgeZone || "secure").trim() || "secure";
    const cleanDel = String(delegate || "").trim();
    const cleanModel = String(model || "").trim();
    const features = String(issueFeaturesCsv || "").split(",").map(s => s.trim()).filter(Boolean);
    return postManagerAction("/api/judges", {
      zone: cleanZone,
      ...(del ? {delete: true} : {
        delegate: cleanDel,
        model: cleanModel,
        ...(features.length ? {issue_features: features} : {})
      })
    }, {
      doneNotice: del
        ? t("shell.done.judge_deleted", "판정 에이전트 설정을 제거했습니다 ({zone}).", {zone: cleanZone})
        : t("shell.done.judge_saved", "판정 에이전트를 저장했습니다 ({zone} / {model}).", {zone: cleanZone, model: cleanModel || cleanDel})
    });
  }
  async function loadPeers(onDone) {
    try {
      const res = await request("/api/peers", {method: "GET"});
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      if (typeof onDone === "function") onDone(JSON.stringify({enabled: false, error: err?.message || String(err)}));
    }
  }
  async function createPeerInvite(bodyJson, onDone) {
    try {
      const res = await request("/api/peers/invite", {method: "POST", headers: {"Content-Type": "application/json"}, body: bodyJson || "{}"});
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      fail(err);
      if (typeof onDone === "function") onDone(JSON.stringify({error: err?.message || String(err)}));
    }
  }
  async function registerPeerInvite(bodyJson, onDone) {
    try {
      const res = await request("/api/peers/register", {method: "POST", headers: {"Content-Type": "application/json"}, body: bodyJson || "{}"});
      await refresh();
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      fail(err);
      if (typeof onDone === "function") onDone(JSON.stringify({error: err?.message || String(err)}));
    }
  }
  async function updatePeerPublish(peerId, bodyJson, onDone) {
    try {
      const res = await request("/api/peers/" + encodeURIComponent(String(peerId || "")) + "/publish", {method: "PUT", headers: {"Content-Type": "application/json"}, body: bodyJson || "{}"});
      await refresh();
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      fail(err);
      if (typeof onDone === "function") onDone(JSON.stringify({error: err?.message || String(err)}));
    }
  }
  async function deletePeer(peerId, onDone) {
    const pid = String(peerId || "").trim();
    if (!pid || submitting || pending) return;
    pending = {kind: "delete_peer", peerId: pid, onDone};
    $("confirm-body").textContent = t("shell.confirm.delete_peer", "등록된 피어 노드를 삭제합니다: {id}", {id: pid});
    openConfirm("shell.confirm.delete_peer_title", "피어 노드 삭제", "shell.apply.delete_peer", "피어 삭제", {
      tone: "danger",
      requireGuard: true,
      guardLabel: t("shell.confirm.guard_delete_peer", "피어 노드({id}) 연결을 해제하고 삭제함을 확인합니다.", {id: pid})
    });
  }
  async function loadClusterUpgrade(onDone) {
    try {
      const res = await request("/api/peers/upgrade", {method: "GET"});
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      if (typeof onDone === "function") onDone(JSON.stringify({error: err?.message || String(err)}));
    }
  }
  async function updateClusterUpgradeConfig(bodyJson, onDone) {
    try {
      const res = await request("/api/peers/upgrade/config", {method: "PUT", headers: {"Content-Type": "application/json"}, body: bodyJson || "{}"});
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      fail(err);
      if (typeof onDone === "function") onDone(JSON.stringify({error: err?.message || String(err)}));
    }
  }
  async function checkClusterUpgradeFeed(bodyJson, onDone) {
    try {
      const res = await request("/api/peers/upgrade/check", {method: "POST", headers: {"Content-Type": "application/json"}, body: bodyJson || "{}"});
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      fail(err);
      if (typeof onDone === "function") onDone(JSON.stringify({error: err?.message || String(err)}));
    }
  }
  async function triggerClusterUpgrade(bodyJson, onDone) {
    try {
      const res = await request("/api/peers/upgrade/trigger", {method: "POST", headers: {"Content-Type": "application/json"}, body: bodyJson || "{}"});
      await refresh();
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      fail(err);
      if (typeof onDone === "function") onDone(JSON.stringify({error: err?.message || String(err)}));
    }
  }
  async function actClusterUpgrade(upgradeId, action, onDone) {
    try {
      const rawAction = String(action || "").trim();
      const cleanAction = rawAction === "cancel" ? "cancel" : (rawAction === "apply-local" ? "apply-local" : "approve");
      const res = await request("/api/peers/upgrade/" + encodeURIComponent(String(upgradeId || "")) + "/" + cleanAction, {method: "POST", headers: {"Content-Type": "application/json"}, body: "{}"});
      await refresh();
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      fail(err);
      if (typeof onDone === "function") onDone(JSON.stringify({error: err?.message || String(err)}));
    }
  }
  async function loadOrgImpact(provisionId, windowDays, onDone) {
    const cleanZone = String(zone || "secure").trim() || "secure";
    const params = new URLSearchParams();
    params.set("zone", cleanZone);
    if (workspaceID) params.set("workspace_id", String(workspaceID));
    if (provisionId) params.set("provision_id", String(provisionId).trim());
    if (windowDays && Number(windowDays) > 0) params.set("window_days", String(Math.round(Number(windowDays))));
    const current = epoch;
    try {
      const res = await request("/api/telemetry/org-impact?" + params.toString(), {method: "GET"});
      if (current === epoch && typeof onDone === "function") {
        onDone(JSON.stringify(res || {}));
      }
    } catch (err) {
      if (current === epoch && typeof onDone === "function") {
        onDone("{}");
      }
    }
  }
  async function diagnoseRoleGaps(judgeZone, onDone) {
    if (!manager) {
      if (typeof onDone === "function") onDone("{}");
      return;
    }
    const cleanZone = String(judgeZone || zone || "secure").trim() || "secure";
    const current = epoch;
    showToast(t("shell.ops.diagnosing_roles", "판정 에이전트가 팀 빈 역할을 진단하는 중…"), {level: "info"});
    try {
      const res = await request("/api/judges/diagnose-roles", {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: JSON.stringify({zone: cleanZone})
      });
      if (current === epoch) {
        showToast(
          res?.verdict === "balanced"
            ? t("shell.done.diagnose_roles_balanced", "팀 역할 구성이 균형 잡혀 있습니다.")
            : t("shell.done.diagnose_roles_gaps", "팀 빈 역할 진단이 완료되었습니다."),
          {level: "success", timeout: 4500}
        );
        if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
      }
    } catch (err) {
      if (current === epoch) {
        fail(err);
        if (typeof onDone === "function") onDone("{}");
      }
    }
  }
  async function diagnoseOrgOptimization(bodyJson, onDone) {
    const current = epoch;
    try {
      const res = await request("/api/org-optimization/diagnose", {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: String(bodyJson || "{}")
      });
      if (current === epoch && typeof onDone === "function") {
        onDone(JSON.stringify(res || {}));
      }
    } catch (err) {
      if (current === epoch) {
        fail(err);
        if (typeof onDone === "function") onDone("{}");
      }
    }
  }
  async function submitOrgProposal(bodyJson, onDone) {
    const current = epoch;
    try {
      const res = await request("/api/org-optimization/proposals", {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: String(bodyJson || "{}")
      });
      if (current === epoch) {
        showToast(res?.title || res?.proposal_id || "OK", {level: "success", timeout: 4000});
        if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
      }
    } catch (err) {
      if (current === epoch) {
        fail(err);
        if (typeof onDone === "function") onDone("{}");
      }
    }
  }
  async function decideOrgProposal(proposalId, bodyJson, onDone) {
    const pid = encodeURIComponent(String(proposalId || "").trim());
    if (!pid) return;
    const current = epoch;
    try {
      const res = await request(`/api/org-optimization/proposals/${pid}/decide`, {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: String(bodyJson || "{}")
      });
      if (current === epoch) {
        if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
        refresh(true);
      }
    } catch (err) {
      if (current === epoch) {
        fail(err);
        if (typeof onDone === "function") onDone("{}");
      }
    }
  }
  async function provisionOrgProposal(proposalId, bodyJson, onDone) {
    const pid = encodeURIComponent(String(proposalId || "").trim());
    if (!pid) return;
    const current = epoch;
    try {
      const res = await request(`/api/org-optimization/proposals/${pid}/provision`, {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: String(bodyJson || "{}")
      });
      if (current === epoch) {
        if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
        refresh(true);
      }
    } catch (err) {
      if (current === epoch) {
        fail(err);
        if (typeof onDone === "function") onDone("{}");
      }
    }
  }
  async function inspectSeatFolder(path, callback) {
    try {
      const data = await request("/api/seat-folder?path=" + encodeURIComponent(path));
      callback(data.repo_root ? t("seats.s004", "저장소") + " · " + data.repo_root : t("seats.noRepository", "연결된 저장소 없음"));
    } catch (err) { callback(err.message); }
  }
  function provisionSeat(seatId, archetypeId, seatZone, delegate, endpointProfile, model, namespacesCsv, instructions, repoId, requiredCapabilitiesCsv, responsibility, startDir, folder, consultWritablePathsCsv) {
    const ns = String(namespacesCsv || "").split(",").map(s => s.trim()).filter(Boolean);
    const reqCaps = String(requiredCapabilitiesCsv || "").split(",").map(s => s.trim()).filter(Boolean);
    const consultWritable = String(consultWritablePathsCsv || "").split(/[,\n]+/).map(s => s.trim()).filter(Boolean);
    const cleanRepo = String(repoId || "").trim();
    const cleanStartDir = String(startDir || "").trim();
    const cleanFolder = String(folder || "").trim();
    return postManagerAction("/api/seats", {
      seat_id: String(seatId || "").trim(),
      archetype_id: String(archetypeId || "").trim(),
      zone: String(seatZone || "").trim(),
      delegate: String(delegate || "").trim(),
      endpoint_profile: String(endpointProfile || "").trim(),
      model: String(model || "").trim(),
      repo_id: cleanFolder ? "" : cleanRepo,
      required_capabilities: reqCaps,
      ...(seatZone === "secure" ? (cleanFolder ? {folder: cleanFolder} : (cleanStartDir ? {start_dir: cleanStartDir} : {})) : {}),
      responsibility: String(responsibility || "").trim(),
      instructions: String(instructions || "").trim(),
      allowed_namespaces: ns,
      ...(consultWritable.length > 0 ? {consult_writable_paths: consultWritable} : {})
    }, {
      workspaceAdmin: Boolean(workspaceID),
      doneNotice: res => t("shell.done.seat_provisioned", "컴패니언을 등록했습니다 ({id}).", {id: res?.seat_id || seatId})
    });
  }
  function switchSeat(seatId, seatZone, newDelegate, newEndpoint, newModel, reason, instructions, responsibility, startDir, folder, newSeatId, newArchetypeId, newRepoId, newNamespacesCsv, newConsultWritablePathsCsv, newRequiredCapabilitiesCsv) {
    const cleanNewId = String(newSeatId || "").trim();
    const cleanArch = String(newArchetypeId || "").trim();
    const body = {
      zone: String(seatZone || "").trim(),
      new_delegate: String(newDelegate || "").trim(),
      new_endpoint: String(newEndpoint || "").trim(),
      ...(cleanNewId && cleanNewId !== String(seatId || "").trim() ? {new_seat_id: cleanNewId} : {}),
      ...(cleanArch ? {new_archetype_id: cleanArch} : {}),
      ...(newRepoId !== null && newRepoId !== undefined ? {new_repo_id: String(newRepoId).trim()} : {}),
      ...(folder !== null && folder !== undefined ? {new_folder: String(folder).trim()} : {}),
      ...(startDir !== null && startDir !== undefined ? {new_start_dir: String(startDir).trim()} : {}),
      new_responsibility: String(responsibility || "").trim(),
      new_instructions: instructions,
      new_model: String(newModel || "").trim(),
      reason: String(reason || "").trim()
    };
    if (newNamespacesCsv !== null && newNamespacesCsv !== undefined) {
      const ns = String(newNamespacesCsv).split(",").map(s => s.trim()).filter(Boolean);
      if (ns.length > 0) body.new_allowed_namespaces = ns;
    }
    if (newConsultWritablePathsCsv !== null && newConsultWritablePathsCsv !== undefined) {
      body.new_consult_writable_paths = String(newConsultWritablePathsCsv).split(/[,\n]+/).map(s => s.trim()).filter(Boolean);
    }
    if (newRequiredCapabilitiesCsv !== null && newRequiredCapabilitiesCsv !== undefined) {
      body.new_required_capabilities = String(newRequiredCapabilitiesCsv).split(",").map(s => s.trim()).filter(Boolean);
    }
    return postManagerAction("/api/seats/" + encodeURIComponent(seatId) + "/switch", body, {
      workspaceAdmin: Boolean(workspaceID),
      onResult: res => {
        const curPath = appPath();
        const nextId = (res && res.seat_id) ? res.seat_id : seatId;
        const fromId = (res && res.renamed_from) ? res.renamed_from : seatId;
        const oldDetail = "/companions/" + encodeURIComponent(fromId);
        const oldEdit = oldDetail + "/edit";
        const legacyDetail = "/seats/" + encodeURIComponent(fromId);
        const legacyEdit = legacyDetail + "/edit";
        if (curPath === oldEdit || curPath === legacyEdit || (res && res.renamed_from && (curPath === oldDetail || curPath === legacyDetail))) {
          syncURL("/companions/" + encodeURIComponent(nextId), true);
        }
      },
      doneNotice: res => {
        if (res && res.renamed_from && res.seat_id) {
          return t("shell.done.seat_renamed", "컴패니언 이름을 변경하고 구성을 저장했습니다 ({old} → {id}).", {old: res.renamed_from, id: res.seat_id});
        }
        return t("shell.done.seat_switched", "컴패니언 구성을 변경했습니다 ({id}).", {id: (res && res.seat_id) || seatId});
      }
    });
  }
  async function loadSeatSessionTranscript(seatId, sessionId, onDone) {
    if ((!manager && !workspaceID) || zone !== "secure") {
      if (typeof onDone === "function") onDone("{}");
      return;
    }
    const sid = String(seatId || "").trim(), sess = String(sessionId || "").trim();
    if (!sid || !sess) {
      if (typeof onDone === "function") onDone("{}");
      return;
    }
    const current = epoch;
    try {
      const rep = await request("/api/seats/" + encodeURIComponent(sid) + "/sessions/" + encodeURIComponent(sess));
      if (current === epoch && typeof onDone === "function") onDone(JSON.stringify(rep || {}));
    } catch {
      if (current === epoch && typeof onDone === "function") onDone("{}");
    }
  }
  async function searchSeatSessions(seatId, query, onDone) {
    const sid = String(seatId || "").trim();
    if (!sid) {
      if (typeof onDone === "function") onDone("{\"sessions\":[]}");
      return;
    }
    const q = String(query || "").trim();
    const current = epoch;
    try {
      const rep = await request("/api/seats/" + encodeURIComponent(sid) + "/sessions?zone=" + encodeURIComponent(zone)
        + (q ? "&q=" + encodeURIComponent(q) : ""));
      if (current === epoch && typeof onDone === "function") onDone(JSON.stringify(rep || {sessions: []}));
    } catch {
      if (current === epoch && typeof onDone === "function") onDone("{\"sessions\":[]}");
    }
  }
  function dreamSeat(seatId, seatZone) {
    return postManagerAction("/api/seats/" + encodeURIComponent(seatId) + "/dream", {
      zone: String(seatZone || "").trim()
    }, {
      caseWork: true,
      pendingNotice: t("shell.ops.dreaming", "에이전트({id}) 지식 정리를 실행하는 중…", {id: seatId}),
      doneNotice: t("shell.done.seat_dream", "업무 기록을 정리했습니다 ({id}).", {id: seatId})
    });
  }
  function runSchedulerJob(job) {
    return postManagerAction("/api/scheduler/run", {
      job: String(job || "").trim()
    }, {
      pendingNotice: t("shell.ops.scheduler_running", "스케줄러 작업({job})을 실행하는 중…", {job}),
      doneNotice: res => res?.job_status?.last_summary || t("shell.done.scheduler", "스케줄러 작업을 실행했습니다 ({job}).", {job})
    });
  }
  async function apiRequest(method, path, bodyJson, onDone, opts = {}) {
    if (opts.requireSecureManager && (!manager || zone !== "secure")) {
      if (typeof onDone === "function") onDone(JSON.stringify({error: "manager in secure zone required"}));
      return;
    }
    try {
      if (opts.pendingNotice) showNotice(opts.pendingNotice, false, false);
      const reqOpts = {method: String(method || "GET").toUpperCase()};
      if (bodyJson !== undefined && bodyJson !== null && reqOpts.method !== "GET" && reqOpts.method !== "DELETE") {
        reqOpts.body = typeof bodyJson === "string" ? bodyJson : JSON.stringify(bodyJson);
      }
      const res = await request(String(path || ""), reqOpts);
      if (typeof opts.doneNotice === "function") {
        const msg = opts.doneNotice(res);
        if (msg) showNotice(msg, false, true, "success");
      } else if (opts.doneNotice) {
        showNotice(opts.doneNotice, false, true, "success");
      }
      if (opts.refresh !== false) await refresh();
      if (typeof clearFormDirty === "function") clearFormDirty();
      if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
    } catch (err) {
      fail(err);
      if (typeof onDone === "function") onDone(JSON.stringify({error: err?.message || String(err)}));
    }
  }
  function saveSchedulerRoutine(routineJson, isUpdate, routineId, onDone) {
    const url = isUpdate && routineId
      ? "/api/scheduler/routines/" + encodeURIComponent(String(routineId).trim())
      : "/api/scheduler/routines";
    return apiRequest(isUpdate ? "PUT" : "POST", url, String(routineJson || "{}"), onDone, {
      requireSecureManager: true,
      doneNotice: t("shell.done.routine_saved", "컴패니언 자율 루틴을 저장했습니다.")
    });
  }
  function toggleSchedulerRoutine(routineId, enabled, onDone) {
    return apiRequest("PUT", "/api/scheduler/routines/" + encodeURIComponent(String(routineId || "").trim()), {
      enabled: Boolean(enabled)
    }, onDone, {requireSecureManager: true});
  }
  function deleteSchedulerRoutine(routineId, onDone) {
    return apiRequest("DELETE", "/api/scheduler/routines/" + encodeURIComponent(String(routineId || "").trim()), null, onDone, {
      requireSecureManager: true,
      doneNotice: t("shell.done.routine_deleted", "컴패니언 자율 루틴을 삭제했습니다.")
    });
  }
  function runSchedulerRoutine(routineId, onDone) {
    return apiRequest("POST", "/api/scheduler/routines/" + encodeURIComponent(String(routineId || "").trim()) + "/run", "{}", onDone, {
      requireSecureManager: true,
      pendingNotice: t("shell.ops.routine_running", "컴패니언 자율 루틴({id})을 실행하는 중…", {id: routineId}),
      doneNotice: res => res?.routine?.last_summary || t("shell.done.routine_run", "컴패니언 자율 루틴을 실행했습니다 ({id}).", {id: routineId})
    });
  }
  function saveSettings(settingsJson) {
    return postManagerAction("/api/settings", String(settingsJson || "{}"), {
      doneNotice: t("shell.done.settings_saved", "런타임 설정(nerv.toml)을 저장하고 즉시 반영했습니다.")
    });
  }
  async function runDoctor(onResult) {
    if (!manager || zone !== "secure") {
      if (typeof onResult === "function") onResult("{}");
      return;
    }
    const current = epoch;
    try {
      const rep = await request("/api/doctor");
      if (current === epoch && typeof onResult === "function") onResult(JSON.stringify(rep));
    } catch (err) {
      if (current === epoch) fail(err);
    }
  }
  // `steering` uses its own independent lock (NOT `submitting`) so Interrupt / Steer buttons
  // remain responsive while a long-running `investigateCase` or `runCase` holds `submitting`.
  let steering = false;
  let pendingSteerCase = "";
  function openCaseSteer(caseId) {
    const cid = String(caseId || "").trim();
    if (!cid) return;
    pendingSteerCase = cid;
    go("/cases/" + encodeURIComponent(cid));
  }
  function consumeSteerFocusCase() {
    const v = pendingSteerCase;
    pendingSteerCase = "";
    return v;
  }
  async function steerCase(caseId, bodyJson, onDone) {
    const cid = String(caseId || "").trim();
    if (!cid || steering || !canOperate) return;
    let parsed = {};
    try { parsed = JSON.parse(String(bodyJson || "{}")); } catch { /* ignore */ }
    const act = String(parsed.action || "nudge");
    const current = epoch;
    steering = true;
    showToast(
      act === "interrupt"
        ? t("shell.ops.interrupting", "실행을 중단하는 중…")
        : t("shell.ops.steering", "에이전트에 추가 지시를 보내는 중…"),
      {level: "info"}
    );
    try {
      const res = await request("/api/cases/" + encodeURIComponent(cid) + "/steer", {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: String(bodyJson || "{}")
      });
      if (current === epoch) {
        if (typeof onDone === "function") onDone(JSON.stringify(res || {}));
        await refresh({silent: true});
        if (current === epoch) {
          let msg;
          if (res && res.entry && (res.entry.ack_source === "already_completed" || res.resulting_state === "blocked_on_decision") && res.entry.agent_ack) {
            msg = res.entry.agent_ack;
          } else {
            msg = act === "interrupt"
              ? t("shell.done.case_interrupted", "실행을 중단했습니다 ({id}).", {id: cid})
              : (act === "interrupt_and_steer"
                ? t("shell.done.case_interrupt_steered", "실행을 중단하고 새 지시를 적용했습니다 ({id}).", {id: cid})
                : t("shell.done.case_steered", "다음 턴에 반영할 지시를 등록했습니다 ({id}).", {id: cid}));
          }
          showNotice(msg, false, true, "success");
        }
      }
    } catch (err) {
      if (current === epoch) fail(err);
    } finally {
      steering = false;
    }
  }
  function triageIssues(bodyJson) {
    return postManagerAction("/api/issues/triage", String(bodyJson || "{}"), {
      workspaceCreate: Boolean(workspaceID),
      doneNotice: res => res.mode === "set_handling" ? t("shell.issue_handling_saved","처리 유형을 저장했습니다.") : res.mode === "bundle_new_case"
        ? t("shell.done.issues_bundled", "선택한 이슈 {n}건으로 케이스({id})를 만들었습니다.", {n: res.count || 0, id: res.case_id || ""})
        : t("shell.done.issues_assigned", "선택한 이슈 {n}건을 기존 케이스({id})에 연결했습니다.", {n: res.count || 0, id: res.case_id || ""})
    });
  }
  function proposeIssues(bodyJson) {
    return postManagerAction("/api/issues/propose", String(bodyJson || "{}"), {
      workspaceCreate: Boolean(workspaceID),
      doneNotice: res => res?.case_id
        ? t("shell.done.issue_proposed_one", "케이스 제안({id})을 결정 수신함에 올렸습니다.", {id: res.case_id})
        : ((res?.count || 0) > 0
          ? t("shell.done.issues_proposed", "미연결 이슈 {n}건의 케이스 제안을 결정 수신함에 올렸습니다.", {n: res.count})
          : t("shell.done.issues_proposed_none", "새로 케이스를 제안할 미연결 이슈가 없습니다."))
    });
  }
  function syncWorkspaceIssues() {
    const clearOptimisticSyncBtn = () => {
      const btn = document.getElementById("sync-issues-btn");
      if (!btn || btn.getAttribute("data-optimistic-sync") !== "true") return;
      btn.removeAttribute("data-optimistic-sync");
      btn.removeAttribute("disabled");
      btn.removeAttribute("aria-busy");
      const idleLabel = btn.getAttribute("data-idle-label");
      if (idleLabel) {
        for (const node of btn.childNodes) {
          if (node.nodeType === 3) {
            node.textContent = idleLabel;
            break;
          }
        }
      }
    };
    const p = !workspaceID
      ? runSchedulerJob("connector_sync")
      : postManagerAction("/api/workspace/sync-issues", {}, {
        workspaceCreate: true,
        pendingNotice: t("shell.ops.syncing_ws_issues", "워크스페이스 소속 저장소의 외부 이슈를 동기화하는 중…"),
        doneNotice: res => {
          const synced = res?.synced || 0;
          const opened = res?.opened || 0;
          const updated = res?.updated || 0;
          const proposed = res?.proposed || 0;
          if (proposed > 0) {
            return t("shell.done.ws_issues_synced_proposed", "커넥터 {s}개 동기화 완료 (신규 {o}건, 갱신 {u}건, 케이스 제안 {p}건)", {s: synced, o: opened, u: updated, p: proposed});
          }
          return t("shell.done.ws_issues_synced", "커넥터 {s}개 동기화 완료 (신규 {o}건, 갱신 {u}건)", {s: synced, o: opened, u: updated});
        }
      });
    return Promise.resolve(p).finally(clearOptimisticSyncBtn);
  }
  function closeIssue(issueId, bodyJson) {
    const iid = String(issueId || "").trim();
    if (!iid) return;
    return postManagerAction("/api/issues/" + encodeURIComponent(iid) + "/close", String(bodyJson || "{}"), {
      workspaceCreate: Boolean(workspaceID),
      pendingNotice: t("shell.ops.closing_issue", "에이전트 종결 댓글 작성 및 이슈 닫기를 처리하는 중…"),
      doneNotice: res => res.pushed_external
        ? t("shell.done.issue_closed_ext", "이슈({id})에 종결 댓글을 남기고 외부 트래커까지 닫았습니다.", {id: iid})
        : t("shell.done.issue_closed", "이슈({id})를 종결 댓글과 함께 닫았습니다.", {id: iid})
    });
  }
  function archiveCase(caseId, archived = true) {
    const cid = String(caseId || "").trim();
    if (!cid) return;
    const arch = Boolean(archived);
    return postManagerAction("/api/cases/" + encodeURIComponent(cid) + "/archive", {archived: arch}, {
      caseWork: true,
      doneNotice: arch ? "" : t("shell.done.case_unarchived", "케이스({id}) 아카이브를 해제했습니다.", {id: cid}),
      afterRefresh: () => {
        if (!arch) return;
        showToast(t("shell.done.case_archived", "케이스({id})를 아카이브했습니다.", {id: cid}), {
          level: "info",
          timeout: 6000,
          action: t("shell.undo", "실행 취소"),
          onAction: () => archiveCase(cid, false)
        });
      }
    });
  }
  function extendCaseBudget(caseId, addMinutes) {
    const cid = String(caseId || "").trim();
    const mins = Number(addMinutes) || 0;
    if (!cid || mins <= 0) return;
    return postManagerAction("/api/cases/" + encodeURIComponent(cid) + "/extend-budget", {add_minutes: mins}, {
      caseWork: true,
      doneNotice: () => t("shell.done.case_budget_extended", "케이스({id}) 시간 한도를 +{mins}분 연장했습니다.", {id: cid, mins})
    });
  }
  function assignCaseWorkspace(caseId, workspaceId) {
    const cid = String(caseId || "").trim();
    const ws = String(workspaceId || "").trim();
    if (!cid || !ws) return;
    return postManagerAction("/api/cases/" + encodeURIComponent(cid) + "/workspace", {workspace_id: ws}, {
      doneNotice: () => t("shell.done.case_workspace_assigned", "케이스({id})를 워크스페이스({ws})에 할당했습니다.", {id: cid, ws})
    });
  }
  function updateCaseReleaseOptions(caseId, targetReleaseId, autoMergeOnVerify) {
    const cid = String(caseId || "").trim();
    if (!cid) return;
    const rel = String(targetReleaseId || "").trim();
    const autoMerge = Boolean(autoMergeOnVerify);
    return postManagerAction("/api/cases/" + encodeURIComponent(cid) + "/release-options", {
      target_release_id: rel,
      auto_merge_on_verify: autoMerge
    }, {
      workspaceCreate: Boolean(workspaceID),
      doneNotice: () => t("shell.done.case_release_options_updated", "케이스({id}) 릴리즈·자동 Merge 옵션을 저장했습니다.", {id: cid})
    });
  }
  function archiveRelease(releaseId, archived = true) {
    const rid = String(releaseId || "").trim();
    if (!rid) return;
    const arch = Boolean(archived);
    return postManagerAction("/api/releases/" + encodeURIComponent(rid) + "/archive", {archived: arch}, {
      workspaceCreate: Boolean(workspaceID),
      doneNotice: arch ? "" : t("shell.done.release_unarchived", "릴리즈({id}) 아카이브를 해제했습니다.", {id: rid}),
      afterRefresh: () => {
        if (!arch) return;
        showToast(t("shell.done.release_archived", "릴리즈({id})와 연결된 케이스·이슈·피드백을 아카이브했습니다.", {id: rid}), {
          level: "info",
          timeout: 6000,
          action: t("shell.undo", "실행 취소"),
          onAction: () => archiveRelease(rid, false)
        });
      }
    });
  }
  function archiveReleasesBatch(releaseIdsCsv) {
    const ids = String(releaseIdsCsv || "").split(",").map(s => s.trim()).filter(Boolean);
    if (ids.length === 0) return;
    if (ids.length === 1) return archiveRelease(ids[0], true);
    pending = {kind: "archive_releases_batch", releaseIds: ids};
    $("confirm-body").textContent = t(
      "shell.confirm.archive_releases_batch",
      "릴리즈 {count}건({list})을 순차 아카이브하고 연결된 케이스·이슈·피드백을 함께 정리합니다.",
      {count: ids.length, list: ids.slice(0, 4).join(", ") + (ids.length > 4 ? " 외 " + (ids.length - 4) + "건" : "")}
    );
    openConfirm("shell.confirm.archive_batch.title", "릴리즈 일괄 아카이브", "shell.confirm.archive_batch.apply", "일괄 아카이브");
  }
  function archiveCompletedCases() {
    return postManagerAction("/api/cases/archive-completed", {zone: String(zone || "secure")}, {
      caseWork: true,
      doneNotice: res => t("shell.done.cases_archived_bulk", "완료 및 종결된 케이스 {n}건을 아카이브했습니다.", {n: res?.count ?? 0})
    });
  }
  function requestProtectedPaths(caseId, reason = "") {
    const cid = String(caseId || "").trim();
    if (!cid) return;
    return postManagerAction("/api/cases/" + encodeURIComponent(cid) + "/protected-paths/request", {reason: String(reason || "").trim()}, {
      caseWork: true,
      doneNotice: () => t("shell.done.protected_paths_requested", "수신함에 케이스({id})의 보호 경로 쓰기 승인(고위험) 요청을 올렸습니다.", {id: cid})
    });
  }
  async function runAsyncInquiry(spec) {
    if ((!manager && !canOperate) || zone !== "secure") {
      if (typeof spec.onError === "function") spec.onError(new Error(t("shell.session.check_token", "권한을 확인하세요.")));
      return;
    }
    const sentEpoch = epoch;
    if (spec.sentMsg) showToast(spec.sentMsg, {level: "info"});
    try {
      const res = await request(spec.path, {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: JSON.stringify(spec.body ?? {})
      });
      if (sentEpoch !== epoch) return;
      if (typeof spec.onResult === "function") spec.onResult(res);
      const onTargetScreen = lastMenuId === spec.targetMenu;
      if (onTargetScreen) {
        await refresh(spec.loudRefresh ? {} : {silent: true});
      } else {
        lastBody = "";
      }
      if (sentEpoch !== epoch) return;
      if (typeof spec.onAfterRefresh === "function") spec.onAfterRefresh(res);
      if (spec.replyMsg) {
        showToast(spec.replyMsg, !onTargetScreen && spec.targetPath ? {
          level: "success",
          timeout: 5500,
          action: t("shell.toast.view_reply", "보러 가기"),
          onAction: () => go(spec.targetPath)
        } : {level: "success", timeout: 4200});
      }
    } catch (err) {
      if (typeof spec.onError === "function") spec.onError(err);
      if (sentEpoch === epoch) {
        if (err && err.status === 401) {
          fail(err);
        } else {
          const errText = String(err?.message || err || "error");
          showToast(t("shell.error.ask_failed", "컴패니언({id}) 질문 전송 실패: {err}", {
            id: spec.agentLabel || "agent",
            err: errText
          }), {level: "error", timeout: 6000});
        }
      }
    }
  }
  function askSeat(seatId, sessionId, question, onDone) {
    const sid = String(seatId || "").trim(), q = String(question || "").trim();
    if (!sid || !q) {
      if (typeof onDone === "function") onDone(JSON.stringify({__nerv_error: "empty"}));
      return;
    }
    return runAsyncInquiry({
      path: "/api/seats/" + encodeURIComponent(sid) + "/ask",
      body: {
        session_id: String(sessionId || "").trim(),
        question: q
      },
      agentLabel: sid,
      targetMenu: "seats",
      targetPath: "/companions",
      sentMsg: t("shell.ask.sent", "컴패니언({id})에게 질문을 보냈습니다.", {id: sid}),
      replyMsg: t("shell.done.seat_asked", "컴패니언({id})의 응답이 도착했습니다.", {id: sid}),
      onAfterRefresh: inq => { if (typeof onDone === "function") onDone(JSON.stringify(inq)); },
      onError: err => {
        if (typeof onDone === "function") {
          onDone(JSON.stringify({__nerv_error: String(err?.message || err || "error")}));
        }
      }
    });
  }
  function ask(caseId, decisionId, targetSeat, sessionIdOrQuestion, maybeQuestion, maybeOnDone) {
    const hasExplicitSession = maybeQuestion !== undefined && typeof maybeQuestion !== "function";
    const sess = hasExplicitSession ? String(sessionIdOrQuestion || "").trim() : "";
    const q = String(hasExplicitSession ? maybeQuestion : sessionIdOrQuestion || "").trim();
    const onDone = typeof maybeQuestion === "function" ? maybeQuestion : maybeOnDone;
    if (!q) {
      if (typeof onDone === "function") onDone(JSON.stringify({__nerv_error: "empty"}));
      return;
    }
    const seatLabel = String(targetSeat || "").trim() || "coordinator";
    return runAsyncInquiry({
      path: "/api/decisions/ask",
      body: {
        case_id: caseId,
        decision_id: decisionId,
        target_seat: targetSeat,
        session_id: sess,
        question: q
      },
      loudRefresh: true,
      agentLabel: seatLabel,
      targetMenu: "inbox",
      targetPath: "/inbox",
      sentMsg: t("shell.ask.sent_inbox", "수신함 결정 건에 대해 컴패니언({id})에게 질문을 보냈습니다.", {id: seatLabel}),
      replyMsg: t("shell.ask.recorded", "수신함 질문에 대한 컴패니언({id})의 응답이 도착했습니다.", {id: seatLabel}),
      onResult: inq => { if (typeof onDone === "function") onDone(JSON.stringify(inq)); },
      onError: err => {
        if (typeof onDone === "function") {
          onDone(JSON.stringify({__nerv_error: String(err?.message || err || "error")}));
        }
      }
    });
  }
  async function submitDecision() {
    if (!pending || submitting) return;
    const action=pending, current=epoch;
    submitting=true; $("apply").disabled=true;
    startConfirmProgress(action);
    try {
      if (action.kind==="unlock_shared_workspace_edit") {
        const cb = action.onConfirm;
        closeConfirm();
        pending = null;
        submitting = false;
        if (typeof cb === "function") cb();
        return;
      } else if (action.kind==="leave_dirty") {
        clearFormDirty();
        const nextPath = action.targetPath;
        const nextWS = action.targetWorkspace;
        closeConfirm();
        pending = null;
        submitting = false;
        if (nextWS !== undefined) {
          workspaceID = nextWS;
          const sel = $("active-workspace");
          if (sel) {
            sel.value = workspaceID;
            const chosenOpt = sel.querySelector(`md-select-option[value="${CSS.escape(workspaceID)}"]`);
            if (chosenOpt) syncWorkspacePickerWidth(sel, chosenOpt.textContent || workspaceID);
          }
          saveWorkspaceID(workspaceID);
          const resetPath = workspaceSwitchResetPath(appPath());
          syncWorkspaceURL(false, resetPath);
          evidenceInvalidated?.("*");
          enter(zone);
        } else if (nextPath) {
          go(nextPath, {force: true});
        }
        return;
      } else if (action.kind==="delete_peer") {
        const res = await request("/api/peers/" + encodeURIComponent(action.peerId), {method: "DELETE"});
        if (current===epoch) {
          await refresh();
          if (current===epoch) showNotice(t("shell.done.peer_deleted", "피어 노드를 삭제했습니다 ({id}).", {id: action.peerId}), false, true, "success");
          if (typeof action.onDone === "function") action.onDone(JSON.stringify(res || {}));
        }
      } else if (action.kind==="prune") {
        await request("/api/seats/"+encodeURIComponent(action.seatId)+"/dossier/"+encodeURIComponent(action.entryId)+"?zone="+encodeURIComponent(action.seatZone),{method:"DELETE"});
        if (current===epoch) {await refresh(); if(current===epoch) showNotice(t("shell.done.prune","업무 지침·기록 항목을 삭제했습니다 ({id}).",{id:action.entryId}), false, true, "success");}
      } else if (action.kind==="delete_seat") {
        await request("/api/seats/"+encodeURIComponent(action.seatId)+"?zone="+encodeURIComponent(action.seatZone),{method:"DELETE"});
        if (current===epoch) {
          if (location.pathname === "/companions/" + encodeURIComponent(action.seatId) || location.pathname === "/seats/" + encodeURIComponent(action.seatId)) {
            history.replaceState(null, "", "/companions");
          }
          await refresh();
          if(current===epoch) showNotice(t("shell.done.seat_deleted","컴패니언을 삭제했습니다 ({id}).",{id:action.seatId}), false, true, "success");
        }
      } else if (action.kind==="restart_seat") {
        await request("/api/seats/"+encodeURIComponent(action.seatId)+"/restart",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({zone:action.seatZone})});
        if (current===epoch) {
          await refresh();
          if(current===epoch) showNotice(t("shell.done.seat_restart","에이전트 프로세스를 재부팅했습니다 ({id}). 다음 턴에 새 프로세스로 기동됩니다.",{id:action.seatId}), false, true, "success");
        }
      } else if (action.kind==="delete_project") {
        await request("/api/projects/"+encodeURIComponent(action.projectId),{method:"DELETE"});
        if (current===epoch) {await refresh(); if(current===epoch) showNotice(t("shell.done.project_deleted","배포 대상을 삭제했습니다 ({id}).",{id:action.projectId}), false, true, "success");}
      } else if (action.kind==="delete_workspace_project") {
        await request("/api/workspace/projects",{method:"DELETE",headers:{"Content-Type":"application/json"},body:JSON.stringify({project_id:action.projectId})});
        if (current===epoch && workspaceID===action.scope) {
          if (wpUiState.editingId === action.projectId) {
            wpUiState.formOpen = false;
            wpUiState.editingId = "";
            syncURL("/projects", true);
          }
          await refresh();
          if (current===epoch) showToast(t("projects.deleted","프로젝트를 삭제했습니다 ({id}).",{id:action.projectId}));
        }
      } else if (action.kind==="retry_release_tests") {
        await request("/api/releases/"+encodeURIComponent(action.releaseId)+"/tests",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({confirm:action.confirm})});
        if (current===epoch) await refresh();
      } else if (action.kind==="deploy") {
        const body = action.stageId ? {stage_id: action.stageId} : {};
        const result=await request("/api/releases/"+encodeURIComponent(action.releaseId)+"/deploy",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(body)});
        if (current===epoch) {await refresh(); if(current===epoch) showNotice(result.released === false ? t("releases.deploying","배포 반영 확인 중") : (action.stageId ? t("shell.done.deploy_stage","스테이지 배포를 완료했습니다 ({id} / {stage}).",{id:action.releaseId, stage:action.stageId}) : t("shell.done.deploy","릴리즈 배포를 기록했습니다 ({id}).",{id:action.releaseId})), false, true, "success");}
      } else if (action.kind==="archive_releases_batch") {
        const ids = Array.isArray(action.releaseIds) ? action.releaseIds : [];
        const total = ids.length;
        updateConfirmProgress(0, total, t("shell.progress.archive_batch_start", "릴리즈 {count}건 일괄 아카이브 준비 중…", {count: total}));
        let archivedCount = 0;
        for (let idx = 0; idx < total; idx++) {
          const rid = ids[idx];
          updateConfirmProgress(idx, total, t("shell.progress.archive_batch_item", "{id} 아카이브 중…", {id: rid}));
          await request("/api/releases/" + encodeURIComponent(rid) + "/archive", {
            method: "POST",
            headers: {"Content-Type": "application/json"},
            body: JSON.stringify({archived: true})
          });
          archivedCount++;
          updateConfirmProgress(archivedCount, total, t("shell.progress.archive_batch_item_done", "{id} 아카이브 완료", {id: rid}));
        }
        try {
          const raw = localStorage.getItem("nerv.archivedReleases") || "";
          const set = new Set(raw.split(",").map(s => s.trim()).filter(Boolean));
          ids.forEach(id => set.add(id));
          localStorage.setItem("nerv.archivedReleases", Array.from(set).join(","));
        } catch { /* ignore storage errors */ }
        if (current===epoch) {
          await refresh();
          if (current===epoch) showNotice(t("shell.done.release_archived_batch", "릴리즈 {count}건을 일괄 아카이브했습니다.", {count: archivedCount}), false, true, "success");
        }
      } else if (action.kind==="merge_release_prs") {
        const body = {merge_method: action.mergeMethod || "squash"};
        if (action.prNumber > 0) { body.pr_number = action.prNumber; body.repo = action.repo; }
        const result = await request("/api/releases/"+encodeURIComponent(action.releaseId)+"/merge-prs",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(body)});
        if (current===epoch) {
          await refresh();
          if (current===epoch) {
            const count = Array.isArray(result.merged) ? result.merged.filter(m => m && m.merged).length : 0;
            const sha = result.candidate_sha ? String(result.candidate_sha).slice(0, 7) : "";
            const msg = !count && !result.updated_sha
              ? t("shell.done.merge_prs_sync", "PR 병합 상태를 확인했습니다.")
              : result.updated_sha && sha
              ? t("shell.done.merge_prs_sha", "PR {count}건 Merge 완료 · candidate_sha 갱신 ({sha})", {count, sha})
              : t("shell.done.merge_prs", "PR {count}건 Merge를 완료했습니다.", {count});
            showNotice(result.test_dispatch_error || msg, !!result.test_dispatch_error, true);
          }
        }
      } else if (action.kind==="rollback") {
        const result=await request("/api/releases/"+encodeURIComponent(action.releaseId)+"/rollback",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({reason:action.reason})});
        if (current===epoch) {await refresh(); if(current===epoch) showNotice(result.rolled_back === false ? t("releases.rollingBack","롤백 반영 확인 중") : t("shell.done.rollback","릴리즈 롤백을 기록했습니다 ({id}).",{id:action.releaseId}), false, true, "success");}
      } else {
        const result=await request("/api/decisions/resolve",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(action.body)});
        if (current===epoch) {
          await refresh();
          if (current===epoch) {
            const createdCaseId = String(result?.created_case_id || "").trim();
            if (createdCaseId) {
              const seat = String(result?.assigned_seat || "").trim();
              const cMsg = seat
                ? t("shell.done.release_failure_case_seat", "릴리즈 실패 수정 케이스({id})를 생성하고 {companion} 컴패니언 실행을 시작했습니다.", {id: createdCaseId, companion: seat})
                : t("shell.done.release_failure_case", "릴리즈 실패 수정 케이스({id})를 생성했습니다.", {id: createdCaseId});
              showToast(cMsg, {
                level: "success",
                timeout: 7000,
                action: t("shell.open_case", "케이스 열기"),
                onAction: () => go("/cases/" + encodeURIComponent(createdCaseId))
              });
            } else if (result?.action_error) {
              showNotice(String(result.action_error), true, true, "error");
            } else if (result?.rerun_dispatched) {
              showNotice(t("shell.done.release_failure_rerun", "실패한 마일스톤({id}) 재실행을 시작했습니다.", {id: result.milestone_id || ""}), false, true, "success");
            } else {
              showNotice(result.published?t("shell.done.published","산출물을 개방 구역에 게시했습니다."):t("shell.done.decision","결정을 기록했습니다."), false, true, "success");
            }
          }
        }
      }
    } catch(err) {
      if (current===epoch && err.status===409 && action.kind==="decision") {await refresh(); if(current===epoch) showNotice(t("shell.conflict.inbox","수신함이 변경됐습니다. 최신 근거를 확인하고 다시 선택하세요."), true, true);}
      else if (current===epoch && err.status===400 && action.kind==="decision") {
        const key = action.body.case_id+"/"+action.body.decision_id;
        evidenceInvalidated?.(key);
        const card = panels.get("decision/" + key);
        if (card) card.inputs = null;
        lastBody = "";
        await refresh({silent:true});
        if(current===epoch) fail(err);
      }
      else if(current===epoch) fail(err);
    } finally {
      submitting=false; $("apply").disabled=false; pending=null;
      closeConfirm();
    }
  }
  function unwrapTokenInput(raw) {
    const trimmed = String(raw || "").trim();
    if (!trimmed.startsWith("{")) return trimmed;
    try {
      const obj = JSON.parse(trimmed);
      if (obj && typeof obj === "object") {
        return String(obj.secure_token || obj.open_token || obj.token || trimmed).trim();
      }
    } catch { /* keep raw string */ }
    return trimmed;
  }
  function installSingleLineInputGuards() {
    if (typeof CSSStyleSheet === "undefined") return;
    const attachShadowRule = (tagName, cssText) => {
      const apply = () => {
        const Ctor = customElements.get(tagName);
        if (!Ctor) return;
        const sheet = new CSSStyleSheet();
        sheet.replaceSync(cssText);
        if (Array.isArray(Ctor.elementStyles) && !Ctor.__nervNoWrapApplied) {
          Ctor.elementStyles.push(sheet);
          Ctor.__nervNoWrapApplied = true;
        }
        for (const el of document.querySelectorAll(tagName)) {
          const sr = el.shadowRoot;
          if (sr && Array.isArray(sr.adoptedStyleSheets) && !sr.adoptedStyleSheets.includes(sheet)) {
            sr.adoptedStyleSheets = [...sr.adoptedStyleSheets, sheet];
          }
        }
      };
      if (customElements.get(tagName)) apply();
      else customElements.whenDefined(tagName).then(apply);
    };
    const selectCSS = `
      :host(.dock-seat),
      :host(.workspace-picker) {
        min-width: 0 !important;
      }
      :host(.dock-seat) .select,
      :host(.dock-seat) .field {
        min-width: 0 !important;
        width: 100% !important;
        max-width: 100% !important;
        height: 36px !important;
        min-height: 36px !important;
      }
      :host(.dock-seat) .field {
        overflow: hidden !important;
      }
      :host(.workspace-picker) .select,
      :host(.workspace-picker) .field {
        min-width: 0 !important;
        width: 100% !important;
        max-width: 100% !important;
      }
      #label {
        white-space: nowrap !important;
        overflow: hidden !important;
        text-overflow: ellipsis !important;
        display: block !important;
        width: 100% !important;
        max-width: 100% !important;
        min-width: 0 !important;
      }
      md-menu {
        min-width: max(var(--__menu-min-width, 100%), min(max-content, 92vw)) !important;
        max-width: min(92vw, 760px) !important;
      }
      @media (max-width: 960px) {
        :host(.dock-seat) md-menu {
          --md-menu-container-max-height: min(44dvh, 280px);
          max-height: min(44dvh, 280px) !important;
          z-index: 80 !important;
        }
      }
    `;
    attachShadowRule("md-outlined-select", selectCSS);
    attachShadowRule("md-filled-select", selectCSS);
    attachShadowRule("md-select-option", `
      md-item {
        white-space: nowrap !important;
      }
    `);
    const fieldLabelCSS = `
      .field, .container-overflow, .container, .middle, .content, .content-slot {
        min-width: 0 !important;
        max-width: 100% !important;
      }
      .middle, .content, .content-slot {
        overflow: hidden !important;
      }
      .label.resting, .label.floating {
        white-space: nowrap !important;
        overflow: hidden !important;
        text-overflow: ellipsis !important;
        max-width: 100% !important;
      }
      .supporting-text {
        white-space: normal !important;
        overflow-wrap: anywhere !important;
        word-break: break-word !important;
        min-width: 0 !important;
        max-width: 100% !important;
      }
    `;
    attachShadowRule("md-outlined-field", fieldLabelCSS);
    attachShadowRule("md-filled-field", fieldLabelCSS);
  }
  async function decideHandoff(node,id,action,result) {
    try {
      await request("/api/remote-handoffs?zone="+encodeURIComponent(zone), {method:"POST", headers:{"Content-Type":"application/json"},body:JSON.stringify({node,id,action,result})});
      await refresh({silent:true});
    } catch(err){fail(err);}
  }
