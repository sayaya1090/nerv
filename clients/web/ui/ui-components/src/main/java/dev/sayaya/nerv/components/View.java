package dev.sayaya.nerv.components;

import com.google.gwt.json.client.*;
import elemental2.dom.*;
import jsinterop.base.Js;
import java.util.ArrayList;
import java.util.List;
import java.util.function.Consumer;

public class View {
    private static final String SVG_NS = "http://www.w3.org/2000/svg";

    public static final class CaseStepItem {
        public final String stepId;
        public final String title;
        public final String status;
        public final String detail;
        public JSONArray todos;
        public final String completion;
        public final String session;
        public final String assignedSeat;

        public CaseStepItem(String stepId, String title, String status, String detail) {
            this(stepId, title, status, detail, "", "", "");
        }

        public CaseStepItem(String stepId, String title, String status, String detail, String assignedSeat, String completion, String session) {
            this.completion = completion;
            this.session = session;
            this.stepId = stepId == null ? "" : stepId;
            this.title = title == null ? "" : title;
            this.status = status == null ? "pending" : status;
            this.detail = detail == null ? "" : detail;
            this.assignedSeat = assignedSeat == null ? "" : assignedSeat.trim();
        }
    }

    public static final class CasePipelineRow {
        public final String caseId;
        public final String goal;
        public final String state;
        public final String stateLabel;
        public final String assignedSeat;
        public final boolean activeRun;
        public final List<CaseStepItem> steps;
        public final Runnable onClick;

        public CasePipelineRow(
                String caseId,
                String goal,
                String state,
                String stateLabel,
                String assignedSeat,
                boolean activeRun,
                List<CaseStepItem> steps,
                Runnable onClick
        ) {
            this.caseId = caseId == null ? "" : caseId;
            this.goal = goal == null ? "" : goal;
            this.state = state == null ? "" : state;
            this.stateLabel = stateLabel == null ? "" : stateLabel;
            this.assignedSeat = assignedSeat == null ? "" : assignedSeat;
            this.activeRun = activeRun;
            this.steps = steps == null ? new ArrayList<>() : steps;
            this.onClick = onClick;
        }
    }

    private static HTMLElement panelRoot;

    public static HTMLElement root() {
        return panelRoot == null ? (HTMLElement) DomGlobal.document.getElementById("nerv-view") : panelRoot;
    }

    public static HTMLElement panel(String key, Runnable draw, Object... inputs) {
        return panelAt(root(), key, draw, inputs);
    }

    public static HTMLElement panel(String key, Consumer<HTMLElement> draw, Object... inputs) {
        return panelAt(root(), key, draw, inputs);
    }

    public static HTMLElement panelAt(HTMLElement parent, String key, Runnable draw, Object... inputs) {
        return panelAt(parent, key, (Consumer<HTMLElement>) (staging -> {
            if (draw != null) draw.run();
        }), inputs);
    }

    public static HTMLElement panelAt(HTMLElement parent, String key, Consumer<HTMLElement> draw, Object... inputs) {
        JSONArray signature = new JSONArray();
        for (int i = 0; i < inputs.length; i++) {
            signature.set(i, inputs[i] == null ? JSONNull.getInstance() : new JSONString(inputs[i].toString()));
        }
        HTMLElement mounted = dev.sayaya.nerv.bridge.Host.renderPanel(parent, key, signature.toString(), staging -> {
            HTMLElement prev = panelRoot;
            panelRoot = staging;
            try {
                if (draw != null) draw.accept(staging);
            } finally {
                panelRoot = prev;
            }
        });
        if (mounted != null && key != null && !key.isEmpty()) {
            mounted.setAttribute("data-panel-key", key);
        }
        return mounted;
    }

    public static JSONObject fields(JSONObject source, String... keys) {
        JSONObject result = new JSONObject();
        if (source == null) return result;
        for (String key : keys) if (source.get(key) != null) result.put(key, source.get(key));
        return result;
    }

    /**
     * Returns true for volatile polling/heartbeat/cache timestamp keys that should not
     * invalidate {@link #panel}/{@link #panelAt} DOM caches when visual content is unchanged.
     */
    public static boolean isVolatileTimestampKey(String key) {
        if (key == null) return false;
        switch (key) {
            case "updated_at":
            case "checked_at":
            case "observed_at":
            case "fetched_at":
            case "last_checked_at":
            case "refreshed_at":
            case "last_heartbeat":
            case "last_seen":
            case "synced_at":
            case "last_sync_at":
            case "last_run_at":
            case "at":
                return true;
            default:
                return false;
        }
    }

    /**
     * Recursively strips volatile timestamp fields from a JSON value so panel cache keys
     * stay stable across periodic/SSE refreshes when rendered data has not changed.
     */
    public static JSONValue stripVolatileTimestamps(JSONValue value) {
        return stripVolatileFields(value);
    }

