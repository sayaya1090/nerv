package dev.sayaya.nerv.cost;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONNumber;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONParser;
import com.google.gwt.json.client.JSONString;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.RxBindings;
import dev.sayaya.nerv.components.RxHost;
import dev.sayaya.nerv.components.SubscriptionBag;
import dev.sayaya.rx.Observable;
import dev.sayaya.rx.subject.BehaviorSubject;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLElement;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

import static dev.sayaya.nerv.components.View.*;

public class Cost implements EntryPoint {
    private final CostGateway gateway;
    private JSONObject lastOrgImpact = null;
    private String lastOrgImpactScope = "";
    private String activeWindow = "all";
    private String searchQuery = "";
    private int casePage = 1;
    private int casePageSize = 12;
    private static final int DEFAULT_CASE_PAGE_SIZE = 12;
    private static final int[] CASE_PAGE_SIZES = new int[]{12, 24, 48};
    private JSONObject lastPayload = null;
    private String lastZone = "";
    private HTMLElement resultsHost = null;
    private HTMLElement orgImpactBody = null;

    public Cost() {
        this(new HostCostGateway());
    }

    public Cost(CostGateway gateway) {
        this.gateway = gateway != null ? gateway : new HostCostGateway();
    }

    @Override
    public void onModuleLoad() {
        gateway.registerScreen(this::render);
    }

    private void render(String source, String detail) {
        JSONObject payload = parse(source);
        lastPayload = payload;
        JSONObject aq = obj(payload, "approval_quality");

        List<JSONValue> bySeatRaw = values(payload, "by_seat");
        int effectiveSeatCount = hasActiveSeats(payload) ? values(payload, "active_seats").size() : bySeatRaw.size();
        List<JSONValue> byDelegateRaw = values(payload, "by_delegate");
        List<JSONValue> byCaseRaw = values(payload, "by_case");
        List<JSONObject> activeCasesAll = new java.util.ArrayList<>();
        for (JSONValue cv : byCaseRaw) {
            JSONObject cr = cv == null ? null : cv.isObject();
            if (cr != null && !bool(cr, "archived")) {
                activeCasesAll.add(cr);
            }
        }
        List<JSONValue> byReleaseRaw = values(payload, "by_release");

        CostSummaryDto summary = CostSummaryMapper.fromRaw(
                str(payload, "zone"),
                num(payload, "total_tokens"),
                num(payload, "total_retry_waste_tokens"),
                num(payload, "total_spent_cost_usd"),
                num(payload, "first_pass_gate_rate"),
                effectiveSeatCount,
                byDelegateRaw.size(),
                activeCasesAll.size(),
                byReleaseRaw.size()
        );
        if (!summary.zone.equals(lastZone)) {
            casePage = 1;
        }
        lastZone = summary.zone;

        JSONObject cache = obj(payload, "cache_usage");
        panel("summary", () -> renderSummaryPanel(
                summary.totalTokens, summary.totalRetryWasteTokens, summary.totalSpentCostUsd, summary.firstPassGateRate, aq, cache),
                summary.totalTokens, summary.totalRetryWasteTokens, summary.totalSpentCostUsd, summary.firstPassGateRate,
                stripVolatileTimestamps(aq), stripVolatileTimestamps(cache));

        String impactScope = lastZone + "|" + activeWindow;
        panel("orgImpactSummary", () -> renderOrgImpactSummaryPanel(impactScope), impactScope);

        if (summary.isEmpty()) {
            resultsHost = null;
            panel("empty", () -> empty(Labels.t("cost.s001", "집계된 실행 비용 및 토큰 기록이 없습니다."), Icons.CHART_COLUMN));
            return;
        }

        panel("costFilters", this::renderFilterToolbar, lastZone);
        HTMLElement host = panel("costResults", () -> {
            HTMLElement container = add(root(), "div", "");
            container.className = "cost-results";
        }, "shell");
        resultsHost = host;
        renderFilteredSections(host, payload);
    }

    private static void pruneCostChildren(HTMLElement parent, java.util.Set<String> keepKeys) {
        if (parent == null) return;
        for (int i = parent.childNodes.length - 1; i >= 0; i--) {
            elemental2.dom.Node n = parent.childNodes.getAt(i);
            if (!(n instanceof elemental2.dom.Element)) continue;
            elemental2.dom.Element child = (elemental2.dom.Element) n;
            String pk = child.getAttribute("data-panel-key");
            if (pk != null && !keepKeys.contains(pk)) {
                parent.removeChild(child);
            }
        }
    }

    private static boolean hasActiveSeats(JSONObject payload) {
        return payload != null
                && payload.containsKey("active_seats")
                && payload.get("active_seats") != null
                && payload.get("active_seats").isArray() != null;
    }

    private static List<JSONObject> resolveActiveSeatRows(JSONObject payload, List<JSONValue> bySeatRaw) {
        List<JSONObject> rows = new java.util.ArrayList<>();
        if (!hasActiveSeats(payload)) {
            for (JSONValue sv : bySeatRaw) {
                JSONObject s = sv == null ? null : sv.isObject();
                if (s != null) rows.add(s);
            }
            return rows;
        }
        Map<String, JSONObject> usageById = new LinkedHashMap<>();
        for (JSONValue sv : bySeatRaw) {
            JSONObject s = sv == null ? null : sv.isObject();
            if (s == null) continue;
            String sid = str(s, "seat_id").trim();
            if (!sid.isEmpty() && !usageById.containsKey(sid)) {
                usageById.put(sid, s);
            }
        }
        String fallbackZone = str(payload, "zone").trim();
        if (fallbackZone.isEmpty()) fallbackZone = "secure";
        java.util.Set<String> seen = new java.util.LinkedHashSet<>();
        for (JSONValue av : values(payload, "active_seats")) {
            JSONObject active = av == null ? null : av.isObject();
            if (active == null) continue;
            String sid = str(active, "seat_id").trim();
            if (sid.isEmpty() || !seen.add(sid)) continue;
            JSONObject existing = usageById.get(sid);
            String activeName = str(active, "display_name").trim();
            String activeZone = str(active, "zone").trim();
            if (activeZone.isEmpty()) activeZone = fallbackZone;
            if (existing != null) {
                rows.add(existing);
            } else {
                JSONObject zeroRow = new JSONObject();
                zeroRow.put("seat_id", new JSONString(sid));
                if (!activeName.isEmpty()) {
                    zeroRow.put("display_name", new JSONString(activeName));
                }
                zeroRow.put("zone", new JSONString(activeZone));
                zeroRow.put("runs_total", new JSONNumber(0));
                zeroRow.put("tokens_used", new JSONNumber(0));
                zeroRow.put("retry_waste_tokens", new JSONNumber(0));
                zeroRow.put("gates_passed", new JSONNumber(0));
                zeroRow.put("gates_total", new JSONNumber(0));
                zeroRow.put("first_pass_gates", new JSONNumber(0));
                zeroRow.put("first_pass_gate_rate", new JSONNumber(0));
                rows.add(zeroRow);
            }
        }
        return rows;
    }

