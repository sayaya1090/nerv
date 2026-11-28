package dev.sayaya.nerv.hub;

import dev.sayaya.nerv.components.Labels;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.FlowGraph;
import elemental2.dom.HTMLElement;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

import static dev.sayaya.nerv.components.View.*;

public class Hub implements EntryPoint {
    public void onModuleLoad() { Host.register("hub", this::render); }

    private void render(String source, String detail) {
        JSONObject payload = parse(source);
        List<JSONObject> rows = new ArrayList<>();
        for (JSONValue value : values(payload, "artifacts")) {
            JSONObject row = value.isObject();
            if (row != null) rows.add(row);
        }
        if (rows.isEmpty()) {
            empty(detail.isEmpty() ? Labels.t("hub.s001", "게시된 산출물이 없습니다.") : Labels.t("hub.s002", "이 구역에서 해당 항목을 찾을 수 없습니다."));
            return;
        }

        renderLineageGraph(rows);
        renderHubKanban(rows);
    }

    private void renderLineageGraph(List<JSONObject> rows) {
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
            String badge = tainted ? Labels.t("hub.s003", "정제 필요") : (stale ? Labels.t("hub.s004", "재검토") : ("open".equals(zone) ? Labels.t("hub.s005", "공개본") : Labels.t("hub.s006", "정본")));
            String tone = tainted ? "error" : (stale ? "warn" : ("open".equals(zone) ? "active" : "done"));
            String caseId = str(row, "source_case_id");
            String meta = str(row, "producer_seat") + (caseId.isEmpty() ? "" : " · " + caseId);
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
                Labels.t("hub.s013", "산출물 파생 · 반출 계보 그래프"),
                Labels.t("hub.s014", "정본 파생(실선) · 비식별 공개 반출(점선)"),
                "lineage-graph",
                null,
                nodes,
                edges
        );
    }

    private void renderHubKanban(List<JSONObject> rows) {
        HTMLElement lanes = kanbanBoard(
                root(),
                "ARTIFACT STATUS KANBAN",
                Labels.t("hub.s015", "산출물 상태별 칸반 보드"),
                Labels.t("hub.s016", "총 ") + rows.size() + Labels.t("hub.s017", "건"),
                "hub-board"
        );
        HTMLElement laneTainted = kanbanLane(lanes, Labels.t("hub.s018", "⚠ 오염 · 정제 대기"), "error");
        HTMLElement laneStale = kanbanLane(lanes, Labels.t("hub.s019", "↻ 재검토 필요 (Stale)"), "warn");
        HTMLElement laneClean = kanbanLane(lanes, Labels.t("hub.s020", "✓ 검증 정본 · 공개본"), "done");

        for (JSONObject row : rows) {
            boolean tainted = "true".equals(str(row, "tainted"));
            boolean stale = "true".equals(str(row, "stale"));
            HTMLElement target = tainted ? laneTainted : (stale ? laneStale : laneClean);
            String originZone = str(row, "origin_zone");
            String tone = tainted ? "error" : (stale ? "warn" : ("open".equals(originZone) ? "active" : "done"));

            HTMLElement c = cardIn(target, str(row, "artifact_uri") + " @v" + str(row, "version"),
                    str(row, "title"), originZone, tone);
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
                HTMLElement chips = add(c, "div", "");
                chips.className = "chips";
                if (!declassSrc.isEmpty()) {
                    HTMLElement chip = add(chips, "span", Labels.t("hub.s032", "반출 원본: ") + declassSrc);
                    chip.className = "chip";
                }
                for (JSONValue item : lineage) {
                    if (item.isString() != null) {
                        HTMLElement chip = add(chips, "span", item.isString().stringValue());
                        chip.className = "chip";
                    }
                }
            }

            String content = str(row, "content");
            if (!content.isEmpty()) {
                HTMLElement reader = add(c, "details", "");
                reader.className = "doc-reader";
                add(reader, "summary", Labels.t("hub.s033", "산출물 본문 열람"));
                add(reader, "pre", content);
            }
        }
        finishKanban(lanes);
    }

    private static String resolveRef(String raw, Map<String, Boolean> knownIds, Map<String, String> latestByBase) {
        if (knownIds.containsKey(raw)) return raw;
        if (latestByBase.containsKey(raw)) return latestByBase.get(raw);
        return raw;
    }
}