    /**
     * Recursively strips volatile timestamp fields plus any caller-specified extra keys.
     */
    public static JSONValue stripVolatileFields(JSONValue value, String... extraKeys) {
        if (value == null) return JSONNull.getInstance();
        JSONObject obj = value.isObject();
        if (obj != null) {
            JSONObject out = new JSONObject();
            for (String k : obj.keySet()) {
                if (isVolatileTimestampKey(k) || matchesExtraKey(k, extraKeys)) continue;
                out.put(k, stripVolatileFields(obj.get(k), extraKeys));
            }
            return out;
        }
        JSONArray arr = value.isArray();
        if (arr != null) {
            JSONArray out = new JSONArray();
            for (int i = 0; i < arr.size(); i++) {
                out.set(i, stripVolatileFields(arr.get(i), extraKeys));
            }
            return out;
        }
        return value;
    }

    private static boolean matchesExtraKey(String key, String[] extraKeys) {
        if (key == null || extraKeys == null) return false;
        for (String extra : extraKeys) {
            if (key.equals(extra)) return true;
        }
        return false;
    }

    /**
     * Picks the named fields from {@code source} and recursively strips volatile timestamp keys.
     */
    public static JSONObject stableFields(JSONObject source, String... keys) {
        JSONValue stripped = stripVolatileTimestamps(fields(source, keys));
        return stripped != null && stripped.isObject() != null ? stripped.isObject() : new JSONObject();
    }

    public static HTMLElement add(Element parent, String tag, String text) {
        HTMLElement e = (HTMLElement) DomGlobal.document.createElement(tag);
        e.textContent = text;
        parent.appendChild(e);
        return e;
    }

    public static JSONObject parse(String source) { return JSONParser.parseStrict(source).isObject(); }

    public static String str(JSONObject obj, String key) {
        JSONValue v = obj == null ? null : obj.get(key);
        if (v == null || v.isNull() != null) return "";
        return v.isString() == null ? v.toString() : v.isString().stringValue();
    }

    public static String seatDisplayName(JSONObject seat) {
        String label = str(seat, "display_name").trim();
        return label.isEmpty() ? str(seat, "seat_id") : label;
    }

    public static String seatDisplayName(JSONObject payload, String id) {
        if (id.isEmpty() || payload == null) return id;
        String label = str(obj(payload, "seat_names"), id).trim();
        if (!label.isEmpty()) return label;
        for (JSONValue value : values(payload, "seats")) {
            JSONObject seat = value.isObject();
            if (id.equals(str(seat, "seat_id"))) return seatDisplayName(seat);
        }
        return id;
    }

    public static double num(JSONObject obj, String key) {
        JSONValue v = obj == null ? null : obj.get(key);
        if (v == null || v.isNumber() == null) return 0;
        return v.isNumber().doubleValue();
    }

    public static boolean bool(JSONObject obj, String key) {
        JSONValue v = obj == null ? null : obj.get(key);
        if (v == null || v.isBoolean() == null) return false;
        return v.isBoolean().booleanValue();
    }

    public static JSONObject obj(JSONObject parent, String key) {
        if (parent == null) return null;
        JSONValue value = parent.get(key);
        return value == null ? null : value.isObject();
    }

    public static List<JSONValue> values(JSONObject parent, String key) {
        List<JSONValue> result = new ArrayList<>();
        if (parent == null) return result;
        JSONValue v = parent.get(key);
        if (v == null) return result;
        JSONArray a = v.isArray();
        if (a != null) for (int i = 0; i < a.size(); i++) result.add(a.get(i));
        JSONObject o = v.isObject();
        if (o != null) for (String k : o.keySet()) result.add(o.get(k));
        return result;
    }

    public static HTMLElement card(String id, String title, String status) {
        return cardIn(root(), id, title, status, "");
    }

    public static HTMLElement cardIn(Element parent, String id, String title, String status, String tone) {
        HTMLElement c = add(parent, "md-outlined-card", "");
        c.className = parent != root() ? "nerv-card kcard" : "nerv-card";
        if (id != null && !id.isEmpty()) c.setAttribute("data-card-id", id);
        HTMLElement line = add(c, "header", "");
        add(line, "code", id);
        if (!status.isEmpty()) {
            HTMLElement badge = add(line, "small", status);
            if (tone != null && !tone.isEmpty()) badge.setAttribute("data-tone", tone);
        }
        add(c, "h2", title);
        return c;
    }

    public static HTMLElement subCardIn(Element parent, String id, String title, String status, String tone) {
        HTMLElement c = add(parent, "md-filled-card", "");
        c.className = "kcard subcard";
        if (id != null && !id.isEmpty()) c.setAttribute("data-card-id", id);
        HTMLElement line = add(c, "header", "");
        add(line, "code", id);
        if (!status.isEmpty()) {
            HTMLElement badge = add(line, "small", status);
            if (tone != null && !tone.isEmpty()) badge.setAttribute("data-tone", tone);
        }
        add(c, "h3", title);
        return c;
    }

    public static HTMLElement kanbanBoard(Element parent, String eyebrow, String heading, String subtitle, String extraClass) {
        HTMLElement section = add(parent, "section", "");
        section.className = "kanban-board" + (extraClass == null || extraClass.isEmpty() ? "" : " " + extraClass);
        HTMLElement head = add(section, "header", "");
        head.className = "panel-head";
        HTMLElement titles = add(head, "div", "");
        if (eyebrow != null && !eyebrow.isEmpty()) {
            HTMLElement eb = add(titles, "p", eyebrow);
            eb.className = "eyebrow";
        }
        add(titles, "h3", heading);
        if (subtitle != null && !subtitle.isEmpty()) {
            HTMLElement sub = add(head, "span", subtitle);
            sub.className = "panel-sub";
        }
        HTMLElement lanes = add(section, "div", "");
        lanes.className = "lanes";
        return lanes;
    }

