package dev.sayaya.nerv.components;

import com.google.gwt.http.client.URL;
import dev.sayaya.nerv.bridge.Host;
import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import elemental2.dom.HTMLElement;
import elemental2.dom.KeyboardEvent;
import elemental2.dom.MouseEvent;
import jsinterop.base.Js;

import static dev.sayaya.nerv.components.View.add;

/**
 * Shared internal SPA link utilities for NERV entity IDs (CASE-*, REL-*, RRUN-*).
 * Guarantees non-nested anchors, click/mousedown isolation inside clickable containers,
 * keyboard accessibility (native <a> with Tab/Enter/:focus-visible), and modifier-click new-tab support.
 */
public final class EntityLinks {
    private static final String[] PREFIXES = new String[]{"CASE-", "REL-", "RRUN-"};

    private EntityLinks() {}

    public static String kindOf(String rawId) {
        if (rawId == null) return "";
        String id = rawId.trim();
        if (id.startsWith("CASE-") && id.length() > 5) return "case";
        if (id.startsWith("REL-") && id.length() > 4) return "release";
        if (id.startsWith("RRUN-") && id.length() > 5) return "run";
        return "";
    }

    public static String routeFor(String rawId) {
        if (rawId == null) return "";
        String id = rawId.trim();
        if (id.startsWith("CASE-") && id.length() > 5) {
            return "/work/cases/" + URL.encodePathSegment(id);
        }
        if (id.startsWith("REL-") && id.length() > 4) {
            return "/releases/" + URL.encodePathSegment(id);
        }
        if (id.startsWith("RRUN-") && id.length() > 5) {
            return "/work/runs/" + URL.encodePathSegment(id);
        }
        return "";
    }

    private static String safeAppUrl(String route) {
        try {
            String built = Host.buildAppURL(route);
            if (built != null && !built.isEmpty()) return built;
        } catch (Exception ignored) {}
        return route;
    }

    private static boolean isInsideAnchor(Element el) {
        if (el == null) return false;
        try {
            return el.closest("a") != null;
        } catch (Exception ignored) {
            Element cur = el;
            while (cur != null) {
                if ("A".equalsIgnoreCase(cur.tagName)) return true;
                cur = cur.parentElement;
            }
            return false;
        }
    }

    public static HTMLElement link(Element parent, String id) {
        return link(parent, id, id, "", null);
    }

    public static HTMLElement link(Element parent, String id, String label, String extraClass, Runnable beforeNavigate) {
        String cleanId = id == null ? "" : id.trim();
        String text = (label == null || label.trim().isEmpty()) ? cleanId : label.trim();
        String route = routeFor(cleanId);
        if (route.isEmpty() || isInsideAnchor(parent)) {
            HTMLElement span = add(parent, "span", text);
            if (extraClass != null && !extraClass.isEmpty()) span.className = extraClass;
            return span;
        }
        String kind = kindOf(cleanId);
        HTMLElement a = add(parent, "a", text);
        a.className = "nerv-entity-link" + (extraClass == null || extraClass.isEmpty() ? "" : (" " + extraClass));
        a.setAttribute("href", safeAppUrl(route));
        a.setAttribute("data-entity-id", cleanId);
        a.setAttribute("data-entity-kind", kind);
        a.addEventListener("mousedown", evt -> evt.stopPropagation());
        a.addEventListener("click", evt -> {
            evt.stopPropagation();
            MouseEvent me = Js.uncheckedCast(evt);
            if (me != null && (me.button != 0 || me.ctrlKey || me.metaKey || me.shiftKey || me.altKey)) {
                return;
            }
            evt.preventDefault();
            if (beforeNavigate != null) beforeNavigate.run();
            Host.go(route);
        });
        return a;
    }

    public static void appendTextWithLinks(Element parent, String text) {
        appendTextWithLinks(parent, text, null);
    }

    public static void appendTextWithLinks(Element parent, String text, Runnable beforeNavigate) {
        if (parent == null || text == null || text.isEmpty()) return;
        if (isInsideAnchor(parent)) {
            parent.appendChild(DomGlobal.document.createTextNode(text));
            return;
        }
        int len = text.length();
        int cursor = 0;
        int i = 0;
        while (i < len) {
            String matchedPrefix = null;
            for (String p : PREFIXES) {
                if (text.startsWith(p, i)) {
                    matchedPrefix = p;
                    break;
                }
            }
            if (matchedPrefix == null || !isBoundaryBefore(text, i)) {
                i++;
                continue;
            }
            int end = i + matchedPrefix.length();
            while (end < len && isIdChar(text.charAt(end))) {
                end++;
            }
            while (end > i + matchedPrefix.length() && isTrailingPunct(text.charAt(end - 1))) {
                end--;
            }
            if (end <= i + matchedPrefix.length()) {
                i += matchedPrefix.length();
                continue;
            }
            if (i > cursor) {
                parent.appendChild(DomGlobal.document.createTextNode(text.substring(cursor, i)));
            }
            String token = text.substring(i, end);
            link(parent, token, token, "", beforeNavigate);
            cursor = end;
            i = end;
        }
        if (cursor < len) {
            parent.appendChild(DomGlobal.document.createTextNode(text.substring(cursor)));
        }
    }

    public static HTMLElement fieldWithLinks(Element parent, String label, String value) {
        HTMLElement row = add(parent, "div", "");
        row.className = "field";
        add(row, "span", label).className = "field-label";
        HTMLElement val = add(row, "span", "");
        val.className = "field-value";
        appendTextWithLinks(val, value);
        return row;
    }

    public static void bindKeyboardLink(Element el, Runnable onOpen) {
        if (el == null || onOpen == null) return;
        el.addEventListener("keydown", evt -> {
            KeyboardEvent ke = Js.uncheckedCast(evt);
            if (ke != null && ("Enter".equals(ke.key) || " ".equals(ke.key))) {
                evt.preventDefault();
                evt.stopPropagation();
                onOpen.run();
            }
        });
    }

    private static boolean isBoundaryBefore(String text, int index) {
        if (index <= 0) return true;
        char prev = text.charAt(index - 1);
        if (isIdChar(prev) || prev == '/') return false;
        return true;
    }

    private static boolean isIdChar(char ch) {
        return (ch >= 'A' && ch <= 'Z')
                || (ch >= 'a' && ch <= 'z')
                || (ch >= '0' && ch <= '9')
                || ch == '-' || ch == '_' || ch == '.';
    }

    private static boolean isTrailingPunct(char ch) {
        return ch == '.' || ch == '-' || ch == '_';
    }
}
