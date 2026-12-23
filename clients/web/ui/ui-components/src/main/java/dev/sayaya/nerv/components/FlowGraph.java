package dev.sayaya.nerv.components;

import dev.sayaya.nerv.bridge.Host;
import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import elemental2.dom.EventListener;
import elemental2.dom.HTMLElement;
import elemental2.dom.KeyboardEvent;
import jsinterop.base.Js;

import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Queue;
import java.util.Set;

/**
 * Renders an accessible, deterministic Material Design 3 SVG directed graph (DAG / pipeline flow).
 * Uses left-to-right horizontal stage progression on wide desktop viewports and automatically
 * switches to top-to-bottom vertical layout on narrow/mobile viewports.
 */
public final class FlowGraph {
    private static final String SVG_NS = "http://www.w3.org/2000/svg";
    private static final int HORIZONTAL_MIN_WIDTH = 760;
    private static final int DEFAULT_NODE_W = 228;
    private static final int NODE_H = 68;
    private static final int COL_GAP = 24;
    private static final int H_COL_GAP = 56;
    private static final int H_ROW_GAP = 16;
    private static final int H_HEADER_H = 26;
    private static final int SUBROW_GAP = 16;
    private static final int RANK_GAP = 46;
    private static final int PAD_X = 16;
    private static final int PAD_Y = 16;
    private static int markerSeq = 0;

    public static final class Chip {
        public final String label;
        public final String tone;
        public final Runnable onClick;

        public Chip(String label, String tone, Runnable onClick) {
            this.label = label == null ? "" : label;
            this.tone = tone == null || tone.isEmpty() ? "neutral" : tone;
            this.onClick = onClick;
        }
    }

    public static final class Node {
        public final String id;
        public final String code;
        public final String title;
        public final String meta;
        public final String badge;
        public final String tone;
        public final int explicitCol;
        public final Runnable onClick;
        public final boolean selectable;
        public final boolean selected;
        public final boolean selectionDisabled;
        public final String selectionTooltip;
        public final Runnable onToggleSelect;
        public final List<Chip> chips;

        public Node(String id, String code, String title, String meta, String badge, String tone, int explicitCol, Runnable onClick) {
            this(id, code, title, meta, badge, tone, explicitCol, onClick, false, false, false, "", null, null);
        }

        public Node(
                String id, String code, String title, String meta, String badge, String tone, int explicitCol, Runnable onClick,
                boolean selectable, boolean selected, boolean selectionDisabled, String selectionTooltip, Runnable onToggleSelect
        ) {
            this(id, code, title, meta, badge, tone, explicitCol, onClick, selectable, selected, selectionDisabled, selectionTooltip, onToggleSelect, null);
        }

        public Node(
                String id, String code, String title, String meta, String badge, String tone, int explicitCol, Runnable onClick,
                boolean selectable, boolean selected, boolean selectionDisabled, String selectionTooltip, Runnable onToggleSelect,
                List<Chip> chips
        ) {
            this.id = id == null ? "" : id;
            this.code = code == null ? "" : code;
            this.title = title == null ? "" : title;
            this.meta = meta == null ? "" : meta;
            this.badge = badge == null ? "" : badge;
            this.tone = tone == null || tone.isEmpty() ? "neutral" : tone;
            this.explicitCol = explicitCol;
            this.onClick = onClick;
            this.selectable = selectable;
            this.selected = selected;
            this.selectionDisabled = selectionDisabled;
            this.selectionTooltip = selectionTooltip == null ? "" : selectionTooltip;
            this.onToggleSelect = onToggleSelect;
            this.chips = chips == null ? java.util.Collections.emptyList() : chips;
        }

        public Node withChips(List<Chip> chips) {
            return new Node(id, code, title, meta, badge, tone, explicitCol, onClick, selectable, selected, selectionDisabled, selectionTooltip, onToggleSelect, chips);
        }
    }

    public static final class Edge {
        public final String fromId;
        public final String toId;
        public final String style; // "normal" | "active" | "warn" | "dashed"
        public final String label;

        public Edge(String fromId, String toId, String style, String label) {
            this.fromId = fromId == null ? "" : fromId;
            this.toId = toId == null ? "" : toId;
            this.style = style == null || style.isEmpty() ? "normal" : style;
            this.label = label == null ? "" : label;
        }
    }

    private static final class Pos {
        int rank;
        int colInGraph;
        int rowInGraph;
        double x;
        double y;
    }

    private FlowGraph() {}

    public static HTMLElement render(
            Element parent,
            String eyebrow,
            String heading,
            String subtitle,
            String svgClass,
            String[] colHeaders,
            List<Node> nodes,
            List<Edge> rawEdges
    ) {
        HTMLElement panel = View.add(parent, "section", "");
        panel.className = "stage-graph".equals(svgClass) ? "flow-panel case-stage-panel" : "flow-panel";
        HTMLElement head = View.add(panel, "header", "");
        head.className = "panel-head";
        HTMLElement titles = View.add(head, "div", "");
        if (eyebrow != null && !eyebrow.isEmpty()) {
            HTMLElement eb = View.add(titles, "p", eyebrow);
            eb.className = "eyebrow";
        }
        View.add(titles, "h3", heading);
        if (subtitle != null && !subtitle.isEmpty()) {
            HTMLElement sub = View.add(head, "span", subtitle);
            sub.className = "panel-sub";
        }

        if (nodes.isEmpty()) {
            HTMLElement emptyMsg = View.add(panel, "p", Labels.t("flow.s001", "표시할 그래프 노드가 없습니다."));
            emptyMsg.className = "lane-empty";
            return panel;
        }

        Map<String, Node> byId = new LinkedHashMap<>();
        for (Node n : nodes) {
            if (!n.id.isEmpty() && !byId.containsKey(n.id)) {
                byId.put(n.id, n);
            }
        }

        final List<Edge> edges = new ArrayList<>();
        Set<String> seenEdgeKeys = new LinkedHashSet<>();
        if (rawEdges != null) {
            for (Edge e : rawEdges) {
                if (e == null || e.fromId.isEmpty() || e.toId.isEmpty() || e.fromId.equals(e.toId)) continue;
                if (seenEdgeKeys.add(e.fromId + "\u0000" + e.toId)) {
                    edges.add(e);
                }
            }
        }

        Map<String, List<String>> incoming = new HashMap<>();
        for (Edge e : edges) {
            if (byId.containsKey(e.fromId) && byId.containsKey(e.toId) && !e.fromId.equals(e.toId)) {
                incoming.computeIfAbsent(e.toId, k -> new ArrayList<>()).add(e.fromId);
            }
        }

        Map<String, Integer> depthMemo = new HashMap<>();
        Map<String, Boolean> visiting = new HashMap<>();
        int maxRank = colHeaders != null && colHeaders.length > 0 ? colHeaders.length - 1 : 0;
        Map<Integer, List<Node>> ranks = new LinkedHashMap<>();

        for (Node n : byId.values()) {
            int r = n.explicitCol >= 0 ? n.explicitCol : computeDepth(n.id, byId, incoming, depthMemo, visiting);
            if (r > maxRank) maxRank = r;
            ranks.computeIfAbsent(r, k -> new ArrayList<>()).add(n);
        }

        orderRanksToMinimizeCrossings(ranks, maxRank, edges);

        HTMLElement scroll = View.add(panel, "div", "");
        scroll.className = "flow-scroll";

        int maxNodesInAnyRank = 1;
        for (List<Node> rNodes : ranks.values()) {
            if (rNodes != null && rNodes.size() > maxNodesInAnyRank) {
                maxNodesInAnyRank = rNodes.size();
            }
        }
        boolean hasAnyChips = false;
        for (Node n : byId.values()) {
            if (!n.chips.isEmpty()) {
                hasAnyChips = true;
                break;
            }
        }
        final boolean hasHeaders = colHeaders != null && colHeaders.length > 0;
        int renderedRanksCount = 0;
        for (int r = 0; r <= maxRank; r++) {
            List<Node> rNodes = ranks.get(r);
            if ((rNodes != null && !rNodes.isEmpty()) || hasHeaders) {
                renderedRanksCount++;
            }
        }
        final int baseNodeW = hasAnyChips ? 264 : DEFAULT_NODE_W;
        final int nodeH = hasAnyChips ? 84 : NODE_H;
        final int finalMaxRank = maxRank;
        final int finalMaxNodesInAnyRank = maxNodesInAnyRank;
        final int finalRenderedRanks = renderedRanksCount;
        final int[] lastSignature = new int[]{-1};

        Runnable drawSvg = () -> {
            int availW = measureAvailableWidth(panel, scroll);
            boolean useHorizontal = availW >= HORIZONTAL_MIN_WIDTH && finalRenderedRanks > 1;
            int maxPerRow = availW < 520
                    ? 1
                    : Math.max(1, (availW - PAD_X * 2 + COL_GAP) / (baseNodeW + COL_GAP));
            boolean singleColFlow = !useHorizontal && (maxPerRow == 1 || finalMaxNodesInAnyRank == 1);
            int nodeW = singleColFlow
                    ? Math.min(312, Math.max(204, availW - PAD_X * 2 - 12))
                    : baseNodeW;
            int sig = (useHorizontal ? 1 : 0) * 10000000 + maxPerRow * 10000 + nodeW;
            if (sig == lastSignature[0] && scroll.childElementCount > 0) return;
            lastSignature[0] = sig;
            scroll.textContent = "";
            Element svg = useHorizontal
                    ? buildHorizontalSvg(heading, svgClass, colHeaders, byId, ranks, finalMaxRank, edges, nodeW, nodeH)
                    : buildVerticalSvg(heading, svgClass, colHeaders, byId, ranks, finalMaxRank, edges, maxPerRow, nodeW, nodeH);
            scroll.appendChild(svg);
        };

        drawSvg.run();
        DomGlobal.requestAnimationFrame(ts -> {
            if (panel.isConnected) drawSvg.run();
        });

        final EventListener[] resizeHolder = new EventListener[1];
        resizeHolder[0] = evt -> {
            if (!panel.isConnected) {
                DomGlobal.window.removeEventListener("resize", resizeHolder[0]);
                return;
            }
            drawSvg.run();
        };
        DomGlobal.window.addEventListener("resize", resizeHolder[0]);
        registerCleanup(() -> DomGlobal.window.removeEventListener("resize", resizeHolder[0]));

        return panel;
    }

