package dev.sayaya.nerv.components;

import elemental2.core.Function;
import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import jsinterop.base.Js;
import jsinterop.base.JsPropertyMap;

/**
 * Shared Font Awesome Pro+ 7.3.1 Sharp Regular, Sharp Solid, and Brands icon descriptors.
 * Single source of truth: {@code shell-ui/src/main/webapp/vendor/fontawesome/} compiled into
 * {@code window.__nervIcons} ({@code 00-0-icon-registry.js}) and {@code nerv-icon-sprite.svg}.
 * Zero duplicated inline SVG path strings are stored in Java.
 */
public final class Icons {
    private static final String SVG_NS = "http://www.w3.org/2000/svg";

    public static final class Icon {
        public final String name;
        public final String style;

        public Icon(String name, String style) {
            this.name = name;
            this.style = style;
        }
    }

    public static final Icon INBOX = new Icon("inbox", "regular");
    public static final Icon FOLDER_OPEN = new Icon("folder-open", "regular");
    public static final Icon BOX_ARCHIVE = new Icon("box-archive", "regular");
    public static final Icon USERS = new Icon("users", "regular");
    public static final Icon ROCKET = new Icon("rocket", "regular");
    public static final Icon ROCKET_SOLID = new Icon("rocket", "solid");
    public static final Icon MOON = new Icon("moon", "regular");
    public static final Icon SHIELD_HALVED = new Icon("shield-halved", "solid");
    public static final Icon SERVER = new Icon("server", "regular");
    public static final Icon ARROWS_ROTATE = new Icon("arrows-rotate", "regular");
    public static final Icon KEY = new Icon("key", "regular");
    public static final Icon SHIELD_CHECK = new Icon("shield-check", "regular");
    public static final Icon SHIELD_CHECK_SOLID = new Icon("shield-check", "solid");
    public static final Icon CLOCK = new Icon("clock", "regular");
    public static final Icon BAN = new Icon("ban", "regular");
    public static final Icon TRASH_CAN = new Icon("trash-can", "regular");
    public static final Icon ARROW_LEFT = new Icon("arrow-left", "regular");
    public static final Icon ARROW_RIGHT = new Icon("arrow-right", "regular");
    public static final Icon EXTERNAL_LINK = new Icon("arrow-up-right-from-square", "regular");
    public static final Icon CODE_BRANCH = new Icon("code-branch", "regular");
    public static final Icon FILE_LINES = new Icon("file-lines", "regular");
    public static final Icon COMMENT_QUESTION = new Icon("comment-question", "regular");
    public static final Icon COMPASS_DRAFTING = new Icon("compass-drafting", "regular");
    public static final Icon LIGHTBULB = new Icon("lightbulb", "regular");
    public static final Icon ROTATE_LEFT = new Icon("rotate-left", "regular");
    public static final Icon CHECK = new Icon("check", "solid");
    public static final Icon PAPER_PLANE = new Icon("paper-plane", "solid");
    public static final Icon TRIANGLE_EXCLAMATION_SOLID = new Icon("triangle-exclamation", "solid");
    public static final Icon TRIANGLE_EXCLAMATION = new Icon("triangle-exclamation", "regular");
    public static final Icon THUMBTACK = new Icon("thumbtack", "solid");
    public static final Icon BUG = new Icon("bug", "regular");
    public static final Icon BELL_EXCLAMATION = new Icon("bell-exclamation", "regular");
    public static final Icon DIAGRAM_PROJECT = new Icon("diagram-project", "regular");
    public static final Icon CIRCLE_CHECK = new Icon("circle-check", "regular");
    public static final Icon CIRCLE_CHECK_SOLID = new Icon("circle-check", "solid");
    public static final Icon LOCK = new Icon("lock", "regular");
    public static final Icon GLOBE = new Icon("globe", "regular");
    public static final Icon MAGNIFYING_GLASS = new Icon("magnifying-glass", "regular");
    public static final Icon GEARS = new Icon("gears", "regular");
    public static final Icon BOLT = new Icon("bolt", "solid");
    public static final Icon CHART_COLUMN = new Icon("chart-column", "regular");
    public static final Icon CHART_COLUMN_SOLID = new Icon("chart-column", "solid");
    public static final Icon GEARS_SOLID = new Icon("gears", "solid");
    public static final Icon CUBES = new Icon("cubes", "regular");
    public static final Icon WAVE_PULSE = new Icon("wave-pulse", "regular");
    public static final Icon PLUS = new Icon("plus", "regular");

