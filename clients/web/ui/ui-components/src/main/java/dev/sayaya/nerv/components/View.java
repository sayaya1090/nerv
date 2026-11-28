package dev.sayaya.nerv.components;

import com.google.gwt.json.client.*;
import elemental2.dom.*;
import jsinterop.base.Js;
import java.util.ArrayList;
import java.util.List;

public class View {
    private static final String SVG_NS = "http://www.w3.org/2000/svg";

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
        HTMLElement c = add(root(), "article", "");
        HTMLElement line = add(c, "header", "");
        add(line, "code", id);
        if (!status.isEmpty()) add(line, "small", status);
        add(c, "h2", title);
        return c;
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

    public static void hillChart(Element parent, String state) {
        Element svg = DomGlobal.document.createElementNS(SVG_NS, "svg");
        svg.setAttribute("class", "hill-chart");
        svg.setAttribute("viewBox", "0 0 320 88");
        svg.setAttribute("role", "img");
        svg.setAttribute("aria-label", "언덕 차트 위치: " + state);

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
        upLabel.textContent = "▲ 오르막 탐색";
        svg.appendChild(upLabel);

        Element downLabel = DomGlobal.document.createElementNS(SVG_NS, "text");
        downLabel.setAttribute("class", "hill-label");
        downLabel.setAttribute("x", "212"); downLabel.setAttribute("y", "84");
        downLabel.textContent = "▼ 내리막 실행";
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

    private static double hillProgress(String state) {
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