    public static HTMLElement kanbanLane(HTMLElement lanesContainer, String title, String tone) {
        return kanbanLaneWithIcon(lanesContainer, title, tone, null);
    }

    public static HTMLElement kanbanLaneWithIcon(HTMLElement lanesContainer, String title, String tone, Icons.Icon icon) {
        HTMLElement lane = add(lanesContainer, "div", "");
        lane.className = "lane";
        if (tone != null && !tone.isEmpty()) lane.setAttribute("data-tone", tone);
        HTMLElement head = add(lane, "div", "");
        head.className = "lane-head";
        HTMLElement headLeft = add(head, "div", "");
        headLeft.className = "lane-head-left";
        HTMLElement name = add(headLeft, "span", "");
        name.className = "lane-title";
        if (icon != null) Icons.inline(name, icon);
        add(name, "span", title);
        HTMLElement count = add(headLeft, "b", "0");
        count.className = "lane-count";
        HTMLElement emptyInline = add(headLeft, "span", Labels.t("view.s001", "해당 단계 항목 없음"));
        emptyInline.className = "lane-empty-inline";
        emptyInline.setAttribute("hidden", "");

        HTMLElement controls = add(head, "div", "");
        controls.className = "lane-carousel-controls";
        controls.setAttribute("role", "group");
        controls.setAttribute("aria-label", Labels.t("view.laneCarousel.controls", "카드 캐러셀 이동"));
        controls.setAttribute("hidden", "");
        HTMLElement range = add(controls, "span", "");
        range.className = "lane-carousel-range";
        HTMLElement prev = add(controls, "button", "‹");
        prev.setAttribute("type", "button");
        prev.className = "lane-carousel-btn lane-carousel-prev";
        prev.setAttribute("aria-label", Labels.t("view.laneCarousel.prev", "이전 카드"));
        HTMLElement next = add(controls, "button", "›");
        next.setAttribute("type", "button");
        next.className = "lane-carousel-btn lane-carousel-next";
        next.setAttribute("aria-label", Labels.t("view.laneCarousel.next", "다음 카드"));

        HTMLElement body = add(lane, "div", "");
        body.className = "lane-body";
        body.setAttribute("role", "region");
        body.setAttribute("tabindex", "0");
        body.setAttribute("aria-label", title);
        return body;
    }

    public static void finishKanban(HTMLElement lanesContainer) {
        finishKanban(lanesContainer, null, -1);
    }

    public static void finishKanban(HTMLElement lanesContainer, int[] counts) {
        finishKanban(lanesContainer, counts, -1);
    }

    public static void finishKanban(HTMLElement lanesContainer, int[] counts, int defaultLaneIndex) {
        NodeList<Element> laneEls = lanesContainer.querySelectorAll(":scope > .lane");
        for (int i = 0; i < laneEls.getLength(); i++) {
            Element lane = laneEls.getAt(i);
            Element body = lane.querySelector(":scope > .lane-body");
            Element count = lane.querySelector(":scope > .lane-head .lane-count");
            if (body == null) continue;
            int n = counts == null ? body.childElementCount : counts[i];
            if (count != null) count.textContent = String.valueOf(n);
            lane.setAttribute("data-empty", n == 0 ? "true" : "false");
            if (n == 0) {
                lane.classList.add("is-empty");
                Element inlineEmpty = lane.querySelector(":scope > .lane-head .lane-empty-inline");
                if (inlineEmpty != null) inlineEmpty.removeAttribute("hidden");
                if (body.querySelector(".lane-empty") == null) {
                    HTMLElement empty = add(body, "p", Labels.t("view.s001", "해당 단계 항목 없음"));
                    empty.className = "lane-empty";
                }
            } else {
                lane.classList.remove("is-empty");
                Element inlineEmpty = lane.querySelector(":scope > .lane-head .lane-empty-inline");
                if (inlineEmpty != null) inlineEmpty.setAttribute("hidden", "");
            }
        }
        LaneCarousel.enhance(lanesContainer);
    }

    public static void updateBoardCounts(HTMLElement board, HTMLElement[] lanes, int[] counts, String subtitle) {
        setTextIfChanged(board.querySelector(".panel-sub"), subtitle);
        for (int i = 0; i < counts.length; i++) {
            String count = String.valueOf(counts[i]);
            Element laneEl = lanes[i].parentElement;
            if (laneEl != null) {
                setTextIfChanged(laneEl.querySelector(".lane-count"), count);
                laneEl.setAttribute("data-empty", counts[i] == 0 ? "true" : "false");
                if (counts[i] == 0) laneEl.classList.add("is-empty");
                else laneEl.classList.remove("is-empty");
                Element inlineEmpty = laneEl.querySelector(".lane-empty-inline");
                if (inlineEmpty != null) {
                    if (counts[i] == 0) inlineEmpty.removeAttribute("hidden");
                    else inlineEmpty.setAttribute("hidden", "");
                }
            }
            Element empty = lanes[i].querySelector(".lane-empty");
            if (counts[i] == 0 && empty == null) {
                HTMLElement emptyEl = add(lanes[i], "p", Labels.t("view.s001", "해당 단계 항목 없음"));
                emptyEl.className = "lane-empty nerv-empty-entering";
                DomGlobal.setTimeout(args -> emptyEl.classList.remove("nerv-empty-entering"), 240);
            }
            if (counts[i] > 0 && empty != null) lanes[i].removeChild(empty);
        }
        Element lanesContainer = board.querySelector(":scope > .lanes");
        if (lanesContainer instanceof HTMLElement) {
            LaneCarousel.syncAll((HTMLElement) lanesContainer);
        }
    }

