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
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLElement;

import java.util.ArrayList;
import java.util.List;

import static dev.sayaya.nerv.components.View.*;
import static dev.sayaya.nerv.settings.Settings.*;

final class SettingsAuthPanel {
    final Settings host;
    SettingsAuthPanel(Settings host) { this.host = host; }

    void renderMembershipForm(JSONObject payload) {
        HTMLElement card = add(root(), "section", "");
        card.className = "flow-panel access-panel";
        HTMLElement header = add(card, "header", "");
        header.className = "panel-head";
        HTMLElement titles = add(header, "div", "");
        add(titles, "p", "WORKSPACE ACCESS").className = "eyebrow";
        add(titles, "h3", str(payload, "workspace_id") + " - " + Labels.t("settings.wsMembersTitle", "구성원 및 역할"));
        HTMLElement form = add(card, "form", "");
        form.className = "user-form-grid";
        form.id = "workspace-membership";
        HTMLElement provider = add(form, "md-outlined-select", "");
        provider.id = "membership-provider";
        provider.setAttribute("label", Labels.t("auth.identity", "로그인 방식"));
        addMdOption(provider, "urn:nerv:local", Labels.t("auth.local", "로컬 계정"), true);
        String issuer = str(payload, "issuer");
        if (!issuer.isEmpty()) addMdOption(provider, issuer, "SSO", false);
        HTMLElement subj = add(form, "md-outlined-text-field", "");
        subj.id = "membership-subject";
        subj.setAttribute("label", Labels.t("auth.subject", "사용자 ID"));
        subj.setAttribute("placeholder", Labels.t("settings.userSubjPlaceholder", "예: alice@acme.example"));
        subj.setAttribute("required", "");
        HTMLElement role = add(form, "md-outlined-select", "");
        role.id = "membership-role";
        role.setAttribute("label", Labels.t("auth.role", "역할"));
        boolean firstRole = true;
        for (String key : new String[]{"viewer", "operator", "admin"}) {
            addMdOption(role, key, Labels.t("auth." + key, key), firstRole);
            firstRole = false;
        }
        addMdOption(role, "", Labels.t("auth.noAccess", "접근 없음"), false);
        HTMLElement status = add(form, "output", "");
        status.id = "membership-status";
        status.className = "panel-sub form-span-full";
        HTMLElement actions = add(form, "div", "");
        actions.className = "form-actions access-form-actions";
        HTMLElement submit = add(actions, "md-filled-button", Labels.t("auth.save", "권한 저장"));
        submit.setAttribute("type", "submit");
        Settings.currentGateway.manageUsers();
    }


