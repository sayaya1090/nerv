package dev.sayaya.nerv.cases;

import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.RxBindings;
import dev.sayaya.nerv.components.SubscriptionBag;
import dev.sayaya.rx.subject.BehaviorSubject;
import elemental2.core.JsDate;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLElement;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLInputElement;
import java.util.*;
import static dev.sayaya.nerv.components.View.*;

final class IssueFilters {
    private static final String[] GROUPS = {"handling","source_repo","target_repos","features","error_codes","attachments","labels","source_connector"};
    private final Map<String, Set<String>> selected = new LinkedHashMap<>();
    void clearSelection() { selected.clear(); }
    private boolean oldestFirst;
    private boolean filtersOpen;

    private static String label(String key) {
        return Labels.t("cases.issueTag." + key, key);
    }
    private static List<String> tags(JSONObject issue, String group) {
        JSONObject tags = obj(issue, "tags");
        List<String> result = new ArrayList<>();
        if ("handling".equals(group)) {
            String value = str(issue, "handling_override");
            if (value.isEmpty()) value = str(tags, group);
            result.add(value.isEmpty() ? "unclassified" : value);
        } else if (group.startsWith("source_")) {
            String value = str(issue, group);
            if (!value.isEmpty()) result.add(value);
        } else if (tags != null) {
            for (JSONValue value : values(tags, group)) if (value.isString() != null) result.add(value.isString().stringValue());
        }
        return result;
    }
    private static String display(String group, String value) {
        return "handling".equals(group) || "attachments".equals(group) ? label(value) : value;
    }
    private static String toneFor(String group, String value) {
        if ("handling".equals(group)) {
            if ("defect".equals(value)) return "error";
            if ("environment".equals(value)) return "warn";
            if ("unclassified".equals(value)) return "neutral";
            return "primary";
        }
        if ("error_codes".equals(group)) return "error";
        if ("source_repo".equals(group) || "target_repos".equals(group)) return "secondary";
        if ("features".equals(group)) return "primary";
        if ("labels".equals(group) || "attachments".equals(group)) return "warn";
        return "neutral";
    }
    private static String timestamp(JSONObject issue) {
        String source = str(issue, "source_created_at");
        return source.isEmpty() ? str(issue, "created_at") : source;
    }
    private int compare(JSONObject a, JSONObject b) {
        double x = JsDate.parse(timestamp(a)), y = JsDate.parse(timestamp(b));
        if (Double.isNaN(x) != Double.isNaN(y)) return Double.isNaN(x) ? 1 : -1;
        if (x < y) return oldestFirst ? -1 : 1;
        if (x > y) return oldestFirst ? 1 : -1;
        return str(a, "issue_id").compareTo(str(b, "issue_id"));
    }
    private boolean matches(JSONObject issue) {
        for (String group : GROUPS) {
            Set<String> wanted = selected.get(group);
            if (wanted != null && !wanted.isEmpty() && Collections.disjoint(wanted, tags(issue, group))) return false;
        }
        return true;
    }
    boolean active() {
        for (Set<String> values : selected.values()) if (!values.isEmpty()) return true;
        return false;
    }
    private static String chipKey(String group, String value) {
        return group + "\u0000" + value;
    }
    private static void hydrateDeferredMarkdown(HTMLElement row) {
        elemental2.dom.NodeList<elemental2.dom.Element> nodes = row.querySelectorAll("[data-raw-md]:not([data-md-rendered='1'])");
        for (int i = 0; i < nodes.length; i++) {
            elemental2.dom.Element el = nodes.item(i);
            if (el == null) continue;
            String raw = el.getAttribute("data-raw-md");
            el.setAttribute("data-md-rendered", "1");
            if (raw != null && !raw.isEmpty()) {
                renderMarkdown(el, raw);
            }
        }
    }

