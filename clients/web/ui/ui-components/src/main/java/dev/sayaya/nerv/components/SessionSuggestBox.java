package dev.sayaya.nerv.components;

import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.rx.Observable;
import dev.sayaya.rx.subject.BehaviorSubject;
import dev.sayaya.rx.subject.Subject;
import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import elemental2.dom.HTMLElement;
import elemental2.dom.KeyboardEvent;
import elemental2.dom.Node;
import jsinterop.base.Js;

import java.util.ArrayList;
import java.util.Collection;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.function.Consumer;

import static dev.sayaya.nerv.components.View.*;

/**
 * Searchable Material Design 3 session combobox supporting instant local filtering by session ID / title / preview
 * and debounced server-side full-transcript search (`GET /api/seats/{seatId}/sessions?q=...`), while defaulting to
 * the Seat or Case's most recently active session so agents keep reusing existing sessions seamlessly.
 */
public final class SessionSuggestBox {

    public static final class SessionItem {
        public final String sessionId;
        public final String title;
        public final String preview;
        public final String matchSnippet;
        public final String updatedAt;
        public final String source;

        public SessionItem(String sessionId, String title, String preview, String matchSnippet, String updatedAt, String source) {
            this.sessionId = sessionId == null ? "" : sessionId.trim();
            this.title = title == null ? "" : title.trim();
            this.preview = preview == null ? "" : preview.trim();
            this.matchSnippet = matchSnippet == null ? "" : matchSnippet.trim();
            this.updatedAt = updatedAt == null ? "" : updatedAt.trim();
            this.source = source == null ? "nerv" : source.trim();
        }
    }

    private final HTMLElement container;
    private final HTMLElement searchField;
    private final HTMLElement menu;
    private final HTMLElement newInputEl;
    private final Consumer<String> onSessionChange;
    private final SubscriptionBag subscriptions = SubscriptionBag.forCurrentPage();
    private final Subject<String> query$ = Subject.subject();
    private final BehaviorSubject<Boolean> open$ = BehaviorSubject.behavior(false);
    private final BehaviorSubject<String> selectedSession$ = BehaviorSubject.behavior("default");

    private String seatId = "";
    private String preferredSession = "default";
    private String selectedSession = "default";
    private boolean creatingNew = false;
    private boolean menuOpen = false;
    private String currentQuery = "";
    private int highlightedIdx = -1;

    private List<SessionItem> localItems = new ArrayList<>();
    private List<SessionItem> remoteMatches = null;
    private final List<HTMLElement> renderedOptionButtons = new ArrayList<>();
    private final List<String> renderedOptionValues = new ArrayList<>();

