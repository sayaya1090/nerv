const messages = {
  ko: {title: "워크스페이스", failure: "조회할 수 없습니다", noteLabel: "메모"},
  en: {title: "Workspace", failure: "Unavailable", noteLabel: "Note"}
};

async function mount(root, {read, t, onCleanup, registerGuide, createGuideRunner}) {
  let active = true;
  onCleanup(() => { active = false; });

  const doc = root.ownerDocument;
  const header = doc && typeof doc.createElement === "function" ? doc.createElement("h2") : null;
  const noteInput = doc && typeof doc.createElement === "function" ? doc.createElement("input") : null;
  if (header && typeof root.appendChild === "function") {
    header.textContent = t("title");
    root.appendChild(header);
  } else {
    root.textContent = t("title");
  }
  if (noteInput && typeof root.appendChild === "function") {
    if (typeof noteInput.setAttribute === "function") {
      noteInput.setAttribute("data-guide-field", "note");
      noteInput.setAttribute("aria-label", t("noteLabel"));
    }
    noteInput.value = "";
    root.appendChild(noteInput);
  }

  if (typeof registerGuide === "function" && typeof createGuideRunner === "function") {
    registerGuide(createGuideRunner(root, {
      resolveTarget: (actionId) => (actionId === "ext-demo.summary" ? (header || root) : (actionId === "ext-demo.note" ? noteInput : null)),
      resolveField: (fieldKey) => (fieldKey === "note" ? noteInput : null)
    }));
  }

  try {
    const data = await read();
    if (active) {
      const txt = t("title") + " · " + data.name;
      if (header) header.textContent = txt;
      else root.textContent = txt;
    }
  } catch {
    if (active) {
      if (header) header.textContent = t("failure");
      else root.textContent = t("failure");
    }
  }
}
