package dev.sayaya.nerv.releases;

import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.http.client.URL;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONValue;
import com.google.gwt.storage.client.Storage;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.FlowGraph;
import com.google.gwt.json.client.JSONString;
import elemental2.dom.DOMRect;
import elemental2.dom.DomGlobal;
import elemental2.dom.DragEvent;
import elemental2.dom.Element;
import elemental2.dom.HTMLDetailsElement;
import elemental2.dom.HTMLElement;
import elemental2.dom.HTMLInputElement;
import elemental2.dom.KeyboardEvent;
import elemental2.dom.NodeList;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;

import static dev.sayaya.nerv.components.View.*;


final class MilestoneDetailModal {
    final Releases host;

    MilestoneDetailModal(Releases host) {
        this.host = host;
    }

    static String labelColorClass(String label) {
        if (label == null) return "tone-neutral";
        String l = label.trim().toLowerCase();
        if (l.contains("보안") || l.contains("sec") || l.contains("긴급") || l.contains("hotfix")) return "tone-error";
        if (l.contains("qa") || l.contains("테스트") || l.contains("test")) return "tone-blue";
        if (l.contains("db") || l.contains("마이그레이션") || l.contains("data")) return "tone-amber";
        if (l.contains("성능") || l.contains("perf")) return "tone-purple";
        if (l.contains("인프라") || l.contains("infra") || l.contains("ops")) return "tone-teal";
        return "tone-neutral";
    }

    static String dueDateUrgencyTone(String dueDate, boolean done) {
        if (done || dueDate == null || dueDate.length() < 10) return "is-normal";
        String today = currentIsoDate();
        int cmp = dueDate.substring(0, 10).compareTo(today);
        if (cmp < 0) return "is-overdue";
        if (cmp == 0) return "is-soon";
        return "is-normal";
    }

    static native String basePathPrefix() /*-{
        return ($wnd.__nervBase || "");
    }-*/;

    static native String currentIsoDate() /*-{
        var d = new Date();
        var y = d.getFullYear();
        var m = String(d.getMonth() + 1); if (m.length < 2) m = "0" + m;
        var day = String(d.getDate()); if (day.length < 2) day = "0" + day;
        return y + "-" + m + "-" + day;
    }-*/;