    public static final Icon BRAND_GITHUB = new Icon("github", "brands");
    public static final Icon BRAND_GITLAB = new Icon("gitlab", "brands");
    public static final Icon BRAND_JIRA = new Icon("jira", "brands");
    public static final Icon BRAND_SLACK = new Icon("slack", "brands");

    private Icons() {}

    public static Element create(Icon icon) {
        if (icon == null) icon = CUBES;
        return createFromRegistry(icon.name, icon.style);
    }

    public static Element slot(Element host, String slotName, Icon icon) {
        Element svg = create(icon);
        svg.setAttribute("slot", slotName);
        host.appendChild(svg);
        return svg;
    }

    public static Element inline(Element host, Icon icon) {
        Element svg = create(icon);
        host.appendChild(svg);
        return svg;
    }

    public static Element inline(Element host, Icon icon, String size) {
        Element svg = create(icon);
        if (size != null && !size.isEmpty()) svg.setAttribute("data-icon-size", size);
        host.appendChild(svg);
        return svg;
    }

    public static Element externalLinkIcon(Element host) {
        return inline(host, EXTERNAL_LINK, "xs");
    }

    public static void update(Element svg, Icon icon) {
        if (svg == null || icon == null) return;
        Object reg = Js.asPropertyMap(DomGlobal.window).get("__nervIcons");
        if (reg == null) return;
        Object getFn = Js.asPropertyMap(reg).get("get");
        if (getFn == null) return;
        Object entry = ((Function) getFn).call(reg, icon.name, icon.style);
        if (entry == null) return;
        JsPropertyMap<Object> map = Js.asPropertyMap(entry);
        Object vb = map.get("viewBox");
        Object d = map.get("path");
        Object st = map.get("style");
        if (vb != null) svg.setAttribute("viewBox", String.valueOf(vb));
        if (st != null) svg.setAttribute("data-fa-icon", String.valueOf(st) + ":" + icon.name);
        Element pathEl = svg.querySelector("path");
        if (pathEl != null && d != null) pathEl.setAttribute("d", String.valueOf(d));
    }

    public static Icon forProvider(String provider) {
        if (provider == null) return EXTERNAL_LINK;
        switch (provider) {
            case "github": return BRAND_GITHUB;
            case "gitlab": return BRAND_GITLAB;
            case "jira": return BRAND_JIRA;
            case "slack": return BRAND_SLACK;
            case "sentry": return BUG;
            case "linear": return DIAGRAM_PROJECT;
            case "alertmanager": return BELL_EXCLAMATION;
            case "confluence": return FILE_LINES;
            case "obsidian": return FILE_LINES;
            case "argocd": return CUBES;
            case "prometheus": return WAVE_PULSE;
            default: return EXTERNAL_LINK;
        }
    }

    /** Semantic status icon mapping (Regular for default, Solid for active/emphasis). */
    public static Icon forStatus(String status, boolean active) {
        if (status == null) return CLOCK;
        switch (status.toLowerCase()) {
            case "running": return BOLT;
            case "active":
            case "live": return WAVE_PULSE;
            case "waiting":
            case "blocked_on_decision": return BELL_EXCLAMATION;
            case "blocked": return BAN;
            case "denied":
            case "locked": return LOCK;
            case "passed":
            case "verified": return active ? SHIELD_CHECK_SOLID : SHIELD_CHECK;
            case "done":
            case "completed": return active ? CIRCLE_CHECK_SOLID : CIRCLE_CHECK;
            case "failed":
            case "error":
            case "warn": return active ? TRIANGLE_EXCLAMATION_SOLID : TRIANGLE_EXCLAMATION;
            default: return CLOCK;
        }
    }

    /** Lookup any of the 60 vendored Sharp/Brands icons from the shared JS window.__nervIcons registry. */
    public static Element createFromRegistry(String name, String style) {
        Object reg = Js.asPropertyMap(DomGlobal.window).get("__nervIcons");
        if (reg != null) {
            Object fn = Js.asPropertyMap(reg).get("svg");
            if (fn != null) {
                JsPropertyMap<Object> opts = JsPropertyMap.of();
                if (style != null && !style.isEmpty()) opts.set("style", style);
                Object el = ((Function) fn).call(reg, name, opts);
                if (el instanceof Element) return (Element) el;
            }
        }
        Element fallback = DomGlobal.document.createElementNS(SVG_NS, "svg");
        fallback.setAttribute("viewBox", "0 0 512 512");
        fallback.setAttribute("preserveAspectRatio", "xMidYMid meet");
        fallback.setAttribute("aria-hidden", "true");
        fallback.setAttribute("class", "fa-icon");
        fallback.setAttribute("data-fa-icon", (style != null ? style : "regular") + ":" + (name != null ? name : "cubes"));
        return fallback;
    }
}
