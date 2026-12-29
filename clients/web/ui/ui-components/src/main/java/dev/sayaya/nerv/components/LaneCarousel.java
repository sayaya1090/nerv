package dev.sayaya.nerv.components;

import dev.sayaya.rx.Observable;
import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import elemental2.dom.HTMLElement;
import elemental2.dom.KeyboardEvent;
import elemental2.dom.NodeList;
import jsinterop.base.Js;

import java.util.HashMap;
import java.util.Map;

/**
 * Per-lane multi-card horizontal snap carousel controller for vertical-stack kanban boards.
 * Eliminates 3-level nested scrolling by turning each .lane-body into a horizontal snap track
 * with auto-hiding prev/next controls, visible range indicator (e.g. "1–4 / 8"),
 * keyboard navigation (ArrowLeft/ArrowRight/Home/End), empty-lane auto-collapse,
 * and scrollLeft preservation across live refreshes.
 */
public final class LaneCarousel {
    private static final Map<String, Double> savedScrollLeft = new HashMap<>();

    private LaneCarousel() {}

    public static void enhance(HTMLElement lanesContainer) {
        if (lanesContainer == null) return;
        String bKey = boardKey(lanesContainer);
        NodeList<Element> lanes = lanesContainer.querySelectorAll(":scope > .lane");
        for (int i = 0; i < lanes.getLength(); i++) {
            Element laneEl = lanes.getAt(i);
            if (!(laneEl instanceof HTMLElement)) continue;
            enhanceLane((HTMLElement) laneEl, bKey, i);
        }
        if (!"true".equals(lanesContainer.getAttribute("data-lane-carousel-resize-wired"))) {
            lanesContainer.setAttribute("data-lane-carousel-resize-wired", "true");
            SubscriptionBag.forCurrentPage().add(
                    Observable.fromEvent(DomGlobal.window, "resize").subscribe(evt -> syncAll(lanesContainer))
            );
        }
        DomGlobal.requestAnimationFrame(ts -> syncAll(lanesContainer));
    }

    public static void syncAll(HTMLElement lanesContainer) {
        if (lanesContainer == null || !lanesContainer.isConnected) return;
        String bKey = boardKey(lanesContainer);
        NodeList<Element> lanes = lanesContainer.querySelectorAll(":scope > .lane");
        for (int i = 0; i < lanes.getLength(); i++) {
            Element laneEl = lanes.getAt(i);
            if (!(laneEl instanceof HTMLElement)) continue;
            syncLane((HTMLElement) laneEl, bKey, i, false);
        }
    }

    private static void enhanceLane(HTMLElement lane, String bKey, int idx) {
        lane.setAttribute("data-lane-index", String.valueOf(idx));
        HTMLElement body = (HTMLElement) lane.querySelector(":scope > .lane-body");
        if (body == null) return;

        if (!"true".equals(body.getAttribute("data-lane-carousel-wired"))) {
            body.setAttribute("data-lane-carousel-wired", "true");
            String laneKey = bKey + ":" + idx;

            HTMLElement prevBtn = (HTMLElement) lane.querySelector(":scope > .lane-head .lane-carousel-prev");
            HTMLElement nextBtn = (HTMLElement) lane.querySelector(":scope > .lane-head .lane-carousel-next");

            if (prevBtn != null) {
                prevBtn.addEventListener("click", evt -> scrollLaneByPage(body, -1));
            }
            if (nextBtn != null) {
                nextBtn.addEventListener("click", evt -> scrollLaneByPage(body, 1));
            }

            final boolean[] rafPending = new boolean[]{false};
            body.addEventListener("scroll", evt -> {
                if (rafPending[0]) return;
                rafPending[0] = true;
                DomGlobal.requestAnimationFrame(ts -> {
                    rafPending[0] = false;
                    if (!body.isConnected) return;
                    savedScrollLeft.put(laneKey, body.scrollLeft);
                    syncLane(lane, bKey, idx, false);
                });
            });

            body.addEventListener("keydown", evt -> {
                KeyboardEvent ke = Js.uncheckedCast(evt);
                if (isEditableTarget(evt.target)) return;
                if ("ArrowRight".equals(ke.key)) {
                    evt.preventDefault();
                    scrollLaneByCard(body, 1);
                } else if ("ArrowLeft".equals(ke.key)) {
                    evt.preventDefault();
                    scrollLaneByCard(body, -1);
                } else if ("Home".equals(ke.key)) {
                    evt.preventDefault();
                    scrollTo(body, 0);
                } else if ("End".equals(ke.key)) {
                    evt.preventDefault();
                    scrollTo(body, Math.max(0, body.scrollWidth - body.clientWidth));
                }
            });

            observeLaneMutations(body, () -> DomGlobal.requestAnimationFrame(ts -> {
                if (lane.isConnected) syncLane(lane, bKey, idx, true);
            }));
        }

        DomGlobal.requestAnimationFrame(ts -> {
            if (lane.isConnected) syncLane(lane, bKey, idx, true);
        });
    }

