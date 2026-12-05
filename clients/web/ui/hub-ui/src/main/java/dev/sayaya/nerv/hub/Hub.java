package dev.sayaya.nerv.hub;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.FlowGraph;
import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import elemental2.dom.HTMLElement;
import elemental2.dom.NodeList;
import jsinterop.base.Js;

import java.util.ArrayList;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;

import static dev.sayaya.nerv.components.View.*;

public class Hub implements EntryPoint {
    private boolean showAllVersions = false;
    private String lastSource = "";
    private String lastDetail = "";

    public void onModuleLoad() { Host.register("hub", this::render); }

    private static int parseVer(String v) {
        try { return Integer.parseInt(v == null ? "0" : v.trim()); } catch (Exception e) { return 0; }
    }

    private void render(String source, String detail) {
        lastSource = source;
        lastDetail = detail;
        JSONObject payload = parse(source);
        List<JSONObject> allRows = new ArrayList<>();
        for (JSONValue value : values(payload, "artifacts")) {
            JSONObject row = value.isObject();
            if (row != null) allRows.add(row);
        }
        if (allRows.isEmpty()) {
            panel("empty", () -> empty(detail.isEmpty() ? Labels.t("hub.s001", "게시된 산출물이 없습니다.") : Labels.t("hub.s002", "이 구역에서 해당 항목을 찾을 수 없습니다.")));
            return;
        }

        Map<String, Integer> maxVerByKey = new LinkedHashMap<>();
        for (JSONObject row : allRows) {
            String k = str(row, "artifact_uri") + "|" + str(row, "origin_zone");
            int v = parseVer(str(row, "version"));
            Integer cur = maxVerByKey.get(k);
            if (cur == null || v > cur) maxVerByKey.put(k, v);
        }
        List<JSONObject> rows = new ArrayList<>();
        int supersededCount = 0;
        for (JSONObject row : allRows) {
            String k = str(row, "artifact_uri") + "|" + str(row, "origin_zone");
            int v = parseVer(str(row, "version"));
            boolean isLatest = maxVerByKey.get(k) != null && v == maxVerByKey.get(k);
            if (!isLatest) {
                supersededCount++;
                if (!showAllVersions) continue;
            }
            rows.add(row);
        }
        final int hiddenOld = supersededCount;

        JSONArray lineageSig = new JSONArray();
        for (JSONObject row : rows) {
            lineageSig.set(lineageSig.size(), fields(row, "artifact_uri", "version", "origin_zone", "tainted", "stale", "derived_from"));
        }
        JSONArray casesSig = new JSONArray();
        for (JSONValue cv : values(payload, "cases")) {
            if (cv.isObject() != null) casesSig.set(casesSig.size(), fields(cv.isObject(), "case_id", "goal"));
        }
        panel("lineage", () -> renderLineageGraph(rows, maxVerByKey), lineageSig, showAllVersions);
        panel("board", () -> renderHubKanban(rows, payload, maxVerByKey, hiddenOld), fields(payload, "artifacts", "deployment_tier"), casesSig, showAllVersions);
    }