    public static void setTextIfChanged(Element element, String text) {
        if (element != null && !text.equals(element.textContent)) element.textContent = text;
    }

    public static void syncKanbanCarousel(HTMLElement lanesContainer) {
        if (lanesContainer == null) return;
        LaneCarousel.syncAll(lanesContainer);
    }

    public static void makeCardTitleClickable(HTMLElement cardEl, Runnable onOpen) {
        if (cardEl == null || onOpen == null) return;
        Element h2 = cardEl.querySelector("h2");
        if (h2 != null) {
            h2.className = "card-link-title";
            h2.setAttribute("role", "link");
            h2.setAttribute("tabindex", "0");
            h2.addEventListener("click", evt -> onOpen.run());
            h2.addEventListener("keydown", evt -> {
                KeyboardEvent ke = Js.uncheckedCast(evt);
                if ("Enter".equals(ke.key) || " ".equals(ke.key)) {
                    evt.preventDefault();
                    onOpen.run();
                }
            });
        }
        Element code = cardEl.querySelector("header > code");
        if (code != null) {
            String txt = code.textContent;
            code.textContent = "";
            code.className = "card-link-code";
            code.setAttribute("role", "link");
            code.setAttribute("tabindex", "0");
            Icons.inline(code, Icons.FOLDER_OPEN);
            code.appendChild(DomGlobal.document.createTextNode(txt));
            code.addEventListener("click", evt -> onOpen.run());
            code.addEventListener("keydown", evt -> {
                KeyboardEvent ke = Js.uncheckedCast(evt);
                if ("Enter".equals(ke.key) || " ".equals(ke.key)) {
                    evt.preventDefault();
                    onOpen.run();
                }
            });
        }
    }

    public static void decorateCardBadge(HTMLElement cardEl, Icons.Icon icon) {
        if (cardEl == null || icon == null) return;
        Element sm = cardEl.querySelector("header > small");
        if (sm != null) {
            String txt = sm.textContent;
            sm.textContent = "";
            Icons.inline(sm, icon);
            sm.appendChild(DomGlobal.document.createTextNode(txt));
        }
    }

    public static void field(Element parent, String label, String value) {
        fieldWithIcon(parent, label, value, null);
    }

    public static void fieldMarkdown(Element parent, String label, String markdown) {
        if (markdown == null || markdown.trim().isEmpty()) return;
        HTMLElement row = add(parent, "div", "");
        row.className = "field field-md";
        HTMLElement lbl = add(row, "span", "");
        lbl.className = "field-label";
        lbl.appendChild(DomGlobal.document.createTextNode(label));
        HTMLElement val = add(row, "div", "");
        val.className = "field-md-value";
        renderMarkdown(val, markdown);
    }

    public static void fieldWithIcon(Element parent, String label, String value, Icons.Icon icon) {
        if (value == null || value.isEmpty()) return;
        HTMLElement row = add(parent, "div", "");
        row.className = "field";
        HTMLElement lbl = add(row, "span", "");
        lbl.className = "field-label";
        if (icon != null) Icons.inline(lbl, icon);
        lbl.appendChild(DomGlobal.document.createTextNode(label));
        add(row, "strong", value);
    }

    public static void progress(Element parent, double current, double max) {
        if (max <= 0) return;
        double ratio = Math.max(0, Math.min(1, current / max));
        HTMLElement wrap = add(parent, "div", "");
        wrap.className = "meter-wrap";
        HTMLElement bar = add(wrap, "md-linear-progress", "");
        Js.asPropertyMap(bar).set("value", ratio);
    }

    public static void dynamicCasePipeline(Element parent, List<CasePipelineRow> rows) {
        ViewPipeline.dynamicCasePipeline(parent, rows);
    }

    public static void dynamicStageStepper(HTMLElement track, List<CaseStepItem> steps, String state) {
        ViewPipeline.dynamicStageStepper(track, steps, state);
    }

    public static void stageStepper(Element parent, String state) {
        ViewPipeline.stageStepper(parent, state);
    }

    public static int pipelineStageIndex(String state) {
        return ViewPipeline.pipelineStageIndex(state);
    }


    public static HTMLElement action(Element parent, String label, Runnable handler, boolean primary) {
        return actionWithIcon(parent, label, handler, primary, null, false);
    }

    public static HTMLElement actionWithIcon(Element parent, String label, Runnable handler, boolean primary, Icons.Icon icon, boolean trailing) {
        HTMLElement b = add(parent, primary ? "md-filled-button" : "md-outlined-button", label);
        if (trailing) b.setAttribute("trailing-icon", "");
        if (icon != null) Icons.slot(b, "icon", icon);
        b.addEventListener("click", event -> handler.run());
        return b;
    }