    private static void registerCleanup(Host.CleanupCallback fn) {
        try {
            Host.onPageCleanup(fn);
        } catch (Throwable ignored) {
            // Standalone unit harness without console.js falls back to lazy disconnect check on resize.
        }
    }

    private static int measureAvailableWidth(HTMLElement panel, HTMLElement scroll) {
        int sw = scroll.clientWidth;
        if (sw > 60) return Math.max(220, sw - 16);
        int pw = panel.clientWidth;
        if (pw > 60) return Math.max(220, pw - 40);
        int winW = DomGlobal.window.innerWidth;
        if (winW > 0) {
            return winW <= 760 ? Math.max(220, winW - 56) : Math.min(1040, Math.max(320, winW - 180));
        }
        return 760;
    }

    private static Element buildVerticalSvg(
            String heading,
            String svgClass,
            String[] colHeaders,
            Map<String, Node> byId,
            Map<Integer, List<Node>> ranks,
            int maxRank,
            List<Edge> edges,
            int maxPerRow,
            int nodeW,
            int nodeH
    ) {
        boolean hasHeaders = colHeaders != null && colHeaders.length > 0;
        int maxRowCols = 1;
        for (int r = 0; r <= maxRank; r++) {
            List<Node> rNodes = ranks.get(r);
            if (rNodes != null && !rNodes.isEmpty()) {
                int cols = Math.min(maxPerRow, rNodes.size());
                if (cols > maxRowCols) maxRowCols = cols;
            }
        }

        double contentCenterW = PAD_X * 2 + maxRowCols * nodeW + (maxRowCols - 1) * COL_GAP;

        Map<String, Pos> positions = new HashMap<>();
        List< double[] > headerBands = new ArrayList<>();
        List<String> headerTitles = new ArrayList<>();

        int rankGap = "stage-graph".equals(svgClass) ? 30 : RANK_GAP;
        double curY = PAD_Y;
        int visualRowCounter = 0;
        int renderedRanks = 0;
        for (int r = 0; r <= maxRank; r++) {
            List<Node> rNodes = ranks.get(r);
            if ((rNodes == null || rNodes.isEmpty()) && !hasHeaders) continue;
            if (renderedRanks > 0) {
                curY += rankGap;
            }
            renderedRanks++;

            if (hasHeaders) {
                String hdr = r < colHeaders.length ? colHeaders[r] : (Labels.t("flow.s002", "단계 ") + (r + 1));
                headerBands.add(new double[]{curY + 13});
                headerTitles.add(hdr);
                curY += 24;
            }

            if (rNodes == null || rNodes.isEmpty()) {
                continue;
            }

            int total = rNodes.size();
            for (int start = 0; start < total; start += maxPerRow) {
                if (start > 0) curY += SUBROW_GAP;
                int end = Math.min(total, start + maxPerRow);
                int count = end - start;
                double rowW = count * nodeW + (count - 1) * COL_GAP;
                double startX = Math.max(PAD_X, (contentCenterW - rowW) / 2.0);
                for (int idx = 0; idx < count; idx++) {
                    Node n = rNodes.get(start + idx);
                    Pos p = new Pos();
                    p.rank = r;
                    p.rowInGraph = visualRowCounter;
                    p.x = startX + idx * (nodeW + COL_GAP);
                    p.y = curY;
                    positions.put(n.id, p);
                }
                curY += nodeH;
                visualRowCounter++;
            }
        }

        Map<String, List<Integer>> vertOutBuckets = new HashMap<>();
        Map<String, List<Integer>> vertInBuckets = new HashMap<>();
        Map<String, List<Integer>> bypassOutBuckets = new HashMap<>();
        Map<String, List<Integer>> bypassInBuckets = new HashMap<>();
        List<Integer> bypassIndices = new ArrayList<>();
        for (int i = 0; i < edges.size(); i++) {
            Edge e = edges.get(i);
            Pos a = positions.get(e.fromId);
            Pos b = positions.get(e.toId);
            if (a == null || b == null || e.fromId.equals(e.toId)) continue;
            boolean downward = a.y + nodeH <= b.y + 1;
            boolean skipsRowSameCol = downward && (b.rowInGraph - a.rowInGraph > 1) && Math.abs(a.x - b.x) < 14;
            if (downward && !skipsRowSameCol) {
                vertOutBuckets.computeIfAbsent(e.fromId, k -> new ArrayList<>()).add(i);
                vertInBuckets.computeIfAbsent(e.toId, k -> new ArrayList<>()).add(i);
            } else {
                bypassIndices.add(i);
                bypassOutBuckets.computeIfAbsent(e.fromId, k -> new ArrayList<>()).add(i);
                bypassInBuckets.computeIfAbsent(e.toId, k -> new ArrayList<>()).add(i);
            }
        }

        Map<Integer, Integer> bypassLane = assignBypassLanes(bypassIndices, edges, positions, nodeH);
        int maxBypassLane = -1;
        for (Integer lane : bypassLane.values()) {
            if (lane != null && lane > maxBypassLane) maxBypassLane = lane;
        }
        int laneCount = maxBypassLane + 1;
        int rightExtra = laneCount > 0 ? (18 + laneCount * 14) : 0;
        int width = (int) Math.ceil(contentCenterW) + rightExtra;
        int height = (int) Math.ceil(curY + PAD_Y);
        String markerPrefix = "nerv-arrow-" + (++markerSeq) + "-";
        Element svg = createSvgShell(heading, "flow-vertical", svgClass, width, height, markerPrefix);

        for (int i = 0; i < headerBands.size(); i++) {
            double hy = headerBands.get(i)[0];
            Element rule = svgEl("line");
            rule.setAttribute("class", "flow-stage-rule");
            rule.setAttribute("x1", String.valueOf(PAD_X));
            rule.setAttribute("y1", String.valueOf(round(hy + 5)));
            rule.setAttribute("x2", String.valueOf(round(contentCenterW - PAD_X)));
            rule.setAttribute("y2", String.valueOf(round(hy + 5)));
            svg.appendChild(rule);

            Element label = svgEl("text");
            label.setAttribute("class", "flow-col-header");
            label.setAttribute("x", String.valueOf(PAD_X));
            label.setAttribute("y", String.valueOf(round(hy)));
            label.setAttribute("text-anchor", "start");
            label.textContent = headerTitles.get(i);
            svg.appendChild(label);
        }

        Map<Integer, Double> vertOutX = new HashMap<>();
        Map<Integer, Double> vertInX = new HashMap<>();
        Map<Integer, Double> bypassOutY = new HashMap<>();
        Map<Integer, Double> bypassInY = new HashMap<>();
        for (Map.Entry<String, List<Integer>> entry : vertOutBuckets.entrySet()) {
            List<Integer> list = entry.getValue();
            list.sort((i1, i2) -> {
                Pos b1 = positions.get(edges.get(i1).toId);
                Pos b2 = positions.get(edges.get(i2).toId);
                int c = Double.compare(b1.x, b2.x);
                return c != 0 ? c : Double.compare(b1.y, b2.y);
            });
            Pos a = positions.get(entry.getKey());
            for (int k = 0; k < list.size(); k++) {
                vertOutX.put(list.get(k), a.x + computePortOffset(k, list.size(), nodeW, 24.0));
            }
        }
        for (Map.Entry<String, List<Integer>> entry : vertInBuckets.entrySet()) {
            List<Integer> list = entry.getValue();
            list.sort((i1, i2) -> {
                Pos a1 = positions.get(edges.get(i1).fromId);
                Pos a2 = positions.get(edges.get(i2).fromId);
                int c = Double.compare(a1.x, a2.x);
                return c != 0 ? c : Double.compare(a1.y, a2.y);
            });
            Pos b = positions.get(entry.getKey());
            for (int k = 0; k < list.size(); k++) {
                vertInX.put(list.get(k), b.x + computePortOffset(k, list.size(), nodeW, 24.0));
            }
        }
        // Separate right-edge ports for bypass edges: incoming in upper half, outgoing in lower half.
        for (Map.Entry<String, List<Integer>> entry : bypassInBuckets.entrySet()) {
            List<Integer> list = entry.getValue();
            list.sort((i1, i2) -> Double.compare(positions.get(edges.get(i1).fromId).y, positions.get(edges.get(i2).fromId).y));
            Pos b = positions.get(entry.getKey());
            double topSpan = Math.max(12.0, nodeH * 0.44 - 10.0);
            for (int k = 0; k < list.size(); k++) {
                double y = list.size() == 1
                        ? (b.y + nodeH * 0.30)
                        : (b.y + 10.0 + computePortOffset(k, list.size(), topSpan, 2.0));
                bypassInY.put(list.get(k), y);
            }
        }
        for (Map.Entry<String, List<Integer>> entry : bypassOutBuckets.entrySet()) {
            List<Integer> list = entry.getValue();
            list.sort((i1, i2) -> Double.compare(positions.get(edges.get(i1).toId).y, positions.get(edges.get(i2).toId).y));
            Pos a = positions.get(entry.getKey());
            double botStart = a.y + nodeH * 0.56;
            double botSpan = Math.max(12.0, nodeH * 0.44 - 10.0);
            for (int k = 0; k < list.size(); k++) {
                double y = list.size() == 1
                        ? (a.y + nodeH * 0.70)
                        : (botStart + computePortOffset(k, list.size(), botSpan, 2.0));
                bypassOutY.put(list.get(k), y);
            }
        }

        Element edgeLayer = svgEl("g");
        edgeLayer.setAttribute("class", "flow-edges");
        for (int i = 0; i < edges.size(); i++) {
            Edge e = edges.get(i);
            Pos a = positions.get(e.fromId);
            Pos b = positions.get(e.toId);
            if (a == null || b == null || e.fromId.equals(e.toId)) continue;
            String styleKey = ("active".equals(e.style) || "warn".equals(e.style) || "dashed".equals(e.style)) ? e.style : "normal";
            Node targetNode = byId.get(e.toId);
            boolean liveFlow = "active".equals(styleKey) || (targetNode != null && isLiveTone(targetNode.tone));
            Element path = svgEl("path");
            path.setAttribute("class", "flow-edge " + styleKey + (liveFlow ? " is-live-flow" : ""));
            path.setAttribute("data-from", e.fromId);
            path.setAttribute("data-to", e.toId);
            path.setAttribute("marker-end", "url(#" + markerPrefix + styleKey + ")");

            double x1, y1, x2, y2, labelX, labelY;
            String anchor = "middle";
            String d;
            boolean isBypass = false;

            boolean downward = a.y + nodeH <= b.y + 1;
            boolean skipsRowSameCol = downward && (b.rowInGraph - a.rowInGraph > 1) && Math.abs(a.x - b.x) < 14;

            if (downward && !skipsRowSameCol) {
                x1 = vertOutX.containsKey(i) ? vertOutX.get(i) : (a.x + nodeW / 2.0);
                y1 = a.y + nodeH;
                x2 = vertInX.containsKey(i) ? vertInX.get(i) : (b.x + nodeW / 2.0);
                y2 = b.y - 4;
                double spanY = Math.max(8, y2 - y1);
                double spanX = x2 - x1;
                double dy = Math.min(spanY * 0.55, Math.max(12, spanY * 0.45));
                double bendX = Math.abs(spanX) > spanY * 1.1 ? spanX * 0.22 : 0;
                d = "M " + round(x1) + " " + round(y1)
                        + " C " + round(x1 + bendX) + " " + round(y1 + dy) + ", "
                        + round(x2 - bendX) + " " + round(y2 - dy) + ", "
                        + round(x2) + " " + round(y2);
                labelX = (x1 + x2) / 2.0;
                labelY = (y1 + y2) / 2.0 + 3;
                if (Math.abs(x1 - x2) < 18) {
                    labelX += 8;
                    anchor = "start";
                }
            } else {
                isBypass = true;
                // Rounded orthogonal side bypass with dedicated non-overlapping lane and separated in/out right-edge ports.
                x1 = a.x + nodeW;
                y1 = bypassOutY.containsKey(i) ? bypassOutY.get(i) : (a.y + nodeH * 0.70);
                x2 = b.x + nodeW + 4;
                y2 = bypassInY.containsKey(i) ? bypassInY.get(i) : (b.y + nodeH * 0.30);
                int lane = bypassLane.containsKey(i) ? bypassLane.get(i) : 0;
                double sideX = Math.min(width - 6, Math.max(a.x, b.x) + nodeW + 18 + lane * 14);
                double dySigned = y2 - y1;
                double r = Math.min(10, Math.min(Math.abs(dySigned) / 2.0, Math.max(4, (sideX - Math.max(x1, x2)) * 0.55)));
                if (Math.abs(dySigned) < 4) {
                    d = "M " + round(x1) + " " + round(y1)
                            + " L " + round(x2) + " " + round(y2);
                } else {
                    double dir = dySigned >= 0 ? 1.0 : -1.0;
                    d = "M " + round(x1) + " " + round(y1)
                            + " L " + round(sideX - r) + " " + round(y1)
                            + " Q " + round(sideX) + " " + round(y1) + ", " + round(sideX) + " " + round(y1 + dir * r)
                            + " L " + round(sideX) + " " + round(y2 - dir * r)
                            + " Q " + round(sideX) + " " + round(y2) + ", " + round(sideX - r) + " " + round(y2)
                            + " L " + round(x2) + " " + round(y2);
                }
                labelX = sideX - 4;
                labelY = (y1 + y2) / 2.0;
                anchor = "end";
            }
            path.setAttribute("d", d);
            if (!e.label.isEmpty()) {
                Element tip = svgEl("title");
                tip.textContent = e.label;
                path.appendChild(tip);
            }
            edgeLayer.appendChild(path);

            if (!e.label.isEmpty() && !(isBypass && maxRowCols == 1)) {
                Element et = svgEl("text");
                et.setAttribute("class", "flow-edge-label");
                et.setAttribute("data-from", e.fromId);
                et.setAttribute("data-to", e.toId);
                et.setAttribute("x", String.valueOf(round(labelX)));
                et.setAttribute("y", String.valueOf(round(labelY)));
                et.setAttribute("text-anchor", anchor);
                et.textContent = clip(e.label, 12);
                edgeLayer.appendChild(et);
            }
        }
        svg.appendChild(edgeLayer);

        svg.appendChild(renderNodeLayer(byId, positions, nodeW, nodeH));
        attachNodeHoverHighlight(svg);
        return svg;
    }