    public SessionSuggestBox(
            HTMLElement parent,
            String boxId,
            String extraClass,
            String label,
            HTMLElement newSessionInputEl,
            Consumer<String> onSessionChange
    ) {
        this.newInputEl = newSessionInputEl;
        this.onSessionChange = onSessionChange;

        this.container = add(parent, "div", "");
        this.container.className = "session-suggest" + (extraClass == null || extraClass.isEmpty() ? "" : " " + extraClass);
        if (boxId != null && !boxId.isEmpty()) {
            this.container.id = boxId;
        }

        this.searchField = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        this.searchField.className = "session-suggest-field";
        this.searchField.setAttribute("label", label);
        this.searchField.setAttribute("aria-label", label);
        this.searchField.setAttribute("placeholder", Labels.t("session.s001", "세션 ID 또는 대화 내용 검색..."));
        this.searchField.setAttribute("role", "combobox");
        this.searchField.setAttribute("aria-autocomplete", "list");
        this.searchField.setAttribute("aria-expanded", "false");
        this.searchField.setAttribute("autocomplete", "off");
        Icons.slot(this.searchField, "leading-icon", Icons.MAGNIFYING_GLASS);
        Icons.slot(this.searchField, "trailing-icon", Icons.CODE_BRANCH);
        this.container.appendChild(this.searchField);

        this.menu = add(this.container, "div", "");
        this.menu.className = "session-suggest-menu";
        this.menu.setAttribute("role", "listbox");
        this.menu.setAttribute("hidden", "");

        this.subscriptions.add(this.open$.distinctUntilChanged().subscribe(open -> {
            menuOpen = Boolean.TRUE.equals(open);
            if (menuOpen) {
                menu.removeAttribute("hidden");
                searchField.setAttribute("aria-expanded", "true");
            } else {
                menu.setAttribute("hidden", "");
                searchField.setAttribute("aria-expanded", "false");
            }
        }));

        this.subscriptions.add(Observable.fromEvent(this.searchField, "focus").subscribe(evt -> openMenu()));
        this.subscriptions.add(Observable.fromEvent(this.searchField, "click").subscribe(evt -> {
            if (!menuOpen) openMenu();
        }));
        this.subscriptions.add(Observable.fromEvent(this.searchField, "input").subscribe(evt -> {
            if (!menuOpen) {
                open$.next(true);
            }
            currentQuery = fieldValue(searchField).trim();
            remoteMatches = null;
            highlightedIdx = 0;
            renderMenuOptions();
            scheduleRemoteSearch();
        }));
        this.subscriptions.add(Observable.fromEvent(this.searchField, "keydown").subscribe(evt -> {
            KeyboardEvent ke = Js.uncheckedCast(evt);
            if ("ArrowDown".equals(ke.key)) {
                evt.preventDefault();
                if (!menuOpen) openMenu();
                else if (!renderedOptionButtons.isEmpty()) {
                    highlightedIdx = Math.min(renderedOptionButtons.size() - 1, highlightedIdx + 1);
                    syncHighlight();
                }
            } else if ("ArrowUp".equals(ke.key)) {
                evt.preventDefault();
                if (!menuOpen) openMenu();
                else if (!renderedOptionButtons.isEmpty()) {
                    highlightedIdx = Math.max(0, highlightedIdx - 1);
                    syncHighlight();
                }
            } else if ("Enter".equals(ke.key)) {
                if (menuOpen) {
                    evt.preventDefault();
                    evt.stopPropagation();
                    if (highlightedIdx >= 0 && highlightedIdx < renderedOptionValues.size()) {
                        chooseOptionValue(renderedOptionValues.get(highlightedIdx));
                    } else if (!renderedOptionValues.isEmpty()) {
                        chooseOptionValue(renderedOptionValues.get(0));
                    }
                }
            } else if ("Escape".equals(ke.key)) {
                if (menuOpen) {
                    evt.preventDefault();
                    evt.stopPropagation();
                    closeMenu();
                }
            }
        }));

        if (this.newInputEl != null) {
            this.subscriptions.add(Observable.fromEvent(this.newInputEl, "input").subscribe(evt -> {
                if (creatingNew) {
                    String typed = fieldValue(newInputEl).trim();
                    selectedSession = typed.isEmpty() ? "default" : typed;
                    emitSelectedSession(selectedSession);
                }
            }));
        }

        // Reactive remote search pipeline: debounce -> switchMap(RxHost.searchSeatSessions)
        // Automatically cancels stale in-flight responses when query changes or menu closes.
        this.subscriptions.add(
                this.query$
                        .debounceTime(160)
                        .switchMap(q -> {
                            final String cleanQ = q == null ? "" : q.trim();
                            final String targetSeat = this.seatId;
                            if (!menuOpen || targetSeat.isEmpty() || (cleanQ.isEmpty() && !needsSeatSessions())) {
                                return Observable.<String>empty();
                            }
                            return RxHost.searchSeatSessions(targetSeat, cleanQ);
                        })
                        .subscribe(rawJson -> {
                            if (!menuOpen) return;
                            JSONObject rep = parse(rawJson);
                            if (!seatId.equals(str(rep, "seat_id")) || !currentQuery.equals(str(rep, "query"))) return;
                            List<SessionItem> parsed = new ArrayList<>();
                            for (JSONValue v : values(rep, "sessions")) {
                                JSONObject o = v.isObject();
                                if (o == null || str(o, "session_id").isEmpty()) continue;
                                parsed.add(new SessionItem(
                                        str(o, "session_id"),
                                        str(o, "title"),
                                        str(o, "preview"),
                                        str(o, "match_snippet"),
                                        str(o, "updated_at"),
                                        str(o, "source")
                                ));
                            }
                            if (currentQuery.isEmpty()) {
                                Map<String, SessionItem> merged = new LinkedHashMap<>();
                                for (SessionItem item : parsed) merged.put(item.sessionId, item);
                                for (SessionItem item : localItems) {
                                    if (!merged.containsKey(item.sessionId)) merged.put(item.sessionId, item);
                                }
                                localItems = new ArrayList<>(merged.values());
                            } else {
                                remoteMatches = parsed;
                            }
                            renderMenuOptions();
                        })
        );

        this.subscriptions.add(Observable.fromEvent(DomGlobal.document, "mousedown").subscribe(evt -> {
            if (!container.isConnected) {
                subscriptions.unsubscribe();
                return;
            }
            if (!menuOpen) return;
            Object rawTarget = evt.target;
            if (rawTarget instanceof Node && container.contains((Node) rawTarget)) {
                return;
            }
            closeMenu();
        }));
    }

