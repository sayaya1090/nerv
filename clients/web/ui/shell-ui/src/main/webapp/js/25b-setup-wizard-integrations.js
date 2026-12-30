  function buildProvisionIntegrationSteps(ctx) {
    const {
      isInitial, stepById, stepIndexOf, makeStepCard, addText, addSelect, syncSelectOptions, fields, seatEntries, stageEntries, provState, harnessSelectOptions, syncSeatRepoOptions, clearFieldError,
      capApi, capState, toggles, wizard, setForkModuleSelected, syncWizardView, collectRepoRows, collectStageRows, refreshCapabilityPreview, clearStepErrors
    } = ctx;

    // --- Fork Step: seats (Dynamic Multi-Seat Team Cards) ---
    const seatContent = makeStepCard(stepById.seats, stepIndexOf("seats"));
    const seatsList = document.createElement("div");
    seatsList.id = "provision-seats-list";
    seatsList.className = "provision-dyn-list";
    seatContent.append(seatsList);

    const reindexSeatRows = () => {
      seatEntries.forEach((entry, idx) => {
        const idKey = idx === 0 ? "prov-seat-id" : `prov-seat-id-${idx}`;
        const delKey = idx === 0 ? "prov-seat-delegate" : `prov-seat-delegate-${idx}`;
        const repoKey = idx === 0 ? "prov-seat-repo" : `prov-seat-repo-${idx}`;
        const respKey = idx === 0 ? "prov-seat-resp" : `prov-seat-resp-${idx}`;
        const instKey = idx === 0 ? "prov-seat-inst" : `prov-seat-inst-${idx}`;
        entry.idField.id = idKey;
        entry.delegateField.id = delKey;
        entry.repoField.id = repoKey;
        entry.respField.id = respKey;
        entry.instField.id = instKey;
        fields[idKey] = entry.idField;
        fields[delKey] = entry.delegateField;
        fields[repoKey] = entry.repoField;
        fields[respKey] = entry.respField;
        fields[instKey] = entry.instField;
        entry.titleEl.textContent = t("setup.seat.rowTitle", "컴패니언 #{num}", {num: idx + 1});
        entry.removeBtn.hidden = seatEntries.length <= 1;
      });
    };

    const addSeatRow = (initial = {}, animate = false) => {
      const idx = seatEntries.length;
      const row = document.createElement("div");
      row.className = `provision-dyn-row${animate ? " is-row-entering" : ""}`;

      const rHead = document.createElement("div");
      rHead.className = "provision-dyn-row-head";
      const rTitle = document.createElement("span");
      rTitle.className = "provision-dyn-row-title";
      const rmBtn = document.createElement("md-text-button");
      rmBtn.type = "button";
      rmBtn.className = "provision-row-remove";
      rmBtn.textContent = t("setup.row.remove", "삭제");
      rHead.append(rTitle, rmBtn);

      const grid = document.createElement("div");
      grid.className = "form-grid";
      const idKey = idx === 0 ? "prov-seat-id" : `prov-seat-id-${idx}`;
      const delKey = idx === 0 ? "prov-seat-delegate" : `prov-seat-delegate-${idx}`;
      const repoKey = idx === 0 ? "prov-seat-repo" : `prov-seat-repo-${idx}`;
      const respKey = idx === 0 ? "prov-seat-resp" : `prov-seat-resp-${idx}`;
      const instKey = idx === 0 ? "prov-seat-inst" : `prov-seat-inst-${idx}`;

      const idField = addText(
        grid,
        idKey,
        t("setup.field.seatId", "컴패니언 ID"),
        initial.seat_id || "",
        {
          required: true,
          placeholder: idx === 0 ? "backend-lead" : "frontend-lead",
          supportingText: t("setup.hint.seatId", "콘솔과 독에서 표시할 에이전트 ID"),
        }
      );
      const delegateField = addSelect(
        grid,
        delKey,
        t("setup.field.seatDelegate", "실행 하네스"),
        harnessSelectOptions(),
        initial.delegate || provState.selectedHarness || "codex",
        {
          required: true,
          supportingText: t("setup.hint.seatDelegate", "설치된 CLI 하네스 선택"),
        }
      );
      const repoField = addSelect(
        grid,
        repoKey,
        t("setup.field.seatRepo", "담당 저장소"),
        [{value: "", label: t("setup.seat.repoNone", "저장소 미지정 (워크스페이스 기본)")}],
        initial.repo_id || "",
        {
          spanFull: true,
          supportingText: t("setup.hint.seatRepo", "작업 저장소 단계에서 등록한 저장소 선택"),
        }
      );
      const respField = addText(
        grid,
        respKey,
        t("setup.field.seatResp", "담당 업무 (R&R)"),
        initial.responsibility || "",
        {
          spanFull: true,
          placeholder: t("setup.ph.seatResp", "Go 백엔드 API 및 테스트"),
          supportingText: t("setup.hint.seatResp", "새 이슈 자동 추천 기준"),
        }
      );
      const instField = addText(
        grid,
        instKey,
        t("setup.field.seatInst", "행동 지침 초안"),
        initial.instructions || "",
        {
          spanFull: true,
          placeholder: t("setup.ph.seatInst", "소스 변경은 PR 생성, 테스트 통과 후 보고"),
          supportingText: t("setup.hint.seatInst", "매 턴 주입되는 상시 팀 규칙"),
        }
      );

      row.append(rHead, grid);
      seatsList.append(row);
      const entry = {row, titleEl: rTitle, removeBtn: rmBtn, idField, delegateField, repoField, respField, instField};
      seatEntries.push(entry);

      rmBtn.onclick = () => {
        if (seatEntries.length <= 1) return;
        const removeNow = () => {
          const pos = seatEntries.indexOf(entry);
          if (pos >= 0) seatEntries.splice(pos, 1);
          row.remove();
          reindexSeatRows();
        };
        row.classList.add("is-row-leaving");
        setTimeout(removeNow, 140);
      };

      reindexSeatRows();
      syncSeatRepoOptions();
      if (initial.repo_id && repoField) {
        repoField.value = initial.repo_id;
      }
      if (animate) idField.focus?.();
      return entry;
    };
    addSeatRow({}, false);

    const seatActions = document.createElement("div");
    seatActions.className = "provision-dyn-actions";
    const addSeatBtn = document.createElement("md-outlined-button");
    addSeatBtn.id = "provision-add-seat-btn";
    addSeatBtn.type = "button";
    addSeatBtn.textContent = t("setup.seat.addBtn", "+ 에이전트 추가");
    addSeatBtn.onclick = () => addSeatRow({}, true);
    seatActions.append(addSeatBtn);
    seatContent.append(seatActions);

    // --- Fork Step: connector ---
    const connContent = makeStepCard(stepById.connector, stepIndexOf("connector"));
    const connGrid = document.createElement("div");
    connGrid.className = "form-grid";
    connContent.append(connGrid);
    const connProviderField = addSelect(
      connGrid,
      "prov-conn-provider",
      t("setup.field.connProvider", "커넥터 프로바이더"),
      [
        {value: "github", label: "GitHub"},
        {value: "gitlab", label: "GitLab"},
        {value: "jira", label: "Jira"},
        {value: "slack", label: "Slack"},
      ],
      "github",
      {
        required: true,
        spanFull: true,
        supportingText: t("setup.hint.connProvider", "이슈·PR·CI를 연동할 외부 플랫폼 선택"),
      }
    );
    if (connProviderField && typeof nervIcon === "function") {
      for (const opt of connProviderField.querySelectorAll("md-select-option")) {
        const pv = opt.getAttribute("value");
        if (pv === "github" || pv === "gitlab" || pv === "jira" || pv === "slack") {
          const ic = nervIcon(pv, { style: "brands", size: "sm" });
          if (ic) { ic.setAttribute("slot", "start"); opt.prepend(ic); }
        }
      }
    }
    addText(
      connGrid,
      "prov-conn-name",
      t("setup.field.connName", "커넥터 이름"),
      "",
      {
        required: true,
        placeholder: "github-my-app",
        supportingText: t("setup.hint.connName", "커넥터 고유 식별 이름"),
      }
    );
    const connRepoField = addText(
      connGrid,
      "prov-conn-repo",
      t("setup.field.connRepo", "대상 저장소 (owner/repo)"),
      "",
      {
        required: true,
        placeholder: "my-org/my-repo",
        supportingText: t("setup.hint.connRepo", "owner/repo 형식"),
      }
    );
    const connAuthField = addText(
      connGrid,
      "prov-conn-auth",
      t("setup.field.connAuth", "인증 환경변수 이름"),
      "GITHUB_TOKEN",
      {
        spanFull: true,
        placeholder: "GITHUB_TOKEN",
        supportingText: t("setup.hint.connAuth", "토큰 값이 아닌 서버 환경변수 이름만 입력"),
      }
    );
    connProviderField.addEventListener("change", () => {
      const prov = String(connProviderField.value || "github").trim().toLowerCase();
      if (prov === "gitlab") {
        connRepoField.setAttribute("label", t("setup.field.connRepoGitlab", "GitLab 프로젝트 (group/project)") + " *");
        connRepoField.setAttribute("placeholder", "my-org/my-project");
        if (!connAuthField.value || connAuthField.value === "GITHUB_TOKEN") connAuthField.value = "GITLAB_TOKEN";
      } else {
        connRepoField.setAttribute("label", t("setup.field.connRepo", "GitHub 저장소 (owner/repo)") + " *");
        connRepoField.setAttribute("placeholder", "my-org/my-repo");
        if (!connAuthField.value || connAuthField.value === "GITLAB_TOKEN") connAuthField.value = "GITHUB_TOKEN";
      }
    });

    // --- Fork Step: endpoint (initial only, node-wide) ---
    if (isInitial && stepById.endpoint) {
      const epContent = makeStepCard(stepById.endpoint, stepIndexOf("endpoint"));
      const epGrid = document.createElement("div");
      epGrid.className = "form-grid";
      epContent.append(epGrid);
      addText(
        epGrid,
        "prov-ep-name",
        t("setup.field.epName", "모델 엔드포인트 이름"),
        "",
        {
          required: true,
          placeholder: "corp-llm",
          supportingText: t("setup.hint.epName", "컴패니언에서 참조할 엔드포인트 별칭"),
        }
      );
      addText(
        epGrid,
        "prov-ep-url",
        t("setup.field.epUrl", "모델 엔드포인트 URL"),
        "",
        {
          required: true,
          placeholder: "https://llm.internal.example/v1",
          supportingText: t("setup.hint.epUrl", "OpenAI 호환 게이트웨이 기본 URL"),
        }
      );
    }

    // --- Fork Step: vault (initial only, node-wide) ---
    if (isInitial && stepById.vault) {
      const vaultContent = makeStepCard(stepById.vault, stepIndexOf("vault"));
      const vaultGrid = document.createElement("div");
      vaultGrid.className = "form-grid";
      vaultContent.append(vaultGrid);
      addText(
        vaultGrid,
        "prov-vault-name",
        t("setup.field.vaultName", "Obsidian Vault 이름"),
        "",
        {
          required: true,
          placeholder: "team-docs",
          supportingText: t("setup.hint.vaultName", "지식 저장소 식별 이름"),
        }
      );
      addText(
        vaultGrid,
        "prov-vault-path",
        t("setup.field.vaultPath", "Obsidian Vault 경로"),
        "",
        {
          required: true,
          placeholder: "~/Documents/team-vault",
          supportingText: t("setup.hint.vaultPath", "호스트의 Obsidian Vault 디렉터리 경로"),
        }
      );
    }

    // --- Fork Step: stages (v1 Multi-Stage with explicit PR/Back-Merge policy, optional advanced release_policy & milestones, read-only approved runners) ---
    const stageContent = makeStepCard(stepById.stages, stepIndexOf("stages"));

    const stageKindBox = document.createElement("div");
    stageKindBox.id = "prov-stage-kind-box";
    stageKindBox.className = "provision-stage-kind-box";
    const stageKindGrid = document.createElement("div");
    stageKindGrid.className = "form-grid";
    const stageKindField = addSelect(
      stageKindGrid,
      "prov-stage-kind",
      t("setup.stage.kind.label", "단계 유형"),
      [
        {value: "software", label: t("setup.stage.kind.software", "소프트웨어 배포 (Git 저장소 필요)")},
        {value: "generic", label: t("setup.stage.kind.generic", "범용 단계 (Git 연결 없이 사용 가능)")},
      ],
      capState ? capState.stageKind : "software",
      {spanFull: true}
    );
    const stageKindHint = document.createElement("p");
    stageKindHint.id = "prov-stage-kind-hint";
    stageKindHint.className = "panel-sub provision-stage-kind-hint";
    stageKindBox.append(stageKindGrid, stageKindHint);
    stageContent.append(stageKindBox);

    const stageRepoBlocker = document.createElement("div");
    stageRepoBlocker.id = "prov-stage-repo-blocker";
    stageRepoBlocker.className = "provision-stage-repo-blocker";
    stageRepoBlocker.setAttribute("role", "alert");
    stageRepoBlocker.hidden = true;
    const blockerTitle = document.createElement("strong");
    blockerTitle.textContent = t("setup.stage.repoBlocker.title", "소프트웨어 배포 스테이지를 저장하려면 연결된 저장소가 필요합니다.");
    const blockerDesc = document.createElement("p");
    blockerDesc.textContent = t("setup.stage.repoBlocker.desc", "작업 저장소를 새로 연결하거나, Git 저장소가 필요 없는 범용 단계로 전환해 주세요.");
    const blockerActions = document.createElement("div");
    blockerActions.className = "provision-stage-repo-blocker-actions";
    const connectRepoBtn = document.createElement("md-filled-tonal-button");
    connectRepoBtn.id = "prov-stage-connect-repo-btn";
    connectRepoBtn.type = "button";
    connectRepoBtn.textContent = t("setup.stage.repoBlocker.connectBtn", "새 저장소 연결하기 →");
    connectRepoBtn.onclick = () => {
      if (typeof setForkModuleSelected === "function") {
        setForkModuleSelected("repo", true, {stayOnId: "repo"});
      }
      if (wizard) {
        stepProvisionWizard(wizard, "goto", "repo");
        syncWizardView?.("back");
      }
    };
    const switchGenericBtn = document.createElement("md-outlined-button");
    switchGenericBtn.id = "prov-stage-switch-generic-btn";
    switchGenericBtn.type = "button";
    switchGenericBtn.textContent = t("setup.stage.repoBlocker.switchGenericBtn", "범용 단계로 전환");
    switchGenericBtn.onclick = () => {
      if (capState) capState.stageKind = "generic";
      stageKindField.value = "generic";
      stageKindField.setAttribute("value", "generic");
      if (typeof clearStepErrors === "function") clearStepErrors("stages");
      syncStageCapabilityUI();
      if (typeof refreshCapabilityPreview === "function") refreshCapabilityPreview();
    };
    blockerActions.append(connectRepoBtn, switchGenericBtn);
    stageRepoBlocker.append(blockerTitle, blockerDesc, blockerActions);
    stageContent.append(stageRepoBlocker);

    const stageCondGuide = document.createElement("section");
    stageCondGuide.id = "prov-stage-conditions-guide";
    stageCondGuide.className = "provision-stage-conditions-guide";
    const condTitle = document.createElement("h5");
    condTitle.textContent = t("setup.stage.cond.title", "PR · 자동화 · 역병합 · CI 조건 구분");
    const condGrid = document.createElement("div");
    condGrid.className = "provision-stage-conditions-grid";
    const condSpecs = [
      {id: "pr_usage", titleKey: "setup.stage.cond.prUsage.title", descKey: "setup.stage.cond.prUsage.desc"},
      {id: "pr_automation", titleKey: "setup.stage.cond.prAutomation.title", descKey: "setup.stage.cond.prAutomation.desc"},
      {id: "backmerge", titleKey: "setup.stage.cond.backmerge.title", descKey: "setup.stage.cond.backmerge.desc"},
      {id: "ci", titleKey: "setup.stage.cond.ci.title", descKey: "setup.stage.cond.ci.desc"},
    ];
    const condCards = Object.create(null);
    for (const cs of condSpecs) {
      const card = document.createElement("div");
      card.className = "provision-stage-cond-card";
      card.dataset.condId = cs.id;
      const h = document.createElement("strong");
      h.textContent = t(cs.titleKey, cs.id);
      const p = document.createElement("p");
      p.textContent = t(cs.descKey, "");
      const meta = document.createElement("small");
      meta.className = "provision-stage-cond-meta";
      card.append(h, p, meta);
      condGrid.append(card);
      condCards[cs.id] = {card, meta};
    }
    stageCondGuide.append(condTitle, condGrid);
    stageContent.append(stageCondGuide);

    const stagesList = document.createElement("div");
    stagesList.id = "provision-stages-list";
    stagesList.className = "provision-dyn-list";
    stageContent.append(stagesList);

    const reindexStageRows = () => {
      stageEntries.forEach((entry, idx) => {
        const idKey = idx === 0 ? "prov-stage-staging" : `prov-stage-id-${idx}`;
        const nameKey = `prov-stage-name-${idx}`;
        const repoKey = `prov-stage-repo-${idx}`;
        const branchKey = `prov-stage-branch-${idx}`;
        const envKey = `prov-stage-env-${idx}`;
        const connKey = `prov-stage-conn-${idx}`;
        const upstreamsKey = `prov-stage-upstreams-${idx}`;
        const descKey = `prov-stage-desc-${idx}`;
        const prKey = `prov-stage-pr-${idx}`;
        const bmModeKey = `prov-stage-bm-mode-${idx}`;
        const bmMethodKey = `prov-stage-bm-method-${idx}`;
        const bmWfKey = `prov-stage-bm-wf-${idx}`;
        const bmCiKey = `prov-stage-bm-ci-${idx}`;
        const bmCheckKey = `prov-stage-bm-check-${idx}`;

        entry.idField.id = idKey;
        entry.nameField.id = nameKey;
        entry.repoField.id = repoKey;
        entry.branchField.id = branchKey;
        entry.envField.id = envKey;
        entry.connField.id = connKey;
        entry.upstreamsField.id = upstreamsKey;
        entry.descField.id = descKey;
        entry.prField.id = prKey;
        entry.bmModeField.id = bmModeKey;
        entry.verificationField.id = `prov-stage-bm-verification-${idx}`;
        entry.bmMethodField.id = bmMethodKey;
        entry.bmWfField.id = bmWfKey;
        entry.bmCiField.id = bmCiKey;
        entry.bmCheckField.id = bmCheckKey;
        entry.row.dataset.stageIndex = String(idx);

        fields[idKey] = entry.idField;
        fields[nameKey] = entry.nameField;
        fields[repoKey] = entry.repoField;
        fields[branchKey] = entry.branchField;
        fields[envKey] = entry.envField;
        fields[connKey] = entry.connField;
        fields[upstreamsKey] = entry.upstreamsField;
        fields[descKey] = entry.descField;
        fields[prKey] = entry.prField;
        fields[bmModeKey] = entry.bmModeField;
        fields[entry.verificationField.id] = entry.verificationField;
        fields[bmMethodKey] = entry.bmMethodField;
        fields[bmWfKey] = entry.bmWfField;
        fields[bmCiKey] = entry.bmCiField;
        fields[bmCheckKey] = entry.bmCheckField;

        entry.titleEl.textContent = t("setup.stage.rowTitle", "배포 스테이지 #{num}", {num: idx + 1});
        entry.upBtn.disabled = idx === 0;
        entry.downBtn.disabled = idx === stageEntries.length - 1;
        entry.removeBtn.hidden = stageEntries.length <= 1;
      });
      syncSeatRepoOptions();
    };

    const addStageRow = (initial = {}, animate = false) => {
      const idx = stageEntries.length;
      const row = document.createElement("div");
      row.className = `provision-dyn-row provision-stage-row${animate ? " is-row-entering" : ""}`;
      row.dataset.stageIndex = String(idx);

      const rHead = document.createElement("div");
      rHead.className = "provision-dyn-row-head";
      const rTitle = document.createElement("span");
      rTitle.className = "provision-dyn-row-title";
      const rBtns = document.createElement("div");
      rBtns.className = "provision-row-actions";
      const upBtn = document.createElement("md-text-button");
      upBtn.type = "button";
      upBtn.className = "provision-row-move-up";
      upBtn.textContent = t("setup.stage.moveUp", "위로");
      const downBtn = document.createElement("md-text-button");
      downBtn.type = "button";
      downBtn.className = "provision-row-move-down";
      downBtn.textContent = t("setup.stage.moveDown", "아래로");
      const rmBtn = document.createElement("md-text-button");
      rmBtn.type = "button";
      rmBtn.className = "provision-row-remove";
      rmBtn.textContent = t("setup.row.remove", "삭제");
      rBtns.append(upBtn, downBtn, rmBtn);
      rHead.append(rTitle, rBtns);

      const grid = document.createElement("div");
      grid.className = "form-grid";
      const idKey = idx === 0 ? "prov-stage-staging" : `prov-stage-id-${idx}`;
      const idField = addText(
        grid,
        idKey,
        t("setup.stage.field.id", "스테이지 ID (project_id)"),
        initial.project_id || "",
        {required: true, placeholder: idx === 0 ? "staging" : "production"}
      );
      const nameField = addText(
        grid,
        `prov-stage-name-${idx}`,
        t("setup.stage.field.name", "스테이지 표시 이름"),
        initial.name || "",
        {placeholder: idx === 0 ? "Staging" : "Production"}
      );
      const repoField = addSelect(
        grid,
        `prov-stage-repo-${idx}`,
        t("setup.stage.field.repo", "대상 저장소"),
        [{value: "", label: t("setup.seat.repoNone", "저장소 미지정 (워크스페이스 기본)")}],
        initial.target_repo_id || "",
        {}
      );
      const branchField = addText(
        grid,
        `prov-stage-branch-${idx}`,
        t("setup.stage.field.branch", "기본 브랜치"),
        initial.default_branch || "main",
        {placeholder: "main"}
      );
      const envField = addSelect(
        grid,
        `prov-stage-env-${idx}`,
        t("setup.stage.field.env", "배포 환경"),
        [
          {value: "staging", label: t("setup.stage.env.staging", "staging (스테이징)")},
          {value: "production", label: t("setup.stage.env.production", "production (운영)")},
          {value: "qa", label: t("setup.stage.env.qa", "qa (QA)")},
          {value: "dev", label: t("setup.stage.env.dev", "dev (개발)")},
        ],
        initial.default_environment || (idx === 0 ? "staging" : "production"),
        {}
      );
      const connField = addText(
        grid,
        `prov-stage-conn-${idx}`,
        t("setup.stage.field.connector", "CI 커넥터"),
        initial.ci_connector || "",
        {placeholder: "github-my-app"}
      );
      const upstreamsField = addText(
        grid,
        `prov-stage-upstreams-${idx}`,
        t("setup.stage.field.upstreams", "선행 스테이지 (쉼표 구분)"),
        Array.isArray(initial.upstream_targets) ? initial.upstream_targets.join(", ") : String(initial.upstream_targets || ""),
        {placeholder: idx > 0 ? "staging" : ""}
      );
      const descField = addText(
        grid,
        `prov-stage-desc-${idx}`,
        t("setup.stage.field.desc", "스테이지 설명 (선택)"),
        initial.description || "",
        {}
      );

      // Required v1 PR usage & Back-merge mode (NO automatic default selection)
      const policyGrid = document.createElement("div");
      policyGrid.className = "form-grid provision-stage-policy-grid";
      const prField = addSelect(
        policyGrid,
        `prov-stage-pr-${idx}`,
        t("setup.stage.field.prUsage", "PR 사용 정책 (pr_usage)"),
        [
          {value: "", label: t("setup.stage.pr.selectPlaceholder", "PR 사용 정책을 선택하세요 (필수)")},
          {value: "allowed", label: t("setup.stage.pr.allowed", "allowed (PR 사용)")},
          {value: "forbidden", label: t("setup.stage.pr.forbidden", "forbidden (PR 금지 · 역병합 비활성만 가능)")},
        ],
        initial.pr_usage || "",
        {required: true}
      );
      const bmModeOptions = (prVal) => [
        {value: "", label: t("setup.stage.bm.selectPlaceholder", "역병합 방식을 선택하세요 (필수)")},
        {value: "disabled", label: t("setup.stage.bm.disabled", "disabled (역병합 사용 안 함)")},
        ...(prVal === "forbidden" ? [] : [
          {value: "case", label: t("setup.stage.bm.case", "case (케이스 기반 역병합 PR)")},
          {value: "actions", label: t("setup.stage.bm.actions", "actions (GitHub/CI 워크플로 자동 역병합)")},
        ]),
      ];
      const bmModeField = addSelect(
        policyGrid,
        `prov-stage-bm-mode-${idx}`,
        t("setup.stage.field.bmMode", "역병합 방식 (back_merge_mode)"),
        bmModeOptions(initial.pr_usage || ""),
        initial.back_merge_mode || "",
        {required: true}
      );

      const verificationField = addSelect(
        policyGrid, `prov-stage-bm-verification-${idx}`,
        t("setup.bm.verification", "역병합 검증 방식"),
        [
          {value: "github", label: t("setup.bm.github", "GitHub 브랜치 보호")},
          {value: "nerv_ci", label: t("setup.bm.nerv", "NERV 자체 CI 검증")},
        ],
        initial.back_merge_verification || "github", {}
      );
      const policyHint = document.createElement("p");
      policyHint.className = "form-span-full";
      policyHint.setAttribute("role", "status");
      policyGrid.append(policyHint);
      const bmMethodWrap = document.createElement("div");
      bmMethodWrap.className = "provision-stage-cond-wrap form-span-full";
      const bmMethodField = addText(
        bmMethodWrap,
        `prov-stage-bm-method-${idx}`,
        t("setup.stage.field.bmMethod", "역병합 병합 방식 (back_merge_method)"),
        "merge",
        {spanFull: true}
      );
      bmMethodField.setAttribute("readonly", "");
      bmMethodField.disabled = true;

      const bmActionsGrid = document.createElement("div");
      bmActionsGrid.className = "form-grid form-span-full provision-stage-actions-grid";
      const bmWfField = addText(
        bmActionsGrid,
        `prov-stage-bm-wf-${idx}`,
        t("setup.stage.field.bmWorkflow", "역병합 워크플로 (back_merge_workflow)"),
        initial.back_merge_workflow || "",
        {required: true, placeholder: "back-merge.yml"}
      );
      const bmCiField = addText(
        bmActionsGrid,
        `prov-stage-bm-ci-${idx}`,
        t("setup.stage.field.bmCi", "검증 CI 워크플로 (back_merge_ci)"),
        initial.back_merge_ci || "",
        {required: true, placeholder: "ci.yml"}
      );
      const bmCheckField = addText(
        bmActionsGrid,
        `prov-stage-bm-check-${idx}`,
        t("setup.stage.field.bmCheck", "필수 검사 이름 (back_merge_check)"),
        initial.back_merge_check || "",
        {required: true, placeholder: "pr-gate", spanFull: true}
      );

      policyGrid.append(bmMethodWrap, bmActionsGrid);

      const syncPolicyVisibility = () => {
        const prVal = String(prField.value || "").trim();
        let bmVal = String(bmModeField.value || "").trim();
        if (prVal === "forbidden" && bmVal && bmVal !== "disabled") {
          bmVal = "";
        }
        syncSelectOptions(bmModeField, bmModeOptions(prVal), bmVal);
        const effBm = String(bmModeField.value || "").trim();
        const showMethod = effBm === "case" || effBm === "actions";
        const showActions = effBm === "actions";
        bmMethodWrap.hidden = !showMethod;
        verificationField.disabled = !showMethod;
        const nerv = showMethod && verificationField.value === "nerv_ci";
        policyHint.textContent = [
          nerv && t("setup.bm.warning", "브랜치 보호가 없는 비공개 저장소 전용입니다. 최신 PR 커밋의 지정 워크플로 최신 실행과 필수 검사가 모두 성공해야 합니다. NERV 밖의 직접 push, 강제 push, 수동 병합은 통제할 수 없습니다."),
          showActions && t("setup.bm.dependencies", "Actions에는 back-merge 환경과 BACK_MERGE_TOKEN 시크릿이 필요합니다. 환경을 사용할 수 없으면 케이스 방식을 선택하세요."),
          showActions && nerv && t("setup.bm.variable", "NERV_BACK_MERGE_POLICY에서 verification을 nerv_ci로 설정하세요.")
        ].filter(Boolean).join(" ");
        policyHint.hidden = !policyHint.textContent;
        bmWfField.hidden = !showActions;
        bmActionsGrid.hidden = !(showActions || nerv);
        if (!showActions && typeof clearFieldError === "function") clearFieldError(bmWfField.id);
        if (bmActionsGrid.hidden && typeof clearFieldError === "function") {
          clearFieldError(bmCiField.id);
          clearFieldError(bmCheckField.id);
        }
      };
      prField.addEventListener("change", () => {
        syncPolicyVisibility();
        syncStageCapabilityUI();
      });
      verificationField.addEventListener("change", syncPolicyVisibility);
      bmModeField.addEventListener("change", () => {
        syncPolicyVisibility();
        syncStageCapabilityUI();
      });
      repoField.addEventListener("change", () => {
        syncStageCapabilityUI();
      });
      syncPolicyVisibility();

      // Optional Advanced Release Settings (release_policy + milestones + read-only approved runners)
      const advDetails = document.createElement("details");
      advDetails.className = "provision-stage-advanced";
      const advSummary = document.createElement("summary");
      advSummary.textContent = t("setup.stage.advSummary", "선택형 고급 설정 (게시·태그·관측·병합 후 검증·마일스톤)");
      advDetails.append(advSummary);

      const advBody = document.createElement("div");
      advBody.className = "provision-stage-adv-body";
      const rpInit = initial.release_policy && typeof initial.release_policy === "object" ? initial.release_policy : {};
      const advGrid = document.createElement("div");
      advGrid.className = "form-grid";
      const branchPrefixField = addText(
        advGrid,
        "",
        t("setup.stage.field.branchPrefix", "릴리즈 브랜치 접두사"),
        rpInit.release_branch_prefix || "",
        {placeholder: "release/"}
      );
      const obsField = addText(
        advGrid,
        "",
        t("setup.stage.field.obsSource", "관측 소스 (observation_source)"),
        rpInit.observation_source || "",
        {placeholder: "prometheus"}
      );
      const pmvField = addSelect(
        advGrid,
        "",
        t("setup.stage.field.postMergeVerifier", "병합 후 검증기 (post_merge_verifier)"),
        [
          {value: "", label: t("setup.stage.pmv.none", "미지정")},
          {value: "hub_lineage", label: t("setup.stage.pmv.hubLineage", "hub_lineage (산출물 계보 검증)")},
        ],
        rpInit.post_merge_verifier || "",
        {spanFull: true}
      );
      advBody.append(advGrid);

      // Optional Tag Policy subsection
      const tagInit = rpInit.tag && typeof rpInit.tag === "object" ? rpInit.tag : {};
      const tagGroup = document.createElement("div");
      tagGroup.className = "provision-stage-subbox";
      const tagHeading = document.createElement("strong");
      tagHeading.textContent = t("setup.stage.tagTitle", "태그 정책 (tag · 선택)");
      const tagGrid = document.createElement("div");
      tagGrid.className = "form-grid";
      const tagMsField = addText(tagGrid, "", t("setup.stage.field.tagMilestone", "태그 마일스톤 ID"), tagInit.milestone_id || "", {placeholder: "release-tag"});
      const tagWfField = addText(tagGrid, "", t("setup.stage.field.tagWorkflow", "태그 워크플로"), tagInit.workflow || "", {placeholder: "tag-release.yml"});
      const tagVerField = addText(tagGrid, "", t("setup.stage.field.tagVersionInput", "버전 입력 파라미터"), tagInit.version_input || "", {placeholder: "version"});
      const tagShaField = addText(tagGrid, "", t("setup.stage.field.tagShaInput", "SHA 입력 파라미터"), tagInit.sha_input || "", {placeholder: "sha"});
      const tagPrefixField = addText(tagGrid, "", t("setup.stage.field.tagPrefix", "태그 접두사 (선택)"), tagInit.prefix || "", {placeholder: "v"});
      tagGroup.append(tagHeading, tagGrid);
      advBody.append(tagGroup);

      // Optional Publication Policy subsection
      const pubInit = rpInit.publication && typeof rpInit.publication === "object" ? rpInit.publication : {};
      const pubGroup = document.createElement("div");
      pubGroup.className = "provision-stage-subbox";
      const pubHeading = document.createElement("strong");
      pubHeading.textContent = t("setup.stage.pubTitle", "게시 정책 (publication · 선택)");
      const pubGrid = document.createElement("div");
      pubGrid.className = "form-grid";
      const pubMethodField = addText(pubGrid, "", t("setup.stage.field.pubMethod", "게시 방식"), pubInit.method || "", {placeholder: "github_actions"});
      const pubTargetField = addText(pubGrid, "", t("setup.stage.field.pubTarget", "게시 대상 (owner/repo 등)"), pubInit.target || "", {placeholder: "my-org/my-pages"});
      const pubBranchField = addText(pubGrid, "", t("setup.stage.field.pubBranch", "게시 브랜치"), pubInit.branch || "", {placeholder: "gh-pages"});
      const pubWfField = addText(pubGrid, "", t("setup.stage.field.pubWorkflow", "게시 워크플로"), pubInit.workflow || "", {placeholder: "publish.yml"});
      const pubStepField = addText(pubGrid, "", t("setup.stage.field.pubStep", "게시 스텝 이름"), pubInit.publish_step || "", {placeholder: "deploy"});
      const pubCommitField = addText(pubGrid, "", t("setup.stage.field.pubCommitFormat", "게시 커밋 형식"), pubInit.commit_format || "", {});
      const pubHostField = addText(pubGrid, "", t("setup.stage.field.pubEvidenceHost", "증빙 호스트 (선택)"), pubInit.evidence_host || "", {});
      const pubSshField = addText(pubGrid, "", t("setup.stage.field.pubSshHost", "SSH 호스트 (선택)"), pubInit.ssh_host || "", {});
      pubGroup.append(pubHeading, pubGrid);
      advBody.append(pubGroup);

      // Optional Milestones list
      const msEntries = [];
      const msGroup = document.createElement("div");
      msGroup.className = "provision-stage-subbox";
      const msHead = document.createElement("div");
      msHead.className = "provision-dyn-row-head";
      const msHeading = document.createElement("strong");
      msHeading.textContent = "Milestones";
      const addMsBtn = document.createElement("md-outlined-button");
      addMsBtn.type = "button";
      addMsBtn.className = "provision-stage-add-ms-btn";
      addMsBtn.textContent = t("setup.stage.ms.addBtn", "+ 마일스톤 추가");
      msHead.append(msHeading, addMsBtn);
      const msList = document.createElement("div");
      msList.className = "provision-stage-ms-list";
      const msEmpty = document.createElement("p");
      msEmpty.className = "panel-sub";
      msEmpty.textContent = t("setup.stage.ms.empty", "등록된 마일스톤 없음 (선택)");
      msGroup.append(msHead, msEmpty, msList);
      advBody.append(msGroup);

      const syncPmvOptions = () => {
        const cur = String(pmvField.value || "").trim();
        const opts = [
          {value: "", label: t("setup.stage.pmv.none", "미지정")},
          {value: "hub_lineage", label: t("setup.stage.pmv.hubLineage", "hub_lineage (산출물 계보 검증)")},
        ];
        for (const m of msEntries) {
          const mid = String(m.idField.value || "").trim();
          if (mid) {
            opts.push({
              value: `ci:${mid}`,
              label: t("setup.stage.pmv.ci", "ci:{id} (마일스톤 CI 검증)", {id: mid}),
            });
          }
        }
        if (cur && !opts.some(o => o.value === cur)) {
          opts.push({value: cur, label: cur});
        }
        syncSelectOptions(pmvField, opts, cur);
      };

      const addMilestoneRow = (mInit = {}) => {
        const mRow = document.createElement("div");
        mRow.className = "provision-stage-ms-row";
        const mGrid = document.createElement("div");
        mGrid.className = "form-grid";
        const mIdField = addText(mGrid, "", t("setup.stage.ms.id", "마일스톤 ID"), mInit.milestone_id || "", {placeholder: "smoke-test", onInput: syncPmvOptions});
        const mTitleField = addText(mGrid, "", t("setup.stage.ms.title", "마일스톤 제목"), mInit.title || "", {placeholder: "Smoke Test"});
        const mModeField = addSelect(
          mGrid,
          "",
          t("setup.stage.ms.mode", "실행 모드"),
          [
            {value: "ci_auto", label: "ci_auto"},
            {value: "manual", label: "manual"},
            {value: "script", label: "script"},
            {value: "agent_auto", label: "agent_auto"},
          ],
          mInit.mode || "ci_auto",
          {}
        );
        const mTrigField = addSelect(
          mGrid,
          "",
          t("setup.stage.ms.trigger", "트리거"),
          [
            {value: "observe", label: "observe"},
            {value: "dispatch", label: "dispatch"},
          ],
          mInit.trigger || "observe",
          {}
        );
        const mWfField = addText(mGrid, "", t("setup.stage.ms.workflow", "CI 워크플로"), mInit.workflow || "", {placeholder: "ci.yml"});
        const mScriptField = addText(mGrid, "", t("setup.stage.ms.script", "스크립트 경로"), mInit.script || "", {placeholder: "scripts/verify.sh"});
        const syncMsMode = () => {
          const mv = String(mModeField.value || "ci_auto");
          mWfField.hidden = mv !== "ci_auto";
          mScriptField.hidden = mv !== "script";
        };
        mModeField.addEventListener("change", syncMsMode);
        syncMsMode();

        const mRm = document.createElement("md-text-button");
        mRm.type = "button";
        mRm.textContent = t("setup.row.remove", "삭제");
        mRow.append(mGrid, mRm);
        msList.append(mRow);
        const mEntry = {row: mRow, idField: mIdField, titleField: mTitleField, modeField: mModeField, trigField: mTrigField, wfField: mWfField, scriptField: mScriptField};
        msEntries.push(mEntry);
        msEmpty.hidden = true;
        mRm.onclick = () => {
          const p = msEntries.indexOf(mEntry);
          if (p >= 0) msEntries.splice(p, 1);
          mRow.remove();
          msEmpty.hidden = msEntries.length > 0;
          syncPmvOptions();
        };
        syncPmvOptions();
      };
      addMsBtn.onclick = () => addMilestoneRow({});
      if (Array.isArray(initial.milestones)) {
        for (const m of initial.milestones) addMilestoneRow(m);
      }

      // Read-only Approved Verification Runners display (never editable or submitted)
      const runnersBox = document.createElement("div");
      runnersBox.className = "provision-stage-runners";
      const runnersLabel = document.createElement("strong");
      runnersLabel.textContent = t("setup.diag.approvedRunnersLabel", "승인된 검증 러너 (조회 전용)");
      const runnersVal = document.createElement("span");
      runnersVal.className = "provision-stage-runners-val";
      runnersVal.textContent = t("setup.diag.approvedRunnersEmpty", "승인된 검증 러너 없음 (운영자 승인 설정 전용 · 조회 전용)");
      const runnersNote = document.createElement("small");
      runnersNote.textContent = t("setup.stage.runnersNote", "승인 검증 러너는 운영자 승인 설정으로만 관리되며 온보딩 입력으로 권한을 부여하지 않습니다.");
      runnersBox.append(runnersLabel, runnersVal, runnersNote);
      advBody.append(runnersBox);

      advDetails.append(advBody);
      row.append(rHead, grid, policyGrid, advDetails);
      stagesList.append(row);

      const collect = () => ({
        project_id: String(idField.value || "").trim(),
        name: String(nameField.value || "").trim(),
        target_repo_id: String(repoField.value || "").trim(),
        default_branch: String(branchField.value || "").trim() || "main",
        default_environment: String(envField.value || "").trim() || "staging",
        ci_connector: String(connField.value || "").trim(),
        upstream_targets: String(upstreamsField.value || "").split(",").map(s => s.trim()).filter(Boolean),
        description: String(descField.value || "").trim(),
        pr_usage: String(prField.value || "").trim(),
        back_merge_mode: String(bmModeField.value || "").trim(),
        back_merge_verification: verificationField.value,
        back_merge_workflow: String(bmWfField.value || "").trim(),
        back_merge_ci: String(bmCiField.value || "").trim(),
        back_merge_check: String(bmCheckField.value || "").trim(),
        release_policy: {
          release_branch_prefix: String(branchPrefixField.value || "").trim(),
          post_merge_verifier: String(pmvField.value || "").trim(),
          observation_source: String(obsField.value || "").trim(),
          tag: {
            milestone_id: String(tagMsField.value || "").trim(),
            workflow: String(tagWfField.value || "").trim(),
            version_input: String(tagVerField.value || "").trim(),
            sha_input: String(tagShaField.value || "").trim(),
            prefix: String(tagPrefixField.value || "").trim(),
          },
          publication: {
            method: String(pubMethodField.value || "").trim(),
            target: String(pubTargetField.value || "").trim(),
            branch: String(pubBranchField.value || "").trim(),
            workflow: String(pubWfField.value || "").trim(),
            publish_step: String(pubStepField.value || "").trim(),
            commit_format: String(pubCommitField.value || "").trim(),
            evidence_host: String(pubHostField.value || "").trim(),
            ssh_host: String(pubSshField.value || "").trim(),
          },
        },
        milestones: msEntries.map(m => ({
          milestone_id: String(m.idField.value || "").trim(),
          title: String(m.titleField.value || "").trim(),
          mode: String(m.modeField.value || "ci_auto").trim(),
          trigger: String(m.trigField.value || "observe").trim(),
          workflow: String(m.wfField.value || "").trim(),
          script: String(m.scriptField.value || "").trim(),
        })),
      });

      const entry = {
        row, titleEl: rTitle, upBtn, downBtn, removeBtn: rmBtn,
        idField, nameField, repoField, branchField, envField, connField, upstreamsField, descField,
        prField, bmModeField, verificationField, bmMethodField, bmWfField, bmCiField, bmCheckField,
        advDetails, runnersVal, syncPolicyVisibility, collect,
      };
      stageEntries.push(entry);

      upBtn.onclick = () => {
        const pos = stageEntries.indexOf(entry);
        if (pos <= 0) return;
        stageEntries.splice(pos, 1);
        stageEntries.splice(pos - 1, 0, entry);
        stagesList.insertBefore(entry.row, stageEntries[pos].row);
        reindexStageRows();
      };
      downBtn.onclick = () => {
        const pos = stageEntries.indexOf(entry);
        if (pos < 0 || pos >= stageEntries.length - 1) return;
        stageEntries.splice(pos, 1);
        stageEntries.splice(pos + 1, 0, entry);
        stagesList.insertBefore(stageEntries[pos].row, entry.row);
        reindexStageRows();
      };
      rmBtn.onclick = () => {
        if (stageEntries.length <= 1) return;
        const pos = stageEntries.indexOf(entry);
        if (pos >= 0) stageEntries.splice(pos, 1);
        row.remove();
        reindexStageRows();
      };

      reindexStageRows();
      if (initial.target_repo_id && repoField) repoField.value = initial.target_repo_id;
      if (animate) idField.focus?.();
      return entry;
    };
    addStageRow({}, false);

    const stageActions = document.createElement("div");
    stageActions.className = "provision-dyn-actions";
    const addStageBtn = document.createElement("md-outlined-button");
    addStageBtn.id = "provision-add-stage-btn";
    addStageBtn.type = "button";
    addStageBtn.textContent = t("setup.stage.addBtn", "+ 스테이지 추가");
    addStageBtn.onclick = () => addStageRow({}, true);
    stageActions.append(addStageBtn);
    stageContent.append(stageActions);

    const updateStageRunnersReadOnly = (stageResults = []) => {
      const byId = new Map();
      for (const sr of stageResults || []) {
        if (sr && sr.project_id) byId.set(String(sr.project_id).trim(), Array.isArray(sr.approved_runner_ids) ? sr.approved_runner_ids : []);
      }
      for (const entry of stageEntries) {
        const pid = String(entry.idField.value || "").trim();
        const ids = byId.get(pid);
        if (Array.isArray(ids) && ids.length > 0) {
          entry.runnersVal.textContent = ids.join(", ");
        } else {
          entry.runnersVal.textContent = t("setup.diag.approvedRunnersEmpty", "승인된 검증 러너 없음 (운영자 승인 설정 전용 · 조회 전용)");
        }
      }
    };

    const syncStageCapabilityUI = () => {
      const kind = capState ? (capState.stageKind === "generic" ? "generic" : "software") : "software";
      if (String(stageKindField.value || "") !== kind) {
        stageKindField.value = kind;
        stageKindField.setAttribute("value", kind);
      }
      stageKindHint.textContent = kind === "generic"
        ? t("setup.stage.kind.genericHint", "Git 저장소를 연결하지 않아도 범용 검증·승인 단계를 구성하고 저장할 수 있습니다.")
        : t("setup.stage.kind.softwareHint", "소프트웨어 배포는 기존 저장소를 선택하거나 새 저장소를 연결해야 저장할 수 있습니다.");

      if (capApi) {
        const stageRows = typeof collectStageRows === "function" ? collectStageRows() : [];
        const newRepos = typeof collectRepoRows === "function" ? collectRepoRows() : [];
        const repoReq = capApi.evaluateStageRepositoryRequirement({
          stagesSelected: Boolean(toggles && toggles.enableStages),
          stageKind: kind,
          repoSelected: Boolean(toggles && toggles.enableRepo),
          newRepos,
          existingRepoIds: capState ? capState.existingRepoIds : [],
          selectedRepoId: stageRows.map(s => s.target_repo_id).find(Boolean) || "",
        });
        stageRepoBlocker.hidden = !repoReq.blocked;
        stageRepoBlocker.dataset.reason = repoReq.reasonCode || "";

        const env = capState ? (capState.preview || capState.envelope) : null;
        const serverStagesFeat = env?.featureById instanceof Map ? env.featureById.get("stages") : (env?.featureById?.stages || null);
        const summary = capApi.summarizeStageConditions(stageRows[0] || {}, serverStagesFeat);
        for (const condId of ["pr_usage", "pr_automation", "backmerge", "ci"]) {
          const item = summary[condId];
          const ref = condCards[condId];
          if (!item || !ref) continue;
          ref.card.dataset.active = item.active ? "true" : "false";
          ref.card.classList.toggle("is-active", Boolean(item.active));
          const reqLabels = (item.serverConditions || [])
            .flatMap(sc => Array.isArray(sc?.requires) ? sc.requires.map(r => r?.capability) : [])
            .filter(Boolean);
          ref.meta.textContent = reqLabels.length > 0
            ? `${t("setup.stage.cond.requiresLabel", "필요 기능")}: ${[...new Set(reqLabels)].join(", ")}`
            : "";
          ref.meta.hidden = reqLabels.length === 0;
        }
      } else {
        stageRepoBlocker.hidden = true;
      }
    };

    stageKindField.addEventListener("change", () => {
      const nextKind = String(stageKindField.value || "software").trim().toLowerCase() === "generic" ? "generic" : "software";
      if (capState) capState.stageKind = nextKind;
      if (typeof clearStepErrors === "function") clearStepErrors("stages");
      syncStageCapabilityUI();
      if (typeof refreshCapabilityPreview === "function") refreshCapabilityPreview();
    });
    syncStageCapabilityUI();

    return { reindexSeatRows, addSeatRow, reindexStageRows, addStageRow, updateStageRunnersReadOnly, syncStageCapabilityUI };
  }