    public static HTMLElement tonalAction(Element parent, String label, Runnable handler) {
        HTMLElement b = add(parent, "md-filled-tonal-button", label);
        b.addEventListener("click", event -> handler.run());
        return b;
    }

    public static HTMLElement textAction(Element parent, String label, Runnable handler) {
        return textActionWithIcon(parent, label, handler, null);
    }

    public static HTMLElement textActionWithIcon(Element parent, String label, Runnable handler, Icons.Icon icon) {
        HTMLElement b = add(parent, "md-text-button", label);
        if (icon != null) Icons.slot(b, "icon", icon);
        b.addEventListener("click", event -> handler.run());
        return b;
    }

    public static HTMLElement divider(Element parent) {
        HTMLElement d = add(parent, "md-divider", "");
        d.className = "card-divider";
        return d;
    }

    /** Value of a sayaya-ui form field (md-outlined-text-field / md-outlined-select). */
    public static String fieldValue(Element field) {
        Object v = Js.asPropertyMap(field).get("value");
        return v == null ? "" : String.valueOf(v);
    }

    public static void setFieldValue(Element field, String value) {
        Js.asPropertyMap(field).set("value", value == null ? "" : value);
    }

    public static boolean isChecked(Element el) {
        if (el == null) return false;
        Object v = Js.asPropertyMap(el).get("checked");
        if (v instanceof Boolean) return (Boolean) v;
        Object sel = Js.asPropertyMap(el).get("selected");
        if (sel instanceof Boolean) return (Boolean) sel;
        return el.hasAttribute("checked") || el.hasAttribute("selected");
    }

    public static void setChecked(Element el, boolean checked) {
        if (el == null) return;
        Js.asPropertyMap(el).set("checked", checked);
        if (checked) el.setAttribute("checked", "");
        else el.removeAttribute("checked");
    }

    public static void empty(String message) {
        HTMLElement c = add(root(), "div", "");
        c.className = "empty";
        add(c, "h2", message);
    }

    /** Renders zone-filtered external tracker / PR / incident links using M3 `md-chip-set` + link `md-assist-chip`. */
    public static void externalLinks(Element parent, List<JSONValue> links) {
        if (links == null || links.isEmpty()) return;
        HTMLElement row = null;
        for (JSONValue val : links) {
            JSONObject obj = val == null ? null : val.isObject();
            if (obj == null) continue;
            String label = str(obj, "label");
            String ref = str(obj, "ref");
            String url = str(obj, "url");
            String provider = str(obj, "provider");
            if (label.isEmpty()) label = ref;
            if (label.isEmpty()) continue;
            if (row == null) {
                row = add(parent, "md-chip-set", "");
                row.className = "ext-links";
            }
            boolean safeHttp = url.startsWith("https://") || url.startsWith("http://");
            if (safeHttp) {
                HTMLElement chip = add(row, "md-assist-chip", "");
                chip.className = "ext-link";
                chip.setAttribute("label", label);
                chip.setAttribute("href", url);
                chip.setAttribute("target", "_blank");
                if (!provider.isEmpty()) chip.setAttribute("data-provider", provider);
                if (!ref.isEmpty()) chip.setAttribute("title", ref);
                Icons.slot(chip, "icon", Icons.forProvider(provider));
                chip.addEventListener("click", Event::stopPropagation);
            } else {
                HTMLElement chip = add(row, "md-suggestion-chip", "");
                chip.className = "ext-link ext-ref-only";
                chip.setAttribute("label", label);
                chip.setAttribute("disabled", "");
                if (!provider.isEmpty()) chip.setAttribute("data-provider", provider);
                Icons.slot(chip, "icon", Icons.forProvider(provider));
            }
        }
    }

    /**
     * Renders read-only CI workflow execution results strictly bound to {@code candidate_sha}
     * (used on both Release cards and {@code deploy_approve} Decision cards).
     */
    public static void renderCIReport(Element parent, JSONObject ciReport) {
        ViewReports.renderCIReport(parent, ciReport);
    }

    public static void renderGitOpsReport(Element parent, JSONObject gitopsReport) {
        ViewReports.renderGitOpsReport(parent, gitopsReport);
    }

    public static void renderCanaryReport(Element parent, JSONObject canaryReport) {
        ViewReports.renderCanaryReport(parent, canaryReport);
    }

    public static void renderPublishedDocs(Element parent, List<JSONValue> publishedDocs) {
        ViewReports.renderPublishedDocs(parent, publishedDocs);
    }

    public static void renderDocReferences(Element parent, List<JSONValue> docRefs) {
        ViewReports.renderDocReferences(parent, docRefs);
    }