    private static Element buildHorizontalSvg(
            String heading,
            String svgClass,
            String[] colHeaders,
            Map<String, Node> byId,
            Map<Integer, List<Node>> ranks,
            int maxRank,
            List<Edge> edges,
            int nodeW,
            int nodeH
    ) {
        boolean hasHeaders = colHeaders != null && colHeaders.length > 0;
        List<Integer> activeRanks = new ArrayList<>();
        int maxNodesInCol = 1;
        for (int r = 0; r <= maxRank; r++) {
            List<Node> rNodes = ranks.get(r);
            if ((rNodes == null || rNodes.isEmpty()) && !hasHeaders) continue;
            activeRanks.add(r);
            if (rNodes != null && rNodes.size() > maxNodesInCol) {
                maxNodesInCol = rNodes.size();
            }
        }
        if (activeRanks.isEmpty()) activeRanks.add(0);

        int colGap = "stage-graph".equals(svgClass) ? 44 : H_COL_GAP;
        double headerOffset = hasHeaders ? H_HEADER_H : 0;
        double contentH = maxNodesInCol * nodeH + Math.max(0, maxNodesInCol - 1) * H_ROW_GAP;

        Map<String, Pos> positions = new HashMap<>();
        double[] colXs = new double[activeRanks.size()];
        String[] colTitles = new String[activeRanks.size()];

        for (int colIdx = 0; colIdx < activeRanks.size(); colIdx++) {
            int r = activeRanks.get(colIdx);
            double colX = PAD_X + colIdx * (nodeW + colGap);
            colXs[colIdx] = colX;
            if (hasHeaders) {
                colTitles[colIdx] = r < colHeaders.length ? colHeaders[r] : (Labels.t("flow.s002", "단계 ") + (r + 1));
            }
            List<Node> rNodes = ranks.get(r);
            if (rNodes == null || rNodes.isEmpty()) continue;

            double colStackH = rNodes.size() * nodeH + Math.max(0, rNodes.size() - 1) * H_ROW_GAP;
            double startY = PAD_Y + headerOffset + Math.max(0, (contentH - colStackH) / 2.0);
            for (int idx = 0; idx < rNodes.size(); idx++) {
                Node n = rNodes.get(idx);
                Pos p = new Pos();
                p.rank = r;
                p.colInGraph = colIdx;
                p.rowInGraph = idx;
                p.x = colX;
                p.y = startY + idx * (nodeH + H_ROW_GAP);
                positions.put(n.id, p);
            }
        }

        Map<String, List<Integer>> horizOutBuckets = new HashMap<>();
        Map<String, List<Integer>> horizInBuckets = new HashMap<>();
        List<Integer> horizBypassIndices = new ArrayList<>();
        for (int i = 0; i < edges.size(); i++) {
            Edge e = edges.get(i);
            Pos a = positions.get(e.fromId);
            Pos b = positions.get(e.toId);
            if (a == null || b == null || e.fromId.equals(e.toId)) continue;
            boolean forward = a.x + nodeW <= b.x + 1;
            boolean skipsColSameRow = forward && (b.colInGraph - a.colInGraph > 1) && Math.abs(a.y - b.y) < 14;
            if (forward && !skipsColSameRow) {
                horizOutBuckets.computeIfAbsent(e.fromId, k -> new ArrayList<>()).add(i);
                horizInBuckets.computeIfAbsent(e.toId, k -> new ArrayList<>()).add(i);
            } else {
                horizBypassIndices.add(i);
            }
        }
        Map<Integer, Integer> horizBypassLane = assignHorizontalBypassLanes(horizBypassIndices, edges, positions, nodeW);
        int maxHorizBypassLane = -1;
        for (Integer lane : horizBypassLane.values()) {
            if (lane != null && lane > maxHorizBypassLane) maxHorizBypassLane = lane;
        }
        int horizBypassLaneCount = maxHorizBypassLane + 1;
        int bottomExtra = horizBypassLaneCount > 0 ? (22 + horizBypassLaneCount * 14) : 0;
        int width = PAD_X * 2 + activeRanks.size() * nodeW + Math.max(0, activeRanks.size() - 1) * colGap;
        int height = (int) Math.ceil(PAD_Y * 2 + headerOffset + contentH + bottomExtra);
        String markerPrefix = "nerv-arrow-" + (++markerSeq) + "-";
        Element svg = createSvgShell(heading, "flow-horizontal", svgClass, width, height, markerPrefix);

        if (hasHeaders) {
            double hy = PAD_Y + 13;
            for (int i = 0; i < activeRanks.size(); i++) {
                double colX = colXs[i];
                Element rule = svgEl("line");
                rule.setAttribute("class", "flow-stage-rule");
                rule.setAttribute("x1", String.valueOf(round(colX)));
                rule.setAttribute("y1", String.valueOf(round(hy + 6)));
                rule.setAttribute("x2", String.valueOf(round(colX + nodeW)));
                rule.setAttribute("y2", String.valueOf(round(hy + 6)));
                svg.appendChild(rule);

                Element label = svgEl("text");
                label.setAttribute("class", "flow-col-header");
                label.setAttribute("x", String.valueOf(round(colX)));
                label.setAttribute("y", String.valueOf(round(hy)));
                label.setAttribute("text-anchor", "start");
                label.textContent = clipToPx(colTitles[i], Math.max(80, nodeW - 4), 6.8, 12.0);
                svg.appendChild(label);
            }
        }
        Map<Integer, Double> horizOutY = new HashMap<>();
        Map<Integer, Double> horizInY = new HashMap<>();
        Map<Integer, Double> horizLabelT = new HashMap<>();
        for (Map.Entry<String, List<Integer>> entry : horizOutBuckets.entrySet()) {
            List<Integer> list = entry.getValue();
            list.sort((i1, i2) -> {
                Pos b1 = positions.get(edges.get(i1).toId);
                Pos b2 = positions.get(edges.get(i2).toId);
                int c = Double.compare(b1.y, b2.y);
                return c != 0 ? c : Double.compare(b1.x, b2.x);
            });
            Pos a = positions.get(entry.getKey());
            for (int k = 0; k < list.size(); k++) {
                int edgeIdx = list.get(k);
                horizOutY.put(edgeIdx, a.y + computePortOffset(k, list.size(), nodeH, 14.0));
                if (list.size() > 1) {
                    horizLabelT.put(edgeIdx, 0.36 + 0.28 * ((double) k / (double) (list.size() - 1)));
                }
            }
        }
        for (Map.Entry<String, List<Integer>> entry : horizInBuckets.entrySet()) {
            List<Integer> list = entry.getValue();
            list.sort((i1, i2) -> {
                Pos a1 = positions.get(edges.get(i1).fromId);
                Pos a2 = positions.get(edges.get(i2).fromId);
                int c = Double.compare(a1.y, a2.y);
                return c != 0 ? c : Double.compare(a1.x, a2.x);
            });
            Pos b = positions.get(entry.getKey());
            for (int k = 0; k < list.size(); k++) {
                horizInY.put(list.get(k), b.y + computePortOffset(k, list.size(), nodeH, 14.0));
            }
        }

        Element edgeLayer = svgEl("g");
        edgeLayer.setAttribute("class", "flow-edges");
        for (int i = 0; i < edges.size(); i++) {
            Edge e = edges.get(i);
            Pos a = positions.get(e.fromId);
            Pos b = positions.get(e.toId);
            if (a == null || b == null || e.fromId.equals(e.toId)) continue;
            String styleKey = ("active".equals(e.style) || "warn".equals(e.style) || "dashed".equals(e.style)) ? e.style : "normal";
            Node targetNode = byId.get(e.toId);
            boolean liveFlow = "active".equals(styleKey) || (targetNode != null && isLiveTone(targetNode.tone));
            Element path = svgEl("path");
            path.setAttribute("class", "flow-edge " + styleKey + (liveFlow ? " is-live-flow" : ""));
            path.setAttribute("data-from", e.fromId);
            path.setAttribute("data-to", e.toId);
            path.setAttribute("marker-end", "url(#" + markerPrefix + styleKey + ")");

            double x1, y1, x2, y2, labelX, labelY;
            String d;

            boolean forward = a.x + nodeW <= b.x + 1;
            boolean skipsColSameRow = forward && (b.colInGraph - a.colInGraph > 1) && Math.abs(a.y - b.y) < 14;

            if (forward && !skipsColSameRow) {
                x1 = a.x + nodeW;
                y1 = horizOutY.containsKey(i) ? horizOutY.get(i) : (a.y + nodeH / 2.0);
                x2 = b.x - 6;
                y2 = horizInY.containsKey(i) ? horizInY.get(i) : (b.y + nodeH / 2.0);
                boolean steepLanding = Math.abs(y2 - y1) > 60 && (x2 - x1) > 28;
                double curveEndX = steepLanding ? (x2 - 8.0) : x2;
                double dx = Math.max(16, (curveEndX - x1) * 0.45);
                double cx1 = x1 + dx;
                double cx2 = curveEndX - dx;
                d = "M " + round(x1) + " " + round(y1)
                        + " C " + round(cx1) + " " + round(y1) + ", "
                        + round(cx2) + " " + round(y2) + ", "
                        + round(curveEndX) + " " + round(y2);
                if (steepLanding) {
                    d += " L " + round(x2) + " " + round(y2);
                }
                double t = horizLabelT.containsKey(i) ? horizLabelT.get(i) : 0.5;
                double mt = 1.0 - t;
                labelX = mt * mt * mt * x1 + 3.0 * mt * mt * t * cx1 + 3.0 * mt * t * t * cx2 + t * t * t * curveEndX;
                labelY = mt * mt * mt * y1 + 3.0 * mt * mt * t * y1 + 3.0 * mt * t * t * y2 + t * t * t * y2 - 6;
            } else {
                // Rounded orthogonal bottom bypass with dedicated Y lane and straight vertical arrowhead landing.
                x1 = a.x + nodeW * 0.62;
                y1 = a.y + nodeH;
                x2 = b.x + nodeW * 0.38;
                y2 = b.y + nodeH + 5;
                int lane = horizBypassLane.containsKey(i) ? horizBypassLane.get(i) : 0;
                double bypassY = Math.min(height - 8, Math.max(a.y, b.y) + nodeH + 20 + lane * 14);
                double dxSigned = x2 - x1;
                double r = Math.min(10, Math.min(Math.abs(dxSigned) / 2.0, Math.max(4, (bypassY - Math.max(y1, y2)) * 0.55)));
                if (Math.abs(dxSigned) < 4) {
                    d = "M " + round(x1) + " " + round(y1)
                            + " L " + round(x2) + " " + round(y2);
                } else {
                    double dir = dxSigned >= 0 ? 1.0 : -1.0;
                    d = "M " + round(x1) + " " + round(y1)
                            + " L " + round(x1) + " " + round(bypassY - r)
                            + " Q " + round(x1) + " " + round(bypassY) + ", " + round(x1 + dir * r) + " " + round(bypassY)
                            + " L " + round(x2 - dir * r) + " " + round(bypassY)
                            + " Q " + round(x2) + " " + round(bypassY) + ", " + round(x2) + " " + round(bypassY - r)
                            + " L " + round(x2) + " " + round(y2);
                }
                labelX = (x1 + x2) / 2.0;
                labelY = bypassY - 4;
            }
            path.setAttribute("d", d);
            edgeLayer.appendChild(path);

            if (!e.label.isEmpty()) {
                Element et = svgEl("text");
                et.setAttribute("class", "flow-edge-label");
                et.setAttribute("data-from", e.fromId);
                et.setAttribute("data-to", e.toId);
                et.setAttribute("x", String.valueOf(round(labelX)));
                et.setAttribute("y", String.valueOf(round(labelY)));
                et.setAttribute("text-anchor", "middle");
                et.textContent = clip(e.label, 12);
                edgeLayer.appendChild(et);
            }
        }
        svg.appendChild(edgeLayer);

        svg.appendChild(renderNodeLayer(byId, positions, nodeW, nodeH));
        attachNodeHoverHighlight(svg);
        return svg;
    }

