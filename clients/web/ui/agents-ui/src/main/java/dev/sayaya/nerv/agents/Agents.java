package dev.sayaya.nerv.agents;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import elemental2.dom.HTMLElement;
import static dev.sayaya.nerv.components.View.*;

public class Agents implements EntryPoint {
    public void onModuleLoad() { Host.register("agents",this::render); }

    private void render(String source,String detail) {
        JSONObject payload=parse(source);
        for(JSONValue value:values(payload,"agents")) {
            JSONObject row=value.isObject();
            HTMLElement c=card(str(row,"model_family"),str(row,"delegate"),str(row,"state"));
            field(c,"모델",str(row,"model"));field(c,"엔드포인트",str(row,"endpoint"));
            field(c,"작업 중인 케이스",str(row,"active_case_id"));field(c,"최근 오류",str(row,"last_error"));field(c,"복구 안내",str(row,"recovery_hint"));
        }
        if (root().childElementCount==0) empty(detail.isEmpty()?"보고된 에이전트가 없습니다.":"이 구역에서 해당 항목을 찾을 수 없습니다.");
    }
}
