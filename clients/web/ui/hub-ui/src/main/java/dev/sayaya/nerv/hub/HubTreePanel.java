package dev.sayaya.nerv.hub;

import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONString;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.FlowGraph;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.RxBindings;
import dev.sayaya.nerv.components.SubscriptionBag;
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

final class HubTreePanel {
    private final Hub host;

    HubTreePanel(Hub host) {
        this.host = host;
    }

    static final class TreeNode {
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
                double ms = Hub.publishedAtMs(doc);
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

    void ensureSpaceHomeShell(HTMLElement canvas, java.util.function.Consumer<String> onSearchChange) {
        if (canvas == null || "hub-wiki-home".equals(canvas.id) || canvas.querySelector("#hub-wiki-home") != null) return;
        canvas.innerHTML = "";
        HTMLElement homeRoot = add(canvas, "section", "");
        homeRoot.id = "hub-wiki-home";
        homeRoot.className = "hub-wiki-home";

        HTMLElement head = add(homeRoot, "header", "");
        head.className = "hub-home-head";
        HTMLElement headText = add(head, "div", "");
        add(headText, "h2", Labels.t("hub.wikiSpace", "산출물 위키")).className = "hub-home-title";
        add(headText, "p", Labels.t("hub.wikiHomeSubtitle", "폴더별 계층 구조와 최신 정본 문서를 한눈에 탐색하고 본문 내용까지 통합 검색합니다.")).className = "panel-sub";

        HTMLElement searchBar = add(homeRoot, "div", "");
        searchBar.className = "hub-home-search-bar";
        HTMLElement homeSearch = add(searchBar, "md-outlined-text-field", "");
        homeSearch.id = "hub-home-search";
        homeSearch.setAttribute("type", "search");
        homeSearch.className = "hub-home-search";
        String ph = Labels.t("hub.wikiHomeSearchPlaceholder", "제목, 경로, 케이스 ID, 마크다운 본문 검색...");
        homeSearch.setAttribute("label", ph);
        homeSearch.setAttribute("placeholder", ph);
        homeSearch.setAttribute("aria-label", ph);
        Icons.slot(homeSearch, "leading-icon", Icons.MAGNIFYING_GLASS);
        if (!host.searchQuery.isEmpty()) setFieldValue(homeSearch, host.searchQuery);
        SubscriptionBag.forCurrentPage().add(RxBindings.debouncedInput(homeSearch, 140).subscribe(onSearchChange::accept));

        HTMLElement resultsHost = add(homeRoot, "div", "");
        resultsHost.id = "hub-home-results";
        resultsHost.className = "hub-home-results";
    }

