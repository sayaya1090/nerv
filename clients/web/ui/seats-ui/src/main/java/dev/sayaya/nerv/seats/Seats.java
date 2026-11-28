package dev.sayaya.nerv.seats;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;
import java.util.List;
import static dev.sayaya.nerv.components.View.*;

public class Seats implements EntryPoint {
    private boolean addOpen = false;

    public void onModuleLoad() { Host.register("seats", this::render); }

    private void render(String source, String detail) {
        JSONObject payload = parse(source);
        JSONObject dossiers = obj(payload, "dossiers");
        boolean canManage = Host.canManage();
        if (canManage) {
            renderProvisionSeatPanel(payload);
        }
        int seatCards = 0;
        for (JSONValue value : values(payload, "seats")) {
            JSONObject row = value.isObject();
            if (row == null) continue;
            seatCards++;
            String seatId = str(row, "seat_id"), seatZone = str(row, "zone");
            HTMLElement c = card(str(row, "archetype_id"), seatId, seatZone);
            c.setAttribute("data-seat-card", seatId);
            field(c, Labels.t("seats.s001", "실행 런타임"), str(row, "delegate"));
            field(c, Labels.t("seats.s002", "모델"), str(row, "model"));
            field(c, Labels.t("seats.s003", "엔드포인트"), str(row, "endpoint_profile"));
            field(c, Labels.t("seats.s004", "저장소"), str(row, "repo_id"));
            for (JSONValue item : values(row, "allowed_namespaces")) {
                field(c, Labels.t("seats.s005", "허용 범위"), item.isString().stringValue());
            }

            if (canManage) {
                renderSeatSwitchBox(c, seatId, seatZone, str(row, "delegate"), str(row, "endpoint_profile"), str(row, "model"));
            }

            JSONObject dos = obj(dossiers, seatId);
            if (dos != null) {
                HTMLElement panel = add(c, "div", "");
                panel.className = "dossier-panel";
                add(panel, "h3", Labels.t("seats.s006", "직무 숙성 기억"));
                JSONObject budgets = obj(dos, "budgets");
                double activeTok = num(dos, "active_tokens");
                double maxTok = budgets != null ? num(budgets, "max_active_tokens") : 4096;
                field(panel, Labels.t("seats.s007", "토큰 예산"), Math.round(activeTok) + " / " + Math.round(maxTok > 0 ? maxTok : 4096) + Labels.t("seats.s008", " 토큰"));
                progress(panel, activeTok, maxTok > 0 ? maxTok : 4096);
                JSONObject mat = obj(dos, "maturity");
                if (mat != null) {
                    field(panel, Labels.t("seats.s009", "완료 케이스"), str(mat, "completed_cases") + Labels.t("seats.s010", "건 (드림 rev ") + str(dos, "dream_revision") + ")");
                }
                List<JSONValue> episodes = values(dos, "episodic_buffer");
                if (!episodes.isEmpty()) {
                    field(panel, Labels.t("seats.s011", "단기 에피소드"), episodes.size() + Labels.t("seats.s012", "건 대기"));
                }
                List<JSONValue> corrections = values(dos, "standing_corrections");
                List<JSONValue> principles = values(dos, "semantic_principles");
                if (!corrections.isEmpty() || !principles.isEmpty()) {
                    HTMLElement list = add(panel, "md-list", "");
                    list.className = "dossier-list";
                    boolean first = true;
                    for (JSONValue cv : corrections) {
                        JSONObject cor = cv.isObject();
                        if (cor == null) continue;
                        if (!first) add(list, "md-divider", "");
                        first = false;
                        String entryId = str(cor, "id"), rule = str(cor, "rule");
                        boolean pinned = "true".equals(str(cor, "pinned"));
                        HTMLElement item = add(list, "md-list-item", "");
                        item.className = "dossier-item";
                        Icons.slot(item, "start", pinned ? Icons.THUMBTACK : Icons.COMPASS_DRAFTING);
                        HTMLElement hl = add(item, "div", (pinned ? Labels.t("seats.s013", "[고정 교정] ") : Labels.t("seats.s014", "[교정] ")) + rule);
                        hl.setAttribute("slot", "headline");
                        HTMLElement delBtn = add(item, "md-text-button", Labels.t("seats.s015", "원칙 삭제"));
                        delBtn.setAttribute("slot", "end");
                        delBtn.className = "prune-btn";
                        Icons.slot(delBtn, "icon", Icons.TRASH_CAN);
                        delBtn.addEventListener("click", evt -> Host.prune(seatId, seatZone, entryId, rule));
                    }
                    for (JSONValue pv : principles) {
                        JSONObject prin = pv.isObject();
                        if (prin == null) continue;
                        if (!first) add(list, "md-divider", "");
                        first = false;
                        String entryId = str(prin, "id"), claim = str(prin, "claim");
                        HTMLElement item = add(list, "md-list-item", "");
                        item.className = "dossier-item";
                        Icons.slot(item, "start", Icons.LIGHTBULB);
                        HTMLElement hl = add(item, "div", "[" + str(prin, "applies_when") + "] " + claim);
                        hl.setAttribute("slot", "headline");
                        List<JSONValue> evCases = values(prin, "evidence_cases");
                        if (!evCases.isEmpty()) {
                            StringBuilder sb = new StringBuilder();
                            for (JSONValue ev : evCases) {
                                if (ev.isString() != null) {
                                    if (sb.length() > 0) sb.append(", ");
                                    sb.append(ev.isString().stringValue());
                                }
                            }
                            if (sb.length() > 0) {
                                HTMLElement sup = add(item, "div", sb.toString());
                                sup.setAttribute("slot", "supporting-text");
                            }
                        }
                        HTMLElement delBtn = add(item, "md-text-button", Labels.t("seats.s015", "원칙 삭제"));
                        delBtn.setAttribute("slot", "end");
                        delBtn.className = "prune-btn";
                        Icons.slot(delBtn, "icon", Icons.TRASH_CAN);
                        delBtn.addEventListener("click", evt -> Host.prune(seatId, seatZone, entryId, claim));
                    }
                }
            }
            if (canManage) {
                HTMLElement foot = add(c, "footer", "");
                HTMLElement dreamBtn = actionWithIcon(foot, Labels.t("seats.s030", "수면 공고화 (Dream)"),
                        () -> Host.dreamSeat(seatId, seatZone), false, Icons.LIGHTBULB, false);
                dreamBtn.classList.add("dream-seat-btn");
            }
        }
        if (seatCards == 0) {
            empty(detail.isEmpty() ? Labels.t("seats.s016", "배치된 전담 에이전트가 없습니다.") : Labels.t("seats.s017", "이 구역에서 해당 항목을 찾을 수 없습니다."));
        }
    }

