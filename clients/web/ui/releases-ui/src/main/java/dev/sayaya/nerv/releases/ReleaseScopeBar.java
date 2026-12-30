package dev.sayaya.nerv.releases;

import com.google.gwt.json.client.JSONObject;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.RxBindings;
import dev.sayaya.nerv.components.SubscriptionBag;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLElement;

import java.util.ArrayList;
import java.util.List;
import java.util.Set;

import static dev.sayaya.nerv.components.View.*;

/**
 * Global /releases version scope filter bar (#release-scope-bar) with
 * active release quick-switch chips, "All Active" toggle, quick archived
 * release search/select, and an archived-release inspection banner.
 */
final class ReleaseScopeBar {
    private ReleaseScopeBar() {}

    static void render(
            Releases host,
            List<JSONObject> releases,
            Set<String> archivedIds,
            boolean canUnarchive
    ) {
        if (releases == null || releases.isEmpty()) return;

        List<JSONObject> activeRows = new ArrayList<>();
        List<JSONObject> archivedRows = new ArrayList<>();
        JSONObject selectedRow = null;
        String scopedRelId = host.activeScopedReleaseId();

        for (JSONObject row : releases) {
            JSONObject r = obj(row, "release");
            if (r == null) continue;
            String rid = str(r, "release_id").trim();
            if (rid.isEmpty()) continue;
            if (!scopedRelId.isEmpty() && scopedRelId.equals(rid)) {
                selectedRow = row;
            }
            if (archivedIds.contains(rid)) {
                archivedRows.add(row);
            } else {
                activeRows.add(row);
            }
        }

        // Sort archived rows newest first so quick-search defaults to most recent archives
        archivedRows.sort((a, b) -> {
            JSONObject ra = obj(a, "release");
            JSONObject rb = obj(b, "release");
            String archA = str(a, "archived_at").trim();
            if (archA.isEmpty() && ra != null) archA = str(ra, "archived_at").trim();
            String archB = str(b, "archived_at").trim();
            if (archB.isEmpty() && rb != null) archB = str(rb, "archived_at").trim();
            int cmp = Double.compare(parseIsoMillis(archB), parseIsoMillis(archA));
            if (cmp != 0) return cmp;
            String idA = ra == null ? "" : str(ra, "release_id").trim();
            String idB = rb == null ? "" : str(rb, "release_id").trim();
            return idB.compareToIgnoreCase(idA);
        });

        HTMLElement section = add(root(), "section", "");
        section.id = "release-scope-bar";
        section.className = "flow-panel release-scope-bar";
        section.setAttribute("aria-label", Labels.t("releases.scope.aria", "릴리즈 버전 필터"));

        HTMLElement mainRow = add(section, "div", "");
        mainRow.className = "release-scope-row";

        HTMLElement labelWrap = add(mainRow, "span", "");
        labelWrap.className = "release-scope-label";
        Icons.inline(labelWrap, Icons.CODE_BRANCH);
        add(labelWrap, "span", Labels.t("releases.scope.label", "릴리즈 필터"));

        HTMLElement chips = add(mainRow, "md-chip-set", "");
        chips.className = "release-scope-chips";
        chips.setAttribute("aria-label", Labels.t("releases.scope.aria", "릴리즈 버전 필터"));

        // "All Active" MD3 filter chip
        HTMLElement allBtn = add(chips, "md-filter-chip", "");
        allBtn.setAttribute("data-release-scope", "all");
        allBtn.className = "release-scope-chip";
        String allLabel = Labels.t("releases.scope.allActive", "전체 활성")
                + " (" + activeRows.size() + ")";
        allBtn.setAttribute("label", allLabel);
        allBtn.setAttribute("aria-label", allLabel);
        bindScope(allBtn, host, "", host.releaseScopeAll && !host.releaseFilterBlocked);

        // "Blocked" MD3 filter chip (CASE-NERV-1398: supports /releases?filter=blocked)
        List<JSONObject> blockedActiveRows = new ArrayList<>();
        for (JSONObject row : activeRows) {
            if (Releases.isReleaseBlocked(row)) blockedActiveRows.add(row);
        }
        if (!blockedActiveRows.isEmpty() || host.releaseFilterBlocked) {
            HTMLElement blkBtn = add(chips, "md-filter-chip", "");
            blkBtn.setAttribute("data-release-filter", "blocked");
            blkBtn.className = "release-scope-chip release-scope-chip-blocked";
            String blkLabel = Labels.t("releases.scope.blockedOnly", "차단됨")
                    + " (" + blockedActiveRows.size() + ")";
            blkBtn.setAttribute("label", blkLabel);
            blkBtn.setAttribute("aria-label", blkLabel);
            if (host.releaseFilterBlocked) {
                blkBtn.setAttribute("selected", "");
                blkBtn.setAttribute("aria-pressed", "true");
            } else {
                blkBtn.removeAttribute("selected");
                blkBtn.setAttribute("aria-pressed", "false");
            }
            blkBtn.addEventListener("click", evt -> {
                evt.preventDefault();
                host.setReleaseBlockedFilter(!host.releaseFilterBlocked, true);
            });
        }

        // Active release chips (filtered to blocked-only when releaseFilterBlocked is active)
        List<JSONObject> visibleActiveRows = host.releaseFilterBlocked ? blockedActiveRows : activeRows;
        for (JSONObject row : visibleActiveRows) {
            JSONObject r = obj(row, "release");
            String rid = str(r, "release_id").trim();
            String ver = str(r, "version").trim();
            String st = str(r, "state").trim();
            boolean isSel = !host.releaseScopeAll && rid.equals(scopedRelId);
            appendScopeChip(chips, rid, ver, st, isSel, host);
        }

        // Quick archive search & picker
        if (!archivedRows.isEmpty()) {
            HTMLElement archWrap = add(mainRow, "div", "");
            archWrap.className = "release-scope-archive-wrap";

            HTMLElement searchField = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
            searchField.id = "release-scope-archive-search";
            searchField.className = "release-scope-archive-search";
            String ph = Labels.t("releases.scope.archiveSearchPlaceholder", "아카이브 릴리즈 검색 ({0}건)…", archivedRows.size());
            searchField.setAttribute("placeholder", ph);
            searchField.setAttribute("aria-label", Labels.t("releases.scope.archiveSearchLabel", "아카이브 릴리즈 빠른 검색"));
            Icons.slot(searchField, "leading-icon", Icons.BOX_ARCHIVE);
            archWrap.appendChild(searchField);
            if (!host.scopeArchiveQuery.isEmpty()) {
                setFieldValue(searchField, host.scopeArchiveQuery);
            }

            HTMLElement results = add(archWrap, "div", "");
            results.id = "release-scope-archive-results";
            results.className = "release-scope-archive-results";
            results.setAttribute("role", "listbox");
            results.setAttribute("hidden", "");

            Runnable redrawResults = () -> {
                while (results.firstChild != null) results.removeChild(results.firstChild);
                String q = host.scopeArchiveQuery == null ? "" : host.scopeArchiveQuery.trim().toLowerCase();
                String[] tokens = q.isEmpty() ? new String[0] : q.split("\\s+");
                int matched = 0;
                for (JSONObject row : archivedRows) {
                    if (matched >= 12) break;
                    JSONObject r = obj(row, "release");
                    if (r == null) continue;
                    String rid = str(r, "release_id").trim();
                    String ver = str(r, "version").trim();
                    String title = str(r, "title").trim();
                    String st = str(r, "state").trim();
                    String sha = str(r, "candidate_sha").trim();
                    String proj = str(r, "project_id").trim();
                    String repo = str(r, "target_repo_id").trim();
                    List<String> incCases = Releases.strings(r, "included_cases");
                    String haystack = (rid + " " + ver + " " + title + " " + st + " "
                            + Releases.releaseStateLabel(st) + " " + sha + " " + proj + " "
                            + repo + " " + String.join(" ", incCases)).toLowerCase();
                    boolean ok = true;
                    for (String tok : tokens) {
                        if (!tok.isEmpty() && !haystack.contains(tok)) {
                            ok = false;
                            break;
                        }
                    }
                    if (!ok) continue;
                    matched++;

                    HTMLElement opt = add(results, "button", "");
                    opt.setAttribute("type", "button");
                    opt.setAttribute("role", "option");
                    opt.setAttribute("data-archive-quick-id", rid);
                    boolean isSel = !host.releaseScopeAll && rid.equals(scopedRelId);
                    opt.className = "release-scope-archive-opt" + (isSel ? " is-selected" : "");
                    HTMLElement top = add(opt, "div", "");
                    top.className = "release-scope-archive-opt-top";
                    add(top, "strong", ver.isEmpty() ? rid : ver);
                    add(top, "code", rid);
                    add(top, "span", Releases.releaseStateLabel(st)).className = "badge neutral";
                    if (!title.isEmpty()) {
                        add(opt, "span", title).className = "release-scope-archive-opt-title";
                    }
                    opt.addEventListener("click", evt -> {
                        results.setAttribute("hidden", "");
                        host.scopeArchiveQuery = "";
                        host.setReleaseScope(rid, false, true);
                    });
                }
                if (matched == 0) {
                    add(results, "p", Labels.t("releases.archiveNoMatch", "검색어와 일치하는 아카이브된 릴리즈가 없습니다."))
                            .className = "release-scope-archive-empty";
                }
            };

            searchField.addEventListener("focus", evt -> {
                redrawResults.run();
                results.removeAttribute("hidden");
            });
            searchField.addEventListener("keydown", evt -> {
                elemental2.dom.KeyboardEvent ke = (elemental2.dom.KeyboardEvent) evt;
                if ("Escape".equals(ke.key)) {
                    results.setAttribute("hidden", "");
                }
            });
            archWrap.addEventListener("focusout", evt -> {
                DomGlobal.setTimeout(args -> {
                    if (!archWrap.contains(DomGlobal.document.activeElement)) {
                        results.setAttribute("hidden", "");
                    }
                }, 140);
            });

            SubscriptionBag bag = SubscriptionBag.forCurrentPage();
            bag.add(RxBindings.searchInput(searchField, 120).subscribe(q -> {
                host.scopeArchiveQuery = q == null ? "" : q;
                redrawResults.run();
                results.removeAttribute("hidden");
            }));
        }

        // Archived release inspection banner
        if (!host.releaseScopeAll && !scopedRelId.isEmpty() && archivedIds.contains(scopedRelId) && selectedRow != null) {
            JSONObject r = obj(selectedRow, "release");
            String ver = r == null ? "" : str(r, "version").trim();
            String disp = ver.isEmpty() ? scopedRelId : (ver + " (" + scopedRelId + ")");

            HTMLElement banner = add(section, "div", "");
            banner.id = "release-scope-archived-banner";
            banner.className = "release-scope-archived-banner";
            banner.setAttribute("role", "status");

            HTMLElement msg = add(banner, "div", "");
            msg.className = "release-scope-archived-msg";
            Icons.inline(msg, Icons.BOX_ARCHIVE);
            add(msg, "strong", Labels.t("releases.scope.archivedViewing", "아카이브된 릴리즈 조회 중"));
            add(msg, "span", disp).className = "release-scope-archived-id";

            HTMLElement actions = add(banner, "div", "");
            actions.className = "release-scope-archived-actions";
            if (canUnarchive) {
                actionWithIcon(actions, Labels.t("releases.unarchive", "아카이브 해제"),
                        () -> host.setReleaseArchived(scopedRelId, false), false, Icons.ROTATE_LEFT, false);
            }
            final JSONObject latestActive = activeRows.isEmpty() ? null : activeRows.get(0);
            actionWithIcon(actions, Labels.t("releases.scope.backToLatestActive", "최신 활성 릴리즈로 돌아가기"), () -> {
                if (latestActive != null) {
                    String nextId = str(obj(latestActive, "release"), "release_id").trim();
                    host.setReleaseScope(nextId, false, true);
                } else {
                    host.setReleaseScope("", true, true);
                }
            }, true, Icons.ARROW_RIGHT, true);
        }
    }

