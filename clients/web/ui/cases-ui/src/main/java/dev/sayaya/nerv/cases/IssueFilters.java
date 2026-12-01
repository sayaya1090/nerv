package dev.sayaya.nerv.cases;

import com.google.gwt.json.client.JSONObject;
import com.google.gwt.json.client.JSONValue;
import dev.sayaya.nerv.components.Labels;
import elemental2.core.JsDate;
import elemental2.dom.DomGlobal;
import elemental2.dom.HTMLElement;
import elemental2.dom.HTMLInputElement;
import java.util.*;
import static dev.sayaya.nerv.components.View.*;

final class IssueFilters {
    private static final String[] GROUPS = {"handling","source_repo","target_repos","features","error_codes","attachments","labels","source_connector"};
    private final Map<String, Set<String>> selected = new LinkedHashMap<>();
    private boolean oldestFirst;

    private static String label(String key) {
        return Labels.t("cases.issueTag." + key, key);
    }
    private static List<String> tags(JSONObject issue, String group) {
        JSONObject tags = obj(issue, "tags");
        List<String> result = new ArrayList<>();
        if ("handling".equals(group)) {
            String value = str(issue,"handling_override");
            if(value.isEmpty())value=str(tags,group);
            result.add(value.isEmpty() ? "unclassified" : value);
        } else if (group.startsWith("source_")) {
            String value = str(issue,group);
            if (!value.isEmpty()) result.add(value);
        } else if(tags != null) {
            for(JSONValue value : values(tags,group)) if(value.isString()!=null) result.add(value.isString().stringValue());
        }
        return result;
    }
    private static String display(String group,String value) {
        return "handling".equals(group) || "attachments".equals(group) ? label(value) : value;
    }
    private static String timestamp(JSONObject issue) {
        String source = str(issue,"source_created_at");
        return source.isEmpty() ? str(issue,"created_at") : source;
    }
    private int compare(JSONObject a,JSONObject b) {
        double x=JsDate.parse(timestamp(a)), y=JsDate.parse(timestamp(b));
        if(Double.isNaN(x)!=Double.isNaN(y)) return Double.isNaN(x)?1:-1;
        if(x<y)return oldestFirst?-1:1;
        if(x>y)return oldestFirst?1:-1;
        return str(a,"issue_id").compareTo(str(b,"issue_id"));
    }
    private boolean matches(JSONObject issue) {
        for(String group:GROUPS){
            Set<String> wanted=selected.get(group);
            if(wanted!=null && !wanted.isEmpty() && Collections.disjoint(wanted,tags(issue,group)))return false;
        }
        return true;
    }
    boolean active() {
        for(Set<String> values:selected.values())if(!values.isEmpty())return true;
        return false;
    }
    void bind(HTMLElement controls,HTMLElement list,List<JSONObject> issues,Map<String,HTMLElement> rows,Set<String> checked) {
        Map<String,Map<String,HTMLInputElement>> inputs=new HashMap<>();
        HTMLElement sort=add(controls,"md-outlined-select","");
        sort.setAttribute("label",label("sort"));
        Cases.appendSelectOption(sort,"new",label("newest"),!oldestFirst);
        Cases.appendSelectOption(sort,"old",label("oldest"),oldestFirst);
        HTMLElement filters=add(controls,"details","");
        add(filters,"summary",label("filters"));
        HTMLElement count=add(controls,"small","");
        Runnable apply=()->{
            issues.sort(this::compare);
            int visible=0;
            for(JSONObject issue:issues){
                String id=str(issue,"issue_id");
                HTMLElement row=rows.get(id);
                boolean show=matches(issue);
                row.style.display=show?"":"none";
                if(show)visible++;
                else if(checked.remove(id)){
                    HTMLInputElement box=(HTMLInputElement)row.querySelector(".issue-triage-cb");box.checked=false;
                }
                list.appendChild(row);
            }
            count.textContent=visible+" / "+issues.size();
        };
        sort.addEventListener("change",e->{oldestFirst="old".equals(fieldValue(sort));apply.run();});
        for(String group:GROUPS){
            Set<String> choices=new TreeSet<>();
            for(JSONObject issue:issues)choices.addAll(tags(issue,group));
            Set<String> wanted=selected.computeIfAbsent(group,k->new LinkedHashSet<>());
            wanted.retainAll(choices);
            if(choices.isEmpty())continue;
            Map<String,HTMLInputElement> boxes=new HashMap<>();inputs.put(group,boxes);
            HTMLElement section=add(filters,"fieldset","");
            add(section,"legend",label(group));
            for(String choice:choices){
                HTMLElement text=add(section,"label","");
                HTMLInputElement box=(HTMLInputElement)DomGlobal.document.createElement("input");
                box.type="checkbox";box.checked=wanted.contains(choice);text.appendChild(box);
                add(text,"span",display(group,choice));boxes.put(choice,box);
                box.addEventListener("change",evt->{if(box.checked)wanted.add(choice);else wanted.remove(choice);apply.run();});
            }
        }
        for(JSONObject issue:issues){
            HTMLElement row=rows.get(str(issue,"issue_id"));
            HTMLElement meta=(HTMLElement)row.querySelector(".issue-triage-head");
            String stamp=timestamp(issue);
            if(!Double.isNaN(JsDate.parse(stamp))){
                boolean imported=str(issue,"source_created_at").isEmpty() && !str(issue,"external_ref").isEmpty();
                HTMLElement time=add(meta,"time",label(imported?"imported":"posted")+" "+new JsDate(stamp).toLocaleString());
                time.setAttribute("datetime",stamp);
            }
            HTMLElement chips=add(meta,"div","");chips.className="issue-tags";
            for(String group:GROUPS)for(String value:tags(issue,group)){
                HTMLElement chip=add(chips,"button",display(group,value));
                chip.setAttribute("type","button");chip.title=label(group);
                chip.addEventListener("click",evt->{HTMLInputElement box=inputs.get(group).get(value);box.click();});
            }
        }
        apply.run();
    }
}