    private void renderFilteredSections(HTMLElement host, JSONObject payload) {
        if (host == null || payload == null) return;

        List<JSONValue> bySeatRaw = values(payload, "by_seat");
        List<JSONValue> byDelegateRaw = values(payload, "by_delegate");
        List<JSONValue> byCaseRaw = values(payload, "by_case");
        List<JSONValue> byReleaseRaw = values(payload, "by_release");

        String q = searchQuery == null ? "" : searchQuery.trim().toLowerCase();
        long cutoffMs = windowCutoffMillis(activeWindow);

        boolean activeSeatsScoped = hasActiveSeats(payload);
        List<JSONObject> scopedSeats = resolveActiveSeatRows(payload, bySeatRaw);
        List<JSONObject> bySeat = new java.util.ArrayList<>();
        for (JSONObject s : scopedSeats) {
            if (s != null && matchesQuery(q, str(s, "seat_id"), seatDisplayName(s), str(s, "zone"))) {
                bySeat.add(s);
            }
        }
        if (bySeat.size() > 1 && gateway != null) {
            try {
                java.util.Map<String, JSONObject> byId = new java.util.LinkedHashMap<>();
                com.google.gwt.json.client.JSONArray arr = new com.google.gwt.json.client.JSONArray();
                for (JSONObject s : bySeat) {
                    String sid = str(s, "seat_id").trim();
                    if (!sid.isEmpty() && !byId.containsKey(sid)) {
                        byId.put(sid, s);
                        arr.set(arr.size(), new com.google.gwt.json.client.JSONString(sid));
                    }
                }
                String curZone = str(payload, "zone");
                if (curZone.isEmpty()) curZone = "secure";
                String sortedRaw = gateway.sortCompanionIds(curZone, str(payload, "workspace_id"), arr.toString());
                JSONValue parsed = sortedRaw == null || sortedRaw.isEmpty() ? null : JSONParser.parseStrict(sortedRaw);
                com.google.gwt.json.client.JSONArray sArr = parsed == null ? null : parsed.isArray();
                if (sArr != null) {
                    List<JSONObject> ordered = new java.util.ArrayList<>();
                    java.util.Set<String> seen = new java.util.LinkedHashSet<>();
                    for (int i = 0; i < sArr.size(); i++) {
                        JSONValue v = sArr.get(i);
                        String sid = v != null && v.isString() != null ? v.isString().stringValue() : "";
                        if (!sid.isEmpty() && byId.containsKey(sid) && seen.add(sid)) ordered.add(byId.get(sid));
                    }
                    for (JSONObject s : bySeat) {
                        String sid = str(s, "seat_id").trim();
                        if (sid.isEmpty() || seen.add(sid)) ordered.add(s);
                    }
                    bySeat = ordered;
                }
            } catch (Exception ignored) {}
        }
        List<JSONObject> byDelegate = new java.util.ArrayList<>();
        for (JSONValue dv : byDelegateRaw) {
            JSONObject d = dv == null ? null : dv.isObject();
            if (d != null && matchesQuery(q, str(d, "delegate"), str(d, "model_family"))) {
                byDelegate.add(d);
            }
        }
        List<JSONObject> activeCases = new java.util.ArrayList<>();
        for (JSONValue cv : byCaseRaw) {
            JSONObject cr = cv == null ? null : cv.isObject();
            if (cr != null && !bool(cr, "archived")
                    && matchesWindow(cutoffMs, str(cr, "updated_at"), str(cr, "created_at"))
                    && matchesQuery(q, str(cr, "case_id"), str(cr, "state"), str(cr, "zone"), str(cr, "owner_seat"))) {
                activeCases.add(cr);
            }
        }
        List<JSONObject> byRelease = new java.util.ArrayList<>();
        for (JSONValue rv : byReleaseRaw) {
            JSONObject rr = rv == null ? null : rv.isObject();
            if (rr != null
                    && matchesWindow(cutoffMs, str(rr, "deployed_at"), str(rr, "updated_at"), str(rr, "created_at"))
                    && matchesQuery(q, str(rr, "release_id"), str(rr, "version"), str(rr, "title"), str(rr, "state"))) {
                byRelease.add(rr);
            }
        }

        java.util.Set<String> keepSections = new java.util.HashSet<>();
        if (bySeat.isEmpty() && byDelegate.isEmpty() && activeCases.isEmpty() && byRelease.isEmpty()) {
            keepSections.add("cost-sec-empty");
            panelAt(host, "cost-sec-empty", panelRoot -> {
                HTMLElement emptyBox = add(panelRoot, "div", "");
                emptyBox.className = "empty";
                add(emptyBox, "h2", Labels.t("cost.filterEmpty", "선택한 기간 또는 검색 조건에 일치하는 비용 항목이 없습니다."));
            }, "empty");
            pruneCostChildren(host, keepSections);
            return;
        }

        boolean showEmptyActiveSeatSection = activeSeatsScoped && bySeat.isEmpty() && q.isEmpty();
        if (!bySeat.isEmpty() || showEmptyActiveSeatSection) {
            keepSections.add("cost-sec-seat");
            HTMLElement sec = panelAt(host, "cost-sec-seat", panelRoot -> {
                HTMLElement p = add(panelRoot, "section", "");
                p.className = "flow-panel cost-section";
                HTMLElement head = add(p, "header", "");
                head.className = "panel-head";
                HTMLElement titles = add(head, "div", "");
                add(titles, "p", "COMPANION EFFICIENCY").className = "eyebrow";
                add(titles, "h3", Labels.t("cost.s014", "컴패니언별 토큰 효율 및 검증 관문 통과율"));
                add(head, "span", "").className = "panel-sub cost-sec-count";
                HTMLElement g = add(p, "div", "");
                g.className = "scheduler-grid";
            }, "seat-shell");
            if (sec != null) {
                elemental2.dom.Element cnt = sec.querySelector(".cost-sec-count");
                if (cnt != null) cnt.textContent = bySeat.size() + Labels.t("cost.s015", "개 컴패니언");
                HTMLElement grid = (HTMLElement) sec.querySelector(".scheduler-grid");
                elemental2.dom.Element existingEmpty = sec.querySelector(".cost-seat-empty");
                if (bySeat.isEmpty()) {
                    pruneCostChildren(grid, java.util.Collections.emptySet());
                    String emptyMsg = Labels.t("cost.activeSeatsEmpty", "현재 사용 중인 컴패니언이 없습니다.");
                    if (existingEmpty == null) {
                        HTMLElement note = add(sec, "p", emptyMsg);
                        note.className = "org-impact-empty cost-seat-empty";
                    } else {
                        existingEmpty.textContent = emptyMsg;
                    }
                } else {
                    if (existingEmpty != null && existingEmpty.parentNode != null) {
                        existingEmpty.parentNode.removeChild(existingEmpty);
                    }
                    java.util.Set<String> keepCards = new java.util.HashSet<>();
                    for (JSONObject s : bySeat) {
                        String sid = str(s, "seat_id");
                        String cKey = "cost-seat/" + str(s, "zone") + "/" + sid;
                        keepCards.add(cKey);
                        panelAt(grid, cKey, panelRoot -> {
                            String seatName = seatDisplayName(s);
                            long runs = Math.round(num(s, "runs_total"));
                            double tokens = num(s, "tokens_used");
                            long gatesTotal = Math.round(num(s, "gates_total"));
                            double rate = num(s, "first_pass_gate_rate");
                            double waste = num(s, "retry_waste_tokens");
                            boolean hasActivity = runs > 0 || tokens > 0 || gatesTotal > 0;
                            String badgeText = hasActivity ? pct(rate) : Labels.t("cost.noRunsBadge", "기록 없음");
                            String tone = !hasActivity ? "neutral" : (waste > 0 && rate < 0.5 ? "warn" : "done");
                            HTMLElement c = subCardIn(panelRoot, str(s, "zone"), seatName, badgeText, tone);
                            field(c, Labels.t("cost.s016", "총 실행 횟수"), runs + Labels.t("cost.s017", "회"));
                            field(c, Labels.t("cost.s018", "소비 토큰"), fmtInt(tokens));
                            field(c, Labels.t("cost.s019", "재시도 낭비 토큰"), fmtInt(waste));
                            field(c, Labels.t("cost.s020", "1차 관문 통과"), Math.round(num(s, "first_pass_gates")) + " / " + gatesTotal);
                            progress(c, hasActivity ? rate : 0.0, 1.0);
                        }, stripVolatileTimestamps(s));
                    }
                    pruneCostChildren(grid, keepCards);
                }
            }
        }

        if (!byDelegate.isEmpty()) {
            keepSections.add("cost-sec-delegate");
            HTMLElement sec = panelAt(host, "cost-sec-delegate", panelRoot -> {
                HTMLElement p = add(panelRoot, "section", "");
                p.className = "flow-panel cost-section";
                HTMLElement head = add(p, "header", "");
                head.className = "panel-head";
                HTMLElement titles = add(head, "div", "");
                add(titles, "p", "DELEGATE HARNESS USAGE").className = "eyebrow";
                add(titles, "h3", Labels.t("cost.s021", "런타임 하네스별 토큰 소비 및 재시도 효율"));
                add(head, "span", "").className = "panel-sub cost-sec-count";
                HTMLElement g = add(p, "div", "");
                g.className = "scheduler-grid";
            }, "delegate-shell");
            if (sec != null) {
                elemental2.dom.Element cnt = sec.querySelector(".cost-sec-count");
                if (cnt != null) cnt.textContent = byDelegate.size() + Labels.t("cost.s022", "개 하네스");
                HTMLElement grid = (HTMLElement) sec.querySelector(".scheduler-grid");
                java.util.Set<String> keepCards = new java.util.HashSet<>();
                for (JSONObject d : byDelegate) {
                    String cKey = "cost-delegate/" + str(d, "delegate") + "/" + str(d, "model_family");
                    keepCards.add(cKey);
                    panelAt(grid, cKey, panelRoot -> {
                        double rate = num(d, "first_pass_gate_rate");
                        HTMLElement c = subCardIn(panelRoot, str(d, "model_family"), str(d, "delegate"), pct(rate), rate >= 0.7 ? "active" : "neutral");
                        field(c, Labels.t("cost.s016", "총 실행 횟수"), Math.round(num(d, "runs_total")) + Labels.t("cost.s017", "회"));
                        field(c, Labels.t("cost.s018", "소비 토큰"), fmtInt(num(d, "tokens_used")));
                        field(c, Labels.t("cost.s019", "재시도 낭비 토큰"), fmtInt(num(d, "retry_waste_tokens")));
                        field(c, Labels.t("cost.s020", "1차 관문 통과"), Math.round(num(d, "first_pass_gates")) + " / " + Math.round(num(d, "gates_total")));
                    }, stripVolatileTimestamps(d));
                }
                pruneCostChildren(grid, keepCards);
            }
        }

        if (!activeCases.isEmpty()) {
            sortActiveCases(activeCases);
            int totalCases = activeCases.size();
            int totalPages = Math.max(1, (totalCases + casePageSize - 1) / casePageSize);
            if (casePage < 1) casePage = 1;
            if (casePage > totalPages) casePage = totalPages;
            int startIdx = (casePage - 1) * casePageSize;
            int endIdx = Math.min(totalCases, startIdx + casePageSize);
            List<JSONObject> pageCases = activeCases.subList(startIdx, endIdx);

            keepSections.add("cost-sec-case");
            HTMLElement sec = panelAt(host, "cost-sec-case", panelRoot -> {
                HTMLElement p = add(panelRoot, "section", "");
                p.className = "flow-panel cost-section";
                HTMLElement head = add(p, "header", "");
                head.className = "panel-head";
                HTMLElement titles = add(head, "div", "");
                add(titles, "p", "CASE APPETITE & COST").className = "eyebrow";
                add(titles, "h3", Labels.t("cost.s023", "케이스별 시간 및 비용 예산 소진 현황"));
                add(head, "span", "").className = "panel-sub cost-sec-count";
                HTMLElement g = add(p, "div", "");
                g.className = "scheduler-grid";
                HTMLElement pagerSlot = add(p, "div", "");
                pagerSlot.id = "cost-case-pagination";
                pagerSlot.className = "cost-pagination-slot";
            }, "case-shell");
            if (sec != null) {
                elemental2.dom.Element cnt = sec.querySelector(".cost-sec-count");
                if (cnt != null) {
                    String totalLabel = totalCases + Labels.t("cost.s024", "개 케이스");
                    cnt.textContent = totalPages > 1
                            ? Labels.t("cost.casePageRange", "{0}–{1} / {2}",
                                    String.valueOf(startIdx + 1), String.valueOf(endIdx), totalLabel)
                            : totalLabel;
                }
                HTMLElement grid = (HTMLElement) sec.querySelector(".scheduler-grid");
                grid.innerHTML = "";
                for (JSONObject cr : pageCases) {
                    String cid = str(cr, "case_id");
                    String cKey = "cost-case/" + cid;
                    String st = str(cr, "state");
                    double spentCost = num(cr, "spent_cost_usd");
                    double maxCost = num(cr, "max_cost_usd");
                    String tone = ("verified".equals(st) || "closed".equals(st)) ? "done"
                            : (isCaseBudgetWarn(cr) ? "warn" : "active");
                    HTMLElement c = cardIn(grid, cid + " / " + str(cr, "zone"), cid, st, tone);
                    c.setAttribute("data-panel-key", cKey);
                    makeCardTitleClickable(c, () -> gateway.navigate("/cases/" + URL.encodePathSegment(cid)));
                    field(c, Labels.t("cost.s025", "비용 소진"), "$" + fmtUsd(spentCost) + " / $" + fmtUsd(maxCost));
                    progress(c, spentCost, maxCost > 0 ? maxCost : 1.0);
                    field(c, Labels.t("cost.s026", "시간 소진"), Math.round(num(cr, "spent_minutes")) + " / " + Math.round(num(cr, "max_minutes")) + Labels.t("cost.s027", "분"));
                    field(c, Labels.t("cost.s018", "소비 토큰"), fmtInt(num(cr, "tokens_used"))
                            + " (" + Labels.t("cost.s028", "낭비 ") + fmtInt(num(cr, "retry_waste_tokens")) + ")");
                    field(c, Labels.t("cost.s029", "관문 통과"), Math.round(num(cr, "gates_passed")) + " / " + Math.round(num(cr, "gates_total"))
                            + " (" + pct(num(cr, "first_pass_gate_rate")) + ")");
                }
                HTMLElement pagerSlot = (HTMLElement) sec.querySelector("#cost-case-pagination");
                renderCasePagination(pagerSlot, totalCases, totalPages);
            }
        }

        if (!byRelease.isEmpty()) {
            keepSections.add("cost-sec-release");
            HTMLElement sec = panelAt(host, "cost-sec-release", panelRoot -> {
                HTMLElement p = add(panelRoot, "section", "");
                p.className = "flow-panel cost-section";
                HTMLElement head = add(p, "header", "");
                head.className = "panel-head";
                HTMLElement titles = add(head, "div", "");
                add(titles, "p", "RELEASE APPETITE & COST").className = "eyebrow";
                add(titles, "h3", Labels.t("cost.s030", "릴리즈별 시간·비용 한도 소진 현황"));
                add(head, "span", "").className = "panel-sub cost-sec-count";
                HTMLElement g = add(p, "div", "");
                g.className = "scheduler-grid";
            }, "release-shell");
            if (sec != null) {
                elemental2.dom.Element cnt = sec.querySelector(".cost-sec-count");
                if (cnt != null) cnt.textContent = byRelease.size() + Labels.t("cost.s031", "개 릴리즈");
                HTMLElement grid = (HTMLElement) sec.querySelector(".scheduler-grid");
                java.util.Set<String> keepCards = new java.util.HashSet<>();
                for (JSONObject rr : byRelease) {
                    String rid = str(rr, "release_id");
                    String cKey = "cost-release/" + rid;
                    keepCards.add(cKey);
                    panelAt(grid, cKey, panelRoot -> {
                        String ver = str(rr, "version");
                        String title = str(rr, "title");
                        String st = str(rr, "state");
                        double spentCost = num(rr, "spent_cost_usd");
                        double maxCost = num(rr, "max_cost_usd");
                        String tone = "released".equals(st) ? "done"
                                : ("rolled_back".equals(st) ? "error"
                                : (maxCost > 0 && spentCost > maxCost * 0.85 ? "warn" : "active"));
                        String heading = title.isEmpty() ? rid : (ver.isEmpty() ? title : (ver + " " + title));
                        HTMLElement c = cardIn(panelRoot, rid + " / " + Labels.t("cost.caseCount", "{0}개 케이스", String.valueOf(Math.round(num(rr, "case_count")))), heading, st, tone);
                        makeCardTitleClickable(c, () -> gateway.navigate("/releases"));
                        field(c, Labels.t("cost.s025", "비용 소진"), "$" + fmtUsd(spentCost) + " / $" + fmtUsd(maxCost));
                        progress(c, spentCost, maxCost > 0 ? maxCost : 1.0);
                        field(c, Labels.t("cost.s026", "시간 소진"), Math.round(num(rr, "spent_minutes")) + " / " + Math.round(num(rr, "max_minutes")) + Labels.t("cost.s027", "분"));
                        field(c, Labels.t("cost.s018", "소비 토큰"), fmtInt(num(rr, "tokens_used"))
                                + " (" + Labels.t("cost.s028", "낭비 ") + fmtInt(num(rr, "retry_waste_tokens")) + ")");
                        field(c, Labels.t("cost.s029", "관문 통과"), Math.round(num(rr, "gates_passed")) + " / " + Math.round(num(rr, "gates_total"))
                                + " (" + pct(num(rr, "first_pass_gate_rate")) + ")");
                    }, stripVolatileTimestamps(rr));
                }
                pruneCostChildren(grid, keepCards);
            }
        }
        pruneCostChildren(host, keepSections);
    }