    private static void setChipSelected(HTMLElement chip, boolean on) {
        jsinterop.base.Js.asPropertyMap(chip).set("selected", on);
        if (on) chip.setAttribute("selected", "");
        else chip.removeAttribute("selected");
        chip.setAttribute("aria-pressed", on ? "true" : "false");
        if (on) chip.classList.add("is-selected");
        else chip.classList.remove("is-selected");
    }
    void bind(HTMLElement controls, HTMLElement list, List<JSONObject> issues, Map<String, HTMLElement> rows, Set<String> checked) {
        bind(null, controls, list, null, issues, rows, checked, null);
    }
    void bind(HTMLElement controls, HTMLElement list, List<JSONObject> issues, Map<String, HTMLElement> rows, Set<String> checked, Runnable onSelectionChange) {
        bind(null, controls, list, null, issues, rows, checked, onSelectionChange);
    }
    void bind(Cases host, HTMLElement controls, HTMLElement list, HTMLElement paginationSlot, List<JSONObject> issues, Map<String, HTMLElement> rows, Set<String> checked, Runnable onSelectionChange) {
        Map<String, List<HTMLElement>> chipButtonsByKey = new HashMap<>();

        HTMLElement toolbar = add(controls, "div", "");
        toolbar.className = "issue-filter-toolbar";

        HTMLElement searchField = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        searchField.id = "issue-triage-search";
        searchField.className = "issue-triage-search";
        searchField.setAttribute("type", "search");
        searchField.setAttribute("label", Labels.t("cases.issueSearchLabel", "이슈 검색"));
        searchField.setAttribute("placeholder", Labels.t("cases.issueSearchPlaceholder", "ID · 제목 · 본문 검색..."));
        Icons.slot(searchField, "leading-icon", Icons.MAGNIFYING_GLASS);
        if (host != null && host.issueSearchQuery != null && !host.issueSearchQuery.isEmpty()) {
            setFieldValue(searchField, host.issueSearchQuery);
        }
        toolbar.appendChild(searchField);

        HTMLElement sort = add(toolbar, "md-outlined-select", "");
        sort.className = "issue-filter-sort";
        sort.setAttribute("label", label("sort"));
        Cases.appendSelectOption(sort, "new", label("newest"), !oldestFirst);
        Cases.appendSelectOption(sort, "old", label("oldest"), oldestFirst);

        HTMLElement toolbarActions = add(toolbar, "div", "");
        toolbarActions.className = "issue-toolbar-actions";

        HTMLElement unassignedBtn = add(toolbarActions, "md-filter-chip", "");
        unassignedBtn.id = "issue-filter-unassigned";
        unassignedBtn.setAttribute("label", Labels.t("cases.issueFilterUnassigned", "미연결 이슈만"));
        unassignedBtn.className = "issue-toolbar-chip";
        setChipSelected(unassignedBtn, host != null && host.issueUnassignedOnly);

        HTMLElement compactBtn = add(toolbarActions, "md-filter-chip", "");
        compactBtn.id = "issue-toggle-compact";
        compactBtn.setAttribute("label", Labels.t("cases.issueToggleCompact", "컴팩트 보기"));
        compactBtn.className = "issue-toolbar-chip";
        setChipSelected(compactBtn, host != null && host.issueCompactView);

        HTMLElement selectPageBtn = add(toolbarActions, "md-outlined-button", Labels.t("cases.issueSelectPage", "현재 페이지 전체 선택"));
        selectPageBtn.id = "issue-select-page-btn";
        selectPageBtn.className = "issue-toolbar-chip issue-select-page-btn";

        HTMLElement count = add(toolbarActions, "small", "");
        count.className = "issue-filter-count";
        count.setAttribute("data-tone", "neutral");

        HTMLElement activeBar = add(controls, "md-chip-set", "");
        activeBar.className = "issue-active-filters";
        activeBar.setAttribute("hidden", "");

        HTMLDetailsElement filters = (HTMLDetailsElement) add(controls, "details", "");
        filters.className = "issue-filter-drawer";
        if (filtersOpen) filters.open = true;
        filters.addEventListener("toggle", evt -> filtersOpen = filters.open);
        add(filters, "summary", label("filters"));

        HTMLElement drawerBody = add(filters, "div", "");
        drawerBody.className = "issue-filter-groups";

        final List<JSONObject> currentPageIssues = new ArrayList<>();
        final java.util.function.Consumer<Boolean>[] applyRef = new java.util.function.Consumer[]{null};

        Runnable syncCompactClass = () -> {
            boolean compact = host != null && host.issueCompactView;
            if (compact) list.classList.add("is-compact");
            else list.classList.remove("is-compact");
            setChipSelected(compactBtn, compact);
        };
        syncCompactClass.run();

        Runnable syncSelectPageBtn = () -> {
            int selectableOnPage = 0;
            int selectedOnPage = 0;
            for (JSONObject iss : currentPageIssues) {
                if (IssueTriagePanel.isFinalizedIssueStatus(iss)) continue;
                selectableOnPage++;
                if (checked.contains(str(iss, "issue_id"))) selectedOnPage++;
            }
            if (selectableOnPage == 0) {
                selectPageBtn.setAttribute("disabled", "");
                selectPageBtn.textContent = Labels.t("cases.issueSelectPage", "현재 페이지 전체 선택");
            } else {
                selectPageBtn.removeAttribute("disabled");
                boolean allSelected = selectedOnPage == selectableOnPage;
                selectPageBtn.textContent = allSelected
                        ? Labels.t("cases.issueUnselectPage", "현재 페이지 선택 해제")
                        : Labels.t("cases.issueSelectPage", "현재 페이지 전체 선택");
                if (allSelected) selectPageBtn.classList.add("is-active");
                else selectPageBtn.classList.remove("is-active");
            }
        };

        java.util.function.BiConsumer<String, String> toggleFilter = (group, value) -> {
            Set<String> wanted = selected.computeIfAbsent(group, k -> new LinkedHashSet<>());
            if (wanted.contains(value)) wanted.remove(value);
            else wanted.add(value);
            if (host != null) host.issuePage = 0;
            if (applyRef[0] != null) applyRef[0].accept(true);
        };

        java.util.function.Consumer<Boolean> apply = (animatePage) -> {
            issues.sort(this::compare);
            String query = (host != null && host.issueSearchQuery != null) ? host.issueSearchQuery.trim().toLowerCase() : "";
            boolean unassignedOnly = host != null && host.issueUnassignedOnly;
            List<JSONObject> matched = new ArrayList<>();
            for (JSONObject issue : issues) {
                if (!matches(issue)) continue;
                if (unassignedOnly && !str(issue, "active_case_id").isEmpty()) continue;
                if (!query.isEmpty()) {
                    String hay = (str(issue, "issue_id") + " " + str(issue, "title") + " "
                            + str(issue, "body") + " " + str(issue, "external_ref")).toLowerCase();
                    if (!hay.contains(query)) continue;
                }
                matched.add(issue);
            }

            int pageSize = (host != null && host.issuePageSize > 0) ? host.issuePageSize : 10;
            int totalMatched = matched.size();
            int totalPages = Math.max(1, (totalMatched + pageSize - 1) / pageSize);
            int curPage = host != null ? host.issuePage : 0;
            if (curPage >= totalPages) curPage = totalPages - 1;
            if (curPage < 0) curPage = 0;
            if (host != null) host.issuePage = curPage;

            int startIdx = curPage * pageSize;
            int endIdx = Math.min(totalMatched, startIdx + pageSize);
            Set<String> pageIds = new HashSet<>();
            currentPageIssues.clear();
            for (int i = startIdx; i < endIdx; i++) {
                JSONObject iss = matched.get(i);
                currentPageIssues.add(iss);
                pageIds.add(str(iss, "issue_id"));
            }

            for (JSONObject issue : issues) {
                String id = str(issue, "issue_id");
                HTMLElement row = rows.get(id);
                boolean show = pageIds.contains(id);
                row.style.display = show ? "" : "none";
                if (show) {
                    elemental2.dom.Element box = row.querySelector(".issue-triage-cb");
                    if (box != null) setChecked(box, checked.contains(id));
                    hydrateDeferredMarkdown(row);
                }
                list.appendChild(row);
            }
            if (Boolean.TRUE.equals(animatePage)) {
                list.classList.remove("is-page-entering");
                DomGlobal.requestAnimationFrame(ts -> list.classList.add("is-page-entering"));
            }
            count.textContent = totalMatched + " / " + issues.size();
            syncSelectPageBtn.run();

            if (paginationSlot != null) {
                paginationSlot.textContent = "";
                if (totalMatched > 0) {
                    HTMLElement bar = add(paginationSlot, "div", "");
                    bar.className = "issue-pagination-bar";

                    HTMLElement nav = add(bar, "div", "");
                    nav.className = "issue-pagination-nav";

                    HTMLElement prevBtn = add(nav, "md-outlined-button", Labels.t("cases.issuePagePrev", "이전"));
                    prevBtn.id = "issue-page-prev";
                    prevBtn.className = "issue-page-btn";
                    if (curPage <= 0) prevBtn.setAttribute("disabled", "");
                    prevBtn.addEventListener("click", evt -> {
                        if (host != null && host.issuePage > 0) {
                            host.issuePage--;
                            if (applyRef[0] != null) applyRef[0].accept(true);
                        }
                    });

                    HTMLElement info = add(nav, "span",
                            (curPage + 1) + " / " + totalPages + " " + Labels.t("cases.issuePageLabel", "페이지")
                                    + " · " + Labels.t("cases.issuePageTotal", "총 ") + totalMatched + Labels.t("cases.s005", "건"));
                    info.className = "issue-pagination-info";

                    HTMLElement nextBtn = add(nav, "md-outlined-button", Labels.t("cases.issuePageNext", "다음"));
                    nextBtn.id = "issue-page-next";
                    nextBtn.className = "issue-page-btn";
                    if (curPage + 1 >= totalPages) nextBtn.setAttribute("disabled", "");
                    nextBtn.addEventListener("click", evt -> {
                        if (host != null && host.issuePage + 1 < totalPages) {
                            host.issuePage++;
                            if (applyRef[0] != null) applyRef[0].accept(true);
                        }
                    });

                    HTMLElement sizeWrap = add(bar, "div", "");
                    sizeWrap.className = "issue-page-sizes";
                    add(sizeWrap, "span", Labels.t("cases.issuePageSizeLabel", "표시")).className = "issue-page-size-label";
                    for (int sz : new int[]{10, 20, 50}) {
                        final int chosenSize = sz;
                        HTMLElement szBtn = add(sizeWrap, "md-filter-chip", "");
                        szBtn.setAttribute("label", sz + Labels.t("cases.s005", "건"));
                        szBtn.className = "issue-page-size-chip" + (pageSize == sz ? " is-active" : "");
                        setChipSelected(szBtn, pageSize == sz);
                        szBtn.addEventListener("click", evt -> {
                            if (host != null && host.issuePageSize != chosenSize) {
                                host.issuePageSize = chosenSize;
                                host.issuePage = 0;
                                if (applyRef[0] != null) applyRef[0].accept(true);
                            }
                        });
                    }
                }
            }

            // Sync toggle state on every filter chip and issue tag chip
            for (Map.Entry<String, List<HTMLElement>> entry : chipButtonsByKey.entrySet()) {
                int sep = entry.getKey().indexOf('\u0000');
                String g = entry.getKey().substring(0, sep);
                String v = entry.getKey().substring(sep + 1);
                Set<String> wanted = selected.get(g);
                boolean on = wanted != null && wanted.contains(v);
                for (HTMLElement btn : entry.getValue()) {
                    setChipSelected(btn, on);
                }
            }

            // Render active filter bar
            activeBar.textContent = "";
            boolean anyActive = false;
            for (String group : GROUPS) {
                Set<String> wanted = selected.get(group);
                if (wanted == null || wanted.isEmpty()) continue;
                for (String val : new ArrayList<>(wanted)) {
                    anyActive = true;
                    HTMLElement pill = add(activeBar, "md-filter-chip", "");
                    pill.setAttribute("label", display(group, val) + " \u00d7");
                    pill.className = "issue-tag-chip issue-active-chip is-selected";
                    pill.setAttribute("data-tag-group", group);
                    pill.setAttribute("data-tag-tone", toneFor(group, val));
                    pill.title = label(group) + ": " + display(group, val);
                    setChipSelected(pill, true);
                    pill.addEventListener("click", evt -> toggleFilter.accept(group, val));
                }
            }
            if (anyActive) {
                HTMLElement clearBtn = add(activeBar, "md-text-button", Labels.t("cases.issueTag.clearFilters", "필터 초기화"));
                clearBtn.className = "issue-filter-clear";
                clearBtn.addEventListener("click", evt -> {
                    for (Set<String> s : selected.values()) s.clear();
                    if (host != null) host.issuePage = 0;
                    if (applyRef[0] != null) applyRef[0].accept(true);
                });
                activeBar.removeAttribute("hidden");
            } else {
                activeBar.setAttribute("hidden", "");
            }
        };
        applyRef[0] = apply;

        SubscriptionBag filterBag = SubscriptionBag.forCurrentPage();
        BehaviorSubject<Boolean> unassignedOnly$ = BehaviorSubject.behavior(host != null && host.issueUnassignedOnly);
        BehaviorSubject<Boolean> compactView$ = BehaviorSubject.behavior(host != null && host.issueCompactView);
        BehaviorSubject<String> sortOrder$ = BehaviorSubject.behavior(oldestFirst ? "old" : "new");

        filterBag.add(RxBindings.searchInput(searchField, 140).subscribe(q -> {
            if (host != null) {
                host.issueSearchQuery = q;
                host.issuePage = 0;
            }
            apply.accept(false);
        }));
        filterBag.add(unassignedOnly$.skip(1).subscribe(on -> {
            boolean flag = Boolean.TRUE.equals(on);
            if (host != null) {
                host.issueUnassignedOnly = flag;
                host.issuePage = 0;
            }
            setChipSelected(unassignedBtn, flag);
            apply.accept(true);
        }));
        filterBag.add(compactView$.skip(1).subscribe(on -> {
            if (host != null) {
                host.issueCompactView = Boolean.TRUE.equals(on);
            }
            syncCompactClass.run();
        }));
        filterBag.add(sortOrder$.skip(1).subscribe(order -> {
            oldestFirst = "old".equals(order);
            if (host != null) host.issuePage = 0;
            apply.accept(true);
        }));

        unassignedBtn.addEventListener("click", evt -> unassignedOnly$.next(!Boolean.TRUE.equals(unassignedOnly$.getValue())));
        compactBtn.addEventListener("click", evt -> compactView$.next(!Boolean.TRUE.equals(compactView$.getValue())));
        selectPageBtn.addEventListener("click", evt -> {
            List<String> selectable = new ArrayList<>();
            boolean allSelected = true;
            for (JSONObject iss : currentPageIssues) {
                if (IssueTriagePanel.isFinalizedIssueStatus(iss)) continue;
                String id = str(iss, "issue_id");
                selectable.add(id);
                if (!checked.contains(id)) allSelected = false;
            }
            if (selectable.isEmpty()) return;
            for (String id : selectable) {
                if (allSelected) checked.remove(id);
                else checked.add(id);
                HTMLElement row = rows.get(id);
                if (row != null) {
                    elemental2.dom.Element box = row.querySelector(".issue-triage-cb");
                    if (box != null) setChecked(box, !allSelected);
                }
            }
            syncSelectPageBtn.run();
            if (onSelectionChange != null) onSelectionChange.run();
        });

        sort.addEventListener("change", e -> sortOrder$.next(fieldValue(sort)));

        for (String group : GROUPS) {
            Set<String> choices = new TreeSet<>();
            for (JSONObject issue : issues) choices.addAll(tags(issue, group));
            Set<String> wanted = selected.computeIfAbsent(group, k -> new LinkedHashSet<>());
            wanted.retainAll(choices);
            if (choices.isEmpty()) continue;
            HTMLElement section = add(drawerBody, "fieldset", "");
            section.className = "issue-filter-group";
            add(section, "legend", label(group));
            HTMLElement chipWrap = add(section, "md-chip-set", "");
            chipWrap.className = "issue-filter-chips";
            for (String choice : choices) {
                HTMLElement chip = add(chipWrap, "md-filter-chip", "");
                chip.setAttribute("label", display(group, choice));
                chip.className = "issue-tag-chip issue-filter-chip";
                chip.setAttribute("data-tag-group", group);
                chip.setAttribute("data-tag-value", choice);
                chip.setAttribute("data-tag-tone", toneFor(group, choice));
                chip.title = label(group);
                setChipSelected(chip, wanted.contains(choice));
                chipButtonsByKey.computeIfAbsent(chipKey(group, choice), k -> new ArrayList<>()).add(chip);
                chip.addEventListener("click", evt -> toggleFilter.accept(group, choice));
            }
        }

        for (JSONObject issue : issues) {
            HTMLElement row = rows.get(str(issue, "issue_id"));
            HTMLElement meta = (HTMLElement) row.querySelector(".issue-triage-head");
            String stamp = timestamp(issue);
            if (!Double.isNaN(JsDate.parse(stamp))) {
                boolean imported = str(issue, "source_created_at").isEmpty() && !str(issue, "external_ref").isEmpty();
                HTMLElement time = add(meta, "time", label(imported ? "imported" : "posted") + " " + new JsDate(stamp).toLocaleString());
                time.setAttribute("datetime", stamp);
            }
            HTMLElement chips = add(meta, "md-chip-set", "");
            chips.className = "issue-tags";
            boolean hasOtherChips = false;
            for (String group : GROUPS) {
                for (String value : tags(issue, group)) {
                    if (!("handling".equals(group) && "unclassified".equals(value))) {
                        hasOtherChips = true;
                        break;
                    }
                }
                if (hasOtherChips) break;
            }
            for (String group : GROUPS) {
                for (String value : tags(issue, group)) {
                    if (hasOtherChips && "handling".equals(group) && "unclassified".equals(value)) continue;
                    HTMLElement chip = add(chips, "md-filter-chip", "");
                    chip.setAttribute("label", display(group, value));
                    chip.className = "issue-tag-chip";
                    chip.setAttribute("data-tag-group", group);
                    chip.setAttribute("data-tag-tone", toneFor(group, value));
                    chip.title = label(group);
                    chipButtonsByKey.computeIfAbsent(chipKey(group, value), k -> new ArrayList<>()).add(chip);
                    chip.addEventListener("click", evt -> toggleFilter.accept(group, value));
                }
            }
        }
        apply.accept(false);
    }
}