    void openMilestoneDetailModal(String relId, String msId, String stageId, JSONObject mRel, JSONObject m, String badgeText, String badgeTone, boolean editable) {
        Element existing = DomGlobal.document.getElementById("ms-detail-modal");
        if (existing != null) existing.remove();

        HTMLElement backdrop = (HTMLElement) DomGlobal.document.createElement("div");
        backdrop.id = "ms-detail-modal";
        backdrop.className = "ms-modal-backdrop";
        Runnable close = () -> {
            if (backdrop.parentNode != null) backdrop.parentNode.removeChild(backdrop);
        };
        backdrop.addEventListener("click", evt -> {
            if (evt.target == backdrop) close.run();
        });

        HTMLElement modal = add(backdrop, "div", "");
        modal.className = "ms-modal";
        modal.setAttribute("role", "dialog");
        modal.setAttribute("aria-modal", "true");

        HTMLElement head = add(modal, "header", "");
        head.className = "ms-modal-head";
        HTMLElement headLeft = add(head, "div", "");
        headLeft.className = "ms-modal-title-wrap";
        HTMLElement subMeta = add(headLeft, "div", "");
        subMeta.className = "ms-modal-sub";
        if (!stageId.isEmpty()) add(subMeta, "span", stageId).className = "ms-stage-chip";
        add(subMeta, "code", relId + " / " + msId);
        add(subMeta, "span", badgeText).className = "badge " + badgeTone;
        add(headLeft, "h3", str(m, "title").isEmpty() ? msId : str(m, "title"));
        HTMLElement closeBtn = add(head, "button", "×");
        closeBtn.setAttribute("type", "button");
        closeBtn.className = "ms-modal-close";
        closeBtn.setAttribute("aria-label", "닫기");
        closeBtn.addEventListener("click", evt -> close.run());

        HTMLElement body = add(modal, "div", "");
        body.className = "ms-modal-body";

        // 1. Assignee + Due Date row
        HTMLElement metaGrid = add(body, "div", "");
        metaGrid.className = "ms-modal-meta-grid";
        HTMLElement ownerWrap = add(metaGrid, "label", "");
        ownerWrap.className = "ms-modal-field";
        add(ownerWrap, "span", "담당자");
        HTMLInputElement ownerIn = (HTMLInputElement) DomGlobal.document.createElement("input");
        ownerIn.type = "text";
        ownerIn.className = "ms-owner-input";
        ownerIn.value = str(m, "owner_seat").trim();
        ownerIn.placeholder = "담당자 이름 또는 에이전트";
        ownerIn.disabled = !editable;
        if (editable) {
            final String[] lastOwner = new String[]{ownerIn.value};
            ownerIn.addEventListener("blur", evt -> {
                String v = ownerIn.value == null ? "" : ownerIn.value.trim();
                if (!v.equals(lastOwner[0])) {
                    lastOwner[0] = v;
                    JSONObject p = new JSONObject();
                    p.put("owner_seat", new JSONString(v));
                    Host.updateMilestoneMeta(relId, msId, p.toString());
                }
            });
        }
        ownerWrap.appendChild(ownerIn);

        HTMLElement dueWrap = add(metaGrid, "label", "");
        dueWrap.className = "ms-modal-field";
        add(dueWrap, "span", "마감일");
        HTMLInputElement dueIn = (HTMLInputElement) DomGlobal.document.createElement("input");
        dueIn.type = "date";
        dueIn.className = "ms-owner-input";
        dueIn.value = str(m, "due_date").trim();
        dueIn.disabled = !editable;
        if (editable) {
            dueIn.addEventListener("change", evt -> {
                JSONObject p = new JSONObject();
                p.put("due_date", new JSONString(dueIn.value == null ? "" : dueIn.value.trim()));
                Host.updateMilestoneMeta(relId, msId, p.toString());
            });
        }
        dueWrap.appendChild(dueIn);

        // Stage assignment selector for manual milestones
        if (str(m, "workflow").trim().isEmpty() && mRel != null) {
            List<String> relStages = new ArrayList<>(host.strings(mRel, "target_ids"));
            String relProj = str(mRel, "project_id").trim();
            if (!relProj.isEmpty() && !relStages.contains(relProj)) relStages.add(relProj);
            if (!relStages.isEmpty()) {
                HTMLElement stWrap = add(metaGrid, "label", "");
                stWrap.className = "ms-modal-field";
                add(stWrap, "span", "소속 스테이지");
                elemental2.dom.HTMLSelectElement stSel = (elemental2.dom.HTMLSelectElement) DomGlobal.document.createElement("select");
                stSel.className = "ms-owner-input";
                stSel.disabled = !editable;
                for (String sid : relStages) {
                    elemental2.dom.HTMLOptionElement opt = (elemental2.dom.HTMLOptionElement) DomGlobal.document.createElement("option");
                    opt.value = sid;
                    opt.text = sid;
                    if (sid.equals(stageId)) opt.selected = true;
                    stSel.appendChild(opt);
                }
                elemental2.dom.HTMLOptionElement globalOpt = (elemental2.dom.HTMLOptionElement) DomGlobal.document.createElement("option");
                globalOpt.value = "";
                globalOpt.text = "공통 (전체)";
                if (stageId == null || stageId.isEmpty()) globalOpt.selected = true;
                stSel.appendChild(globalOpt);
                if (editable) {
                    stSel.addEventListener("change", evt -> {
                        JSONObject p = new JSONObject();
                        p.put("stage_id", new JSONString(stSel.value == null ? "" : stSel.value.trim()));
                        Host.updateMilestoneMeta(relId, msId, p.toString());
                    });
                }
                stWrap.appendChild(stSel);
            }
        }

        // 2. Labels section (works on BOTH manual and CI-auto!)
        HTMLElement lblSec = add(body, "section", "");
        lblSec.className = "ms-modal-section";
        add(lblSec, "h4", "라벨");
        Set<String> activeLabels = new LinkedHashSet<>(host.strings(m, "labels"));
        HTMLElement lblWrap = add(lblSec, "div", "");
        lblWrap.className = "ms-modal-labels";
        Runnable saveLabels = () -> {
            JSONArray la = new JSONArray();
            int idx = 0;
            for (String l : activeLabels) la.set(idx++, new JSONString(l));
            JSONObject p = new JSONObject();
            p.put("labels", la);
            Host.updateMilestoneMeta(relId, msId, p.toString());
        };
        Runnable[] rebuildLabels = new Runnable[1];
        rebuildLabels[0] = () -> {
            lblWrap.innerHTML = "";
            Set<String> allChoices = new LinkedHashSet<>(java.util.Arrays.asList("보안", "QA", "DB", "성능", "인프라", "긴급"));
            allChoices.addAll(activeLabels);
            for (String choice : allChoices) {
                boolean on = activeLabels.contains(choice);
                if (!editable && !on) continue;
                HTMLElement chip = add(lblWrap, "button", (on ? "✓ " : "+ ") + choice);
                chip.setAttribute("type", "button");
                chip.className = "ms-label-chip " + labelColorClass(choice) + (on ? " is-active" : " is-inactive");
                if (editable) {
                    chip.addEventListener("click", evt -> {
                        if (activeLabels.contains(choice)) activeLabels.remove(choice);
                        else activeLabels.add(choice);
                        rebuildLabels[0].run();
                        saveLabels.run();
                    });
                }
            }
            if (editable) {
                HTMLInputElement customLbl = (HTMLInputElement) DomGlobal.document.createElement("input");
                customLbl.type = "text";
                customLbl.className = "ms-chk-add ms-label-custom-in";
                customLbl.placeholder = "+ 커스텀 라벨 (Enter)";
                customLbl.addEventListener("keydown", evt -> {
                    KeyboardEvent ke = (KeyboardEvent) evt;
                    if ("Enter".equals(ke.key)) {
                        ke.preventDefault();
                        String v = customLbl.value == null ? "" : customLbl.value.trim();
                        if (!v.isEmpty()) {
                            activeLabels.add(v);
                            rebuildLabels[0].run();
                            saveLabels.run();
                        }
                    }
                });
                lblWrap.appendChild(customLbl);
            }
        };
        rebuildLabels[0].run();

        // 3. Checklist section (works on BOTH manual and CI-auto!)
        HTMLElement chkSec = add(body, "section", "");
        chkSec.className = "ms-modal-section";
        renderMilestoneChecklist(chkSec, relId, msId, host.objects(m, "checklist"), editable);

        // 4. Attachments section (external links)
        HTMLElement attSec = add(body, "section", "");
        attSec.className = "ms-modal-section";
        add(attSec, "h4", "첨부 링크");
        List<JSONObject> atts = new ArrayList<>();
        for (JSONObject a : host.objects(m, "attachments")) {
            JSONObject copy = new JSONObject();
            copy.put("id", new JSONString(str(a, "id")));
            copy.put("title", new JSONString(str(a, "title")));
            copy.put("url", new JSONString(str(a, "url")));
            atts.add(copy);
        }
        HTMLElement attList = add(attSec, "div", "");
        attList.className = "ms-att-list";
        Runnable saveAtts = () -> {
            JSONArray aa = new JSONArray();
            for (int i = 0; i < atts.size(); i++) aa.set(i, atts.get(i));
            JSONObject p = new JSONObject();
            p.put("attachments", aa);
            Host.updateMilestoneMeta(relId, msId, p.toString());
        };
        Runnable[] rebuildAtts = new Runnable[1];
        rebuildAtts[0] = () -> {
            attList.innerHTML = "";
            if (atts.isEmpty()) {
                add(attList, "span", "등록된 첨부 링크가 없습니다.").className = "ms-empty-muted";
            }
            for (int i = 0; i < atts.size(); i++) {
                final int pos = i;
                JSONObject a = atts.get(i);
                String u = str(a, "url");
                String t = str(a, "title").isEmpty() ? u : str(a, "title");
                HTMLElement row = add(attList, "div", "");
                row.className = "ms-att-item";
                boolean isLocalApi = u.startsWith("/api/releases/") && u.contains("/attachments/");
                String href = isLocalApi ? (basePathPrefix() + u) : u;
                if (host.isSafeHttpUrl(u) || isLocalApi) {
                    HTMLElement leftWrap = add(row, "div", "");
                    leftWrap.className = "ms-att-left";
                    String lowerTitle = t.toLowerCase();
                    if (isLocalApi && (lowerTitle.endsWith(".png") || lowerTitle.endsWith(".jpg") || lowerTitle.endsWith(".jpeg") || lowerTitle.endsWith(".gif") || lowerTitle.endsWith(".webp"))) {
                        HTMLElement img = add(leftWrap, "img", "");
                        img.setAttribute("src", href);
                        img.setAttribute("alt", t);
                        img.className = "ms-att-thumb";
                    }
                    HTMLElement link = add(leftWrap, "a", "📎 " + t);
                    link.setAttribute("href", href);
                    link.setAttribute("target", "_blank");
                    link.setAttribute("rel", "noopener noreferrer");
                } else {
                    add(row, "span", "📎 " + t);
                }
                if (editable) {
                    HTMLElement del = add(row, "button", "×");
                    del.setAttribute("type", "button");
                    del.className = "ms-chk-del";
                    del.addEventListener("click", evt -> {
                        atts.remove(pos);
                        rebuildAtts[0].run();
                        saveAtts.run();
                    });
                }
            }
        };
        rebuildAtts[0].run();
        if (editable) {
            HTMLElement attForm = add(attSec, "div", "");
            attForm.className = "ms-att-form";
            HTMLInputElement attTitle = (HTMLInputElement) DomGlobal.document.createElement("input");
            attTitle.type = "text";
            attTitle.className = "ms-owner-input";
            attTitle.placeholder = "링크 제목 (예: 대시보드)";
            HTMLInputElement attUrl = (HTMLInputElement) DomGlobal.document.createElement("input");
            attUrl.type = "url";
            attUrl.className = "ms-owner-input";
            attUrl.placeholder = "https://...";
            HTMLElement attBtn = add(attForm, "button", "첨부");
            attBtn.setAttribute("type", "button");
            attBtn.className = "ms-detail-open-btn";
            attBtn.addEventListener("click", evt -> {
                String u = attUrl.value == null ? "" : attUrl.value.trim();
                if (!host.isSafeHttpUrl(u)) { attUrl.focus(); return; }
                String t = attTitle.value == null ? "" : attTitle.value.trim();
                JSONObject na = new JSONObject();
                na.put("id", new JSONString("att-" + (atts.size() + 1) + "-" + System.currentTimeMillis()));
                na.put("title", new JSONString(t.isEmpty() ? u : t));
                na.put("url", new JSONString(u));
                atts.add(na);
                attTitle.value = "";
                attUrl.value = "";
                rebuildAtts[0].run();
                saveAtts.run();
            });
            attForm.appendChild(attTitle);
            attForm.appendChild(attUrl);
            attForm.appendChild(attBtn);

            HTMLInputElement fileIn = (HTMLInputElement) DomGlobal.document.createElement("input");
            fileIn.type = "file";
            fileIn.style.setProperty("display", "none");
            HTMLElement fileBtn = add(attForm, "button", "📁 파일 첨부");
            fileBtn.setAttribute("type", "button");
            fileBtn.className = "ms-detail-open-btn";
            fileBtn.addEventListener("click", evt -> fileIn.click());
            fileIn.addEventListener("change", evt -> {
                if (fileIn.files == null || fileIn.files.length == 0) return;
                Object f = fileIn.files.item(0);
                Host.uploadMilestoneAttachment(relId, msId, f, raw -> {
                    fileIn.value = "";
                    try {
                        JSONValue parsed = com.google.gwt.json.client.JSONParser.parseStrict(raw);
                        JSONObject res = parsed == null ? null : parsed.isObject();
                        JSONObject added = res == null ? null : obj(res, "attachment");
                        if (added != null) {
                            atts.add(added);
                            rebuildAtts[0].run();
                        }
                    } catch (Exception ignored) {}
                });
            });
            attForm.appendChild(fileIn);
        }

        // 5. Comments / Activity Log section
        HTMLElement cmtSec = add(body, "section", "");
        cmtSec.className = "ms-modal-section";
        add(cmtSec, "h4", "코멘트 / 진행 메모");
        List<JSONObject> comments = new ArrayList<>(host.objects(m, "comments"));
        HTMLElement cmtList = add(cmtSec, "div", "");
        cmtList.className = "ms-cmt-list";
        Runnable[] rebuildCmts = new Runnable[1];
        rebuildCmts[0] = () -> {
            cmtList.innerHTML = "";
            if (comments.isEmpty()) {
                add(cmtList, "span", "작성된 코멘트가 없습니다.").className = "ms-empty-muted";
            }
            for (JSONObject c : comments) {
                HTMLElement item = add(cmtList, "div", "");
                item.className = "ms-cmt-item";
                HTMLElement ch = add(item, "div", "");
                ch.className = "ms-cmt-head";
                add(ch, "strong", str(c, "author").isEmpty() ? "operator" : str(c, "author"));
                String ts = str(c, "created_at");
                if (ts.length() > 16) ts = ts.substring(0, 16).replace("T", " ");
                if (!ts.isEmpty()) add(ch, "span", ts).className = "ms-cmt-time";
                HTMLElement cmtText = add(item, "div", "");
                cmtText.className = "ms-cmt-text";
                renderMarkdown(cmtText, str(c, "text"));
            }
        };
        rebuildCmts[0].run();
        if (editable) {
            HTMLElement cmtForm = add(cmtSec, "div", "");
            cmtForm.className = "ms-cmt-form";
            HTMLInputElement cmtIn = (HTMLInputElement) DomGlobal.document.createElement("input");
            cmtIn.type = "text";
            cmtIn.className = "ms-owner-input";
            cmtIn.placeholder = "코멘트 또는 진행 메모 입력 (Enter)";
            HTMLElement cmtBtn = add(cmtForm, "button", "등록");
            cmtBtn.setAttribute("type", "button");
            cmtBtn.className = "ms-detail-open-btn";
            Runnable postComment = () -> {
                String txt = cmtIn.value == null ? "" : cmtIn.value.trim();
                if (txt.isEmpty()) return;
                JSONObject nc = new JSONObject();
                nc.put("author", new JSONString("나"));
                nc.put("text", new JSONString(txt));
                nc.put("created_at", new JSONString(currentIsoDate()));
                comments.add(nc);
                cmtIn.value = "";
                rebuildCmts[0].run();
                JSONObject p = new JSONObject();
                p.put("add_comment", new JSONString(txt));
                Host.updateMilestoneMeta(relId, msId, p.toString());
            };
            cmtBtn.addEventListener("click", evt -> postComment.run());
            cmtIn.addEventListener("keydown", evt -> {
                KeyboardEvent ke = (KeyboardEvent) evt;
                if ("Enter".equals(ke.key)) { ke.preventDefault(); postComment.run(); }
            });
            cmtForm.appendChild(cmtIn);
            cmtForm.appendChild(cmtBtn);
        }

        DomGlobal.document.body.appendChild(backdrop);
    }

