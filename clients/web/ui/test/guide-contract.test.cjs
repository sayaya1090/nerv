const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const {execFileSync} = require("node:child_process");
const root = path.join(__dirname,"..");
const read = f=>fs.readFileSync(path.join(root,f),"utf8");
const actions = require("../../../../docs/guide-actions.json");
test("generated guide covers every projected menu and both translation packs",()=>{
  execFileSync(process.execPath,["shell-ui/guide-actions.mjs","--check"],{cwd:root});
  const projection=read("../../../internal/adapter/web/projection_releases.go");
  const menus=[...projection.matchAll(/ID: "(\w+)", Title: "[^"]+", Path: "([^"]+)"/g)];
  assert.ok(menus.length>=8);
  for(const [,id,route] of menus)
    assert.equal((actions["menu."+id] || actions["companions."+id])?.path,route,id);
  const pairs=new Set();
  for(const [id,a] of Object.entries(actions)){
    assert.ok(a.ko && a.en && a.key && a.selector,id);
    assert.match(a.path,/^(?:|\/(?:work|workspaces|releases|companions|dashboard|inbox|onboarding|settings|setup|agents|hub|cost)(?:[/?].*)?)$/);
    const pair=a.path+" "+a.selector;
    assert.ok(!pairs.has(pair),pair);
    pairs.add(pair);
  }
});
test("guide anchors are unique in their defining templates",()=>{
  const html=read("shell-ui/src/main/webapp/index.html");
  const src=module=>fs.readdirSync(path.join(root,module+"-ui/src/main/java"),{recursive:true})
    .filter(f=>f.endsWith(".java")).map(f=>read(module+"-ui/src/main/java/"+f)).join("\n");
  const java=src("releases")+src("cases")+src("seats");
  for(const id of ["release.new","release.board","stage.list","stage.new","case.create"]){
    const marker='.id = "'+actions[id].selector.slice(1)+'"';
    assert.equal(java.split(marker).length,2,id);
  }
  for(const id of ["inbox.drawer","inbox.full","console.refresh"]){
    const marker='id="'+actions[id].selector.slice(1)+'"';
    assert.equal(html.split(marker).length,2,id);
  }
  for (const [attribute,count] of [["data-guide-release",2],["data-guide-stage",3],["data-guide-milestone",1],["data-guide-companion",1]])
    assert.equal(java.split('setAttribute("'+attribute+'",').length-1,count,attribute);
  for(const id of ["release.deploy","release.rerun"])
    assert.equal(java.split('setAttribute("data-guide-action", "'+id+'")').length,2,id);
  assert.ok(!java.includes('"releases.gate.deployStageShort"'));
  for(const id of ["companion.instructions","companion.responsibility"]){
    const marker='classList.add("'+actions[id].selector.split(".")[1]+'")';
    assert.equal(java.split(marker).length,2,id);
  }
  for(const a of Object.values(actions).filter(a=>/^(seats|cases|releases)\./.test(a.key)))
    assert.ok(java.includes('"'+a.key+'"'),a.key);
});
test("legacy shortcuts retain encoded IDs, query and hash",()=>{
  const js=read("shell-ui/src/main/webapp/js/05-core-routing-nav.js");
  const redirect=new Function("menus",js.match(/function resolveLegacyProjectsRedirect\(rawPath\) \{[\s\S]*?\n  \}/)[0]+";return resolveLegacyProjectsRedirect;")([]);
  assert.equal(redirect("/projects/UI%2FUX/edit?x=a%20b#anchor"),"/releases/stages/UI%2FUX?x=a%20b#anchor");
});

test("screen help follows console routes and both locale packs",()=>{
  const js=read("shell-ui/src/main/webapp/js/42-ui-guide.js");
  const build=js.match(/function buildScreenHelpTourSteps\(sectionId\)[\s\S]*?\n  \}/)[0];
  const tour=(id,route)=>new Function("appPath","id",build+";return buildScreenHelpTourSteps(id)")(()=>route,id);
  for(const lang of ["ko","en"]){
    const pack=JSON.parse(read("shell-ui/src/main/i18n/language."+lang+".json"));
    for(const [,key] of js.matchAll(/"(shell\.help\.[^"]+)"/g))
      assert.ok(pack[key]?.trim(),lang+" "+key);
    assert.ok(pack["shell.help.projects.overview"].includes(actions["stage.list"].path));
    assert.ok(pack["shell.help.common.dock"].includes(pack["dock.copyCode"]));
    for(const [key,id] of [["dashboard.workloads","dashboard.workloads"],["cases.kanban","case.kanban"],["releases.backmerge","release.backmerge"]])
      assert.ok(pack["shell.help."+key].includes(actions[id][lang]),lang+" "+key);
  }
  for(const [menu,route,key,selector] of [
    ["dashboard","/dashboard","dashboard.workloads","#companion-workloads-panel"],
    ["cases","/work/cases","cases.kanban",".kanban-board.case-board"],
    ["cases","/work/cases/C1","cases.wiki",".case-report-actions:has(.publish-wiki-report-btn)"],
    ["releases","/releases/R1","releases.backmerge",".rel-backmerge-panel"],
    ["releases","/releases/stages","projects.stages","#nerv-view .proj-manager"],
    ["releases","/releases/stages/prod","projects.stages","#nerv-view .proj-manager"],
    ["onboarding","/onboarding","onboarding.overview","#nerv-view"]
  ]) {
    const steps=tour(menu,route);
    assert.equal(steps[0].msgKey,"shell.help."+key.split(".")[0]+".overview");
    assert.equal(steps.find(s=>s.msgKey==="shell.help."+key)?.selector,selector);
  }
  assert.equal(tour("dashboard","/work/runs")[0].msgKey,"shell.help.dashboard.flow");
  assert.deepEqual(tour("unknown","/unknown"),[]);
});

