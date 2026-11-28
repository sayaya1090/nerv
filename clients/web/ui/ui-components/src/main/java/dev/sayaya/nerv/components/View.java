package dev.sayaya.nerv.components;

import com.google.gwt.json.client.*;
import elemental2.dom.*;
import jsinterop.base.Js;
import java.util.ArrayList;
import java.util.List;

public class View {
    private static final String SVG_NS = "http://www.w3.org/2000/svg";

    public static final class HillPin {
        public final String id;
        public final String label;
        public final String state;
        public final Runnable onClick;

        public HillPin(String id, String label, String state, Runnable onClick) {
            this.id = id == null ? "" : id;
            this.label = label == null ? "" : label;
            this.state = state == null ? "" : state;
            this.onClick = onClick;
        }
    }

    public static HTMLElement root() { return (HTMLElement) DomGlobal.document.getElementById("nerv-view"); }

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

    public static double num(JSONObject obj, String key) {
        JSONValue v = obj == null ? null : obj.get(key);
        if (v == null || v.isNumber() == null) return 0;
        return v.isNumber().doubleValue();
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
        lanes.addEventListener("wheel", evt -> {
            WheelEvent we = Js.uncheckedCast(evt);
            if (we.deltaX != 0 || we.deltaY == 0) return;
            if (lanes.scrollWidth <= lanes.clientWidth) return;
            lanes.scrollLeft += we.deltaY;
            evt.preventDefault();
        });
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
        HTMLElement name = add(head, "span", "");
        name.className = "lane-title";
        if (icon != null) Icons.inline(name, icon);
        add(name, "span", title);
        HTMLElement count = add(head, "b", "0");
        count.className = "lane-count";
        HTMLElement body = add(lane, "div", "");
        body.className = "lane-body";
        return body;
    }

    public static void finishKanban(HTMLElement lanesContainer) {
        NodeList<Element> laneEls = lanesContainer.querySelectorAll(".lane");
        for (int i = 0; i < laneEls.getLength(); i++) {
            Element lane = laneEls.getAt(i);
            Element body = lane.querySelector(".lane-body");
            Element count = lane.querySelector(".lane-count");
            if (body == null) continue;
            int n = body.childElementCount;
            if (count != null) count.textContent = String.valueOf(n);
            if (n == 0) {
                HTMLElement empty = add(body, "p", Labels.t("view.s001", "해당 단계 항목 없음"));
                empty.className = "lane-empty";
            }
        }
    }