    static Map<Integer, Integer> assignBypassLanes(
            List<Integer> bypassIndices,
            List<Edge> edges,
            Map<String, Pos> positions,
            int nodeH) {
        Map<Integer, Integer> lanes = new HashMap<>();
        if (bypassIndices == null || bypassIndices.isEmpty()) return lanes;

        List<Integer> sorted = new ArrayList<>(bypassIndices);
        sorted.sort((i1, i2) -> {
            Pos a1 = positions.get(edges.get(i1).fromId);
            Pos b1 = positions.get(edges.get(i1).toId);
            Pos a2 = positions.get(edges.get(i2).fromId);
            Pos b2 = positions.get(edges.get(i2).toId);
            double span1 = Math.abs(b1.y - a1.y);
            double span2 = Math.abs(b2.y - a2.y);
            int c = Double.compare(span1, span2);
            if (c != 0) return c;
            return Double.compare(Math.min(a1.y, b1.y), Math.min(a2.y, b2.y));
        });

        // Each lane holds occupied vertical [top, bottom] intervals.
        List<List<double[]>> laneIntervals = new ArrayList<>();
        for (int idx : sorted) {
            Pos a = positions.get(edges.get(idx).fromId);
            Pos b = positions.get(edges.get(idx).toId);
            double top = Math.min(a.y, b.y) + 6.0;
            double bot = Math.max(a.y, b.y) + nodeH - 6.0;
            int chosen = -1;
            for (int l = 0; l < laneIntervals.size(); l++) {
                boolean overlaps = false;
                for (double[] iv : laneIntervals.get(l)) {
                    if (top < iv[1] && bot > iv[0]) {
                        overlaps = true;
                        break;
                    }
                }
                if (!overlaps) {
                    chosen = l;
                    break;
                }
            }
            if (chosen < 0) {
                chosen = laneIntervals.size();
                laneIntervals.add(new ArrayList<>());
            }
            laneIntervals.get(chosen).add(new double[]{top, bot});
            lanes.put(idx, chosen);
        }
        return lanes;
    }