    private void renderFilterToolbar() {
        HTMLElement bar = add(root(), "section", "");
        bar.id = "cost-filter-bar";
        bar.className = "flow-panel cost-filter-bar";

        HTMLElement chipsWrap = add(bar, "md-chip-set", "");
        chipsWrap.id = "cost-period-chips";
        chipsWrap.className = "cost-filter-chips";
        String[][] periods = new String[][]{
                {"all", Labels.t("cost.periodAll", "전체")},
                {"7d", Labels.t("cost.period7d", "최근 7일")},
                {"30d", Labels.t("cost.period30d", "최근 30일")}
        };
        SubscriptionBag costBag = SubscriptionBag.forCurrentPage();
        BehaviorSubject<String> activeWindow$ = BehaviorSubject.behavior(activeWindow);

        List<HTMLElement> periodChips = new java.util.ArrayList<>();
        for (String[] p : periods) {
            final String winKey = p[0];
            HTMLElement chip = add(chipsWrap, "md-filter-chip", "");
            chip.id = "cost-period-" + winKey;
            chip.setAttribute("data-period", winKey);
            chip.setAttribute("label", p[1]);
            boolean selected = winKey.equals(activeWindow);
            jsinterop.base.Js.asPropertyMap(chip).set("selected", selected);
            if (selected) chip.setAttribute("selected", "");
            periodChips.add(chip);
            chip.addEventListener("click", evt -> {
                if (winKey.equals(activeWindow$.getValue())) {
                    jsinterop.base.Js.asPropertyMap(chip).set("selected", true);
                    chip.setAttribute("selected", "");
                    return;
                }
                activeWindow$.next(winKey);
            });
        }
        costBag.add(activeWindow$.skip(1).distinctUntilChanged().switchMap(winKey -> {
            activeWindow = winKey;
            casePage = 1;
            for (HTMLElement c : periodChips) {
                boolean sel = winKey.equals(c.getAttribute("data-period"));
                jsinterop.base.Js.asPropertyMap(c).set("selected", sel);
                if (sel) c.setAttribute("selected", "");
                else c.removeAttribute("selected");
            }
            lastOrgImpact = null;
            if (resultsHost != null && lastPayload != null) {
                gateway.animateHeightChange(resultsHost, () -> renderFilteredSections(resultsHost, lastPayload));
            }
            if (orgImpactBody == null || !orgImpactBody.isConnected) {
                return Observable.<String>empty();
            }
            int windowDays = "7d".equals(winKey) ? 7 : 30;
            return RxHost.fromJsonCallback(cb -> gateway.loadOrgImpact("", windowDays, cb));
        }).subscribe(json -> {
            lastOrgImpactScope = lastZone + "|" + activeWindow;
            lastOrgImpact = parse(json);
            if (orgImpactBody != null && orgImpactBody.isConnected) {
                renderCostOrgImpactBody(orgImpactBody, lastOrgImpact);
            }
        }));

        HTMLElement searchField = add(bar, "md-outlined-text-field", "");
        searchField.id = "cost-target-search";
        searchField.className = "cost-filter-search";
        searchField.setAttribute("type", "search");
        String searchLbl = Labels.t("cost.searchPlaceholder", "컴패니언, 하네스, 케이스, 릴리즈 검색...");
        searchField.setAttribute("label", searchLbl);
        searchField.setAttribute("placeholder", searchLbl);
        Icons.slot(searchField, "leading-icon", Icons.MAGNIFYING_GLASS);
        if (!searchQuery.isEmpty()) setFieldValue(searchField, searchQuery);
        costBag.add(RxBindings.searchInput(searchField, 140).subscribe(q -> {
            searchQuery = q;
            casePage = 1;
            if (resultsHost != null && lastPayload != null) {
                gateway.animateHeightChange(resultsHost, () -> renderFilteredSections(resultsHost, lastPayload));
            }
        }));
    }

