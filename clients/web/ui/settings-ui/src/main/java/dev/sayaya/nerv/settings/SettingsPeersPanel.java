package dev.sayaya.nerv.settings;

import com.google.gwt.json.client.JSONArray;
import com.google.gwt.json.client.JSONBoolean;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONParser;
import com.google.gwt.json.client.JSONString;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import dev.sayaya.nerv.components.Icons;
import dev.sayaya.nerv.components.Labels;
import dev.sayaya.nerv.components.RxHost;
import dev.sayaya.nerv.components.SubscriptionBag;
import dev.sayaya.rx.subject.Subject;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLElement;

import java.util.ArrayList;
import java.util.List;

import static dev.sayaya.nerv.components.View.*;
import static dev.sayaya.nerv.settings.Settings.*;

final class SettingsPeersPanel {
    final Settings host;
    SettingsPeersPanel(Settings host) { this.host = host; }

    void renderPeerPairingPanel(String scopedWorkspaceId) {
        String wsFilter = scopedWorkspaceId == null ? "" : scopedWorkspaceId.trim();
        boolean isScoped = !wsFilter.isEmpty();
        HTMLElement section = add(root(), "section", "");
        section.className = "flow-panel peer-pairing-panel";
        section.id = "peer-pairing-panel";
        if (isScoped) {
            section.setAttribute("data-scoped-workspace-id", wsFilter);
        }
        HTMLElement header = add(section, "header", "");
        header.className = "panel-head";
        HTMLElement titles = add(header, "div", "");
        add(titles, "p", "REMOTE PEER PAIRING").className = "eyebrow";
        add(titles, "h3", isScoped
                ? wsFilter + " - " + Labels.t("settings.peersTitle", "원격 노드 페어링 및 공개 관리")
                : Labels.t("settings.peersTitle", "원격 노드 페어링 및 공개 관리"));
        HTMLElement headActions = add(header, "div", "");
        headActions.className = "upgrade-session-actions";
        HTMLElement joinWizardBtn = actionWithIcon(headActions, Labels.t("settings.peersJoinWizardBtn", "위자드로 클러스터 합류"), () -> {
            Settings.currentGateway.go("/workspaces/new?mode=join");
        }, false, Icons.GLOBE, false);
        joinWizardBtn.id = "peer-join-wizard-btn";
        HTMLElement probeBtn = add(headActions, "md-outlined-button", Labels.t("settings.peersProbeBtn", "실시간 상태 검사"));
        probeBtn.id = "peer-probe-refresh-btn";
        add(section, "p", Labels.t("settings.peersSub", "1회용 초대 키로 두 NERV 노드 간 양방향 mTLS 신뢰를 자동 완성하고 피어별 공개 에이전트를 제어합니다.")).className = "panel-sub";

        HTMLElement body = add(section, "div", "");
        body.className = "peer-pairing-body";

        SubscriptionBag peersBag = SubscriptionBag.forCurrentPage();
        Subject<Integer> peersReload$ = Subject.subject();
        Runnable[] reloadRef = new Runnable[]{() -> peersReload$.next(1)};
        probeBtn.addEventListener("click", e -> reloadRef[0].run());
        peersBag.add(peersReload$.switchMap(ignored -> RxHost.loadPeers()).subscribe(json -> {
            body.innerHTML = "";
            JSONObject data = parse(json);
            if (!bool(data, "enabled")) {
                add(body, "p", Labels.t("settings.peersDisabled", "이 노드는 원격 노드 카탈로그(--node-catalog)가 비활성화되어 있습니다.")).className = "panel-sub";
                return;
            }
            String localNode = str(data, "local_node");
            String localPin = str(data, "local_cert_sha256");
            if (!localNode.isEmpty()) {
                add(body, "div", localNode + " · " + (localPin.length() > 16 ? localPin.substring(0, 16) + "…" : localPin)).className = "panel-sub";
            }
            HTMLElement topoSlot = add(body, "div", "");
            topoSlot.className = "peer-topology-slot";

            HTMLElement grid = add(body, "div", "");
            grid.className = "peer-section-grid";

            // 1. Invite box
            HTMLElement invBox = add(grid, "div", "");
            invBox.className = "peer-box";
            List<JSONValue> wsList = values(data, "workspaces");
            List<String> wsIds = new ArrayList<>();
            if (isScoped && !wsFilter.isEmpty()) {
                wsIds.add(wsFilter);
            }
            for (JSONValue wv : wsList) {
                if (wv != null && wv.isString() != null) {
                    String wsVal = wv.isString().stringValue().trim();
                    if (!wsVal.isEmpty() && !wsIds.contains(wsVal)) wsIds.add(wsVal);
                }
            }
            HTMLElement scopeInput;
            if (!wsIds.isEmpty()) {
                scopeInput = add(invBox, "md-outlined-select", "");
                scopeInput.id = "peer-invite-scope";
                scopeInput.setAttribute("label", Labels.t("settings.peersInviteScope", "공유 스코프 (워크스페이스/프로젝트)"));
                Icons.slot(scopeInput, "leading-icon", Icons.FOLDER_OPEN);
                for (int i = 0; i < wsIds.size(); i++) {
                    String optVal = wsIds.get(i);
                    boolean sel = isScoped ? wsFilter.equals(optVal) : (i == 0);
                    appendOption(scopeInput, optVal, optVal, sel);
                }
                if (isScoped) {
                    setFieldValue(scopeInput, wsFilter);
                    scopeInput.setAttribute("disabled", "");
                }
            } else {
                scopeInput = add(invBox, "md-outlined-text-field", "");
                scopeInput.id = "peer-invite-scope";
                scopeInput.setAttribute("label", Labels.t("settings.peersInviteScope", "공유 스코프 (워크스페이스/프로젝트)"));
                if (isScoped) {
                    setFieldValue(scopeInput, wsFilter);
                    scopeInput.setAttribute("readonly", "");
                }
            }
            HTMLElement zoneSelect = add(invBox, "md-outlined-select", "");
            zoneSelect.id = "peer-invite-zone";
            zoneSelect.setAttribute("label", Labels.t("settings.peersInviteZone", "초대 구역 (Zone)"));
            Icons.slot(zoneSelect, "leading-icon", Icons.SHIELD_CHECK_SOLID);
            appendOption(zoneSelect, "secure", Labels.t("settings.peersInviteZoneSecure", "secure (사내 보안 구역)"), true);
            appendOption(zoneSelect, "open", Labels.t("settings.peersInviteZoneOpen", "open (공개/외부 구역)"), false);
            HTMLElement advUrlInput = add(invBox, "md-outlined-text-field", "");
            advUrlInput.id = "peer-invite-url";
            advUrlInput.setAttribute("label", Labels.t("settings.peersInviteUrl", "내 노드 공개 HTTPS URL (원격 접속 주소)"));
            advUrlInput.setAttribute("placeholder", "https://nerv-node.example.com:9444");
            advUrlInput.setAttribute("supporting-text", Labels.t("settings.peersInviteUrlHint", "0.0.0.0 리슨 또는 localhost 접속 환경에서는 원격 노드가 도달할 HTTPS 주소를 반드시 입력하세요."));
            HTMLElement inviteOut = add(invBox, "div", "");
            inviteOut.id = "peer-invite-output";
            inviteOut.className = "peer-invite-output";
            inviteOut.setAttribute("hidden", "");
            HTMLElement inviteKeyText = add(inviteOut, "code", "");
            inviteKeyText.id = "peer-invite-key-text";
            inviteKeyText.className = "peer-invite-key-text";
            final String[] issuedInviteKey = {""};
            HTMLElement copyBtn = add(inviteOut, "md-outlined-button", Labels.t("settings.peersCopyBtn", "키 복사"));
            copyBtn.id = "peer-invite-copy-btn";
            copyBtn.className = "peer-invite-copy-btn";
            copyBtn.addEventListener("click", evt -> {
                String keyVal = issuedInviteKey[0];
                if (keyVal == null || keyVal.isEmpty()) return;
                copyToClipboard(keyVal);
                copyBtn.textContent = Labels.t("settings.peersCopied", "복사됨");
                copyBtn.classList.add("is-copied");
                DomGlobal.setTimeout(args -> {
                    copyBtn.textContent = Labels.t("settings.peersCopyBtn", "키 복사");
                    copyBtn.classList.remove("is-copied");
                }, 2000);
            });
            HTMLElement invActions = add(invBox, "div", "");
            invActions.className = "form-actions";
            HTMLElement invBtn = actionWithIcon(invActions, Labels.t("settings.peersInviteBtn", "1회용 초대 키 발급"), () -> {
                String targetScope = isScoped ? wsFilter : fieldValue(scopeInput).trim();
                String chosenZone = fieldValue(zoneSelect).trim();
                if (chosenZone.isEmpty()) chosenZone = "secure";
                JSONObject req = new JSONObject();
                req.put("zone", new JSONString(chosenZone));
                req.put("project", new JSONString(targetScope));
                req.put("advertise_url", new JSONString(fieldValue(advUrlInput).trim()));
                Settings.currentGateway.createPeerInvite(req.toString(), resJson -> {
                    JSONObject res = parse(resJson);
                    String key = str(res, "invite_key");
                    if (!key.isEmpty()) {
                        issuedInviteKey[0] = key;
                        inviteKeyText.textContent = key;
                        copyBtn.textContent = Labels.t("settings.peersCopyBtn", "키 복사");
                        copyBtn.classList.remove("is-copied");
                        inviteOut.removeAttribute("hidden");
                    }
                });
            }, true, Icons.KEY, false);
            invBtn.id = "peer-invite-btn";

            // 2. Register box
            HTMLElement regBox = add(grid, "div", "");
            regBox.className = "peer-box";
            HTMLElement keyInput = add(regBox, "md-outlined-text-field", "");
            keyInput.id = "peer-register-key";
            keyInput.setAttribute("label", Labels.t("settings.peersRegisterKey", "상대 노드 초대 키 (nerv-peer-v1:...)"));
            HTMLElement localUrlInput = add(regBox, "md-outlined-text-field", "");
            localUrlInput.id = "peer-register-local-url";
            localUrlInput.setAttribute("label", Labels.t("settings.peersLocalUrl", "내 노드 HTTPS URL (선택)"));

            HTMLElement sendRow = add(regBox, "label", "");
            sendRow.className = "check-row";
            HTMLElement sendChk = add(sendRow, "md-checkbox", "");
            sendChk.id = "peer-register-send-handoffs";
            sendChk.setAttribute("checked", "");
            add(sendRow, "span", Labels.t("settings.peersSendHandoffs", "원격 핸드오프 송신 허용"));

            HTMLElement wsRow = add(regBox, "label", "");
            wsRow.className = "check-row";
            HTMLElement createWsChk = add(wsRow, "md-checkbox", "");
            createWsChk.id = "peer-register-create-ws";
            add(wsRow, "span", Labels.t("settings.peersCreateWorkspace", "로컬에 없는 워크스페이스 함께 생성"));

            HTMLElement regActions = add(regBox, "div", "");
            regActions.className = "form-actions";
            HTMLElement regBtn = actionWithIcon(regActions, Labels.t("settings.peersRegisterBtn", "초대 키로 양방향 연결"), () -> {
                JSONObject req = new JSONObject();
                req.put("invite_key", new JSONString(fieldValue(keyInput).trim()));
                req.put("local_url", new JSONString(fieldValue(localUrlInput).trim()));
                req.put("send_handoffs", JSONBoolean.getInstance(isChecked(sendChk)));
                req.put("create_workspace", JSONBoolean.getInstance(isChecked(createWsChk)));
                Settings.currentGateway.registerPeerInvite(req.toString(), resJson -> {
                    JSONObject res = parse(resJson);
                    if (bool(res, "paired") && reloadRef[0] != null) reloadRef[0].run();
                });
            }, true, Icons.GLOBE, false);
            regBtn.id = "peer-register-btn";

            // 3. Connected peer cards with per-seat publish toggles
            HTMLElement listWrap = add(body, "div", "");
            listWrap.className = "peer-card-list";
            List<JSONValue> rawPeers = values(data, "peers");
            List<JSONObject> peers = new ArrayList<>();
            for (JSONValue pv : rawPeers) {
                JSONObject p = pv == null ? null : pv.isObject();
                if (p == null) continue;
                if (isScoped && !wsFilter.equals(str(p, "project"))) continue;
                peers.add(p);
            }
            List<JSONValue> seatList = values(data, "seats");
            if (seatList.size() > 1 && Settings.currentGateway != null) {
                try {
                    java.util.Map<String, JSONValue> byId = new java.util.LinkedHashMap<>();
                    com.google.gwt.json.client.JSONArray arr = new com.google.gwt.json.client.JSONArray();
                    for (JSONValue sv : seatList) {
                        String sid = sv == null ? "" : (sv.isString() != null
                                ? sv.isString().stringValue().trim()
                                : (sv.isObject() != null ? str(sv.isObject(), "seat_id").trim() : ""));
                        if (!sid.isEmpty() && !byId.containsKey(sid)) {
                            byId.put(sid, sv);
                            arr.set(arr.size(), new JSONString(sid));
                        }
                    }
                    String curZone = Settings.currentGateway.currentZone();
                    if (curZone == null || curZone.isEmpty()) curZone = "secure";
                    String sortedRaw = Settings.currentGateway.sortCompanionIds(curZone, wsFilter == null ? "" : wsFilter, arr.toString());
                    JSONValue parsed = sortedRaw == null || sortedRaw.isEmpty() ? null : com.google.gwt.json.client.JSONParser.parseStrict(sortedRaw);
                    com.google.gwt.json.client.JSONArray sArr = parsed == null ? null : parsed.isArray();
                    if (sArr != null) {
                        List<JSONValue> ordered = new ArrayList<>();
                        java.util.Set<String> seen = new java.util.LinkedHashSet<>();
                        for (int i = 0; i < sArr.size(); i++) {
                            JSONValue v = sArr.get(i);
                            String sid = v != null && v.isString() != null ? v.isString().stringValue() : "";
                            if (!sid.isEmpty() && byId.containsKey(sid) && seen.add(sid)) ordered.add(byId.get(sid));
                        }
                        for (JSONValue sv : seatList) {
                            String sid = sv == null ? "" : (sv.isString() != null
                                    ? sv.isString().stringValue().trim()
                                    : (sv.isObject() != null ? str(sv.isObject(), "seat_id").trim() : ""));
                            if (sid.isEmpty() || seen.add(sid)) ordered.add(sv);
                        }
                        seatList = ordered;
                    }
                } catch (Exception ignored) {}
            }
            if (peers.isEmpty()) {
                add(listWrap, "p", isScoped
                        ? Labels.t("settings.peersEmptyWorkspace", "이 워크스페이스에 연결된 원격 노드가 없습니다.")
                        : Labels.t("settings.peersEmpty", "연결된 원격 노드가 없습니다.")).className = "panel-sub";
                return;
            }
            JSONObject topoObj = new JSONObject();
            topoObj.put("local_node", new JSONString(localNode));
            JSONObject localVerObj = obj(data, "local_version_info");
            String localVerStr = localVerObj == null ? str(data, "local_version") : str(localVerObj, "version");
            if (!localVerStr.isEmpty()) topoObj.put("local_version", new JSONString(localVerStr));
            com.google.gwt.json.client.JSONArray topoPeers = new com.google.gwt.json.client.JSONArray();
            java.util.Set<String> publishedSet = new java.util.HashSet<>();
            for (JSONObject p : peers) {
                JSONObject tp = new JSONObject();
                tp.put("id", new JSONString(str(p, "id")));
                tp.put("status", new JSONString(str(p, "status")));
                String lat = str(p, "latency_ms");
                if (!lat.isEmpty()) {
                    try { tp.put("latency_ms", new com.google.gwt.json.client.JSONNumber(Double.parseDouble(lat))); } catch (Exception ignored) {}
                }
                for (JSONValue pubv : values(p, "publish")) {
                    JSONObject pubo = pubv == null ? null : pubv.isObject();
                    if (pubo != null && !str(pubo, "seat").isEmpty()) publishedSet.add(str(pubo, "seat"));
                }
                topoPeers.set(topoPeers.size(), tp);
            }
            topoObj.put("published_seats", new com.google.gwt.json.client.JSONNumber(publishedSet.size()));
            topoObj.put("peers", topoPeers);
            dev.sayaya.nerv.components.ClusterTopologyBar.render(topoSlot, topoObj, pid -> {
                elemental2.dom.Element targetCard = listWrap.querySelector("[data-peer-card=\"" + pid + "\"]");
                if (targetCard instanceof HTMLElement) {
                    ((HTMLElement) targetCard).scrollIntoView();
                }
            }, () -> Settings.currentGateway.go("/inbox"));
            for (JSONObject p : peers) {
                String pid = str(p, "id");
                HTMLElement row = add(listWrap, "div", "");
                row.className = "peer-card-row";
                row.setAttribute("data-peer-card", pid);
                HTMLElement rowHead = add(row, "div", "");
                rowHead.className = "peer-card-head";
                HTMLElement rowTitleGroup = add(rowHead, "div", "");
                rowTitleGroup.className = "peer-card-title-group";
                add(rowTitleGroup, "strong", pid + " · " + str(p, "project") + " (" + str(p, "zone") + ")");

                String pStatus = str(p, "status");
                boolean isOnline = "online".equals(pStatus);
                String latencyStr = str(p, "latency_ms");
                String checkedAt = str(p, "checked_at");
                String probeErr = str(p, "error");
                HTMLElement statusBadge = add(rowTitleGroup, "span",
                        isOnline
                                ? Labels.t("settings.peersStatusOnline", "온라인") + (latencyStr.isEmpty() ? "" : " · " + latencyStr + "ms")
                                : Labels.t("settings.peersStatusOffline", "오프라인"));
                statusBadge.className = "peer-status-badge " + (isOnline ? "is-online" : "is-offline");
                String statusTip = checkedAt.isEmpty() ? "" : Labels.t("settings.peersCheckedAt", "검사 시각: ") + checkedAt;
                if (!probeErr.isEmpty()) {
                    statusTip = (statusTip.isEmpty() ? "" : statusTip + " · ") + probeErr;
                }
                if (!statusTip.isEmpty()) {
                    statusBadge.title = statusTip;
                }

                String pVer = str(p, "version");
                String pRel = str(p, "version_relation");
                if (pRel.isEmpty()) pRel = "unknown";
                String relLabel;
                if ("same".equals(pRel)) relLabel = Labels.t("settings.peersVerSame", "일치");
                else if ("newer".equals(pRel)) relLabel = Labels.t("settings.peersVerNewer", "신버전");
                else if ("older".equals(pRel)) relLabel = Labels.t("settings.peersVerOlder", "구버전");
                else if ("dev".equals(pRel)) relLabel = Labels.t("settings.peersVerDev", "개발빌드");
                else relLabel = Labels.t("settings.peersVerUnknown", "확인 불가");
                String verText = pVer.isEmpty() ? relLabel : (pVer + " · " + relLabel);
                HTMLElement verBadge = add(rowTitleGroup, "span", verText);
                verBadge.className = "peer-version-badge is-" + pRel;
                String commitSha = str(p, "commit_sha");
                if (!commitSha.isEmpty()) {
                    verBadge.title = "commit " + commitSha;
                }

                HTMLElement delBtn = add(rowHead, "md-text-button", Labels.t("settings.peersDeleteBtn", "연결 해제"));
                delBtn.className = "peer-delete-btn";
                delBtn.addEventListener("click", e -> Settings.currentGateway.deletePeer(pid, rj -> {
                    if (reloadRef[0] != null) reloadRef[0].run();
                }));

                if (!seatList.isEmpty()) {
                    HTMLElement pubRow = add(row, "div", "");
                    pubRow.className = "seat-remote-publish-bar";
                    add(pubRow, "span", Labels.t("settings.peersPublishLabel", "공개 에이전트 (기본 비공개)")).className = "seat-remote-publish-label";
                    HTMLElement chips = add(pubRow, "md-chip-set", "");
                    List<JSONValue> curPubs = values(p, "publish");
                    for (JSONValue sv : seatList) {
                        if (sv.isString() == null) continue;
                        String sid = sv.isString().stringValue();
                        boolean published = false;
                        for (JSONValue cpv : curPubs) {
                            JSONObject cp = cpv == null ? null : cpv.isObject();
                            if (cp != null && sid.equals(str(cp, "seat"))) { published = true; break; }
                        }
                        HTMLElement chip = add(chips, "md-filter-chip", "");
                        chip.setAttribute("label", sid);
                        if (published) chip.setAttribute("selected", "");
                        final boolean wasPub = published;
                        chip.addEventListener("click", e -> {
                            JSONObject bodyObj = new JSONObject();
                            JSONObject tog = new JSONObject();
                            tog.put("seat", new JSONString(sid));
                            tog.put("enabled", JSONBoolean.getInstance(!wasPub));
                            tog.put("handoff", JSONBoolean.getInstance(true));
                            bodyObj.put("toggle_seat", tog);
                            Settings.currentGateway.updatePeerPublish(pid, bodyObj.toString(), rj -> {
                                if (reloadRef[0] != null) reloadRef[0].run();
                            });
                        });
                    }
                }
            }
        }));
        reloadRef[0].run();
    }

