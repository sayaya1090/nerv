package dev.sayaya.nerv.releases;

import com.google.gwt.core.client.EntryPoint;
import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.bridge.Host;
import elemental2.dom.HTMLElement;
import static dev.sayaya.nerv.components.View.*;

public class Releases implements EntryPoint {
    public void onModuleLoad() { Host.register("releases",this::render); }

    private void render(String source,String detail) {
        JSONObject payload=parse(source);
        for(JSONValue value:values(payload,"releases")) {
            JSONObject row=value.isObject();
            JSONObject r=obj(row,"release"),ready=obj(row,"readiness");
            HTMLElement c=card(str(r,"release_id")+" / "+str(r,"version"),str(r,"title"),str(r,"state"));
            field(c,"배포 준비","true".equals(str(ready,"ready"))?"준비 완료":"대기");
            field(c,"검증 관문",str(ready,"milestones_passed")+" / "+str(ready,"milestones_total"));
            field(c,"릴리즈 일정",str(r,"release_date"));
            for(JSONValue item:values(ready,"blockers")) add(c,"blockquote",item.isString().stringValue());
        }
        if (root().childElementCount==0) empty(detail.isEmpty()?"등록된 릴리즈가 없습니다.":"이 구역에서 해당 항목을 찾을 수 없습니다.");
    }
}