    public Observable<String> selectedSession$() {
        return selectedSession$.asObservable();
    }

    private void emitSelectedSession(String next) {
        String clean = (next == null || next.trim().isEmpty()) ? "default" : next.trim();
        selectedSession$.next(clean);
        if (onSessionChange != null) {
            onSessionChange.accept(clean);
        }
    }

    public HTMLElement element() {
        return container;
    }

    public String currentSession() {
        if (creatingNew && newInputEl != null) {
            String typed = fieldValue(newInputEl).trim();
            return typed.isEmpty() ? "default" : typed;
        }
        return (selectedSession == null || selectedSession.trim().isEmpty()) ? "default" : selectedSession.trim();
    }

    public boolean isCreatingNew() {
        return creatingNew;
    }

    public void selectExisting(String sessionId) {
        String clean = (sessionId == null || sessionId.trim().isEmpty()) ? "default" : sessionId.trim();
        this.creatingNew = false;
        this.selectedSession = clean;
        syncNewInputVisibility();
        if (!menuOpen) {
            syncClosedFieldDisplay();
        } else {
            renderMenuOptions();
        }
    }

    public void startNewSession() {
        String nextSess = suggestNextName();
        this.creatingNew = true;
        this.selectedSession = nextSess;
        closeMenu();
        syncNewInputVisibility();
        if (newInputEl != null) {
            setFieldValue(newInputEl, nextSess);
            newInputEl.focus();
        }
        emitSelectedSession(nextSess);
    }

    public void updateItems(String seatId, List<SessionItem> items, String preferredSession, String activeSession) {
        this.seatId = seatId == null ? "" : seatId.trim();
        this.localItems = items == null ? new ArrayList<>() : new ArrayList<>(items);
        this.preferredSession = (preferredSession == null || preferredSession.trim().isEmpty()) ? "default" : preferredSession.trim();
        if (!creatingNew) {
            String nextSel = (activeSession == null || activeSession.trim().isEmpty()) ? this.preferredSession : activeSession.trim();
            this.selectedSession = nextSel;
            this.selectedSession$.next(nextSel);
            ensureSelectedInLocalItems(nextSel);
        }
        syncNewInputVisibility();
        if (menuOpen) {
            remoteMatches = null;
            scheduleRemoteSearch();
            renderMenuOptions();
        } else {
            syncClosedFieldDisplay();
        }
    }

    private void ensureSelectedInLocalItems(String sid) {
        if (sid == null || sid.isEmpty()) return;
        for (SessionItem it : localItems) {
            if (sid.equals(it.sessionId)) return;
        }
        localItems.add(0, new SessionItem(sid, "", "", "", "", "nerv"));
    }

    // Summary projections carry only the default or preferred session. Defer
    // the selected seat's metadata until the user actually opens the picker.
    private boolean needsSeatSessions() {
        for (SessionItem item : localItems) {
            if (!"default".equals(item.sessionId) && !preferredSession.equals(item.sessionId)) return false;
        }
        return true;
    }

    private void openMenu() {
        menuOpen = true;
        currentQuery = "";
        remoteMatches = null;
        highlightedIdx = 0;
        setFieldValue(searchField, "");
        searchField.setAttribute("placeholder", formatPlaceholderWhileOpen());
        open$.next(true);
        renderMenuOptions();
        if (needsSeatSessions()) scheduleRemoteSearch();
    }

    private void closeMenu() {
        open$.next(false);
        currentQuery = "";
        remoteMatches = null;
        highlightedIdx = -1;
        query$.next("");
        searchField.setAttribute("placeholder", Labels.t("session.s001", "세션 ID 또는 대화 내용 검색..."));
        syncClosedFieldDisplay();
    }

