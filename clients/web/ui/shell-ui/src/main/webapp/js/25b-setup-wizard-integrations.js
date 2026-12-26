  function buildProvisionIntegrationSteps(ctx) {
    const {
      isInitial, stepById, stepIndexOf, makeStepCard, addText, addSelect, fields, seatEntries, provState, harnessSelectOptions, syncSeatRepoOptions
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
      ],
      "github",
      {
        required: true,
        spanFull: true,
        supportingText: t("setup.hint.connProvider", "이슈·PR·CI를 연동할 외부 플랫폼 선택"),
      }
    );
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
        placeholder: "sayaya1090/nerv",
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
        connRepoField.setAttribute("placeholder", "sayaya1090/nerv");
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

    // --- Fork Step: stages ---
    const stageContent = makeStepCard(stepById.stages, stepIndexOf("stages"));
    const stageGrid = document.createElement("div");
    stageGrid.className = "form-grid";
    stageContent.append(stageGrid);
    addText(
      stageGrid,
      "prov-stage-staging",
      t("setup.field.stageStaging", "스테이징 스테이지 ID"),
      "",
      {
        placeholder: "my-app-staging",
        supportingText: t("setup.hint.stageStaging", "CI 통과 시 자동 승격되는 사전 검증 스테이지"),
      }
    );
    addText(
      stageGrid,
      "prov-stage-prod",
      t("setup.field.stageProd", "운영 스테이지 ID"),
      "",
      {
        placeholder: "my-app-prod",
        supportingText: t("setup.hint.stageProd", "/inbox 승인 후 배포되는 운영 스테이지"),
      }
    );

    return { reindexSeatRows, addSeatRow };
  }