    private void renderCasePagination(HTMLElement slot, int totalCases, int totalPages) {
        if (slot == null) return;
        String activeId = "";
        if (DomGlobal.document.activeElement != null && slot.contains(DomGlobal.document.activeElement)) {
            activeId = DomGlobal.document.activeElement.id != null ? DomGlobal.document.activeElement.id : "";
        }
        slot.innerHTML = "";
        if (totalCases <= DEFAULT_CASE_PAGE_SIZE && casePageSize == DEFAULT_CASE_PAGE_SIZE) {
            slot.setAttribute("hidden", "");
            return;
        }
        slot.removeAttribute("hidden");
        HTMLElement nav = add(slot, "nav", "");
        nav.className = "cost-pagination-bar";
        nav.setAttribute("role", "navigation");
        nav.setAttribute("aria-label", Labels.t("cost.paginationAria", "케이스 비용 목록 페이지 탐색"));

        HTMLElement navGroup = add(nav, "div", "");
        navGroup.className = "cost-pagination-nav";

        HTMLElement prevBtn = add(navGroup, "md-outlined-button", Labels.t("cost.pagePrev", "이전"));
        prevBtn.id = "cost-case-prev";
        prevBtn.className = "cost-page-btn";
        prevBtn.setAttribute("aria-label", Labels.t("cost.pagePrev", "이전"));
        boolean prevDisabled = casePage <= 1;
        jsinterop.base.Js.asPropertyMap(prevBtn).set("disabled", prevDisabled);
        if (prevDisabled) prevBtn.setAttribute("disabled", "");
        prevBtn.addEventListener("click", e -> {
            if (casePage > 1) {
                casePage--;
                if (resultsHost != null && lastPayload != null) {
                    gateway.animateHeightChange(resultsHost, () -> renderFilteredSections(resultsHost, lastPayload));
                }
            }
        });

        HTMLElement info = add(navGroup, "span", Labels.t("cost.pageInfo", "{0} / {1} 페이지 (총 {2}건)",
                String.valueOf(casePage), String.valueOf(totalPages), String.valueOf(totalCases)));
        info.id = "cost-case-page-info";
        info.className = "cost-pagination-info";
        info.setAttribute("aria-live", "polite");

        HTMLElement nextBtn = add(navGroup, "md-outlined-button", Labels.t("cost.pageNext", "다음"));
        nextBtn.id = "cost-case-next";
        nextBtn.className = "cost-page-btn";
        nextBtn.setAttribute("aria-label", Labels.t("cost.pageNext", "다음"));
        boolean nextDisabled = casePage >= totalPages;
        jsinterop.base.Js.asPropertyMap(nextBtn).set("disabled", nextDisabled);
        if (nextDisabled) nextBtn.setAttribute("disabled", "");
        nextBtn.addEventListener("click", e -> {
            if (casePage < totalPages) {
                casePage++;
                if (resultsHost != null && lastPayload != null) {
                    gateway.animateHeightChange(resultsHost, () -> renderFilteredSections(resultsHost, lastPayload));
                }
            }
        });

        HTMLElement sizeGroup = add(nav, "div", "");
        sizeGroup.className = "cost-page-sizes";
        add(sizeGroup, "span", Labels.t("cost.pageSizeLabel", "표시")).className = "cost-page-size-label";
        HTMLElement sizeChips = add(sizeGroup, "md-chip-set", "");
        for (int sz : CASE_PAGE_SIZES) {
            final int targetSize = sz;
            HTMLElement chip = add(sizeChips, "md-filter-chip", "");
            chip.id = "cost-case-size-" + sz;
            chip.className = "cost-page-size-chip";
            chip.setAttribute("data-cost-page-size", String.valueOf(sz));
            chip.setAttribute("label", String.valueOf(sz));
            boolean sel = sz == casePageSize;
            jsinterop.base.Js.asPropertyMap(chip).set("selected", sel);
            if (sel) chip.setAttribute("selected", "");
            chip.addEventListener("click", e -> {
                if (casePageSize == targetSize) {
                    jsinterop.base.Js.asPropertyMap(chip).set("selected", true);
                    chip.setAttribute("selected", "");
                    return;
                }
                casePageSize = targetSize;
                casePage = 1;
                if (resultsHost != null && lastPayload != null) {
                    gateway.animateHeightChange(resultsHost, () -> renderFilteredSections(resultsHost, lastPayload));
                }
            });
        }

        if (!activeId.isEmpty()) {
            elemental2.dom.Element target = slot.querySelector("#" + activeId);
            if (target instanceof HTMLElement && !target.hasAttribute("disabled")) {
                ((HTMLElement) target).focus();
            } else if (!nextDisabled) {
                nextBtn.focus();
            } else if (!prevDisabled) {
                prevBtn.focus();
            }
        }
    }