    static Map<Integer, Integer> assignHorizontalBypassLanes(
            List<Integer> bypassIndices,
            List<Edge> edges,
            Map<String, Pos> positions,
            int nodeW) {
        Map<Integer, Integer> lanes = new HashMap<>();
        if (bypassIndices == null || bypassIndices.isEmpty()) return lanes;

        List<Integer> sorted = new ArrayList<>(bypassIndices);
        sorted.sort((i1, i2) -> {
            Pos a1 = positions.get(edges.get(i1).fromId);
            Pos b1 = positions.get(edges.get(i1).toId);
            Pos a2 = positions.get(edges.get(i2).fromId);
            Pos b2 = positions.get(edges.get(i2).toId);
            double span1 = Math.abs(b1.x - a1.x);
            double span2 = Math.abs(b2.x - a2.x);
            int c = Double.compare(span1, span2);
            if (c != 0) return c;
            return Double.compare(Math.min(a1.x, b1.x), Math.min(a2.x, b2.x));
        });

        List<List<double[]>> laneIntervals = new ArrayList<>();
        for (int idx : sorted) {
            Pos a = positions.get(edges.get(idx).fromId);
            Pos b = positions.get(edges.get(idx).toId);
            double left = Math.min(a.x, b.x) + 6.0;
            double right = Math.max(a.x, b.x) + nodeW - 6.0;
            int chosen = -1;
            for (int l = 0; l < laneIntervals.size(); l++) {
                boolean overlaps = false;
                for (double[] iv : laneIntervals.get(l)) {
                    if (left < iv[1] && right > iv[0]) {
                        overlaps = true;
                        break;
                    }
                }
                if (!overlaps) {
                    chosen = l;
                    break;
                }
            }
            if (chosen < 0) {
                chosen = laneIntervals.size();
                laneIntervals.add(new ArrayList<>());
            }
            laneIntervals.get(chosen).add(new double[]{left, right});
            lanes.put(idx, chosen);
        }
        return lanes;
    }

    static double computePortOffset(int index, int count, double span, double margin) {
        if (count <= 1) return span / 2.0;
        double safeMargin = Math.min(margin, span * 0.35);
        double usable = Math.max(8.0, span - 2.0 * safeMargin);
        return safeMargin + usable * ((double) index / (double) (count - 1));
    }

