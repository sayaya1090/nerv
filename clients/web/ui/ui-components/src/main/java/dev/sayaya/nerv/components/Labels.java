package dev.sayaya.nerv.components;

import elemental2.dom.DomGlobal;
import jsinterop.base.Js;
import jsinterop.base.JsPropertyMap;

/**
 * Reads the merged language pack the shell publishes as {@code window.__nerv_labels} (handbook LabelSharing pattern).
 * Every lookup carries its Korean fallback, so a missing pack or key never blanks the UI.
 */
public final class Labels {
    private Labels() {}

    public static String t(String key, String fallback) {
        Object pack = Js.asPropertyMap(DomGlobal.window).get("__nerv_labels");
        if (pack == null) return fallback;
        Object v = Js.<JsPropertyMap<Object>>uncheckedCast(pack).get(key);
        return v == null ? fallback : String.valueOf(v);
    }

    /** {@code t("k", "{0}건", 3)} — positional {0}, {1}… placeholders. */
    public static String t(String key, String fallback, Object... args) {
        String s = t(key, fallback);
        for (int i = 0; i < args.length; i++) s = s.replace("{" + i + "}", String.valueOf(args[i]));
        return s;
    }

    public static String locale() {
        String lang = DomGlobal.document.documentElement.getAttribute("lang");
        return lang == null || lang.isEmpty() ? "ko" : lang;
    }
}
