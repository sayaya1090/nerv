package dev.sayaya.nerv.components;

import dev.sayaya.rx.Observable;
import dev.sayaya.rx.Subscription;
import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import elemental2.dom.NodeList;
import jsinterop.base.Js;
import jsinterop.base.JsPropertyMap;

import java.util.Arrays;
import java.util.HashSet;
import java.util.Set;
import java.util.function.Consumer;

/**
 * Access to the shell's unified realtime event hub (docs/WEB_UI.md §3.3).
 * The shell publishes WebSocket envelopes on an RxJS Subject exposed as {@code window.__nerv_events};
 * because sayaya-rx binds natively to the global {@code rxjs} namespace, screen modules subscribe to that
 * very object through sayaya-rx {@link Observable} operators.
 */
public final class Live {
    private Live() {}

    public static Observable<JsPropertyMap<Object>> events() {
        Object hub = Js.asPropertyMap(DomGlobal.window).get("__nerv_events");
        return hub == null ? null : Js.uncheckedCast(hub);
    }

    /** Subscribes to envelopes whose {@code type} is one of {@code types}; returns null when no hub is present. */
    public static Subscription on(Consumer<JsPropertyMap<Object>> handler, String... types) {
        Observable<JsPropertyMap<Object>> hub = events();
        if (hub == null) return null;
        Set<String> wanted = new HashSet<>(Arrays.asList(types));
        return hub.filter(e -> e != null && wanted.contains(type(e))).subscribe(handler::accept);
    }

    public static void stop(Subscription s) {
        if (s != null && !s.closed) s.unsubscribe();
    }

    public static String type(JsPropertyMap<Object> e) { return text(e, "type"); }

    public static String text(JsPropertyMap<Object> e, String key) {
        Object v = e == null ? null : e.get(key);
        return v == null ? "" : String.valueOf(v);
    }

    public static String data(JsPropertyMap<Object> e, String key) {
        Object d = e == null ? null : e.get("data");
        return d == null ? "" : text(Js.asPropertyMap(d), key);
    }

    /** Marks every element carrying {@code attr=value} under the view root as live-updated (CSS pulse). */
    public static int mark(String attr, String value, String state) {
        Element root = View.root();
        if (root == null || value.isEmpty()) return 0;
        NodeList<Element> nodes = root.querySelectorAll("[" + attr + "='" + value.replace("'", "") + "']");
        for (int i = 0; i < nodes.length; i++) {
            Element el = nodes.getAt(i);
            el.removeAttribute("data-live");
            el.getBoundingClientRect(); // restart the animation
            el.setAttribute("data-live", state);
        }
        return nodes.length;
    }
}