    private static boolean isCaseBudgetWarn(JSONObject cr) {
        if (cr == null) return false;
        String st = str(cr, "state");
        if ("verified".equals(st) || "closed".equals(st)) return false;
        double spentCost = num(cr, "spent_cost_usd");
        double maxCost = num(cr, "max_cost_usd");
        double spentMin = num(cr, "spent_minutes");
        double maxMin = num(cr, "max_minutes");
        return (maxCost > 0 && spentCost > maxCost * 0.85) || (maxMin > 0 && spentMin > maxMin * 0.85);
    }

    private static double caseUtilizationRatio(JSONObject cr) {
        double spentCost = num(cr, "spent_cost_usd");
        double maxCost = num(cr, "max_cost_usd");
        double spentMin = num(cr, "spent_minutes");
        double maxMin = num(cr, "max_minutes");
        double cRatio = maxCost > 0 ? spentCost / maxCost : 0.0;
        double mRatio = maxMin > 0 ? spentMin / maxMin : 0.0;
        return Math.max(cRatio, mRatio);
    }

    private static double caseTimestampMillis(JSONObject cr) {
        String u = str(cr, "updated_at").trim();
        if (!u.isEmpty()) {
            double p = elemental2.core.JsDate.parse(u);
            if (!Double.isNaN(p)) return p;
        }
        String c = str(cr, "created_at").trim();
        if (!c.isEmpty()) {
            double p = elemental2.core.JsDate.parse(c);
            if (!Double.isNaN(p)) return p;
        }
        return 0.0;
    }