    private void renderProvisionSeatPanel(JSONObject payload) {
        String tier = str(payload, "deployment_tier");
        String defaultEndpoint = "";
        for (JSONValue ev : values(payload, "endpoints")) {
            if (ev.isString() != null && !ev.isString().stringValue().isEmpty()) {
                defaultEndpoint = ev.isString().stringValue();
                break;
            }
        }

        HTMLDetailsElement panel = (HTMLDetailsElement) DomGlobal.document.createElement("details");
        panel.className = "flow-panel form-panel new-seat-panel";
        if (addOpen) panel.open = true;
        panel.addEventListener("toggle", evt -> addOpen = panel.open);

        HTMLElement sum = add(panel, "summary", "");
        sum.className = "form-summary";
        Icons.inline(sum, Icons.PLUS);
        add(sum, "span", Labels.t("seats.s018", "전담 에이전트 좌석 신규 배치"));

        HTMLElement grid = add(panel, "div", "");
        grid.className = "form-grid";

        HTMLElement idInput = seatTextField(grid, "new-seat-id", Labels.t("seats.s019", "좌석 ID (예: billing-api)"), "billing-api", Icons.SERVER);

        HTMLElement archSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        archSelect.id = "new-seat-archetype";
        archSelect.setAttribute("label", Labels.t("seats.s020", "표준 직군 (Archetype)"));
        Icons.slot(archSelect, "leading-icon", Icons.COMPASS_DRAFTING);
        String[] archetypes = new String[]{
                "backend-dev", "frontend-dev", "architect", "qa-release",
                "security-auditor", "market-researcher", "growth-marketer", "pm-analyst", "sre-ops"
        };
        for (String a : archetypes) {
            appendSeatOption(archSelect, a, a, "backend-dev".equals(a));
        }
        grid.appendChild(archSelect);

        HTMLElement zoneSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        zoneSelect.id = "new-seat-zone";
        zoneSelect.setAttribute("label", Labels.t("seats.s021", "보안 구역"));
        Icons.slot(zoneSelect, "leading-icon", Icons.LOCK);
        appendSeatOption(zoneSelect, "secure", "secure", true);
        if (!"airgapped".equals(tier) && !"vpc-private".equals(tier)) {
            appendSeatOption(zoneSelect, "open", "open", false);
        }
        grid.appendChild(zoneSelect);

        HTMLElement delSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        delSelect.id = "new-seat-delegate";
        delSelect.setAttribute("label", Labels.t("seats.s022", "실행 하네스 (Delegate)"));
        Icons.slot(delSelect, "leading-icon", Icons.GEARS);
        for (String d : new String[]{"codex", "claude", "magi", "agy", "opencode"}) {
            appendSeatOption(delSelect, d, d, "codex".equals(d));
        }
        grid.appendChild(delSelect);

        HTMLElement epInput = seatTextField(grid, "new-seat-endpoint", Labels.t("seats.s023", "엔드포인트 프로필 (선택)"),
                defaultEndpoint.isEmpty() ? "local-ollama" : defaultEndpoint, Icons.GLOBE);
        if (!defaultEndpoint.isEmpty()) setFieldValue(epInput, defaultEndpoint);

        HTMLElement modelInput = seatTextField(grid, "new-seat-model", Labels.t("seats.s024", "모델 식별자 (선택)"), "gpt-5-codex", Icons.BOLT);
        HTMLElement nsInput = seatTextField(grid, "new-seat-ns", Labels.t("seats.s025", "허용 산출물 범위 (쉼표 구분)"), "services/billing/**", Icons.FOLDER_OPEN);
        nsInput.classList.add("form-span-full");
        setFieldValue(nsInput, "services/billing/**");

        HTMLElement actions = add(panel, "div", "");
        actions.className = "form-actions";
        actionWithIcon(actions, Labels.t("seats.s026", "좌석 배치 실행"), () -> {
            String sid = fieldValue(idInput).trim();
            String ns = fieldValue(nsInput).trim();
            if (sid.isEmpty()) { idInput.focus(); return; }
            if (ns.isEmpty()) { nsInput.focus(); return; }
            addOpen = false;
            Host.provisionSeat(sid, fieldValue(archSelect), fieldValue(zoneSelect), fieldValue(delSelect),
                    fieldValue(epInput), fieldValue(modelInput), ns);
        }, true, Icons.PLUS, false).id = "submit-new-seat";

        root().appendChild(panel);
    }