    /**
     * Renders a collapsible `<details class="doc-reader">` viewer that lazily renders Markdown
     * (including Mermaid diagrams) when opened and provides a raw-source toggle.
     */
    public static HTMLElement renderMarkdownDocReader(Element parent, String summaryText, Icons.Icon icon, String content, String extraClass) {
        HTMLDetailsElement det = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        det.className = (extraClass == null || extraClass.trim().isEmpty())
                ? "doc-reader"
                : ("doc-reader " + extraClass.trim());
        HTMLElement sum = add(det, "summary", "");
        if (icon != null) Icons.inline(sum, icon);
        add(sum, "span", summaryText == null ? "" : summaryText);

        HTMLElement body = add(det, "div", "");
        body.className = "doc-reader-body";
        final boolean[] rendered = new boolean[]{false};
        Runnable mountBody = () -> {
            if (rendered[0]) return;
            rendered[0] = true;
            HTMLElement toolbar = add(body, "div", "");
            toolbar.className = "doc-reader-toolbar";
            HTMLElement toggleBtn = add(toolbar, "button", Labels.t("docReader.viewRaw", "원문 보기"));
            toggleBtn.className = "doc-reader-toggle";
            toggleBtn.setAttribute("type", "button");

            HTMLElement mdWrap = renderMarkdown(body, content);
            HTMLElement rawPre = add(body, "pre", content == null ? "" : content);
            rawPre.className = "doc-reader-raw";
            rawPre.setAttribute("hidden", "");

            toggleBtn.addEventListener("click", evt -> {
                boolean showRaw = rawPre.hasAttribute("hidden");
                if (showRaw) {
                    rawPre.removeAttribute("hidden");
                    mdWrap.setAttribute("hidden", "");
                } else {
                    rawPre.setAttribute("hidden", "");
                    mdWrap.removeAttribute("hidden");
                }
                toggleBtn.textContent = showRaw
                        ? Labels.t("docReader.viewRendered", "서식 보기")
                        : Labels.t("docReader.viewRaw", "원문 보기");
            });
        };
        det.addEventListener("toggle", evt -> {
            if (det.open) mountBody.run();
        });
        parent.appendChild(det);
        return det;
    }

    /**
     * Renders GitHub-flavored Markdown prose (`**bold**`, `` `code` ``, fenced code blocks, Mermaid diagrams,
     * headings, tables, task/bullet/numbered lists, blockquotes, and `http(s)` links) strictly via safe DOM
     * element construction (NEVER `innerHTML`), preventing XSS on untrusted/unverified agent output.
     */
    public static HTMLElement renderMarkdown(Element parent, String markdown) {
        HTMLElement rootEl = add(parent, "div", "");
        rootEl.className = "md-prose";
        if (markdown == null || markdown.trim().isEmpty()) return rootEl;
        try {
            dev.sayaya.nerv.bridge.Host.renderMarkdown(rootEl, markdown);
        } catch (Throwable ignored) {
            add(rootEl, "p", markdown).className = "md-p";
        }
        return rootEl;
    }

    public static String resolveSeatRuntimeState(JSONObject payload, String seatId, String sessionId) {
        if (payload == null || seatId == null || seatId.trim().isEmpty()) return "stopped";
        JSONObject states = obj(payload, "seat_runtime_states");
        if (states == null) return "stopped";
        JSONObject seatObj = obj(states, seatId.trim());
        if (seatObj == null) return "stopped";
        String sess = sessionId == null ? "" : sessionId.trim();
        if (!sess.isEmpty()) {
            JSONObject sessMap = obj(seatObj, "sessions");
            if (sessMap != null) {
                String sessState = str(sessMap, sess);
                if (!sessState.isEmpty()) return sessState;
            }
        }
        String agg = str(seatObj, "state");
        return agg.isEmpty() ? "stopped" : agg;
    }

    public static String agentRuntimeLabel(String state) {
        if ("working".equals(state)) return Labels.t("agent.state.working", "작업 중");
        if ("booting".equals(state)) return Labels.t("agent.state.booting", "부팅 중");
        if ("idle".equals(state)) return Labels.t("agent.state.idle", "대기 중");
        return Labels.t("agent.state.stopped", "미기동");
    }

    public static String agentRuntimeTooltip(String state) {
        if ("working".equals(state)) return Labels.t("agent.state.working_tip", "에이전트 프로세스 실행 중 (작업 중)");
        if ("booting".equals(state)) return Labels.t("agent.state.booting_tip", "에이전트 프로세스 시작 및 초기화 중");
        if ("idle".equals(state)) return Labels.t("agent.state.idle_tip", "에이전트 프로세스 상주 중 (유휴 대기)");
        return Labels.t("agent.state.stopped_tip", "상주 프로세스 미기동 (요청 시 자동 시작)");
    }

    public static HTMLElement appendAgentStatusBadge(HTMLElement parent, JSONObject payload, String seatId, String sessionId) {
        String state = resolveSeatRuntimeState(payload, seatId, sessionId);
        HTMLElement badge = add(parent, "span", "");
        badge.className = "agent-runtime-badge";
        badge.setAttribute("data-runtime-state", state);
        badge.title = agentRuntimeTooltip(state);
        HTMLElement dot = add(badge, "span", "");
        dot.className = "agent-runtime-dot";
        dot.setAttribute("aria-hidden", "true");
        HTMLElement lbl = add(badge, "span", agentRuntimeLabel(state));
        lbl.className = "agent-runtime-label";
        return badge;
    }