    private static void attachNodeHoverHighlight(Element svg) {
        if (svg == null) return;
        elemental2.dom.NodeList<Element> nodeEls = svg.querySelectorAll(".flow-node[data-node-id]");
        if (nodeEls == null || nodeEls.length == 0) return;

        Runnable clearFocus = () -> {
            svg.classList.remove("has-node-focus");
            elemental2.dom.NodeList<Element> active = svg.querySelectorAll(".is-connected");
            for (int i = 0; i < active.length; i++) {
                Element el = active.item(i);
                if (el != null) el.classList.remove("is-connected");
            }
        };

        for (int i = 0; i < nodeEls.length; i++) {
            Element nodeEl = nodeEls.item(i);
            if (nodeEl == null) continue;
            final String nodeId = nodeEl.getAttribute("data-node-id");
            if (nodeId == null || nodeId.isEmpty()) continue;

            Runnable applyFocus = () -> {
                clearFocus.run();
                svg.classList.add("has-node-focus");
                Set<String> connectedNodes = new HashSet<>();
                connectedNodes.add(nodeId);

                elemental2.dom.NodeList<Element> edgeEls = svg.querySelectorAll(".flow-edge[data-from], .flow-edge-label[data-from]");
                for (int j = 0; j < edgeEls.length; j++) {
                    Element edgeEl = edgeEls.item(j);
                    if (edgeEl == null) continue;
                    String from = edgeEl.getAttribute("data-from");
                    String to = edgeEl.getAttribute("data-to");
                    if (nodeId.equals(from) || nodeId.equals(to)) {
                        edgeEl.classList.add("is-connected");
                        if (from != null && !from.isEmpty()) connectedNodes.add(from);
                        if (to != null && !to.isEmpty()) connectedNodes.add(to);
                    }
                }
                for (int j = 0; j < nodeEls.length; j++) {
                    Element cand = nodeEls.item(j);
                    if (cand != null && connectedNodes.contains(cand.getAttribute("data-node-id"))) {
                        cand.classList.add("is-connected");
                    }
                }
            };

            nodeEl.addEventListener("mouseenter", evt -> applyFocus.run());
            nodeEl.addEventListener("focusin", evt -> applyFocus.run());
            nodeEl.addEventListener("mouseleave", evt -> clearFocus.run());
            nodeEl.addEventListener("focusout", evt -> clearFocus.run());
        }
    }

    private static Element createSvgShell(
            String heading,
            String orientationClass,
            String svgClass,
            int width,
            int height,
            String markerPrefix
    ) {
        Element svg = DomGlobal.document.createElementNS(SVG_NS, "svg");
        svg.setAttribute("class", "flow-svg " + orientationClass + " " + (svgClass == null ? "" : svgClass));
        svg.setAttribute("viewBox", "0 0 " + width + " " + height);
        svg.setAttribute("width", String.valueOf(width));
        svg.setAttribute("height", String.valueOf(height));
        svg.setAttribute("role", "img");
        svg.setAttribute("aria-label", heading);

        Element defs = svgEl("defs");
        defs.appendChild(arrowMarker(markerPrefix + "normal", "flow-arrow"));
        defs.appendChild(arrowMarker(markerPrefix + "active", "flow-arrow active"));
        defs.appendChild(arrowMarker(markerPrefix + "warn", "flow-arrow warn"));
        defs.appendChild(arrowMarker(markerPrefix + "dashed", "flow-arrow dashed"));
        svg.appendChild(defs);
        return svg;
    }

    private static boolean isLiveTone(String tone) {
        return "active".equals(tone) || "running".equals(tone);
    }

    private static Element renderNodeLayer(Map<String, Node> byId, Map<String, Pos> positions, int nodeW, int nodeH) {
        Element nodeLayer = svgEl("g");
        nodeLayer.setAttribute("class", "flow-nodes");
        for (Node n : byId.values()) {
            Pos p = positions.get(n.id);
            if (p == null) continue;
            Element g = svgEl("g");
            g.setAttribute("class", "flow-node"
                    + (n.onClick != null ? " clickable" : "")
                    + (n.selected ? " is-selected" : "")
                    + (isLiveTone(n.tone) ? " is-live-node" : ""));
            g.setAttribute("data-tone", n.tone);
            g.setAttribute("data-node-id", n.id);
            g.setAttribute("transform", "translate(" + round(p.x) + "," + round(p.y) + ")");

            Element tip = svgEl("title");
            tip.textContent = n.code + " — " + n.title + (n.meta.isEmpty() ? "" : " (" + n.meta + ")");
            g.appendChild(tip);

            Element box = svgEl("rect");
            box.setAttribute("class", "flow-node-box");
            box.setAttribute("width", String.valueOf(nodeW));
            box.setAttribute("height", String.valueOf(nodeH));
            box.setAttribute("rx", "6");
            box.setAttribute("ry", "6");
            g.appendChild(box);

            int codeStartX = 12;
            if (n.selectable) {
                codeStartX = 34;
                Element chkGroup = svgEl("g");
                chkGroup.setAttribute("class", "flow-node-check" + (n.selected ? " checked" : "") + (n.selectionDisabled ? " disabled" : ""));
                chkGroup.setAttribute("transform", "translate(10, 9)");
                if (!n.selectionTooltip.isEmpty()) {
                    Element ctip = svgEl("title");
                    ctip.textContent = n.selectionTooltip;
                    chkGroup.appendChild(ctip);
                }
                Element hit = svgEl("rect");
                hit.setAttribute("x", "-3");
                hit.setAttribute("y", "-3");
                hit.setAttribute("width", "22");
                hit.setAttribute("height", "22");
                hit.setAttribute("fill", "transparent");
                chkGroup.appendChild(hit);

                Element cbox = svgEl("rect");
                cbox.setAttribute("class", "flow-node-check-box");
                cbox.setAttribute("width", "16");
                cbox.setAttribute("height", "16");
                cbox.setAttribute("rx", "3");
                cbox.setAttribute("ry", "3");
                chkGroup.appendChild(cbox);

                Element mark = svgEl("path");
                mark.setAttribute("class", "flow-node-check-mark");
                mark.setAttribute("d", "M3.5 8.2 L6.7 11.4 L12.8 4.8");
                mark.setAttribute("fill", "none");
                mark.setAttribute("stroke-width", "2.1");
                mark.setAttribute("stroke-linecap", "round");
                mark.setAttribute("stroke-linejoin", "round");
                chkGroup.appendChild(mark);
                chkGroup.addEventListener("click", evt -> {
                    evt.stopPropagation();
                    evt.preventDefault();
                    if (!chkGroup.classList.contains("disabled") && n.onToggleSelect != null) {
                        n.onToggleSelect.run();
                    }
                });
                g.appendChild(chkGroup);
            }

            int bw = 0;
            String clippedBadge = "";
            if (!n.badge.isEmpty()) {
                int maxBadgePx = Math.min(110, Math.max(48, nodeW / 2 - 16));
                clippedBadge = clipToPx(n.badge, maxBadgePx, 6.2, 11.0);
                bw = Math.max(46, Math.min(maxBadgePx + 14, (int) Math.ceil(approxTextPx(clippedBadge, 6.2, 11.0)) + 14));
            }

            Element codeText = svgEl("text");
            codeText.setAttribute("class", "flow-node-code");
            codeText.setAttribute("x", String.valueOf(codeStartX));
            codeText.setAttribute("y", "20");
            codeText.textContent = clipToPx(n.code, Math.max(48, nodeW - codeStartX - (bw > 0 ? bw + 16 : 12)), 6.8, 11.5);
            g.appendChild(codeText);

            if (!n.badge.isEmpty()) {
                Element pill = svgEl("rect");
                pill.setAttribute("class", "flow-node-pill");
                pill.setAttribute("x", String.valueOf(nodeW - bw - 10));
                pill.setAttribute("y", "8");
                pill.setAttribute("width", String.valueOf(bw));
                pill.setAttribute("height", "18");
                pill.setAttribute("rx", "4");
                pill.setAttribute("ry", "4");
                g.appendChild(pill);

                Element bt = svgEl("text");
                bt.setAttribute("class", "flow-node-badge");
                bt.setAttribute("x", String.valueOf(nodeW - 10 - bw / 2));
                bt.setAttribute("y", "20");
                bt.setAttribute("text-anchor", "middle");
                bt.textContent = clippedBadge;
                g.appendChild(bt);
            }

            Element titleText = svgEl("text");
            titleText.setAttribute("class", "flow-node-title");
            titleText.setAttribute("x", "12");
            titleText.setAttribute("y", "41");
            titleText.textContent = clipToPx(n.title, Math.max(110, nodeW - 24), 7.3, 13.0);
            g.appendChild(titleText);

            if (!n.chips.isEmpty()) {
                int chipX = 12;
                int maxChipRight = nodeW - 10;
                for (Chip ch : n.chips) {
                    if (ch == null || ch.label.isEmpty()) continue;
                    int rem = maxChipRight - chipX;
                    if (rem < 34) break;
                    String clipped = clipToPx(ch.label, rem - 14, 6.0, 10.5);
                    int cw = Math.max(30, Math.min(rem, (int) Math.ceil(approxTextPx(clipped, 6.0, 10.5)) + 14));
                    Element cg = svgEl("g");
                    cg.setAttribute("class", "flow-node-chip" + (ch.onClick != null ? " clickable" : ""));
                    cg.setAttribute("data-chip-tone", ch.tone);
                    cg.setAttribute("transform", "translate(" + chipX + ",54)");
                    Element cTip = svgEl("title");
                    cTip.textContent = ch.label;
                    cg.appendChild(cTip);
                    Element cRect = svgEl("rect");
                    cRect.setAttribute("class", "flow-node-chip-bg");
                    cRect.setAttribute("width", String.valueOf(cw));
                    cRect.setAttribute("height", "20");
                    cRect.setAttribute("rx", "10");
                    cRect.setAttribute("ry", "10");
                    cg.appendChild(cRect);
                    Element cTxt = svgEl("text");
                    cTxt.setAttribute("class", "flow-node-chip-txt");
                    cTxt.setAttribute("x", String.valueOf(cw / 2));
                    cTxt.setAttribute("y", "13.5");
                    cTxt.setAttribute("text-anchor", "middle");
                    cTxt.textContent = clipped;
                    cg.appendChild(cTxt);
                    if (ch.onClick != null) {
                        cg.addEventListener("click", evt -> {
                            evt.stopPropagation();
                            evt.preventDefault();
                            ch.onClick.run();
                        });
                    }
                    g.appendChild(cg);
                    chipX += cw + 6;
                }
            } else if (!n.meta.isEmpty()) {
                Element metaText = svgEl("text");
                metaText.setAttribute("class", "flow-node-meta");
                metaText.setAttribute("x", "12");
                metaText.setAttribute("y", "57");
                metaText.textContent = clipToPx(n.meta, Math.max(110, nodeW - 24), 6.6, 11.5);
                g.appendChild(metaText);
            }

            if (n.onClick != null) {
                g.setAttribute("role", "link");
                g.setAttribute("tabindex", "0");
                g.addEventListener("click", evt -> n.onClick.run());
                g.addEventListener("keydown", evt -> {
                    KeyboardEvent ke = Js.uncheckedCast(evt);
                    if ("Enter".equals(ke.key) || " ".equals(ke.key)) {
                        evt.preventDefault();
                        n.onClick.run();
                    }
                });
            }
            nodeLayer.appendChild(g);
        }
        return nodeLayer;
    }

