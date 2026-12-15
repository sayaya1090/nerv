package dev.sayaya.nerv.cases;

import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.components.Labels;
import elemental2.core.JsDate;
import elemental2.dom.HTMLElement;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLInputElement;
import java.util.*;
import static dev.sayaya.nerv.components.View.*;

final class IssueFilters {
    private static final String[] GROUPS = {"handling","source_repo","target_repos","features","error_codes","attachments","labels","source_connector"};
    private final Map<String, Set<String>> selected = new LinkedHashMap<>();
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
    private static void setChipSelected(HTMLElement chip, boolean on) {
        jsinterop.base.Js.asPropertyMap(chip).set("selected", on);
        if (on) chip.setAttribute("selected", "");
        else chip.removeAttribute("selected");
        chip.setAttribute("aria-pressed", on ? "true" : "false");
        if (on) chip.classList.add("is-selected");
        else chip.classList.remove("is-selected");
    }
    void bind(HTMLElement controls, HTMLElement list, List<JSONObject> issues, Map<String, HTMLElement> rows, Set<String> checked) {
        bind(controls, list, issues, rows, checked, null);
    }
    void bind(HTMLElement controls, HTMLElement list, List<JSONObject> issues, Map<String, HTMLElement> rows, Set<String> checked, Runnable onSelectionChange) {
        Map<String, List<HTMLElement>> chipButtonsByKey = new HashMap<>();

        HTMLElement toolbar = add(controls, "div", "");
        toolbar.className = "issue-filter-toolbar";

        HTMLElement sort = add(toolbar, "md-outlined-select", "");
        sort.className = "issue-filter-sort";
        sort.setAttribute("label", label("sort"));
        Cases.appendSelectOption(sort, "new", label("newest"), !oldestFirst);
        Cases.appendSelectOption(sort, "old", label("oldest"), oldestFirst);

        HTMLElement count = add(toolbar, "small", "");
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

        final Runnable[] applyRef = new Runnable[]{null};
        java.util.function.BiConsumer<String, String> toggleFilter = (group, value) -> {
            Set<String> wanted = selected.computeIfAbsent(group, k -> new LinkedHashSet<>());
            if (wanted.contains(value)) wanted.remove(value);
            else wanted.add(value);
            if (applyRef[0] != null) applyRef[0].run();
        };

        Runnable apply = () -> {
            issues.sort(this::compare);
            int visible = 0;
            boolean selectionChanged = false;
            for (JSONObject issue : issues) {
                String id = str(issue, "issue_id");
                HTMLElement row = rows.get(id);
                boolean show = matches(issue);
                row.style.display = show ? "" : "none";
                if (show) visible++;
                else if (checked.remove(id)) {
                    selectionChanged = true;
                    elemental2.dom.Element box = row.querySelector(".issue-triage-cb");
                    if (box != null) setChecked(box, false);
                }
                list.appendChild(row);
            }
            if (selectionChanged && onSelectionChange != null) onSelectionChange.run();
            count.textContent = visible + " / " + issues.size();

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
                    if (applyRef[0] != null) applyRef[0].run();
                });
                activeBar.removeAttribute("hidden");
            } else {
                activeBar.setAttribute("hidden", "");
            }
        };
        applyRef[0] = apply;

        sort.addEventListener("change", e -> {
            oldestFirst = "old".equals(fieldValue(sort));
            apply.run();
        });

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
        apply.run();
    }
}
