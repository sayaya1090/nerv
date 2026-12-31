const messages = {
  ko: {
    title: "조직 결합도", loading: "변경 이력을 분석하고 있습니다.",
    failure: "결합도를 분석할 수 없습니다. 설치 상태와 권한을 확인하세요.",
    empty: "분석할 확정 변경 이력이 없습니다.", separate: "함께 변경된 영역이 없습니다.",
    cases: "확정 케이스", domains: "영역", pairs: "함께 변경된 쌍", shared: "공동 변경",
    detail: "화살표는 앞 영역이 변경된 케이스 중 뒤 영역도 변경된 비율을 나타냅니다.",
    missing: "측정 불가", activity: "영역별 변경 건수"
  },
  en: {
    title: "Organization coupling", loading: "Analyzing changes…",
    failure: "Analysis unavailable. Check installation and permissions.",
    empty: "No confirmed changes to analyze.", separate: "No domains changed together.",
    cases: "Confirmed cases", domains: "Domains", pairs: "Pairs", shared: "Shared cases",
    detail: "Each arrow shows how often the second domain changed when the first changed.",
    missing: "Unavailable", activity: "Changes by domain"
  }
};

async function mount(root, {read, t, onCleanup}) {
  let live = true;
  onCleanup(() => { live = false; root.replaceChildren(); });
  function add(parent, tag, text, className = "") {
    const el = root.ownerDocument.createElement(tag);
    el.className = className;
    el.textContent = text;
    parent.append(el);
    return el;
  }
  add(root, "style", `
    section { margin:auto; max-width:54rem; padding:clamp(.5rem,3vw,2rem);
      overflow-wrap:anywhere; font-variant-numeric:tabular-nums }
    h1 { font-size:1.35rem; margin:0 0 1rem }
    h2 { font-size:1rem }
    .totals { display:flex; flex-wrap:wrap; gap:.6rem }
    .totals div, article { border:1px solid color-mix(in srgb,CanvasText 20%,transparent);
      border-radius:.75rem; padding:.85rem }
    .totals div { flex:1 1 6rem; font-size:.85rem }
    strong { display:block; font-size:1.55rem }
    article { margin:.7rem 0 }
    article h2 { margin:0 0 .6rem }
    .row { display:grid; grid-template-columns:minmax(0,1fr) auto; gap:.25rem .7rem;
      margin-top:.7rem; align-items:center; font-size:.9rem }
    progress { width:100%; height:.6rem; grid-column:1/-1; accent-color:light-dark(#12618f,#76cbfa) }
    .reverse { accent-color:light-dark(#087660,#70dfbf) }
    summary { cursor:pointer; padding-block: .7rem; font-weight:600 }
  `);
  add(root, "h1", t("title"));
  const status = add(root, "p", t("loading"));
  try {
    const data = await read();
    if (!live) return;
    const {confirmed_case_samples: samples, domains, coupling_pairs: pairs} = data;
    if (data.aggregation_version !== "org_coupling_v1" || !Number.isInteger(samples) ||
        !Array.isArray(domains) || !Array.isArray(pairs)) throw Error("invalid_result");
    if (!samples) { status.textContent = t("empty"); return; }
    status.textContent = t(pairs.length ? "detail" : "separate");
    const totals = add(root, "div", "", "totals");
    for (const [key, n] of [["cases", samples], ["domains", domains.length], ["pairs", pairs.length]]) {
      add(add(totals, "div", t(key)), "strong", String(n));
    }
    function direction(card, from, to, ratio, style) {
      const row = add(card, "div", "", "row");
      const label = from + " → " + to;
      add(row, "span", label);
      const known = Number.isFinite(ratio) && ratio >= 0 && ratio <= 1;
      add(row, "b", known ? Math.round(ratio * 1000) / 10 + "%" : t("missing"));
      if (known) {
        const bar = add(row, "progress", "", style);
        bar.setAttribute("aria-label", label);
        bar.value = ratio;
      }
    }
    for (const pair of pairs) {
      const card = add(root, "article", "");
      add(card, "h2", t("shared") + " · " + pair.co_change_count);
      direction(card, pair.from_domain, pair.to_domain, pair.from_to_ratio, "");
      direction(card, pair.to_domain, pair.from_domain, pair.to_from_ratio, "reverse");
    }
    const list = add(root, "details", "");
    add(list, "summary", t("activity"));
    for (const domain of domains) {
      const row = add(list, "div", "", "row");
      add(row, "span", domain.domain_id);
      add(row, "b", String(domain.case_count));
    }
  } catch {
    if (live) status.textContent = t("failure");
  }
}
