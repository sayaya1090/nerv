package dev.sayaya.nerv.components;

import dev.sayaya.nerv.components.FlowGraph.Edge;
import dev.sayaya.nerv.components.FlowGraph.Node;
import dev.sayaya.nerv.components.FlowGraph.Pos;

import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Collections;
import java.util.HashMap;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Queue;
import java.util.Set;

/**
 * Pure layout, crossing-minimization, port-offset, and bypass-lane routing helpers for {@link FlowGraph}.
 */
final class FlowGraphLayout {
    private FlowGraphLayout() {}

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


    static int computeDepth(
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

}
