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
