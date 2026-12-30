const messages = {
  ko: {
    title: "문서 승인", id: "문서 ID", ref: "문서 참조", evidence: "검토 근거",
    create: "문서 등록", review: "검토 완료", approve: "승인", promote: "승격",
    states: {review: "검토 중", awaiting_approval: "승인 대기", approved: "승인됨", promoted: "승격 완료"},
    retry: "새로고침", conflict: "문서가 변경되었습니다. 새로고침해 주세요.",
    error: "문서를 처리하지 못했습니다. 접근 권한과 입력값을 확인해 주세요."
  },
  en: {
    title: "Document approval", id: "Document ID", ref: "Document reference", evidence: "Review evidence",
    create: "Register document", review: "Complete review", approve: "Approve", promote: "Promote",
    states: {review: "In review", awaiting_approval: "Awaiting approval", approved: "Approved", promoted: "Promoted"},
    retry: "Refresh", conflict: "Document changed. Refresh before continuing.",
    error: "Unable to process document. Check permissions and input."
  }
};
const next = {review: "review", awaiting_approval: "approve", approved: "promote"};
function element(tag, text) {
  const el = document.createElement(tag);
  if (text !== undefined) el.textContent = text;
  return el;
}

export function activate(registry, feature, host) {
  if (feature.id !== "document-approval" || feature.version !== "1.0.0" ||
      feature.package.command_path !== "/api/generic-stages") throw new Error("Incompatible package");
  const id = feature.ui_extension_ids[0];
  const path = feature.package.route;
  let panel;
  let active = true;
  async function render(view, ctx) {
    if (!active || ctx.zone !== "secure" || ctx.workspaceID !== host.workspaceID) return;
    const t = messages[ctx.lang] || messages.en;
    const root = panel = element("section");
    root.className = "card";
    root.style.overflowWrap = "anywhere";
    view.replaceChildren(root);
    const status = element("p");
    status.setAttribute("role", "status");
    const list = element("div");
    const retry = element("button", t.retry);
    retry.onclick = () => update();
    root.append(element("h2", t.title), form("create"), retry, status, list);
    let busy = false;
    async function update(command) {
      if (busy || !active || panel !== root || !root.isConnected) return;
      busy = true;
      status.textContent = "";
      try {
        if (command) await host.request(feature.package.command_path, {
          method: "POST", headers: {"Content-Type":"application/json"},
          body: JSON.stringify({contract_version: 1, stage_kind: "generic", ...command})
        });
        const data = await host.request(feature.package.api_path);
        if (!active || panel !== root || data.workspace_id !== ctx.workspaceID) return;
        list.replaceChildren();
        for (const row of data.stages) {
          const card = element("article");
          card.className = "card";
          card.append(element("h3", row.id), element("p", row.document_ref), element("strong", t.states[row.state]));
          if (row.evidence) card.append(element("p", t.evidence + " · " + row.evidence));
          if (next[row.state]) card.append(form(next[row.state], row));
          list.append(card);
        }
        if (command?.action === "create") root.querySelector("form").reset();
      } catch (err) {
        if ([401,403,404].includes(err.status)) list.replaceChildren();
        status.textContent = err.status === 409 ? t.conflict : t.error;
      } finally { busy = false; }
    }
    function form(action, row) {
      const f = element("form");
      f.style.cssText = "display:flex;flex-wrap:wrap;gap:12px;align-items:end;margin:16px 0";
      function field(name, label, limit) {
        const container = element("label", label);
        const input = element("input");
        input.name = name;
        input.required = true;
        input.maxLength = limit;
        input.style.cssText = "display:block;max-width:100%;box-sizing:border-box;padding:8px";
        container.append(input);
        f.append(container);
      }
      if (!row) { field("id", t.id, 96); field("document_ref", t.ref, 256); }
      if (action === "review") field("evidence", t.evidence, 512);
      const submit = element("button", t[action]);
      submit.type = "submit";
      f.append(submit);
      f.onsubmit = e => {
        e.preventDefault();
        const command = {action, ...Object.fromEntries(new FormData(f))};
        if (row) Object.assign(command, {id: row.id, expected_revision: row.revision});
        update(command);
      };
      return f;
    }
    await update();
  }
  registry.registerPlugin({
    id, extension_points: feature.extension_points, route: {path, render},
    menu: {id, path, title: (messages[host.lang] || messages.en).title, injectIfMissing: true}
  });
  return () => {
    active = false;
    panel?.remove();
    registry.unregisterPlugin(id);
  };
}