    private static void sortActiveCases(List<JSONObject> cases) {
        cases.sort((a, b) -> {
            boolean warnA = isCaseBudgetWarn(a);
            boolean warnB = isCaseBudgetWarn(b);
            if (warnA != warnB) return warnA ? -1 : 1;

            String stA = str(a, "state");
            String stB = str(b, "state");
            boolean doneA = "verified".equals(stA) || "closed".equals(stA);
            boolean doneB = "verified".equals(stB) || "closed".equals(stB);
            if (doneA != doneB) return doneA ? 1 : -1;

            int utilCmp = Double.compare(caseUtilizationRatio(b), caseUtilizationRatio(a));
            if (utilCmp != 0) return utilCmp;

            int costCmp = Double.compare(num(b, "spent_cost_usd"), num(a, "spent_cost_usd"));
            if (costCmp != 0) return costCmp;

            int tsCmp = Double.compare(caseTimestampMillis(b), caseTimestampMillis(a));
            if (tsCmp != 0) return tsCmp;

            return str(a, "case_id").compareTo(str(b, "case_id"));
        });
    }

    private static boolean matchesQuery(String q, String... fields) {
        if (q == null || q.isEmpty()) return true;
        for (String f : fields) {
            if (f != null && f.toLowerCase().contains(q)) return true;
        }
        return false;
    }

