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
    private boolean mobileTreeOpen = false;
    private String selectedKey = "";
    private String searchQuery = "";
    private final Set<String> activeFilters = new HashSet<>();
    private String lastSource = "";
    private String lastDetail = "";
    private Runnable refreshWikiRef = null;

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
    }

    public void onModuleLoad() { Host.register("hub", this::render); }

    private static int parseVer(String v) {
        try { return Integer.parseInt(v == null ? "0" : v.trim()); } catch (Exception e) { return 0; }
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
        final int hiddenOld = supersededCount;

        JSONArray lineageSig = new JSONArray();
        for (JSONObject row : rows) {
            lineageSig.set(lineageSig.size(), fields(row, "artifact_uri", "version", "origin_zone", "tainted", "stale", "derived_from"));
        }
        JSONArray casesSig = new JSONArray();
        for (JSONValue cv : values(payload, "cases")) {
            if (cv.isObject() != null) casesSig.set(casesSig.size(), fields(cv.isObject(), "case_id", "goal"));
        }
        panel("wiki", () -> renderWikiWorkspace(allRows, rows, payload, maxVerByKey, versionsByBaseZone, hiddenOld),
                fields(payload, "artifacts", "deployment_tier"), casesSig, showAllVersions);
        panel("lineage", () -> renderLineageGraph(rows, maxVerByKey), lineageSig, showAllVersions);
    }

    private void renderWikiWorkspace(
            List<JSONObject> allRows,
            List<JSONObject> rows,
            JSONObject payload,
            Map<String, Integer> maxVerByKey,
            Map<String, List<JSONObject>> versionsByBaseZone,
            int supersededCount) {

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
        for (JSONObject row : allRows) {
            String k = rowKey(row);
            String uri = str(row, "artifact_uri");
            String ver = str(row, "version");
            byKey.put(k, row);
            keyByRef.put(uri + "@v" + ver, k);
            String baseZone = uri + "|" + str(row, "origin_zone");
            Integer maxV = maxVerByKey.get(baseZone);
            if (maxV == null || parseVer(ver) == maxV || !keyByRef.containsKey(uri)) {
                keyByRef.put(uri, k);
            }
        }

        if (selectedKey.isEmpty() || !byKey.containsKey(selectedKey)) {
            selectedKey = pickDefaultSelection(rows);
        }

        HTMLElement shell = add(root(), "section", "");
        shell.className = "hub-wiki";
        shell.setAttribute("id", "hub-wiki-root");

        // --- Left Sidebar (Confluence-style Page Tree) ---
        HTMLElement sidebar = add(shell, "aside", "");
        sidebar.className = "hub-wiki-sidebar" + (mobileTreeOpen ? " is-mobile-open" : "");

        HTMLElement sideHead = add(sidebar, "div", "");
        sideHead.className = "hub-wiki-side-head";
        HTMLElement spaceTitle = add(sideHead, "div", "");
        spaceTitle.className = "hub-wiki-space-title";
        Icons.inline(spaceTitle, Icons.FILE_LINES);
        add(spaceTitle, "span", Labels.t("hub.wikiSpace", "산출물 위키"));
        HTMLElement sideHeadRight = add(sideHead, "div", "");
        sideHeadRight.className = "hub-wiki-side-head-right";
        HTMLElement countPill = add(sideHeadRight, "span", rows.size() + Labels.t("hub.s017", "건"));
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
            Element lg = DomGlobal.document.querySelector("svg.lineage-graph");
            if (lg != null) lg.scrollIntoView();
        });

        // --- Right Document Canvas (Confluence-style Reader) ---
        HTMLElement canvas = add(shell, "article", "");
        canvas.className = "hub-wiki-main";

        final Runnable[] refreshWiki = new Runnable[1];
        refreshWiki[0] = () -> {
            List<JSONObject> visibleRows = filterRows(rows, searchQuery, activeFilters);
            countPill.textContent = visibleRows.size() + Labels.t("hub.s017", "건");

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
            if (!selVisible && !visibleRows.isEmpty()) {
                selectedKey = pickDefaultSelection(visibleRows);
            }

            // Rebuild Page Tree
            treeHost.innerHTML = "";
            if (visibleRows.isEmpty()) {
                HTMLElement noMatch = add(treeHost, "p", Labels.t("hub.s036", "필터 조건에 해당하는 산출물 없음"));
                noMatch.className = "hub-wiki-tree-empty";
            } else {
                TreeNode rootNode = buildTree(visibleRows);
                renderTreeChildren(treeHost, rootNode, maxVerByKey, 0, key -> {
                    selectedKey = key;
                    if (DomGlobal.window.innerWidth <= 900 && mobileTreeOpen) {
                        mobileTreeOpen = false;
                        sidebar.classList.remove("is-mobile-open");
                        mobileToggle.textContent = Labels.t("hub.wikiShowTree", "목록 열기");
                        mobileToggle.setAttribute("aria-expanded", "false");
                    }
                    refreshWiki[0].run();
                    if (DomGlobal.window.innerWidth <= 900) {
                        canvas.scrollIntoView();
                    }
                });
            }

            // Rebuild Document Canvas
            canvas.innerHTML = "";
            JSONObject activeDoc = (!visibleRows.isEmpty() && byKey.containsKey(selectedKey))
                    ? byKey.get(selectedKey) : null;
            if (activeDoc == null) {
                HTMLElement emptyDoc = add(canvas, "div", "");
                emptyDoc.className = "hub-wiki-empty-doc";
                add(emptyDoc, "p", Labels.t("hub.s036", "필터 조건에 해당하는 산출물 없음"));
                return;
            }
            renderDocumentCanvas(canvas, activeDoc, maxVerByKey, versionsByBaseZone, keyByRef, allowDeclass, defFallbackCase, targetKey -> {
                selectedKey = targetKey;
                refreshWiki[0].run();
                Element wikiEl = DomGlobal.document.getElementById("hub-wiki-root");
                if (wikiEl != null) wikiEl.scrollIntoView();
            });
        };

        searchInput.addEventListener("input", evt -> {
            searchQuery = fieldValue(searchInput);
            refreshWiki[0].run();
        });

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
                refreshWiki[0].run();
            });
        }

        refreshWikiRef = refreshWiki[0];
        refreshWiki[0].run();
    }

    private static String pickDefaultSelection(List<JSONObject> rows) {
        if (rows.isEmpty()) return "";
        for (JSONObject r : rows) {
            if ("secure".equals(str(r, "origin_zone"))
                    && !"true".equals(str(r, "tainted"))
                    && !str(r, "artifact_uri").endsWith(".public")) {
                return rowKey(r);
            }
        }
        return rowKey(rows.get(0));
    }

    private static List<JSONObject> filterRows(List<JSONObject> rows, String query, Set<String> filters) {
        String q = query == null ? "" : query.trim().toLowerCase();
        List<JSONObject> out = new ArrayList<>();
        for (JSONObject r : rows) {
            if (!filters.isEmpty() && !filters.contains(rowBucket(r))) continue;
            if (!q.isEmpty()) {
                String hay = (str(r, "title") + " " + str(r, "artifact_uri") + " " + str(r, "source_case_id") + " " + str(r, "producer_seat")).toLowerCase();
                if (!hay.contains(q)) continue;
            }
            out.add(r);
        }
        return out;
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
            boolean allowDeclass,
            String fallbackCaseId,
            java.util.function.Consumer<String> onSelectKey) {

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
        add(crumb, "span", Labels.t("hub.wikiSpace", "산출물 위키")).className = "hub-wiki-crumb-root";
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

        // 4. Lineage Chips (clickable navigation between Wiki pages)
        List<JSONValue> lineage = values(row, "derived_from");
        String declassSrc = str(row, "declassified_from_uri");
        if (!lineage.isEmpty() || !declassSrc.isEmpty()) {
            HTMLElement linBar = add(canvas, "div", "");
            linBar.className = "hub-wiki-lineage-bar";
            add(linBar, "span", Labels.t("hub.wikiLineageLabel", "참조 계보")).className = "hub-wiki-lineage-label";
            HTMLElement chips = add(linBar, "md-chip-set", "");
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

    private void renderLineageGraph(List<JSONObject> rows, Map<String, Integer> maxVerByKey) {
        Map<String, String> latestByBase = new LinkedHashMap<>();
        List<FlowGraph.Node> nodes = new ArrayList<>();
        List<FlowGraph.Edge> edges = new ArrayList<>();
        Map<String, Boolean> knownIds = new LinkedHashMap<>();

        for (JSONObject row : rows) {
            String uri = str(row, "artifact_uri");
            String ver = str(row, "version");
            String key = uri + "@v" + ver;
            String selKey = rowKey(row);
            latestByBase.put(uri, key);
            knownIds.put(key, true);

            String zone = str(row, "origin_zone");
            Integer maxV = maxVerByKey.get(uri + "|" + zone);
            boolean isLatest = maxV == null || parseVer(ver) == maxV;
            String badge = rowBadge(row, isLatest);
            String tone = rowTone(row, isLatest);
            String caseId = str(row, "source_case_id");
            String meta = str(row, "producer_seat") + (caseId.isEmpty() ? "" : " / " + caseId);
            Runnable onClick = () -> {
                selectedKey = selKey;
                if (refreshWikiRef != null) refreshWikiRef.run();
                Element wikiEl = DomGlobal.document.getElementById("hub-wiki-root");
                if (wikiEl != null) wikiEl.scrollIntoView();
            };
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

        Map<String, Boolean> connectedIds = new LinkedHashMap<>();
        for (FlowGraph.Edge e : edges) {
            connectedIds.put(e.fromId, true);
            connectedIds.put(e.toId, true);
        }

        if (edges.isEmpty()) {
            HTMLElement fold = add(root(), "details", "");
            fold.id = "lineage-graph";
            fold.className = "flow-panel hub-lineage-empty";
            HTMLElement sum = add(fold, "summary", Labels.t("hub.s013", "산출물 저장소 파생 및 반출 계보 그래프"));
            sum.className = "form-summary";
            add(fold, "p", Labels.t("hub.wikiNoLineage", "파생(derived_from) 또는 반출 계보가 연결된 산출물이 없습니다.")).className = "panel-sub";
            return;
        }

        List<FlowGraph.Node> connectedNodes = new ArrayList<>();
        for (FlowGraph.Node n : nodes) {
            if (connectedIds.containsKey(n.id)) {
                connectedNodes.add(n);
            }
        }

        FlowGraph.render(
                root(),
                "ARTIFACT LINEAGE GRAPH",
                Labels.t("hub.s013", "산출물 파생 및 반출 계보 그래프"),
                Labels.t("hub.s014", "정본 파생(실선) / 비식별 공개 반출(점선)"),
                "lineage-graph",
                null,
                connectedNodes,
                edges
        );
    }

    private static String resolveRef(String raw, Map<String, Boolean> knownIds, Map<String, String> latestByBase) {
        if (knownIds.containsKey(raw)) return raw;
        if (latestByBase.containsKey(raw)) return latestByBase.get(raw);
        return raw;
    }
}
