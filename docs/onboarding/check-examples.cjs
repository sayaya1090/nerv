// Run against a trusted copy of #1221's wizard model via stdin.
const assert = require('node:assert/strict');
const vm = require('node:vm');
const fs = require('node:fs');
const [repo, custom] = require('./examples.json');
const model = vm.runInNewContext(fs.readFileSync(0, 'utf8') + `
  ;({getForkModulesForMode, buildOnboardingApiPayload, createProvisionWizardState,
      stepProvisionWizard, normalizeOnboardingFeatureCatalog, ONBOARDING_FEATURE_CATALOG})`, {URLSearchParams, Buffer, TextDecoder});
const ids = (catalog, mode='workspace', start='standalone') =>
  Array.from(model.getForkModulesForMode(mode, start, catalog), x => x.id);
const builtins = model.ONBOARDING_FEATURE_CATALOG;
const all = ['repo','seats','connector','stages','endpoint','vault'];
assert.deepEqual(ids(builtins,'initial'), all);
assert.deepEqual(ids(builtins), all.slice(0,4));
for (const mode of ['initial','workspace']) {
  assert.deepEqual(ids(builtins,mode,'join_cluster'), all.slice(0,2));
}
for (const [key,value] of Object.entries(repo)) {
  assert.deepEqual(JSON.parse(JSON.stringify(builtins[0][key])), value, key);
}
const both = [repo, custom];
const draft = {workspace:{workspace_id:'team',name:'Team'}, dry_run:true,
  repos:[{id:'catalog',path:'/srv/catalog'}], [custom.id]:{enabled:true}};
const payload = (catalog, dry_run=true, mode='workspace') => JSON.parse(JSON.stringify(
  model.buildOnboardingApiPayload({...draft, dry_run}, {repo:true,[custom.id]:true},
    mode, 'standalone', catalog)));
const base = {workspace:draft.workspace,dry_run:true,onboarding_version:1};
assert.deepEqual(ids([]), []);
assert.deepEqual(payload([]), base);
assert.deepEqual(ids([repo]), ['repo']);
assert.deepEqual(payload([repo]), {...base,repos:draft.repos});
assert.deepEqual(ids(both), ['repo',custom.id]);
assert.deepEqual(payload(both), payload([repo]));
const independent = {...custom, depends_on:[]};
assert.deepEqual(ids([independent]), [custom.id]);
const normalize = (entry, opts) => model.normalizeOnboardingFeatureCatalog([entry], opts);
const minimal = {...independent, group:undefined, i18n:undefined};
const [fallback] = normalize(minimal).features;
assert.equal(fallback.group, 'extensions');
for (const key of ['title_key', 'summary_key', 'on_key', 'off_key', 'short_key']) {
  assert.equal(fallback.i18n[key], custom.i18n[key]);
}
const aliases = {titleKey:'legacy.title', laterPath:'/legacy'};
assert.equal(normalize({...minimal, ...aliases, later_path:undefined}).features[0].later_path, '/legacy');
assert.equal(normalize({...minimal, ...aliases}).features[0].i18n.title_key, aliases.titleKey);
const [canonical] = normalize({...independent, ...aliases}).features;
assert.equal(canonical.i18n.title_key, custom.i18n.title_key);
assert.equal(canonical.later_path, custom.later_path);
const gated = {...independent, permissions:['example.read']};
assert.equal(normalize(gated).rejected[0].reason, 'missing_permission');
assert.equal(normalize(gated, {grantedPermissions:gated.permissions}).features.length, 1);
for (const mode of ['initial', 'workspace']) {
  for (const dry of [true, false]) {
    assert.deepEqual(payload([independent], dry, mode), payload([], dry, mode));
    assert.deepEqual(payload(both, dry, mode), payload([repo], dry, mode));
    assert.equal(payload(both, dry, mode).dry_run, dry);
    const stage = {pr_usage:'forbidden', back_merge_mode:'actions', verification_runners:['invalid']};
    const build = start => model.buildOnboardingApiPayload(
      {...draft, dry_run:dry, stages:[stage]}, {stages:true}, mode, start, builtins);
    assert.equal('stages' in build('join_cluster'), false);
    const [clean] = build('standalone').stages;
    assert.equal('verification_runners' in clean, false);
    assert.equal(clean.back_merge_mode, 'disabled');
  }
}
assert.deepEqual(ids(both,'initial','join_cluster'), ['repo']);
const state = model.createProvisionWizardState('workspace',{repo:true,[custom.id]:true},'standalone',both);
model.stepProvisionWizard(state,'goto','repo');
model.stepProvisionWizard(state,'drop');
assert.equal(state.selectedModules[custom.id],false);
assert.deepEqual(ids([custom]), []);
assert.deepEqual(payload([custom]), base);
assert.deepEqual(ids(both.filter(x=>x.id!==custom.id)), ['repo']);
assert.deepEqual(payload(both), {...base,repos:draft.repos});
console.log('PASS 6/4/2, empty, repo, dependent registration/drop/removal, v1 allowlist, metadata, permissions, stages');

// #1258 wire metadata must survive the #1221 catalog reader without leaking
// provider state into either existing onboarding submission.
const wire = require('./capability-v1.json');
for (const response of [wire.catalog, wire.preview, wire.save, wire.blocked]) {
  assert.deepEqual(ids(response.features), ['repo']);
  for (const mode of ['initial', 'workspace']) {
    for (const dry of [true, false]) {
      assert.deepEqual(payload(response.features, dry, mode), payload([repo], dry, mode));
    }
  }
}
const providers = require('./capability-providers-v1.json');
const catalog = [repo, ...providers];
const grantedPermissions = ['repository.read', 'pull_request.write'];
const accepted = model.normalizeOnboardingFeatureCatalog(catalog, {grantedPermissions});
assert.deepEqual(Array.from(accepted.features, f => f.id),
  ['repo', 'example.github', 'example.gitlab', 'example.pr']);
const selected = Object.fromEntries(catalog.map(f => [f.id, true]));
for (const mode of ['initial', 'workspace']) {
  for (const dry_run of [true, false]) {
    const body = model.buildOnboardingApiPayload(
      {...draft, dry_run, 'example.pr': {enabled:true}}, selected, mode, 'standalone', accepted.features);
    assert.deepEqual(JSON.parse(JSON.stringify(body)), payload([repo], dry_run, mode));
  }
}
console.log('PASS GitHub/GitLab and PR examples, initial/workspace v1 dry run and save isolation');
assert.equal(wire.updated.revision, wire.save.revision);
assert.equal(wire.legacy.contract_version, undefined);
console.log('PASS capability v1 examples, preview/save payload isolation, revision');