    private static int computeDepth(
            String id,
            Map<String, Node> byId,
            Map<String, List<String>> incoming,
            Map<String, Integer> memo,
            Map<String, Boolean> visiting
    ) {
        if (memo.containsKey(id)) return memo.get(id);
        if (Boolean.TRUE.equals(visiting.get(id))) return 0;
        visiting.put(id, true);
        int best = 0;
        List<String> parents = incoming.get(id);
        if (parents != null) {
            for (String p : parents) {
                if (!byId.containsKey(p)) continue;
                int d = computeDepth(p, byId, incoming, memo, visiting) + 1;
                if (d > best) best = d;
            }
        }
        visiting.put(id, false);
        memo.put(id, best);
        return best;
    }

    /**
     * Reorders nodes within each rank in-place to minimize edge crossings using:
     * 1) Connected-component clustering (moving isolated orphan nodes to the end of each rank),
     * 2) Multi-pass forward/backward Sugiyama barycenter sweeps,
     * 3) Greedy adjacent-pair transpose refinement.
     */
    static void orderRanksToMinimizeCrossings(Map<Integer, List<Node>> ranks, int maxRank, List<Edge> edges) {
        if (ranks == null || ranks.isEmpty() || edges == null || edges.isEmpty()) return;

        Map<String, Integer> nodeRank = new HashMap<>();
        Map<String, Integer> origIdx = new HashMap<>();
        int seq = 0;
        for (int r = 0; r <= maxRank; r++) {
            List<Node> rNodes = ranks.get(r);
            if (rNodes == null) continue;
            for (Node n : rNodes) {
                nodeRank.put(n.id, r);
                origIdx.put(n.id, seq++);
            }
        }

        Map<String, List<String>> upper = new HashMap<>();
        Map<String, List<String>> lower = new HashMap<>();
        Map<String, List<String>> undirected = new HashMap<>();
        for (Edge e : edges) {
            if (e == null || e.fromId.equals(e.toId)) continue;
            Integer rFrom = nodeRank.get(e.fromId);
            Integer rTo = nodeRank.get(e.toId);
            if (rFrom == null || rTo == null) continue;
            undirected.computeIfAbsent(e.fromId, k -> new ArrayList<>()).add(e.toId);
            undirected.computeIfAbsent(e.toId, k -> new ArrayList<>()).add(e.fromId);
            if (rFrom < rTo) {
                lower.computeIfAbsent(e.fromId, k -> new ArrayList<>()).add(e.toId);
                upper.computeIfAbsent(e.toId, k -> new ArrayList<>()).add(e.fromId);
            } else if (rTo < rFrom) {
                lower.computeIfAbsent(e.toId, k -> new ArrayList<>()).add(e.fromId);
                upper.computeIfAbsent(e.fromId, k -> new ArrayList<>()).add(e.toId);
            }
        }
        if (undirected.isEmpty()) return;

        // 1. Connected-component clustering so disjoint chains never interleave and orphans sit cleanly at the end.
        Map<String, Integer> compId = new HashMap<>();
        int nextComp = 0;
        for (int r = 0; r <= maxRank; r++) {
            List<Node> rNodes = ranks.get(r);
            if (rNodes == null) continue;
            for (Node n : rNodes) {
                if (compId.containsKey(n.id)) continue;
                List<String> adj = undirected.get(n.id);
                if (adj == null || adj.isEmpty()) continue;
                int cid = nextComp++;
                Queue<String> q = new ArrayDeque<>();
                q.add(n.id);
                compId.put(n.id, cid);
                while (!q.isEmpty()) {
                    String cur = q.poll();
                    List<String> nbrs = undirected.get(cur);
                    if (nbrs == null) continue;
                    for (String nb : nbrs) {
                        if (!compId.containsKey(nb)) {
                            compId.put(nb, cid);
                            q.add(nb);
                        }
                    }
                }
            }
        }

        for (int r = 0; r <= maxRank; r++) {
            List<Node> rNodes = ranks.get(r);
            if (rNodes == null || rNodes.size() <= 1) continue;
            rNodes.sort((a, b) -> {
                boolean ac = compId.containsKey(a.id);
                boolean bc = compId.containsKey(b.id);
                if (ac != bc) return ac ? -1 : 1;
                if (ac) {
                    int cc = Integer.compare(compId.get(a.id), compId.get(b.id));
                    if (cc != 0) return cc;
                }
                return Integer.compare(origIdx.getOrDefault(a.id, 0), origIdx.getOrDefault(b.id, 0));
            });
        }

        // 2. Multi-pass alternating forward/backward barycenter sweeps.
        Map<String, Double> pos = new HashMap<>();
        refreshNormalizedPositions(ranks, maxRank, pos);
        for (int pass = 0; pass < 6; pass++) {
            for (int r = 1; r <= maxRank; r++) {
                sortRankByBarycenter(ranks.get(r), upper, compId, pos);
                refreshRankPositions(ranks.get(r), pos);
            }
            for (int r = maxRank - 1; r >= 0; r--) {
                sortRankByBarycenter(ranks.get(r), lower, compId, pos);
                refreshRankPositions(ranks.get(r), pos);
            }
        }

        // 3. Greedy adjacent-pair transpose refinement to eliminate remaining local crossings.
        for (int pass = 0; pass < 3; pass++) {
            boolean improved = false;
            for (int r = 0; r <= maxRank; r++) {
                List<Node> rNodes = ranks.get(r);
                if (rNodes == null || rNodes.size() <= 1) continue;
                int connectedCount = 0;
                for (Node n : rNodes) {
                    if (compId.containsKey(n.id)) connectedCount++;
                }
                for (int i = 0; i + 1 < connectedCount; i++) {
                    int before = localRankCrossings(ranks, r, maxRank, upper, lower);
                    Node tmp = rNodes.get(i);
                    rNodes.set(i, rNodes.get(i + 1));
                    rNodes.set(i + 1, tmp);
                    int after = localRankCrossings(ranks, r, maxRank, upper, lower);
                    if (after < before) {
                        improved = true;
                    } else {
                        rNodes.set(i + 1, rNodes.get(i));
                        rNodes.set(i, tmp);
                    }
                }
            }
            if (!improved) break;
        }
    }