    private void renderLineageGraph(List<JSONObject> rows, Map<String, Integer> maxVerByKey) {
        Map<String, String> latestByBase = new LinkedHashMap<>();
        List<FlowGraph.Node> nodes = new ArrayList<>();
        List<FlowGraph.Edge> edges = new ArrayList<>();
        Map<String, Boolean> knownIds = new LinkedHashMap<>();

        for (JSONObject row : rows) {
            String uri = str(row, "artifact_uri");
            String ver = str(row, "version");
            String key = uri + "@v" + ver;
            latestByBase.put(uri, key);
            knownIds.put(key, true);

            boolean tainted = "true".equals(str(row, "tainted"));
            boolean stale = "true".equals(str(row, "stale"));
            String zone = str(row, "origin_zone");
            Integer maxV = maxVerByKey.get(uri + "|" + zone);
            boolean isLatest = maxV == null || parseVer(ver) == maxV;
            String badge = tainted ? Labels.t("hub.s003", "정제 필요")
                    : (stale ? Labels.t("hub.s004", "재검토")
                    : (!isLatest ? "이전 버전"
                    : ("open".equals(zone) ? Labels.t("hub.s005", "공개본") : Labels.t("hub.s006", "정본"))));
            String tone = tainted ? "error" : (stale ? "warn" : (!isLatest ? "neutral" : ("open".equals(zone) ? "active" : "done")));
            String caseId = str(row, "source_case_id");
            String meta = str(row, "producer_seat") + (caseId.isEmpty() ? "" : " / " + caseId);
            Runnable onClick = caseId.isEmpty() ? null : () -> Host.go("/cases/" + URL.encodePathSegment(caseId));
            nodes.add(new FlowGraph.Node(key, key, str(row, "title"), meta, badge, tone, -1, onClick));
        }

        for (JSONObject row : rows) {
            String targetKey = str(row, "artifact_uri") + "@v" + str(row, "version");
            for (JSONValue item : values(row, "derived_from")) {
                if (item.isString() == null) continue;
                String rawRef = item.isString().stringValue();
                String resolved = resolveRef(rawRef, knownIds, latestByBase);
                if (!knownIds.containsKey(resolved)) {
                    knownIds.put(resolved, true);
                    nodes.add(new FlowGraph.Node(resolved, resolved, Labels.t("hub.s007", "상위 참조 산출물"), "", Labels.t("hub.s008", "참조"), "neutral", -1, null));
                }
                edges.add(new FlowGraph.Edge(resolved, targetKey, "normal", Labels.t("hub.s009", "파생")));
            }
            String declassSrc = str(row, "declassified_from_uri");
            if (!declassSrc.isEmpty()) {
                String resolved = resolveRef(declassSrc, knownIds, latestByBase);
                if (!knownIds.containsKey(resolved)) {
                    knownIds.put(resolved, true);
                    nodes.add(new FlowGraph.Node(resolved, resolved, Labels.t("hub.s010", "반출 원본 산출물"), "secure", Labels.t("hub.s011", "원본"), "done", -1, null));
                }
                edges.add(new FlowGraph.Edge(resolved, targetKey, "dashed", Labels.t("hub.s012", "반출 승인")));
            }
        }

        FlowGraph.render(
                root(),
                "ARTIFACT LINEAGE GRAPH",
                Labels.t("hub.s013", "산출물 파생 및 반출 계보 그래프"),
                Labels.t("hub.s014", "정본 파생(실선) / 비식별 공개 반출(점선)"),
                "lineage-graph",
                null,
                nodes,
                edges
        );
    }

