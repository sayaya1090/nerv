const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-1401: Font Awesome Sharp icons are wired through single registry across Dashboard, Work, Inbox, Releases, Companions, Cost, Hub, Settings, Login, and Notice', () => {
  const apiCache = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/00-core-api-cache.js'), 'utf8');
  const dashJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/16-dashboard.js'), 'utf8');
  const workJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/16-work.js'), 'utf8');
  const settingsCapJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/20c-settings-capabilities-view.js'), 'utf8');
  const demoBootJs = fs.readFileSync(path.join(uiRoot, 'demo/mock/40-router-and-bootstrap.js'), 'utf8');
  const iconsJava = fs.readFileSync(path.join(uiRoot, 'ui-components/src/main/java/dev/sayaya/nerv/components/Icons.java'), 'utf8');
  const agentsJava = fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsWorkloadMatrix.java'), 'utf8');
  const inboxJava = fs.readFileSync(path.join(uiRoot, 'inbox-ui/src/main/java/dev/sayaya/nerv/inbox/Inbox.java'), 'utf8');
  const milestoneJava = fs.readFileSync(path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/MilestoneKanban.java'), 'utf8');
  const costJava = fs.readFileSync(path.join(uiRoot, 'cost-ui/src/main/java/dev/sayaya/nerv/cost/Cost.java'), 'utf8');
  const seatsJava = fs.readFileSync(path.join(uiRoot, 'seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java'), 'utf8');
  const hubJava = fs.readFileSync(path.join(uiRoot, 'hub-ui/src/main/java/dev/sayaya/nerv/hub/HubTreePanel.java'), 'utf8');
  const layoutCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/01-shell-layout.css'), 'utf8');

  // Shared registry helpers & notice icons
  assert.match(apiCache, /function nervIcon\(/);
  assert.match(apiCache, /function slotNervIcon\(/);
  assert.match(apiCache, /function noticeIconName\(/);

  // Icons.java additions
  assert.match(iconsJava, /public static final Icon MOON/);
  assert.match(iconsJava, /public static final Icon SHIELD_HALVED/);
  assert.match(iconsJava, /public static Element inline\(Element host, Icon icon, String size\)/);

  // Dashboard & Agents parity
  for (const icon of ['arrows-rotate', 'clock', 'bolt', 'circle-check', 'folder-open', 'users', 'moon', 'bell-exclamation', 'ban', 'server', 'rocket']) {
    assert.ok(dashJs.includes(`"${icon}"`), `16-dashboard.js must wire Sharp icon ${icon}`);
  }
  assert.match(agentsJava, /Icons\.BOLT/);
  assert.match(agentsJava, /Icons\.FOLDER_OPEN/);
  assert.match(agentsJava, /Icons\.ARROWS_ROTATE/);

  // Work toolbar & routine card actions & external links
  for (const icon of ['magnifying-glass', 'box-archive', 'plus', 'folder-open', 'arrows-rotate', 'compass-drafting', 'bolt', 'clock', 'trash-can', 'wave-pulse', 'arrow-up-right-from-square']) {
    assert.ok(workJs.includes(`"${icon}"`), `16-work.js must wire Sharp icon ${icon}`);
  }

  // Case Detail sidebar, Empty state, Onboarding, Agent Dock, Release Modal
  const caseDetailJava = fs.readFileSync(path.join(uiRoot, 'cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseDetailPanel.java'), 'utf8');
  const viewJava = fs.readFileSync(path.join(uiRoot, 'ui-components/src/main/java/dev/sayaya/nerv/components/View.java'), 'utf8');
  const modalJava = fs.readFileSync(path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/MilestoneDetailModal.java'), 'utf8');
  const onboardingJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/25-setup-wizard-steps.js'), 'utf8');
  const dockSyncJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/31-agent-dock-sync.js'), 'utf8');

  assert.match(caseDetailJava, /Icons\.CLOCK/);
  assert.match(caseDetailJava, /Icons\.CHART_COLUMN/);
  assert.match(caseDetailJava, /Icons\.PLUS/);
  assert.match(caseDetailJava, /Icons\.ROCKET_SOLID/);
  assert.match(viewJava, /public static void empty\(String message,\s*Icons\.Icon icon\)/);
  assert.match(viewJava, /Icons\.forProvider\(provider\)/);
  assert.match(fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java'), 'utf8'), /Icons\.SERVER/);
  assert.match(fs.readFileSync(path.join(uiRoot, 'cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java'), 'utf8'), /Icons\.FOLDER_OPEN/);
  assert.match(fs.readFileSync(path.join(uiRoot, 'cost-ui/src/main/java/dev/sayaya/nerv/cost/Cost.java'), 'utf8'), /Icons\.CHART_COLUMN/);
  assert.match(fs.readFileSync(path.join(uiRoot, 'hub-ui/src/main/java/dev/sayaya/nerv/hub/Hub.java'), 'utf8'), /Icons\.FILE_LINES/);
  assert.match(fs.readFileSync(path.join(uiRoot, 'inbox-ui/src/main/java/dev/sayaya/nerv/inbox/Inbox.java'), 'utf8'), /Icons\.INBOX/);
  assert.match(fs.readFileSync(path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/Releases.java'), 'utf8'), /Icons\.ROCKET_SOLID/);
  assert.match(fs.readFileSync(path.join(uiRoot, 'seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java'), 'utf8'), /Icons\.USERS/);
  assert.match(fs.readFileSync(path.join(uiRoot, 'cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseCreateForm.java'), 'utf8'), /Icons\.inline\(advSum,\s*Icons\.GEARS/);
  assert.match(fs.readFileSync(path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePlanForm.java'), 'utf8'), /Icons\.inline\(advSumEl,\s*Icons\.GEARS/);
  assert.match(fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/25b-setup-wizard-integrations.js'), 'utf8'), /nervIcon\(pv,\s*\{\s*style:\s*"brands"/);
  assert.match(onboardingJs, /"cubes"/);
  assert.match(onboardingJs, /"code-branch"/);
  assert.match(onboardingJs, /"rocket"/);
  assert.match(modalJava, /Icons\.slot\(ownerIn,\s*"leading-icon",\s*Icons\.USERS\)/);
  assert.match(modalJava, /Icons\.slot\(dueIn,\s*"leading-icon",\s*Icons\.CLOCK\)/);
  assert.match(modalJava, /Icons\.slot\(stSel,\s*"leading-icon",\s*Icons\.DIAGRAM_PROJECT\)/);
  assert.match(modalJava, /Icons\.inline\(failH,\s*Icons\.BUG/);
  assert.match(modalJava, /Icons\.inline\(lblH,\s*Icons\.THUMBTACK/);
  assert.match(onboardingJs, /nervIcon\("arrow-left"/);
  assert.match(onboardingJs, /nervIcon\("arrow-right"/);
  assert.match(dockSyncJs, /"cubes"/);
  assert.match(dockSyncJs, /"comment-question"/);
  assert.match(dockSyncJs, /"folder-open"/);

  // Inbox batch toolbar preserves icons via child span
  assert.match(inboxJava, /Icons\.slot\(selectAllBtn,\s*"icon",\s*Icons\.SHIELD_CHECK\)/);
  assert.match(inboxJava, /Icons\.slot\(approveBtn,\s*"icon",\s*Icons\.CIRCLE_CHECK\)/);

  // Releases, Cost, Companions, Hub, Settings, Login
  assert.match(milestoneJava, /Icons\.COMPASS_DRAFTING/);
  assert.match(milestoneJava, /Icons\.THUMBTACK/);
  assert.match(milestoneJava, /Icons\.BUG/);
  assert.match(costJava, /Icons\.slot\(searchField,\s*"leading-icon",\s*Icons\.MAGNIFYING_GLASS\)/);
  assert.match(seatsJava, /Icons\.inline\(metaSum,\s*Icons\.GEARS/);
  assert.match(hubJava, /Icons\.inline\(derivedChip,\s*Icons\.CODE_BRANCH/);
  assert.match(settingsCapJs, /arrows-rotate/);
  assert.match(settingsCapJs, /gitlab/);
  assert.match(settingsCapJs, /jira/);
  assert.match(settingsCapJs, /slack/);
  assert.match(demoBootJs, /shield-halved/);
  assert.match(demoBootJs, /"users"/);
  assert.match(demoBootJs, /button\.append\(document\.createTextNode\(label\)\)/,
    'demo quick-login md-outlined-button must append a direct text node so MD3 shadow DOM does not intercept pointer events on an inner span');

  // Stage edit form & settings sub-tab section headers
  const stageFormJava = fs.readFileSync(path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseStageForm.java'), 'utf8');
  const nodeCfgJava = fs.readFileSync(path.join(uiRoot, 'settings-ui/src/main/java/dev/sayaya/nerv/settings/SettingsNodeConfigPanel.java'), 'utf8');
  assert.match(stageFormJava, /Icons\.inline\(advSummaryEl,\s*Icons\.GEARS\)/);
  assert.match(stageFormJava, /Icons\.inline\(secDeployTitle,\s*Icons\.CODE_BRANCH\)/);
  assert.match(stageFormJava, /Icons\.inline\(secPipeTitle,\s*Icons\.WAVE_PULSE\)/);
  assert.match(stageFormJava, /Icons\.inline\(secMsTitle,\s*Icons\.SHIELD_CHECK\)/);
  assert.match(nodeCfgJava, /Icons\.inline\(reposHead,\s*Icons\.CODE_BRANCH\)/);
  assert.match(nodeCfgJava, /Icons\.inline\(vaultsHead,\s*Icons\.KEY\)/);
  assert.match(nodeCfgJava, /Icons\.inline\(intHead,\s*Icons\.GLOBE\)/);
  assert.match(nodeCfgJava, /Icons\.inline\(epHead,\s*Icons\.SERVER\)/);
  assert.match(nodeCfgJava, /Icons\.inline\(delHead,\s*Icons\.CUBES\)/);
  assert.match(nodeCfgJava, /Icons\.slot\(pOpt,\s*"start",\s*Icons\.forProvider\(p\)\)/);
  const doctorJava = fs.readFileSync(path.join(uiRoot, 'settings-ui/src/main/java/dev/sayaya/nerv/settings/SettingsDoctorPanel.java'), 'utf8');
  assert.match(doctorJava, /actionWithIcon\(head,\s*Labels\.t\("settings\.s014",\s*"진단 실행"\),\s*runProbe,\s*false,\s*Icons\.WAVE_PULSE,\s*false\)/);

  // Onboarding GitHub/GitLab brand options (existing supported providers) & Agent Dock shared registry mapping
  const onboardingIntJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/25b-setup-wizard-integrations.js'), 'utf8');
  const dockCoreJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/30-agent-dock-core.js'), 'utf8');
  assert.match(onboardingIntJs, /value:\s*"github"/);
  assert.match(onboardingIntJs, /value:\s*"gitlab"/);
  assert.match(onboardingIntJs, /pv === "github" \|\| pv === "gitlab"/);
  assert.match(dockCoreJs, /const DOCK_FA_MAP\s*=/);
  assert.match(dockCoreJs, /window\.__nervIcons\.svg\(fa\[0\]/);

  // CSS .has-fa-icon alignment utility
  assert.match(layoutCss, /\.has-fa-icon\s*\{[^}]*display:\s*inline-flex;[^}]*align-items:\s*center;/s);
});
