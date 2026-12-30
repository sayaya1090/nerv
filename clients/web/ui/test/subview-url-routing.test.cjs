const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { readModuleJava } = require("./_java_module_reader.cjs");

const uiRoot = path.resolve(__dirname, "..");
const read = (rel) => fs.readFileSync(path.join(uiRoot, rel), "utf8");

test("CASE-NERV-304: shell-ui menuPath, detailOf, syncURL, and NervConsole bridge support all subview routes", () => {
  const routingJs = read("shell-ui/src/main/webapp/js/05-core-routing-nav.js") + "\n" + read("shell-ui/src/main/webapp/js/06-mobile-context-and-workspace.js") + "\n" + read("shell-ui/src/main/webapp/js/08-confirm-and-toast.js") + "\n" + read("shell-ui/src/main/webapp/js/09-manager-actions.js");
  const bootJs = read("shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js");
  const hostJava = read("nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java");

  assert.match(routingJs, /\(m\.id === "hub" && path\.startsWith\("\/hub\/"\)\)/);
  assert.match(routingJs, /\(m\.id === "projects" && path\.startsWith\("\/projects\/"\)\)/);
  assert.match(routingJs, /function detailOf\(menuId, curAppPath\)/);
  assert.match(routingJs, /if \(menuId === "hub" && curAppPath\.startsWith\("\/hub\/"\)\)/);
  assert.match(routingJs, /if \(menuId === "projects" && curAppPath\.startsWith\("\/projects\/"\)\)/);
  assert.match(routingJs, /function syncURL\(path, replace = false\)/);
  assert.match(routingJs, /history\.pushState\(null, "", next\)/);
  assert.match(routingJs, /history\.replaceState\(null, "", next\)/);
  assert.match(routingJs, /mountedRoute = routeIdentity\(menu\.id, nextDetail\)/);
  assert.match(routingJs, /const routeKey = routeIdentity\(menu\.id, detail\)/);
  assert.match(routingJs, /function resolveLegacyProjectsRedirect\(rawPath\)/);
  assert.doesNotMatch(routingJs, /register\("projects",/);

  assert.match(bootJs, /window\.addEventListener\("popstate"/);
  assert.match(bootJs, /start, go, syncURL,/);
  assert.match(hostJava, /public static native void syncURL\(String path, boolean replace\);/);
});

test("CASE-NERV-304: Hub.java syncs /hub/{ref} (?v={version}) and restores on popstate", () => {
  const hubJava = readModuleJava(uiRoot, "hub-ui/src/main/java/dev/sayaya/nerv/hub/Hub.java");

  assert.match(hubJava, /(?:private )?static String hubDocUrl\(String uri, String ver, boolean isLatest\)/);
  assert.match(hubJava, /"\/hub\/" \+ URL\.encodePathSegment\(uri\)/);
  assert.match(hubJava, /"\?v=" \+ URL\.encodeQueryString\(ver\)/);
  assert.match(hubJava, /String routeVer = readQueryParam\("v"\)/);
  assert.match(hubJava, /(?:Host|gateway)\.syncURL\(hubDocUrlForKey\(/);
  assert.match(hubJava, /(?:Host|gateway)\.syncURL\("\/hub", false\)/);
});

test("CASE-NERV-304: Seats.java and switchSeat sync /companions/{seatID}/edit and return to /companions/{seatID}", () => {
  const seatsJava = readModuleJava(uiRoot, "seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java");
  const wsJs = read("shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js");

  assert.match(seatsJava, /if \(seatDetail\.endsWith\("\/edit"\)\)/);
  assert.match(seatsJava, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.go\("\/companions\/" \+ com\.google\.gwt\.http\.client\.URL\.encodePathSegment\(seatId\) \+ "\/edit"\)/);
  assert.match(seatsJava, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.syncURL\(box\.open \? \(seatBaseUrl \+ "\/edit"\) : seatBaseUrl, false\)/);
  assert.match(seatsJava, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.syncURL\(seatBaseUrl, false\)/);
  assert.ok(wsJs.includes('const detail = "/companions/" + encodeURIComponent(seatId)'));
  assert.ok(wsJs.includes('appPath() === detail + "/edit"'));
  assert.ok(wsJs.includes('syncURL(detail, true)'));
  assert.ok(wsJs.includes('display_name: displayName'));
  assert.doesNotMatch(wsJs, /new_seat_id:|renamed_from/);
});

test("CASE-NERV-304 / CASE-NERV-854: Deploy stages editor lives under /releases/stages and legacy /projects/* redirects cleanly", () => {
  const relProjects = readModuleJava(uiRoot, "releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseProjects.java");
  assert.match(relProjects, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.go\("\/releases\/stages\/new"\)/);
  assert.match(relProjects, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.go\("\/releases\/stages\/" \+ URL\.encodePathSegment\(pid\)\)/);
  assert.match(relProjects, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.go\("\/releases\/stages"\)/);
  assert.equal(fs.existsSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/10-workspace-projects.js")), false);
});

test("CASE-NERV-304: Cases.java syncs /cases/{caseID}?tab=... and normalizes plan/advanced aliases", () => {
  const casesJava = readModuleJava(uiRoot, "cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java");

  assert.match(casesJava, /private static String normalizeCaseTab\(String raw\)/);
  assert.match(casesJava, /"resources"\.equals\(key\) \|\| "plan"\.equals\(key\) \|\| "advanced"\.equals\(key\)/);
  assert.match(casesJava, /private static String readCaseTabQueryParam\(\)/);
  assert.match(casesJava, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.syncURL\("(?:\/work)?\/cases\/" \+ URL\.encodePathSegment\(id\) \+ "\?tab=" \+ selected, false\)/);
});

test("CASE-NERV-304: Releases.java & MilestoneDetailModal.java sync /releases/{releaseID}?milestone={milestoneID} and restore on popstate", () => {
  const releasesJava = readModuleJava(uiRoot, "releases-ui/src/main/java/dev/sayaya/nerv/releases/Releases.java");
  const modalJava = read("releases-ui/src/main/java/dev/sayaya/nerv/releases/MilestoneDetailModal.java");

  assert.match(modalJava, /static void closeModalSilently\(\)/);
  assert.match(modalJava, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.syncURL\("\/releases\/" \+ URL\.encodePathSegment\(relId\) \+ "\?milestone=" \+ URL\.encodeQueryString\(msId\), false\)/);
  assert.match(modalJava, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.syncURL\("\/releases\/" \+ URL\.encodePathSegment\(relId\), false\)/);
  assert.match(releasesJava, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.onPageCleanup\(MilestoneDetailModal::closeModalSilently\)/);
  assert.match(releasesJava, /syncMilestoneModalFromUrl\(trimmedDetail, releases, workspaceTests\)/);
  assert.match(releasesJava, /readQueryParam\("milestone"\)/);
  assert.match(releasesJava, /objects\(rel, "test_schedule"\)/);
  assert.match(releasesJava, /openMilestoneDetailModal\(relId, msId, stageId, rel, m, badge, tone, modalEditable, false\)/);
});

test("CASE-NERV-304: behavioral history push/popstate simulation for menuPath, detailOf, and syncURL", () => {
  const routingJs = read("shell-ui/src/main/webapp/js/05-core-routing-nav.js") + "\n" + read("shell-ui/src/main/webapp/js/06-mobile-context-and-workspace.js") + "\n" + read("shell-ui/src/main/webapp/js/08-confirm-and-toast.js") + "\n" + read("shell-ui/src/main/webapp/js/09-manager-actions.js");
  // Extract pure helper implementations from 05-core-routing-nav.js to verify runtime behavior directly.
  const buildMatch = routingJs.match(/function buildAppURL\(path, ws = workspaceID\) \{[\s\S]*?\n  \}/);
  const safeDecodeMatch = routingJs.match(/function safeDecodeURIComponent\(value\) \{[\s\S]*?\n  \}/);
  const detailOfMatch = routingJs.match(/function detailOf\(menuId, curAppPath\) \{[\s\S]*?\n  \}/);
  assert.ok(buildMatch && safeDecodeMatch && detailOfMatch, "expected routing helpers in 05-core-routing-nav.js");

  const canonical = read("shell-ui/src/main/webapp/js/16-work.js").match(/function canonicalWorkPath[\s\S]*?\n  \}/)[0];
  const harness = new Function(
    "BASE",
    "workspaceID",
    `const location = {origin:"https://example.test"};
${canonical}
${buildMatch[0]}\n${safeDecodeMatch[0]}\n${detailOfMatch[0]}\nreturn { buildAppURL, detailOf };`
  )("/nerv", "ws-1");

  assert.equal(harness.buildAppURL("/hub/docs%2Fguide.md?v=2"), "/nerv/hub/docs%2Fguide.md?v=2&ws=ws-1");
  assert.equal(harness.buildAppURL("/companions/agy/edit"), "/nerv/companions/agy/edit?ws=ws-1");
  assert.equal(harness.buildAppURL("/seats/agy/edit"), "/nerv/seats/agy/edit?ws=ws-1");
  assert.equal(harness.buildAppURL("/projects/new"), "/nerv/projects/new?ws=ws-1");
  assert.equal(harness.buildAppURL("/projects/proj-1/edit"), "/nerv/projects/proj-1/edit?ws=ws-1");
  assert.equal(harness.buildAppURL("/cases?q=abc#top"), "/nerv/work/cases?q=abc&ws=ws-1#top");
  assert.equal(harness.buildAppURL("/routines?q=abc"), "/nerv/work/runs?q=abc&type=routine&ws=ws-1");
  assert.equal(harness.buildAppURL("/routines/daily"), "/nerv/work/routines/daily?ws=ws-1");
  assert.equal(harness.buildAppURL("/routines/daily?run=RRUN-1&status=ok"), "/nerv/work/runs/RRUN-1?status=ok&ws=ws-1");
  assert.equal(harness.buildAppURL("/companions/a?tab=routines"), "/nerv/companions/a?tab=work&view=routines&ws=ws-1");
  assert.equal(harness.buildAppURL("/cases/CASE-1?tab=runs"), "/nerv/work/cases/CASE-1?tab=runs&ws=ws-1");
  assert.equal(harness.buildAppURL("/releases/REL-1?milestone=ms-1"), "/nerv/releases/REL-1?milestone=ms-1&ws=ws-1");

  assert.equal(harness.detailOf("hub", "/hub/docs%2Fguide.md"), "docs/guide.md");
  assert.equal(harness.detailOf("hub", "/hub"), "");
  assert.equal(harness.detailOf("seats", "/companions/Gemini%204/edit"), "Gemini 4/edit");
  assert.equal(harness.detailOf("seats", "/seats/Gemini%204/edit"), "Gemini 4/edit");
  assert.equal(harness.detailOf("projects", "/projects/new"), "new");
  assert.equal(harness.detailOf("projects", "/projects/proj-1/edit"), "proj-1/edit");
  assert.equal(harness.detailOf("cases", "/work/cases/CASE-1"), "CASE-1");
  assert.equal(harness.detailOf("releases", "/releases/REL-1"), "REL-1");

  // CASE-284 / CASE-285 / CASE-NERV-381 / CASE-NERV-1276: rail menu filter must retain {id: "seats", path: "/companions"} via declarative registry
  const registryJs = read("shell-ui/src/main/webapp/js/01b-ui-extension-registry.js");
  assert.match(routingJs, /NervExtensionRegistry\.filterAcceptedServerMenus\(/);
  assert.match(registryJs, /id:\s*"seats"[\s\S]*?acceptedPaths:\s*\["\/companions",\s*"\/seats"\]/);
  const demoSmoke = read("demo/demo-smoke.cjs");
  assert.match(demoSmoke, /href="\$\{base\}\/companions"/);
  assert.doesNotMatch(demoSmoke, /href="\$\{base\}\/seats"/);
});

test("CASE-NERV-401: workspace switch resets /companions/* and /seats/* detail paths and refreshes workspace-scoped companions", () => {
  const routingJs = read("shell-ui/src/main/webapp/js/05-core-routing-nav.js") + "\n" + read("shell-ui/src/main/webapp/js/06-mobile-context-and-workspace.js") + "\n" + read("shell-ui/src/main/webapp/js/08-confirm-and-toast.js") + "\n" + read("shell-ui/src/main/webapp/js/09-manager-actions.js");
  const seatsJava = readModuleJava(uiRoot, "seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java");

  const resetMatch = routingJs.match(/function workspaceSwitchResetPath\(curPath = appPath\(\)\) \{[\s\S]*?\n  \}/);
  assert.ok(resetMatch, "expected workspaceSwitchResetPath helper in 05-core-routing-nav.js");
  const workspaceSwitchResetPath = new Function(
    "appPath",
    `${resetMatch[0]}\nreturn workspaceSwitchResetPath;`
  )(() => "/");

  assert.equal(workspaceSwitchResetPath("/companions/backend-dev"), "/companions");
  assert.equal(workspaceSwitchResetPath("/companions/backend-dev/edit"), "/companions");
  assert.equal(workspaceSwitchResetPath("/seats/backend-dev"), "/companions");
  assert.equal(workspaceSwitchResetPath("/companions"), null);
  assert.equal(workspaceSwitchResetPath("/cases/CASE-1"), "/cases");
  assert.equal(workspaceSwitchResetPath("/releases/REL-1"), "/releases");
  assert.equal(workspaceSwitchResetPath("/projects/proj-1/edit"), "/projects");
  assert.equal(workspaceSwitchResetPath("/hub/docs%2Freadme.md"), "/hub");

  assert.match(routingJs, /const nextPath = workspaceSwitchResetPath\(appPath\(\)\);/);
  assert.match(routingJs, /const wsQuery = workspaceID \? "&workspace_id=" \+ encodeURIComponent\(workspaceID\) : "";/);
  assert.match(routingJs, /const sameRoute = mountedRoute === routeKey && mountedWorkspace === workspaceID;/);

  assert.match(seatsJava, /String scopeKey = str\(payload, "zone"\) \+ "\|" \+ str\(payload, "workspace_id"\);/);
  assert.match(seatsJava, /if \(!scopeKey\.equals\(lastScopeKey\)\)/);
  assert.match(seatsJava, /panel\("seat\/" \+ seatId,[\s\S]*?scopeKey,/);
  assert.match(seatsJava, /panel\("provision",[\s\S]*?"workspace_id"/);
});

test("CASE-NERV-578: Releases.java syncs /releases/{releaseId} deep link to graph selection and reveals archived release", () => {
  const releasesJava = read("releases-ui/src/main/java/dev/sayaya/nerv/releases/Releases.java");
  const idxSync = releasesJava.indexOf("syncGraphSelectionFromUrl(trimmedDetail, releases);");
  const idxGraph = releasesJava.indexOf("pipelineGraph.renderReleaseGraph(");
  assert.ok(idxSync > 0 && idxGraph > 0 && idxSync < idxGraph,
    "syncGraphSelectionFromUrl must run before pipelineGraph.renderReleaseGraph");
  assert.match(releasesJava, /handledDeepLinkReleaseId = routeRelId;/);
  assert.match(releasesJava, /selectedGraphReleaseId = relId;/);
  assert.match(releasesJava, /showArchivedReleases = loadArchivedReleases\(\)\.contains\(relId\);/);
  assert.match(releasesJava, /selectedGraphStage = stageId\.isEmpty\(\) \? "__unassigned__" : stageId;/);
});

test("CASE-NERV-846: legacy /projects/* routes redirect to /releases/stages/*, guide fill preserves stage edit route, and milestone cards expose data-* attributes", () => {
  const routingJs = read("shell-ui/src/main/webapp/js/05-core-routing-nav.js");
  const guideJs = read("shell-ui/src/main/webapp/js/42-ui-guide.js");
  const stageFormJava = read("releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseStageForm.java") + "\n" + read("releases-ui/src/main/java/dev/sayaya/nerv/releases/StageMilestoneEditor.java");

  const fnMatch = routingJs.match(/function resolveLegacyProjectsRedirect\(rawPath\) \{[\s\S]*?\n  \}/);
  assert.ok(fnMatch, "resolveLegacyProjectsRedirect must exist in 05-core-routing-nav.js");
  const withoutProjectsMenu = new Function("menus", `${fnMatch[0]}\nreturn resolveLegacyProjectsRedirect;`)([{id: "releases", path: "/releases"}]);
  const withProjectsMenu = new Function("menus", `${fnMatch[0]}\nreturn resolveLegacyProjectsRedirect;`)([{id: "projects", path: "/projects"}, {id: "releases", path: "/releases"}]);

  assert.equal(withoutProjectsMenu("/projects"), "/releases/stages");
  assert.equal(withoutProjectsMenu("/projects/new"), "/releases/stages/new");
  assert.equal(withoutProjectsMenu("/projects/nerv-staging/edit"), "/releases/stages/nerv-staging");
  assert.equal(withoutProjectsMenu("/projects/nerv-staging"), "/releases/stages/nerv-staging");
  assert.equal(withoutProjectsMenu("/releases/stages/nerv-staging"), "");
  assert.equal(withProjectsMenu("/projects/nerv-staging/edit"), "");

  assert.match(guideJs, /const onStageFormRoute = \/\^\\\/releases\\\/stages\\\/\[\^\/\?#\]\+\/\.test\(appPath\(\)\);/);
  assert.match(guideJs, /if \(onStageFormRoute\) \{[\s\S]*?guidePollUntil\(\(\) => Boolean\(\$\("proj-form"\)\)/);
  assert.match(stageFormJava, /row\.setAttribute\("data-milestone-id", cardMilestoneId\);/);
  assert.match(stageFormJava, /mTitleEl\.setAttribute\("data-ms-field", "title"\);/);
  assert.match(stageFormJava, /mModeEl\.setAttribute\("data-ms-field", "mode"\);/);
  assert.match(stageFormJava, /rmBtn\.setAttribute\("data-ms-field", "remove"\);/);
  assert.match(stageFormJava, /mWfEl\.setAttribute\("data-ms-field", "workflow"\);/);
  assert.match(stageFormJava, /chkListWrap\.setAttribute\("data-ms-field", "checklist"\);/);
  assert.match(stageFormJava, /chkListWrap\.setAttribute\("data-guide-json", "true"\);/);
});
