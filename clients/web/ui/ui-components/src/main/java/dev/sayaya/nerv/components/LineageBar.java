package dev.sayaya.nerv.components;

import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import elemental2.dom.HTMLElement;

import static dev.sayaya.nerv.components.View.add;

/**
 * Shared 1-line domain relationship breadcrumb bar (Issue -> Case -> PR -> Release, etc.).
 * Renders clickable internal links, external links, and current-entity pills without extra prose.
 */
public final class LineageBar {
    private LineageBar() {}

    public static HTMLElement create(Element parent, String ariaLabel) {
        HTMLElement nav = add(parent, "nav", "");
        nav.className = "lineage-bar";
        nav.setAttribute("aria-label", ariaLabel == null || ariaLabel.isEmpty()
                ? Labels.t("lineage.ariaLabel", "도메인 관계 경로")
                : ariaLabel);
        return nav;
    }

    private static void appendSeparator(Element bar) {
        if (bar.childElementCount > 0) {
            HTMLElement sep = add(bar, "span", "→");
            sep.className = "lineage-sep";
            sep.setAttribute("aria-hidden", "true");
        }
    }

    public static HTMLElement addNode(Element bar, Icons.Icon icon, String label, String tone, boolean current, Runnable onClick) {
        if (bar == null || label == null || label.trim().isEmpty()) return null;
        appendSeparator(bar);
        HTMLElement el;
        if (onClick != null && !current) {
            el = add(bar, "button", "");
            el.setAttribute("type", "button");
            el.className = "lineage-node is-link";
            el.addEventListener("click", evt -> {
                evt.stopPropagation();
                onClick.run();
            });
        } else {
            el = add(bar, "span", "");
            el.className = current ? "lineage-node is-current" : "lineage-node";
            if (current) el.setAttribute("aria-current", "page");
        }
        if (tone != null && !tone.isEmpty()) {
            el.setAttribute("data-tone", tone);
        }
        if (icon != null) {
            Icons.inline(el, icon);
        }
        el.appendChild(DomGlobal.document.createTextNode(label.trim()));
        return el;
    }

    public static HTMLElement addExternalNode(Element bar, Icons.Icon icon, String label, String href) {
        if (bar == null || label == null || label.trim().isEmpty()) return null;
        if (href == null || href.trim().isEmpty()) {
            return addNode(bar, icon, label, "neutral", false, null);
        }
        appendSeparator(bar);
        HTMLElement a = add(bar, "a", "");
        a.className = "lineage-node is-link is-external";
        a.setAttribute("href", href.trim());
        a.setAttribute("target", "_blank");
        a.setAttribute("rel", "noopener noreferrer");
        a.addEventListener("click", evt -> evt.stopPropagation());
        if (icon != null) {
            Icons.inline(a, icon);
        }
        a.appendChild(DomGlobal.document.createTextNode(label.trim()));
        return a;
    }
}
