package dev.sayaya.nerv.hub;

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
            empty(detail.isEmpty() ? "게시된 산출물이 없습니다." : "이 구역에서 해당 항목을 찾을 수 없습니다.");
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
            String badge = tainted ? "정제 필요" : (stale ? "재검토" : ("open".equals(zone) ? "공개본" : "정본"));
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
                    nodes.add(new FlowGraph.Node(resolved, resolved, "상위 참조 산출물", "", "참조", "neutral", -1, null));
                }
                edges.add(new FlowGraph.Edge(resolved, targetKey, "normal", "파생"));
            }
            String declassSrc = str(row, "declassified_from_uri");
            if (!declassSrc.isEmpty()) {
                String resolved = resolveRef(declassSrc, knownIds, latestByBase);
                if (!knownIds.containsKey(resolved)) {
                    knownIds.put(resolved, true);
                    nodes.add(new FlowGraph.Node(resolved, resolved, "반출 원본 산출물", "secure", "원본", "done", -1, null));
                }
                edges.add(new FlowGraph.Edge(resolved, targetKey, "dashed", "반출 승인"));
            }
        }

        FlowGraph.render(
                root(),
                "ARTIFACT LINEAGE GRAPH",
                "산출물 파생 · 반출 계보 그래프",
                "정본 파생(실선) · 비식별 공개 반출(점선)",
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
                "산출물 상태별 칸반 보드",
                "총 " + rows.size() + "건",
                "hub-board"
        );
        HTMLElement laneTainted = kanbanLane(lanes, "⚠ 오염 · 정제 대기", "error");
        HTMLElement laneStale = kanbanLane(lanes, "↻ 재검토 필요 (Stale)", "warn");
        HTMLElement laneClean = kanbanLane(lanes, "✓ 검증 정본 · 공개본", "done");

        for (JSONObject row : rows) {
            boolean tainted = "true".equals(str(row, "tainted"));
            boolean stale = "true".equals(str(row, "stale"));
            HTMLElement target = tainted ? laneTainted : (stale ? laneStale : laneClean);
            String originZone = str(row, "origin_zone");
            String tone = tainted ? "error" : (stale ? "warn" : ("open".equals(originZone) ? "active" : "done"));

            HTMLElement c = cardIn(target, str(row, "artifact_uri") + " @v" + str(row, "version"),
                    str(row, "title"), originZone, tone);
            field(c, "작성 에이전트", str(row, "producer_seat"));
            field(c, "출처 케이스", str(row, "source_case_id"));
            field(c, "검증 상태", tainted ? "정제 필요" : "오염 신호 없음");
            if (stale) field(c, "갱신 상태", "재검토 필요");
            JSONObject receipt = obj(row, "gate_receipt");
            if (receipt != null) {
                String receiptId = str(receipt, "receipt_id");
                String verifier = str(receipt, "verifier_delegate");
                if ("operator_bootstrap".equals(receiptId)) {
                    field(c, "등재 경로", "운영자 부트스트랩 (Gate 미실행)");
                } else if (!verifier.isEmpty()) {
                    field(c, "교차 검증", str(receipt, "producer_delegate") + " → " + verifier);
                }
            }
            if (!str(row, "sha256").isEmpty()) {
                field(c, "무결성 검증", "정본 내용 고정됨");
            }

            List<JSONValue> lineage = values(row, "derived_from");
            String declassSrc = str(row, "declassified_from_uri");
            if (!lineage.isEmpty() || !declassSrc.isEmpty()) {
                HTMLElement chips = add(c, "div", "");
                chips.className = "chips";
                if (!declassSrc.isEmpty()) {
                    HTMLElement chip = add(chips, "span", "반출 원본: " + declassSrc);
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
                add(reader, "summary", "산출물 본문 열람");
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
