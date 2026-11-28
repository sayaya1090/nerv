package dev.sayaya.nerv.hub;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import elemental2.dom.HTMLElement;
import static dev.sayaya.nerv.components.View.*;

public class Hub implements EntryPoint {
    public void onModuleLoad() { Host.register("hub",this::render); }

    private void render(String source,String detail) {
        JSONObject payload=parse(source);
        for(JSONValue value:values(payload,"artifacts")) {
            JSONObject row=value.isObject();
            HTMLElement c=card(str(row,"artifact_uri")+" @v"+str(row,"version"),str(row,"title"),str(row,"origin_zone"));
            field(c,"생성 좌석",str(row,"producer_seat"));
            field(c,"출처 케이스",str(row,"source_case_id"));
            field(c,"검증 상태","true".equals(str(row,"tainted"))?"정제 필요":"오염 신호 없음");
            if ("true".equals(str(row,"stale"))) field(c,"갱신 상태","재검토 필요");
            field(c,"SHA-256",str(row,"sha256"));
        }
        if (root().childElementCount==0) empty(detail.isEmpty()?"게시된 산출물이 없습니다.":"이 구역에서 해당 항목을 찾을 수 없습니다.");
    }
}
