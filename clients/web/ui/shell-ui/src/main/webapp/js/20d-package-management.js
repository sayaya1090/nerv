  window.NervPackageManagement = (() => {
    let refresh = () => {};
    const label = key => t("packageAdmin." + key, key);
    function el(tag, text) {
      const item = document.createElement(tag);
      item.textContent = text;
      return item;
    }
    function button(key, fn) {
      const b = el("md-outlined-button", label(key));
      b.onclick = fn;
      return b;
    }
    function mount(root, ws) {
      const url = "/api/package-management?zone=secure" + (ws ? "&workspace_id=" + encodeURIComponent(ws) : "");
      let seq = 0;
      const live = () => zone === "secure" && (workspaceID || "") === ws;
      async function load(change, notice) {
        if (!live()) return;
        const current = ++seq;
        try {
          const data = await request(url, change ? {
            method:"POST", headers:{"Content-Type":"application/json"}, body:JSON.stringify(change)
          } : {skipEtag:true});
          if (current !== seq || !live()) return;
          root.replaceChildren();
          if (data?.contract_version !== 1 || data.workspace_id !== ws || data.zone !== zone ||
              !data.revision || !data.packages?.length) return;
          if (notice) root.append(el("p", label(notice)));
          root.append(el("h3", label("title") + " · " + (ws || label("node"))));
          if (change?.preview) {
            if (data.revision !== change.expected_revision) return load(null, "conflict");
            root.append(el("h4", label(change.action) + " · " + change.id), el("p", label("impact")));
            for (const item of data.impact) {
              root.append(el("p", (item.workspace_name ? item.workspace_name + " (" + item.workspace_id + ")" : item.workspace_id || label("node")) + " · " + item.features.join(", ")));
            }
            if (!data.impact.length) root.append(el("p", label("none")));
            if (data.blocked || data.valid !== true) root.append(el("p", label(data.reason_code === "migration_required" ? "migration_required" : "blocked")));
            else root.append(button("confirm", () => load({...change,preview:false,confirmation:data.confirmation})));
            root.append(button("cancel", () => load()));
            return;
          }
          for (const row of data.packages) {
            const card = el("article","");
            card.className = "settings-cap-card";
            card.dataset.packageId = row.id;
            const version = row.installed_version && row.installed_version !== row.version
              ? row.installed_version + " → " + row.version : row.version;
            card.append(el("h4", row.id + " · " + version));
            const scopes = ["installation","execution","settings","data"].map(k => label(k) + " · " + label(row.scopes[k]));
            card.append(el("p", scopes.join(" / ")), el("p", label("manager") + " · " + label(row.manager)));
            card.append(el("strong", label(row.installed ? "installed" : "not_installed") + " · " + label(row.active ? "active" : row.reason)));
            const actions = el("div","");
            actions.className = "form-actions";
            for (const action of row.actions) {
              actions.append(button(action, () => load({id:row.id,action,expected_revision:data.revision,
                preview:["update","remove","disable"].includes(action)})));
            }
            card.append(actions);
            root.append(card);
          }
          if (change && typeof workspacePackages !== "undefined") await workspacePackages.reload();
        } catch (err) {
          if (!live() || seq !== current) return;
          root.replaceChildren();
          if (err.status === 404) return;
          if (change && err.status === 409) return load(null, "conflict");
          const denied = err.status === 401 || err.status === 403;
          root.append(el("p",label(denied ? "denied" : "failed")),button("reload", () => load()));
          if (denied && typeof workspacePackages !== "undefined") await workspacePackages.reload();
        }
      }
      refresh = () => { if (root.isConnected && live()) load(); };
      return load();
    }
    return {mount, refresh: () => refresh()};
  })();
