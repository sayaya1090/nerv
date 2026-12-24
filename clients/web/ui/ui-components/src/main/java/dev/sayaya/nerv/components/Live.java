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
 * Access to the shell's unified realtime event hub and global reactive state streams (docs/WEB_UI.md §3.3).
 * The shell publishes WebSocket envelopes, domain slices, preferences, and session state on RxJS
 * Subjects/BehaviorSubjects exposed on {@code window.__nerv_*}; because sayaya-rx binds natively to
 * the global {@code rxjs} namespace, screen modules subscribe directly through {@link Observable} operators.
 */
public final class Live {
    private Live() {}

    private static <T> Observable<T> globalObservable(String windowKey) {
        Object stream = Js.asPropertyMap(DomGlobal.window).get(windowKey);
        return stream == null ? null : Js.uncheckedCast(stream);
    }

    public static Observable<JsPropertyMap<Object>> events() {
        return globalObservable("__nerv_events");
    }

    /** Realtime WebSocket connection status stream ({@code {state, zone}}). */
    public static Observable<JsPropertyMap<Object>> streamStatus() {
        return globalObservable("__nerv_stream_status");
    }

    /** Accumulated realtime case/hill/cell/gate/evidence slice. */
    public static Observable<JsPropertyMap<Object>> casesSlice() {
        return globalObservable("__nerv_slice_cases");
    }

    /** Accumulated realtime decision slice for /inbox. */
    public static Observable<JsPropertyMap<Object>> inboxSlice() {
        return globalObservable("__nerv_slice_inbox");
    }

    /** Accumulated realtime delegate/seat/stream slice for /agents & /companions. */
    public static Observable<JsPropertyMap<Object>> agentsSlice() {
        return globalObservable("__nerv_slice_agents");
    }

    /** Accumulated realtime release/milestone/deploy/issue slice for /releases. */
    public static Observable<JsPropertyMap<Object>> releasesSlice() {
        return globalObservable("__nerv_slice_releases");
    }

    /** Global UI preferences BehaviorSubject ({@code {lang, theme, scanline}}). */
    public static Observable<JsPropertyMap<Object>> prefs() {
        return globalObservable("__nerv_prefs$");
    }

    /** Global session/scope BehaviorSubject ({@code {zone, workspace, canManage, canOperate}}). */
    public static Observable<JsPropertyMap<Object>> session() {
        return globalObservable("__nerv_session$");
    }

    /** Global SPA route BehaviorSubject ({@code {path, menuId, detail, query}}). */
    public static Observable<JsPropertyMap<Object>> route() {
        return globalObservable("__nerv_route$");
    }

    /** Stream of evidence invalidation scopes (e.g. {@code "*"}). */
    public static Observable<String> evidenceInvalidations() {
        return globalObservable("__nerv_evidence_invalidations$");
    }

    /** Subscribes to envelopes whose {@code type} is one of {@code types}; returns null when no hub is present. */
    public static Subscription on(Consumer<JsPropertyMap<Object>> handler, String... types) {
        Observable<JsPropertyMap<Object>> hub = events();
        if (hub == null) return null;
        Set<String> wanted = new HashSet<>(Arrays.asList(types));
        return hub.filter(e -> e != null && wanted.contains(type(e))).subscribe(handler::accept);
    }

    /** Debounced subscription to envelopes matching {@code types}, preventing burst re-renders. */
    public static Subscription onDebounced(int debounceMs, Consumer<JsPropertyMap<Object>> handler, String... types) {
        Observable<JsPropertyMap<Object>> hub = events();
        if (hub == null) return null;
        Set<String> wanted = new HashSet<>(Arrays.asList(types));
        Observable<JsPropertyMap<Object>> filtered = hub.filter(e -> e != null && wanted.contains(type(e)));
        return (debounceMs > 0 ? filtered.debounceTime(debounceMs) : filtered).subscribe(handler::accept);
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
