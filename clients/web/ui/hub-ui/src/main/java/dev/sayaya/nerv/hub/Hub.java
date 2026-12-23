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
import elemental2.core.JsDate;
import elemental2.dom.DomGlobal;
import elemental2.dom.Element;
import elemental2.dom.HTMLElement;
import elemental2.dom.HTMLInputElement;
import jsinterop.base.Js;

import java.util.ArrayList;
import java.util.Collections;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;

import static dev.sayaya.nerv.components.View.*;

public class Hub implements EntryPoint {
    private boolean showAllVersions = false;
    private boolean showFullLineage = false;
    private boolean showReleaseLineage = false;
    private boolean lineageExpandedOnce = false;
    private boolean mobileTreeOpen = false;
    private String selectedKey = "";
    private String searchQuery = "";
    private final Set<String> activeFilters = new HashSet<>();
    private String lastSource = "";
    private String lastDetail = "";
    private Runnable refreshWikiRef = null;
    private Runnable refreshLineageRef = null;

    private static final class TreeNode {
        final String name;
        final String path;
        final List<JSONObject> docs = new ArrayList<>();
        final Map<String, TreeNode> children = new LinkedHashMap<>();

        TreeNode(String name, String path) {
            this.name = name;
            this.path = path;
        }

        int totalDocs() {
            int count = docs.size();
            for (TreeNode child : children.values()) count += child.totalDocs();
            return count;
        }

        double latestPublishedAtMs() {
            double latest = 0;
            for (JSONObject doc : docs) {
                double ms = publishedAtMs(doc);
                if (ms > latest) latest = ms;
            }
            for (TreeNode child : children.values()) {
                double ms = child.latestPublishedAtMs();
                if (ms > latest) latest = ms;
            }
            return latest;
        }

        void sortByRecent() {
            Collections.sort(docs, Hub::compareDocsByRecent);
            if (!children.isEmpty()) {
                List<Map.Entry<String, TreeNode>> entries = new ArrayList<>(children.entrySet());
                for (Map.Entry<String, TreeNode> entry : entries) {
                    entry.getValue().sortByRecent();
                }
                Collections.sort(entries, (a, b) -> {
                    int tsCmp = Double.compare(b.getValue().latestPublishedAtMs(), a.getValue().latestPublishedAtMs());
                    if (tsCmp != 0) return tsCmp;
                    return b.getKey().compareTo(a.getKey());
                });
                children.clear();
                for (Map.Entry<String, TreeNode> entry : entries) {
                    children.put(entry.getKey(), entry.getValue());
                }
            }
        }
    }

    public void onModuleLoad() { Host.register("hub", this::render); }

    private static int parseVer(String v) {
        try { return Integer.parseInt(v == null ? "0" : v.trim()); } catch (Exception e) { return 0; }
    }

    private static double publishedAtMs(JSONObject row) {
        if (row == null) return 0;
        String ts = str(row, "published_at").trim();
        if (ts.isEmpty()) return 0;
        double ms = JsDate.parse(ts);
        return Double.isNaN(ms) ? 0 : ms;
    }

    private static int compareDocsByRecent(JSONObject a, JSONObject b) {
        int tsCmp = Double.compare(publishedAtMs(b), publishedAtMs(a));
        if (tsCmp != 0) return tsCmp;
        int verCmp = Integer.compare(parseVer(str(b, "version")), parseVer(str(a, "version")));
        if (verCmp != 0) return verCmp;
        return str(b, "artifact_uri").compareTo(str(a, "artifact_uri"));
    }

    private static String rowKey(JSONObject row) {
        return str(row, "artifact_uri") + "@v" + str(row, "version") + "|" + str(row, "origin_zone");
    }

    private static String rowBucket(JSONObject row) {
        if ("true".equals(str(row, "tainted"))) return "tainted";
        if ("true".equals(str(row, "stale"))) return "stale";
        return "clean";
    }

    private static String rowTone(JSONObject row, boolean isLatest) {
        if ("true".equals(str(row, "tainted"))) return "error";
        if ("true".equals(str(row, "stale"))) return "warn";
        if (!isLatest) return "neutral";
        return "open".equals(str(row, "origin_zone")) ? "active" : "done";
    }

