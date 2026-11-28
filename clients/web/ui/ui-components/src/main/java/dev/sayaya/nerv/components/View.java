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
        HTMLElement c = add(parent, "article", "");
        if (parent != root()) c.className = "kcard";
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
        HTMLElement c = add(parent, "div", "");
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
        HTMLElement lane = add(lanesContainer, "div", "");
        lane.className = "lane";
        if (tone != null && !tone.isEmpty()) lane.setAttribute("data-tone", tone);
        HTMLElement head = add(lane, "div", "");
        head.className = "lane-head";
        HTMLElement name = add(head, "span", title);
        name.className = "lane-title";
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
                HTMLElement empty = add(body, "p", "해당 단계 항목 없음");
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

    public static void fleetHillChart(Element parent, List<HillPin> pins) {
        HTMLElement panel = add(parent, "section", "");
        panel.className = "flow-panel";
        HTMLElement head = add(panel, "header", "");
        head.className = "panel-head";
        HTMLElement titles = add(head, "div", "");
        HTMLElement eb = add(titles, "p", "CASE STAGE DISTRIBUTION");
        eb.className = "eyebrow";
        add(titles, "h3", "전체 케이스 진행 단계 분포");
        HTMLElement sub = add(head, "span", "핀을 클릭하면 케이스 상세 DAG로 이동합니다");
        sub.className = "panel-sub";

        Element svg = DomGlobal.document.createElementNS(SVG_NS, "svg");
        svg.setAttribute("class", "hill-chart fleet-hill");
        svg.setAttribute("viewBox", "0 0 720 188");
        svg.setAttribute("role", "img");
        svg.setAttribute("aria-label", "전체 케이스 진행 단계 분포");

        Element crest = DomGlobal.document.createElementNS(SVG_NS, "line");
        crest.setAttribute("class", "hill-crest");
        crest.setAttribute("x1", "360"); crest.setAttribute("y1", "20");
        crest.setAttribute("x2", "360"); crest.setAttribute("y2", "152");
        svg.appendChild(crest);

        Element crestLabel = DomGlobal.document.createElementNS(SVG_NS, "text");
        crestLabel.setAttribute("class", "hill-label");
        crestLabel.setAttribute("x", "360"); crestLabel.setAttribute("y", "14");
        crestLabel.setAttribute("text-anchor", "middle");
        crestLabel.textContent = "계획 검토 · 승인 관문";
        svg.appendChild(crestLabel);

        Element curve = DomGlobal.document.createElementNS(SVG_NS, "path");
        curve.setAttribute("class", "hill-curve");
        curve.setAttribute("d", "M 48 148 C 190 148, 264 34, 360 34 C 456 34, 530 148, 672 148");
        svg.appendChild(curve);

        Element upLabel = DomGlobal.document.createElementNS(SVG_NS, "text");
        upLabel.setAttribute("class", "hill-label");
        upLabel.setAttribute("x", "52"); upLabel.setAttribute("y", "174");
        upLabel.textContent = "원인 분석 · 실행 계획 수립";
        svg.appendChild(upLabel);

        Element downLabel = DomGlobal.document.createElementNS(SVG_NS, "text");
        downLabel.setAttribute("class", "hill-label");
        downLabel.setAttribute("x", "668"); downLabel.setAttribute("y", "174");
        downLabel.setAttribute("text-anchor", "end");
        downLabel.textContent = "격리 구현 · 자동 검증 · 통합";
        svg.appendChild(downLabel);

        double[] placedX = new double[pins.size()];
        for (int i = 0; i < pins.size(); i++) {
            HillPin hp = pins.get(i);
            double t = hillProgress(hp.state);
            double x = 48 + 624 * t;
            double bell = Math.exp(-Math.pow((t - 0.5) / 0.24, 2));
            double y = 148 - 114 * bell;
            int nearby = 0;
            for (int j = 0; j < i; j++) {
                if (Math.abs(placedX[j] - x) < 76) nearby++;
            }
            placedX[i] = x;

            Element g = DomGlobal.document.createElementNS(SVG_NS, "g");
            g.setAttribute("class", "hill-pin-group" + (hp.onClick != null ? " clickable" : ""));
            boolean alert = "at_risk".equals(hp.state) || "blocked_on_decision".equals(hp.state);

            Element pin = DomGlobal.document.createElementNS(SVG_NS, "circle");
            pin.setAttribute("class", "hill-pin");
            pin.setAttribute("cx", String.valueOf(Math.round(x)));
            pin.setAttribute("cy", String.valueOf(Math.round(y)));
            pin.setAttribute("r", "7");
            if (alert) pin.setAttribute("data-alert", "true");
            g.appendChild(pin);

            double labelY = y - 14 - (nearby % 3) * 16;
            if (labelY < 24) labelY = y + 20 + (nearby % 2) * 15;
            Element tag = DomGlobal.document.createElementNS(SVG_NS, "text");
            tag.setAttribute("class", "hill-pin-label" + (alert ? " alert" : ""));
            tag.setAttribute("x", String.valueOf(Math.round(x)));
            tag.setAttribute("y", String.valueOf(Math.round(labelY)));
            tag.setAttribute("text-anchor", t < 0.16 ? "start" : (t > 0.84 ? "end" : "middle"));
            tag.textContent = (alert ? "⚠ " : "") + hp.id + (hp.label.isEmpty() ? "" : " · " + hp.label);
            g.appendChild(tag);

            if (hp.onClick != null) {
                g.setAttribute("role", "link");
                g.setAttribute("tabindex", "0");
                g.addEventListener("click", evt -> hp.onClick.run());
                g.addEventListener("keydown", evt -> {
                    KeyboardEvent ke = Js.uncheckedCast(evt);
                    if ("Enter".equals(ke.key) || " ".equals(ke.key)) {
                        evt.preventDefault();
                        hp.onClick.run();
                    }
                });
            }
            svg.appendChild(g);
        }
        panel.appendChild(svg);
    }

    public static void hillChart(Element parent, String state) {
        Element svg = DomGlobal.document.createElementNS(SVG_NS, "svg");
        svg.setAttribute("class", "hill-chart");
        svg.setAttribute("viewBox", "0 0 320 88");
        svg.setAttribute("role", "img");
        svg.setAttribute("aria-label", "진행 단계 위치: " + state);

        Element crest = DomGlobal.document.createElementNS(SVG_NS, "line");
        crest.setAttribute("class", "hill-crest");
        crest.setAttribute("x1", "160"); crest.setAttribute("y1", "10");
        crest.setAttribute("x2", "160"); crest.setAttribute("y2", "72");
        svg.appendChild(crest);

        Element curve = DomGlobal.document.createElementNS(SVG_NS, "path");
        curve.setAttribute("class", "hill-curve");
        curve.setAttribute("d", "M 20 70 C 90 70, 118 16, 160 16 C 202 16, 230 70, 300 70");
        svg.appendChild(curve);

        Element upLabel = DomGlobal.document.createElementNS(SVG_NS, "text");
        upLabel.setAttribute("class", "hill-label");
        upLabel.setAttribute("x", "24"); upLabel.setAttribute("y", "84");
        upLabel.textContent = "원인 분석 · 설계";
        svg.appendChild(upLabel);

        Element downLabel = DomGlobal.document.createElementNS(SVG_NS, "text");
        downLabel.setAttribute("class", "hill-label");
        downLabel.setAttribute("x", "212"); downLabel.setAttribute("y", "84");
        downLabel.textContent = "구현 · 검증";
        svg.appendChild(downLabel);

        double t = hillProgress(state);
        double x = 20 + 280 * t;
        double bell = Math.exp(-Math.pow((t - 0.5) / 0.24, 2));
        double y = 70 - 54 * bell;

        Element pin = DomGlobal.document.createElementNS(SVG_NS, "circle");
        pin.setAttribute("class", "hill-pin");
        pin.setAttribute("cx", String.valueOf(Math.round(x)));
        pin.setAttribute("cy", String.valueOf(Math.round(y)));
        pin.setAttribute("r", "6");
        if ("at_risk".equals(state) || "blocked_on_decision".equals(state)) {
            pin.setAttribute("data-alert", "true");
        }
        svg.appendChild(pin);
        parent.appendChild(svg);
    }

    public static double hillProgress(String state) {
        if (state == null) return 0.1;
        switch (state) {
            case "triage": return 0.08;
            case "investigating": return 0.24;
            case "at_risk": return 0.32;
            case "coordinating": return 0.40;
            case "pact_drafted": return 0.46;
            case "crest_review": return 0.50;
            case "cell_running": return 0.64;
            case "gate_checking": return 0.76;
            case "integrating": return 0.86;
            case "blocked_on_decision": return 0.56;
            case "verified":
            case "closed": return 0.96;
            default: return 0.20;
        }
    }

    public static void action(Element parent, String label, Runnable handler, boolean primary) {
        HTMLElement b = add(parent, primary ? "md-filled-button" : "md-outlined-button", label);
        b.addEventListener("click", event -> handler.run());
    }

    public static void textAction(Element parent, String label, Runnable handler) {
        HTMLElement b = add(parent, "md-text-button", label);
        b.addEventListener("click", event -> handler.run());
    }

    public static void empty(String message) {
        HTMLElement c = add(root(), "div", "");
        c.className = "empty";
        add(c, "h2", message);
    }
}