    private static void appendScopeChip(
            HTMLElement chips,
            String rid,
            String ver,
            String state,
            boolean isSelected,
            Releases host
    ) {
        HTMLElement chip = add(chips, "md-filter-chip", "");
        chip.setAttribute("data-release-scope", rid);
        chip.className = "release-scope-chip";
        String dispLabel = ver.isEmpty() ? rid : ver;
        String stateLbl = Releases.releaseStateLabel(state);
        boolean isBackMerging = "back_merging".equals(state);
        String chipText = isBackMerging ? (dispLabel + " · " + stateLbl) : dispLabel;
        chip.setAttribute("label", chipText);
        chip.setAttribute("aria-label", stateLbl.isEmpty() ? dispLabel : (dispLabel + " · " + stateLbl));
        chip.title = stateLbl.isEmpty() ? dispLabel : (dispLabel + " (" + stateLbl + ")");
        if (isBackMerging) {
            chip.setAttribute("data-state", "back_merging");
        }
        String dotTone = "released".equals(state) ? "done"
                : ("rolled_back".equals(state) || "failed".equals(state) || "deploy_failed".equals(state) || "rollback_failed".equals(state) ? "error" : "active");
        HTMLElement dot = add(chip, "span", "");
        dot.setAttribute("slot", "icon");
        dot.className = "release-scope-dot";
        chip.setAttribute("data-tone", dotTone);
        dot.setAttribute("aria-hidden", "true");
        bindScope(chip, host, rid, isSelected);
    }

    private static void bindScope(HTMLElement chip, Releases host, String rid, boolean selected) {
        RxBindings.setSelected(chip, selected);
        chip.addEventListener("click", evt -> {
            // Material toggles before dispatching click. A scope cannot toggle itself off.
            if (selected) {
                evt.preventDefault();
                RxBindings.setSelected(chip, true);
                return;
            }
            host.setReleaseScope(rid, rid.isEmpty(), true);
            // The panel is replaced synchronously. Wait for the new shadow button to render.
            DomGlobal.requestAnimationFrame(ts -> {
                HTMLElement active = (HTMLElement) DomGlobal.document.querySelector(
                        "#release-scope-bar md-filter-chip[selected]");
                if (active != null && DomGlobal.document.activeElement == DomGlobal.document.body) {
                    active.focus();
                }
            });
        });
    }
}
