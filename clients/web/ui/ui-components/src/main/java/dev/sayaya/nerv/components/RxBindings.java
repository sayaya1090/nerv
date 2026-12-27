package dev.sayaya.nerv.components;

import dev.sayaya.rx.Observable;
import dev.sayaya.rx.Subscription;
import dev.sayaya.rx.subject.BehaviorSubject;
import elemental2.dom.HTMLElement;
import jsinterop.base.Js;

import java.util.Objects;

/**
 * Declarative two-way and one-way bindings between Material Web components / DOM elements
 * and sayaya-rx {@link BehaviorSubject} / {@link Observable} streams.
 *
 * <p>Using a {@link BehaviorSubject} as the single source of truth eliminates timing bugs where
 * synchronous DOM {@code .value} readbacks return empty strings before Lit custom elements
 * finish upgrading {@code <md-select-option selected>} children.
 */
public final class RxBindings {
    private RxBindings() {}

    /** Two-way binds an {@code <md-outlined-text-field>} (or input/textarea) to a {@link BehaviorSubject}. */
    public static SubscriptionBag bindTextField(HTMLElement field, BehaviorSubject<String> state) {
        SubscriptionBag bag = new SubscriptionBag();
        bag.add(state.subscribe(val -> {
            String next = val == null ? "" : val;
            if (!next.equals(View.fieldValue(field))) {
                View.setFieldValue(field, next);
            }
        }));
        bag.add(Observable.fromEvent(field, "input").subscribe(evt -> {
            String next = View.fieldValue(field);
            if (!Objects.equals(next, state.getValue())) {
                state.next(next);
            }
        }));
        bag.add(Observable.fromEvent(field, "change").subscribe(evt -> {
            String next = View.fieldValue(field);
            if (!Objects.equals(next, state.getValue())) {
                state.next(next);
            }
        }));
        return bag;
    }

    /**
     * Two-way binds an {@code <md-outlined-select>} to a {@link BehaviorSubject}.
     * Synchronizes {@code value} immediately from {@code state} before custom-element upgrade completes.
     */
    public static SubscriptionBag bindSelect(HTMLElement select, BehaviorSubject<String> state) {
        SubscriptionBag bag = new SubscriptionBag();
        String initial = state.getValue() == null ? "" : state.getValue();
        View.setFieldValue(select, initial);
        bag.add(state.subscribe(val -> {
            String next = val == null ? "" : val;
            if (!next.equals(View.fieldValue(select))) {
                View.setFieldValue(select, next);
            }
        }));
        bag.add(Observable.fromEvent(select, "change").subscribe(evt -> {
            String next = View.fieldValue(select);
            if (!Objects.equals(next, state.getValue())) {
                state.next(next);
            }
        }));
        return bag;
    }

    /** Two-way binds an {@code <md-switch>} to a {@link BehaviorSubject}. */
    public static SubscriptionBag bindSwitch(HTMLElement sw, BehaviorSubject<Boolean> state) {
        SubscriptionBag bag = new SubscriptionBag();
        bag.add(state.subscribe(val -> setSelected(sw, Boolean.TRUE.equals(val))));
        bag.add(Observable.fromEvent(sw, "change").subscribe(evt -> {
            boolean next = isSelected(sw);
            if (!Objects.equals(next, state.getValue())) {
                state.next(next);
            }
        }));
        return bag;
    }

    /** Two-way binds an {@code <md-filter-chip>} to a {@link BehaviorSubject}. */
    public static SubscriptionBag bindFilterChip(HTMLElement chip, BehaviorSubject<Boolean> state) {
        SubscriptionBag bag = new SubscriptionBag();
        bag.add(state.subscribe(val -> setSelected(chip, Boolean.TRUE.equals(val))));
        bag.add(Observable.fromEvent(chip, "click").subscribe(evt -> {
            boolean next = isSelected(chip);
            if (!Objects.equals(next, state.getValue())) {
                state.next(next);
            }
        }));
        return bag;
    }

    /** One-way binds an element's disabled attribute & property. */
    public static Subscription bindDisabled(HTMLElement el, Observable<Boolean> disabled$) {
        return disabled$.distinctUntilChanged().subscribe(disabled -> {
            boolean off = Boolean.TRUE.equals(disabled);
            if (off) el.setAttribute("disabled", "");
            else el.removeAttribute("disabled");
            Js.asPropertyMap(el).set("disabled", off);
        });
    }

    /** One-way binds an element's hidden attribute. */
    public static Subscription bindHidden(HTMLElement el, Observable<Boolean> hidden$) {
        return hidden$.distinctUntilChanged().subscribe(hidden -> {
            if (Boolean.TRUE.equals(hidden)) el.setAttribute("hidden", "");
            else el.removeAttribute("hidden");
        });
    }