    private void renderSeatSwitchBox(HTMLElement cardEl, String seatId, String seatZone, String curDel, String curEp, String curModel) {
        HTMLElement box = add(cardEl, "details", "");
        box.className = "inquiry-box seat-switch-box";
        HTMLElement sum = add(box, "summary", "");
        sum.className = "form-summary";
        Icons.inline(sum, Icons.ARROWS_ROTATE);
        add(sum, "span", Labels.t("seats.s027", "3축 라우팅 전환 (하네스 / 엔드포인트 / 모델)"));

        HTMLElement grid = add(box, "div", "");
        grid.className = "form-grid";

        HTMLElement delSelect = (HTMLElement) DomGlobal.document.createElement("md-outlined-select");
        delSelect.setAttribute("label", Labels.t("seats.s022", "실행 하네스 (Delegate)"));
        Icons.slot(delSelect, "leading-icon", Icons.GEARS);
        for (String d : new String[]{"codex", "claude", "magi", "agy", "opencode"}) {
            appendSeatOption(delSelect, d, d, d.equals(curDel));
        }
        grid.appendChild(delSelect);

        HTMLElement epInput = seatTextField(grid, "", Labels.t("seats.s023", "엔드포인트 프로필 (선택)"), curEp, Icons.GLOBE);
        if (!curEp.isEmpty()) setFieldValue(epInput, curEp);
        HTMLElement modInput = seatTextField(grid, "", Labels.t("seats.s024", "모델 식별자 (선택)"), curModel, Icons.BOLT);
        if (!curModel.isEmpty()) setFieldValue(modInput, curModel);
        HTMLElement rsnInput = seatTextField(grid, "", Labels.t("seats.s028", "전환 사유"), "쿼터 분산 및 대체 라우팅", Icons.FILE_LINES);

        HTMLElement act = add(box, "div", "");
        act.className = "form-actions";
        HTMLElement swBtn = actionWithIcon(act, Labels.t("seats.s029", "라우팅 전환 적용"), () -> {
            Host.switchSeat(seatId, seatZone, fieldValue(delSelect), fieldValue(epInput), fieldValue(modInput), fieldValue(rsnInput));
        }, false, Icons.ARROWS_ROTATE, false);
        swBtn.classList.add("switch-seat-btn");
    }

    private static HTMLElement seatTextField(HTMLElement parent, String id, String label, String placeholder, Icons.Icon icon) {
        HTMLElement tf = (HTMLElement) DomGlobal.document.createElement("md-outlined-text-field");
        if (id != null && !id.isEmpty()) tf.id = id;
        tf.setAttribute("label", label);
        tf.setAttribute("aria-label", label);
        tf.setAttribute("placeholder", placeholder == null ? "" : placeholder);
        if (icon != null) Icons.slot(tf, "leading-icon", icon);
        parent.appendChild(tf);
        return tf;
    }

    private static void appendSeatOption(HTMLElement select, String val, String headline, boolean selected) {
        HTMLElement opt = (HTMLElement) DomGlobal.document.createElement("md-select-option");
        opt.setAttribute("value", val);
        if (selected) opt.setAttribute("selected", "");
        add(opt, "div", headline).setAttribute("slot", "headline");
        select.appendChild(opt);
    }
}
