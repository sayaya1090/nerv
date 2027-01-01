const messages = {
  ko: { title: "공통 디자인 시스템 플러그인", themeLabel: "현재 테마", failure: "조회할 수 없습니다" },
  en: { title: "Design System Plugin", themeLabel: "Active theme", failure: "Unavailable" }
};

// Framework-agnostic example: consumes NERV host design tokens & theme sync via SDK.
async function mount(root, { read, t, theme, onThemeChange, onCleanup }) {
  let active = true;
  const doc = root.ownerDocument;
  if (doc?.body?.style) {
    doc.body.style.margin = "0";
    doc.body.style.background = "var(--bg, transparent)";
    doc.body.style.color = "var(--text, inherit)";
  }
  const card = doc.createElement("section");
  card.setAttribute("data-ds-example", "true");
  card.style.padding = "16px";
  card.style.borderRadius = "var(--radius, 8px)";
  card.style.background = "var(--surface, #16181d)";
  card.style.color = "var(--text, #f4f5f7)";
  card.style.border = "1px solid var(--border, #2b303b)";

  const title = doc.createElement("h2");
  title.textContent = t("title");
  const badge = doc.createElement("span");
  badge.setAttribute("data-ds-theme-badge", "true");
  badge.style.display = "inline-block";
  badge.style.padding = "2px 8px";
  badge.style.borderRadius = "4px";
  badge.style.background = "var(--accent, #ff6b00)";
  badge.style.color = "#fff";
  badge.textContent = `${t("themeLabel")}: ${theme}`;
  const summary = doc.createElement("p");
  summary.style.color = "var(--muted, #9aa4b2)";

  card.append(title, badge, summary);
  root.append(card);

  const offTheme = onThemeChange(({ theme: nextTheme }) => {
    if (!active) return;
    badge.textContent = `${t("themeLabel")}: ${nextTheme}`;
  });
  onCleanup(() => {
    active = false;
    offTheme();
  });

  try {
    const data = await read();
    if (active) summary.textContent = data?.name || data?.id || "";
  } catch {
    if (active) summary.textContent = t("failure");
  }
}