    public static void renderCollapsibleToolCalls(Element parent, List<String> toolLines) {
        if (toolLines == null || toolLines.isEmpty()) return;
        if (toolLines.size() <= 4) {
            for (String line : toolLines) {
                renderSingleToolCallRow(parent, line);
            }
            return;
        }
        HTMLElement details = add(parent, "details", "");
        details.className = "md-tool-call";
        HTMLElement summary = add(details, "summary", "");
        summary.className = "md-tool-summary";
        Icons.inline(summary, Icons.GEARS);
        add(summary, "span", Labels.t("md.toolCalls", "도구 호출 ") + toolLines.size() + Labels.t("md.toolCallsUnit", "건")).className = "md-tool-name";
        StringBuilder preview = new StringBuilder();
        for (int idx = 0; idx < Math.min(toolLines.size(), 3); idx++) {
            String[] parsed = splitToolLine(toolLines.get(idx));
            if (preview.length() > 0) preview.append(", ");
            preview.append(parsed[1]);
        }
        if (toolLines.size() > 3) preview.append(" ...");
        add(summary, "span", preview.toString()).className = "md-tool-preview";

        HTMLElement body = add(details, "div", "");
        body.className = "md-tool-body";
        for (String line : toolLines) {
            renderSingleToolCallRow(body, line);
        }
    }

    private static void renderSingleToolCallRow(Element parent, String line) {
        String[] parsed = splitToolLine(line);
        HTMLElement details = add(parent, "details", "");
        details.className = "md-tool-call";
        HTMLElement summary = add(details, "summary", "");
        summary.className = "md-tool-summary";
        Icons.inline(summary, "cmd".equals(parsed[0]) ? Icons.BOLT : Icons.GEARS);
        add(summary, "span", parsed[0]).className = "md-tool-tag";
        add(summary, "span", parsed[1]).className = "md-tool-name";
        if (!parsed[2].isEmpty()) {
            add(summary, "span", parsed[2]).className = "md-tool-preview";
        }
        if (!parsed[2].isEmpty()) {
            HTMLElement body = add(details, "div", "");
            body.className = "md-tool-body";
            renderToolArgsMagiStyle(body, parsed[2]);
        }
    }

    private static void renderToolArgsMagiStyle(Element parent, String rawArgs) {
        String trimmed = rawArgs == null ? "" : rawArgs.trim();
        if (trimmed.startsWith("{") && trimmed.endsWith("}")) {
            try {
                JSONValue parsed = JSONParser.parseStrict(trimmed);
                JSONObject obj = parsed == null ? null : parsed.isObject();
                if (obj != null && !obj.keySet().isEmpty()) {
                    HTMLElement grid = add(parent, "div", "");
                    grid.className = "md-tool-args-grid";
                    for (String key : obj.keySet()) {
                        JSONValue val = obj.get(key);
                        String valStr = val == null ? "" : (val.isString() != null ? val.isString().stringValue() : val.toString());
                        add(grid, "span", key).className = "md-tool-argk";
                        HTMLElement vEl = add(grid, "pre", valStr);
                        vEl.className = valStr.contains("\n") || valStr.length() > 80 ? "md-tool-argv tall" : "md-tool-argv";
                    }
                    return;
                }
            } catch (Exception ignored) {}
        }
        add(parent, "pre", trimmed).className = "md-tool-args";
    }

    private static String[] splitToolLine(String line) {
        String tag = "tool";
        String rest = line;
        if (line.startsWith("[tool:start] ")) {
            tag = "tool:start";
            rest = line.substring(13).trim();
        } else if (line.startsWith("[tool:done] ")) {
            tag = "tool:done";
            rest = line.substring(12).trim();
        } else if (line.startsWith("[tool:fail] ")) {
            tag = "tool:fail";
            rest = line.substring(12).trim();
        } else if (line.startsWith("[tool] ")) {
            tag = "tool";
            rest = line.substring(7).trim();
        } else if (line.startsWith("[harness] ") || line.startsWith("[permission] ") || line.startsWith("[warning] ") || line.startsWith("[note] ")) {
            int close = line.indexOf(']');
            if (close > 1) {
                tag = line.substring(1, close);
                rest = line.substring(close + 1).trim();
            }
        } else if (line.startsWith("[cmd] ")) {
            tag = "cmd";
            rest = line.substring(6).trim();
        } else if (line.startsWith("[compaction:start]")) {
            tag = "compaction";
            String extra = line.substring(18).trim();
            rest = "↯ " + Labels.t("cases.compacting", "컨텍스트 압축 중") + (extra.isEmpty() ? "" : " | " + extra);
        } else if (line.startsWith("[compaction:done]")) {
            tag = "compaction";
            String extra = line.substring(17).trim();
            rest = "↯ " + Labels.t("cases.compacted", "컨텍스트 압축 완료") + (extra.isEmpty() ? "" : " | " + extra);
        } else if (line.startsWith("[subagent:start]")) {
            tag = Labels.t("cases.subagentRunning", "서브에이전트");
            rest = line.substring(16).trim();
        } else if (line.startsWith("[subagent:done]")) {
            tag = Labels.t("cases.subagentDone", "서브에이전트 완료");
            rest = line.substring(15).trim();
        } else if (line.startsWith("[subagent:fail]")) {
            tag = Labels.t("cases.subagentFail", "서브에이전트 실패");
            rest = line.substring(15).trim();
        } else if (line.startsWith("[council")) {
            int close = line.indexOf(']');
            if (close > 1) {
                tag = line.substring(1, close);
                rest = line.substring(close + 1).trim();
            }
        }
        String name = rest;
        String detail = "";
        int pipe = rest.indexOf(" | ");
        if (pipe > 0) {
            name = rest.substring(0, pipe).trim();
            detail = rest.substring(pipe + 3).trim();
        }
        return new String[]{tag, name, detail};
    }