    private String formatPlaceholderWhileOpen() {
        String cur = creatingNew ? Labels.t("session.s002", "+ 새 세션 열기") : currentSession();
        return cur + " | " + Labels.t("session.s001", "세션 ID 또는 대화 내용 검색...");
    }

    private void syncClosedFieldDisplay() {
        container.setAttribute("data-selected-session", currentSession());
        if (creatingNew) {
            setFieldValue(searchField, Labels.t("session.s002", "+ 새 세션 열기"));
            return;
        }
        String sid = currentSession();
        SessionItem matched = null;
        for (SessionItem it : localItems) {
            if (sid.equals(it.sessionId)) {
                matched = it;
                break;
            }
        }
        String labelText = matched != null ? displayLabel(matched)
                : ("default".equals(sid) ? Labels.t("session.defaultTab", "기본 대화") : sid);
        setFieldValue(searchField, labelText);
    }

    public static String displayLabel(SessionItem item) {
        if (item == null) return Labels.t("session.defaultTab", "기본 대화");
        String sid = item.sessionId == null ? "" : item.sessionId.trim();
        String t = item.title == null ? "" : item.title.replaceAll("\\s+", " ").trim();
        String defPrefix = Labels.t("session.defaultPrefix", "기본 세션 - ");
        if (t.startsWith(defPrefix)) {
            t = t.substring(defPrefix.length()).trim();
        }
        if (!t.isEmpty() && !t.equals(Labels.t("session.s006", "기본 세션")) && !"기본 세션".equals(t)) {
            return t;
        }
        if ("default".equals(sid) || sid.isEmpty()) {
            return Labels.t("session.defaultTab", "기본 대화");
        }
        return sid;
    }

    public static String resolveSessionTitle(JSONObject payload, String seatId, String sessionId, String fallbackTitle) {
        if (sessionId == null || sessionId.trim().isEmpty()) return "";
        String cleanSid = sessionId.trim();
        JSONObject metaMap = obj(payload, "seat_session_meta");
        if (metaMap != null) {
            List<String> keys = new ArrayList<>();
            if (seatId != null && !seatId.trim().isEmpty()) {
                keys.add(seatId.trim());
            }
            for (String k : metaMap.keySet()) {
                if (!keys.contains(k)) keys.add(k);
            }
            for (String key : keys) {
                for (JSONValue mv : values(metaMap, key)) {
                    JSONObject mo = mv.isObject();
                    if (mo == null || !cleanSid.equals(str(mo, "session_id"))) continue;
                    SessionItem item = new SessionItem(
                            cleanSid,
                            str(mo, "title"),
                            str(mo, "preview"),
                            str(mo, "match_snippet"),
                            str(mo, "updated_at"),
                            str(mo, "source")
                    );
                    String label = displayLabel(item);
                    if (!label.equals(cleanSid) || "default".equals(cleanSid)) {
                        return label;
                    }
                }
            }
        }
        if ("default".equals(cleanSid)) {
            return Labels.t("session.defaultTab", "기본 대화");
        }
        String fb = fallbackTitle == null ? "" : fallbackTitle.replaceAll("\\s+", " ").trim();
        if (!fb.isEmpty() && cleanSid.startsWith("case-")) {
            return fb;
        }
        return cleanSid;
    }

    private void syncNewInputVisibility() {
        if (newInputEl == null) return;
        if (creatingNew) {
            newInputEl.removeAttribute("hidden");
            if (!selectedSession.equals(fieldValue(newInputEl).trim())) {
                setFieldValue(newInputEl, selectedSession);
            }
        } else {
            newInputEl.setAttribute("hidden", "");
            if (!selectedSession.equals(fieldValue(newInputEl).trim())) {
                setFieldValue(newInputEl, selectedSession);
            }
        }
    }

    private void scheduleRemoteSearch() {
        query$.next(currentQuery);
    }

    private List<SessionItem> computeVisibleItems() {
        if (remoteMatches != null && !currentQuery.isEmpty()) {
            return remoteMatches;
        }
        if (currentQuery.isEmpty()) {
            return localItems;
        }
        String[] tokens = currentQuery.toLowerCase().split("\\s+");
        List<SessionItem> filtered = new ArrayList<>();
        for (SessionItem it : localItems) {
            String blob = (it.sessionId + " " + it.title + " " + it.preview).toLowerCase();
            boolean ok = true;
            for (String tok : tokens) {
                if (!tok.isEmpty() && !blob.contains(tok)) {
                    ok = false;
                    break;
                }
            }
            if (ok) filtered.add(it);
        }
        return filtered;
    }

