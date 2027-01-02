  // ============================================================================
  // CASE-NERV-1552: Host Data Renderer (table / chart / form) & Design System Tokens
  // Renders strictly typed, versioned JSON data (schema: "nerv.host-ui.v1", version: 1)
  // without executing any guest scripts or injecting raw HTML.
  // ============================================================================
  const NervHostPluginRenderer = (() => {
    const SCHEMA = "nerv.host-ui.v1";
    const SCHEMA_VERSION = 1;
    const ALLOWED_BLOCKS = new Set(["table", "chart", "form"]);
    const ALLOWED_FIELD_TYPES = new Set(["text", "number", "select", "checkbox", "textarea"]);
    const ALLOWED_TONES = new Set(["done", "active", "warn", "error", "neutral"]);
    const DESIGN_TOKEN_VARS = [
      "--bg", "--bg-elevated", "--surface", "--surface-2",
      "--text", "--muted", "--accent", "--border",
      "--ok", "--warn", "--danger", "--radius", "--font"
    ];

    function tr(key, fallback, params) {
      let out = typeof t === "function" ? t(key, fallback, params) : fallback;
      if (params && typeof out === "string") {
        for (const [k, v] of Object.entries(params)) {
          out = out.replace(new RegExp("\\{" + k + "\\}", "g"), String(v ?? ""));
        }
      }
      return out;
    }

    function currentTheme() {
      if (typeof document === "undefined" || !document.documentElement) return "dark";
      return document.documentElement.getAttribute("color-theme") === "light" ? "light" : "dark";
    }

    function collectDesignTokens() {
      const tokens = {};
      if (typeof document === "undefined" || typeof getComputedStyle !== "function" || !document.documentElement) {
        return tokens;
      }
      const cs = getComputedStyle(document.documentElement);
      for (const name of DESIGN_TOKEN_VARS) {
        const val = String(cs.getPropertyValue(name) || "").trim();
        if (val && !/[;{}<>]/.test(val)) tokens[name] = val;
      }
      return tokens;
    }

    function validatePayload(payload) {
      if (!payload || typeof payload !== "object" || Array.isArray(payload)) {
        return { ok: false, code: "invalid_host_ui_payload" };
      }
      if (payload.schema !== SCHEMA || payload.version !== SCHEMA_VERSION) {
        return { ok: false, code: "unsupported_host_ui_schema" };
      }
      if (!Array.isArray(payload.blocks)) {
        return { ok: false, code: "missing_host_ui_blocks" };
      }
      for (const blk of payload.blocks) {
        if (!blk || typeof blk !== "object" || !ALLOWED_BLOCKS.has(blk.type)) {
          return { ok: false, code: "unsupported_host_ui_block" };
        }
      }
      return { ok: true };
    }

    function validateFormField(field, rawValue, lang) {
      const name = String(field.name || "").trim();
      const label = String(field.label || name);
      const ftype = ALLOWED_FIELD_TYPES.has(field.type) ? field.type : "text";
      if (ftype === "checkbox") {
        const checked = Boolean(rawValue);
        if (field.required && !checked) {
          return { ok: false, error: tr("plugin.hostUi.errChecked", "{label} must be checked.", { label }) };
        }
        return { ok: true, value: checked };
      }
      const strVal = String(rawValue ?? "").trim();
      if (field.required && !strVal) {
        return { ok: false, error: tr("plugin.hostUi.errRequired", "{label} is required.", { label }) };
      }
      if (!strVal) return { ok: true, value: ftype === "number" ? null : "" };
      if (field.max_length && Number(field.max_length) > 0 && strVal.length > Number(field.max_length)) {
        return { ok: false, error: tr("plugin.hostUi.errMaxLength", "{label} must be at most {max} characters.", { label, max: field.max_length }) };
      }
      if (ftype === "number") {
        const num = Number(strVal);
        if (!Number.isFinite(num)) {
          return { ok: false, error: tr("plugin.hostUi.errNumber", "{label} must be a valid number.", { label }) };
        }
        if (field.min !== undefined && field.min !== null && num < Number(field.min)) {
          return { ok: false, error: tr("plugin.hostUi.errMin", "{label} must be >= {min}.", { label, min: field.min }) };
        }
        if (field.max !== undefined && field.max !== null && num > Number(field.max)) {
          return { ok: false, error: tr("plugin.hostUi.errMax", "{label} must be <= {max}.", { label, max: field.max }) };
        }
        return { ok: true, value: num };
      }
      if (ftype === "select") {
        const opts = Array.isArray(field.options) ? field.options.map(o => String(o?.value ?? "")) : [];
        if (opts.length && !opts.includes(strVal)) {
          return { ok: false, error: tr("plugin.hostUi.errSelect", "Invalid selection for {label}.", { label }) };
        }
      }
      if (field.pattern) {
        try {
          const rx = new RegExp(String(field.pattern));
          if (!rx.test(strVal)) {
            return { ok: false, error: tr("plugin.hostUi.errPattern", "{label} format is invalid.", { label }) };
          }
        } catch (_) { /* ignore malformed guest regex */ }
      }
      return { ok: true, value: strVal };
    }

    function createEl(doc, tag, className, text) {
      const el = doc.createElement(tag);
      if (className) el.className = className;
      if (text !== undefined && text !== null) el.textContent = String(text);
      return el;
    }

    function renderTableBlock(doc, block, lang) {
      const card = createEl(doc, "section", "flow-panel");
      card.setAttribute("data-host-ui-block", "table");
      if (block.id) card.setAttribute("data-host-ui-id", String(block.id));
      if (block.title) card.append(createEl(doc, "h3", "", block.title));
      const cols = Array.isArray(block.columns) ? block.columns : [];
      const rows = Array.isArray(block.rows) ? block.rows : [];
      if (!cols.length || !rows.length) {
        card.append(createEl(doc, "p", "panel-sub", block.empty_text || tr("plugin.hostUi.emptyTable", "No rows to display.")));
        return card;
      }
      const wrap = createEl(doc, "div", "");
      wrap.style.overflowX = "auto";
      const table = createEl(doc, "table", "");
      table.style.width = "100%";
      table.style.borderCollapse = "collapse";
      const thead = doc.createElement("thead");
      const headRow = doc.createElement("tr");
      for (const col of cols) {
        const th = createEl(doc, "th", "", col?.label || col?.key || "");
        th.setAttribute("scope", "col");
        th.style.textAlign = "left";
        th.style.padding = "8px 10px";
        th.style.borderBottom = "1px solid var(--md-sys-color-outline-variant)";
        headRow.append(th);
      }
      thead.append(headRow);
      table.append(thead);
      const tbody = doc.createElement("tbody");
      for (const row of rows) {
        const tr = doc.createElement("tr");
        for (const col of cols) {
          const td = createEl(doc, "td", "", row && typeof row === "object" ? (row[col.key] ?? "") : "");
          td.style.padding = "8px 10px";
          td.style.borderBottom = "1px solid var(--md-sys-color-outline-variant)";
          tr.append(td);
        }
        tbody.append(tr);
      }
      table.append(tbody);
      wrap.append(table);
      card.append(wrap);
      return card;
    }

    function renderChartBlock(doc, block, lang) {
      const card = createEl(doc, "section", "flow-panel");
      card.setAttribute("data-host-ui-block", "chart");
      if (block.id) card.setAttribute("data-host-ui-id", String(block.id));
      if (block.title) card.append(createEl(doc, "h3", "", block.title));
      const series = Array.isArray(block.series) ? block.series : [];
      if (!series.length) {
        card.append(createEl(doc, "p", "panel-sub", tr("plugin.hostUi.emptyChart", "No chart data.")));
        return card;
      }
      const maxVal = Math.max(1, ...series.map(s => {
        const m = Number(s?.max);
        const v = Number(s?.value);
        return Math.max(Number.isFinite(m) ? m : 0, Number.isFinite(v) ? v : 0);
      }));
      const list = createEl(doc, "div", "ci-checks-list");
      list.setAttribute("role", "img");
      list.setAttribute("aria-label", String(block.title || tr("plugin.hostUi.chartAria", "Data chart")));
      const unit = block.unit ? String(block.unit) : "";
      for (const item of series) {
        const val = Number.isFinite(Number(item?.value)) ? Number(item.value) : 0;
        const pct = Math.max(0, Math.min(100, Math.round((val / maxVal) * 100)));
        const tone = ALLOWED_TONES.has(item?.tone) ? item.tone : "active";
        const row = createEl(doc, "div", "ci-check-row");
        row.setAttribute("data-host-ui-chart-item", String(item?.label || ""));
        const meta = createEl(doc, "div", "ci-check-main");
        meta.append(createEl(doc, "strong", "", item?.label || ""));
        meta.append(createEl(doc, "span", "badge " + tone, `${val}${unit}`));
        const track = createEl(doc, "div", "");
        track.style.width = "100%";
        track.style.height = "8px";
        track.style.borderRadius = "4px";
        track.style.background = "var(--md-sys-color-surface-container-highest)";
        track.style.overflow = "hidden";
        const fill = createEl(doc, "div", "");
        fill.setAttribute("data-host-ui-bar-pct", String(pct));
        fill.style.width = pct + "%";
        fill.style.height = "100%";
        fill.style.background = tone === "error"
          ? "var(--nerv-status-error-accent)"
          : (tone === "warn"
            ? "var(--nerv-status-warn-accent)"
            : (tone === "done"
              ? "var(--nerv-status-success-accent)"
              : (tone === "neutral"
                ? "var(--nerv-status-neutral-accent)"
                : "var(--nerv-status-info-accent)")));
        track.append(fill);
        row.append(meta, track);
        list.append(row);
      }
      card.append(list);
      return card;
    }

    function renderFormBlock(doc, block, opts, addListener) {
      const { lang, canCommand, onSubmit } = opts;
      const card = createEl(doc, "section", "flow-panel");
      card.setAttribute("data-host-ui-block", "form");
      if (block.id) card.setAttribute("data-host-ui-id", String(block.id));
      if (block.title) card.append(createEl(doc, "h3", "", block.title));
      if (block.description) card.append(createEl(doc, "p", "panel-sub", block.description));

      const form = doc.createElement("form");
      form.setAttribute("novalidate", "");
      const grid = createEl(doc, "div", "form-grid");
      const fields = Array.isArray(block.fields) ? block.fields : [];
      const controls = new Map();

      for (const f of fields) {
        if (!f || typeof f !== "object" || !String(f.name || "").trim()) continue;
        const fname = String(f.name).trim();
        const ftype = ALLOWED_FIELD_TYPES.has(f.type) ? f.type : "text";
        const wrap = createEl(doc, "label", "field");
        wrap.style.display = "flex";
        wrap.style.flexDirection = "column";
        wrap.style.gap = "4px";
        wrap.append(createEl(doc, "span", "field-label", f.label || fname));

        let input;
        if (ftype === "select") {
          input = doc.createElement("select");
          for (const o of (Array.isArray(f.options) ? f.options : [])) {
            const opt = createEl(doc, "option", "", o?.label ?? o?.value ?? "");
            opt.value = String(o?.value ?? "");
            if (String(f.value ?? "") === opt.value) opt.selected = true;
            input.append(opt);
          }
        } else if (ftype === "textarea") {
          input = doc.createElement("textarea");
          input.rows = 3;
          input.value = String(f.value ?? "");
        } else {
          input = doc.createElement("input");
          input.type = ftype;
          if (ftype === "checkbox") input.checked = Boolean(f.value);
          else input.value = String(f.value ?? "");
        }
        input.name = fname;
        input.setAttribute("data-host-ui-field", fname);
        if (f.placeholder && ftype !== "select" && ftype !== "checkbox") {
          input.placeholder = String(f.placeholder);
        }
        if (!canCommand) input.disabled = true;
        wrap.append(input);
        grid.append(wrap);
        controls.set(fname, { spec: f, el: input, type: ftype });
      }
      form.append(grid);

      const feedback = createEl(doc, "p", "panel-sub", "");
      feedback.setAttribute("role", "status");
      feedback.setAttribute("aria-live", "polite");
      feedback.setAttribute("data-host-ui-form-status", block.action_id || block.id || "form");
      if (!canCommand) {
        feedback.setAttribute("data-tone", "warn");
        feedback.textContent = tr("plugin.hostUi.commandDenied", "Command permission (api.command / plugin.data.write) is not declared; submission is disabled.");
      }

      const submitBtn = createEl(doc, "button", "badge active", block.submit_label || tr("plugin.hostUi.submit", "Submit"));
      submitBtn.type = "submit";
      submitBtn.setAttribute("data-host-ui-submit", block.action_id || block.id || "submit");
      if (!canCommand) submitBtn.disabled = true;

      const actions = createEl(doc, "div", "form-actions");
      actions.append(submitBtn);
      form.append(actions, feedback);

      const handleSubmit = async (ev) => {
        ev.preventDefault();
        if (!canCommand) return;
        const values = {};
        for (const [fname, entry] of controls.entries()) {
          const rawVal = entry.type === "checkbox" ? entry.el.checked : entry.el.value;
          const res = validateFormField(entry.spec, rawVal, lang);
          if (!res.ok) {
            feedback.setAttribute("role", "alert");
            feedback.setAttribute("data-tone", "error");
            feedback.textContent = res.error;
            return;
          }
          values[fname] = res.value;
        }
        submitBtn.disabled = true;
        feedback.setAttribute("role", "status");
        feedback.removeAttribute("data-tone");
        feedback.textContent = tr("plugin.hostUi.submitting", "Submitting...");
        try {
          const out = await onSubmit({ action_id: String(block.action_id || block.id || "submit"), values });
          feedback.setAttribute("data-tone", "done");
          feedback.textContent = (out && typeof out.message === "string" && out.message.trim())
            ? out.message.trim()
            : tr("plugin.hostUi.commandDone", "Command completed.");
        } catch (err) {
          feedback.setAttribute("role", "alert");
          feedback.setAttribute("data-tone", "error");
          const code = err?.status === 401 || err?.status === 403
            ? tr("plugin.hostUi.permissionRevoked", "Permission denied or revoked.")
            : (err?.message || tr("plugin.hostUi.commandFailed", "Command failed."));
          feedback.textContent = code;
        } finally {
          if (canCommand && form.isConnected) submitBtn.disabled = false;
        }
      };
      addListener(form, "submit", handleSubmit);
      card.append(form);
      return card;
    }

    function renderView(hostEl, payload, opts = {}) {
      const doc = hostEl.ownerDocument;
      const lang = opts.lang || "ko";
      const listeners = [];
      const addListener = (el, type, fn) => {
        el.addEventListener(type, fn);
        listeners.push(() => el.removeEventListener(type, fn));
      };
      const cleanup = () => {
        for (const off of listeners.splice(0)) {
          try { off(); } catch (_) {}
        }
      };

      hostEl.replaceChildren();
      const root = createEl(doc, "div", "host-plugin-view");
      root.style.gridColumn = "1 / -1";
      root.style.display = "flex";
      root.style.flexDirection = "column";
      root.style.gap = "16px";
      root.style.width = "100%";
      root.style.paddingBottom = "96px";
      root.setAttribute("data-host-plugin-id", String(opts.pluginId || ""));
      root.setAttribute("data-host-ui-mode", "host_data");
      root.setAttribute("data-host-ui-schema", SCHEMA);

      const check = validatePayload(payload);
      if (!check.ok) {
        const errPanel = createEl(doc, "section", "flow-panel");
        errPanel.setAttribute("role", "alert");
        errPanel.setAttribute("data-host-ui-error", check.code);
        errPanel.append(createEl(doc, "strong", "", tr("plugin.hostUi.unsupportedSchema", "Unsupported host UI payload")));
        errPanel.append(createEl(doc, "p", "panel-sub", `${check.code} (expected ${SCHEMA} v${SCHEMA_VERSION})`));
        root.append(errPanel);
        hostEl.append(root);
        return cleanup;
      }

      if (payload.title || payload.subtitle) {
        const head = createEl(doc, "section", "flow-panel");
        if (payload.title) head.append(createEl(doc, "h2", "", payload.title));
        if (payload.subtitle) head.append(createEl(doc, "p", "panel-sub", payload.subtitle));
        root.append(head);
      }

      for (const block of payload.blocks) {
        if (block.type === "table") root.append(renderTableBlock(doc, block, lang));
        else if (block.type === "chart") root.append(renderChartBlock(doc, block, lang));
        else if (block.type === "form") root.append(renderFormBlock(doc, block, opts, addListener));
      }

      hostEl.append(root);
      return cleanup;
    }

    function mount(hostEl, ctx) {
      let disposed = false;
      let viewCleanup = null;
      const lang = ctx.lang || "ko";
      const dispose = () => {
        if (disposed) return;
        disposed = true;
        if (viewCleanup) {
          try { viewCleanup(); } catch (_) {}
          viewCleanup = null;
        }
        try { hostEl.replaceChildren(); } catch (_) {}
      };
      const load = async () => {
        if (disposed) return;
        try {
          const data = await ctx.read();
          if (disposed) return;
          if (viewCleanup) { viewCleanup(); viewCleanup = null; }
          viewCleanup = renderView(hostEl, data, {
            pluginId: ctx.pluginId,
            lang,
            canCommand: Boolean(ctx.canCommand),
            onSubmit: async (body) => {
              const res = await ctx.command(body);
              if (!disposed && res && res.refresh === true) {
                await load();
              }
              return res;
            }
          });
        } catch (err) {
          if (disposed) return;
          const doc = hostEl.ownerDocument;
          hostEl.replaceChildren();
          const box = createEl(doc, "section", "flow-panel");
          box.setAttribute("role", "alert");
          box.setAttribute("data-host-ui-error", err?.status === 401 || err?.status === 403 ? "permission_denied" : "read_failed");
          box.append(createEl(doc, "strong", "", err?.status === 401 || err?.status === 403
            ? tr("plugin.hostUi.accessDenied", "Plugin access denied.")
            : tr("plugin.hostUi.loadFailed", "Failed to load plugin data.")));
          hostEl.append(box);
        }
      };
      load();
      return dispose;
    }

    return Object.freeze({
      SCHEMA,
      SCHEMA_VERSION,
      currentTheme,
      collectDesignTokens,
      validatePayload,
      validateFormField,
      renderView,
      mount
    });
  })();
  if (typeof window !== "undefined") {
    window.NervHostPluginRenderer = NervHostPluginRenderer;
  }