    void renderMilestoneChecklist(HTMLElement card, String relId, String msId, List<JSONObject> initialItems, boolean editable) {
        HTMLElement box = add(card, "div", "");
        box.className = "ms-checklist";
        box.addEventListener("mousedown", evt -> evt.stopPropagation());
        box.addEventListener("dragstart", evt -> { evt.preventDefault(); evt.stopPropagation(); });

        List<JSONObject> items = new ArrayList<>();
        for (JSONObject it : initialItems) {
            JSONObject copy = new JSONObject();
            copy.put("id", new JSONString(str(it, "id")));
            copy.put("label", new JSONString(str(it, "label")));
            copy.put("checked", com.google.gwt.json.client.JSONBoolean.getInstance(bool(it, "checked")));
            if (!str(it, "checked_by").isEmpty()) copy.put("checked_by", new JSONString(str(it, "checked_by")));
            if (!str(it, "checked_at").isEmpty()) copy.put("checked_at", new JSONString(str(it, "checked_at")));
            items.add(copy);
        }

        Runnable saveAll = () -> {
            JSONArray arr = new JSONArray();
            for (int i = 0; i < items.size(); i++) arr.set(i, items.get(i));
            Host.saveMilestoneChecklist(relId, msId, arr.toString());
        };

        Runnable[] rebuild = new Runnable[1];
        rebuild[0] = () -> {
            box.innerHTML = "";
            int doneCount = 0;
            for (JSONObject it : items) if (bool(it, "checked")) doneCount++;
            HTMLElement head = add(box, "div", "");
            head.className = "ms-chk-head";
            add(head, "span", "체크리스트").className = "ms-chk-title";
            if (!items.isEmpty()) {
                add(head, "span", doneCount + "/" + items.size()).className = "ms-chk-ratio" + (doneCount == items.size() ? " is-done" : "");
            }
            if (!items.isEmpty()) {
                HTMLElement list = add(box, "div", "");
                list.className = "ms-chk-list";
                for (int idx = 0; idx < items.size(); idx++) {
                    final int pos = idx;
                    JSONObject it = items.get(idx);
                    boolean isChecked = bool(it, "checked");
                    HTMLElement row = add(list, "div", "");
                    row.className = "ms-chk-item" + (isChecked ? " is-checked" : "");
                    HTMLInputElement cb = (HTMLInputElement) DomGlobal.document.createElement("input");
                    cb.type = "checkbox";
                    cb.className = "ms-chk-box";
                    cb.checked = isChecked;
                    cb.disabled = !editable;
                    if (editable) {
                        cb.addEventListener("change", evt -> {
                            it.put("checked", com.google.gwt.json.client.JSONBoolean.getInstance(cb.checked));
                            rebuild[0].run();
                            saveAll.run();
                        });
                    }
                    row.appendChild(cb);
                    HTMLElement lbl = add(row, "span", str(it, "label"));
                    lbl.className = "ms-chk-label";
                    if (editable) {
                        lbl.addEventListener("click", evt -> {
                            cb.checked = !cb.checked;
                            it.put("checked", com.google.gwt.json.client.JSONBoolean.getInstance(cb.checked));
                            rebuild[0].run();
                            saveAll.run();
                        });
                    }
                    String by = str(it, "checked_by").trim();
                    if (isChecked && !by.isEmpty()) {
                        add(row, "span", by).className = "ms-chk-by";
                    }
                    if (editable) {
                        HTMLElement del = add(row, "button", "×");
                        del.setAttribute("type", "button");
                        del.className = "ms-chk-del";
                        del.setAttribute("title", "항목 삭제");
                        del.addEventListener("click", evt -> {
                            evt.stopPropagation();
                            items.remove(pos);
                            rebuild[0].run();
                            saveAll.run();
                        });
                    }
                }
            }
            if (editable) {
                HTMLInputElement addInput = (HTMLInputElement) DomGlobal.document.createElement("input");
                addInput.type = "text";
                addInput.className = "ms-chk-add";
                addInput.placeholder = "+ 체크 항목 추가 (Enter)";
                addInput.setAttribute("aria-label", "체크 항목 추가");
                addInput.addEventListener("keydown", evt -> {
                    KeyboardEvent ke = (KeyboardEvent) evt;
                    if ("Enter".equals(ke.key)) {
                        ke.preventDefault();
                        String txt = addInput.value == null ? "" : addInput.value.trim();
                        if (txt.isEmpty()) return;
                        JSONObject next = new JSONObject();
                        next.put("id", new JSONString("chk-" + (items.size() + 1) + "-" + System.currentTimeMillis()));
                        next.put("label", new JSONString(txt));
                        next.put("checked", com.google.gwt.json.client.JSONBoolean.getInstance(false));
                        items.add(next);
                        rebuild[0].run();
                        saveAll.run();
                    }
                });
                box.appendChild(addInput);
            }
        };
        rebuild[0].run();
    }


