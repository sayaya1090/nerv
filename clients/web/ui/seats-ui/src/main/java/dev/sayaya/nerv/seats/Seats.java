package dev.sayaya.nerv.seats;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import elemental2.dom.HTMLElement;
import static dev.sayaya.nerv.components.View.*;

public class Seats implements EntryPoint {
    public void onModuleLoad() { Host.register("seats",this::render); }

    private void render(String source,String detail) {
        JSONObject payload=parse(source);
        for(JSONValue value:values(payload,"seats")) {
            JSONObject row=value.isObject();
            HTMLElement c=card(str(row,"archetype_id"),str(row,"seat_id"),str(row,"zone"));
            field(c,"대의원",str(row,"delegate"));field(c,"모델",str(row,"model"));
            field(c,"엔드포인트",str(row,"endpoint_profile"));field(c,"저장소",str(row,"repo_id"));
            for(JSONValue item:values(row,"allowed_namespaces")) field(c,"허용 범위",item.isString().stringValue());
        }
        if (root().childElementCount==0) empty(detail.isEmpty()?"배치된 좌석이 없습니다.":"이 구역에서 해당 항목을 찾을 수 없습니다.");
    }
}
