import fs from "node:fs";
import path from "node:path";
import {fileURLToPath} from "node:url";

const root = fileURLToPath(new URL("../", import.meta.url));
const packs = {ko:{}, en:{}};
for (const dir of fs.readdirSync(root).sort()) {
  for (const locale of Object.keys(packs)) {
    const file = path.join(root,dir,"src/main/i18n/language."+locale+".json");
    if (fs.existsSync(file)) Object.assign(packs[locale], JSON.parse(fs.readFileSync(file)));
  }
}
const actions = {};
function add(id, path, selector, key) {
  if (actions[id] || !packs.ko[key] || !packs.en[key]) throw Error("Duplicate action or missing translation: "+id+" "+key);
  actions[id] = {path, selector, key, ko:packs.ko[key], en:packs.en[key]};
}
for (const [menu, route] of Object.entries({dashboard:"dashboard",inbox:"inbox",cases:"work",seats:"companions",releases:"releases",hub:"hub"}))
  add("menu."+menu, "/"+route, '[data-guide-menu="'+menu+'"]', "menu."+menu+".short");
add("menu.settings","/settings","#open-settings, #mobile-settings","menu.settings.short");
add("dashboard.workloads","/dashboard","#companion-workloads-panel [data-workload-title]","agents.workloadTitle");
add("dashboard.reorder","/dashboard","#workload-order-edit-btn","agents.workloadOrderEdit");
add("dashboard.resetOrder","/dashboard","#workload-order-reset-btn","agents.workloadOrderReset");
add("dock.companion","","#dock-seat","dock.selectSeat");
add("case.kanban","/work/cases",".kanban-board.case-board > .panel-head h3","cases.s003");
add("release.backmerge","/releases/{id}",".rel-backmerge-panel .rel-bm-heading","releases.bm.title");
add("inbox.drawer","","#inbox-drawer-toggle","shell.inboxDrawer.toggle");
for (const id of ["all","cases","routines","runs"])
  add("work."+id, id==="all"?"/work":"/work/"+id, '[data-work-tab="'+id+'"]',"work."+id);
for (const id of ["seats","agents","cost"])
  add("companions."+id, id==="seats"?"/companions":"/"+id, '#companion-subtabs [data-companion-tab="'+id+'"]',"shell.companionTabs."+id);
for (const tab of ["Activity","Memory","Work","Config","Cost"]) {
  const id=tab.toLowerCase();
  add("companion."+id, "/companions/{id}?tab="+id, '#seat-tab-'+id, "seats.hub.tab"+tab+"Short");
}
for (const field of ["instructions","responsibility"])
  add("companion."+field,"/companions/{id}/edit","md-outlined-text-field.seat-switch-"+field, field==="instructions"?"seats.instructions":"seats.responsibilityOpt");
for (const tab of ["Core","Resources","Cluster","Access"])
  add("settings."+tab.toLowerCase(),"/settings","#settings-tab-"+tab.toLowerCase(),"settings.tab"+tab+"Short");
add("settings.packages","/settings","#settings-capabilities-panel > section:first-child > h3","packageAdmin.title");

add("release.board","/releases","#rel-tab-board","releases.tab.board");
add("release.new","/releases","#rel-new-btn","releases.s057");
add("stage.list","/releases/stages","#rel-tab-projects","releases.tab.projects");
add("stage.new","/releases/stages","#proj-new-btn","releases.proj.new");
add("release.deploy","/releases/{id}",'[data-guide-action="release.deploy"]',"releases.deployStage");
add("release.request","/releases/{id}",".request-deploy-btn","releases.gateCta.requestBtn");

add("release.rerun","/releases/{id}",'[data-guide-action="release.rerun"]',"releases.rerunWorkflow");
add("case.create","/work/cases?create=1","#new-case-goal","cases.s193");
add("console.refresh","","#refresh","shell.refresh");
add("inbox.full","","#inbox-drawer-open-full","shell.inboxDrawer.openFull");
add("workspace.new","/workspaces/new",".provision-title-row h2","setup.workspaceTitle");
add("onboarding","/onboarding","#onboarding-page .onboarding-hero h2","onboarding.hero.title");
add("setup.initial","/setup",".provision-title-row h2","setup.initialTitle");

const output = path.resolve(root,"../../../docs/guide-actions.json");
const data = JSON.stringify(actions,null,2)+"\n";
if (process.argv.includes("--check")) {
  if (fs.readFileSync(output,"utf8")!==data) throw Error("Rebuild guide actions with assemble-assets.mjs");
} else fs.writeFileSync(output,data);