    /** One-way binds an element's {@code textContent}. */
    public static Subscription bindText(HTMLElement el, Observable<String> text$) {
        return text$.distinctUntilChanged().subscribe(text -> el.textContent = text == null ? "" : text);
    }

    /** One-way toggles a CSS class on an element. */
    public static Subscription bindClass(HTMLElement el, String className, Observable<Boolean> active$) {
        return active$.distinctUntilChanged().subscribe(active -> {
            if (Boolean.TRUE.equals(active)) el.classList.add(className);
            else el.classList.remove(className);
        });
    }

    /** Returns true when {@code el} (or a descendant inside it) currently holds document focus. */
    public static boolean isFocused(HTMLElement el) {
        if (el == null) return false;
        elemental2.dom.Element active = elemental2.dom.DomGlobal.document.activeElement;
        return active == el || (active != null && el.contains(active));
    }

    /** Returns a debounced, deduplicated trimmed input stream from a text input element (including IME compositionend). */
    public static Observable<String> debouncedInput(HTMLElement el, int ms) {
        Observable<String> raw = Observable.merge(
                        Observable.fromEvent(el, "input"),
                        Observable.fromEvent(el, "compositionend"))
                .map(evt -> View.fieldValue(el).trim());
        return (ms > 0 ? raw.debounceTime(ms) : raw).distinctUntilChanged();
    }

    /** Returns a debounced, deduplicated trimmed search-query stream from a text input element. */
    public static Observable<String> searchInput(HTMLElement input, int debounceMs) {
        return debouncedInput(input, debounceMs);
    }

    /**
     * Binds target-release & auto-merge switch state so unassigning a release disables and clears
     * auto-merge, while newly assigning a release enables auto-merge ON by default.
     */
    public static SubscriptionBag bindReleaseAutoMergeGuard(
            HTMLElement releaseSelect,
            HTMLElement autoMergeSwitch,
            HTMLElement autoMergeWrap,
            HTMLElement autoMergeHint,
            String requiresReleaseHint,
            BehaviorSubject<String> release$,
            BehaviorSubject<Boolean> autoMerge$,
            Runnable onAfterSync
    ) {
        SubscriptionBag bag = new SubscriptionBag();
        bag.add(bindSelect(releaseSelect, release$));
        bag.add(bindSwitch(autoMergeSwitch, autoMerge$));
        Runnable sync = () -> {
            boolean hasRel = release$.getValue() != null && !release$.getValue().trim().isEmpty();
            if (!hasRel) {
                if (Boolean.TRUE.equals(autoMerge$.getValue())) autoMerge$.next(false);
                setSelected(autoMergeSwitch, false);
                autoMergeSwitch.setAttribute("disabled", "");
                Js.asPropertyMap(autoMergeSwitch).set("disabled", true);
                autoMergeWrap.classList.add("is-disabled");
                autoMergeWrap.classList.remove("is-active");
                autoMergeWrap.setAttribute("title", requiresReleaseHint);
                if (autoMergeHint != null) {
                    autoMergeHint.textContent = requiresReleaseHint;
                    autoMergeHint.removeAttribute("hidden");
                }
            } else {
                autoMergeSwitch.removeAttribute("disabled");
                Js.asPropertyMap(autoMergeSwitch).set("disabled", false);
                autoMergeWrap.classList.remove("is-disabled");
                autoMergeWrap.removeAttribute("title");
                if (Boolean.TRUE.equals(autoMerge$.getValue())) autoMergeWrap.classList.add("is-active");
                else autoMergeWrap.classList.remove("is-active");
                if (autoMergeHint != null) {
                    autoMergeHint.textContent = "";
                    autoMergeHint.setAttribute("hidden", "");
                }
            }
            if (onAfterSync != null) onAfterSync.run();
        };
        final String[] prevRel = new String[]{release$.getValue() == null ? "" : release$.getValue().trim()};
        bag.add(release$.skip(1).subscribe(rawRel -> {
            String nextRel = rawRel == null ? "" : rawRel.trim();
            if (prevRel[0].isEmpty() && !nextRel.isEmpty()) autoMerge$.next(true);
            prevRel[0] = nextRel;
            sync.run();
        }));
        bag.add(autoMerge$.skip(1).subscribe(ignore -> sync.run()));
        sync.run();
        return bag;
    }

    public static boolean isSelected(HTMLElement el) {
        if (el == null) return false;
        Object prop = Js.asPropertyMap(el).get("selected");
        if (prop instanceof Boolean) return (Boolean) prop;
        return el.hasAttribute("selected");
    }

    public static void setSelected(HTMLElement el, boolean selected) {
        if (el == null) return;
        Js.asPropertyMap(el).set("selected", selected);
        if (selected) el.setAttribute("selected", "");
        else el.removeAttribute("selected");
    }
}
