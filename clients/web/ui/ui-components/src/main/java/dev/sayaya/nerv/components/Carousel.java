package dev.sayaya.nerv.components;

import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.rx.subject.BehaviorSubject;
import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import elemental2.dom.EventListener;
import elemental2.dom.HTMLElement;
import elemental2.dom.NodeList;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Map;

import static dev.sayaya.nerv.components.View.add;

/**
 * Material Design 3 mobile snap carousel controller with stage selector pills,
 * prev/next controls, step dots, and an accessible "show all stacked" toggle
 * (so users on vertical pages can also inspect every slide without horizontal swipe).
 */
public final class Carousel {
    public static final class SlideSpec {
        public final String title;
        public final String count;
        public final String tone;
        public final boolean nonEmpty;

        public SlideSpec(String title, String count, String tone, boolean nonEmpty) {
            this.title = title == null ? "" : title;
            this.count = count == null ? "" : count;
            this.tone = tone == null || tone.isEmpty() ? "neutral" : tone;
            this.nonEmpty = nonEmpty;
        }
    }

    private static final Map<String, Integer> userSelectedIndex = new HashMap<>();

    private Carousel() {}

    public static void enhance(
            HTMLElement section,
            HTMLElement track,
            String slideSelector,
            List<SlideSpec> specs
    ) {
        enhance(section, track, slideSelector, specs, -1);
    }