    private static String rowBadge(JSONObject row, boolean isLatest) {
        if ("true".equals(str(row, "tainted"))) return Labels.t("hub.s003", "정제 필요");
        if ("true".equals(str(row, "stale"))) return Labels.t("hub.s004", "재검토");
        if (!isLatest) return "이전 버전";
        return "open".equals(str(row, "origin_zone")) ? Labels.t("hub.s005", "공개본") : Labels.t("hub.s006", "정본");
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
        Map<String, List<JSONObject>> versionsByBaseZone = new LinkedHashMap<>();
        for (JSONObject row : allRows) {
            String k = str(row, "artifact_uri") + "|" + str(row, "origin_zone");
            int v = parseVer(str(row, "version"));
            Integer cur = maxVerByKey.get(k);
            if (cur == null || v > cur) maxVerByKey.put(k, v);
            List<JSONObject> vList = versionsByBaseZone.get(k);
            if (vList == null) {
                vList = new ArrayList<>();
                versionsByBaseZone.put(k, vList);
            }
            vList.add(row);
        }
        for (List<JSONObject> vList : versionsByBaseZone.values()) {
            Collections.sort(vList, (a, b) -> Integer.compare(parseVer(str(b, "version")), parseVer(str(a, "version"))));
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
        Collections.sort(rows, Hub::compareDocsByRecent);
        final int hiddenOld = supersededCount;

        JSONArray lineageSig = new JSONArray();
        for (JSONObject row : rows) {
            lineageSig.set(lineageSig.size(), fields(row, "artifact_uri", "version", "origin_zone", "tainted", "stale", "derived_from"));
        }
        JSONArray casesSig = new JSONArray();
        for (JSONValue cv : values(payload, "cases")) {
            if (cv.isObject() != null) casesSig.set(casesSig.size(), fields(cv.isObject(), "case_id", "goal"));
        }
        String routeVer = readQueryParam("v");
        String routeFocus = readQueryParam("focus");
        renderWikiWorkspace(allRows, rows, payload, maxVerByKey, versionsByBaseZone, hiddenOld, detail, routeVer, routeFocus);
        panel("lineage", () -> renderLineageHost(rows, maxVerByKey), lineageSig, showAllVersions, detail, routeVer);
    }

    private void renderWikiWorkspace(
            List<JSONObject> allRows,
            List<JSONObject> rows,
            JSONObject payload,
            Map<String, Integer> maxVerByKey,
            Map<String, List<JSONObject>> versionsByBaseZone,
            int supersededCount,
            String detail,
            String routeVer,
            String focusRef) {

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
        final String defFallbackCase = fallbackCaseId;

        Map<String, JSONObject> byKey = new LinkedHashMap<>();
        Map<String, String> keyByRef = new LinkedHashMap<>();
        Map<String, String> latestRefByBase = new LinkedHashMap<>();
        Map<String, Boolean> knownRefs = new LinkedHashMap<>();
        for (JSONObject row : allRows) {
            String k = rowKey(row);
            String uri = str(row, "artifact_uri");
            String ver = str(row, "version");
            String fullRef = uri + "@v" + ver;
            byKey.put(k, row);
            keyByRef.put(fullRef, k);
            knownRefs.put(fullRef, true);
            String baseZone = uri + "|" + str(row, "origin_zone");
            Integer maxV = maxVerByKey.get(baseZone);
            if (maxV == null || parseVer(ver) == maxV || !keyByRef.containsKey(uri)) {
                keyByRef.put(uri, k);
                latestRefByBase.put(uri, fullRef);
            }
        }
        Map<String, List<String>> derivedByMap = new LinkedHashMap<>();
        for (JSONObject row : rows) {
            String childRef = str(row, "artifact_uri") + "@v" + str(row, "version");
            for (JSONValue item : values(row, "derived_from")) {
                if (item.isString() == null) continue;
                String parentRef = resolveRef(item.isString().stringValue(), knownRefs, latestRefByBase);
                addUniqueRef(derivedByMap, parentRef, childRef);
            }
            String declassSrc = str(row, "declassified_from_uri");
            if (!declassSrc.isEmpty()) {
                String parentRef = resolveRef(declassSrc, knownRefs, latestRefByBase);
                addUniqueRef(derivedByMap, parentRef, childRef);
            }
        }

        String routeRef = detail == null ? "" : detail.trim();
        if (!routeRef.isEmpty()) {
            String mapped = !routeVer.isEmpty() ? keyByRef.get(routeRef + "@v" + routeVer) : null;
            if (mapped == null) mapped = keyByRef.get(routeRef);
            selectedKey = mapped != null ? mapped : "";
        } else if (focusRef != null && !focusRef.isEmpty()) {
            String mapped = keyByRef.get(focusRef);
            selectedKey = mapped != null ? mapped : "";
        } else {
            selectedKey = "";
        }

        HTMLElement shell = panel("wiki", () -> {
            HTMLElement sec = add(root(), "section", "");
            sec.className = "hub-wiki";
            sec.setAttribute("id", "hub-wiki-root");

            // --- Left Sidebar (Confluence-style Page Tree) ---
            HTMLElement sidebar = add(sec, "aside", "");
            sidebar.className = "hub-wiki-sidebar" + (mobileTreeOpen ? " is-mobile-open" : "");

            HTMLElement sideHead = add(sidebar, "div", "");
            sideHead.className = "hub-wiki-side-head";
            HTMLElement spaceTitle = add(sideHead, "button", "");
            spaceTitle.setAttribute("type", "button");
            spaceTitle.className = "hub-wiki-space-title";
            spaceTitle.setAttribute("title", Labels.t("hub.wikiBackHome", "전체 목록으로"));
            Icons.inline(spaceTitle, Icons.FILE_LINES);
            add(spaceTitle, "span", Labels.t("hub.wikiSpace", "산출물 위키"));
            HTMLElement sideHeadRight = add(sideHead, "div", "");
            sideHeadRight.className = "hub-wiki-side-head-right";
            HTMLElement countPill = add(sideHeadRight, "span", "");
            countPill.className = "hub-wiki-count";
            HTMLElement mobileToggle = add(sideHeadRight, "button",
                    mobileTreeOpen ? Labels.t("hub.wikiHideTree", "목록 접기") : Labels.t("hub.wikiShowTree", "목록 열기"));
            mobileToggle.setAttribute("type", "button");
            mobileToggle.className = "hub-wiki-mobile-toggle";
            mobileToggle.setAttribute("aria-expanded", String.valueOf(mobileTreeOpen));

            HTMLElement sideBody = add(sidebar, "div", "");
            sideBody.className = "hub-wiki-side-body";
            mobileToggle.addEventListener("click", evt -> {
                mobileTreeOpen = !mobileTreeOpen;
                if (mobileTreeOpen) sidebar.classList.add("is-mobile-open");
                else sidebar.classList.remove("is-mobile-open");
                mobileToggle.textContent = mobileTreeOpen
                        ? Labels.t("hub.wikiHideTree", "목록 접기")
                        : Labels.t("hub.wikiShowTree", "목록 열기");
                mobileToggle.setAttribute("aria-expanded", String.valueOf(mobileTreeOpen));
            });

            if (supersededCount > 0) {
                HTMLElement verToggle = add(sideBody, "button", showAllVersions
                        ? Labels.t("hub.wikiLatestOnly", "최신 정본만 보기")
                        : ("이전 버전 " + supersededCount + "건 포함 보기"));
                verToggle.setAttribute("type", "button");
                verToggle.className = "hub-wiki-ver-toggle";
                verToggle.addEventListener("click", evt -> {
                    showAllVersions = !showAllVersions;
                    if (!lastSource.isEmpty()) render(lastSource, lastDetail);
                });
            }

            // Quick Search (Material Design 3 outlined text field)
            HTMLElement searchWrap = add(sideBody, "div", "");
            searchWrap.className = "hub-wiki-search-wrap";
            HTMLElement searchInput = add(searchWrap, "md-outlined-text-field", "");
            searchInput.id = "hub-wiki-search";
            searchInput.setAttribute("type", "search");
            searchInput.className = "hub-wiki-search";
            String searchLbl = Labels.t("hub.wikiSearchPlaceholder", "문서 제목, 경로, 케이스 검색...");
            searchInput.setAttribute("label", searchLbl);
            searchInput.setAttribute("placeholder", searchLbl);
            searchInput.setAttribute("aria-label", searchLbl);
            Icons.slot(searchInput, "leading-icon", Icons.MAGNIFYING_GLASS);
            if (!searchQuery.isEmpty()) setFieldValue(searchInput, searchQuery);

            // M3 Status Filter Chips
            HTMLElement filterSet = add(sideBody, "md-chip-set", "");
            filterSet.className = "hub-filters";
            filterSet.setAttribute("aria-label", Labels.t("hub.s034", "산출물 상태 필터"));
            String[][] filterDefs = new String[][]{
                    {"tainted", Labels.t("hub.s003", "정제 필요")},
                    {"stale", Labels.t("hub.s026", "재검토 필요")},
                    {"clean", Labels.t("hub.s035", "검증 정본 및 공개본")}
            };
            for (String[] def : filterDefs) {
                String key = def[0];
                HTMLElement fc = add(filterSet, "md-filter-chip", "");
                fc.className = "hub-filter-chip";
                fc.setAttribute("label", def[1]);
                if (activeFilters.contains(key)) {
                    Js.asPropertyMap(fc).set("selected", true);
                }
                Icons.slot(fc, "icon", "tainted".equals(key) ? Icons.TRIANGLE_EXCLAMATION : ("stale".equals(key) ? Icons.ARROWS_ROTATE : Icons.SHIELD_CHECK));
                fc.addEventListener("click", evt -> {
                    boolean sel = Boolean.TRUE.equals(Js.asPropertyMap(fc).get("selected"));
                    if (sel) activeFilters.add(key);
                    else activeFilters.remove(key);
                    if (refreshWikiRef != null) refreshWikiRef.run();
                });
            }

            HTMLElement treeHost = add(sideBody, "nav", "");
            treeHost.className = "hub-wiki-tree";
            treeHost.setAttribute("aria-label", Labels.t("hub.wikiTreeLabel", "산출물 문서 트리"));

            HTMLElement sideFoot = add(sideBody, "div", "");
            sideFoot.className = "hub-wiki-side-foot";
            HTMLElement jumpLineage = add(sideFoot, "button", Labels.t("hub.wikiJumpLineage", "파생 계보 그래프 보기"));
            jumpLineage.setAttribute("type", "button");
            jumpLineage.className = "hub-wiki-jump-btn";
            Icons.inline(jumpLineage, Icons.CODE_BRANCH);
            jumpLineage.addEventListener("click", evt -> {
                Element lg = DomGlobal.document.getElementById("lineage-graph");
                if (lg != null) {
                    if ("DETAILS".equalsIgnoreCase(lg.tagName) && !lg.hasAttribute("open")) {
                        lg.setAttribute("open", "");
                    }
                    lg.scrollIntoView();
                }
            });

            // --- Right Document Canvas (Confluence-style Reader) ---
            HTMLElement canvas = add(sec, "article", "");
            canvas.className = "hub-wiki-main";

            spaceTitle.addEventListener("click", evt -> {
                if (!selectedKey.isEmpty()) {
                    selectedKey = "";
                    showFullLineage = false;
                    lineageExpandedOnce = false;
                    Host.syncURL("/hub", false);
                    if (refreshWikiRef != null) refreshWikiRef.run();
                }
            });
            searchInput.addEventListener("input", evt -> {
                searchQuery = fieldValue(searchInput);
                if (!searchQuery.trim().isEmpty() && !selectedKey.isEmpty()) {
                    selectedKey = "";
                    Host.syncURL("/hub", true);
                }
                if (refreshWikiRef != null) refreshWikiRef.run();
            });
        }, showAllVersions, supersededCount);

        if (shell == null) return;
        HTMLElement sidebar = (HTMLElement) shell.querySelector(".hub-wiki-sidebar");
        HTMLElement countPill = (HTMLElement) shell.querySelector(".hub-wiki-count");
        HTMLElement mobileToggle = (HTMLElement) shell.querySelector(".hub-wiki-mobile-toggle");
        HTMLElement searchInput = (HTMLElement) shell.querySelector("#hub-wiki-search");
        HTMLElement treeHost = (HTMLElement) shell.querySelector(".hub-wiki-tree");
        HTMLElement canvas = (HTMLElement) shell.querySelector(".hub-wiki-main");

        final Runnable[] refreshWiki = new Runnable[1];
        refreshWiki[0] = () -> {
            List<JSONObject> visibleRows = filterRows(rows, searchQuery, activeFilters);
            boolean hasFilterOrSearch = !searchQuery.trim().isEmpty() || !activeFilters.isEmpty();
            if (countPill != null) {
                countPill.textContent = hasFilterOrSearch
                        ? (Labels.t("hub.wikiCountShown", "표시") + " " + visibleRows.size() + " / " + Labels.t("hub.wikiCountTotal", "전체") + " " + rows.size() + Labels.t("hub.s017", "건"))
                        : (rows.size() + Labels.t("hub.s017", "건"));
            }

            boolean selVisible = false;
            if (!selectedKey.isEmpty() && byKey.containsKey(selectedKey)) {
                for (JSONObject r : visibleRows) {
                    if (selectedKey.equals(rowKey(r))) { selVisible = true; break; }
                }
                if (!selVisible) {
                    // Keep version switch selection if its base URI is visible.
                    JSONObject selRow = byKey.get(selectedKey);
                    String selBase = str(selRow, "artifact_uri") + "|" + str(selRow, "origin_zone");
                    for (JSONObject r : visibleRows) {
                        if (selBase.equals(str(r, "artifact_uri") + "|" + str(r, "origin_zone"))) {
                            selVisible = true;
                            break;
                        }
                    }
                }
            }
            if (!selVisible) {
                selectedKey = "";
            }

            // Lightweight tree metadata signature (excludes heavy markdown content).
            JSONArray treeSig = new JSONArray();
            for (JSONObject vr : visibleRows) {
                treeSig.set(treeSig.size(), fields(vr, "artifact_uri", "version", "origin_zone", "tainted", "stale", "source_case_id", "published_at"));
            }

            if (treeHost != null) {
                panelAt(treeHost, "hub-tree", () -> {
                    if (visibleRows.isEmpty()) {
                        HTMLElement noMatch = add(root(), "p", Labels.t("hub.s036", "필터 조건에 해당하는 산출물 없음"));
                        noMatch.className = "hub-wiki-tree-empty";
                    } else {
                        TreeNode rootNode = buildTree(visibleRows);
                        renderTreeChildren(root(), rootNode, maxVerByKey, 0, key -> {
                            selectedKey = key;
                            showFullLineage = false;
                            Host.syncURL(hubDocUrlForKey(key, byKey, maxVerByKey), false);
                            if (DomGlobal.window.innerWidth <= 900 && mobileTreeOpen && sidebar != null && mobileToggle != null) {
                                mobileTreeOpen = false;
                                sidebar.classList.remove("is-mobile-open");
                                mobileToggle.textContent = Labels.t("hub.wikiShowTree", "목록 열기");
                                mobileToggle.setAttribute("aria-expanded", "false");
                            }
                            refreshWiki[0].run();
                            if (DomGlobal.window.innerWidth <= 900 && canvas != null) {
                                canvas.scrollIntoView();
                            }
                        });
                    }
                }, treeSig, selectedKey, showAllVersions);
            }

            // Rebuild Document Canvas ONLY when the active document's own metadata/content changes.
            JSONObject activeDoc = (!selectedKey.isEmpty() && !visibleRows.isEmpty() && byKey.containsKey(selectedKey))
                    ? byKey.get(selectedKey) : null;
            if (canvas != null) {
                if (activeDoc == null) {
                    panelAt(canvas, "hub-doc", () -> renderSpaceHome(root(), rows, visibleRows, maxVerByKey, searchInput, key -> {
                        selectedKey = key;
                        showFullLineage = false;
                        Host.syncURL(hubDocUrlForKey(key, byKey, maxVerByKey), false);
                        refreshWiki[0].run();
                        Element wikiEl = DomGlobal.document.getElementById("hub-wiki-root");
                        if (wikiEl != null) wikiEl.scrollIntoView();
                    }, q -> {
                        searchQuery = q;
                        if (searchInput != null && !q.equals(fieldValue(searchInput))) {
                            setFieldValue(searchInput, q);
                        }
                        refreshWiki[0].run();
                    }), "home", treeSig, searchQuery, new ArrayList<>(activeFilters));
                } else {
                    String activeBaseZone = str(activeDoc, "artifact_uri") + "|" + str(activeDoc, "origin_zone");
                    String activeFullRef = str(activeDoc, "artifact_uri") + "@v" + str(activeDoc, "version");
                    List<JSONObject> activeVersions = versionsByBaseZone.get(activeBaseZone);
                    JSONArray verSig = new JSONArray();
                    if (activeVersions != null) {
                        for (JSONObject vr : activeVersions) {
                            verSig.set(verSig.size(), fields(vr, "version", "published_at", "tainted", "stale"));
                        }
                    }
                    List<String> activeDerivedBy = derivedByMap.get(activeFullRef);
                    panelAt(canvas, "hub-doc", () -> renderDocumentCanvas(root(), activeDoc, maxVerByKey, versionsByBaseZone, keyByRef, derivedByMap, allowDeclass, defFallbackCase, targetKey -> {
                        selectedKey = targetKey;
                        showFullLineage = false;
                        Host.syncURL(hubDocUrlForKey(targetKey, byKey, maxVerByKey), false);
                        refreshWiki[0].run();
                        Element wikiEl = DomGlobal.document.getElementById("hub-wiki-root");
                        if (wikiEl != null) wikiEl.scrollIntoView();
                    }, () -> {
                        selectedKey = "";
                        showFullLineage = false;
                        Host.syncURL("/hub", false);
                        refreshWiki[0].run();
                    }), "doc", selectedKey, activeDoc, verSig, activeDerivedBy, allowDeclass, defFallbackCase);
                }
            }
            if (refreshLineageRef != null) refreshLineageRef.run();
        };

        refreshWikiRef = refreshWiki[0];
        refreshWiki[0].run();
    }

    private static String readQueryParam(String name) {
        String search = DomGlobal.window.location.search;
        if (search == null || search.length() <= 1) return "";
        String raw = search.startsWith("?") ? search.substring(1) : search;
        for (String pair : raw.split("&")) {
            int eq = pair.indexOf('=');
            if (eq <= 0) continue;
            if (name.equals(pair.substring(0, eq))) {
                try {
                    return URL.decodeQueryString(pair.substring(eq + 1)).trim();
                } catch (Exception e) {
                    return pair.substring(eq + 1).trim();
                }
            }
        }
        return "";
    }

    private static String readFocusQueryParam() {
        return readQueryParam("focus");
    }

    private static String hubDocUrl(String uri, String ver, boolean isLatest) {
        if (uri == null || uri.isEmpty()) return "/hub";
        String base = "/hub/" + URL.encodePathSegment(uri);
        if (!isLatest && ver != null && !ver.isEmpty()) {
            return base + "?v=" + URL.encodeQueryString(ver);
        }
        return base;
    }

    private static String hubDocUrlForKey(String key, Map<String, JSONObject> byKey, Map<String, Integer> maxVerByKey) {
        if (key == null || key.isEmpty()) return "/hub";
        JSONObject row = byKey.get(key);
        if (row == null) return "/hub";
        String uri = str(row, "artifact_uri");
        String ver = str(row, "version");
        Integer maxV = maxVerByKey.get(uri + "|" + str(row, "origin_zone"));
        boolean isLatest = maxV == null || parseVer(ver) == maxV;
        return hubDocUrl(uri, ver, isLatest);
    }

    private static List<JSONObject> filterRows(List<JSONObject> rows, String query, Set<String> filters) {
        String q = query == null ? "" : query.trim().toLowerCase();
        String[] tokens = q.isEmpty() ? new String[0] : q.split("\\s+");
        List<JSONObject> out = new ArrayList<>();
        for (JSONObject r : rows) {
            if (!filters.isEmpty() && !filters.contains(rowBucket(r))) continue;
            if (tokens.length > 0) {
                String hay = (str(r, "title") + " "
                        + str(r, "artifact_uri") + " "
                        + str(r, "source_case_id") + " "
                        + str(r, "producer_seat") + " "
                        + str(r, "content")).toLowerCase();
                boolean allMatch = true;
                for (String tok : tokens) {
                    if (!tok.isEmpty() && !hay.contains(tok)) {
                        allMatch = false;
                        break;
                    }
                }
                if (!allMatch) continue;
            }
            out.add(r);
        }
        return out;
    }

    private static String extractSearchSnippet(String content, String query) {
        if (content == null || content.trim().isEmpty()) return "";
        String flat = content.replace('\r', ' ').replace('\n', ' ').replaceAll("\\s+", " ").trim();
        if (flat.isEmpty()) return "";
        String low = flat.toLowerCase();
        String[] tokens = query == null ? new String[0] : query.trim().toLowerCase().split("\\s+");
        int hit = -1;
        for (String tok : tokens) {
            if (tok.isEmpty()) continue;
            int idx = low.indexOf(tok);
            if (idx >= 0 && (hit < 0 || idx < hit)) hit = idx;
        }
        int maxLen = 160;
        if (hit < 0) {
            return flat.length() <= maxLen ? flat : flat.substring(0, maxLen) + "…";
        }
        int start = Math.max(0, hit - 45);
        int end = Math.min(flat.length(), start + maxLen);
        String slice = flat.substring(start, end).trim();
        return (start > 0 ? "…" : "") + slice + (end < flat.length() ? "…" : "");
    }

    private void renderSpaceHome(
            HTMLElement canvas,
            List<JSONObject> allVisibleLatest,
            List<JSONObject> visibleRows,
            Map<String, Integer> maxVerByKey,
            HTMLElement sidebarSearchInput,
            java.util.function.Consumer<String> onSelectKey,
            java.util.function.Consumer<String> onSearchChange) {

        canvas.removeAttribute("data-artifact-ref");
        canvas.removeAttribute("data-artifact-title");
        Host.setContextFocus("", "", "");

        Element existingHome = canvas.querySelector("#hub-wiki-home");
        HTMLElement homeRoot;
        HTMLElement homeSearch;
        HTMLElement homeCount;
        HTMLElement resultsHost;

        if (existingHome != null) {
            homeRoot = (HTMLElement) existingHome;
            homeSearch = (HTMLElement) homeRoot.querySelector("#hub-home-search");
            homeCount = (HTMLElement) homeRoot.querySelector(".hub-home-count");
            resultsHost = (HTMLElement) homeRoot.querySelector("#hub-home-results");
            if (homeSearch != null && !searchQuery.equals(fieldValue(homeSearch))) {
                setFieldValue(homeSearch, searchQuery);
            }
        } else {
            canvas.innerHTML = "";
            homeRoot = add(canvas, "section", "");
            homeRoot.id = "hub-wiki-home";
            homeRoot.className = "hub-wiki-home";

            HTMLElement head = add(homeRoot, "header", "");
            head.className = "hub-home-head";
            HTMLElement headText = add(head, "div", "");
            add(headText, "h2", Labels.t("hub.wikiSpace", "산출물 위키")).className = "hub-home-title";
            add(headText, "p", Labels.t("hub.wikiHomeSubtitle", "폴더별 계층 구조와 최신 정본 문서를 한눈에 탐색하고 본문 내용까지 통합 검색합니다.")).className = "panel-sub";
            homeCount = add(head, "span", "");
            homeCount.className = "hub-home-count";

            HTMLElement searchBar = add(homeRoot, "div", "");
            searchBar.className = "hub-home-search-bar";
            homeSearch = add(searchBar, "md-outlined-text-field", "");
            homeSearch.id = "hub-home-search";
            homeSearch.setAttribute("type", "search");
            homeSearch.className = "hub-home-search";
            String ph = Labels.t("hub.wikiHomeSearchPlaceholder", "제목, 경로, 케이스 ID, 마크다운 본문 검색...");
            homeSearch.setAttribute("label", ph);
            homeSearch.setAttribute("placeholder", ph);
            homeSearch.setAttribute("aria-label", ph);
            Icons.slot(homeSearch, "leading-icon", Icons.MAGNIFYING_GLASS);
            if (!searchQuery.isEmpty()) setFieldValue(homeSearch, searchQuery);
            final HTMLElement hsRef = homeSearch;
            homeSearch.addEventListener("input", evt -> onSearchChange.accept(fieldValue(hsRef)));

            resultsHost = add(homeRoot, "div", "");
            resultsHost.id = "hub-home-results";
            resultsHost.className = "hub-home-results";
        }

        if (homeCount != null) {
            homeCount.textContent = Labels.t("hub.wikiCountShown", "표시") + " " + visibleRows.size()
                    + " / " + Labels.t("hub.wikiCountTotal", "전체") + " " + allVisibleLatest.size() + Labels.t("hub.s017", "건");
        }
        if (resultsHost == null) return;
        resultsHost.innerHTML = "";

        if (visibleRows.isEmpty()) {
            HTMLElement emptyWrap = add(resultsHost, "div", "");
            emptyWrap.className = "hub-wiki-empty-doc";
            add(emptyWrap, "p", Labels.t("hub.s036", "필터 조건에 해당하는 산출물 없음"));
            return;
        }

        // When user typed a search query, render flat full-text search results with matched body snippets.
        if (!searchQuery.trim().isEmpty()) {
            add(resultsHost, "h3", Labels.t("hub.wikiSearchResults", "검색 결과") + " (" + visibleRows.size() + ")").className = "hub-home-section-title";
            HTMLElement list = add(resultsHost, "div", "");
            list.className = "hub-search-results";
            for (JSONObject doc : visibleRows) {
                String key = rowKey(doc);
                String uri = str(doc, "artifact_uri");
                String ver = str(doc, "version");
                String originZone = str(doc, "origin_zone");
                Integer maxV = maxVerByKey.get(uri + "|" + originZone);
                boolean isLatest = maxV == null || parseVer(ver) == maxV;
                String title = str(doc, "title").trim();
                if (title.isEmpty()) title = uri;

                HTMLElement item = add(list, "button", "");
                item.setAttribute("type", "button");
                item.className = "hub-search-result-card";
                item.setAttribute("data-artifact-ref", uri + "@v" + ver);

                HTMLElement top = add(item, "div", "");
                top.className = "hub-search-result-head";
                add(top, "span", title).className = "hub-search-result-title";
                add(top, "span", rowBadge(doc, isLatest)).className = "badge " + rowTone(doc, isLatest);

                HTMLElement meta = add(item, "div", "");
                meta.className = "hub-search-result-meta";
                add(meta, "code", uri + " @v" + ver);
                String cid = str(doc, "source_case_id").trim();
                if (!cid.isEmpty()) add(meta, "span", cid).className = "badge neutral";
                String seat = str(doc, "producer_seat").trim();
                if (!seat.isEmpty()) add(meta, "span", seat).className = "hub-search-result-seat";

                String snippet = extractSearchSnippet(str(doc, "content"), searchQuery);
                if (!snippet.isEmpty()) {
                    add(item, "p", snippet).className = "hub-search-snippet";
                }
                item.addEventListener("click", evt -> onSelectKey.accept(key));
            }
            return;
        }

        // Default Space Home: Folder-grouped hierarchy cards
        TreeNode rootNode = buildTree(visibleRows);
        HTMLElement grid = add(resultsHost, "div", "");
        grid.className = "hub-home-grid";

        for (TreeNode folder : rootNode.children.values()) {
            renderHomeFolderCard(grid, formatFolderName(folder.name), folder.path, folder, maxVerByKey, onSelectKey);
        }
        if (!rootNode.docs.isEmpty()) {
            TreeNode rootOnly = new TreeNode("", "");
            rootOnly.docs.addAll(rootNode.docs);
            renderHomeFolderCard(grid, Labels.t("hub.wikiRootFolder", "일반 문서"), "", rootOnly, maxVerByKey, onSelectKey);
        }
    }

    private void renderHomeFolderCard(
            HTMLElement grid,
            String folderTitle,
            String folderPath,
            TreeNode folderNode,
            Map<String, Integer> maxVerByKey,
            java.util.function.Consumer<String> onSelectKey) {

        HTMLElement card = add(grid, "md-outlined-card", "");
        card.className = "hub-home-folder-card";
        HTMLElement inner = add(card, "div", "");
        inner.className = "hub-home-folder-inner";

        HTMLElement head = add(inner, "div", "");
        head.className = "hub-home-folder-head";
        HTMLElement titleWrap = add(head, "div", "");
        titleWrap.className = "hub-home-folder-title-wrap";
        Icons.inline(titleWrap, Icons.FOLDER_OPEN);
        add(titleWrap, "h3", folderTitle).className = "hub-home-folder-title";
        if (!folderPath.isEmpty()) {
            add(titleWrap, "code", folderPath + "/").className = "hub-home-folder-path";
        }
        add(head, "span", folderNode.totalDocs() + Labels.t("hub.s017", "건")).className = "badge neutral";

        HTMLElement docList = add(inner, "div", "");
        docList.className = "hub-home-doc-list";
        appendHomeFolderDocs(docList, folderNode, "", maxVerByKey, onSelectKey);
    }

    private void appendHomeFolderDocs(
            HTMLElement docList,
            TreeNode node,
            String relPrefix,
            Map<String, Integer> maxVerByKey,
            java.util.function.Consumer<String> onSelectKey) {

        for (JSONObject doc : node.docs) {
            String key = rowKey(doc);
            String uri = str(doc, "artifact_uri");
            String ver = str(doc, "version");
            String originZone = str(doc, "origin_zone");
            Integer maxV = maxVerByKey.get(uri + "|" + originZone);
            boolean isLatest = maxV == null || parseVer(ver) == maxV;
            String tone = rowTone(doc, isLatest);
            String title = str(doc, "title").trim();
            if (title.isEmpty()) {
                int slash = uri.lastIndexOf('/');
                title = slash >= 0 ? uri.substring(slash + 1) : uri;
            }
            int derivedCnt = values(doc, "derived_from").size();

            HTMLElement rowBtn = add(docList, "button", "");
            rowBtn.setAttribute("type", "button");
            rowBtn.className = "hub-home-doc-row";
            rowBtn.setAttribute("data-artifact-ref", uri + "@v" + ver);

            HTMLElement dot = add(rowBtn, "span", "");
            dot.className = "hub-wiki-dot tone-" + tone;
            HTMLElement textWrap = add(rowBtn, "span", "");
            textWrap.className = "hub-home-doc-text";
            if (!relPrefix.isEmpty()) {
                add(textWrap, "span", relPrefix + " / ").className = "hub-home-doc-prefix";
            }
            add(textWrap, "span", title).className = "hub-home-doc-title";

            HTMLElement right = add(rowBtn, "span", "");
            right.className = "hub-home-doc-right";
            if (derivedCnt > 0) {
                add(right, "span", Labels.t("hub.wikiDerivedCount", "파생") + " " + derivedCnt).className = "hub-home-derived-chip";
            }
            add(right, "span", "v" + ver).className = "hub-wiki-item-ver";

            rowBtn.addEventListener("click", evt -> onSelectKey.accept(key));
        }
        for (TreeNode child : node.children.values()) {
            String nextPrefix = relPrefix.isEmpty() ? child.name : (relPrefix + "/" + child.name);
            appendHomeFolderDocs(docList, child, nextPrefix, maxVerByKey, onSelectKey);
        }
    }

    private static TreeNode buildTree(List<JSONObject> rows) {
        TreeNode root = new TreeNode("", "");
        for (JSONObject row : rows) {
            String uri = str(row, "artifact_uri").trim();
            String[] parts = uri.split("/");
            TreeNode cur = root;
            StringBuilder acc = new StringBuilder();
            for (int i = 0; i < parts.length - 1; i++) {
                String seg = parts[i].trim();
                if (seg.isEmpty()) continue;
                if (acc.length() > 0) acc.append("/");
                acc.append(seg);
                TreeNode next = cur.children.get(seg);
                if (next == null) {
                    next = new TreeNode(seg, acc.toString());
                    cur.children.put(seg, next);
                }
                cur = next;
            }
            cur.docs.add(row);
        }
        root.sortByRecent();
        return root;
    }

    private void renderTreeChildren(
            HTMLElement container,
            TreeNode node,
            Map<String, Integer> maxVerByKey,
            int depth,
            java.util.function.Consumer<String> onSelect) {

        for (JSONObject doc : node.docs) {
            renderTreePageItem(container, doc, maxVerByKey, depth, onSelect);
        }
        for (TreeNode child : node.children.values()) {
            // If this folder has a single matching parent doc and children, still group neatly under <details open>.
            HTMLElement folder = add(container, "details", "");
            folder.className = "hub-wiki-folder";
            folder.setAttribute("open", "");

            HTMLElement sum = add(folder, "summary", "");
            sum.className = "hub-wiki-folder-head";
            Icons.inline(sum, Icons.FOLDER_OPEN);
            HTMLElement fname = add(sum, "span", formatFolderName(child.name));
            fname.className = "hub-wiki-folder-name";
            HTMLElement fcnt = add(sum, "span", String.valueOf(child.totalDocs()));
            fcnt.className = "hub-wiki-folder-count";

            HTMLElement childrenWrap = add(folder, "div", "");
            childrenWrap.className = "hub-wiki-folder-children";
            renderTreeChildren(childrenWrap, child, maxVerByKey, depth + 1, onSelect);
        }
    }

    private static String formatFolderName(String raw) {
        if ("docs".equals(raw)) return Labels.t("hub.folder.docs", "개발 문서");
        if ("releases".equals(raw)) return Labels.t("hub.folder.releases", "릴리즈");
        if ("specs".equals(raw)) return Labels.t("hub.folder.specs", "설계·명세");
        if ("services".equals(raw)) return Labels.t("hub.folder.services", "서비스");
        if ("cases".equals(raw)) return Labels.t("hub.folder.cases", "케이스");
        return raw;
    }

    private void renderTreePageItem(
            HTMLElement container,
            JSONObject doc,
            Map<String, Integer> maxVerByKey,
            int depth,
            java.util.function.Consumer<String> onSelect) {

        String key = rowKey(doc);
        String uri = str(doc, "artifact_uri");
        String ver = str(doc, "version");
        String originZone = str(doc, "origin_zone");
        Integer maxV = maxVerByKey.get(uri + "|" + originZone);
        boolean isLatest = maxV == null || parseVer(ver) == maxV;
        String tone = rowTone(doc, isLatest);
        String title = str(doc, "title").trim();
        if (title.isEmpty()) {
            int slash = uri.lastIndexOf('/');
            title = slash >= 0 ? uri.substring(slash + 1) : uri;
        }

        HTMLElement btn = add(container, "button", "");
        btn.setAttribute("type", "button");
        btn.className = "hub-wiki-tree-item" + (key.equals(selectedKey) ? " is-selected" : "");
        btn.setAttribute("data-artifact-ref", uri + "@v" + ver);
        btn.setAttribute("data-hub-bucket", rowBucket(doc));
        btn.setAttribute("title", uri + " @v" + ver);

        HTMLElement dot = add(btn, "span", "");
        dot.className = "hub-wiki-dot tone-" + tone;
        HTMLElement label = add(btn, "span", title);
        label.className = "hub-wiki-item-title";
        HTMLElement verTag = add(btn, "span", "v" + ver);
        verTag.className = "hub-wiki-item-ver";

        btn.addEventListener("click", evt -> onSelect.accept(key));
    }

    private void renderDocumentCanvas(
            HTMLElement canvas,
            JSONObject row,
            Map<String, Integer> maxVerByKey,
            Map<String, List<JSONObject>> versionsByBaseZone,
            Map<String, String> keyByRef,
            Map<String, List<String>> derivedByMap,
            boolean allowDeclass,
            String fallbackCaseId,
            java.util.function.Consumer<String> onSelectKey,
            Runnable onBackHome) {

        String uri = str(row, "artifact_uri");
        String ver = str(row, "version");
        String fullKey = uri + "@v" + ver;
        String originZone = str(row, "origin_zone");
        String baseZone = uri + "|" + originZone;
        Integer maxV = maxVerByKey.get(baseZone);
        boolean isLatest = maxV == null || parseVer(ver) == maxV;
        boolean tainted = "true".equals(str(row, "tainted"));
        boolean stale = "true".equals(str(row, "stale"));
        String tone = rowTone(row, isLatest);
        String badgeText = rowBadge(row, isLatest);
        String content = str(row, "content");
        String docTitle = str(row, "title").trim();
        if (docTitle.isEmpty()) docTitle = uri;
        canvas.setAttribute("data-artifact-ref", fullKey);
        canvas.setAttribute("data-artifact-title", docTitle);
        Host.setContextFocus("artifact", fullKey, docTitle);

        // 1. Top Breadcrumb & Toolbar
        HTMLElement topBar = add(canvas, "div", "");
        topBar.className = "hub-wiki-topbar";

        HTMLElement crumb = add(topBar, "div", "");
        crumb.className = "hub-wiki-breadcrumb";
        HTMLElement backBtn = add(crumb, "md-text-button", Labels.t("hub.wikiBackHome", "전체 목록으로"));
        backBtn.id = "hub-back-home-btn";
        backBtn.className = "hub-back-home-btn";
        Icons.slot(backBtn, "icon", Icons.ARROW_LEFT);
        backBtn.addEventListener("click", evt -> onBackHome.run());
        HTMLElement rootCrumb = add(crumb, "button", Labels.t("hub.wikiSpace", "산출물 위키"));
        rootCrumb.setAttribute("type", "button");
        rootCrumb.className = "hub-wiki-crumb-root is-clickable";
        rootCrumb.addEventListener("click", evt -> onBackHome.run());
        for (String seg : uri.split("/")) {
            String s = seg.trim();
            if (s.isEmpty()) continue;
            add(crumb, "span", "/").className = "hub-wiki-crumb-sep";
            add(crumb, "span", s).className = "hub-wiki-crumb-seg";
        }

        HTMLElement tools = add(topBar, "div", "");
        tools.className = "hub-wiki-tools";

        // Version switcher dropdown if multiple versions exist (avoids crowding toolbar with dozens of chips)
        List<JSONObject> verList = versionsByBaseZone.get(baseZone);
        if (verList != null && verList.size() > 1) {
            HTMLElement verSelect = add(tools, "md-outlined-select", "");
            verSelect.id = "hub-version-select";
            verSelect.className = "hub-wiki-ver-select";
            verSelect.setAttribute("label", Labels.t("hub.wikiVersionLabel", "버전"));
            verSelect.setAttribute("aria-label", Labels.t("hub.wikiVersionLabel", "버전"));
            String curRowKey = rowKey(row);
            for (JSONObject vRow : verList) {
                String vStr = str(vRow, "version");
                String vKey = rowKey(vRow);
                boolean activeVer = vKey.equals(curRowKey);
                boolean isLatestVer = maxV != null && parseVer(vStr) == maxV;
                String optLabel = isLatestVer
                        ? ("v" + vStr + " (" + Labels.t("hub.wikiLatestTag", "최신") + ")")
                        : ("v" + vStr);
                HTMLElement opt = add(verSelect, "md-select-option", "");
                opt.setAttribute("value", vKey);
                if (activeVer) {
                    opt.setAttribute("selected", "");
                    Js.asPropertyMap(opt).set("selected", true);
                }
                HTMLElement headline = add(opt, "div", optLabel);
                headline.setAttribute("slot", "headline");
            }
            setFieldValue(verSelect, curRowKey);
            verSelect.addEventListener("change", evt -> {
                String picked = fieldValue(verSelect).trim();
                if (!picked.isEmpty() && !picked.equals(curRowKey)) {
                    onSelectKey.accept(picked);
                }
            });
        }

        HTMLElement rawToggleBtn = null;
        if (!content.isEmpty()) {
            rawToggleBtn = add(tools, "md-outlined-button", Labels.t("docReader.viewRaw", "원문 보기"));
            rawToggleBtn.className = "doc-reader-toggle hub-wiki-raw-btn";
        }

        // 2. Document Title + Status Badges
        HTMLElement docHead = add(canvas, "header", "");
        docHead.className = "hub-wiki-doc-header";
        HTMLElement h1 = add(docHead, "h2", docTitle);
        h1.className = "hub-wiki-doc-title";

        HTMLElement badges = add(docHead, "div", "");
        badges.className = "hub-wiki-doc-badges";
        add(badges, "span", badgeText).className = "badge " + tone;
        add(badges, "span", originZone).className = "badge neutral";
        add(badges, "code", uri + " @v" + ver).className = "hub-wiki-uri-code";
        if (stale) add(badges, "span", Labels.t("hub.s026", "재검토 필요")).className = "badge warn";

        // 3. Confluence-style Byline Metadata Strip
        HTMLElement byline = add(canvas, "div", "");
        byline.className = "hub-wiki-byline";
        String producer = str(row, "producer_seat").trim();
        if (!producer.isEmpty()) {
            addBylineItem(byline, Labels.t("hub.s021", "작성 에이전트"), producer, null);
        }
        String caseId = str(row, "source_case_id").trim();
        if (!caseId.isEmpty()) {
            addBylineItem(byline, Labels.t("hub.s022", "출처 케이스"), caseId, () -> Host.go("/cases/" + URL.encodePathSegment(caseId)));
        }
        addBylineItem(byline, Labels.t("hub.s023", "검증 상태"),
                tainted ? Labels.t("hub.s003", "정제 필요") : Labels.t("hub.s024", "오염 신호 없음"), null);
        JSONObject receipt = obj(row, "gate_receipt");
        if (receipt != null) {
            String receiptId = str(receipt, "receipt_id");
            String verifier = str(receipt, "verifier_delegate");
            if ("operator_bootstrap".equals(receiptId)) {
                addBylineItem(byline, Labels.t("hub.s027", "등재 경로"), Labels.t("hub.s028", "운영자 부트스트랩 (Gate 미실행)"), null);
            } else if (!verifier.isEmpty()) {
                addBylineItem(byline, Labels.t("hub.s029", "교차 검증"), str(receipt, "producer_delegate") + " → " + verifier, null);
            }
        }
        if (!str(row, "sha256").isEmpty()) {
            addBylineItem(byline, Labels.t("hub.s030", "무결성 검증"), Labels.t("hub.s031", "정본 내용 고정됨"), null);
        }

        // 4. Bidirectional Lineage Chips (upstream derived_from + downstream derived_by)
        List<JSONValue> lineage = values(row, "derived_from");
        String declassSrc = str(row, "declassified_from_uri");
        List<String> derivedBy = derivedByMap.get(fullKey);
        if ((derivedBy == null || derivedBy.isEmpty()) && derivedByMap.containsKey(uri)) {
            derivedBy = derivedByMap.get(uri);
        }
        boolean hasUpstream = !lineage.isEmpty() || !declassSrc.isEmpty();
        boolean hasDownstream = derivedBy != null && !derivedBy.isEmpty();
        if (hasUpstream || hasDownstream) {
            HTMLElement linBar = add(canvas, "div", "");
            linBar.className = "hub-wiki-lineage-bar";
            if (hasUpstream) {
                HTMLElement upGroup = add(linBar, "div", "");
                upGroup.className = "hub-wiki-lineage-group";
                add(upGroup, "span", Labels.t("hub.wikiLineageUpstream", "상위 참조")).className = "hub-wiki-lineage-label";
                HTMLElement chips = add(upGroup, "md-chip-set", "");
                chips.className = "chips";
                if (!declassSrc.isEmpty()) {
                    appendWikiLineageChip(chips, Labels.t("hub.s032", "반출 원본: ") + declassSrc, declassSrc, keyByRef, onSelectKey);
                }
                for (JSONValue item : lineage) {
                    if (item.isString() != null) {
                        String ref = item.isString().stringValue();
                        appendWikiLineageChip(chips, ref, ref, keyByRef, onSelectKey);
                    }
                }
            }
            if (hasDownstream) {
                HTMLElement downGroup = add(linBar, "div", "");
                downGroup.className = "hub-wiki-lineage-group";
                add(downGroup, "span", Labels.t("hub.wikiLineageDownstream", "하위 파생")).className = "hub-wiki-lineage-label";
                HTMLElement chips = add(downGroup, "md-chip-set", "");
                chips.className = "chips";
                for (String childRef : derivedBy) {
                    appendWikiLineageChip(chips, childRef, childRef, keyByRef, onSelectKey);
                }
            }
        }

        // 5. Full Rendered Markdown Document Body (Confluence canvas)
        HTMLElement bodyWrap = add(canvas, "div", "");
        bodyWrap.className = "hub-wiki-body";
        if (!content.isEmpty()) {
            HTMLElement mdWrap = renderMarkdown(bodyWrap, content);
            HTMLElement rawPre = add(bodyWrap, "pre", content);
            rawPre.className = "doc-reader-raw";
            rawPre.setAttribute("hidden", "");
            if (rawToggleBtn != null) {
                final HTMLElement toggleEl = rawToggleBtn;
                toggleEl.addEventListener("click", evt -> {
                    boolean showRaw = rawPre.hasAttribute("hidden");
                    if (showRaw) {
                        rawPre.removeAttribute("hidden");
                        mdWrap.setAttribute("hidden", "");
                    } else {
                        rawPre.setAttribute("hidden", "");
                        mdWrap.removeAttribute("hidden");
                    }
                    toggleEl.textContent = showRaw
                            ? Labels.t("docReader.viewRendered", "서식 보기")
                            : Labels.t("docReader.viewRaw", "원문 보기");
                });
            }
        } else {
            HTMLElement noContent = add(bodyWrap, "p", Labels.t("hub.wikiNoContent", "이 산출물에는 저장된 본문 미리보기가 없습니다."));
            noContent.className = "hub-wiki-empty-content";
        }

        // 6. Declassification Box (for eligible secure artifacts)
        if (allowDeclass && "secure".equals(originZone) && !tainted && !uri.endsWith(".public")) {
            String defCase = !caseId.isEmpty() ? caseId : fallbackCaseId;
            HTMLElement dBox = add(canvas, "details", "");
            dBox.className = "inquiry-box declass-request-box hub-wiki-declass";
            HTMLElement dSum = add(dBox, "summary", "");
            dSum.className = "form-summary";
            Icons.inline(dSum, Icons.SHIELD_CHECK);
            add(dSum, "span", Labels.t("hub.s037", "비식별 공개본(.public) 반출 요청"));

            HTMLElement dGrid = add(dBox, "div", "");
            dGrid.className = "form-grid";

            HTMLElement caseInput = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
            caseInput.setAttribute("id", "declass-case-input");
            caseInput.className = "declass-case-input";
            caseInput.setAttribute("label", Labels.t("hub.s038", "심사 연결 케이스 ID"));
            caseInput.setAttribute("aria-label", Labels.t("hub.s038", "심사 연결 케이스 ID"));
            caseInput.setAttribute("placeholder", defCase.isEmpty() ? "CASE-18" : defCase);
            Icons.slot(caseInput, "leading-icon", Icons.FOLDER_OPEN);
            if (!defCase.isEmpty()) setFieldValue(caseInput, defCase);
            dGrid.appendChild(caseInput);

            HTMLElement sumInput = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
            sumInput.setAttribute("id", "declass-summary-input");
            sumInput.className = "declass-summary-input form-span-full";
            sumInput.setAttribute("type", "textarea");
            sumInput.setAttribute("rows", "3");
            sumInput.setAttribute("label", Labels.t("hub.s039", "비식별 공개 요약문 (시크릿/사내 호스트/5줄 초과 코드 금지)"));
            sumInput.setAttribute("aria-label", Labels.t("hub.s039", "비식별 공개 요약문 (시크릿/사내 호스트/5줄 초과 코드 금지)"));
            sumInput.setAttribute("placeholder", docTitle + " — 공개 요약본");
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
            subBtn.setAttribute("id", "submit-declass-btn");
            subBtn.classList.add("submit-declass-btn");
        }
    }

    private static void addBylineItem(HTMLElement parent, String label, String value, Runnable onClick) {
        HTMLElement item = add(parent, "div", "");
        item.className = "hub-wiki-byline-item";
        add(item, "span", label).className = "hub-wiki-byline-k";
        if (onClick != null) {
            HTMLElement btn = add(item, "button", value);
            btn.setAttribute("type", "button");
            btn.className = "hub-wiki-byline-link";
            btn.addEventListener("click", evt -> onClick.run());
        } else {
            add(item, "span", value).className = "hub-wiki-byline-v";
        }
    }

    private static void appendWikiLineageChip(
            HTMLElement chipSet,
            String label,
            String ref,
            Map<String, String> keyByRef,
            java.util.function.Consumer<String> onSelectKey) {
        HTMLElement chip = add(chipSet, "md-assist-chip", "");
        chip.className = "lineage-chip";
        chip.setAttribute("label", label);
        Icons.slot(chip, "icon", Icons.CODE_BRANCH);
        chip.addEventListener("click", evt -> {
            String target = keyByRef.get(ref);
            if (target != null) {
                onSelectKey.accept(target);
            }
        });
    }

    private static void addUniqueRef(Map<String, List<String>> map, String key, String value) {
        if (key == null || key.isEmpty() || value == null || value.isEmpty() || key.equals(value)) return;
        List<String> list = map.get(key);
        if (list == null) {
            list = new ArrayList<>();
            map.put(key, list);
        }
        if (!list.contains(value)) {
            list.add(value);
        }
    }

    private static Set<String> collectFocusedLineage(
            String focusId,
            Map<String, List<String>> parentsOf,
            Map<String, List<String>> childrenOf) {
        Set<String> out = new HashSet<>();
        if (focusId == null || focusId.isEmpty()) return out;
        out.add(focusId);

        List<String> upQueue = new ArrayList<>();
        upQueue.add(focusId);
        for (int i = 0; i < upQueue.size(); i++) {
            String cur = upQueue.get(i);
            List<String> parents = parentsOf.get(cur);
            if (parents == null) continue;
            for (String p : parents) {
                if (out.add(p)) upQueue.add(p);
            }
        }

        List<String> downQueue = new ArrayList<>();
        downQueue.add(focusId);
        for (int i = 0; i < downQueue.size(); i++) {
            String cur = downQueue.get(i);
            List<String> children = childrenOf.get(cur);
            if (children == null) continue;
            for (String c : children) {
                if (out.add(c)) downQueue.add(c);
            }
        }
        return out;
    }

    private void renderLineageHost(List<JSONObject> rows, Map<String, Integer> maxVerByKey) {
        HTMLElement host = add(root(), "div", "");
        host.id = "hub-lineage-host";
        host.className = "hub-lineage-host";
        refreshLineageRef = () -> renderLineageGraph(host, rows, maxVerByKey);
        refreshLineageRef.run();
    }

    private void renderLineageGraph(HTMLElement host, List<JSONObject> rows, Map<String, Integer> maxVerByKey) {
        host.innerHTML = "";
        Map<String, String> latestByBase = new LinkedHashMap<>();
        List<FlowGraph.Node> allNodes = new ArrayList<>();
        List<FlowGraph.Edge> allEdges = new ArrayList<>();
        Map<String, Boolean> knownIds = new LinkedHashMap<>();
        Map<String, String> keyBySelKey = new LinkedHashMap<>();

        String focusedNodeId = "";
        for (JSONObject row : rows) {
            String uri = str(row, "artifact_uri");
            String ver = str(row, "version");
            String key = uri + "@v" + ver;
            String selKey = rowKey(row);
            latestByBase.put(uri, key);
            knownIds.put(key, true);
            keyBySelKey.put(selKey, key);
            if (selKey.equals(selectedKey)) {
                focusedNodeId = key;
            }
        }
        if (focusedNodeId.isEmpty() && !selectedKey.isEmpty()) {
            int pipe = selectedKey.indexOf('|');
            String refPart = pipe > 0 ? selectedKey.substring(0, pipe) : selectedKey;
            int atV = refPart.lastIndexOf("@v");
            String baseUri = atV > 0 ? refPart.substring(0, atV) : refPart;
            if (knownIds.containsKey(refPart)) {
                focusedNodeId = refPart;
            } else if (latestByBase.containsKey(baseUri)) {
                focusedNodeId = latestByBase.get(baseUri);
            }
        }
        final String activeFocusId = focusedNodeId;

        for (JSONObject row : rows) {
            String uri = str(row, "artifact_uri");
            String ver = str(row, "version");
            String key = uri + "@v" + ver;
            String selKey = rowKey(row);
            String zone = str(row, "origin_zone");
            Integer maxV = maxVerByKey.get(uri + "|" + zone);
            boolean isLatest = maxV == null || parseVer(ver) == maxV;
            String badge = key.equals(activeFocusId)
                    ? Labels.t("hub.wikiLineageCurrent", "현재 문서")
                    : rowBadge(row, isLatest);
            String tone = key.equals(activeFocusId) ? "active" : rowTone(row, isLatest);
            String caseId = str(row, "source_case_id");
            String meta = str(row, "producer_seat") + (caseId.isEmpty() ? "" : " / " + caseId);
            Runnable onClick = () -> {
                selectedKey = selKey;
                showFullLineage = false;
                Host.syncURL(hubDocUrl(uri, ver, isLatest), false);
                if (refreshWikiRef != null) refreshWikiRef.run();
                Element wikiEl = DomGlobal.document.getElementById("hub-wiki-root");
                if (wikiEl != null) wikiEl.scrollIntoView();
            };
            allNodes.add(new FlowGraph.Node(key, key, str(row, "title"), meta, badge, tone, -1, onClick));
        }

        Map<String, List<String>> parentsOf = new LinkedHashMap<>();
        Map<String, List<String>> childrenOf = new LinkedHashMap<>();
        for (JSONObject row : rows) {
            String targetKey = str(row, "artifact_uri") + "@v" + str(row, "version");
            for (JSONValue item : values(row, "derived_from")) {
                if (item.isString() == null) continue;
                String rawRef = item.isString().stringValue();
                String resolved = resolveRef(rawRef, knownIds, latestByBase);
                if (!knownIds.containsKey(resolved)) {
                    knownIds.put(resolved, true);
                    allNodes.add(new FlowGraph.Node(resolved, resolved, Labels.t("hub.s007", "상위 참조 산출물"), "", Labels.t("hub.s008", "참조"), "neutral", -1, null));
                }
                allEdges.add(new FlowGraph.Edge(resolved, targetKey, "normal", Labels.t("hub.s009", "파생")));
                addUniqueRef(parentsOf, targetKey, resolved);
                addUniqueRef(childrenOf, resolved, targetKey);
            }
            String declassSrc = str(row, "declassified_from_uri");
            if (!declassSrc.isEmpty()) {
                String resolved = resolveRef(declassSrc, knownIds, latestByBase);
                if (!knownIds.containsKey(resolved)) {
                    knownIds.put(resolved, true);
                    allNodes.add(new FlowGraph.Node(resolved, resolved, Labels.t("hub.s010", "반출 원본 산출물"), "secure", Labels.t("hub.s011", "원본"), "done", -1, null));
                }
                allEdges.add(new FlowGraph.Edge(resolved, targetKey, "dashed", Labels.t("hub.s012", "반출 승인")));
                addUniqueRef(parentsOf, targetKey, resolved);
                addUniqueRef(childrenOf, resolved, targetKey);
            }
        }

        if (allEdges.isEmpty()) {
            HTMLElement fold = add(host, "details", "");
            fold.id = "lineage-graph";
            fold.className = "flow-panel hub-lineage-empty";
            HTMLElement sum = add(fold, "summary", Labels.t("hub.s013", "산출물 저장소 파생 및 반출 계보 그래프"));
            sum.className = "form-summary";
            add(fold, "p", Labels.t("hub.wikiNoLineage", "파생(derived_from) 또는 반출 계보가 연결된 산출물이 없습니다.")).className = "panel-sub";
            return;
        }

        Map<String, Boolean> allConnectedIds = new LinkedHashMap<>();
        Map<String, Boolean> nonReleaseConnectedIds = new LinkedHashMap<>();
        int releaseOnlyEdgeCount = 0;
        for (FlowGraph.Edge e : allEdges) {
            allConnectedIds.put(e.fromId, true);
            allConnectedIds.put(e.toId, true);
            if (isReleaseOnlyEdge(e)) {
                releaseOnlyEdgeCount++;
            } else {
                nonReleaseConnectedIds.put(e.fromId, true);
                nonReleaseConnectedIds.put(e.toId, true);
            }
        }
        int totalConnectedCount = showReleaseLineage ? allConnectedIds.size() : nonReleaseConnectedIds.size();
        if (totalConnectedCount == 0) {
            totalConnectedCount = allConnectedIds.size();
        }
        final int hiddenReleaseEdges = releaseOnlyEdgeCount;

        boolean focusedMode = !activeFocusId.isEmpty() && !showFullLineage;
        List<FlowGraph.Node> displayNodes = new ArrayList<>();
        List<FlowGraph.Edge> displayEdges = new ArrayList<>();
        if (focusedMode) {
            Set<String> focusIds = collectFocusedLineage(activeFocusId, parentsOf, childrenOf);
            Set<String> activeConnected = new HashSet<>();
            for (FlowGraph.Edge e : allEdges) {
                if (focusIds.contains(e.fromId) && focusIds.contains(e.toId)) {
                    displayEdges.add(e);
                    activeConnected.add(e.fromId);
                    activeConnected.add(e.toId);
                }
            }
            for (FlowGraph.Node n : allNodes) {
                if (activeConnected.contains(n.id)) {
                    displayNodes.add(n);
                }
            }
        } else {
            Set<String> visibleConnected = new HashSet<>();
            for (FlowGraph.Edge e : allEdges) {
                if (!showReleaseLineage && isReleaseOnlyEdge(e)) {
                    continue;
                }
                displayEdges.add(e);
                visibleConnected.add(e.fromId);
                visibleConnected.add(e.toId);
            }
            for (FlowGraph.Node n : allNodes) {
                if (visibleConnected.contains(n.id)) {
                    displayNodes.add(n);
                }
            }
        }

        if (focusedMode && displayEdges.isEmpty()) {
            HTMLElement fold = add(host, "details", "");
            fold.id = "lineage-graph";
            fold.className = "flow-panel hub-lineage-fold hub-lineage-empty";
            HTMLElement sum = add(fold, "summary", "");
            sum.className = "form-summary hub-lineage-summary";
            add(sum, "span", Labels.t("hub.wikiLineageFocusEmptyTitle", "현재 문서 계보 (연결 없음)")).className = "hub-lineage-summary-title";
            HTMLElement actions = add(sum, "div", "");
            actions.className = "hub-lineage-summary-actions";
            HTMLElement scopeBtn = add(actions, "md-outlined-button",
                    Labels.t("hub.wikiLineageShowAll", "전체 계보 보기") + " (" + totalConnectedCount + Labels.t("hub.s017", "건") + ")");
            scopeBtn.id = "hub-lineage-scope-toggle";
            scopeBtn.className = "hub-lineage-scope-btn";
            scopeBtn.addEventListener("click", evt -> {
                evt.preventDefault();
                evt.stopPropagation();
                showFullLineage = true;
                lineageExpandedOnce = true;
                if (refreshLineageRef != null) refreshLineageRef.run();
            });
            add(fold, "p", Labels.t("hub.wikiLineageFocusEmpty", "현재 선택한 문서에는 연결된 파생 또는 반출 계보가 없습니다.")).className = "panel-sub";
            return;
        }

        if (!focusedMode && displayEdges.isEmpty() && hiddenReleaseEdges > 0) {
            HTMLElement fold = add(host, "details", "");
            fold.id = "lineage-graph";
            fold.className = "flow-panel hub-lineage-fold hub-lineage-empty";
            if (lineageExpandedOnce) {
                fold.setAttribute("open", "");
            }
            HTMLElement sum = add(fold, "summary", "");
            sum.className = "form-summary hub-lineage-summary";
            add(sum, "span", Labels.t("hub.s013", "산출물 저장소 파생 및 반출 계보 그래프") + " (0" + Labels.t("hub.s017", "건") + ")").className = "hub-lineage-summary-title";
            HTMLElement actions = add(sum, "div", "");
            actions.className = "hub-lineage-summary-actions";
            HTMLElement relBtn = add(actions, "md-outlined-button",
                    Labels.t("hub.wikiLineageShowReleases", "릴리즈 계보 포함") + " (" + hiddenReleaseEdges + Labels.t("hub.s017", "건") + ")");
            relBtn.id = "hub-lineage-releases-toggle";
            relBtn.className = "hub-lineage-scope-btn";
            relBtn.addEventListener("click", evt -> {
                evt.preventDefault();
                evt.stopPropagation();
                showReleaseLineage = true;
                lineageExpandedOnce = true;
                if (refreshLineageRef != null) refreshLineageRef.run();
            });
            add(fold, "p", Labels.t("hub.wikiLineageReleasesHiddenOnly", "릴리즈 자동 생성 계보만 존재합니다. 상단 버튼으로 포함해 볼 수 있습니다.")).className = "panel-sub";
            return;
        }

        HTMLElement fold = add(host, "details", "");
        fold.id = "lineage-graph";
        fold.className = "flow-panel hub-lineage-fold";
        boolean openByDefault = focusedMode || showFullLineage || lineageExpandedOnce;
        if (openByDefault) {
            fold.setAttribute("open", "");
        }

        HTMLElement sum = add(fold, "summary", "");
        sum.className = "form-summary hub-lineage-summary";
        String summaryLabel = focusedMode
                ? (Labels.t("hub.wikiLineageFocusTitle", "현재 문서 파생 및 반출 계보") + " (" + displayNodes.size() + Labels.t("hub.s017", "건") + ")")
                : (Labels.t("hub.s013", "산출물 저장소 파생 및 반출 계보 그래프") + " (" + displayNodes.size() + Labels.t("hub.s017", "건") + ")");
        add(sum, "span", summaryLabel).className = "hub-lineage-summary-title";

        boolean showRelToggle = !focusedMode && hiddenReleaseEdges > 0;
        if (showRelToggle || !activeFocusId.isEmpty()) {
            HTMLElement actions = add(sum, "div", "");
            actions.className = "hub-lineage-summary-actions";
            if (showRelToggle) {
                String relToggleText = showReleaseLineage
                        ? Labels.t("hub.wikiLineageHideReleases", "릴리즈 계보 숨김")
                        : (Labels.t("hub.wikiLineageShowReleases", "릴리즈 계보 포함") + " (" + hiddenReleaseEdges + Labels.t("hub.s017", "건") + ")");
                HTMLElement relBtn = add(actions, "md-outlined-button", relToggleText);
                relBtn.id = "hub-lineage-releases-toggle";
                relBtn.className = "hub-lineage-scope-btn";
                relBtn.addEventListener("click", evt -> {
                    evt.preventDefault();
                    evt.stopPropagation();
                    showReleaseLineage = !showReleaseLineage;
                    lineageExpandedOnce = true;
                    if (refreshLineageRef != null) refreshLineageRef.run();
                });
            }
            if (!activeFocusId.isEmpty()) {
                String toggleText = focusedMode
                        ? (Labels.t("hub.wikiLineageShowAll", "전체 계보 보기") + " (" + totalConnectedCount + Labels.t("hub.s017", "건") + ")")
                        : Labels.t("hub.wikiLineageShowFocus", "현재 문서 계보만 보기");
                HTMLElement scopeBtn = add(actions, "md-outlined-button", toggleText);
                scopeBtn.id = "hub-lineage-scope-toggle";
                scopeBtn.className = "hub-lineage-scope-btn";
                scopeBtn.addEventListener("click", evt -> {
                    evt.preventDefault();
                    evt.stopPropagation();
                    showFullLineage = !showFullLineage;
                    lineageExpandedOnce = true;
                    if (refreshLineageRef != null) refreshLineageRef.run();
                });
            }
        }

        HTMLElement graphBody = add(fold, "div", "");
        graphBody.className = "hub-lineage-fold-body";
        final boolean[] rendered = new boolean[]{false};
        final List<FlowGraph.Node> finalNodes = displayNodes;
        final List<FlowGraph.Edge> finalEdges = displayEdges;
        final String graphTitle = focusedMode
                ? Labels.t("hub.wikiLineageFocusTitle", "현재 문서 파생 및 반출 계보")
                : Labels.t("hub.s013", "산출물 파생 및 반출 계보 그래프");
        Runnable mountGraph = () -> {
            if (rendered[0]) return;
            rendered[0] = true;
            FlowGraph.render(
                    graphBody,
                    "ARTIFACT LINEAGE GRAPH",
                    graphTitle,
                    Labels.t("hub.s014", "정본 파생(실선) / 비식별 공개 반출(점선)"),
                    "lineage-graph",
                    null,
                    finalNodes,
                    finalEdges
            );
        };
        if (openByDefault) {
            mountGraph.run();
        } else {
            fold.addEventListener("toggle", evt -> {
                if (fold.hasAttribute("open")) {
                    mountGraph.run();
                }
            });
        }
    }

    private static boolean isReleaseOnlyEdge(FlowGraph.Edge e) {
        return e != null
                && e.fromId.startsWith("releases/")
                && e.toId.startsWith("releases/")
                && !"dashed".equals(e.style);
    }

    private static String resolveRef(String raw, Map<String, Boolean> knownIds, Map<String, String> latestByBase) {
        if (knownIds.containsKey(raw)) return raw;
        if (latestByBase.containsKey(raw)) return latestByBase.get(raw);
        return raw;
    }
}