test("guide actions use rendered workload, dock, kanban and back-merge anchors",()=>{
  const dash=read("shell-ui/src/main/webapp/js/16-dashboard.js");
  const shell=read("shell-ui/src/main/webapp/index.html");
  const java=(module,name)=>read(module+"-ui/src/main/java/dev/sayaya/nerv/"+module+"/"+name+".java");
  for(const id of ["dashboard.reorder","dashboard.resetOrder"]){
    assert.ok(dash.includes('.id = "'+actions[id].selector.slice(1)+'"'));
    assert.ok(dash.includes('"'+actions[id].key+'"'));
  }
  assert.ok(dash.includes('sec.id = "companion-workloads-panel"') && dash.includes('setAttribute("data-workload-title"'));
  assert.ok(shell.includes('id="'+actions["dock.companion"].selector.slice(1)+'"'));
  assert.ok(java("cases","Cases").includes('"case-board"'));
  assert.ok(java("cases","CaseDetailOverviewTab").includes('"publish-wiki-report-btn"'));
  assert.ok(java("releases","ReleaseBackmergePanel").includes('"rel-bm-heading"'));
  assert.ok(java("releases","ReleaseDetailCard").includes('c.setAttribute("data-guide-release", relId)'));
});

test("package guide targets the scoped administrator heading", () => {
  const action = actions["settings.packages"];
  assert.equal(action.path, "/settings");
  assert.equal(action.selector, "#settings-capabilities-panel > section:first-child > h3");
  const settings = read("settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java");
  assert.match(settings, /section.id = "settings-capabilities-panel"/);
  assert.match(settings, /canManage && "secure".equals\(zoneStr\)[\s\S]*?add\(section, "section", ""\)[\s\S]*?mountPackages/);
  const panel = read("shell-ui/src/main/webapp/js/20d-package-management.js");
  assert.ok(panel.includes('el("h3", label("title")') && panel.includes("root.append(heading)"));
});
