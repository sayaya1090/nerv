  // Only use the server's scoped projection. Never index artifact previews,
  // session history or hidden relation labels from the Markdown.
  function hubKnowledgeMatches(rows, mode, query, component, focus) {
    const normal = value => String(value || "").normalize("NFKC").trim().toLowerCase();
    const tokens = text => normal(text).split(/[\s,.;:!?()[\]{}]+/).filter(Boolean);
    const words = mode === "issue" ? tokens(query) : normal(query).split(/\s+/).filter(Boolean);
    const groups = {
      release: ["release", "case", "qa", "retro"], incident: ["incident"],
      handoff: ["handoff"], decision: ["decision"], onboarding: ["onboarding"], issue: ["issue"]
    };
    return rows.filter(row => {
      if (focus) return row.uri === focus;
      if (mode && !groups[mode]?.includes(row.type)) return false;
      const fields = row.fields || {};
      if (mode === "issue") {
        if (row.status !== "current") return false;
        if (!words.length || !normal(component) || !row.issues?.length) return false;
        if (normal(component) !== normal(fields.component)) return false;
        const symptom = tokens(fields.symptom);
        return words.every(word => symptom.includes(word));
      }
      const text = normal([row.uri, row.title, row.type, row.status, row.release_id, row.candidate_sha,
        ...(row.cases || []), ...Object.values(fields)].join(" "));
      return words.every(word => text.includes(word));
    });
  }

  function mountHubKnowledge(parent, initialFocus) {
    const ws = workspaceID, z = zone;
    const endpoint = "/api/" + z + "/hub?";
    const label = key => t("hub.okf." + key, key.replaceAll("_", " "));
    function add(container, tag, text, cls) {
      const element = document.createElement(tag);
      if (text) element.textContent = text;
      if (cls) element.className = cls;
      container.appendChild(element);
      return element;
    }
    function button(container, text, click) {
      const el = add(container, "button", text);
      el.type = "button";
      el.addEventListener("click", click);
      return el;
    }
    function source(container, text, path) {
      const link = add(container, "a", text);
      link.href = buildAppURL(path);
      link.addEventListener("click", event => {
        if (event.ctrlKey || event.metaKey || event.altKey || event.shiftKey) return;
        event.preventDefault();
        go(path);
      });
    }
    const panel = add(parent, "details", "", "hub-knowledge");
    add(panel, "summary", label("title"));
    const form = add(panel, "form", "", "hub-knowledge-controls");
    form.dataset.dirtyIgnore = "true";
    const mode = add(add(form, "label", label("purpose")), "select");
    for (const value of ["", "release", "incident", "handoff", "decision", "onboarding", "issue"]) {
      add(mode, "option", label("mode." + (value || "all"))).value = value;
    }
    const componentLabel = add(form, "label", label("field.component"));
    const component = add(componentLabel, "input");
    const queryLabel = add(form, "label", "", "hub-knowledge-query");
    const queryTitle = add(queryLabel, "span");
    const query = add(queryLabel, "input");
    query.type = "search";
    query.autocomplete = component.autocomplete = "off";
    add(form, "button", label("search")).type = "submit";
    const hint = add(panel, "p", "", "panel-sub");
    const status = add(panel, "p", "", "panel-sub");
    status.setAttribute("role", "status");
    const results = add(panel, "div", "", "hub-knowledge-results");
    let controller;
    function clear() {
      controller?.abort();
      results.replaceChildren();
      status.textContent = "";
    }
    onPageCleanup(clear);
    const valid = signal => panel.isConnected && panel.open && !signal.aborted &&
      ws === workspaceID && z === zone;
    function configure() {
      const duplicate = mode.value === "issue";
      componentLabel.hidden = !duplicate;
      component.required = query.required = duplicate;
      queryTitle.textContent = label(duplicate ? "field.symptom" : "query");
      hint.textContent = label(duplicate ? "recommendation" : "disclaimer");
    }
    function docURL(uri) {
      const match = /^(.+)@v(\d+)$/.exec(uri);
      return match ? "/hub/" + encodeURIComponent(match[1]) + "?v=" + match[2] : "/hub/" + encodeURIComponent(uri);
    }
    async function download(uri, signal) {
      if (!valid(signal)) return;
      try {
        const file = await request(endpoint + "okf_export=" + encodeURIComponent(uri), {skipEtag: true, signal});
        if (!valid(signal)) return;
        if (!file?.content || typeof file.content !== "string") throw new Error();
        const a = document.createElement("a");
        a.download = String(file.filename || "knowledge.md").replace(/[^\w.-]/g, "_");
        a.href = URL.createObjectURL(new Blob([file.content], {type:"text/markdown;charset=utf-8"}));
        a.click();
        setTimeout(() => URL.revokeObjectURL(a.href), 1000);
      } catch {
        if (valid(signal)) {
          clear();
          status.textContent = label("unavailable");
        }
      }
    }
    function renderRow(row, signal, index) {
      const article = add(results, "details", "", "hub-knowledge-row");
      const summary = add(article, "summary");
      add(summary, "span", label("type." + row.type), "hub-knowledge-type");
      add(summary, "strong", row.title || row.uri);
      add(summary, "span", label("status." + row.status), "hub-knowledge-state").dataset.state = row.status;
      const content = add(article, "div", "", "hub-knowledge-body");
      const fields = add(content, "dl");
      function field(key, value) {
        if (!value) return;
        add(fields, "dt", label("field." + key));
        add(fields, "dd", key === "decision_state" ? label("decision." + value) : value);
      }
      field("candidate_sha", row.candidate_sha);
      for (const [key, value] of Object.entries(row.fields || {})) field(key, value);
      if (row.release_id) {
        add(fields, "dt", label("type.release"));
        source(add(fields, "dd"), row.release_id, "/releases/" + encodeURIComponent(row.release_id));
      }
      for (const id of row.cases || []) {
        add(fields, "dt", label("type.case"));
        source(add(fields, "dd"), id, "/work/cases/" + encodeURIComponent(id));
      }
      for (const issue of row.issues || []) {
        add(fields, "dt", label("type.issue"));
        source(add(fields, "dd"), issue.id + " · " + issue.title, "/work/cases?issue=" + encodeURIComponent(issue.id));
        if (issue.pr && /^https:\/\/github\.com\/[\w-]+\/[\w.-]+\/pull\/[1-9]\d*$/.test(issue.pr_url || "")) {
          add(fields, "dt", label("field.pr"));
          const pr = add(add(fields, "dd"), "a", issue.pr);
          pr.href = issue.pr_url;
          pr.target = "_blank";
          pr.rel = "noopener noreferrer";
        } else field("pr", issue.pr);
      }
      for (const link of row.links || []) {
        add(fields, "dt", label((["derived_from", "used_by", "supersedes", "superseded_by", "version", "source"].includes(link.relation) ? "relation." : "type.") + link.relation));
        const destination = add(fields, "dd");
        const caption = [link.title, link.uri].filter(Boolean).join(" · ");
        if (index.has(link.uri)) button(destination, caption, () => search(link.uri));
        else source(destination, caption, docURL(link.uri));
      }
      const actions = add(content, "div", "", "hub-knowledge-actions");
      source(actions, row.uri, docURL(row.uri));
      button(actions, label("download"), () => download(row.uri, signal));
      return article;
    }
    async function search(focus = "") {
      clear();
      if (!panel.open) return;
      if (!focus && mode.value === "issue" && (!component.value.trim() || !query.value.trim())) return;
      controller = new AbortController();
      const {signal} = controller;
      status.textContent = label("loading");
      try {
        const data = await request(endpoint + "knowledge=1", {skipEtag: true, signal});
        if (!valid(signal)) return;
        const rows = data.knowledge || [];
        const index = new Set(rows.map(row => row.uri));
        const matches = hubKnowledgeMatches(rows, mode.value, query.value, component.value, focus);
        status.textContent = matches.length ? t("hub.okf.count", "{count}", {count:matches.length}) : label("empty");
        if (focus) button(results, label("back"), () => search());
        for (const row of matches) {
          const article = renderRow(row, signal, index);
          if (matches.length === 1) article.open = true;
        }
        if (focus) {
          const title = results.querySelector("summary");
          title?.focus();
          title?.scrollIntoView({block:"nearest"});
        }
      } catch {
        if (valid(signal)) {
          clear();
          status.textContent = label("unavailable");
        }
      }
    }
    configure();
    mode.addEventListener("change", () => {
      query.value = component.value = "";
      configure();
      search();
    });
    form.addEventListener("submit", event => {event.preventDefault(); search();});
    for (const input of [component, query]) input.addEventListener("input", clear);
    panel.addEventListener("toggle", event => {
      if (event.target !== panel) return;
      if (panel.open) search(initialFocus);
      else clear();
      initialFocus = "";
    });
    if (initialFocus.startsWith("okf/") && /@v\d+$/.test(initialFocus)) panel.open = true;
    else initialFocus = "";
  }
