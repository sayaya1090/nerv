  let mermaidLoaderPromise = null;
  let mermaidRenderSeq = 0;

  function ensureMermaid() {
    if (window.mermaid) return Promise.resolve(window.mermaid);
    if (mermaidLoaderPromise) return mermaidLoaderPromise;
    mermaidLoaderPromise = new Promise((resolve, reject) => {
      const s = document.createElement("script");
      s.src = BASE + "/vendor/mermaid.min.js";
      s.async = true;
      s.onload = () => {
        if (window.mermaid) resolve(window.mermaid);
        else reject(new Error("mermaid unavailable"));
      };
      s.onerror = () => reject(new Error("failed to load mermaid"));
      document.head.append(s);
    });
    return mermaidLoaderPromise;
  }

  function parseSvgNaturalSize(svgEl) {
    if (!svgEl) return {w: 0, h: 0};
    const vb = svgEl.getAttribute("viewBox");
    if (vb) {
      const parts = vb.trim().split(/[\s,]+/).map(Number);
      if (parts.length === 4 && parts[2] > 0 && parts[3] > 0) {
        return {w: parts[2], h: parts[3]};
      }
    }
    const w = parseFloat(svgEl.getAttribute("width")) || 0;
    const h = parseFloat(svgEl.getAttribute("height")) || 0;
    return {w, h};
  }

  function openMermaidModal(svgText, title = "") {
    if (!svgText) return;
    const backdrop = document.createElement("div");
    backdrop.className = "mermaid-modal-backdrop";
    backdrop.setAttribute("role", "dialog");
    backdrop.setAttribute("aria-modal", "true");
    backdrop.setAttribute("aria-label", title || t("shell.mermaid.modalAria", "Mermaid 다이어그램 확대 보기"));

    const modal = document.createElement("div");
    modal.className = "mermaid-modal";

    const head = document.createElement("header");
    head.className = "mermaid-modal-head";
    const heading = document.createElement("strong");
    heading.textContent = title || t("shell.mermaid.title", "Mermaid 다이어그램");

    const controls = document.createElement("div");
    controls.className = "mermaid-modal-controls";
    const zoomOutBtn = document.createElement("md-icon-button");
    zoomOutBtn.type = "button";
    zoomOutBtn.className = "dock-icon-btn";
    zoomOutBtn.textContent = "−";
    zoomOutBtn.title = t("shell.mermaid.zoomOut", "축소");

    const zoomResetBtn = document.createElement("md-text-button");
    zoomResetBtn.type = "button";
    zoomResetBtn.className = "dock-icon-btn";
    zoomResetBtn.textContent = "100%";
    zoomResetBtn.title = t("shell.mermaid.zoomReset", "원래 크기 (100%)");

    const zoomFitBtn = document.createElement("md-text-button");
    zoomFitBtn.type = "button";
    zoomFitBtn.className = "dock-icon-btn";
    zoomFitBtn.textContent = t("shell.mermaid.fit", "맞춤");
    zoomFitBtn.title = t("shell.mermaid.fitTitle", "화면에 맞추기");

    const zoomInBtn = document.createElement("md-icon-button");
    zoomInBtn.type = "button";
    zoomInBtn.className = "dock-icon-btn";
    zoomInBtn.textContent = "+";
    zoomInBtn.title = t("shell.mermaid.zoomIn", "확대");

    const closeBtn = document.createElement("md-text-button");
    closeBtn.type = "button";
    closeBtn.className = "dock-icon-btn";
    closeBtn.textContent = t("shell.mermaid.close", "닫기");

    controls.append(zoomOutBtn, zoomResetBtn, zoomFitBtn, zoomInBtn, closeBtn);
    head.append(heading, controls);

    const stage = document.createElement("div");
    stage.className = "mermaid-modal-stage";
    const canvas = document.createElement("div");
    canvas.className = "mermaid-modal-canvas";
    canvas.innerHTML = svgText;
    const svgEl = canvas.querySelector("svg");
    const natural = parseSvgNaturalSize(svgEl);
    if (svgEl && natural.w > 0 && natural.h > 0) {
      svgEl.removeAttribute("width");
      svgEl.removeAttribute("height");
      svgEl.style.maxWidth = "none";
      svgEl.style.width = `${Math.round(natural.w)}px`;
      svgEl.style.height = `${Math.round(natural.h)}px`;
    }
    stage.append(canvas);

    modal.append(head, stage);
    backdrop.append(modal);

    let scale = 1;
    let panX = 0;
    let panY = 0;
    const applyTransform = () => {
      canvas.style.transform = `translate(${panX}px, ${panY}px) scale(${scale})`;
      zoomResetBtn.textContent = `${Math.round(scale * 100)}%`;
    };
    const setScale = next => {
      scale = Math.max(0.25, Math.min(4.0, Math.round(next * 100) / 100));
      applyTransform();
    };
    const fitToStage = () => {
      panX = 0;
      panY = 0;
      if (natural.w > 0 && natural.h > 0) {
        const stageW = Math.max(320, stage.clientWidth - 64);
        const stageH = Math.max(240, stage.clientHeight - 64);
        const fit = Math.min(stageW / natural.w, stageH / natural.h, 1.5);
        scale = Math.max(0.35, Math.min(2.5, Math.round(fit * 100) / 100));
      } else {
        scale = 1;
      }
      applyTransform();
    };
    zoomOutBtn.onclick = () => setScale(scale - 0.2);
    zoomInBtn.onclick = () => setScale(scale + 0.2);
    zoomResetBtn.onclick = () => { scale = 1; panX = 0; panY = 0; applyTransform(); };
    zoomFitBtn.onclick = fitToStage;

    stage.addEventListener("wheel", e => {
      e.preventDefault();
      const delta = e.deltaY < 0 ? 0.15 : -0.15;
      setScale(scale + delta);
    }, {passive: false});

    let dragging = false;
    let dragX = 0;
    let dragY = 0;
    stage.addEventListener("mousedown", e => {
      dragging = true;
      dragX = e.clientX - panX;
      dragY = e.clientY - panY;
      stage.classList.add("panning");
    });
    const onMove = e => {
      if (!dragging) return;
      panX = e.clientX - dragX;
      panY = e.clientY - dragY;
      applyTransform();
    };
    const onUp = () => {
      dragging = false;
      stage.classList.remove("panning");
    };
    const close = () => {
      document.removeEventListener("keydown", onKey);
      window.removeEventListener("mousemove", onMove);
      window.removeEventListener("mouseup", onUp);
      backdrop.remove();
    };
    const onKey = e => { if (e.key === "Escape") close(); };
    closeBtn.onclick = close;
    backdrop.addEventListener("click", e => { if (e.target === backdrop) close(); });
    document.addEventListener("keydown", onKey);
    window.addEventListener("mousemove", onMove);
    window.addEventListener("mouseup", onUp);

    document.body.append(backdrop);
    fitToStage();
  }

  function createMermaidBlock(source, title = "", opts = {}) {
    const scrollDock = opts.scrollDock !== false;
    const wrap = document.createElement("div");
    wrap.className = "dock-mermaid-wrap";
    const head = document.createElement("div");
    head.className = "dock-mermaid-head";
    const label = document.createElement("span");
    label.textContent = title || t("shell.mermaid.title", "Mermaid 다이어그램");
    const headBtns = document.createElement("div");
    headBtns.className = "dock-mermaid-btns";
    const expandBtn = document.createElement("button");
    expandBtn.type = "button";
    expandBtn.className = "dock-mermaid-toggle";
    expandBtn.textContent = t("shell.mermaid.zoomIn", "확대");
    expandBtn.hidden = true;
    const toggleBtn = document.createElement("button");
    toggleBtn.type = "button";
    toggleBtn.className = "dock-mermaid-toggle";
    toggleBtn.textContent = t("shell.mermaid.viewCode", "코드 보기");
    headBtns.append(expandBtn, toggleBtn);
    head.append(label, headBtns);

    const canvas = document.createElement("div");
    canvas.className = "dock-mermaid-canvas";
    canvas.textContent = t("shell.mermaid.rendering", "다이어그램을 렌더링하는 중...");
    let renderedSvg = "";

    const pre = document.createElement("pre");
    pre.className = "dock-mermaid-source";
    pre.hidden = true;
    const code = document.createElement("code");
    code.textContent = source;
    pre.append(code);

    toggleBtn.onclick = () => {
      const showSource = pre.hidden;
      pre.hidden = !showSource;
      canvas.hidden = showSource;
      toggleBtn.textContent = showSource ? t("shell.mermaid.viewDiagram", "다이어그램 보기") : t("shell.mermaid.viewCode", "코드 보기");
    };
    const openModal = () => { if (renderedSvg) openMermaidModal(renderedSvg, title || t("shell.mermaid.title", "Mermaid 다이어그램")); };
    expandBtn.onclick = openModal;
    canvas.onclick = openModal;

    wrap.append(head, canvas, pre);

    let renderStarted = false;
    const runRender = () => {
      if (renderStarted) return;
      renderStarted = true;
      let id = "";
      ensureMermaid()
        .then(async mmd => {
          const isDark = document.documentElement.dataset.theme === "dark" ||
            (!document.documentElement.dataset.theme && window.matchMedia?.("(prefers-color-scheme: dark)")?.matches);
          const fontFamily = (getComputedStyle(document.documentElement).getPropertyValue("--nerv-font-sans") || "").trim()
            || 'Inter, "Apple SD Gothic Neo", "Malgun Gothic", sans-serif';
          mmd.initialize({
            startOnLoad: false,
            securityLevel: "strict",
            suppressErrorRendering: true,
            theme: isDark ? "dark" : "default",
            fontFamily,
            flowchart: { useMaxWidth: false, htmlLabels: true },
            sequence: { useMaxWidth: false },
            state: { useMaxWidth: false },
            class: { useMaxWidth: false },
            er: { useMaxWidth: false },
            themeVariables: {
              fontFamily
            }
          });
          if (typeof mmd.parse === "function") {
            const valid = await mmd.parse(source, {suppressErrors: true});
            if (!valid) throw new Error("invalid mermaid syntax");
          }
          id = "dock-mmd-" + (++mermaidRenderSeq);
          const out = await mmd.render(id, source);
          const svgText = typeof out === "string" ? out : out?.svg || "";
          if (!svgText || /Syntax error in text/i.test(svgText)) throw new Error("invalid mermaid svg");
          renderedSvg = svgText;
          canvas.innerHTML = svgText;
          const svgEl = canvas.querySelector("svg");
          const natural = parseSvgNaturalSize(svgEl);
          if (svgEl && natural.w > 0 && natural.h > 0) {
            const availW = Math.max(260, (canvas.clientWidth || 340) - 24);
            const targetW = natural.w <= availW
              ? Math.round(natural.w)
              : Math.min(Math.round(natural.w), Math.max(availW, Math.round(natural.w * 0.72)));
            const targetH = Math.round(targetW * (natural.h / natural.w));
            svgEl.removeAttribute("width");
            svgEl.removeAttribute("height");
            svgEl.style.maxWidth = "none";
            svgEl.style.width = `${targetW}px`;
            svgEl.style.height = `${targetH}px`;
            canvas.classList.toggle("scrollable", targetW > availW);
          }
          canvas.classList.add("zoomable");
          canvas.title = canvas.classList.contains("scrollable")
            ? t("shell.diagram.zoomHintScroll", "가로 스크롤 또는 클릭하여 크게 보기 (확대/축소 가능)")
            : t("shell.diagram.zoomHint", "클릭하여 크게 보기 (확대/축소 가능)");
          expandBtn.hidden = false;
          if (scrollDock) scrollDockToBottom(false);
        })
        .catch(() => {
          canvas.hidden = true;
          pre.hidden = false;
          toggleBtn.hidden = true;
          if (scrollDock) scrollDockToBottom(false);
        })
        .finally(() => {
          if (id) {
            document.getElementById("d" + id)?.remove();
            const orphan = document.getElementById(id);
            if (orphan && !canvas.contains(orphan)) orphan.remove();
          }
        });
    };

    const scheduleRender = () => {
      const closedDetails = wrap.closest?.("details:not([open])");
      if (closedDetails) {
        const onToggle = () => {
          if (closedDetails.open) {
            closedDetails.removeEventListener("toggle", onToggle);
            scheduleRender();
          }
        };
        closedDetails.addEventListener("toggle", onToggle);
        return;
      }
      runRender();
    };
    queueMicrotask(scheduleRender);
    return wrap;
  }

  function renderMermaid(parent, source, title = "") {
    if (!parent) return;
    parent.append(createMermaidBlock(String(source || ""), String(title || ""), {scrollDock: false}));
  }

