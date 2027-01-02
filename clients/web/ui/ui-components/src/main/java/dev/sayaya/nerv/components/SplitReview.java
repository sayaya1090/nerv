package dev.sayaya.nerv.components;

import com.google.gwt.json.client.*;
import elemental2.dom.*;
import java.util.ArrayList;
import java.util.List;
import static dev.sayaya.nerv.components.View.*;

/** Only the server can bind a case, criterion version or approval identity. */
public final class SplitReview {
    private final JSONObject proposal;

    private static String lines(JSONObject item, String key) {
        List<String> result = new ArrayList<>();
        for (JSONValue v : values(item, key)) {
            if (v.isString() != null) result.add(v.isString().stringValue());
        }
        return String.join("\n", result);
    }

    private static void field(HTMLElement parent, JSONObject part, String key, String label, boolean edit, boolean list) {
        String value = list ? lines(part, key) : str(part, key);
        if (!edit && value.isEmpty()) return;
        HTMLElement box = add(parent, "label", "");
        box.style.display = "block";
        add(box, "strong", label);
        if (!edit) {
            HTMLElement text = add(box, "div", value);
            text.style.whiteSpace = "pre-wrap";
            return;
        }
        HTMLTextAreaElement input = (HTMLTextAreaElement) add(box, "textarea", "");
        input.setAttribute("data-split-field", key);
        input.setAttribute("rows", list ? "3" : "1");
        input.setAttribute("style", "display:block;width:100%;min-height:44px;box-sizing:border-box;font:inherit;color:inherit;background:transparent;resize:vertical");
        input.value = value;
        input.addEventListener("input", event -> {
            if (!list) {
                part.put(key, new JSONString(input.value.trim()));
                return;
            }
            JSONArray arr = new JSONArray();
            for (String line : input.value.split("\n")) {
                if (!line.trim().isEmpty()) arr.set(arr.size(), new JSONString(line.trim()));
            }
            part.put(key, arr);
        });
    }

    private static void link(HTMLElement box, String url) {
        if (!url.startsWith("https://")) return;
        HTMLElement anchor = add(box, "a", url);
        anchor.setAttribute("href", url);
        anchor.setAttribute("rel", "noopener noreferrer");
        anchor.setAttribute("target", "_blank");
        anchor.style.display = "block";
    }

    public SplitReview(HTMLElement parent, JSONObject data, JSONObject payload, boolean edit) {
        proposal = data;
        HTMLElement box = add(parent, "section", "");
        box.setAttribute("data-case-split", str(data, "version"));
        box.setAttribute("style", "overflow-wrap:anywhere;min-width:0");
        add(box, "h3", Labels.t("split.title", "케이스 분할"));
        field(box, proposal, "reason", Labels.t("split.reason", "분할 사유"), edit, false);
        if (!str(data, "source_ref").isEmpty()) {
            add(box, "p", str(data, "connector") + " · " + str(data, "source_ref"));
            if (edit) add(box, "p", Labels.t("split.outbound", "승인하면 GitHub 원본에 배정 내역을 추가하고 연결된 이슈가 없는 후속 케이스의 이슈를 생성합니다."));
        }
        add(box, "small", str(data, "version"));
        field(box, data, "original", Labels.t("split.before", "기존 완료 기준"), false, true);
        if (edit) add(box, "p", Labels.t("split.hint", "각 기준을 한 줄씩 한 케이스에만 배정하세요. 승인해도 별도 권한이나 검증 면제는 부여되지 않습니다."));
        if (!str(data, "approved_version").isEmpty()) {
            add(box, "p", str(data, "decision_id") + " · " + str(data, "approver") + " · " + str(data, "approved_at"));
            add(box, "small", str(data, "approved_version"));
        }
        int i = 0;
        for (JSONValue v : values(proposal, "parts")) {
            JSONObject part = v.isObject();
            if (part == null) continue;
            HTMLElement group = add(box, "fieldset", "");
            group.setAttribute("style", "min-width:0;margin:8px 0;border:1px solid var(--md-sys-color-outline-variant,currentColor);border-radius:8px");
            boolean source = i++ == 0;
            HTMLElement head = add(group, "legend", "");
            String id = str(part, "case_id");
            if (edit && bool(part, "create")) head.textContent = id;
            else EntityLinks.link(head, id);
            field(group, part, "goal", Labels.t("split.goal", "목표"), edit, false);
            add(group, "p", seatDisplayName(payload, str(part, "seat")));
            field(group, part, "seat", Labels.t("split.owner", "담당자 ID"), edit && !source, false);
            field(group, part, "release_id", Labels.t("split.release", "목표 릴리즈"), edit && !source, false);
            field(group, part, "depends_on", Labels.t("split.parents", "필수 선행 케이스"), edit, true);
            field(group, part, "criteria", Labels.t("split.after", "배정된 완료 기준"), edit, true);
            field(group, part, "reuse", Labels.t("split.reuse", "구현 및 증빙 재사용"), edit, false);
            if (edit && !source && !str(data, "source_ref").isEmpty()) field(group, part, "issue_url", Labels.t("split.issue", "기존 이슈 URL"), true, false);
            link(group, str(part, "issue_url"));
            for (String url : lines(part, "pr_urls").split("\n")) link(group, url);
            if (!edit) add(group, "strong", bool(part, "completed") ? Labels.t("split.done", "완료") : Labels.t("split.pending", "미완료"));
        }
        field(box, data, "sync_pending", Labels.t("split.sync", "동기화 대기"), false, false);
        field(box, data, "remaining", Labels.t("split.left", "전체 목표의 남은 기준"), false, true);
        field(box, data, "recheck", Labels.t("split.recheck", "재검증 사유"), false, true);
    }

    public String overrideJson() {
        JSONObject value = new JSONObject();
        value.put("split", proposal);
        return value.toString();
    }
}