    private static long windowCutoffMillis(String window) {
        if ("7d".equals(window)) return (long) (elemental2.core.JsDate.now() - 7.0 * 86400000.0);
        if ("30d".equals(window)) return (long) (elemental2.core.JsDate.now() - 30.0 * 86400000.0);
        return 0L;
    }

    private static boolean matchesWindow(long cutoffMs, String... timestamps) {
        if (cutoffMs <= 0L) return true;
        boolean sawAnyTimestamp = false;
        for (String ts : timestamps) {
            if (ts == null || ts.trim().isEmpty()) continue;
            sawAnyTimestamp = true;
            double parsed = elemental2.core.JsDate.parse(ts.trim());
            if (!Double.isNaN(parsed) && parsed >= cutoffMs) return true;
        }
        return !sawAnyTimestamp;
    }

    private void renderSummaryPanel(double totalTokens, double retryWaste, double totalCost, double firstPassRate, JSONObject aq, JSONObject cache) {
        HTMLElement panel = add(root(), "section", "");
        panel.className = "flow-panel cost-kpi-panel";
        HTMLElement head = add(panel, "header", "");
        head.className = "panel-head";
        HTMLElement titles = add(head, "div", "");
        add(titles, "p", "USAGE & GOVERNANCE TELEMETRY").className = "eyebrow";
        add(titles, "h3", Labels.t("cost.s002", "구역 전체 토큰 비용 및 승인 심사 품질 요약"));

        boolean rubberStamp = aq != null && bool(aq, "rubber_stamp_warning");
        HTMLElement badge = add(head, "small", rubberStamp
                ? Labels.t("cost.s003", "고무도장 심사 경보")
                : Labels.t("cost.s004", "심사 품질 양호"));
        badge.setAttribute("data-tone", rubberStamp ? "error" : "done");

        HTMLElement strip = add(panel, "div", "");
        strip.className = "inbox-summary-grid kpi-strip";
        kpiCell(strip, Labels.t("cost.s005", "총 소비 토큰"), fmtInt(totalTokens), Icons.CHART_COLUMN);
        if (cache != null && num(cache, "input_tokens") > 0) {
            double input = num(cache, "input_tokens"), read = num(cache, "read_tokens");
            kpiCell(strip, Labels.t("cost.cacheHit", "측정된 입력 캐시 적중률"),
                    pct(read / input) + " (" + fmtInt(read) + " / " + fmtInt(input) + ")", Icons.CHART_COLUMN);
        }
        double wasteRatio = totalTokens > 0 ? (retryWaste / totalTokens) : 0;
        kpiCell(strip, Labels.t("cost.s006", "재시도 낭비 토큰"), fmtInt(retryWaste) + " (" + pct(wasteRatio) + ")", Icons.ARROWS_ROTATE);
        kpiCell(strip, Labels.t("cost.s007", "누적 지출 비용"), "$" + fmtUsd(totalCost), Icons.BOLT);
        kpiCell(strip, Labels.t("cost.s008", "1차 관문 통과율"), pct(firstPassRate), Icons.CIRCLE_CHECK_SOLID);

        if (aq != null) {
            long resolved = Math.round(num(aq, "total_resolved"));
            long fast = Math.round(num(aq, "high_risk_fast_approvals"));
            String auditSummary = resolved + Labels.t("cost.s009", "건 처리 (3초 미만 고위험 승인 ") + fast + Labels.t("cost.s010", "건)");
            kpiCell(strip, Labels.t("cost.s011", "관리자 승인 감사"), auditSummary,
                    rubberStamp ? Icons.TRIANGLE_EXCLAMATION_SOLID : Icons.SHIELD_CHECK_SOLID);
            if (rubberStamp) {
                HTMLElement alert = add(panel, "div", "");
                alert.className = "doc-drift-alert";
                Icons.inline(alert, Icons.TRIANGLE_EXCLAMATION_SOLID);
                alert.appendChild(DomGlobal.document.createTextNode(
                        Labels.t("cost.s012", "고위험 결정을 3초 미만에 승인했거나 권장안 무비판 수락 후 장애/롤백이 감지되었습니다 (사고율 ")
                                + pct(num(aq, "post_approval_incident_rate")) + Labels.t("cost.s013", ").")));
            }
        }
    }

    private static void kpiCell(HTMLElement grid, String label, String value, Icons.Icon icon) {
        HTMLElement cell = add(grid, "div", "");
        cell.className = "inbox-summary-cell";
        HTMLElement lbl = add(cell, "span", "");
        if (icon != null) Icons.inline(lbl, icon);
        lbl.appendChild(DomGlobal.document.createTextNode(label));
        add(cell, "strong", value);
    }

    private static String fmtInt(double v) {
        long n = Math.round(v);
        String s = String.valueOf(Math.abs(n));
        StringBuilder out = new StringBuilder();
        for (int i = 0; i < s.length(); i++) {
            if (i > 0 && (s.length() - i) % 3 == 0) out.append(',');
            out.append(s.charAt(i));
        }
        return (n < 0 ? "-" : "") + out;
    }

    private static String fmtUsd(double v) {
        long cents = Math.round(v * 100.0);
        long whole = cents / 100;
        long rem = Math.abs(cents % 100);
        return whole + "." + (rem < 10 ? "0" + rem : String.valueOf(rem));
    }

    private static String pct(double ratio) {
        long p = Math.round(ratio * 100.0);
        return p + "%";
    }