    void renderSpaceHome(
            HTMLElement homeRoot,
            List<JSONObject> allVisibleLatest,
            List<JSONObject> visibleRows,
            Map<String, Integer> maxVerByKey,
            java.util.function.Consumer<String> onSelectKey) {
        host.gateway.setContextFocus("", "", "");
        // panelAt returns the mounted home section itself. Only refresh its contents.
        if (homeRoot == null) return;
        HTMLElement homeSearch = (HTMLElement) homeRoot.querySelector("#hub-home-search");
        HTMLElement resultsHost = (HTMLElement) homeRoot.querySelector("#hub-home-results");
        if (homeSearch != null && !RxBindings.isFocused(homeSearch) && !host.searchQuery.equals(fieldValue(homeSearch))) {
            setFieldValue(homeSearch, host.searchQuery);
        }

        if (resultsHost == null) return;
        String trimmedQuery = host.searchQuery == null ? "" : host.searchQuery.trim();
        if (visibleRows.isEmpty() || !trimmedQuery.isEmpty()) {
            JSONArray homeSig = new JSONArray();
            for (JSONObject doc : visibleRows) {
                JSONObject entry = fields(doc, "artifact_uri", "version", "origin_zone", "title", "tainted", "stale",
                        "source_case_id", "source_routine_id", "source_routine_run_id", "producer_seat", "derived_from");
                if (!trimmedQuery.isEmpty()) {
                    entry.put("_snippet", new JSONString(Hub.extractSearchSnippet(Hub.searchableBody(doc), host.searchQuery)));
                }
                homeSig.set(homeSig.size(), entry);
            }
            panelAt(resultsHost, "hub-home-results", panelRoot -> {
                if (visibleRows.isEmpty()) {
                    HTMLElement emptyWrap = add(panelRoot, "div", "");
                    emptyWrap.className = "hub-wiki-empty-doc";
                    emptyWrap.setAttribute("role", "status");
                    emptyWrap.setAttribute("aria-live", "polite");
                    add(emptyWrap, "p", Labels.t("hub.s036", "필터 조건에 해당하는 산출물 없음"));
                    return;
                }
                HTMLElement resultHeading = add(panelRoot, "h3", Labels.t("hub.wikiSearchResults", "검색 결과") + " (" + visibleRows.size() + " / " + allVisibleLatest.size() + ")");
                resultHeading.className = "hub-home-section-title";
                resultHeading.setAttribute("role", "status");
                resultHeading.setAttribute("aria-live", "polite");
                HTMLElement list = add(panelRoot, "div", "");
                list.className = "hub-search-results";
                for (JSONObject doc : visibleRows) {
                    String key = Hub.rowKey(doc);
                    String uri = str(doc, "artifact_uri");
                    String ver = str(doc, "version");
                    String originZone = str(doc, "origin_zone");
                    Integer maxV = maxVerByKey.get(uri + "|" + originZone);
                    boolean isLatest = maxV == null || Hub.parseVer(ver) == maxV;
                    String title = str(doc, "title").trim();
                    if (title.isEmpty()) title = uri;

                    HTMLElement item = add(list, "button", "");
                    item.setAttribute("type", "button");
                    item.className = "hub-search-result-card";
                    item.setAttribute("data-artifact-ref", uri + "@v" + ver);

                    HTMLElement top = add(item, "div", "");
                    top.className = "hub-search-result-head";
                    add(top, "span", title).className = "hub-search-result-title";
                    add(top, "span", Hub.rowBadge(doc, isLatest)).className = "badge " + Hub.rowTone(doc, isLatest);

                    HTMLElement meta = add(item, "div", "");
                    meta.className = "hub-search-result-meta";
                    add(meta, "code", uri + " @v" + ver);
                    String cid = str(doc, "source_case_id").trim();
                    if (!cid.isEmpty()) add(meta, "span", cid).className = "badge neutral";
                    String rrunId = str(doc, "source_routine_run_id").trim();
                    String rId = str(doc, "source_routine_id").trim();
                    if (!rrunId.isEmpty()) add(meta, "span", rrunId).className = "badge neutral";
                    else if (!rId.isEmpty()) add(meta, "span", rId).className = "badge neutral";
                    String seat = str(doc, "producer_seat").trim();
                    if (!seat.isEmpty()) add(meta, "span", seat).className = "hub-search-result-seat";

                    String snippet = Hub.extractSearchSnippet(Hub.searchableBody(doc), host.searchQuery);
                    if (!snippet.isEmpty()) {
                        add(item, "p", snippet).className = "hub-search-snippet";
                    }
                    item.addEventListener("click", evt -> onSelectKey.accept(key));
                }
            }, homeSig, trimmedQuery, allVisibleLatest.size());
            return;
        }

        // Default Space Home: Folder-grouped hierarchy cards patched per folder key
        TreeNode rootNode = buildTree(visibleRows);
        HTMLElement grid = panelAt(resultsHost, "hub-home-results", panelRoot -> {
            HTMLElement g = add(panelRoot, "div", "");
            g.className = "hub-home-grid";
        }, "folder-grid");
        if (grid == null) return;

        Set<String> keepFolderKeys = new HashSet<>();
        for (TreeNode folder : rootNode.children.values()) {
            String fKey = "hub-folder/" + folder.path;
            keepFolderKeys.add(fKey);
            JSONArray folderSig = buildFolderSignature(folder);
            panelAt(grid, fKey, panelRoot -> renderHomeFolderCard(panelRoot, formatFolderName(folder.name), folder.path, folder, maxVerByKey, onSelectKey), folderSig);
        }
        if (!rootNode.docs.isEmpty()) {
            TreeNode rootOnly = new TreeNode("", "");
            rootOnly.docs.addAll(rootNode.docs);
            String fKey = "hub-folder/__root__";
            keepFolderKeys.add(fKey);
            JSONArray folderSig = buildFolderSignature(rootOnly);
            panelAt(grid, fKey, panelRoot -> renderHomeFolderCard(panelRoot, Labels.t("hub.wikiRootFolder", "일반 문서"), "", rootOnly, maxVerByKey, onSelectKey), folderSig);
        }
        for (int i = grid.childNodes.length - 1; i >= 0; i--) {
            elemental2.dom.Node n = grid.childNodes.getAt(i);
            if (!(n instanceof Element)) continue;
            Element child = (Element) n;
            String pk = child.getAttribute("data-panel-key");
            if (pk != null && !keepFolderKeys.contains(pk)) {
                grid.removeChild(child);
            }
        }
    }