    private static void refreshNormalizedPositions(Map<Integer, List<Node>> ranks, int maxRank, Map<String, Double> pos) {
        for (int r = 0; r <= maxRank; r++) {
            refreshRankPositions(ranks.get(r), pos);
        }
    }

    private static void refreshRankPositions(List<Node> rNodes, Map<String, Double> pos) {
        if (rNodes == null || rNodes.isEmpty()) return;
        int sz = rNodes.size();
        for (int i = 0; i < sz; i++) {
            pos.put(rNodes.get(i).id, (i + 0.5) / sz);
        }
    }

    private static void sortRankByBarycenter(
            List<Node> rNodes,
            Map<String, List<String>> neighborMap,
            Map<String, Integer> compId,
            Map<String, Double> pos
    ) {
        if (rNodes == null || rNodes.size() <= 1) return;
        Map<String, Double> score = new HashMap<>();
        Map<String, Integer> curIdx = new HashMap<>();
        for (int i = 0; i < rNodes.size(); i++) {
            Node n = rNodes.get(i);
            curIdx.put(n.id, i);
            List<String> nbrs = neighborMap.get(n.id);
            if (nbrs != null && !nbrs.isEmpty()) {
                double sum = 0;
                int cnt = 0;
                for (String nb : nbrs) {
                    Double p = pos.get(nb);
                    if (p != null) {
                        sum += p;
                        cnt++;
                    }
                }
                score.put(n.id, cnt > 0 ? sum / cnt : pos.getOrDefault(n.id, (double) i));
            } else {
                score.put(n.id, pos.getOrDefault(n.id, (double) i));
            }
        }
        rNodes.sort((a, b) -> {
            boolean ac = compId.containsKey(a.id);
            boolean bc = compId.containsKey(b.id);
            if (ac != bc) return ac ? -1 : 1;
            if (!ac) {
                return Integer.compare(curIdx.getOrDefault(a.id, 0), curIdx.getOrDefault(b.id, 0));
            }
            int cmp = Double.compare(score.getOrDefault(a.id, 0.0), score.getOrDefault(b.id, 0.0));
            if (cmp != 0) return cmp;
            return Integer.compare(curIdx.getOrDefault(a.id, 0), curIdx.getOrDefault(b.id, 0));
        });
    }

    private static int localRankCrossings(
            Map<Integer, List<Node>> ranks,
            int r,
            int maxRank,
            Map<String, List<String>> upper,
            Map<String, List<String>> lower
    ) {
        int total = 0;
        List<Node> cur = ranks.get(r);
        if (cur == null || cur.isEmpty()) return 0;
        for (int prev = 0; prev < r; prev++) {
            List<Node> pNodes = ranks.get(prev);
            if (pNodes != null && !pNodes.isEmpty()) {
                total += countCrossingsBetween(pNodes, cur, lower);
            }
        }
        for (int next = r + 1; next <= maxRank; next++) {
            List<Node> nNodes = ranks.get(next);
            if (nNodes != null && !nNodes.isEmpty()) {
                total += countCrossingsBetween(cur, nNodes, lower);
            }
        }
        return total;
    }

    private static int countCrossingsBetween(List<Node> left, List<Node> right, Map<String, List<String>> lower) {
        Map<String, Integer> rightIdx = new HashMap<>();
        for (int i = 0; i < right.size(); i++) {
            rightIdx.put(right.get(i).id, i);
        }
        List<int[]> pairs = new ArrayList<>();
        for (int i = 0; i < left.size(); i++) {
            List<String> nbrs = lower.get(left.get(i).id);
            if (nbrs == null) continue;
            Set<Integer> seen = new HashSet<>();
            for (String nb : nbrs) {
                Integer j = rightIdx.get(nb);
                if (j != null && seen.add(j)) {
                    pairs.add(new int[]{i, j});
                }
            }
        }
        int crossings = 0;
        for (int a = 0; a < pairs.size(); a++) {
            int[] p1 = pairs.get(a);
            for (int b = a + 1; b < pairs.size(); b++) {
                int[] p2 = pairs.get(b);
                if ((p1[0] < p2[0] && p1[1] > p2[1]) || (p1[0] > p2[0] && p1[1] < p2[1])) {
                    crossings++;
                }
            }
        }
        return crossings;
    }

    static int countTotalCrossings(Map<Integer, List<Node>> ranks, int maxRank, List<Edge> edges) {
        Map<String, Integer> nodeRank = new HashMap<>();
        for (int r = 0; r <= maxRank; r++) {
            List<Node> rNodes = ranks.get(r);
            if (rNodes == null) continue;
            for (Node n : rNodes) nodeRank.put(n.id, r);
        }
        Map<String, List<String>> lower = new HashMap<>();
        for (Edge e : edges) {
            if (e == null || e.fromId.equals(e.toId)) continue;
            Integer rf = nodeRank.get(e.fromId);
            Integer rt = nodeRank.get(e.toId);
            if (rf == null || rt == null) continue;
            if (rf < rt) lower.computeIfAbsent(e.fromId, k -> new ArrayList<>()).add(e.toId);
            else if (rt < rf) lower.computeIfAbsent(e.toId, k -> new ArrayList<>()).add(e.fromId);
        }
        int total = 0;
        for (int r1 = 0; r1 <= maxRank; r1++) {
            List<Node> left = ranks.get(r1);
            if (left == null || left.isEmpty()) continue;
            for (int r2 = r1 + 1; r2 <= maxRank; r2++) {
                List<Node> right = ranks.get(r2);
                if (right == null || right.isEmpty()) continue;
                total += countCrossingsBetween(left, right, lower);
            }
        }
        return total;
    }

    private static Element arrowMarker(String id, String cls) {
        Element m = svgEl("marker");
        m.setAttribute("id", id);
        m.setAttribute("viewBox", "0 0 10 10");
        m.setAttribute("refX", "7.5");
        m.setAttribute("refY", "5");
        m.setAttribute("markerWidth", "7");
        m.setAttribute("markerHeight", "7");
        m.setAttribute("orient", "auto");
        Element p = svgEl("path");
        p.setAttribute("d", "M 0 1.5 L 8.5 5 L 0 8.5 z");
        p.setAttribute("class", cls);
        m.appendChild(p);
        return m;
    }

    private static Element svgEl(String tag) {
        return DomGlobal.document.createElementNS(SVG_NS, tag);
    }

    private static long round(double v) {
        return Math.round(v);
    }

    private static double approxTextPx(String s, double asciiPx, double cjkPx) {
        if (s == null || s.isEmpty()) return 0;
        double w = 0;
        for (int i = 0; i < s.length(); i++) {
            char ch = s.charAt(i);
            w += ch < 128 ? asciiPx : cjkPx;
        }
        return w;
    }

    private static String clipToPx(String s, int maxPx, double asciiPx, double cjkPx) {
        if (s == null) return "";
        String t = s.trim();
        if (approxTextPx(t, asciiPx, cjkPx) <= maxPx) return t;
        double budget = Math.max(asciiPx, maxPx - cjkPx);
        double acc = 0;
        int end = 0;
        for (int i = 0; i < t.length(); i++) {
            double cw = t.charAt(i) < 128 ? asciiPx : cjkPx;
            if (acc + cw > budget && i > 0) break;
            acc += cw;
            end = i + 1;
        }
        return t.substring(0, Math.max(1, end)) + "…";
    }

    private static String clip(String s, int maxChars) {
        if (s == null) return "";
        String t = s.trim();
        if (t.length() <= maxChars) return t;
        return t.substring(0, Math.max(1, maxChars - 1)) + "…";
    }
}