    private void renderMenuOptions() {
        while (menu.firstChild != null) menu.removeChild(menu.firstChild);
        renderedOptionButtons.clear();
        renderedOptionValues.clear();

        List<SessionItem> visible = computeVisibleItems();
        if (visible.isEmpty()) {
            HTMLElement emptyRow = add(menu, "div", Labels.t("session.s005", "일치하는 기존 세션이 없습니다."));
            emptyRow.className = "session-suggest-empty";
        } else {
            for (SessionItem item : visible) {
                HTMLElement btn = add(menu, "button", "");
                btn.setAttribute("type", "button");
                btn.setAttribute("role", "option");
                btn.className = "session-suggest-option";
                btn.setAttribute("data-session-value", item.sessionId);
                boolean isSelected = !creatingNew && item.sessionId.equals(selectedSession);
                btn.setAttribute("aria-selected", isSelected ? "true" : "false");

                HTMLElement head = add(btn, "div", "");
                head.className = "session-opt-head";
                String headlineTitle = displayLabel(item);
                add(head, "span", headlineTitle).className = "session-opt-title";

                HTMLElement badges = add(head, "span", "");
                badges.className = "session-opt-badges";
                if (isSelected) {
                    add(badges, "small", Labels.t("session.s003", "현재 선택")).setAttribute("data-tone", "active");
                } else if (item.sessionId.equals(preferredSession) && !"default".equals(preferredSession)) {
                    add(badges, "small", Labels.t("session.s004", "최근 활성")).setAttribute("data-tone", "done");
                }
                if ("harness".equals(item.source)) {
                    add(badges, "small", "CLI").setAttribute("data-tone", "neutral");
                }

                String subText = !item.matchSnippet.isEmpty() ? item.matchSnippet
                        : (!headlineTitle.equals(item.sessionId) ? item.sessionId : item.preview);
                if (!subText.isEmpty()) {
                    add(btn, "div", subText).className = "session-opt-sub";
                }

                final String val = item.sessionId;
                btn.addEventListener("mousedown", evt -> evt.preventDefault());
                btn.addEventListener("click", evt -> chooseOptionValue(val));
                renderedOptionButtons.add(btn);
                renderedOptionValues.add(val);
            }
        }

        HTMLElement newBtn = add(menu, "button", "");
        newBtn.setAttribute("type", "button");
        newBtn.setAttribute("role", "option");
        newBtn.className = "session-suggest-option session-suggest-new";
        newBtn.setAttribute("data-session-value", "__new__");
        newBtn.setAttribute("aria-selected", creatingNew ? "true" : "false");
        HTMLElement newHead = add(newBtn, "div", "");
        newHead.className = "session-opt-head";
        Icons.inline(newHead, Icons.PLUS);
        String typedCandidate = isValidNewIdCandidate(currentQuery) ? (" (" + currentQuery + ")") : "";
        add(newHead, "span", Labels.t("session.s002", "+ 새 세션 열기") + typedCandidate);
        newBtn.addEventListener("mousedown", evt -> evt.preventDefault());
        newBtn.addEventListener("click", evt -> chooseOptionValue("__new__"));
        renderedOptionButtons.add(newBtn);
        renderedOptionValues.add("__new__");

        if (highlightedIdx < 0 || highlightedIdx >= renderedOptionButtons.size()) {
            highlightedIdx = 0;
        }
        syncHighlight();
    }

    private void syncHighlight() {
        for (int i = 0; i < renderedOptionButtons.size(); i++) {
            HTMLElement b = renderedOptionButtons.get(i);
            if (i == highlightedIdx) b.setAttribute("data-highlighted", "true");
            else b.removeAttribute("data-highlighted");
        }
    }