    private void renderHubKanban(List<JSONObject> rows, JSONObject payload, Map<String, Integer> maxVerByKey, int supersededCount) {
        String tier = str(payload, "deployment_tier");
        boolean allowDeclass = Host.canManage()
                && "secure".equals(Host.currentZone())
                && !"airgapped".equals(tier)
                && !"vpc-private".equals(tier);
        String fallbackCaseId = "";
        for (JSONValue cv : values(payload, "cases")) {
            if (cv.isString() != null && !cv.isString().stringValue().isEmpty()) {
                fallbackCaseId = cv.isString().stringValue();
                break;
            }
        }

        HTMLElement lanes = kanbanBoard(
                root(),
                "ARTIFACT STATUS KANBAN",
                Labels.t("hub.s015", "산출물 상태별 칸반 보드"),
                Labels.t("hub.s016", "총 ") + rows.size() + Labels.t("hub.s017", "건")
                        + (supersededCount > 0 && !showAllVersions ? (" (이전 버전 " + supersededCount + "건 숨김)") : ""),
                "hub-board"
        );
        Element boardSection = (Element) lanes.parentElement;
        if (supersededCount > 0) {
            Element head = boardSection == null ? null : boardSection.querySelector(".panel-head");
            if (head != null) {
                action(head, showAllVersions ? "최신 정본만 보기" : ("이전 버전 " + supersededCount + "건 보기"), () -> {
                    showAllVersions = !showAllVersions;
                    if (!lastSource.isEmpty()) render(lastSource, lastDetail);
                }, false);
            }
        }

        // M3 Filter Chips live outside the card collection and filter across all cards in the board.
        Set<String> activeFilters = new HashSet<>();
        HTMLElement filterSet = add(boardSection, "md-chip-set", "");
        filterSet.className = "hub-filters";
        filterSet.setAttribute("aria-label", Labels.t("hub.s034", "산출물 상태 필터"));
        boardSection.insertBefore(filterSet, lanes);

        String[][] filterDefs = new String[][]{
                {"tainted", Labels.t("hub.s003", "정제 필요")},
                {"stale", Labels.t("hub.s026", "재검토 필요")},
                {"clean", Labels.t("hub.s035", "검증 정본 및 공개본")}
        };

        HTMLElement laneTainted = kanbanLaneWithIcon(lanes, stripLeadGlyph(Labels.t("hub.s018", "⚠ 오염 및 정제 대기")), "error", Icons.TRIANGLE_EXCLAMATION_SOLID);
        HTMLElement laneStale = kanbanLaneWithIcon(lanes, stripLeadGlyph(Labels.t("hub.s019", "↻ 재검토 필요 (Stale)")), "warn", Icons.ARROWS_ROTATE);
        HTMLElement laneClean = kanbanLaneWithIcon(lanes, stripLeadGlyph(Labels.t("hub.s020", "✓ 검증 정본 및 공개본")), "done", Icons.CIRCLE_CHECK_SOLID);

        Map<String, HTMLElement> cardByRef = new LinkedHashMap<>();
        List<HTMLElement> allCards = new ArrayList<>();
        for (JSONObject row : rows) {
            String uri = str(row, "artifact_uri");
            String ver = str(row, "version");
            String fullKey = uri + "@v" + ver;
            boolean tainted = "true".equals(str(row, "tainted"));
            boolean stale = "true".equals(str(row, "stale"));
            String bucket = tainted ? "tainted" : (stale ? "stale" : "clean");
            HTMLElement target = tainted ? laneTainted : (stale ? laneStale : laneClean);
            String originZone = str(row, "origin_zone");
            Integer maxV = maxVerByKey.get(uri + "|" + originZone);
            boolean isLatest = maxV == null || parseVer(ver) == maxV;
            String tone = tainted ? "error" : (stale ? "warn" : (!isLatest ? "neutral" : ("open".equals(originZone) ? "active" : "done")));
            String cardBadge = isLatest ? originZone : (originZone + " (이전 버전)");

            HTMLElement c = cardIn(target, uri + " @v" + ver,
                    str(row, "title"), cardBadge, tone);
            c.setAttribute("data-hub-bucket", bucket);
            c.setAttribute("data-artifact-ref", fullKey);
            cardByRef.put(fullKey, c);
            cardByRef.put(uri, c);
            allCards.add(c);

            field(c, Labels.t("hub.s021", "작성 에이전트"), str(row, "producer_seat"));
            field(c, Labels.t("hub.s022", "출처 케이스"), str(row, "source_case_id"));
            field(c, Labels.t("hub.s023", "검증 상태"), tainted ? Labels.t("hub.s003", "정제 필요") : Labels.t("hub.s024", "오염 신호 없음"));
            if (stale) field(c, Labels.t("hub.s025", "갱신 상태"), Labels.t("hub.s026", "재검토 필요"));
            JSONObject receipt = obj(row, "gate_receipt");
            if (receipt != null) {
                String receiptId = str(receipt, "receipt_id");
                String verifier = str(receipt, "verifier_delegate");
                if ("operator_bootstrap".equals(receiptId)) {
                    field(c, Labels.t("hub.s027", "등재 경로"), Labels.t("hub.s028", "운영자 부트스트랩 (Gate 미실행)"));
                } else if (!verifier.isEmpty()) {
                    field(c, Labels.t("hub.s029", "교차 검증"), str(receipt, "producer_delegate") + " → " + verifier);
                }
            }
            if (!str(row, "sha256").isEmpty()) {
                field(c, Labels.t("hub.s030", "무결성 검증"), Labels.t("hub.s031", "정본 내용 고정됨"));
            }

            List<JSONValue> lineage = values(row, "derived_from");
            String declassSrc = str(row, "declassified_from_uri");
            if (!lineage.isEmpty() || !declassSrc.isEmpty()) {
                HTMLElement chips = add(c, "md-chip-set", "");
                chips.className = "chips";
                if (!declassSrc.isEmpty()) {
                    appendLineageChip(chips, Labels.t("hub.s032", "반출 원본: ") + declassSrc, declassSrc, cardByRef);
                }
                for (JSONValue item : lineage) {
                    if (item.isString() != null) {
                        String ref = item.isString().stringValue();
                        appendLineageChip(chips, ref, ref, cardByRef);
                    }
                }
            }

            String content = str(row, "content");
            if (!content.isEmpty()) {
                HTMLElement reader = add(c, "details", "");
                reader.className = "doc-reader";
                HTMLElement sum = add(reader, "summary", "");
                Icons.inline(sum, Icons.FILE_LINES);
                add(sum, "span", Labels.t("hub.s033", "산출물 본문 열람"));
                add(reader, "pre", content);
            }

            if (allowDeclass && "secure".equals(originZone) && !tainted && !uri.endsWith(".public")) {
                String defCase = !str(row, "source_case_id").isEmpty() ? str(row, "source_case_id") : fallbackCaseId;
                HTMLElement dBox = add(c, "details", "");
                dBox.className = "inquiry-box declass-request-box";
                HTMLElement dSum = add(dBox, "summary", "");
                dSum.className = "form-summary";
                Icons.inline(dSum, Icons.SHIELD_CHECK);
                add(dSum, "span", Labels.t("hub.s037", "비식별 공개본(.public) 반출 요청"));

                HTMLElement dGrid = add(dBox, "div", "");
                dGrid.className = "form-grid";

                HTMLElement caseInput = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
                caseInput.className = "declass-case-input";
                caseInput.setAttribute("label", Labels.t("hub.s038", "심사 연결 케이스 ID"));
                caseInput.setAttribute("aria-label", Labels.t("hub.s038", "심사 연결 케이스 ID"));
                caseInput.setAttribute("placeholder", defCase.isEmpty() ? "CASE-18" : defCase);
                Icons.slot(caseInput, "leading-icon", Icons.FOLDER_OPEN);
                if (!defCase.isEmpty()) setFieldValue(caseInput, defCase);
                dGrid.appendChild(caseInput);

                HTMLElement sumInput = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
                sumInput.className = "declass-summary-input form-span-full";
                sumInput.setAttribute("type", "textarea");
                sumInput.setAttribute("rows", "3");
                sumInput.setAttribute("label", Labels.t("hub.s039", "비식별 공개 요약문 (시크릿/사내 호스트/5줄 초과 코드 금지)"));
                sumInput.setAttribute("aria-label", Labels.t("hub.s039", "비식별 공개 요약문 (시크릿/사내 호스트/5줄 초과 코드 금지)"));
                sumInput.setAttribute("placeholder", str(row, "title") + " — 공개 요약본");
                dGrid.appendChild(sumInput);

                HTMLElement dAct = add(dBox, "div", "");
                dAct.className = "form-actions";
                HTMLElement subBtn = actionWithIcon(dAct, Labels.t("hub.s040", "스캐너 검사 및 반출 상정"), () -> {
                    String cid = fieldValue(caseInput).trim();
                    String pubSummary = fieldValue(sumInput).trim();
                    if (cid.isEmpty()) { caseInput.focus(); return; }
                    if (pubSummary.isEmpty()) { sumInput.focus(); return; }
                    Host.requestDeclassify(cid, "", fullKey, pubSummary);
                }, true, Icons.SHIELD_CHECK, false);
                subBtn.classList.add("submit-declass-btn");
            }
        }

        Runnable applyFilter = () -> {
            for (HTMLElement c : allCards) {
                String b = c.getAttribute("data-hub-bucket");
                boolean hide = !activeFilters.isEmpty() && !activeFilters.contains(b);
                if (hide) c.setAttribute("hidden", "");
                else c.removeAttribute("hidden");
            }
            updateFilteredLaneCounts(lanes);
        };
        for (String[] def : filterDefs) {
            String key = def[0];
            HTMLElement fc = add(filterSet, "md-filter-chip", "");
            fc.className = "hub-filter-chip";
            fc.setAttribute("label", def[1]);
            Icons.slot(fc, "icon", "tainted".equals(key) ? Icons.TRIANGLE_EXCLAMATION : ("stale".equals(key) ? Icons.ARROWS_ROTATE : Icons.SHIELD_CHECK));
            fc.addEventListener("click", evt -> {
                boolean sel = Boolean.TRUE.equals(Js.asPropertyMap(fc).get("selected"));
                if (sel) activeFilters.add(key);
                else activeFilters.remove(key);
                applyFilter.run();
            });
        }
        finishKanban(lanes);
    }

