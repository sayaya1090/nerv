const messages = {
  ko: {title: "워크스페이스", failure: "조회할 수 없습니다"},
  en: {title: "Workspace", failure: "Unavailable"}
};

async function mount(root, {read, t, onCleanup}) {
  let active = true;
  onCleanup(() => { active = false; });
  root.textContent = t("title");
  try {
    const data = await read();
    if (active) root.textContent = t("title") + " · " + data.name;
  } catch {
    if (active) root.textContent = t("failure");
  }
}
