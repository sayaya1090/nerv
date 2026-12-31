package dev.sayaya.nerv.hub;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.RxBindings;
import dev.sayaya.nerv.components.SubscriptionBag;
import dev.sayaya.rx.subject.BehaviorSubject;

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
    final HubGateway gateway;
    boolean showAllVersions = false;
    boolean showFullLineage = false;
    boolean showReleaseLineage = false;
    boolean lineageExpandedOnce = false;
    boolean mobileTreeOpen = false;
    String selectedKey = "";
    String searchQuery = "";
    final Set<String> activeFilters = new HashSet<>();
    String lastSource = "";
    String lastDetail = "";
    Runnable refreshWikiRef = null;
    Runnable refreshLineageRef = null;
    final HubTreePanel treePanel = new HubTreePanel(this);
    final HubViewerPanel viewerPanel = new HubViewerPanel(this);
    final HubLineagePanel lineagePanel = new HubLineagePanel(this);

    public Hub() {
        this(new HostHubGateway());
    }

    public Hub(HubGateway gateway) {
        this.gateway = gateway != null ? gateway : new HostHubGateway();
    }

    public void onModuleLoad() { gateway.registerScreen(this::render); }

    static HubArtifactDto mapArtifact(JSONObject row) {
        return HubArtifactMapper.fromRaw(
                str(row, "artifact_uri"),
                str(row, "version"),
                str(row, "origin_zone"),
                str(row, "tainted"),
                str(row, "stale")
        );
    }

    static int parseVer(String v) {
        return HubArtifactMapper.parseVersion(v);
    }

    static double publishedAtMs(JSONObject row) {
        if (row == null) return 0;
        String ts = str(row, "published_at").trim();
        if (ts.isEmpty()) return 0;
        double ms = JsDate.parse(ts);
        return Double.isNaN(ms) ? 0 : ms;
    }

    static int compareDocsByRecent(JSONObject a, JSONObject b) {
        int tsCmp = Double.compare(publishedAtMs(b), publishedAtMs(a));
        if (tsCmp != 0) return tsCmp;
        int verCmp = Integer.compare(parseVer(str(b, "version")), parseVer(str(a, "version")));
        if (verCmp != 0) return verCmp;
        return str(b, "artifact_uri").compareTo(str(a, "artifact_uri"));
    }

    static String rowKey(JSONObject row) {
        return mapArtifact(row).key();
    }

    static String rowBucket(JSONObject row) {
        return mapArtifact(row).bucket();
    }

    static String rowTone(JSONObject row, boolean isLatest) {
        return mapArtifact(row).tone(isLatest);
    }

    static String rowBadge(JSONObject row, boolean isLatest) {
        if ("true".equals(str(row, "tainted"))) return Labels.t("hub.s003", "정제 필요");
        if ("true".equals(str(row, "stale"))) return Labels.t("hub.s004", "재검토");
        if (!isLatest) return Labels.t("hub.olderVersion", "이전 버전");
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
            panel("empty", () -> empty(detail.isEmpty() ? Labels.t("hub.s001", "게시된 산출물이 없습니다.") : Labels.t("hub.s002", "이 구역에서 해당 항목을 찾을 수 없습니다."), Icons.FILE_LINES));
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
        if (payload.containsKey("knowledge")) {
            String focus = detail.isEmpty() ? routeFocus : detail + (routeVer.isEmpty() ? "" : "@v" + routeVer);
            panel("knowledge", () -> gateway.mountHubKnowledge(root(), focus), payload.get("knowledge"), focus, gateway.currentZone());
        }
        renderWikiWorkspace(allRows, rows, payload, maxVerByKey, versionsByBaseZone, hiddenOld, detail, routeVer, routeFocus);
        panel("lineage", () -> lineagePanel.renderLineageHost(rows, maxVerByKey), lineageSig, showAllVersions, detail, routeVer);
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
        boolean allowDeclass = gateway.canManage()
                && "secure".equals(gateway.currentZone())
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
                String parentRef = HubLineagePanel.resolveRef(item.isString().stringValue(), knownRefs, latestRefByBase);
                HubViewerPanel.addUniqueRef(derivedByMap, parentRef, childRef);
            }
            String declassSrc = str(row, "declassified_from_uri");
            if (!declassSrc.isEmpty()) {
                String parentRef = HubLineagePanel.resolveRef(declassSrc, knownRefs, latestRefByBase);
                HubViewerPanel.addUniqueRef(derivedByMap, parentRef, childRef);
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
            add(spaceTitle, "span", Labels.t("hub.wikiTreeTitle", "문서 목록"));
            HTMLElement sideHeadRight = add(sideHead, "div", "");
            sideHeadRight.className = "hub-wiki-side-head-right";
            HTMLElement countPill = add(sideHeadRight, "span", "");
            countPill.className = "hub-wiki-count";
            countPill.setAttribute("aria-hidden", "true");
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
                        : Labels.t("hub.showOlderVersionsCount", "이전 버전 {0}건 포함 보기", supersededCount));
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
            SubscriptionBag hubBag = SubscriptionBag.forCurrentPage();
            BehaviorSubject<Integer> filterTick$ = BehaviorSubject.behavior(0);
            hubBag.add(filterTick$.skip(1).subscribe(ignore -> {
                if (refreshWikiRef != null) refreshWikiRef.run();
            }));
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
                    Integer cur = filterTick$.getValue();
                    filterTick$.next((cur == null ? 0 : cur) + 1);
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
                    gateway.syncURL("/hub", false);
                    Integer cur = filterTick$.getValue();
                    filterTick$.next((cur == null ? 0 : cur) + 1);
                }
            });
            hubBag.add(RxBindings.searchInput(searchInput, 140).subscribe(q -> {
                searchQuery = q;
                if (!searchQuery.trim().isEmpty() && !selectedKey.isEmpty()) {
                    selectedKey = "";
                    gateway.syncURL("/hub", true);
                }
                if (refreshWikiRef != null) refreshWikiRef.run();
            }));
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
                treeSig.set(treeSig.size(), fields(vr, "artifact_uri", "version", "origin_zone", "tainted", "stale", "source_case_id", "source_routine_id", "source_routine_run_id", "published_at"));
            }

            if (treeHost != null) {
                boolean showingHome = selectedKey.isEmpty();
                panelAt(treeHost, "hub-tree", () -> {
                    if (visibleRows.isEmpty()) {
                        if (!showingHome) {
                            HTMLElement noMatch = add(root(), "p", Labels.t("hub.s036", "필터 조건에 해당하는 산출물 없음"));
                            noMatch.className = "hub-wiki-tree-empty";
                        }
                    } else {
                        HubTreePanel.TreeNode rootNode = HubTreePanel.buildTree(visibleRows);
                        treePanel.renderTreeChildren(root(), rootNode, maxVerByKey, 0, key -> {
                            selectedKey = key;
                            showFullLineage = false;
                            gateway.syncURL(hubDocUrlForKey(key, byKey, maxVerByKey), false);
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
                    HTMLElement homePanel = panelAt(canvas, "hub-doc", () -> treePanel.ensureSpaceHomeShell(root(), q -> {
                        searchQuery = q;
                        if (searchInput != null && !RxBindings.isFocused(searchInput) && !q.equals(fieldValue(searchInput))) {
                            setFieldValue(searchInput, q);
                        }
                        if (refreshWikiRef != null) refreshWikiRef.run();
                    }), "home");
                    treePanel.renderSpaceHome(homePanel, rows, visibleRows, maxVerByKey, key -> {
                        selectedKey = key;
                        showFullLineage = false;
                        gateway.syncURL(hubDocUrlForKey(key, byKey, maxVerByKey), false);
                        refreshWiki[0].run();
                        Element wikiEl = DomGlobal.document.getElementById("hub-wiki-root");
                        if (wikiEl != null) wikiEl.scrollIntoView();
                    });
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
                    panelAt(canvas, "hub-doc", () -> viewerPanel.renderDocumentCanvas(root(), activeDoc, maxVerByKey, versionsByBaseZone, keyByRef, derivedByMap, allowDeclass, defFallbackCase, targetKey -> {
                        selectedKey = targetKey;
                        showFullLineage = false;
                        gateway.syncURL(hubDocUrlForKey(targetKey, byKey, maxVerByKey), false);
                        refreshWiki[0].run();
                        Element wikiEl = DomGlobal.document.getElementById("hub-wiki-root");
                        if (wikiEl != null) wikiEl.scrollIntoView();
                    }, () -> {
                        selectedKey = "";
                        showFullLineage = false;
                        gateway.syncURL("/hub", false);
                        refreshWiki[0].run();
                    }), "doc", selectedKey, stripVolatileTimestamps(activeDoc), verSig, activeDerivedBy, allowDeclass, defFallbackCase);
                }
            }
            if (refreshLineageRef != null) refreshLineageRef.run();
        };

        refreshWikiRef = refreshWiki[0];
        refreshWiki[0].run();
    }

    static String readQueryParam(String name) {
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

    static String readFocusQueryParam() {
        return readQueryParam("focus");
    }

    static String hubDocUrl(String uri, String ver, boolean isLatest) {
        if (uri == null || uri.isEmpty()) return "/hub";
        String base = "/hub/" + URL.encodePathSegment(uri);
        if (!isLatest && ver != null && !ver.isEmpty()) {
            return base + "?v=" + URL.encodeQueryString(ver);
        }
        return base;
    }

    static String hubDocUrlForKey(String key, Map<String, JSONObject> byKey, Map<String, Integer> maxVerByKey) {
        if (key == null || key.isEmpty()) return "/hub";
        JSONObject row = byKey.get(key);
        if (row == null) return "/hub";
        String uri = str(row, "artifact_uri");
        String ver = str(row, "version");
        Integer maxV = maxVerByKey.get(uri + "|" + str(row, "origin_zone"));
        boolean isLatest = maxV == null || parseVer(ver) == maxV;
        return hubDocUrl(uri, ver, isLatest);
    }

    static List<JSONObject> filterRows(List<JSONObject> rows, String query, Set<String> filters) {
        String q = query == null ? "" : query.trim().toLowerCase();
        String[] tokens = q.isEmpty() ? new String[0] : q.split("\\s+");
        List<JSONObject> out = new ArrayList<>();
        for (JSONObject r : rows) {
            if (!filters.isEmpty() && !filters.contains(rowBucket(r))) continue;
            if (tokens.length > 0) {
                String hay = (str(r, "title") + " "
                        + str(r, "artifact_uri") + " "
                        + str(r, "source_case_id") + " "
                        + str(r, "source_routine_id") + " "
                        + str(r, "source_routine_run_id") + " "
                        + str(r, "producer_seat") + " "
                        + searchableBody(r)).toLowerCase();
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

    // The structured explorer searches reviewed fields only, never freeform OKF text.
    static String searchableBody(JSONObject r) {
        return str(r, "artifact_uri").startsWith("okf/") ? "" : str(r, "content");
    }

    static String extractSearchSnippet(String content, String query) {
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

}
