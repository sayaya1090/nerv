package dev.sayaya.nerv.inbox;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import elemental2.dom.HTMLElement;
import static dev.sayaya.nerv.components.View.*;

public class Inbox implements EntryPoint {
    public void onModuleLoad() { Host.register("inbox",this::render); }

    private void render(String source,String detail) {
        JSONObject payload=parse(source);
        for(JSONValue value:values(payload,"items")) {
            JSONObject row=value.isObject();
            String id=str(row,"decision_id"), caseId=str(row,"case_id");
            HTMLElement c=card(caseId+" / "+id,str(row,"headline"),str(row,"kind"));
            field(c,"위험 등급",str(row,"risk_tier"));
            JSONObject review=obj(row,"declassify");
            boolean declass="declassify".equals(str(row,"kind"));
            boolean reviewable=review!=null && !str(review,"source_sha256").isEmpty() && !str(review,"public_payload_sha256").isEmpty();
            if(reviewable) {
                field(c,"원본",str(review,"source_uri"));
                field(c,"원본 SHA-256",str(review,"source_sha256"));
                field(c,"공개본 SHA-256",str(review,"public_payload_sha256"));
                field(c,"게시 위치",str(review,"target_public_uri"));
                add(c,"pre",str(review,"public_payload"));
            } else if(declass) {
                add(c,"p","검토할 공개본이 없습니다. 원본을 확인하고 반출을 다시 요청하세요.");
            }
            field(c,"영향",str(row,"blocking_impact"));
            field(c,"대상",str(row,"ref_id"));
            field(c,"검토 해시",str(row,"target_sha256"));
            for(JSONValue item:values(row,"tried_and_evidence")) add(c,"blockquote",item.isString().stringValue());
            String snapshot=str(payload,"snapshot_token");
            for(JSONValue item:values(row,"options")){
                JSONObject option=item.isObject();
                String key=str(option,"option_id"),label=str(option,"label");
                if(declass && !reviewable && (key.equals("approve_public") || key.equals("approve_declass"))) continue;
                HTMLElement choice=add(c,"section","");
                field(choice,"예상 결과",str(option,"expected_outcome"));
                field(choice,"위험",str(option,"risk"));
                action(choice,label,()->Host.resolve(caseId,id,key,label,snapshot),key.equals(str(row,"recommendation")));
            }
            HTMLElement controls=add(c,"footer","");
            for(JSONValue item:values(row,"system_actions")){
                String key=item.isString().stringValue();
                String label=key.equals("defer")?"결정 보류":key.equals("abort_case")?"케이스 중단":key;
                action(controls,label,()->Host.resolve(caseId,id,key,label,snapshot),false);
            }
        }
        if (root().childElementCount==0) empty(detail.isEmpty()?"대기 중인 결정이 없습니다.":"이 구역에서 해당 항목을 찾을 수 없습니다.");
    }
}