    private void renderOrgImpactSummaryPanel(String scopeKey) {
        HTMLElement section = add(root(), "section", "");
        section.className = "flow-panel cost-section cost-org-impact-panel";
        HTMLElement head = add(section, "header", "");
        head.className = "panel-head";
        HTMLElement titles = add(head, "div", "");
        add(titles, "p", "ORG OPTIMIZATION COST EFFICIENCY").className = "eyebrow";
        add(titles, "h3", Labels.t("cost.orgImpactTitle", "에이전트 구성 변경 전후 비용 효율 요약"));

        HTMLElement body = add(section, "div", "");
        body.className = "cost-org-impact-body";
        orgImpactBody = body;

        HTMLElement refreshBtn = add(head, "md-outlined-button", "");
        Icons.slot(refreshBtn, "icon", Icons.ARROWS_ROTATE);
        add(refreshBtn, "span", Labels.t("cost.orgImpactRefresh", "재평가"));
        refreshBtn.className = "cost-org-impact-refresh-btn";
        refreshBtn.addEventListener("click", e -> {
            int windowDays = "7d".equals(activeWindow) ? 7 : 30;
            gateway.loadOrgImpact("", windowDays, json -> {
                lastOrgImpactScope = scopeKey;
                lastOrgImpact = parse(json);
                renderCostOrgImpactBody(body, lastOrgImpact);
            });
        });

        if (!scopeKey.equals(lastOrgImpactScope) || lastOrgImpact == null) {
            renderCostOrgImpactBody(body, null);
            int windowDays = "7d".equals(activeWindow) ? 7 : 30;
            gateway.loadOrgImpact("", windowDays, json -> {
                lastOrgImpactScope = scopeKey;
                lastOrgImpact = parse(json);
                renderCostOrgImpactBody(body, lastOrgImpact);
            });
        } else {
            renderCostOrgImpactBody(body, lastOrgImpact);
        }
    }

    private void renderCostOrgImpactBody(HTMLElement body, JSONObject data) {
        body.innerHTML = "";
        if (data == null || data.size() == 0 || obj(data, "target_provision") == null) {
            add(body, "p", Labels.t("cost.orgImpactEmpty", "완료된 에이전트 구성 변경 이력이 없어 전후 비용 비교가 아직 없습니다.")).className = "org-impact-empty";
            return;
        }
        JSONObject before = obj(data, "before");
        JSONObject after = obj(data, "after");
        JSONObject delta = obj(data, "delta");
        List<JSONValue> confounders = values(data, "confounders");
        String rec = str(data, "recommendation");

        HTMLElement strip = add(body, "div", "");
        strip.className = "inbox-summary-grid kpi-strip";
        String costBefore = hasNumber(before, "cost_per_completed_case_usd") ? "$" + fmtUsd(before.get("cost_per_completed_case_usd").isNumber().doubleValue()) : "—";
        String costAfter = hasNumber(after, "cost_per_completed_case_usd") ? "$" + fmtUsd(after.get("cost_per_completed_case_usd").isNumber().doubleValue()) : "—";
        String costDelta = hasNumber(delta, "cost_per_completed_case_delta_pct") ? " (" + fmtSignedPct(delta.get("cost_per_completed_case_delta_pct").isNumber().doubleValue()) + ")" : "";
        kpiCell(strip, Labels.t("cost.orgImpactCostPerCase", "완료당 비용 (전 → 후)"), costBefore + " → " + costAfter + costDelta, Icons.BOLT);

        String tokBefore = hasNumber(before, "tokens_per_completed_case") ? fmtInt(before.get("tokens_per_completed_case").isNumber().doubleValue()) : "—";
        String tokAfter = hasNumber(after, "tokens_per_completed_case") ? fmtInt(after.get("tokens_per_completed_case").isNumber().doubleValue()) : "—";
        String tokDelta = hasNumber(delta, "tokens_per_completed_case_delta_pct") ? " (" + fmtSignedPct(delta.get("tokens_per_completed_case_delta_pct").isNumber().doubleValue()) + ")" : "";
        kpiCell(strip, Labels.t("cost.orgImpactTokensPerCase", "완료당 토큰 (전 → 후)"), tokBefore + " → " + tokAfter + tokDelta, Icons.CHART_COLUMN);

        long bSamples = before != null ? Math.round(num(before, "completed_cases")) : 0;
        long aSamples = after != null ? Math.round(num(after, "completed_cases")) : 0;
        kpiCell(strip, Labels.t("cost.orgImpactSamples", "비교 표본 (전 / 후)"), bSamples + " / " + aSamples, Icons.CIRCLE_CHECK_SOLID);

        String statusVal = "review_keep_or_reassign".equals(rec)
                ? Labels.t("cost.orgImpactReview", "현행 유지·재배치 재검토 권고")
                : Labels.t("cost.orgImpactImproved", "비용·효율 개선");
        kpiCell(strip, Labels.t("cost.orgImpactConfounders", "교란 요인 경고"),
                confounders.size() + " · " + statusVal,
                confounders.isEmpty() ? Icons.SHIELD_CHECK_SOLID : Icons.TRIANGLE_EXCLAMATION_SOLID);

        if (!confounders.isEmpty()) {
            HTMLElement cfWrap = add(body, "div", "");
            cfWrap.className = "org-impact-confounders";
            for (JSONValue cv : confounders) {
                JSONObject cf = cv == null ? null : cv.isObject();
                String msg = cf != null ? str(cf, "message").trim() : (cv != null && cv.isString() != null ? cv.isString().stringValue().trim() : "");
                if (msg.isEmpty()) continue;
                HTMLElement item = add(cfWrap, "div", msg);
                item.className = "org-impact-confounder";
            }
        }
    }

    private static boolean hasNumber(JSONObject o, String key) {
        return o != null && o.containsKey(key) && o.get(key) != null && o.get(key).isNumber() != null;
    }

    private static String fmtSignedPct(double ratio) {
        long p = Math.round(ratio * 100.0);
        return (p > 0 ? "+" : "") + p + "%";
    }
}
