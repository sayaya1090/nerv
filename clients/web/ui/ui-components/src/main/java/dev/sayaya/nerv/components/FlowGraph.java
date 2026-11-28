package dev.sayaya.nerv.components;

import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import elemental2.dom.HTMLElement;
import elemental2.dom.KeyboardEvent;
import jsinterop.base.Js;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/**
 * Renders an accessible, deterministic Material Design 3 SVG directed graph (DAG / pipeline flow)
 * supporting both automatic topological layering and explicit multi-stage columns.
 */
public final class FlowGraph {
    private static final String SVG_NS = "http://www.w3.org/2000/svg";
    private static final int NODE_W = 216;
    private static final int NODE_H = 68;
    private static final int COL_GAP = 64;
    private static final int ROW_GAP = 16;
    private static final int PAD_X = 20;
    private static int markerSeq = 0;

    public static final class Node {
        public final String id;
        public final String code;
        public final String title;
        public final String meta;
        public final String badge;
        public final String tone;
        public final int explicitCol;
        public final Runnable onClick;

        public Node(String id, String code, String title, String meta, String badge, String tone, int explicitCol, Runnable onClick) {
            this.id = id == null ? "" : id;
            this.code = code == null ? "" : code;
            this.title = title == null ? "" : title;
            this.meta = meta == null ? "" : meta;
            this.badge = badge == null ? "" : badge;
            this.tone = tone == null || tone.isEmpty() ? "neutral" : tone;
            this.explicitCol = explicitCol;
            this.onClick = onClick;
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
        int col;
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
            List<Edge> edges
    ) {
        HTMLElement panel = View.add(parent, "section", "");
        panel.className = "flow-panel";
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

        Map<String, List<String>> incoming = new HashMap<>();
        for (Edge e : edges) {
            if (byId.containsKey(e.fromId) && byId.containsKey(e.toId) && !e.fromId.equals(e.toId)) {
                incoming.computeIfAbsent(e.toId, k -> new ArrayList<>()).add(e.fromId);
            }
        }

        Map<String, Integer> depthMemo = new HashMap<>();
        Map<String, Boolean> visiting = new HashMap<>();
        int maxCol = colHeaders != null && colHeaders.length > 0 ? colHeaders.length - 1 : 0;
        Map<Integer, List<Node>> columns = new LinkedHashMap<>();

        for (Node n : byId.values()) {
            int c = n.explicitCol >= 0 ? n.explicitCol : computeDepth(n.id, byId, incoming, depthMemo, visiting);
            if (c > maxCol) maxCol = c;
            columns.computeIfAbsent(c, k -> new ArrayList<>()).add(n);
        }

        int maxRows = 1;
        for (int c = 0; c <= maxCol; c++) {
            List<Node> colNodes = columns.get(c);
            if (colNodes != null && colNodes.size() > maxRows) {
                maxRows = colNodes.size();
            }
        }

        boolean hasHeaders = colHeaders != null && colHeaders.length > 0;
        int padTop = hasHeaders ? 44 : 18;
        int width = PAD_X * 2 + (maxCol + 1) * NODE_W + maxCol * COL_GAP;
        int height = padTop + maxRows * NODE_H + Math.max(0, maxRows - 1) * ROW_GAP + 20;

        Map<String, Pos> positions = new HashMap<>();
        for (int c = 0; c <= maxCol; c++) {
            List<Node> colNodes = columns.get(c);
            if (colNodes == null || colNodes.isEmpty()) continue;
            int colContentH = colNodes.size() * NODE_H + (colNodes.size() - 1) * ROW_GAP;
            int availH = height - padTop - 20;
            double startY = padTop + Math.max(0, (availH - colContentH) / 2.0);
            double x = PAD_X + c * (NODE_W + COL_GAP);
            for (int r = 0; r < colNodes.size(); r++) {
                Pos p = new Pos();
                p.col = c;
                p.x = x;
                p.y = startY + r * (NODE_H + ROW_GAP);
                positions.put(colNodes.get(r).id, p);
            }
        }

        HTMLElement scroll = View.add(panel, "div", "");
        scroll.className = "flow-scroll";

        String markerPrefix = "nerv-arrow-" + (++markerSeq) + "-";
        Element svg = DomGlobal.document.createElementNS(SVG_NS, "svg");
        svg.setAttribute("class", "flow-svg " + (svgClass == null ? "" : svgClass));
        svg.setAttribute("viewBox", "0 0 " + width + " " + height);
        // Intrinsic size = drawn size, so wide desktop panels never upscale the graph (CSS caps it at 100%).
        svg.setAttribute("width", String.valueOf(width));
        svg.setAttribute("height", String.valueOf(height));
        svg.setAttribute("role", "img");
        svg.setAttribute("aria-label", heading);
        svg.setAttribute("style", "min-width:" + Math.min(width, 680) + "px");

        Element defs = svgEl("defs");
        defs.appendChild(arrowMarker(markerPrefix + "normal", "flow-arrow"));
        defs.appendChild(arrowMarker(markerPrefix + "active", "flow-arrow active"));
        defs.appendChild(arrowMarker(markerPrefix + "warn", "flow-arrow warn"));
        defs.appendChild(arrowMarker(markerPrefix + "dashed", "flow-arrow dashed"));
        svg.appendChild(defs);

        if (hasHeaders) {
            for (int c = 0; c <= maxCol; c++) {
                String hdr = c < colHeaders.length ? colHeaders[c] : (Labels.t("flow.s002", "단계 ") + (c + 1));
                double cx = PAD_X + c * (NODE_W + COL_GAP) + NODE_W / 2.0;
                Element label = svgEl("text");
                label.setAttribute("class", "flow-col-header");
                label.setAttribute("x", String.valueOf(Math.round(cx)));
                label.setAttribute("y", "24");
                label.setAttribute("text-anchor", "middle");
                label.textContent = hdr;
                svg.appendChild(label);
            }
        }

        // Draw edges beneath nodes so arrowheads land crisply on node borders.
        Element edgeLayer = svgEl("g");
        edgeLayer.setAttribute("class", "flow-edges");
        for (Edge e : edges) {
            Pos a = positions.get(e.fromId);
            Pos b = positions.get(e.toId);
            if (a == null || b == null || e.fromId.equals(e.toId)) continue;
            String styleKey = ("active".equals(e.style) || "warn".equals(e.style) || "dashed".equals(e.style)) ? e.style : "normal";
            Element path = svgEl("path");
            path.setAttribute("class", "flow-edge " + styleKey);
            path.setAttribute("marker-end", "url(#" + markerPrefix + styleKey + ")");

            double x1, y1, x2, y2;
            String d;
            if (a.col < b.col) {
                x1 = a.x + NODE_W;
                y1 = a.y + NODE_H / 2.0;
                x2 = b.x - 6;
                y2 = b.y + NODE_H / 2.0;
                double dx = Math.max(28, (x2 - x1) * 0.48);
                d = "M " + round(x1) + " " + round(y1)
                        + " C " + round(x1 + dx) + " " + round(y1) + ", "
                        + round(x2 - dx) + " " + round(y2) + ", "
                        + round(x2) + " " + round(y2);
            } else {
                x1 = a.x + NODE_W / 2.0;
                y1 = a.y + (a.y <= b.y ? NODE_H : 0);
                x2 = b.x + NODE_W / 2.0;
                y2 = b.y + (a.y <= b.y ? -6 : NODE_H + 6);
                double midX = a.x + NODE_W + 24;
                d = "M " + round(x1) + " " + round(y1)
                        + " C " + round(midX) + " " + round(y1) + ", "
                        + round(midX) + " " + round(y2) + ", "
                        + round(x2) + " " + round(y2);
            }
            path.setAttribute("d", d);
            edgeLayer.appendChild(path);

            if (!e.label.isEmpty()) {
                double mx = (x1 + x2) / 2.0;
                double my = (y1 + y2) / 2.0 - 6;
                Element et = svgEl("text");
                et.setAttribute("class", "flow-edge-label");
                et.setAttribute("x", String.valueOf(round(mx)));
                et.setAttribute("y", String.valueOf(round(my)));
                et.setAttribute("text-anchor", "middle");
                et.textContent = clip(e.label, 12);
                edgeLayer.appendChild(et);
            }
        }
        svg.appendChild(edgeLayer);

        Element nodeLayer = svgEl("g");
        nodeLayer.setAttribute("class", "flow-nodes");
        for (Node n : byId.values()) {
            Pos p = positions.get(n.id);
            if (p == null) continue;
            Element g = svgEl("g");
            g.setAttribute("class", "flow-node" + (n.onClick != null ? " clickable" : ""));
            g.setAttribute("data-tone", n.tone);
            g.setAttribute("data-node-id", n.id);
            g.setAttribute("transform", "translate(" + round(p.x) + "," + round(p.y) + ")");

            Element tip = svgEl("title");
            tip.textContent = n.code + " — " + n.title + (n.meta.isEmpty() ? "" : " (" + n.meta + ")");
            g.appendChild(tip);

            Element box = svgEl("rect");
            box.setAttribute("class", "flow-node-box");
            box.setAttribute("width", String.valueOf(NODE_W));
            box.setAttribute("height", String.valueOf(NODE_H));
            box.setAttribute("rx", "4");
            box.setAttribute("ry", "4");
            g.appendChild(box);

            Element codeText = svgEl("text");
            codeText.setAttribute("class", "flow-node-code");
            codeText.setAttribute("x", "12");
            codeText.setAttribute("y", "20");
            codeText.textContent = clip(n.code, 18);
            g.appendChild(codeText);

            if (!n.badge.isEmpty()) {
                int bw = Math.max(44, Math.min(84, n.badge.length() * 11 + 14));
                Element pill = svgEl("rect");
                pill.setAttribute("class", "flow-node-pill");
                pill.setAttribute("x", String.valueOf(NODE_W - bw - 10));
                pill.setAttribute("y", "8");
                pill.setAttribute("width", String.valueOf(bw));
                pill.setAttribute("height", "18");
                pill.setAttribute("rx", "4");
                pill.setAttribute("ry", "4");
                g.appendChild(pill);

                Element bt = svgEl("text");
                bt.setAttribute("class", "flow-node-badge");
                bt.setAttribute("x", String.valueOf(NODE_W - 10 - bw / 2));
                bt.setAttribute("y", "20");
                bt.setAttribute("text-anchor", "middle");
                bt.textContent = clip(n.badge, 7);
                g.appendChild(bt);
            }

            Element titleText = svgEl("text");
            titleText.setAttribute("class", "flow-node-title");
            titleText.setAttribute("x", "12");
            titleText.setAttribute("y", "41");
            titleText.textContent = clip(n.title, 19);
            g.appendChild(titleText);

            if (!n.meta.isEmpty()) {
                Element metaText = svgEl("text");
                metaText.setAttribute("class", "flow-node-meta");
                metaText.setAttribute("x", "12");
                metaText.setAttribute("y", "57");
                metaText.textContent = clip(n.meta, 24);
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
        svg.appendChild(nodeLayer);
        scroll.appendChild(svg);
        return panel;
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

    private static Element arrowMarker(String id, String cls) {
        Element m = svgEl("marker");
        m.setAttribute("id", id);
        m.setAttribute("viewBox", "0 0 10 10");
        m.setAttribute("refX", "8");
        m.setAttribute("refY", "5");
        m.setAttribute("markerWidth", "7");
        m.setAttribute("markerHeight", "7");
        m.setAttribute("orient", "auto-start-reverse");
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

    private static String clip(String s, int maxChars) {
        if (s == null) return "";
        String t = s.trim();
        if (t.length() <= maxChars) return t;
        return t.substring(0, Math.max(1, maxChars - 1)) + "…";
    }
}