    public static void enhance(
            HTMLElement section,
            HTMLElement track,
            String slideSelector,
            List<SlideSpec> specs,
            int defaultIndex
    ) {
        if (section == null || track == null || specs == null || specs.size() <= 1) return;

        Element old = section.querySelector(":scope > .carousel-chrome");
        if (old != null && old.parentNode != null) {
            old.parentNode.removeChild(old);
        }

        int total = specs.size();
        String key = boardKey(section, track);
        int initialIndex = resolveInitialIndex(specs, defaultIndex, userSelectedIndex.get(key));

        HTMLElement chrome = (HTMLElement) DomGlobal.document.createElement("div");
        chrome.className = "carousel-chrome";
        section.insertBefore(chrome, track);

        HTMLElement pills = add(chrome, "div", "");
        pills.className = "carousel-pills";
        pills.setAttribute("role", "tablist");
        pills.setAttribute("aria-label", Labels.t("carousel.s001", "슬라이드 바로가기"));

        List<HTMLElement> pillBtns = new ArrayList<>(total);
        for (int i = 0; i < total; i++) {
            SlideSpec sp = specs.get(i);
            final int idx = i;
            HTMLElement pill = add(pills, "button", "");
            pill.setAttribute("type", "button");
            pill.className = "carousel-pill";
            pill.setAttribute("role", "tab");
            pill.setAttribute("data-tone", sp.tone);
            HTMLElement lbl = add(pill, "span", sp.title);
            lbl.className = "carousel-pill-label";
            if (!sp.count.isEmpty()) {
                HTMLElement cnt = add(pill, "b", sp.count);
                cnt.className = "carousel-pill-count";
            }
            pillBtns.add(pill);
        }

        HTMLElement nav = add(chrome, "div", "");
        nav.className = "carousel-nav";

        HTMLElement pager = add(nav, "div", "");
        pager.className = "carousel-pager";

        HTMLElement prevBtn = add(pager, "button", "‹");
        prevBtn.setAttribute("type", "button");
        prevBtn.className = "carousel-arrow";
        prevBtn.setAttribute("aria-label", Labels.t("carousel.s002", "이전 항목"));

        HTMLElement status = add(pager, "span", "1 / " + total);
        status.className = "carousel-status";

        HTMLElement dots = add(pager, "div", "");
        dots.className = "carousel-dots";
        dots.setAttribute("aria-hidden", "true");
        List<HTMLElement> dotEls = new ArrayList<>(total);
        for (int i = 0; i < total; i++) {
            HTMLElement dot = add(dots, "span", "");
            dot.className = "carousel-dot";
            dotEls.add(dot);
        }

        HTMLElement nextBtn = add(pager, "button", "›");
        nextBtn.setAttribute("type", "button");
        nextBtn.className = "carousel-arrow";
        nextBtn.setAttribute("aria-label", Labels.t("carousel.s003", "다음 항목"));

        HTMLElement modeBtn = add(nav, "button", Labels.t("carousel.s004", "세로 전체 보기"));
        modeBtn.setAttribute("type", "button");
        modeBtn.className = "carousel-mode-btn";
        modeBtn.setAttribute("aria-pressed", "false");

        SubscriptionBag bag = SubscriptionBag.forCurrentPage();
        BehaviorSubject<Integer> activeIndex$ = BehaviorSubject.behavior(initialIndex);
        final boolean[] programmaticScroll = new boolean[]{false};

        Runnable syncTrackHeight = () -> {
            if (!track.isConnected) return;
            boolean stacked = "stack".equals(section.getAttribute("data-carousel-mode"));
            if (stacked || DomGlobal.window.innerWidth > 760) {
                track.style.removeProperty("height");
                track.style.removeProperty("max-height");
                return;
            }
            NodeList<Element> slides = track.querySelectorAll(slideSelector);
            Integer rawIdx = activeIndex$.getValue();
            int cur = Math.max(0, Math.min(total - 1, rawIdx == null ? 0 : rawIdx));
            if (cur < slides.getLength()) {
                HTMLElement activeSlide = (HTMLElement) slides.getAt(cur);
                double h = activeSlide.offsetHeight;
                if (h > 0) {
                    track.style.setProperty("height", Math.ceil(h + 8) + "px");
                }
            }
        };

        bag.add(activeIndex$.distinctUntilChanged().subscribe(rawIdx -> {
            int cur = Math.max(0, Math.min(total - 1, rawIdx == null ? 0 : rawIdx));
            status.textContent = (cur + 1) + " / " + total;
            if (cur <= 0) prevBtn.setAttribute("disabled", "");
            else prevBtn.removeAttribute("disabled");
            if (cur >= total - 1) nextBtn.setAttribute("disabled", "");
            else nextBtn.removeAttribute("disabled");

            NodeList<Element> slides = track.querySelectorAll(slideSelector);
            for (int i = 0; i < total; i++) {
                boolean active = i == cur;
                HTMLElement p = pillBtns.get(i);
                p.setAttribute("aria-selected", active ? "true" : "false");
                if (active) p.setAttribute("data-active", "true");
                else p.removeAttribute("data-active");

                HTMLElement d = dotEls.get(i);
                if (active) d.setAttribute("data-active", "true");
                else d.removeAttribute("data-active");

                if (i < slides.getLength()) {
                    slides.getAt(i).setAttribute("data-carousel-active", active ? "true" : "false");
                }
            }
            syncTrackHeight.run();
            DomGlobal.requestAnimationFrame(ts -> syncTrackHeight.run());
        }));

        for (int i = 0; i < total; i++) {
            final int idx = i;
            pillBtns.get(i).addEventListener("click", evt -> {
                rememberSelection(section, key, idx);
                activeIndex$.next(idx);
                scrollToSlide(track, slideSelector, idx);
            });
        }

        prevBtn.addEventListener("click", evt -> {
            Integer rawIdx = activeIndex$.getValue();
            int target = Math.max(0, (rawIdx == null ? 0 : rawIdx) - 1);
            rememberSelection(section, key, target);
            activeIndex$.next(target);
            scrollToSlide(track, slideSelector, target);
        });
        nextBtn.addEventListener("click", evt -> {
            Integer rawIdx = activeIndex$.getValue();
            int target = Math.min(total - 1, (rawIdx == null ? 0 : rawIdx) + 1);
            rememberSelection(section, key, target);
            activeIndex$.next(target);
            scrollToSlide(track, slideSelector, target);
        });

        modeBtn.addEventListener("click", evt -> {
            boolean stacked = "stack".equals(section.getAttribute("data-carousel-mode"));
            if (stacked) {
                section.removeAttribute("data-carousel-mode");
                modeBtn.textContent = Labels.t("carousel.s004", "세로 전체 보기");
                modeBtn.setAttribute("aria-pressed", "false");
            } else {
                section.setAttribute("data-carousel-mode", "stack");
                modeBtn.textContent = Labels.t("carousel.s005", "캐러셀로 접기");
                modeBtn.setAttribute("aria-pressed", "true");
            }
            syncTrackHeight.run();
            DomGlobal.requestAnimationFrame(ts -> syncTrackHeight.run());
        });

        track.addEventListener("scroll", evt -> {
            if ("stack".equals(section.getAttribute("data-carousel-mode"))) return;
            NodeList<Element> slides = track.querySelectorAll(slideSelector);
            if (slides.getLength() == 0) return;
            double scrollLeft = track.scrollLeft;
            int best = 0;
            double bestDist = Double.MAX_VALUE;
            for (int i = 0; i < slides.getLength() && i < total; i++) {
                HTMLElement sl = (HTMLElement) slides.getAt(i);
                double dist = Math.abs(sl.offsetLeft - track.offsetLeft - scrollLeft);
                if (dist < bestDist) {
                    bestDist = dist;
                    best = i;
                }
            }
            Integer rawIdx = activeIndex$.getValue();
            if (best != (rawIdx == null ? 0 : rawIdx)) {
                if (!programmaticScroll[0]) {
                    rememberSelection(section, key, best);
                }
                activeIndex$.next(best);
            }
        });

        track.addEventListener("toggle", e -> DomGlobal.requestAnimationFrame(ts -> syncTrackHeight.run()), true);
        track.addEventListener("click", e -> DomGlobal.requestAnimationFrame(ts -> syncTrackHeight.run()));
        EventListener resizeListener = e -> syncTrackHeight.run();
        DomGlobal.window.addEventListener("resize", resizeListener);
        bag.addCleanup(() -> DomGlobal.window.removeEventListener("resize", resizeListener));

        if (initialIndex > 0 && DomGlobal.window.innerWidth <= 760) {
            final int jumpTo = initialIndex;
            DomGlobal.requestAnimationFrame(ts -> {
                if (!track.isConnected || DomGlobal.window.innerWidth > 760) return;
                NodeList<Element> slides = track.querySelectorAll(slideSelector);
                if (jumpTo < slides.getLength()) {
                    HTMLElement target = (HTMLElement) slides.getAt(jumpTo);
                    programmaticScroll[0] = true;
                    track.scrollLeft = Math.max(0, target.offsetLeft - track.offsetLeft);
                    DomGlobal.requestAnimationFrame(ts2 -> programmaticScroll[0] = false);
                }
            });
        }
    }