    private JSONArray buildFolderSignature(TreeNode node) {
        JSONArray sig = new JSONArray();
        appendFolderSignature(node, sig);
        return sig;
    }

    private void appendFolderSignature(TreeNode node, JSONArray sig) {
        for (JSONObject doc : node.docs) {
            sig.set(sig.size(), fields(doc, "artifact_uri", "version", "origin_zone", "title", "tainted", "stale",
                    "source_case_id", "source_routine_id", "source_routine_run_id", "producer_seat", "derived_from"));
        }
        for (TreeNode child : node.children.values()) {
            appendFolderSignature(child, sig);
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
            String key = Hub.rowKey(doc);
            String uri = str(doc, "artifact_uri");
            String ver = str(doc, "version");
            String originZone = str(doc, "origin_zone");
            Integer maxV = maxVerByKey.get(uri + "|" + originZone);
            boolean isLatest = maxV == null || Hub.parseVer(ver) == maxV;
            String tone = Hub.rowTone(doc, isLatest);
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
                HTMLElement derivedChip = add(right, "span", "");
                derivedChip.className = "hub-home-derived-chip has-fa-icon";
                Icons.inline(derivedChip, Icons.CODE_BRANCH, "xs");
                add(derivedChip, "span", Labels.t("hub.wikiDerivedCount", "파생") + " " + derivedCnt);
            }
            add(right, "span", "v" + ver).className = "hub-wiki-item-ver";

            rowBtn.addEventListener("click", evt -> onSelectKey.accept(key));
        }
        for (TreeNode child : node.children.values()) {
            String nextPrefix = relPrefix.isEmpty() ? child.name : (relPrefix + "/" + child.name);
            appendHomeFolderDocs(docList, child, nextPrefix, maxVerByKey, onSelectKey);
        }
    }

    static TreeNode buildTree(List<JSONObject> rows) {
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

    void renderTreeChildren(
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

    static String formatFolderName(String raw) {
        if ("docs".equals(raw)) return Labels.t("hub.folder.docs", "개발 문서");
        if ("releases".equals(raw)) return Labels.t("hub.folder.releases", "릴리즈");
        if ("specs".equals(raw)) return Labels.t("hub.folder.specs", "설계·명세");
        if ("services".equals(raw)) return Labels.t("hub.folder.services", "서비스");
        if ("cases".equals(raw)) return Labels.t("hub.folder.cases", "케이스");
        return raw;
    }

    void renderTreePageItem(
            HTMLElement container,
            JSONObject doc,
            Map<String, Integer> maxVerByKey,
            int depth,
            java.util.function.Consumer<String> onSelect) {

        String key = Hub.rowKey(doc);
        String uri = str(doc, "artifact_uri");
        String ver = str(doc, "version");
        String originZone = str(doc, "origin_zone");
        Integer maxV = maxVerByKey.get(uri + "|" + originZone);
        boolean isLatest = maxV == null || Hub.parseVer(ver) == maxV;
        String tone = Hub.rowTone(doc, isLatest);
        String title = str(doc, "title").trim();
        if (title.isEmpty()) {
            int slash = uri.lastIndexOf('/');
            title = slash >= 0 ? uri.substring(slash + 1) : uri;
        }

        HTMLElement btn = add(container, "button", "");
        btn.setAttribute("type", "button");
        btn.className = "hub-wiki-tree-item" + (key.equals(host.selectedKey) ? " is-selected" : "");
        btn.setAttribute("data-artifact-ref", uri + "@v" + ver);
        btn.setAttribute("data-hub-bucket", Hub.rowBucket(doc));
        btn.setAttribute("title", uri + " @v" + ver);

        HTMLElement dot = add(btn, "span", "");
        dot.className = "hub-wiki-dot tone-" + tone;
        HTMLElement label = add(btn, "span", title);
        label.className = "hub-wiki-item-title";
        HTMLElement verTag = add(btn, "span", "v" + ver);
        verTag.className = "hub-wiki-item-ver";

        btn.addEventListener("click", evt -> onSelect.accept(key));
    }

}
