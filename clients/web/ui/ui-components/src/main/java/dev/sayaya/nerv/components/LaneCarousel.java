package dev.sayaya.nerv.components;

import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import elemental2.dom.HTMLElement;
import elemental2.dom.KeyboardEvent;
import elemental2.dom.NodeList;
import jsinterop.base.Js;

import java.util.HashMap;
import java.util.Map;

/**
 * Per-lane single-card carousel controller for multi-column kanban boards.
 * Shows exactly one active card per lane with flanking prev/next arrow buttons,
 * position indicator ("1 / N"), keyboard (ArrowLeft/ArrowRight/Home/End) and
 * touch-swipe navigation, and active-card preservation across live refreshes.
 * Inactive cards are [hidden] so each kanban row auto-sizes to the tallest
 * currently visible card with zero internal scroll.
 */
public final class LaneCarousel {
    private static final Map<String, Integer> savedActiveIndex = new HashMap<>();
    private static final Map<String, String> savedActiveCardKey = new HashMap<>();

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
        DomGlobal.requestAnimationFrame(ts -> syncAll(lanesContainer));
    }

    public static void syncAll(HTMLElement lanesContainer) {
        if (lanesContainer == null || !lanesContainer.isConnected) return;
        String bKey = boardKey(lanesContainer);
        NodeList<Element> lanes = lanesContainer.querySelectorAll(":scope > .lane");
        for (int i = 0; i < lanes.getLength(); i++) {
            Element laneEl = lanes.getAt(i);
            if (!(laneEl instanceof HTMLElement)) continue;
            syncLane((HTMLElement) laneEl, bKey, i, 0);
        }
    }

    /**
     * Switches the enclosing lane's active carousel card to {@code card} so it becomes visible.
     */
    public static void revealCard(HTMLElement card) {
        if (card == null) return;
        Element laneEl = card.closest(".lane");
        if (!(laneEl instanceof HTMLElement)) return;
        HTMLElement lane = (HTMLElement) laneEl;
        HTMLElement body = (HTMLElement) lane.querySelector(".lane-body");
        if (body == null) return;
        HTMLElement[] cards = collectCards(body);
        int found = -1;
        for (int i = 0; i < cards.length; i++) {
            if (cards[i] == card || cards[i].contains(card)) {
                found = i;
                break;
            }
        }
        if (found < 0) return;
        Element lanesEl = lane.parentElement;
        String bKey = lanesEl instanceof HTMLElement ? boardKey((HTMLElement) lanesEl) : "kanban";
        int laneIdx = parseLaneIndex(lane);
        String laneKey = bKey + ":" + laneIdx;
        savedActiveIndex.put(laneKey, found);
        rememberCardKey(laneKey, cards[found]);
        syncLane(lane, bKey, laneIdx, 0);
    }

    private static void enhanceLane(HTMLElement lane, String bKey, int idx) {
        lane.setAttribute("data-lane-index", String.valueOf(idx));
        HTMLElement body = (HTMLElement) lane.querySelector(".lane-body");
        if (body == null) return;

        if (!"true".equals(body.getAttribute("data-lane-carousel-wired"))) {
            body.setAttribute("data-lane-carousel-wired", "true");

            HTMLElement prevBtn = (HTMLElement) lane.querySelector(".lane-carousel-prev");
            HTMLElement nextBtn = (HTMLElement) lane.querySelector(".lane-carousel-next");

            if (prevBtn != null) {
                prevBtn.addEventListener("click", evt -> stepLane(lane, bKey, idx, -1));
            }
            if (nextBtn != null) {
                nextBtn.addEventListener("click", evt -> stepLane(lane, bKey, idx, 1));
            }

            lane.addEventListener("keydown", evt -> {
                KeyboardEvent ke = Js.uncheckedCast(evt);
                if (isEditableTarget(evt.target)) return;
                if ("ArrowRight".equals(ke.key)) {
                    evt.preventDefault();
                    stepLane(lane, bKey, idx, 1);
                } else if ("ArrowLeft".equals(ke.key)) {
                    evt.preventDefault();
                    stepLane(lane, bKey, idx, -1);
                } else if ("Home".equals(ke.key)) {
                    evt.preventDefault();
                    jumpLane(lane, bKey, idx, 0);
                } else if ("End".equals(ke.key)) {
                    evt.preventDefault();
                    HTMLElement[] cards = collectCards(body);
                    if (cards.length > 0) jumpLane(lane, bKey, idx, cards.length - 1);
                }
            });

            HTMLElement stage = (HTMLElement) lane.querySelector(".lane-carousel-stage");
            wireTouchSwipe(stage != null ? stage : body,
                    () -> stepLane(lane, bKey, idx, 1),
                    () -> stepLane(lane, bKey, idx, -1));

            observeLaneMutations(body, () -> DomGlobal.requestAnimationFrame(ts -> {
                if (lane.isConnected) syncLane(lane, bKey, idx, 0);
            }));
        }

        syncLane(lane, bKey, idx, 0);
    }

    private static void stepLane(HTMLElement lane, String bKey, int idx, int delta) {
        HTMLElement body = (HTMLElement) lane.querySelector(".lane-body");
        if (body == null) return;
        HTMLElement[] cards = collectCards(body);
        if (cards.length <= 1) return;
        String laneKey = bKey + ":" + idx;
        int cur = resolveActiveIndex(laneKey, cards);
        int next = Math.max(0, Math.min(cards.length - 1, cur + delta));
        if (next == cur) return;
        savedActiveIndex.put(laneKey, next);
        rememberCardKey(laneKey, cards[next]);
        syncLane(lane, bKey, idx, delta > 0 ? 1 : -1);
    }

    private static void jumpLane(HTMLElement lane, String bKey, int idx, int targetIdx) {
        HTMLElement body = (HTMLElement) lane.querySelector(".lane-body");
        if (body == null) return;
        HTMLElement[] cards = collectCards(body);
        if (cards.length <= 1) return;
        String laneKey = bKey + ":" + idx;
        int cur = resolveActiveIndex(laneKey, cards);
        int next = Math.max(0, Math.min(cards.length - 1, targetIdx));
        if (next == cur) return;
        savedActiveIndex.put(laneKey, next);
        rememberCardKey(laneKey, cards[next]);
        syncLane(lane, bKey, idx, next > cur ? 1 : -1);
    }

    private static void syncLane(HTMLElement lane, String bKey, int idx, int transitionDir) {
        HTMLElement body = (HTMLElement) lane.querySelector(".lane-body");
        if (body == null) return;
        String laneKey = bKey + ":" + idx;

        HTMLElement[] cards = collectCards(body);
        int total = cards.length;
        boolean empty = total == 0;

        lane.setAttribute("data-empty", empty ? "true" : "false");
        if (empty) lane.classList.add("is-empty");
        else lane.classList.remove("is-empty");

        int activeIdx = empty ? 0 : resolveActiveIndex(laneKey, cards);
        if (!empty) {
            savedActiveIndex.put(laneKey, activeIdx);
            rememberCardKey(laneKey, cards[activeIdx]);
        }

        lane.setAttribute("data-carousel-index", String.valueOf(activeIdx));
        lane.setAttribute("data-carousel-total", String.valueOf(total));

        boolean reducedMotion = prefersReducedMotion();
        for (int i = 0; i < total; i++) {
            HTMLElement card = cards[i];
            if (i == activeIdx) {
                card.removeAttribute("hidden");
                card.setAttribute("data-carousel-active", "true");
                if (transitionDir != 0 && !reducedMotion) {
                    card.classList.remove("is-carousel-enter-next", "is-carousel-enter-prev");
                    String cls = transitionDir > 0 ? "is-carousel-enter-next" : "is-carousel-enter-prev";
                    card.classList.add(cls);
                    DomGlobal.setTimeout(args -> card.classList.remove(cls), 220);
                }
            } else {
                card.setAttribute("hidden", "");
                card.removeAttribute("data-carousel-active");
                card.classList.remove("is-carousel-enter-next", "is-carousel-enter-prev");
            }
        }

        Element navEl = lane.querySelector(".lane-carousel-nav");
        if (navEl != null) {
            if (total > 1) navEl.removeAttribute("hidden");
            else navEl.setAttribute("hidden", "");
        }

        Element rangeEl = lane.querySelector(".lane-carousel-range");
        if (rangeEl != null) {
            if (total > 1) {
                rangeEl.removeAttribute("hidden");
                String rangeText = (activeIdx + 1) + " / " + total;
                if (!rangeText.equals(rangeEl.textContent)) rangeEl.textContent = rangeText;
            } else {
                rangeEl.setAttribute("hidden", "");
            }
        }

        Element prevBtn = lane.querySelector(".lane-carousel-prev");
        Element nextBtn = lane.querySelector(".lane-carousel-next");
        boolean showArrows = total > 1;
        if (prevBtn != null) {
            if (!showArrows) {
                prevBtn.setAttribute("hidden", "");
                prevBtn.setAttribute("disabled", "");
            } else {
                prevBtn.removeAttribute("hidden");
                if (activeIdx <= 0) prevBtn.setAttribute("disabled", "");
                else prevBtn.removeAttribute("disabled");
            }
        }
        if (nextBtn != null) {
            if (!showArrows) {
                nextBtn.setAttribute("hidden", "");
                nextBtn.setAttribute("disabled", "");
            } else {
                nextBtn.removeAttribute("hidden");
                if (activeIdx >= total - 1) nextBtn.setAttribute("disabled", "");
                else nextBtn.removeAttribute("disabled");
            }
        }
    }

    private static int resolveActiveIndex(String laneKey, HTMLElement[] cards) {
        if (cards.length == 0) return 0;
        String wantedKey = savedActiveCardKey.get(laneKey);
        if (wantedKey != null && !wantedKey.isEmpty()) {
            for (int i = 0; i < cards.length; i++) {
                String k = cardIdentity(cards[i]);
                if (wantedKey.equals(k)) return i;
            }
        }
        Integer saved = savedActiveIndex.get(laneKey);
        if (saved == null || saved < 0) return 0;
        return Math.min(saved, cards.length - 1);
    }

    private static void rememberCardKey(String laneKey, HTMLElement card) {
        String key = cardIdentity(card);
        if (key != null && !key.isEmpty()) savedActiveCardKey.put(laneKey, key);
    }

    private static String cardIdentity(HTMLElement card) {
        if (card == null) return "";
        String k = card.getAttribute("data-panel-key");
        if (k != null && !k.isEmpty()) return k;
        String mk = card.getAttribute("data-milestone-key");
        if (mk != null && !mk.isEmpty()) return mk;
        return card.id != null ? card.id : "";
    }

    private static int parseLaneIndex(HTMLElement lane) {
        String raw = lane.getAttribute("data-lane-index");
        if (raw == null || raw.isEmpty()) return 0;
        try {
            return Integer.parseInt(raw);
        } catch (NumberFormatException ignored) {
            return 0;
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

    private static native boolean prefersReducedMotion() /*-{
        return Boolean($wnd.matchMedia && $wnd.matchMedia("(prefers-reduced-motion: reduce)").matches);
    }-*/;

    private static native boolean isEditableTarget(Object target) /*-{
        if (!target || !target.tagName) return false;
        var tag = String(target.tagName).toUpperCase();
        return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || Boolean(target.isContentEditable);
    }-*/;

    private static native void wireTouchSwipe(HTMLElement el, Runnable onNext, Runnable onPrev) /*-{
        if (!el) return;
        var startX = 0;
        var startY = 0;
        var active = false;
        el.addEventListener("touchstart", function(e) {
            if (!e.touches || e.touches.length !== 1) return;
            startX = e.touches[0].clientX;
            startY = e.touches[0].clientY;
            active = true;
        }, { passive: true });
        el.addEventListener("touchend", function(e) {
            if (!active || !e.changedTouches || e.changedTouches.length !== 1) return;
            active = false;
            var dx = e.changedTouches[0].clientX - startX;
            var dy = e.changedTouches[0].clientY - startY;
            if (Math.abs(dx) >= 36 && Math.abs(dx) > Math.abs(dy) * 1.2) {
                if (dx < 0) onNext.@java.lang.Runnable::run()();
                else onPrev.@java.lang.Runnable::run()();
            }
        }, { passive: true });
    }-*/;

    private static native void observeLaneMutations(HTMLElement body, Runnable onMutate) /*-{
        if (!body || typeof $wnd.MutationObserver === "undefined") return;
        var obs = new $wnd.MutationObserver(function() {
            onMutate.@java.lang.Runnable::run()();
        });
        obs.observe(body, { childList: true });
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
