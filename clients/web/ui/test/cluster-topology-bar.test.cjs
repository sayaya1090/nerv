const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

function read(rel) {
  return fs.readFileSync(path.join(uiRoot, rel), 'utf8');
}

test('CASE-NERV-650: ClusterTopologyBar hides on single-node setups and renders peer/handoff links when peers exist', () => {
  const topoJava = read('ui-components/src/main/java/dev/sayaya/nerv/components/ClusterTopologyBar.java');
  const cssPart = read('shell-ui/src/main/webapp/css/18-domain-hubs-and-drawers.css');
  const consoleCss = read('shell-ui/src/main/webapp/console.css');

  assert.match(topoJava, /if\s*\(peers\.isEmpty\(\)\)\s*return null;/, 'ClusterTopologyBar must hide cleanly when 0 peers are configured');
  assert.match(topoJava, /className\s*=\s*"cluster-topology-bar"/, 'ClusterTopologyBar must render .cluster-topology-bar');
  assert.match(topoJava, /data-peer-id/, 'peer chips must carry data-peer-id');
  assert.match(topoJava, /data-pending-handoffs/, 'handoff badge must carry data-pending-handoffs');

  assert.match(cssPart, /\.cluster-topology-bar\s*\{/, '15-chips-markdown-overlays.css must style .cluster-topology-bar');
  assert.ok(consoleCss.includes('.cluster-topology-bar'), 'assembled console.css must include .cluster-topology-bar');
});

test('CASE-NERV-650: /agents and /settings peer panel wire ClusterTopologyBar with peer and /inbox navigation', () => {
  const agentsJava = read('agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java');
  const peersJava = read('settings-ui/src/main/java/dev/sayaya/nerv/settings/SettingsPeersPanel.java');

  assert.match(agentsJava, /ClusterTopologyBar\.render/, 'Agents.java must render ClusterTopologyBar');
  assert.match(agentsJava, /"cluster_topology"/, 'Agents.java must read cluster_topology from /api/agents');
  assert.match(agentsJava, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.go\("\/inbox"\)/, 'Agents.java topology handoff badge must navigate to /inbox');

  assert.match(peersJava, /ClusterTopologyBar\.render/, 'SettingsPeersPanel.java must render ClusterTopologyBar');
  assert.match(peersJava, /data-peer-card/, 'SettingsPeersPanel.java must tag peer cards with data-peer-card for scroll focus');
});