    public static double parseIsoMillis(String iso) {
        if (iso == null) return 0;
        String trimmed = iso.trim();
        if (trimmed.isEmpty()) return 0;
        double ms = elemental2.core.JsDate.parse(trimmed);
        return Double.isNaN(ms) ? 0 : ms;
    }

    public static String formatArchivedTimestamp(String iso) {
        if (iso == null) return "";
        String trimmed = iso.trim();
        if (trimmed.isEmpty()) return "";
        double ms = elemental2.core.JsDate.parse(trimmed);
        if (Double.isNaN(ms)) {
            String normalized = trimmed.replace('T', ' ');
            return normalized.length() >= 16 ? normalized.substring(0, 16) : normalized;
        }
        elemental2.core.JsDate d = new elemental2.core.JsDate(ms);
        int year = d.getFullYear();
        int month = d.getMonth() + 1;
        int day = d.getDate();
        int hour = d.getHours();
        int minute = d.getMinutes();
        return year + "-" + pad2(month) + "-" + pad2(day) + " " + pad2(hour) + ":" + pad2(minute);
    }

    private static String pad2(int n) {
        return n < 10 ? ("0" + n) : String.valueOf(n);
    }

    /**
     * Wraps a horizontal {@code <md-tabs>} bar with directional scroll buttons
     * that appear only when tabs overflow horizontally on narrow viewports, while preserving touch scroll,
     * keyboard navigation, and desktop equal-width layouts.
     */
    public static HTMLElement createScrollableTabShell(Element parent, HTMLElement tabs) {
        HTMLElement shell = add(parent, "div", "");
        shell.className = "tab-scroll-shell";
        HTMLElement prev = add(shell, "button", "\u2039");
        prev.setAttribute("type", "button");
        prev.className = "tab-scroll-btn is-prev";
        prev.setAttribute("aria-label", Labels.t("view.tabsScrollPrev", "이전 탭 보기"));
        prev.title = Labels.t("view.tabsScrollPrev", "이전 탭 보기");
        prev.setAttribute("hidden", "");
        shell.appendChild(tabs);
        HTMLElement next = add(shell, "button", "\u203a");
        next.setAttribute("type", "button");
        next.className = "tab-scroll-btn is-next";
        next.setAttribute("aria-label", Labels.t("view.tabsScrollNext", "다음 탭 보기"));
        next.title = Labels.t("view.tabsScrollNext", "다음 탭 보기");
        next.setAttribute("hidden", "");
        bindScrollableTabs(shell, tabs, prev, next);
        return shell;
    }

    public static native void syncScrollableTabs(Element tabs) /*-{
        if (tabs && typeof tabs.__nervSyncTabScroll === "function") {
            tabs.__nervSyncTabScroll();
        }
    }-*/;

    private static native void bindScrollableTabs(Element shell, Element tabs, Element prev, Element next) /*-{
        // Material Web scrolls the slotted tabs inside its shadow root, not the host.
        $wnd.requestAnimationFrame(function() {
            if (!tabs.isConnected) return;
            var strip = tabs.tabsScrollerElement || tabs;
            function updateButtons() {
                var remaining = strip.scrollWidth - strip.clientWidth - strip.scrollLeft;
                prev.setAttribute("aria-disabled", String(strip.scrollLeft <= 1));
                next.setAttribute("aria-disabled", String(remaining <= 1));
            }
            function sync() {
                if (!tabs.isConnected) return;
                // Compare against the entire row so the controls can disappear on resize.
                var fits = strip.scrollWidth <= shell.clientWidth + 1;
                prev.hidden = next.hidden = fits;
                var active = tabs.focusedTab || tabs.activeTab;
                if (!fits && active) {
                    var bounds = strip.getBoundingClientRect();
                    var box = active.getBoundingClientRect();
                    if (box.left < bounds.left) strip.scrollLeft += box.left - bounds.left;
                    else if (box.right > bounds.right) strip.scrollLeft += box.right - bounds.right;
                }
                updateButtons();
            }
            function step(button, direction) {
                if (button.getAttribute("aria-disabled") === "true") return;
                strip.scrollBy({
                    left: direction * Math.round(strip.clientWidth * 0.65),
                    behavior: $wnd.matchMedia("(prefers-reduced-motion: reduce)").matches ? "instant" : "smooth"
                });
            }
            tabs.__nervSyncTabScroll = sync;
            prev.addEventListener("click", function() { step(prev, -1); });
            next.addEventListener("click", function() { step(next, 1); });
            strip.addEventListener("scroll", updateButtons, {passive: true});
            tabs.addEventListener("change", function() { $wnd.requestAnimationFrame(sync); });
            if ($wnd.ResizeObserver) {
                var observer = new $wnd.ResizeObserver(function() { $wnd.requestAnimationFrame(sync); });
                observer.observe(shell);
                for (var i = 0; i < tabs.children.length; i++) observer.observe(tabs.children[i]);
            }
            sync();
        });
    }-*/;

}
