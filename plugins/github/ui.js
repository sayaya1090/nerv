const messages = {
  ko: {
    title: "GitHub 연동 현황",
    subtitle: "SourceControl@1 읽기 전용 구성·바인딩 상태",
    loading: "GitHub 연동 상태를 확인하고 있습니다.",
    failure: "GitHub 연동 정보를 불러올 수 없습니다. 플러그인 설치 상태와 권한을 확인하세요.",
    empty: "이 워크스페이스에 연결된 GitHub 저장소가 없습니다.",
    hostBoundary: "토큰·비밀값 관리, 쓰기 승인 및 감사 로그는 NERV 호스트 설정에서만 처리됩니다.",
    provider: "공급자",
    service: "서비스 계약",
    bindingStatus: "바인딩 상태",
    repositories: "호스트에 설정된 저장소",
    unbound: "저장소가 설정되어 있지만 SourceControl@1 서비스가 연결되지 않아 조회와 쓰기를 사용할 수 없습니다.",
    operations: "허용 작업",
    repoList: "저장소별 비민감 구성 및 상태",
    defaultBranch: "기본 브랜치",
    autoPr: "자동 PR",
    branchProtection: "브랜치 보호",
    backMerge: "역병합",
    openPrs: "열린 PR",
    openIssues: "열린 이슈",
    ciStatus: "CI 상태",
    enabled: "사용",
    disabled: "미사용",
    unknown: "미확인",
    diagnostics: "바인딩 상세 · 대안 및 영향",
    reason: "사유",
    impact: "영향",
    alternatives: "사용 가능한 대안",
    hostApproval: "호스트 승인 필요",
    readOnly: "읽기",
    stateBound: "연결됨",
    stateMissing: "구현체 없음",
    stateAmbiguous: "복수 후보 선택 필요",
    stateCycle: "순환 의존 감지",
    stateUnsupported: "미지원 버전",
    stateDenied: "권한 거부됨"
  },
  en: {
    title: "GitHub Integration",
    subtitle: "SourceControl@1 read-only configuration & binding status",
    loading: "Loading GitHub integration status…",
    failure: "GitHub integration status unavailable. Check plugin installation and permissions.",
    empty: "No GitHub repositories are bound to this workspace.",
    hostBoundary: "Secrets, token management, write approvals, and audit logs are handled exclusively by the NERV host.",
    provider: "Provider",
    service: "Service contract",
    bindingStatus: "Binding status",
    repositories: "Host-configured repositories",
    unbound: "Repositories are configured, but reads and writes require a SourceControl@1 service binding.",
    operations: "Operations",
    repoList: "Per-repository non-secret configuration & status",
    defaultBranch: "Default branch",
    autoPr: "Auto PR",
    branchProtection: "Branch protection",
    backMerge: "Back-merge",
    openPrs: "Open PRs",
    openIssues: "Open issues",
    ciStatus: "CI status",
    enabled: "Enabled",
    disabled: "Disabled",
    unknown: "Unknown",
    diagnostics: "Binding details, alternatives & impact",
    reason: "Reason",
    impact: "Impact",
    alternatives: "Available alternatives",
    hostApproval: "Host approval required",
    readOnly: "Read",
    stateBound: "Bound",
    stateMissing: "Missing provider",
    stateAmbiguous: "Ambiguous binding",
    stateCycle: "Dependency cycle",
    stateUnsupported: "Unsupported version",
    stateDenied: "Access denied"
  }
};

const BINDING_STATE_KEYS = {
  bound: "stateBound",
  missing: "stateMissing",
  ambiguous: "stateAmbiguous",
  cycle: "stateCycle",
  unsupported: "stateUnsupported",
  denied: "stateDenied"
};

