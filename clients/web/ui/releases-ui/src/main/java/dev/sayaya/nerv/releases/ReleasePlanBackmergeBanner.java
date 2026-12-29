package dev.sayaya.nerv.releases;

import com.google.gwt.json.client.JSONObject;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.Labels;
import elemental2.dom.HTMLElement;

import java.util.ArrayList;
import java.util.List;

import static dev.sayaya.nerv.components.View.action;
import static dev.sayaya.nerv.components.View.add;
import static dev.sayaya.nerv.components.View.str;

/**
 * Renders the unmerged back-merge warning banner and base_branch override actions
 * inside {@link ReleasePlanForm}.
 */
final class ReleasePlanBackmergeBanner {
    private ReleasePlanBackmergeBanner() {}

    static void render(
            HTMLElement grid,
            Releases host,
            JSONObject payload,
            String activeRepo,
            String[] selectedBaseBranch
    ) {
        List<JSONObject> bmWarnings = host.objects(payload, "unmerged_backmerge_warnings");
        List<JSONObject> matchedWarnings = new ArrayList<>();
        for (JSONObject w : bmWarnings) {
            String wRepo = str(w, "repo_id").trim();
            if (wRepo.isEmpty() || activeRepo.isEmpty() || wRepo.equalsIgnoreCase(activeRepo)) {
                matchedWarnings.add(w);
            }
        }
        if (matchedWarnings.isEmpty()) {
            return;
        }
        HTMLElement warnBox = add(grid, "div", "");
        warnBox.id = "new-rel-backmerge-warning";
        warnBox.className = "rel-backmerge-warning form-span-full";
        warnBox.setAttribute("role", "alert");
        warnBox.setAttribute("style", "padding:10px 12px;border:1px solid var(--md-sys-color-error, #ffb4ab);background:color-mix(in srgb, var(--md-sys-color-error, #ffb4ab) 10%, transparent);display:flex;flex-direction:column;gap:8px;");
        HTMLElement warnTitle = add(warnBox, "strong",
                Labels.t("releases.plan.backmergeWarnTitle", "직전 릴리즈 미병합 경고"));
        warnTitle.setAttribute("style", "color:var(--md-sys-color-error, #ffb4ab);font-size:0.9rem;");
        HTMLElement baseStatus = add(warnBox, "span",
                Labels.t("releases.plan.currentBaseBranch", "현재 분기 기준 브랜치: {0}", selectedBaseBranch[0]));
        baseStatus.id = "new-rel-base-branch-status";
        baseStatus.className = "hint";
        for (JSONObject w : matchedWarnings) {
            String msg = str(w, "message").trim();
            String suggestedBase = str(w, "suggested_base_branch").trim();
            if (suggestedBase.isEmpty()) suggestedBase = str(w, "release_branch").trim();
            String bmCaseId = str(w, "backmerge_case_id").trim();
            if (!msg.isEmpty()) {
                add(warnBox, "p", msg).setAttribute("style", "margin:0;font-size:0.84rem;line-height:1.45;");
            }
            HTMLElement warnActions = add(warnBox, "div", "");
            warnActions.setAttribute("style", "display:flex;flex-wrap:wrap;gap:8px;align-items:center;");
            if (!suggestedBase.isEmpty()) {
                final String targetBase = suggestedBase;
                action(warnActions,
                        Labels.t("releases.plan.useSuggestedBase", "{0} 기준 브랜치로 사용", targetBase),
                        () -> {
                            selectedBaseBranch[0] = targetBase;
                            baseStatus.textContent = Labels.t("releases.plan.appliedBaseBranch",
                                    "현재 분기 기준 브랜치: {0} (적용됨)", targetBase);
                        }, false);
            }
            if (!bmCaseId.isEmpty()) {
                final String targetCase = bmCaseId;
                action(warnActions,
                        Labels.t("releases.plan.openBackmergeCase", "Back-Merge 케이스 보기 ({0})", targetCase),
                        () -> Releases.currentGateway.go("/cases/" + targetCase), false);
            }
        }
    }
}
