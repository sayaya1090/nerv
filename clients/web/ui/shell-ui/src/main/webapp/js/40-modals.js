  function isSafeMarkdownHref(href) {
    const u = String(href || "").trim();
    if (!u) return false;
    if (u.startsWith("/") || u.startsWith("#")) return true;
    const lower = u.toLowerCase();
    return lower.startsWith("https://") || lower.startsWith("http://") || lower.startsWith("mailto:");
  }

  function isToolCallLine(trimmed) {
    return trimmed.startsWith("[tool] ") || trimmed.startsWith("[tool:start] ") || trimmed.startsWith("[tool:done] ") || trimmed.startsWith("[tool:fail] ") || trimmed.startsWith("[cmd] ") || trimmed.startsWith("[thinking] ") || trimmed.startsWith("[council") || trimmed.startsWith("[harness") || trimmed.startsWith("[compaction:") || trimmed.startsWith("[subagent:");
  }

  function splitMdToolLine(line) {
    let tag = "tool";
    let rest = line;
    if (line.startsWith("[tool:fail] ")) {
      tag = "tool:fail";
      rest = line.slice(12).trim();
    } else if (line.startsWith("[tool] ")) {
      tag = "tool";
      rest = line.slice(7).trim();
    } else if (line.startsWith("[cmd] ")) {
      tag = "cmd";
      rest = line.slice(6).trim();
    } else if (line.startsWith("[compaction:start]")) {
      tag = "compaction";
      rest = "↯ " + t("dock.compacting", "컨텍스트 압축 중") + (line.slice(18).trim() ? " | " + line.slice(18).trim() : "");
    } else if (line.startsWith("[compaction:done]")) {
      tag = "compaction";
      rest = "↯ " + t("dock.compacted", "컨텍스트 압축 완료") + (line.slice(17).trim() ? " | " + line.slice(17).trim() : "");
    } else if (line.startsWith("[subagent:start]")) {
      tag = "subagent";
      rest = line.slice(16).trim();
    } else if (line.startsWith("[subagent:done]")) {
      tag = "subagent:done";
      rest = line.slice(15).trim();
    } else if (line.startsWith("[subagent:fail]")) {
      tag = "subagent:fail";
      rest = line.slice(15).trim();
    } else if (line.startsWith("[council")) {
      const close = line.indexOf("]");
      if (close > 1) {
        tag = line.slice(1, close);
        rest = line.slice(close + 1).trim();
      }
    }
    let name = rest;
    let detail = "";
    const pipe = rest.indexOf(" | ");
    if (pipe > 0) {
      name = rest.slice(0, pipe).trim();
      detail = rest.slice(pipe + 3).trim();
    }
    return [tag, name, detail];
  }

  function renderMdToolArgs(parent, rawArgs) {
    const trimmed = String(rawArgs || "").trim();
    if (trimmed.startsWith("{") && trimmed.endsWith("}")) {
      try {
        const parsed = JSON.parse(trimmed);
        if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
          const keys = Object.keys(parsed);
          if (keys.length > 0) {
            const grid = document.createElement("div");
            grid.className = "md-tool-args-grid";
            for (const key of keys) {
              const val = parsed[key];
              const valStr = typeof val === "string" ? val : JSON.stringify(val);
              const kEl = document.createElement("span");
              kEl.className = "md-tool-argk";
              kEl.textContent = key;
              const vEl = document.createElement("pre");
              vEl.className = valStr.includes("\n") || valStr.length > 80 ? "md-tool-argv tall" : "md-tool-argv";
              vEl.textContent = valStr;
              grid.append(kEl, vEl);
            }
            parent.append(grid);
            return;
          }
        }
      } catch {}
    }
    const pre = document.createElement("pre");
    pre.className = "md-tool-args";
    pre.textContent = trimmed;
    parent.append(pre);
  }

  function renderMdSingleToolCall(parent, line) {
    const [tag, name, detail] = splitMdToolLine(line);
    const details = document.createElement("details");
    details.className = "md-tool-call";
    const summary = document.createElement("summary");
    summary.className = "md-tool-summary";
    const tagEl = document.createElement("span");
    tagEl.className = "md-tool-tag";
    tagEl.textContent = tag;
    const nameEl = document.createElement("span");
    nameEl.className = "md-tool-name";
    nameEl.textContent = name;
    summary.append(tagEl, nameEl);
    if (detail) {
      const prevEl = document.createElement("span");
      prevEl.className = "md-tool-preview";
      prevEl.textContent = detail;
      summary.append(prevEl);
      const body = document.createElement("div");
      body.className = "md-tool-body";
      renderMdToolArgs(body, detail);
      details.append(summary, body);
    } else {
      details.append(summary);
    }
    parent.append(details);
  }

  function renderMdToolCalls(parent, toolLines) {
    if (!toolLines || toolLines.length === 0) return;
    const entries = [];
    for (const rawLine of toolLines) {
      const line = String(rawLine || "").trim();
      if (!line) continue;
      if (line.startsWith("[thinking] ")) {
        const text = line.slice("[thinking] ".length).trim();
        if (text) {
          const prev = entries[entries.length - 1];
          if (prev && prev.kind === "thinking") prev.text += "\n" + text;
          else entries.push({kind: "thinking", text});
        }
      } else if (line.startsWith("[subagent:start]") || line.startsWith("[subagent:done]") || line.startsWith("[subagent:fail]")) {
        const status = line.startsWith("[subagent:start]") ? "running" : (line.startsWith("[subagent:fail]") ? "fail" : "done");
        const prefixLen = status === "running" ? "[subagent:start]".length : (status === "fail" ? "[subagent:fail]".length : "[subagent:done]".length);
        const rest = line.slice(prefixLen).trim();
        const pipe = rest.indexOf(" | ");
        entries.push({kind: "subagent", status, role: (pipe > 0 ? rest.slice(0, pipe) : rest).trim() || "subagent", detail: pipe > 0 ? rest.slice(pipe + 3).trim() : ""});
      } else if (line.startsWith("[compaction:start]") || line.startsWith("[compaction:done]")) {
        const active = line.startsWith("[compaction:start]");
        const detail = line.slice(active ? "[compaction:start]".length : "[compaction:done]".length).trim();
        entries.push({kind: "compaction", active, detail});
      } else if (line.startsWith("[council") || line.startsWith("[harness")) {
        const close = line.indexOf("]");
        entries.push({kind: "harness", tag: close > 1 ? line.slice(1, close).trim() : "harness", detail: close > 1 ? line.slice(close + 1).trim() : line});
      } else {
        entries.push({kind: "tool", line});
      }
    }
    if (entries.length === 0) return;
    if (typeof createDockActivityGroup === "function") {
      const grp = createDockActivityGroup({entries, running: false, extraClass: "md-tool-call"});
      if (grp) {
        parent.append(grp);
        return;
      }
    }
    for (const line of toolLines) renderMdSingleToolCall(parent, line);
  }

  function splitToolCallSegments(raw) {
    const rawLines = String(raw || "").replace(/\r\n/g, "\n").replace(/\r/g, "\n").split("\n");
    const lines = [];
    let fenceScan = false;
    for (const rl of rawLines) {
      if (/^(`{3,}|~{3,})/.test(rl.trim())) {
        fenceScan = !fenceScan;
        lines.push(rl);
        continue;
      }
      if (!fenceScan) {
        const unglued = rl.replace(
          /([^\n])(\[(?:tool:fail|tool|cmd)\]\s)/g,
          "$1\n$2"
        );
        for (const sub of unglued.split("\n")) lines.push(sub);
      } else {
        lines.push(rl);
      }
    }
    const segments = [];
    let mdBuf = [];
    let inFence = false;
    let i = 0;
    const flushMd = () => {
      if (mdBuf.length > 0) {
        segments.push({ kind: "md", text: mdBuf.join("\n") });
        mdBuf = [];
      }
    };
    while (i < lines.length) {
      const line = lines[i];
      const trimmed = line.trim();
      if (/^(`{3,}|~{3,})/.test(trimmed)) {
        inFence = !inFence;
        mdBuf.push(line);
        i++;
        continue;
      }
      if (!inFence && isToolCallLine(trimmed)) {
        flushMd();
        const toolLines = [];
        while (i < lines.length) {
          const tl = lines[i].trim();
          if (isToolCallLine(tl)) {
            toolLines.push(tl);
            i++;
          } else if (!tl && i + 1 < lines.length && isToolCallLine(lines[i + 1].trim())) {
            i++;
          } else {
            break;
          }
        }
        segments.push({ kind: "tools", lines: toolLines });
        continue;
      }
      mdBuf.push(line);
      i++;
    }
    flushMd();
    return segments;
  }

  function renderMarkedInline(parent, tokens) {
    if (!Array.isArray(tokens)) return;
    for (const tok of tokens) {
      if (!tok) continue;
      switch (tok.type) {
        case "text":
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) {
            renderMarkedInline(parent, tok.tokens);
          } else {
            parent.append(document.createTextNode(tok.text ?? tok.raw ?? ""));
          }
          break;
        case "escape":
          parent.append(document.createTextNode(tok.text ?? ""));
          break;
        case "strong": {
          const el = document.createElement("strong");
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) renderMarkedInline(el, tok.tokens);
          else el.textContent = tok.text ?? "";
          parent.append(el);
          break;
        }
        case "em": {
          const el = document.createElement("em");
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) renderMarkedInline(el, tok.tokens);
          else el.textContent = tok.text ?? "";
          parent.append(el);
          break;
        }
        case "del": {
          const el = document.createElement("del");
          el.className = "md-del";
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) renderMarkedInline(el, tok.tokens);
          else el.textContent = tok.text ?? "";
          parent.append(el);
          break;
        }
        case "codespan": {
          const el = document.createElement("code");
          el.className = "md-inline-code";
          el.textContent = tok.text ?? "";
          parent.append(el);
          break;
        }
        case "br":
          parent.append(document.createElement("br"));
          break;
        case "link": {
          const href = String(tok.href || "").trim();
          if (isSafeMarkdownHref(href)) {
            const a = document.createElement("a");
            a.className = "md-link";
            a.href = href;
            if (tok.title) a.title = String(tok.title);
            if (/^https?:\/\//i.test(href)) {
              a.target = "_blank";
              a.rel = "noopener noreferrer";
            }
            if (Array.isArray(tok.tokens) && tok.tokens.length > 0) renderMarkedInline(a, tok.tokens);
            else a.textContent = tok.text || href;
            parent.append(a);
          } else if (Array.isArray(tok.tokens) && tok.tokens.length > 0) {
            renderMarkedInline(parent, tok.tokens);
          } else {
            parent.append(document.createTextNode(tok.text || tok.raw || ""));
          }
          break;
        }
        case "image": {
          const href = String(tok.href || "").trim();
          if (isSafeMarkdownHref(href) && !href.toLowerCase().startsWith("mailto:")) {
            const img = document.createElement("img");
            img.className = "md-img";
            img.src = href;
            img.alt = String(tok.text || "");
            if (tok.title) img.title = String(tok.title);
            parent.append(img);
          } else {
            parent.append(document.createTextNode(tok.text ? `[${tok.text}]` : ""));
          }
          break;
        }
        case "checkbox":
          break;
        case "html":
          parent.append(document.createTextNode(tok.raw ?? tok.text ?? ""));
          break;
        default:
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) {
            renderMarkedInline(parent, tok.tokens);
          } else if (tok.text || tok.raw) {
            parent.append(document.createTextNode(tok.text ?? tok.raw ?? ""));
          }
          break;
      }
    }
  }

  function renderMarkedBlocks(parent, tokens, opts = {}) {
    if (!Array.isArray(tokens)) return;
    for (const tok of tokens) {
      if (!tok || tok.type === "space" || tok.type === "def") continue;
      switch (tok.type) {
        case "hr": {
          const hr = document.createElement("hr");
          hr.className = "md-hr";
          parent.append(hr);
          break;
        }
        case "heading": {
          const level = Math.max(1, Math.min(6, Number(tok.depth) || 1));
          const tag = level <= 2 ? "h3" : (level === 3 ? "h4" : "h5");
          const h = document.createElement(tag);
          h.className = "md-heading";
          h.dataset.level = String(level);
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) renderMarkedInline(h, tok.tokens);
          else h.textContent = tok.text ?? "";
          parent.append(h);
          break;
        }
        case "code": {
          const lang = String(tok.lang || "").trim().split(/\s+/)[0] || "";
          const codeText = String(tok.text || "");
          if (lang.toLowerCase() === "mermaid" || lang.toLowerCase() === "mmd") {
            parent.append(createMermaidBlock(codeText, "", { scrollDock: Boolean(opts.scrollDock) }));
          } else {
            const wrap = document.createElement("div");
            wrap.className = "md-code-wrap";
            if (lang) wrap.dataset.lang = lang;

            const head = document.createElement("div");
            head.className = "md-code-head";
            if (lang) {
              const langEl = document.createElement("span");
              langEl.className = "md-code-lang";
              langEl.textContent = lang;
              head.append(langEl);
            }
            const copyCodeBtn = document.createElement("md-icon-button");
            copyCodeBtn.type = "button";
            copyCodeBtn.className = "dock-mini-btn is-icon-only md-code-copy-btn";
            const copyLabel = t("dock.copyCode", "코드 복사");
            const copiedLabel = t("dock.copied", "복사됨");
            if (typeof setDockIconBtn === "function") {
              setDockIconBtn(copyCodeBtn, "copy", copyLabel, copyLabel);
            } else {
              copyCodeBtn.setAttribute("aria-label", copyLabel);
              copyCodeBtn.title = copyLabel;
            }
            copyCodeBtn.onclick = async () => {
              const rawCode = code.textContent || "";
              try {
                if (typeof navigator !== "undefined" && navigator.clipboard && typeof navigator.clipboard.writeText === "function") {
                  await navigator.clipboard.writeText(rawCode);
                } else {
                  const ta = document.createElement("textarea");
                  ta.value = rawCode;
                  ta.style.position = "fixed";
                  ta.style.opacity = "0";
                  document.body.append(ta);
                  ta.select();
                  document.execCommand("copy");
                  ta.remove();
                }
                copyCodeBtn.dataset.copied = "true";
                if (typeof setDockIconBtn === "function") {
                  setDockIconBtn(copyCodeBtn, "check", copiedLabel, copiedLabel);
                } else {
                  copyCodeBtn.setAttribute("aria-label", copiedLabel);
                  copyCodeBtn.title = copiedLabel;
                }
                setTimeout(() => {
                  delete copyCodeBtn.dataset.copied;
                  if (typeof setDockIconBtn === "function") {
                    setDockIconBtn(copyCodeBtn, "copy", copyLabel, copyLabel);
                  } else {
                    copyCodeBtn.setAttribute("aria-label", copyLabel);
                    copyCodeBtn.title = copyLabel;
                  }
                }, 1400);
              } catch {
                if (typeof showToast === "function") {
                  showToast(t("dock.copyFailed", "클립보드에 복사하지 못했습니다."));
                }
              }
            };
            head.append(copyCodeBtn);

            const pre = document.createElement("pre");
            pre.className = "md-code-block";
            if (lang) pre.dataset.lang = lang;
            const code = document.createElement("code");
            if (lang) code.dataset.lang = lang;
            code.textContent = codeText;
            pre.append(code);
            wrap.append(head, pre);
            parent.append(wrap);
          }
          break;
        }
        case "blockquote": {
          const bq = document.createElement("blockquote");
          bq.className = "md-quote";
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) {
            renderMarkedBlocks(bq, tok.tokens, opts);
          } else {
            bq.textContent = tok.text ?? "";
          }
          parent.append(bq);
          break;
        }
        case "list": {
          const listEl = document.createElement(tok.ordered ? "ol" : "ul");
          listEl.className = "md-list";
          if (tok.ordered && tok.start !== undefined && tok.start !== "" && Number(tok.start) !== 1) {
            listEl.start = Number(tok.start);
          }
          for (const item of tok.items || []) {
            const li = document.createElement("li");
            const itemTokens = (item.tokens || []).filter(t => t && t.type !== "checkbox");
            if (item.task) {
              li.className = "md-task-item";
              const cb = document.createElement("md-checkbox");
              cb.className = "md-task-check";
              cb.disabled = true;
              cb.checked = Boolean(item.checked);
              li.append(cb);
              const contentWrap = document.createElement("span");
              contentWrap.className = "md-task-content";
              renderMarkedListItemTokens(contentWrap, itemTokens, opts);
              li.append(contentWrap);
            } else {
              renderMarkedListItemTokens(li, itemTokens, opts);
            }
            listEl.append(li);
          }
          parent.append(listEl);
          break;
        }
        case "table": {
          const wrap = document.createElement("div");
          wrap.className = "md-table-wrap";
          const table = document.createElement("table");
          table.className = "md-table";
          const aligns = Array.isArray(tok.align) ? tok.align : [];
          if (Array.isArray(tok.header) && tok.header.length > 0) {
            const thead = document.createElement("thead");
            const tr = document.createElement("tr");
            tok.header.forEach((cell, idx) => {
              const th = document.createElement("th");
              if (aligns[idx]) th.dataset.align = aligns[idx];
              if (cell && Array.isArray(cell.tokens)) renderMarkedInline(th, cell.tokens);
              else th.textContent = cell?.text ?? "";
              tr.append(th);
            });
            thead.append(tr);
            table.append(thead);
          }
          if (Array.isArray(tok.rows) && tok.rows.length > 0) {
            const tbody = document.createElement("tbody");
            for (const row of tok.rows) {
              const tr = document.createElement("tr");
              row.forEach((cell, idx) => {
                const td = document.createElement("td");
                if (aligns[idx]) td.dataset.align = aligns[idx];
                if (cell && Array.isArray(cell.tokens)) renderMarkedInline(td, cell.tokens);
                else td.textContent = cell?.text ?? "";
                tr.append(td);
              });
              tbody.append(tr);
            }
            table.append(tbody);
          }
          wrap.append(table);
          parent.append(wrap);
          break;
        }
        case "paragraph": {
          const p = document.createElement("p");
          p.className = "md-p";
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) renderMarkedInline(p, tok.tokens);
          else p.textContent = tok.text ?? "";
          parent.append(p);
          break;
        }
        case "text": {
          const p = document.createElement("p");
          p.className = "md-p";
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) renderMarkedInline(p, tok.tokens);
          else p.textContent = tok.text ?? "";
          parent.append(p);
          break;
        }
        case "html": {
          const rawHtml = String(tok.raw ?? tok.text ?? "").trim();
          if (rawHtml) {
            const p = document.createElement("p");
            p.className = "md-p";
            p.textContent = rawHtml;
            parent.append(p);
          }
          break;
        }
        default: {
          if (Array.isArray(tok.tokens) && tok.tokens.length > 0) {
            renderMarkedBlocks(parent, tok.tokens, opts);
          } else if (tok.raw && String(tok.raw).trim()) {
            const p = document.createElement("p");
            p.className = "md-p";
            p.textContent = String(tok.raw).trim();
            parent.append(p);
          }
          break;
        }
      }
    }
  }

  function renderMarkedListItemTokens(li, itemTokens, opts) {
    for (let idx = 0; idx < itemTokens.length; idx++) {
      const sub = itemTokens[idx];
      if (!sub || sub.type === "space") continue;
      if (sub.type === "text") {
        if (Array.isArray(sub.tokens) && sub.tokens.length > 0) {
          renderMarkedInline(li, sub.tokens);
        } else {
          li.append(document.createTextNode(sub.text ?? ""));
        }
      } else if (sub.type === "paragraph" && itemTokens.length === 1) {
        if (Array.isArray(sub.tokens) && sub.tokens.length > 0) {
          renderMarkedInline(li, sub.tokens);
        } else {
          li.append(document.createTextNode(sub.text ?? ""));
        }
      } else {
        renderMarkedBlocks(li, [sub], opts);
      }
    }
  }

  function renderMarkdown(container, raw, opts = {}) {
    if (!container) return;
    container.replaceChildren();
    container.classList.add("md-prose");
    if (opts.className) container.classList.add(opts.className);
    const text = String(raw || "");
    if (!text.trim()) return;
    const lexer = (typeof globalThis !== "undefined" && globalThis.marked && typeof globalThis.marked.lexer === "function")
      ? globalThis.marked.lexer.bind(globalThis.marked)
      : (typeof window !== "undefined" && window.marked && typeof window.marked.lexer === "function"
        ? window.marked.lexer.bind(window.marked)
        : null);
    const segments = splitToolCallSegments(text);
    for (const seg of segments) {
      if (seg.kind === "tools") {
        renderMdToolCalls(container, seg.lines);
        continue;
      }
      if (!seg.text.trim()) continue;
      if (lexer) {
        const tokens = lexer(seg.text, { gfm: true, breaks: false });
        renderMarkedBlocks(container, tokens, opts);
      } else {
        const p = document.createElement("p");
        p.className = "md-p";
        p.textContent = seg.text;
        container.append(p);
      }
    }
  }

  function renderDockMarkdown(container, raw) {
    renderMarkdown(container, raw, { className: "dock-md", scrollDock: true });
  }