    private static void appendLineageChip(HTMLElement chipSet, String label, String ref, Map<String, HTMLElement> cardByRef) {
        HTMLElement chip = add(chipSet, "md-assist-chip", "");
        chip.className = "lineage-chip";
        chip.setAttribute("label", label);
        Icons.slot(chip, "icon", Icons.CODE_BRANCH);
        chip.addEventListener("click", evt -> {
            HTMLElement target = cardByRef.get(ref);
            if (target != null) {
                target.scrollIntoView();
                target.setAttribute("data-live", "updated");
            }
        });
    }

    private static String stripLeadGlyph(String s) {
        if (s == null || s.length() < 2) return s == null ? "" : s;
        char c0 = s.charAt(0);
        return (c0 == '⚠' || c0 == '↻' || c0 == '✓') && s.charAt(1) == ' ' ? s.substring(2) : s;
    }

    private static void updateFilteredLaneCounts(HTMLElement lanesContainer) {
        NodeList<Element> laneEls = lanesContainer.querySelectorAll(".lane");
        for (int i = 0; i < laneEls.getLength(); i++) {
            Element lane = laneEls.getAt(i);
            Element body = lane.querySelector(".lane-body");
            Element count = lane.querySelector(".lane-count");
            if (body == null) continue;
            Element existingEmpty = body.querySelector(".lane-empty");
            if (existingEmpty != null && existingEmpty.parentNode != null) {
                existingEmpty.parentNode.removeChild(existingEmpty);
            }
            int visible = 0;
            NodeList<Element> cards = body.querySelectorAll("md-outlined-card");
            for (int j = 0; j < cards.getLength(); j++) {
                if (!cards.getAt(j).hasAttribute("hidden")) visible++;
            }
            if (count != null) count.textContent = String.valueOf(visible);
            if (visible == 0) {
                HTMLElement empty = add(body, "p", Labels.t("hub.s036", "필터 조건에 해당하는 산출물 없음"));
                empty.className = "lane-empty";
            }
        }
        syncKanbanCarousel(lanesContainer);
    }

    private static String resolveRef(String raw, Map<String, Boolean> knownIds, Map<String, String> latestByBase) {
        if (knownIds.containsKey(raw)) return raw;
        if (latestByBase.containsKey(raw)) return latestByBase.get(raw);
        return raw;
    }
}