    private static native void copyToClipboard(String text) /*-{
        if (!text) return;
        if ($wnd.navigator && $wnd.navigator.clipboard && $wnd.navigator.clipboard.writeText) {
            $wnd.navigator.clipboard.writeText(text)["catch"](function() {
                try {
                    var ta = $doc.createElement("textarea");
                    ta.value = text;
                    ta.style.position = "fixed";
                    ta.style.opacity = "0";
                    $doc.body.appendChild(ta);
                    ta.focus();
                    ta.select();
                    $doc.execCommand("copy");
                    $doc.body.removeChild(ta);
                } catch (e) {}
            });
            return;
        }
        try {
            var ta = $doc.createElement("textarea");
            ta.value = text;
            ta.style.position = "fixed";
            ta.style.opacity = "0";
            $doc.body.appendChild(ta);
            ta.focus();
            ta.select();
            $doc.execCommand("copy");
            $doc.body.removeChild(ta);
        } catch (e) {}
    }-*/;

    void renderClusterUpgradePanel() {
        HTMLElement section = add(root(), "section", "");
        section.className = "flow-panel cluster-upgrade-panel";
        section.id = "cluster-upgrade-panel";
        HTMLElement header = add(section, "header", "");
        header.className = "panel-head";
        HTMLElement titles = add(header, "div", "");
        add(titles, "p", "VERSION & UPDATES").className = "eyebrow";
        add(titles, "h3", Labels.t("settings.upgradeTitle", "버전 및 업데이트"));
        HTMLElement refreshBtn = add(header, "md-outlined-button", Labels.t("settings.upgradeRefreshBtn", "상태 새로고침"));
        refreshBtn.id = "upgrade-refresh-btn";
        add(section, "p", Labels.t("settings.upgradeSub", "공식 또는 사내 미러 릴리즈 피드에서 새 버전을 확인하고, 검증된 바이너리를 이 노드와 연결된 피어에 안전하게 적용합니다.")).className = "panel-sub";

        HTMLElement body = add(section, "div", "");
        body.className = "cluster-upgrade-body";

        SubscriptionBag upgradeBag = SubscriptionBag.forCurrentPage();
        Subject<Integer> upgradeReload$ = Subject.subject();
        Runnable[] reloadRef = new Runnable[]{() -> upgradeReload$.next(1)};
        final String[] lastCheckedVersion = new String[]{""};
        refreshBtn.addEventListener("click", e -> reloadRef[0].run());

        upgradeBag.add(upgradeReload$.switchMap(ignored -> RxHost.loadClusterUpgrade()).subscribe(json -> {
            body.innerHTML = "";
            JSONObject data = parse(json);
            String err = str(data, "error");
            if (!err.isEmpty()) {
                add(body, "p", err).className = "panel-sub";
                return;
            }

            // 1. Local & peer version summary
            JSONObject localVer = obj(data, "local_version");
            String lvStr = localVer != null ? str(localVer, "version") : "";
            String lvChan = localVer != null ? str(localVer, "release_channel") : "";
            boolean restartSupported = bool(data, "restart_supported");
            List<JSONValue> livePeers = values(data, "peers");
            int onlineCount = 0;
            int mismatchCount = 0;
            for (JSONValue pv : livePeers) {
                JSONObject po = pv == null ? null : pv.isObject();
                if (po == null) continue;
                if ("online".equals(str(po, "status"))) onlineCount++;
                String rel = str(po, "version_relation");
                if ("newer".equals(rel) || "older".equals(rel)) mismatchCount++;
            }

            HTMLElement summaryBox = add(body, "div", "");
            summaryBox.className = "upgrade-summary-bar";
            add(summaryBox, "span", Labels.t("settings.upgradeLocalVersion", "로컬 노드 버전: ") + (lvStr.isEmpty() ? "unknown" : lvStr)
                    + (lvChan.isEmpty() ? "" : " (" + lvChan + ")")).className = "upgrade-summary-pill";
            if (livePeers.isEmpty()) {
                add(summaryBox, "span", Labels.t("settings.upgradeStandaloneMode", "단독 노드 모드")).className = "upgrade-summary-pill";
            } else {
                add(summaryBox, "span", Labels.t("settings.upgradePeersOnline", "피어 연결: ") + onlineCount + " / " + livePeers.size()).className = "upgrade-summary-pill";
                if (mismatchCount > 0) {
                    add(summaryBox, "span", Labels.t("settings.upgradePeersMismatch", "버전 차이 피어: ") + mismatchCount).className = "upgrade-summary-pill is-warn";
                }
            }

            // 2. Configurable release feed URL
            HTMLElement feedBox = add(body, "div", "");
            feedBox.className = "peer-box upgrade-feed-box";
            HTMLElement feedInput = add(feedBox, "md-outlined-text-field", "");
            feedInput.id = "upgrade-feed-url";
            feedInput.setAttribute("label", Labels.t("settings.upgradeFeedUrlLabel", "릴리즈 확인 URL (공식 GitHub 또는 사내 미러)"));
            setFieldValue(feedInput, str(data, "release_feed_url"));

            HTMLElement feedActions = add(feedBox, "div", "");
            feedActions.className = "form-actions upgrade-actions-row";
            HTMLElement statusText = add(feedBox, "div", "");
            statusText.id = "upgrade-check-result";
            statusText.className = "upgrade-check-result";

            HTMLElement saveFeedBtn = add(feedActions, "md-outlined-button", Labels.t("settings.upgradeSaveFeedBtn", "피드 URL 저장"));
            saveFeedBtn.id = "upgrade-save-feed-btn";
            saveFeedBtn.addEventListener("click", e -> {
                JSONObject req = new JSONObject();
                req.put("release_feed_url", new JSONString(fieldValue(feedInput).trim()));
                Settings.currentGateway.updateClusterUpgradeConfig(req.toString(), resJson -> {
                    JSONObject res = parse(resJson);
                    if (bool(res, "saved")) {
                        statusText.textContent = Labels.t("settings.upgradeFeedSaved", "릴리즈 피드 URL을 저장했습니다: ") + str(res, "release_feed_url");
                    } else if (!str(res, "error").isEmpty()) {
                        statusText.textContent = str(res, "error");
                    }
                });
            });

            HTMLElement checkBtn = add(feedActions, "md-filled-tonal-button", Labels.t("settings.upgradeCheckBtn", "최신 버전 확인"));
            checkBtn.id = "upgrade-check-btn";

            HTMLElement triggerBtn = add(feedActions, "md-filled-button", Labels.t("settings.upgradeTriggerBtn", "업데이트 제안 발행"));
            triggerBtn.id = "upgrade-trigger-btn";

            checkBtn.addEventListener("click", e -> {
                statusText.textContent = Labels.t("settings.upgradeChecking", "릴리즈 피드에서 최신 버전을 확인하는 중…");
                JSONObject req = new JSONObject();
                String curUrl = fieldValue(feedInput).trim();
                if (!curUrl.isEmpty()) req.put("feed_url", new JSONString(curUrl));
                Settings.currentGateway.checkClusterUpgradeFeed(req.toString(), resJson -> {
                    JSONObject res = parse(resJson);
                    String rErr = str(res, "error");
                    if (!rErr.isEmpty()) {
                        statusText.textContent = rErr;
                        return;
                    }
                    String latest = str(res, "latest_verified");
                    boolean avail = bool(res, "update_available");
                    lastCheckedVersion[0] = latest;
                    if (latest.isEmpty()) {
                        statusText.textContent = Labels.t("settings.upgradeNoVerified", "검증된 공식 릴리즈를 찾지 못했습니다.");
                    } else if (avail) {
                        statusText.textContent = Labels.t("settings.upgradeAvailableMsg", "업데이트 가능: 최신 검증 버전 ") + latest;
                    } else {
                        statusText.textContent = Labels.t("settings.upgradeUpToDateMsg", "최신 상태입니다 (최신 검증 버전: ") + latest + ")";
                    }
                });
            });

            triggerBtn.addEventListener("click", e -> {
                JSONObject req = new JSONObject();
                if (!lastCheckedVersion[0].isEmpty()) {
                    req.put("version", new JSONString(lastCheckedVersion[0]));
                }
                String curUrl = fieldValue(feedInput).trim();
                if (!curUrl.isEmpty()) req.put("feed_url", new JSONString(curUrl));
                Settings.currentGateway.triggerClusterUpgrade(req.toString(), resJson -> {
                    JSONObject res = parse(resJson);
                    if (!str(res, "error").isEmpty()) {
                        statusText.textContent = str(res, "error");
                        return;
                    }
                    if (reloadRef[0] != null) reloadRef[0].run();
                });
            });

            // 3. Upgrade sessions & staging/fanout controls
            List<JSONValue> upgrades = values(data, "upgrades");
            HTMLElement upgList = add(body, "div", "");
            upgList.className = "peer-card-list";
            if (upgrades.isEmpty()) {
                add(upgList, "p", Labels.t("settings.upgradeEmpty", "진행 중이거나 기록된 업데이트가 없습니다.")).className = "panel-sub";
                return;
            }
            for (JSONValue uv : upgrades) {
                JSONObject u = uv == null ? null : uv.isObject();
                if (u == null) continue;
                String uid = str(u, "upgrade_id");
                String tVer = str(u, "version");
                if (tVer.isEmpty()) tVer = str(u, "target_version");
                String uState = str(u, "state");
                String sha = str(u, "sha256");
                if (sha.isEmpty()) sha = str(u, "artifact_sha256");
                String reason = str(u, "cancel_reason");
                boolean localApplied = bool(u, "local_applied");
                String localErr = str(u, "local_error");
                List<JSONValue> targets = values(u, "target_peers");
                JSONObject peerStatusesObj = obj(u, "peer_statuses");
                int ackCount = 0;
                if (peerStatusesObj != null) {
                    for (String pk : peerStatusesObj.keySet()) {
                        if ("applied".equals(str(peerStatusesObj, pk))) ackCount++;
                    }
                } else {
                    JSONObject acksObj = obj(u, "acked_peers");
                    ackCount = acksObj != null ? acksObj.keySet().size() : 0;
                }

                HTMLElement row = add(upgList, "div", "");
                row.className = "peer-card-row upgrade-session-row";
                HTMLElement rowHead = add(row, "div", "");
                rowHead.className = "peer-card-head";
                HTMLElement left = add(rowHead, "div", "");
                left.className = "peer-card-title-group";
                add(left, "strong", tVer.isEmpty() ? uid : (uid + " · " + tVer));
                HTMLElement stateBadge = add(left, "span", uState);
                stateBadge.className = "upgrade-state-badge is-" + uState;

                HTMLElement meta = add(row, "div", "");
                meta.className = "panel-sub";
                boolean localNeedsRestart = localApplied && !tVer.isEmpty() && !lvStr.isEmpty() && !tVer.equals(lvStr);
                String localLabel = localNeedsRestart
                        ? Labels.t("settings.upgradeLocalRestartRequired", "로컬 노드: 바이너리 교체 완료 (서비스 재시작 필요)")
                        : (localApplied
                                ? Labels.t("settings.upgradeLocalApplied", "로컬 노드: 적용 완료")
                                : (!localErr.isEmpty()
                                        ? Labels.t("settings.upgradeLocalError", "로컬 노드 오류: ") + localErr
                                        : Labels.t("settings.upgradeLocalPending", "로컬 노드: 미적용")));
                String metaTxt = localLabel;
                if (!targets.isEmpty()) {
                    metaTxt += " · " + Labels.t("settings.upgradeAckProgress", "피어 적용: ") + ackCount + " / " + targets.size();
                }
                if (!sha.isEmpty()) {
                    metaTxt += " · SHA-256: " + (sha.length() > 16 ? sha.substring(0, 16) + "…" : sha);
                }
                if (!reason.isEmpty()) {
                    metaTxt += " · " + reason;
                }
                meta.textContent = metaTxt;

                List<JSONValue> peerDetails = values(u, "peer_details");
                if (!peerDetails.isEmpty()) {
                    HTMLElement pdList = add(row, "div", "");
                    pdList.className = "upgrade-peer-details";
                    for (JSONValue pdv : peerDetails) {
                        JSONObject pd = pdv == null ? null : pdv.isObject();
                        if (pd == null) continue;
                        String pid = str(pd, "peer_id");
                        String pst = str(pd, "status");
                        String pver = str(pd, "current_version");
                        String pplat = str(pd, "platform");
                        String pdet = str(pd, "detail");
                        String stLabel;
                        switch (pst) {
                            case "applied":
                                stLabel = Labels.t("settings.upgradePeerApplied", "적용 완료");
                                break;
                            case "offline":
                                stLabel = Labels.t("settings.upgradePeerOffline", "오프라인");
                                break;
                            case "arch_mismatch":
                                stLabel = Labels.t("settings.upgradePeerArchMismatch", "OS/아키텍처 불일치");
                                break;
                            case "error":
                                stLabel = Labels.t("settings.upgradePeerError", "동기화 오류");
                                break;
                            default:
                                stLabel = Labels.t("settings.upgradePeerPending", "대기 중 (피어 auto_sync 또는 즉시 동기화 필요)");
                                break;
                        }
                        StringBuilder line = new StringBuilder();
                        line.append(pid).append(": ").append(stLabel);
                        if (!pver.isEmpty()) line.append(" (").append(pver).append(")");
                        if (!pplat.isEmpty()) line.append(" [").append(pplat).append("]");
                        if (!pdet.isEmpty()) line.append(" — ").append(pdet);
                        HTMLElement item = add(pdList, "div", line.toString());
                        item.className = "panel-sub upgrade-peer-detail is-" + pst;
                        item.setAttribute("data-upgrade-peer", pid);
                    }
                }

                boolean isStagedLike = "staged".equals(uState) || "rolling_out".equals(uState) || "ready".equals(uState);
                boolean isActionable = "pending_approval".equals(uState) || "staging".equals(uState) || isStagedLike;
                if (isActionable) {
                    HTMLElement actRow = add(rowHead, "div", "");
                    actRow.className = "upgrade-session-actions";
                    if ("pending_approval".equals(uState)) {
                        HTMLElement approveBtn = add(actRow, "md-filled-button", Labels.t("settings.upgradeApproveBtn", "승인 및 스테이징 시작"));
                        approveBtn.setAttribute("data-upgrade-action", "approve");
                        approveBtn.addEventListener("click", ev -> Settings.currentGateway.actClusterUpgrade(uid, "approve", rj -> {
                            if (reloadRef[0] != null) reloadRef[0].run();
                        }));
                    }
                    if (isStagedLike && !localApplied) {
                        String applyBtnLabel = restartSupported
                                ? Labels.t("settings.upgradeApplyLocalBtn", "이 노드에 지금 적용 및 재시작")
                                : Labels.t("settings.upgradeApplyLocalNoRestartBtn", "이 노드에 바이너리 적용");
                        HTMLElement applyLocalBtn = add(actRow, "md-filled-button", applyBtnLabel);
                        applyLocalBtn.setAttribute("data-upgrade-action", "apply-local");
                        applyLocalBtn.addEventListener("click", ev -> Settings.currentGateway.actClusterUpgrade(uid, "apply-local", rj -> {
                            JSONObject res = parse(rj);
                            String aErr = str(res, "error");
                            if (!aErr.isEmpty()) {
                                statusText.textContent = aErr;
                            } else if (bool(res, "restart_scheduled")) {
                                statusText.textContent = Labels.t("settings.upgradeLocalAppliedRestarting", "이 노드에 업데이트를 적용했습니다. 서비스를 재시작하는 중…");
                                DomGlobal.setTimeout(t -> {
                                    if (reloadRef[0] != null) reloadRef[0].run();
                                }, 2500);
                                DomGlobal.setTimeout(t -> {
                                    if (reloadRef[0] != null) reloadRef[0].run();
                                }, 6000);
                            } else {
                                statusText.textContent = Labels.t("settings.upgradeLocalAppliedRestartManual", "이 노드에 업데이트 바이너리를 적용했습니다. 새 버전을 반영하려면 서비스를 재시작하세요.");
                            }
                            if (reloadRef[0] != null) reloadRef[0].run();
                        }));
                    }
                    if (isStagedLike && !targets.isEmpty() && ackCount < targets.size()) {
                        HTMLElement syncPeersBtn = add(actRow, "md-filled-tonal-button", Labels.t("settings.upgradeSyncPeersBtn", "피어 즉시 동기화"));
                        syncPeersBtn.setAttribute("data-upgrade-action", "sync-peers");
                        syncPeersBtn.addEventListener("click", ev -> {
                            statusText.textContent = Labels.t("settings.upgradeSyncingPeers", "대상 피어에 즉시 업데이트 동기화를 요청하는 중…");
                            Settings.currentGateway.actClusterUpgrade(uid, "sync-peers", rj -> {
                                JSONObject res = parse(rj);
                                String sErr = str(res, "error");
                                if (!sErr.isEmpty()) {
                                    statusText.textContent = sErr;
                                } else {
                                    statusText.textContent = Labels.t("settings.upgradeSyncPeersDone", "피어 동기화 요청을 완료했습니다.");
                                }
                                if (reloadRef[0] != null) reloadRef[0].run();
                            });
                        });
                    }
                    HTMLElement cancelBtn = add(actRow, "md-text-button", Labels.t("settings.upgradeCancelBtn", "세션 취소"));
                    cancelBtn.setAttribute("data-upgrade-action", "cancel");
                    cancelBtn.addEventListener("click", ev -> Settings.currentGateway.actClusterUpgrade(uid, "cancel", rj -> {
                        if (reloadRef[0] != null) reloadRef[0].run();
                    }));
                }
            }
        }));
        reloadRef[0].run();
    }
}