    public static void field(Element parent, String label, String value) {
        if (value == null || value.isEmpty()) return;
        HTMLElement row = add(parent, "div", "");
        row.className = "field";
        add(row, "span", label);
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

    public static void stagePipeline(Element parent, List<HillPin> pins) {
        HTMLElement panel = add(parent, "section", "");
        panel.className = "flow-panel stage-pipeline";
        HTMLElement head = add(panel, "header", "");
        head.className = "panel-head";
        HTMLElement titles = add(head, "div", "");
        HTMLElement eb = add(titles, "p", "STAGE PIPELINE");
        eb.className = "eyebrow";
        add(titles, "h3", Labels.t("view.s002", "단계별 케이스 진행 파이프라인"));
        HTMLElement sub = add(head, "span", Labels.t("view.s003", "케이스 칩을 누르면 하위 상세 계층으로 진입합니다"));
        sub.className = "panel-sub";

        String[][] defs = new String[][]{
                {"01", Labels.t("view.s004", "접수 · 원인 분석"), Labels.t("view.s005", "재현 증거 · 근본 원인 파악")},
                {"02", Labels.t("view.s006", "실행 계획 수립"), Labels.t("view.s007", "태스크 · 검증 조건 구성")},
                {"03", Labels.t("view.s008", "승인 · 결정 대기"), Labels.t("view.s009", "관리자 비준 · 반출 · 재정")},
                {"04", Labels.t("view.s010", "격리 실행 · 검증"), Labels.t("view.s011", "독립 셀 구현 · 교차 검증")},
                {"05", Labels.t("view.s012", "검증 완료 · 종결"), Labels.t("view.s013", "통합 병합 · 산출물 등재")}
        };
        List<List<HillPin>> buckets = new ArrayList<>(defs.length);
        for (int i = 0; i < defs.length; i++) buckets.add(new ArrayList<>());
        for (HillPin hp : pins) {
            buckets.get(pipelineStageIndex(hp.state)).add(hp);
        }

        HTMLElement track = add(panel, "div", "");
        track.className = "pipeline-track";
        for (int i = 0; i < defs.length; i++) {
            List<HillPin> list = buckets.get(i);
            boolean hasAlert = false;
            for (HillPin hp : list) {
                if ("at_risk".equals(hp.state) || "blocked_on_decision".equals(hp.state)) {
                    hasAlert = true;
                    break;
                }
            }
            HTMLElement step = add(track, "div", "");
            step.className = "pipeline-step";
            String tone = hasAlert ? "warn" : (!list.isEmpty() ? (i == 4 ? "done" : "active") : "neutral");
            step.setAttribute("data-tone", tone);

            HTMLElement stepTop = add(step, "div", "");
            stepTop.className = "pipeline-step-head";
            HTMLElement stepNo = add(stepTop, "code", defs[i][0]);
            stepNo.className = "pipeline-step-no";
            HTMLElement cnt = add(stepTop, "b", list.size() + Labels.t("view.s014", "건"));
            cnt.className = "lane-count";

            HTMLElement title = add(step, "div", defs[i][1]);
            title.className = "pipeline-step-title";
            HTMLElement desc = add(step, "div", defs[i][2]);
            desc.className = "pipeline-step-desc";

            HTMLElement items = add(step, "div", "");
            items.className = "pipeline-items";
            if (list.isEmpty()) {
                HTMLElement none = add(items, "span", Labels.t("view.s015", "진행 건 없음"));
                none.className = "pipeline-empty";
            } else {
                for (HillPin hp : list) {
                    boolean alert = "at_risk".equals(hp.state) || "blocked_on_decision".equals(hp.state);
                    HTMLElement chip = add(items, "md-assist-chip", "");
                    chip.setAttribute("label", hp.id + (hp.label.isEmpty() ? "" : " · " + hp.label));
                    chip.className = "pipeline-chip";
                    chip.setAttribute("data-case-id", hp.id);
                    Icons.slot(chip, "icon", alert ? Icons.TRIANGLE_EXCLAMATION_SOLID : (i == 4 ? Icons.CIRCLE_CHECK : Icons.FOLDER_OPEN));
                    if (alert) chip.setAttribute("data-alert", "true");
                    if (hp.onClick != null) {
                        chip.addEventListener("click", evt -> hp.onClick.run());
                    }
                }
            }
        }
    }

    public static void stageStepper(Element parent, String state) {
        String[] labels = new String[]{Labels.t("view.s016", "원인 분석"), Labels.t("view.s017", "계획 수립"), Labels.t("view.s018", "승인 대기"), Labels.t("view.s019", "실행·검증"), Labels.t("view.s020", "완료")};
        int active = pipelineStageIndex(state);
        boolean alert = "at_risk".equals(state) || "blocked_on_decision".equals(state);

        HTMLElement bar = add(parent, "div", "");
        bar.className = "stage-stepper";
        bar.setAttribute("role", "group");
        bar.setAttribute("aria-label", Labels.t("view.s021", "진행 단계"));
        for (int i = 0; i < labels.length; i++) {
            HTMLElement pill = add(bar, "span", (i + 1) + ". " + labels[i]);
            pill.className = "stepper-pill";
            String stepState = i < active ? "done" : (i == active ? (alert ? "alert" : "active") : "pending");
            pill.setAttribute("data-step", stepState);
        }
    }

    public static int pipelineStageIndex(String state) {
        if (state == null) return 0;
        switch (state) {
            case "pact_drafted":
                return 1;
            case "crest_review":
            case "blocked_on_decision":
                return 2;
            case "cell_running":
            case "gate_checking":
            case "integrating":
                return 3;
            case "verified":
            case "closed":
                return 4;
            default:
                return 0;
        }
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
}
