package dev.sayaya.nerv.components;

import com.google.gwt.json.client.*;
import elemental2.dom.*;
import java.util.ArrayList;
import java.util.List;

public class View {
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

    public static JSONObject obj(JSONObject parent, String key) {
        JSONValue value = parent.get(key);
        return value == null ? null : value.isObject();
    }

    public static List<JSONValue> values(JSONObject parent, String key) {
        List<JSONValue> result = new ArrayList<>();
        JSONValue v = parent.get(key);
        if (v == null) return result;
        JSONArray a = v.isArray();
        if (a != null) for (int i=0; i<a.size(); i++) result.add(a.get(i));
        JSONObject o = v.isObject();
        if (o != null) for (String k : o.keySet()) result.add(o.get(k));
        return result;
    }

    public static HTMLElement card(String id, String title, String status) {
        HTMLElement c = add(root(), "article", "");
        HTMLElement line = add(c,"header","");
        add(line,"code",id);
        if (!status.isEmpty()) add(line,"small",status);
        add(c,"h2",title);
        return c;
    }

    public static void field(Element parent,String label,String value) {
        if (value.isEmpty()) return;
        HTMLElement row = add(parent,"div","");
        row.className="field";
        add(row,"span",label);
        add(row,"strong",value);
    }

    public static void action(Element parent,String label,Runnable handler,boolean primary) {
        HTMLElement b = add(parent, primary ? "md-filled-button" : "md-outlined-button",label);
        b.addEventListener("click", event -> handler.run());
    }

    public static void empty(String message) {
        HTMLElement c = add(root(),"div","");
        c.className="empty";
        add(c,"h2",message);
    }
}