    private void chooseOptionValue(String val) {
        if ("__new__".equals(val)) {
            String nextSess = isValidNewIdCandidate(currentQuery) ? currentQuery : suggestNextName();
            creatingNew = true;
            selectedSession = nextSess;
            closeMenu();
            syncNewInputVisibility();
            if (newInputEl != null) {
                setFieldValue(newInputEl, nextSess);
                newInputEl.focus();
            }
            emitSelectedSession(nextSess);
            return;
        }
        creatingNew = false;
        selectedSession = val;
        ensureSelectedInLocalItems(val);
        closeMenu();
        syncNewInputVisibility();
        emitSelectedSession(val);
    }

    private boolean isValidNewIdCandidate(String raw) {
        if (raw == null) return false;
        String t = raw.trim();
        if (t.isEmpty() || t.length() > 64 || "default".equals(t) || "__new__".equals(t)) return false;
        for (SessionItem existing : localItems) {
            if (t.equals(existing.sessionId)) return false;
        }
        for (int i = 0; i < t.length(); i++) {
            char c = t.charAt(i);
            boolean ok = (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.';
            if (!ok) return false;
        }
        return true;
    }

    private String suggestNextName() {
        Set<String> known = new LinkedHashSet<>();
        known.add("default");
        for (SessionItem it : localItems) {
            known.add(it.sessionId);
        }
        int idx = Math.max(2, known.size() + 1);
        while (known.contains("s-" + idx)) idx++;
        return "s-" + idx;
    }

    public static List<SessionItem> parseSeatItems(JSONObject payload, String seatId, Collection<String> extraIds) {
        Map<String, SessionItem> byId = new LinkedHashMap<>();
        JSONObject metaMap = obj(payload, "seat_session_meta");
        if (metaMap != null) {
            List<String> keys = new ArrayList<>();
            if (seatId != null && !seatId.isEmpty()) {
                keys.add(seatId);
            } else {
                keys.addAll(metaMap.keySet());
            }
            for (String key : keys) {
                for (JSONValue mv : values(metaMap, key)) {
                    JSONObject mo = mv.isObject();
                    if (mo == null) continue;
                    String sid = str(mo, "session_id");
                    if (sid.isEmpty() || byId.containsKey(sid)) continue;
                    byId.put(sid, new SessionItem(
                            sid,
                            str(mo, "title"),
                            str(mo, "preview"),
                            str(mo, "match_snippet"),
                            str(mo, "updated_at"),
                            str(mo, "source")
                    ));
                }
            }
        }
        JSONObject sessMap = obj(payload, "seat_sessions");
        if (sessMap != null && seatId != null && !seatId.isEmpty()) {
            for (JSONValue sv : values(sessMap, seatId)) {
                if (sv.isString() != null && !sv.isString().stringValue().trim().isEmpty()) {
                    String sid = sv.isString().stringValue().trim();
                    if (!byId.containsKey(sid)) {
                        byId.put(sid, new SessionItem(sid, "", "", "", "", "nerv"));
                    }
                }
            }
        }
        if (extraIds != null) {
            for (String ex : extraIds) {
                if (ex != null && !ex.trim().isEmpty() && !byId.containsKey(ex.trim())) {
                    byId.put(ex.trim(), new SessionItem(ex.trim(), "", "", "", "", "nerv"));
                }
            }
        }
        if (!byId.containsKey("default")) {
            byId.put("default", new SessionItem("default", Labels.t("session.s006", "기본 세션"), "", "", "", "nerv"));
        }

        List<SessionItem> ordered = new ArrayList<>(byId.values());
        ordered.sort((a, b) -> {
            if (!a.updatedAt.equals(b.updatedAt)) {
                return b.updatedAt.compareTo(a.updatedAt);
            }
            if ("default".equals(a.sessionId)) return 1;
            if ("default".equals(b.sessionId)) return -1;
            return a.sessionId.compareTo(b.sessionId);
        });
        return ordered;
    }

    public static String resolvePreferredSession(JSONObject payload, String seatId, List<SessionItem> items) {
        JSONObject prefMap = obj(payload, "preferred_sessions");
        if (prefMap != null && seatId != null && !seatId.isEmpty()) {
            String p = str(prefMap, seatId);
            if (!p.isEmpty()) return p;
        }
        if (items != null) {
            for (SessionItem it : items) {
                if (!it.updatedAt.isEmpty()) return it.sessionId;
            }
            for (SessionItem it : items) {
                if (!"default".equals(it.sessionId) && !it.sessionId.isEmpty()) return it.sessionId;
            }
        }
        return "default";
    }
}
