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
    add(titleBox, "p", t("projects.subtitle", "프로젝트별 저장소, 외부 자원, 배포 스테이지 및 연결된 케이스를 한눈에 보고 관리합니다."), "proj-manager-desc");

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
      if (rx && typeof rx.fromEvent === "function") {
        const sub = rx.fromEvent(searchInput, "input")
          .pipe(rx.map(() => searchInput.value), rx.debounceTime(140), rx.distinctUntilChanged())
          .subscribe(val => {
            wpUiState.search = val;
            renderCards();
          });
        onPageCleanup(() => sub.unsubscribe());
      } else {
        searchInput.addEventListener("input", () => {
          wpUiState.search = searchInput.value;
          renderCards();
        });
      }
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
          add(badges, "span", `${t("releases.tab.projects", "배포 스테이지")} ${p.deployment_targets.length}`, "badge neutral");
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
            items.forEach((item, idx) => renderItem(list, item, idx, items));
          }
        };

        addMetaRow(t("projects.repositories", "저장소"), p.repositories || [], (list, repo) => {
          add(list, "code", repo, "wp-tag is-mono");
        });
        addMetaRow(t("releases.tab.projects", "배포 스테이지"), p.deployment_targets || [], (list, tid, idx, arr) => {
          const tgt = targetById.get(tid);
          const text = tgt ? formatNamedId(tgt.name || tid, tgt.repo_id) : tid;
          const chip = add(list, "button", text, "wp-tag is-stage-link");
          chip.type = "button";
          chip.dataset.deployStageId = tid;
          chip.onclick = () => go("/releases/stages");
          if (idx < arr.length - 1) {
            const arrow = add(list, "span", "→", "wp-stage-arrow");
            arrow.setAttribute("aria-hidden", "true");
          }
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
