const messages = {
  ko: {
    title: "노트",
    loading: "불러오는 중...",
    versionPrefix: "버전",
    noteLabel: "메모",
    notePlaceholder: "메모를 입력하세요",
    save: "저장",
    saving: "저장 중...",
    savedPrefix: "저장됨",
    emptyNote: "메모를 입력해 주세요",
    readFailed: "정보를 불러올 수 없습니다",
    saveFailed: "메모를 저장할 수 없습니다"
  },
  en: {
    title: "Notes",
    loading: "Loading...",
    versionPrefix: "v",
    noteLabel: "Note",
    notePlaceholder: "Enter a note",
    save: "Save",
    saving: "Saving...",
    savedPrefix: "Saved",
    emptyNote: "Please enter a note",
    readFailed: "Unable to load workspace info",
    saveFailed: "Unable to save note"
  }
};

async function mount(root, { read, command, t, onCleanup }) {
  let active = true;
  const doc = root.ownerDocument;

  const heading = doc.createElement("h2");
  heading.textContent = t("title");

  const meta = doc.createElement("p");
  meta.setAttribute("data-ext-notes-meta", "");
  meta.textContent = t("loading");

  const form = doc.createElement("div");
  form.setAttribute("data-ext-notes-form", "");

  const label = doc.createElement("label");
  label.setAttribute("for", "ext-notes-input");
  label.textContent = t("noteLabel");

  const input = doc.createElement("input");
  input.id = "ext-notes-input";
  input.name = "note";
  input.type = "text";
  input.maxLength = 64;
  input.placeholder = t("notePlaceholder");
  input.setAttribute("data-ext-notes-input", "");

  const submitBtn = doc.createElement("button");
  submitBtn.type = "button";
  submitBtn.textContent = t("save");
  submitBtn.setAttribute("data-ext-notes-submit", "");

  const status = doc.createElement("p");
  status.setAttribute("role", "status");
  status.setAttribute("aria-live", "polite");
  status.setAttribute("data-ext-notes-status", "");

  const saved = doc.createElement("p");
  saved.setAttribute("data-ext-notes-saved", "");

  form.append(label, input, submitBtn);
  root.replaceChildren(heading, meta, form, status, saved);

  const onSubmit = async (ev) => {
    ev.preventDefault();
    if (!active) return;
    const note = input.value.trim();
    if (!note) {
      status.textContent = t("emptyNote");
      return;
    }
    submitBtn.disabled = true;
    status.textContent = t("saving");
    try {
      const res = await command({ note });
      if (!active) return;
      const savedNote = res && typeof res.note === "string" ? res.note : note;
      saved.textContent = t("savedPrefix") + ": " + savedNote;
      status.textContent = "";
    } catch (_) {
      if (!active) return;
      status.textContent = t("saveFailed");
    } finally {
      if (active) submitBtn.disabled = false;
    }
  };

  // The isolated frame forbids native form submission.
  const onKey = ev => {
    if (ev.key === "Enter" && !ev.isComposing && !submitBtn.disabled) onSubmit(ev);
  };
  submitBtn.addEventListener("click", onSubmit);
  input.addEventListener("keydown", onKey);
  onCleanup(() => {
    active = false;
    submitBtn.removeEventListener("click", onSubmit);
    input.removeEventListener("keydown", onKey);
  });

  try {
    const info = await read();
    if (!active) return;
    const ws = info && info.workspace ? String(info.workspace) : "";
    const ver = info && info.version ? String(info.version) : "";
    meta.textContent = [ws, ver ? t("versionPrefix") + " " + ver : ""].filter(Boolean).join(" · ");
    if (info && typeof info.note === "string" && info.note) {
      saved.textContent = t("savedPrefix") + ": " + info.note;
    }
  } catch (_) {
    if (!active) return;
    meta.textContent = t("readFailed");
  }
}