    static Map<String, String> buildWorkflowInputVars(JSONObject rel, JSONObject stage, JSONObject ms) {
        Map<String, String> vars = new LinkedHashMap<>();
        JSONObject dep = rel == null ? null : obj(rel, "deployment");
        String sha = dep == null ? "" : str(dep, "candidate_sha").trim();
        String shortSha = sha.length() > 7 ? sha.substring(0, 7) : sha;
        String stageId = ms == null ? "" : str(ms, "stage_id").trim();
        if (stageId.isEmpty() && stage != null) stageId = str(stage, "project_id").trim();
        String stageName = stage == null ? "" : str(stage, "name").trim();
        if (stageName.isEmpty()) stageName = stageId;
        String env = stage == null ? "" : str(stage, "default_environment").trim();
        if (env.isEmpty() && dep != null) env = str(dep, "environment").trim();
        String strategy = dep == null ? "" : str(dep, "strategy").trim();
        JSONObject stageStrats = rel == null ? null : obj(rel, "stage_strategies");
        if (stageStrats != null && !stageId.isEmpty() && !str(stageStrats, stageId).trim().isEmpty()) {
            strategy = str(stageStrats, stageId).trim();
        } else if (strategy.isEmpty() && stage != null) {
            strategy = str(stage, "default_strategy").trim();
        }
        String repoId = rel == null ? "" : str(rel, "target_repo_id").trim();
        if (repoId.isEmpty() && stage != null) repoId = str(stage, "repo_id").trim();
        String branch = stage == null ? "" : str(stage, "default_branch").trim();
        List<String> incCases = new ArrayList<>();
        if (rel != null) {
            for (JSONValue v : values(rel, "included_cases")) {
                if (v.isString() != null && !v.isString().stringValue().trim().isEmpty()) incCases.add(v.isString().stringValue().trim());
            }
        }
        List<String> incIssues = new ArrayList<>();
        if (rel != null) {
            for (JSONValue v : values(rel, "included_issues")) {
                if (v.isString() != null && !v.isString().stringValue().trim().isEmpty()) incIssues.add(v.isString().stringValue().trim());
            }
        }
        vars.put("release_id", rel == null ? "" : str(rel, "release_id").trim());
        vars.put("version", rel == null ? "" : str(rel, "version").trim());
        vars.put("title", rel == null ? "" : str(rel, "title").trim());
        vars.put("release_date", rel == null ? "" : str(rel, "release_date").trim());
        vars.put("candidate_sha", sha);
        vars.put("short_sha", shortSha);
        vars.put("previous_tag", dep == null ? "" : str(dep, "rollback_ref").trim());
        vars.put("stage_id", stageId);
        vars.put("stage_name", stageName);
        vars.put("environment", env);
        vars.put("strategy", strategy);
        vars.put("repo_id", repoId);
        vars.put("branch", branch);
        vars.put("gate_id", ms == null ? "" : str(ms, "milestone_id").trim());
        vars.put("gate_title", ms == null ? "" : str(ms, "title").trim());
        vars.put("test_environment", ms == null ? "" : str(ms, "environment").trim());
        vars.put("included_cases", String.join(",", incCases));
        vars.put("included_issues", String.join(",", incIssues));
        return vars;
    }

    static String resolveWorkflowInputTemplate(String tmpl, Map<String, String> vars) {
        if (tmpl == null || tmpl.isEmpty() || !tmpl.contains("{")) return tmpl == null ? "" : tmpl;
        String out = tmpl;
        for (Map.Entry<String, String> e : vars.entrySet()) {
            String val = e.getValue();
            if (val != null && !val.isEmpty()) {
                out = out.replace("{" + e.getKey() + "}", val);
            }
        }
        return out;
    }


}
