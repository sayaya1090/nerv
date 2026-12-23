  async function configureOIDC() {
    const form=$("oidc-form"), panel=$("oidc-panel"), current=epoch;
    if(!form)return;
    if(panel)panel.open=true;
    if(!form.dataset.bound){
      form.dataset.bound="1";
      form.onsubmit=async e=>{
        e.preventDefault();
        const oidcStatus=$("oidc-status");
        if(oidcStatus)oidcStatus.classList.remove("is-error");
        try {
          await request("/api/settings/oidc",{method:"PUT",headers:{"Content-Type":"application/json"},body:JSON.stringify({
            issuer:$("oidc-issuer").value.trim(),client_id:$("oidc-client").value.trim(),
            callback:$("oidc-callback").value.trim() || (location.origin+BASE+"/auth/callback"),
            client_secret:$("oidc-secret").value,keep_secret:Boolean($("keep-secret").selected ?? $("keep-secret").checked)})});
          $("oidc-secret").value="";
          showToast(t("auth.savedProvider","공급자를 저장했습니다. 웹 서버 재시작 후 적용됩니다."));
        }catch(err){
          const msg=err?.message || String(err);
          if(oidcStatus){oidcStatus.textContent=msg;oidcStatus.classList.add("is-error");}
          showToast(msg);
        }
      };
    }
    try {
      const cfg=await request("/api/settings/oidc");
      if(current!==epoch || !$("oidc-issuer"))return;
      $("oidc-issuer").value=cfg.issuer||""; $("oidc-client").value=cfg.client_id||"";
      $("oidc-callback").value=cfg.callback||location.origin+BASE+"/auth/callback";
      $("oidc-secret").value="";
      const keepEl=$("keep-secret");
      if(keepEl){keepEl.selected=!!cfg.has_secret;keepEl.checked=!!cfg.has_secret;keepEl.disabled=!cfg.has_secret;}
      for(const id of ["oidc-issuer","oidc-client","oidc-callback","oidc-secret","oidc-save"]){
        const el=$(id); if(el)el.disabled=!!cfg.environment_managed;
      }
      if($("oidc-status")){
        $("oidc-status").classList.remove("is-error");
        $("oidc-status").textContent=cfg.environment_managed?t("auth.env","서버 환경변수에서 관리 중입니다."):t("auth.restart","저장 후 웹 서버를 재시작하면 적용됩니다.");
      }
    }catch(err){
      const msg=err?.message || String(err);
      if($("oidc-status")){$("oidc-status").textContent=msg;$("oidc-status").classList.add("is-error");}
      showToast(msg);
    }
  }
  function setupUserManagement() {
    let issuer="", seats=[], spaces=[];
    function workspaceOptions(selected={}) {
      const field=$("user-workspaces");
      if(!field)return;
      field.hidden=$("user-role")?.value!=="member";
      const box=field.querySelector("div");
      box.replaceChildren();
      for(const ws of spaces) {
        const select=document.createElement("md-outlined-select");
        select.className="user-workspace-role-select";
        select.setAttribute("label", ws.name);
        select.dataset.workspace=ws.workspace_id;
        const curVal=selected[ws.workspace_id]||"";
        const appendOpt=(val, lbl)=>{
          const opt=document.createElement("md-select-option");
          opt.setAttribute("value", val);
          if(val===curVal){opt.setAttribute("selected","");opt.selected=true;}
          const div=document.createElement("div");
          div.setAttribute("slot","headline");
          div.textContent=lbl;
          opt.append(div);
          select.append(opt);
        };
        appendOpt("", t("auth.noAccess","접근 없음"));
        for(const role of ["viewer","operator","admin"])appendOpt(role, t("auth."+role,role));
        select.value=curVal;
        box.append(select);
      }
    }
    function selectedRoles(){
      return Object.fromEntries(Array.from($("user-workspaces")?.querySelectorAll("md-outlined-select, select")||[])
        .filter(el=>el.value).map(el=>[el.dataset.workspace,el.value]));
    }
    function seatOptions(selected=[]) {
      const box=$("seat-owners")?.querySelector("div");
      const role=$("user-role"), scope=$("user-scope");
      if(!box || !role || !scope)return;
      box.replaceChildren();
      $("seat-owners").hidden=role.value==="viewer";
      const chipSet=document.createElement("md-chip-set");
      for(const seat of seats.filter(s=>scope.value==="secure"||s.zone==="open")){
        const chip=document.createElement("md-filter-chip");
        chip.setAttribute("label", seat.seat_id);
        chip.label=seat.seat_id;
        chip.dataset.seatId=seat.seat_id;
        chip.selected=selected.includes(seat.seat_id);
        chipSet.append(chip);
      }
      box.append(chipSet);
    }
    function selectedSeats(){
      return Array.from($("seat-owners")?.querySelectorAll("md-filter-chip")||[])
        .filter(el=>el.selected)
        .map(el=>el.dataset.seatId || el.label || el.getAttribute("label") || "")
        .filter(Boolean);
    }
    const setScope=()=>{
      const role=$("user-role"), scope=$("user-scope");
      if(!role || !scope)return;
      scope.disabled=role.value==="admin"; if(scope.disabled)scope.value="secure";
      seatOptions(selectedSeats());workspaceOptions(selectedRoles());
    };
    async function load() {
      const current=epoch;
      const list=$("user-list"), role=$("user-role"), scope=$("user-scope"), subject=$("user-subject"), type=$("user-type");
      const hasUserAdmin = Boolean(list && role && scope && subject && type);
      const edit=$("workspace-edit");
      if(!hasUserAdmin && !edit)return;
      const scopedWsId = ($("workspace-form")?.getAttribute("data-scoped-workspace-id") || "").trim();
      const [data,agents] = scopedWsId
        ? [await request("/api/workspace/config"), null]
        : await Promise.all([request("/api/users"),request("/api/seats?zone=secure")]);
      if(current!==epoch || (hasUserAdmin && !$("user-list")) || (!hasUserAdmin && !$("workspace-edit")))return;
      spaces=data.workspaces||[];
      if (hasUserAdmin) {
        const member=role.querySelector('[value="member"]');
        if(member){
          member.disabled=!spaces.length;
          for(const nodeRole of ["operator","viewer"])role.querySelector('[value="'+nodeRole+'"]').disabled=Boolean(spaces.length);
          if(!spaces.length && role.value==="member")role.value="viewer";
          if(spaces.length && ["viewer","operator"].includes(role.value))role.value="member";
        }
        workspaceOptions(selectedRoles());
      }
      issuer=data.issuer||""; seats=Object.values((scopedWsId ? data.seats : agents?.seats) || {});
      if(edit) {
        const previous = scopedWsId || edit.value;
        edit.replaceChildren(new Option(t("auth.newWorkspace","새 워크스페이스"),""),...spaces.map(ws=>new Option(ws.name,ws.workspace_id)));
        edit.value=previous;
        function populate(){
          const ws=spaces.find(ws=>ws.workspace_id===edit.value);
          $("workspace-id").value=ws?.workspace_id || "";
          $("workspace-id").readOnly=Boolean(ws);
          $("workspace-name").value=ws?.name || "";
          $("workspace-description").value=data.workspace_contexts?.[edit.value]?.description || "";
          function choices(id,ids,selected){
            const box=$(id)?.querySelector("div");
            if(!box)return;
            box.replaceChildren();
            if(!ids.length){
              const empty=document.createElement("span");
              empty.className="panel-sub";
              empty.textContent=t("auth.noneAvailable","선택 가능한 항목이 없습니다.");
              box.append(empty);
              return;
            }
            const chipSet=document.createElement("md-chip-set");
            for(const key of ids){
              const chip=document.createElement("md-filter-chip");
              chip.setAttribute("label", key);
              chip.label=key;
              chip.dataset.value=key;
              chip.selected=selected.includes(key);
              chipSet.append(chip);
            }
            box.append(chipSet);
          }
          choices("workspace-repos",data.repositories||[],ws?.repositories||[]);
          choices("workspace-seats",seats.map(st=>st.seat_id),ws?.seats||[]);
          choices("workspace-connectors",data.connectors||[],ws?.connectors||[]);
          const wsPeerCounts = data.workspace_peer_counts || {};
          const wsMetaRevs = data.workspace_meta_revisions || {};
          const activePeerCount = Number(wsPeerCounts[edit.value] || 0);
          const activeMetaRev = Number(wsMetaRevs[edit.value] || 0);
          const wsFormEl = $("workspace-form");
          if (wsFormEl) {
            wsFormEl.dataset.peerCount = String(activePeerCount);
            wsFormEl.dataset.sharedUnlockedWs = "";
            wsFormEl.querySelectorAll(".sync-scope-badge.is-shared").forEach(b => {
              b.title = activePeerCount > 0
                ? t("shell.cluster.scopeSharedHint", "페어링된 피어 {count}개와 동기화됨 (rev {rev})", {count: activePeerCount, rev: activeMetaRev})
                : t("shell.cluster.scopeSharedStandalone", "클러스터 합류 시 페어링된 피어 노드로 동기화되는 항목");
            });
            if (!wsFormEl.dataset.sharedConfirmBound) {
              wsFormEl.dataset.sharedConfirmBound = "1";
              wsFormEl.addEventListener("focusin", evt => {
                const target = evt && evt.target;
                if (!target || !target.closest) return;
                const sharedEl = target.closest("[data-cluster-shared='true']");
                if (!sharedEl) return;
                const curWsId = String($("workspace-id")?.value || edit.value || "").trim();
                const peersN = Number(wsFormEl.dataset.peerCount || 0);
                if (peersN <= 0 || !curWsId || wsFormEl.dataset.sharedUnlockedWs === curWsId || pending) return;
                if (typeof sharedEl.blur === "function") sharedEl.blur();
                pending = {
                  kind: "unlock_shared_workspace_edit",
                  onConfirm: () => {
                    wsFormEl.dataset.sharedUnlockedWs = curWsId;
                    if (typeof sharedEl.focus === "function") sharedEl.focus();
                  }
                };
                $("confirm-body").textContent = t(
                  "shell.confirm.shared_edit_body",
                  "이 항목은 클러스터에 연결된 다른 노드({count}개 피어)에도 함께 변경됩니다. 계속 편집하시겠습니까?",
                  {count: peersN}
                );
                openConfirm("shell.confirm.shared_edit_title", "클러스터 공유 설정 편집", "shell.apply.shared_edit", "편집 계속");
              }, true);
            }
          }
          if($("workspace-error"))$("workspace-error").textContent="";
          if(typeof resetFormDirtyBaseline === "function") resetFormDirtyBaseline($("workspace-form"));
        }
        edit.onchange=populate;
        populate();
        const isScopedWsForm = Boolean(($("workspace-form")?.getAttribute("data-scoped-workspace-id") || "").trim());
        if (!isScopedWsForm && !$("open-workspace-provision-btn") && $("workspace-form")) {
          const provBtn = document.createElement("md-filled-tonal-button");
          provBtn.id = "open-workspace-provision-btn";
          provBtn.className = "workspace-provision-btn";
          provBtn.type = "button";
          provBtn.textContent = t("setup.openWorkspaceWizard", "대화형 워크스페이스 프로비저닝");
          provBtn.onclick = () => {
            go("/workspaces/new");
          };
          const onboardBtn = document.createElement("md-outlined-button");
          onboardBtn.id = "open-onboarding-btn";
          onboardBtn.type = "button";
          onboardBtn.textContent = t("onboarding.reopenBtn", "시스템 소개 · 온보딩 보기");
          onboardBtn.onclick = () => {
            go("/onboarding");
          };
          const wsSection = $("workspace-form").closest(".workspace-config-panel") || $("workspace-form").parentElement;
          let headActions = $("workspace-head-actions") || wsSection?.querySelector(".panel-head .workspace-head-actions");
          const panelHead = wsSection?.querySelector(".panel-head");
          if (!headActions && panelHead) {
            headActions = document.createElement("div");
            headActions.id = "workspace-head-actions";
            headActions.className = "access-head-actions workspace-head-actions";
            panelHead.append(headActions);
          }
          if (headActions) {
            headActions.append(provBtn);
            headActions.append(onboardBtn);
          } else {
            const quickBar = document.createElement("div");
            quickBar.className = "form-actions settings-provision-bar";
            quickBar.append(provBtn, onboardBtn);
            wsSection?.insertBefore(quickBar, $("workspace-form"));
          }
        }
        $("workspace-form").onsubmit=async event=>{
          event.preventDefault();
          if($("workspace-error"))$("workspace-error").textContent="";
          const selected=id=>Array.from($(id)?.querySelectorAll("md-filter-chip")||[])
            .filter(el=>el.selected)
            .map(el=>el.dataset.value || el.label || el.getAttribute("label") || "")
            .filter(Boolean);
          const wsNameVal = $("workspace-name").value.trim();
          let wsIdVal = $("workspace-id").value.trim();
          if (!wsIdVal && wsNameVal) {
            const slug = wsNameVal.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "");
            wsIdVal = slug || ("ws-" + Date.now().toString(36).slice(-5));
            $("workspace-id").value = wsIdVal;
          }
          const pickedSeats = selected("workspace-seats");
          if (seats.length > 0 && pickedSeats.length === 0) {
            const msg = t("auth.workspaceSeatRequired","워크스페이스에서 사용할 컴패니언을 최소 1개 이상 선택해 주세요.");
            if($("workspace-error"))$("workspace-error").textContent=msg;
            showToast(msg);
            return;
          }
          try{
            await request("/api/workspaces",{method:"PUT",headers:{"Content-Type":"application/json"},body:JSON.stringify({
              workspace_id:wsIdVal,name:wsNameVal,description:$("workspace-description").value.trim(),
              repositories:selected("workspace-repos"),seats:pickedSeats,
              connectors:selected("workspace-connectors")
            })});
            showToast(t("auth.workspaceSaved","워크스페이스 구성을 저장했습니다."));
            await load();await refresh();
          }catch(err){
            const msg = err?.message || String(err);
            if($("workspace-error"))$("workspace-error").textContent=msg;
            showToast(msg);
          }
        };
      }
      if (!hasUserAdmin) return;
      const ssoOpt=type.querySelector('[value="sso"]');
      if(ssoOpt)ssoOpt.disabled=!issuer;
      if($("user-issuer"))$("user-issuer").textContent=issuer;
      seatOptions(selectedSeats());
      list.replaceChildren();
      for(const user of data.users || []) {
        const row=document.createElement("li"), local=user.issuer==="urn:nerv:local";
        function button(label,fn){
          const b=document.createElement("md-text-button");b.textContent=label;b.onclick=async()=>{
            try{await fn();}catch(err){
              const msg=err?.message || String(err);
              if($("user-error"))$("user-error").textContent=msg;
              showToast(msg);
            }
          };row.append(b);
        }
        button(user.subject+" · "+(local?t("auth.local","로컬 계정"):"SSO")+" · "+t("auth."+user.role,user.role)+" · "+user.scope,()=>{
          subject.value=user.subject;type.value=local?"local":"sso";role.value=user.role;scope.value=user.scope;setScope();workspaceOptions(user.workspace_roles||{});seatOptions(user.managed_seats||[]);
        });
        if(local)button(t("auth.issueCode","비밀번호 설정 코드 발급"),async()=>{
          const res=await request("/api/users/recovery",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(user)});
          if(current===epoch && $("recovery-output"))$("recovery-output").textContent=user.subject+" · "+t("auth.validCode","15분간 유효한 일회용 코드")+" · "+res.code;
        });
        button(t("auth.end","세션 종료"),()=>save(user,"POST"));
        button(t("auth.revoke","접근 회수"),()=>save(user,"DELETE"));
        list.append(row);
      }
    }
    async function save(user,method) {
      if($("user-error"))$("user-error").textContent="";
      if($("recovery-output"))$("recovery-output").textContent="";
      await request(method==="POST"?"/api/users/end-sessions":"/api/users",{method,headers:{"Content-Type":"application/json"},body:JSON.stringify(user)});
      if($("user-subject"))$("user-subject").value="";
      seatOptions();workspaceOptions();await load();
    }
    openUserManagement=async ()=>{
      const membership=$("workspace-membership");
      if(membership) {
        membership.onsubmit=async event=>{
          event.preventDefault();
          const output=$("membership-status");
          if(output)output.classList.remove("is-error");
          try {
            await request("/api/workspace/membership",{method:"PUT",headers:{"Content-Type":"application/json"},
              body:JSON.stringify({issuer:$("membership-provider").value,subject:$("membership-subject").value.trim(),role:$("membership-role").value})});
            if(output)output.textContent=t("auth.membershipSaved","역할을 저장했습니다.");
          }catch(err){
            const msg=err?.message || String(err);
            if(output){output.textContent=msg;output.classList.add("is-error");}
            showToast(msg);
          }
        };
      }
      const form=$("user-form"), role=$("user-role"), scope=$("user-scope"), subject=$("user-subject"), type=$("user-type");
      const hasUserForm = Boolean(form && role && scope && subject && type);
      const hasWorkspaceForm = Boolean($("workspace-form") && $("workspace-edit"));
      if(!hasUserForm && !hasWorkspaceForm)return;
      if(hasUserForm && !form.dataset.bound){
        form.dataset.bound="1";
        role.addEventListener("input", setScope);
        role.addEventListener("change", setScope);
        scope.addEventListener("input", setScope);
        scope.addEventListener("change", setScope);
        form.onsubmit=async e=>{
          e.preventDefault();
          try {await save({issuer:type.value==="local"?"urn:nerv:local":issuer,subject:subject.value.trim(),role:role.value,scope:scope.value,workspace_roles:role.value==="member"?selectedRoles():undefined,managed_seats:role.value==="viewer"?[]:selectedSeats()},"PUT");}
          catch(err){
            const msg=err?.message || String(err);
            if($("user-error"))$("user-error").textContent=msg;
            showToast(msg);
          }
        };
      }
      if($("user-error"))$("user-error").textContent="";
      try {await load();}catch(e){
        const errTarget = $("user-error") || $("workspace-error");
        if(errTarget)errTarget.textContent=e.message;
      }
    };
  }