    void renderAccessAndIdentityPanel() {
        HTMLElement access = add(root(), "section", "");
        access.className = "flow-panel access-panel";
        HTMLElement header = add(access, "header", "");
        header.className = "panel-head";
        HTMLElement accessTitles = add(header, "div", "");
        add(accessTitles, "p", "ACCESS & IDENTITY").className = "eyebrow";
        add(accessTitles, "h3", Labels.t("auth.access", "사용자 및 로그인"));
        HTMLElement headerRight = add(header, "div", "");
        headerRight.className = "access-head-actions";
        add(headerRight, "span", "").id = "user-issuer";
        actionWithIcon(headerRight, Labels.t("auth.users", "사용자 목록 새로고침"), Host::manageUsers, false, Icons.USERS, false).id = "manage-users";

        HTMLElement userList = add(access, "ul", "");
        userList.id = "user-list";

        HTMLElement recovery = add(access, "output", "");
        recovery.id = "recovery-output";
        recovery.className = "recovery-banner";

        HTMLElement form = add(access, "form", "");
        form.id = "user-form";
        form.className = "user-form-grid";

        HTMLElement typeSelect = add(form, "md-outlined-select", "");
        typeSelect.id = "user-type";
        typeSelect.setAttribute("label", Labels.t("auth.identity", "로그인 방식"));
        addMdOption(typeSelect, "local", Labels.t("auth.local", "로컬 계정"), true);
        addMdOption(typeSelect, "sso", "SSO", false);

        HTMLElement subjInput = add(form, "md-outlined-text-field", "");
        subjInput.id = "user-subject";
        subjInput.setAttribute("label", Labels.t("auth.subject", "사용자 ID"));
        subjInput.setAttribute("maxlength", "255");
        subjInput.setAttribute("placeholder", Labels.t("settings.userSubjPlaceholder", "예: alice@acme.example"));
        subjInput.setAttribute("required", "required");

        HTMLElement roleSelect = add(form, "md-outlined-select", "");
        roleSelect.id = "user-role";
        roleSelect.setAttribute("label", Labels.t("auth.role", "역할"));
        addMdOption(roleSelect, "member", Labels.t("auth.member", "워크스페이스 구성원"), true);
        addMdOption(roleSelect, "viewer", Labels.t("auth.viewer", "조회자"), false);
        addMdOption(roleSelect, "operator", Labels.t("auth.operator", "운영자"), false);
        addMdOption(roleSelect, "admin", Labels.t("auth.admin", "관리자"), false);

        HTMLElement scopeSelect = add(form, "md-outlined-select", "");
        scopeSelect.id = "user-scope";
        scopeSelect.setAttribute("label", Labels.t("auth.scope", "접근 범위"));
        addMdOption(scopeSelect, "open", "open", true);
        addMdOption(scopeSelect, "secure", "secure + open", false);

        HTMLElement workspaceRoles = add(form, "fieldset", "");
        workspaceRoles.id = "user-workspaces";
        add(workspaceRoles, "legend", Labels.t("auth.workspaceRoles", "워크스페이스별 역할"));
        add(workspaceRoles, "div", "");

        HTMLElement seatOwners = add(form, "fieldset", "");
        seatOwners.id = "seat-owners";
        add(seatOwners, "legend", Labels.t("auth.managedSeats", "원격 요청 승인 컴패니언"));
        add(seatOwners, "div", "");

        HTMLElement userErr = add(form, "p", "");
        userErr.id = "user-error";
        userErr.setAttribute("role", "alert");

        HTMLElement formActions = add(form, "div", "");
        formActions.className = "form-actions access-form-actions";
        HTMLElement saveBtn = add(formActions, "md-filled-button", Labels.t("auth.save", "권한 저장"));
        saveBtn.setAttribute("type", "submit");

        HTMLElement oidcPanel = add(access, "details", "");
        oidcPanel.id = "oidc-panel";
        oidcPanel.className = "rel-advanced oidc-inline-panel";
        HTMLElement oidcSum = add(oidcPanel, "summary", "");
        oidcSum.id = "configure-oidc";
        oidcSum.className = "rel-advanced-summary";
        Icons.inline(oidcSum, Icons.KEY);
        add(oidcSum, "span", Labels.t("auth.provider", "OIDC (SSO) 공급자 설정"));
        oidcPanel.addEventListener("toggle", evt -> {
            if (oidcPanel.hasAttribute("open")) Settings.currentGateway.configureOIDC();
        });

        HTMLElement oidcStatus = add(oidcPanel, "p", "");
        oidcStatus.id = "oidc-status";
        oidcStatus.className = "panel-sub";
        oidcStatus.setAttribute("role", "status");

        HTMLElement oidcForm = add(oidcPanel, "form", "");
        oidcForm.id = "oidc-form";
        oidcForm.className = "form-grid";
        HTMLElement oidcIssuer = add(oidcForm, "md-outlined-text-field", "");
        oidcIssuer.id = "oidc-issuer";
        oidcIssuer.className = "form-span-full";
        oidcIssuer.setAttribute("label", "Issuer URL");
        oidcIssuer.setAttribute("required", "required");

        HTMLElement oidcClient = add(oidcForm, "md-outlined-text-field", "");
        oidcClient.id = "oidc-client";
        oidcClient.setAttribute("label", "Client ID");
        oidcClient.setAttribute("required", "required");

        HTMLElement oidcCallback = add(oidcForm, "md-outlined-text-field", "");
        oidcCallback.id = "oidc-callback";
        oidcCallback.setAttribute("label", Labels.t("settings.oidcCallbackLabel", "Callback URL (선택 - 비워두면 자동 설정)"));

        HTMLElement oidcSecret = add(oidcForm, "md-outlined-text-field", "");
        oidcSecret.id = "oidc-secret";
        oidcSecret.className = "form-span-full";
        oidcSecret.setAttribute("label", "Client secret");
        oidcSecret.setAttribute("type", "password");
        oidcSecret.setAttribute("autocomplete", "new-password");

        HTMLElement keepLabel = add(oidcForm, "label", "");
        keepLabel.className = "dialog-check form-span-full";
        HTMLElement keepInput = add(keepLabel, "md-switch", "");
        keepInput.id = "keep-secret";
        add(keepLabel, "span", Labels.t("auth.keepSecret", "저장된 시크릿 유지"));

        HTMLElement oidcActions = add(oidcForm, "div", "");
        oidcActions.className = "form-actions form-span-full";
        HTMLElement oidcSave = add(oidcActions, "md-filled-button", Labels.t("auth.saveProvider", "공급자 저장"));
        oidcSave.id = "oidc-save";
        oidcSave.setAttribute("type", "submit");

        Settings.currentGateway.manageUsers();
    }

}