    private static String boardKey(HTMLElement section, HTMLElement track) {
        if (section.id != null && !section.id.isEmpty()) return section.id;
        String cls = section.className == null ? "" : section.className.trim();
        String tCls = track.className == null ? "" : track.className.trim();
        return cls + "|" + tCls;
    }

    private static void rememberSelection(HTMLElement section, String key, int idx) {
        if (key != null && !key.isEmpty()) {
            userSelectedIndex.put(key, idx);
        }
        if (section != null) {
            section.setAttribute("data-carousel-active", String.valueOf(idx));
        }
    }

    private static int resolveInitialIndex(List<SlideSpec> specs, int defaultIndex, Integer remembered) {
        int total = specs.size();
        if (remembered != null && remembered >= 0 && remembered < total) {
            return remembered;
        }
        if (defaultIndex >= 0 && defaultIndex < total) {
            return defaultIndex;
        }
        for (int i = 0; i < total; i++) {
            if (specs.get(i).nonEmpty) {
                return i;
            }
        }
        return 0;
    }

    public static void syncCounts(HTMLElement section, List<String> counts) {
        if (section == null || counts == null) return;
        NodeList<Element> badges = section.querySelectorAll(".carousel-chrome .carousel-pill-count");
        for (int i = 0; i < badges.getLength() && i < counts.size(); i++) {
            badges.getAt(i).textContent = counts.get(i);
        }
    }

    private static void scrollToSlide(HTMLElement track, String slideSelector, int index) {
        NodeList<Element> slides = track.querySelectorAll(slideSelector);
        if (index < 0 || index >= slides.getLength()) return;
        HTMLElement target = (HTMLElement) slides.getAt(index);
        track.scrollLeft = Math.max(0, target.offsetLeft - track.offsetLeft);
    }
}