    private static void syncLane(HTMLElement lane, String bKey, int idx, boolean restoreScroll) {
        HTMLElement body = (HTMLElement) lane.querySelector(":scope > .lane-body");
        if (body == null) return;
        String laneKey = bKey + ":" + idx;

        int total = 0;
        HTMLElement[] cards = collectCards(body);
        total = cards.length;

        boolean empty = total == 0;
        lane.setAttribute("data-empty", empty ? "true" : "false");
        if (empty) lane.classList.add("is-empty");
        else lane.classList.remove("is-empty");

        Element inlineEmpty = lane.querySelector(":scope > .lane-head .lane-empty-inline");
        if (inlineEmpty != null) {
            if (empty) inlineEmpty.removeAttribute("hidden");
            else inlineEmpty.setAttribute("hidden", "");
        }

        if (restoreScroll && !empty) {
            Double saved = savedScrollLeft.get(laneKey);
            if (saved != null && saved > 0 && Math.abs(body.scrollLeft - saved) > 2) {
                double maxScroll = Math.max(0, body.scrollWidth - body.clientWidth);
                body.scrollLeft = Math.min(saved, maxScroll);
            }
        }

        HTMLElement controls = (HTMLElement) lane.querySelector(":scope > .lane-head .lane-carousel-controls");
        if (controls == null) return;

        double maxScroll = body.scrollWidth - body.clientWidth;
        boolean hasOverflow = !empty && maxScroll > 2;
        if (!hasOverflow) {
            controls.setAttribute("hidden", "");
            return;
        }
        controls.removeAttribute("hidden");

        // Compute visible card range [firstIdx..lastIdx] (1-indexed)
        double left = body.scrollLeft;
        double right = left + body.clientWidth;
        int firstVis = -1;
        int lastVis = -1;
        for (int i = 0; i < total; i++) {
            HTMLElement card = cards[i];
            double cLeft = card.offsetLeft;
            double cRight = cLeft + card.offsetWidth;
            double overlap = Math.min(right, cRight) - Math.max(left, cLeft);
            if (overlap > Math.min(40, card.offsetWidth * 0.35)) {
                if (firstVis < 0) firstVis = i + 1;
                lastVis = i + 1;
            }
        }
        if (firstVis < 0) {
            firstVis = 1;
            lastVis = 1;
        }

        Element rangeEl = controls.querySelector(".lane-carousel-range");
        if (rangeEl != null) {
            String rangeText = (firstVis == lastVis ? String.valueOf(firstVis) : (firstVis + "–" + lastVis)) + " / " + total;
            if (!rangeText.equals(rangeEl.textContent)) rangeEl.textContent = rangeText;
        }

        Element prevBtn = controls.querySelector(".lane-carousel-prev");
        Element nextBtn = controls.querySelector(".lane-carousel-next");
        if (prevBtn != null) {
            if (left <= 2) prevBtn.setAttribute("disabled", "");
            else prevBtn.removeAttribute("disabled");
        }
        if (nextBtn != null) {
            if (left >= maxScroll - 2) nextBtn.setAttribute("disabled", "");
            else nextBtn.removeAttribute("disabled");
        }
    }

    private static HTMLElement[] collectCards(HTMLElement body) {
        NodeList<Element> children = body.querySelectorAll(":scope > *");
        int count = 0;
        for (int i = 0; i < children.getLength(); i++) {
            Element ch = children.getAt(i);
            if (ch instanceof HTMLElement && !ch.classList.contains("lane-empty")) count++;
        }
        HTMLElement[] out = new HTMLElement[count];
        int p = 0;
        for (int i = 0; i < children.getLength(); i++) {
            Element ch = children.getAt(i);
            if (ch instanceof HTMLElement && !ch.classList.contains("lane-empty")) {
                out[p++] = (HTMLElement) ch;
            }
        }
        return out;
    }

    private static void scrollLaneByPage(HTMLElement body, int dir) {
        double stride = Math.max(260, body.clientWidth - 32);
        double target = Math.max(0, Math.min(body.scrollWidth - body.clientWidth, body.scrollLeft + dir * stride));
        scrollTo(body, target);
    }

    private static void scrollLaneByCard(HTMLElement body, int dir) {
        HTMLElement[] cards = collectCards(body);
        double stride = cards.length > 0 && cards[0].offsetWidth > 0 ? (cards[0].offsetWidth + 12) : 300;
        double target = Math.max(0, Math.min(body.scrollWidth - body.clientWidth, body.scrollLeft + dir * stride));
        scrollTo(body, target);
    }

    private static native void scrollTo(HTMLElement el, double left) /*-{
        if (!el) return;
        var reduced = $wnd.matchMedia && $wnd.matchMedia("(prefers-reduced-motion: reduce)").matches;
        if (typeof el.scrollTo === "function") {
            el.scrollTo({ left: left, behavior: reduced ? "auto" : "smooth" });
        } else {
            el.scrollLeft = left;
        }
    }-*/;

    private static native boolean isEditableTarget(Object target) /*-{
        if (!target || !target.tagName) return false;
        var tag = String(target.tagName).toUpperCase();
        return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || Boolean(target.isContentEditable);
    }-*/;

    private static native void observeLaneMutations(HTMLElement body, Runnable onMutate) /*-{
        if (!body || typeof $wnd.MutationObserver === "undefined") return;
        var obs = new $wnd.MutationObserver(function() {
            onMutate.@java.lang.Runnable::run()();
        });
        obs.observe(body, { childList: true });
        if (typeof $wnd.ResizeObserver !== "undefined") {
            var ro = new $wnd.ResizeObserver(function() {
                onMutate.@java.lang.Runnable::run()();
            });
            ro.observe(body);
        }
    }-*/;

    private static String boardKey(HTMLElement lanesContainer) {
        Element board = lanesContainer.parentElement;
        if (board == null) return "kanban";
        Element h3 = board.querySelector(".panel-head h3");
        String title = h3 != null && h3.textContent != null ? h3.textContent.trim() : "";
        String cls = board.getAttribute("class");
        return (cls == null ? "" : cls.trim()) + "|" + title;
    }
}