function safeGitHubUrl(raw) {
  if (typeof raw !== "string") return "";
  const trimmed = raw.trim();
  if (!/^https:\/\/github\.com\/[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+(?:\/.*)?$/.test(trimmed)) return "";
  return trimmed;
}

async function mount(root, {read, t, onCleanup}) {
  let live = true;
  onCleanup(() => { live = false; root.replaceChildren(); });

  function add(parent, tag, text = "", className = "") {
    const el = root.ownerDocument.createElement(tag);
    if (className) el.className = className;
    if (text) el.textContent = text;
    parent.append(el);
    return el;
  }

  add(root, "style", `
    :host, section { color-scheme: light dark; }
    section {
      margin: auto; max-width: 58rem; padding: clamp(.6rem, 3vw, 1.75rem);
      overflow-wrap: anywhere; font-variant-numeric: tabular-nums;
      font-family: system-ui, -apple-system, sans-serif;
    }
    header { margin-bottom: 1rem; }
    h1 { font-size: 1.35rem; margin: 0 0 .25rem; }
    h2 { font-size: 1rem; margin: 0 0 .6rem; }
    .sub { margin: 0; font-size: .9rem; opacity: .82; }
    .boundary {
      margin: .85rem 0; padding: .65rem .85rem; border-radius: .65rem;
      border: 1px solid color-mix(in srgb, CanvasText 22%, transparent);
      background: color-mix(in srgb, CanvasText 5%, transparent);
      font-size: .85rem;
    }
    .status-msg { margin: .75rem 0; font-size: .95rem; }
    .summary { display: flex; flex-wrap: wrap; gap: .6rem; margin-bottom: 1rem; }
    .card, article, details {
      border: 1px solid color-mix(in srgb, CanvasText 20%, transparent);
      border-radius: .75rem; padding: .8rem .95rem;
    }
    .summary .card { flex: 1 1 8.5rem; font-size: .82rem; min-width: 0; }
    .summary strong { display: block; font-size: 1.05rem; margin-top: .25rem; }
    .badge {
      display: inline-block; padding: .15rem .5rem; border-radius: 999px;
      font-size: .78rem; font-weight: 600;
      border: 1px solid color-mix(in srgb, CanvasText 25%, transparent);
    }
    .badge[data-tone="ok"] { color: light-dark(#0a6c4d, #70dfbf); border-color: currentColor; }
    .badge[data-tone="warn"] { color: light-dark(#9a5b00, #f6c46a); border-color: currentColor; }
    .badge[data-tone="err"] { color: light-dark(#b42318, #ff8f85); border-color: currentColor; }
    .ops { display: flex; flex-wrap: wrap; gap: .45rem; margin: .4rem 0 1rem; }
    .op-chip {
      display: inline-flex; align-items: center; gap: .35rem;
      padding: .25rem .6rem; border-radius: .5rem; font-size: .8rem;
      border: 1px solid color-mix(in srgb, CanvasText 20%, transparent);
    }
    article { margin: .7rem 0; }
    .repo-head {
      display: flex; flex-wrap: wrap; align-items: center;
      justify-content: space-between; gap: .5rem; margin-bottom: .6rem;
    }
    .repo-link { color: light-dark(#12618f, #76cbfa); font-weight: 600; text-decoration: none; }
    .repo-link:hover { text-decoration: underline; }
    .kv-grid {
      display: grid; grid-template-columns: repeat(auto-fit, minmax(9.5rem, 1fr));
      gap: .45rem .8rem; font-size: .86rem;
    }
    .kv { display: flex; flex-direction: column; gap: .1rem; min-width: 0; }
    .kv span { font-size: .76rem; opacity: .78; }
    details { margin-top: .85rem; }
    summary { cursor: pointer; font-weight: 600; padding-block: .25rem; }
    ul { margin: .5rem 0 0; padding-left: 1.2rem; font-size: .88rem; }
    li { margin-block: .25rem; }
  `);

  const header = add(root, "header");
  add(header, "h1", t("title"));
  add(header, "p", t("subtitle"), "sub");

  const boundary = add(root, "p", t("hostBoundary"), "boundary");
  boundary.setAttribute("role", "note");

  const statusEl = add(root, "p", t("loading"), "status-msg");
  statusEl.setAttribute("role", "status");

  try {
    const data = await read();
    if (!live) return;
    if (!data || typeof data !== "object" ||
        data.contract_version !== "source_control_v1" ||
        data.service !== "SourceControl@1" ||
        data.provider !== "github") {
      throw Error("invalid_contract");
    }

    const bindingState = typeof data.binding_state === "string" && BINDING_STATE_KEYS[data.binding_state]
      ? data.binding_state
      : "missing";
    const repos = Array.isArray(data.repositories) ? data.repositories : [];
    const ops = Array.isArray(data.operations) ? data.operations : [];
    const alternatives = Array.isArray(data.alternatives) ? data.alternatives : [];

    statusEl.textContent = "";
    statusEl.hidden = true;

    const summary = add(root, "div", "", "summary");
    const addSummaryCard = (label, value, tone = "") => {
      const card = add(summary, "div", label, "card");
      if (tone) {
        const b = add(card, "span", value, "badge");
        b.dataset.tone = tone;
      } else {
        add(card, "strong", value);
      }
    };
    const stateTone = bindingState === "bound" ? "ok"
      : (bindingState === "denied" || bindingState === "cycle") ? "err" : "warn";
    addSummaryCard(t("provider"), "GitHub");
    addSummaryCard(t("service"), data.service);
    addSummaryCard(t("bindingStatus"), t(BINDING_STATE_KEYS[bindingState]), stateTone);
    addSummaryCard(t("repositories"), String(repos.length));

    if (ops.length) {
      add(root, "h2", t("operations"));
      const opWrap = add(root, "div", "", "ops");
      for (const op of ops) {
        const name = typeof op === "string" ? op : String(op?.name || "");
        if (!name) continue;
        const requiresApproval = typeof op === "object" && Boolean(op.requires_host_approval);
        const chip = add(opWrap, "span", "", "op-chip");
        add(chip, "code", name);
        add(chip, "span", requiresApproval ? t("hostApproval") : t("readOnly"), "badge");
      }
    }

    if (bindingState !== "bound" || data.reason || data.impact || alternatives.length) {
      const diag = add(root, "details");
      if (bindingState !== "bound") diag.open = true;
      add(diag, "summary", t("diagnostics"));
      if (bindingState === "missing" && repos.length && !data.reason) add(diag, "p", t("unbound"));
      if (data.reason) add(diag, "p", t("reason") + ": " + String(data.reason));
      if (data.impact) add(diag, "p", t("impact") + ": " + String(data.impact));
      if (alternatives.length) {
        add(diag, "p", t("alternatives"));
        const ul = add(diag, "ul");
        for (const alt of alternatives) {
          add(ul, "li", String(alt?.id || alt || ""));
        }
      }
    }

    if (!repos.length) {
      const emptyEl = add(root, "p", t("empty"), "status-msg");
      emptyEl.setAttribute("role", "status");
      return;
    }

    add(root, "h2", t("repoList"));
    for (const repo of repos) {
      const card = add(root, "article");
      const head = add(card, "div", "", "repo-head");
      const fullName = String(repo?.full_name || repo?.id || "");
      const safeUrl = safeGitHubUrl(repo?.url);
      if (safeUrl) {
        const a = add(head, "a", fullName, "repo-link");
        a.href = safeUrl;
        a.target = "_blank";
        a.rel = "noopener noreferrer";
      } else {
        add(head, "strong", fullName);
      }
      if (repo?.ci_status) {
        const ciTone = repo.ci_status === "passing" ? "ok"
          : repo.ci_status === "failing" ? "err" : "warn";
        const b = add(head, "span", t("ciStatus") + ": " + String(repo.ci_status), "badge");
        b.dataset.tone = ciTone;
      }
      const grid = add(card, "div", "", "kv-grid");
      const addKv = (label, val) => {
        const item = add(grid, "div", "", "kv");
        add(item, "span", label);
        add(item, "b", val);
      };
      addKv(t("defaultBranch"), String(repo?.default_branch || t("unknown")));
      addKv(t("autoPr"), repo?.auto_pr === true ? t("enabled") : repo?.auto_pr === false ? t("disabled") : t("unknown"));
      addKv(t("branchProtection"), repo?.branch_protection === true ? t("enabled") : repo?.branch_protection === false ? t("disabled") : t("unknown"));
      addKv(t("backMerge"), repo?.back_merge_mode === "disabled" ? t("disabled") : String(repo?.back_merge_mode || t("unknown")));
      if (Number.isInteger(repo?.open_prs)) addKv(t("openPrs"), String(repo.open_prs));
      if (Number.isInteger(repo?.open_issues)) addKv(t("openIssues"), String(repo.open_issues));
    }
  } catch {
    if (live) {
      statusEl.hidden = false;
      statusEl.setAttribute("role", "alert");
      statusEl.textContent = t("failure");
    }
  }
}
