package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type publicationFake struct {
	fakePRConnector
	result port.ReleaseTagObservation
	calls  []string
	hook   func()
}

func (f *publicationFake) ReadReleaseTag(_ context.Context, tag, sha string) port.ReleaseTagObservation {
	f.calls = append(f.calls, tag+"@"+sha)
	if f.hook != nil {
		fn := f.hook
		f.hook = nil
		fn()
	}
	return f.result
}
func (f *publicationFake) EndpointOrigin() string      { return "https://github.com" }
func (f *publicationFake) RequiredWorkflows() []string { return nil }
func (f *publicationFake) FetchCommitCIStatus(_ context.Context, sha string, _ []string) ([]delivery.CIWorkflowCheck, error) {
	return []delivery.CIWorkflowCheck{{Repo: f.Target(), Workflow: "release-tag.yml", CommitSHA: sha, Status: delivery.CIStatusMissing}}, nil
}
func (f *publicationFake) FetchReleaseJobs(context.Context, delivery.CIWorkflowCheck) (map[string]bool, error) {
	return nil, nil
}
func publicationFixture(t *testing.T) (*Service, *publicationFake, delivery.Release, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := jsonl.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	f := &publicationFake{fakePRConnector: fakePRConnector{name: "gh", allowPush: true, target: "acme/shop"}, result: port.ReleaseTagObservation{Status: "missing"}}
	s := NewService(st, nil).WithDeploymentTier("hybrid-zones").WithConnectors(map[string]port.ExternalConnector{"gh": f})
	s.WithProjects(map[string]delivery.Project{"prod": {RepoID: "shop", Zone: zone.Secure, DefaultEnvironment: delivery.EnvProduction}, "after": {RepoID: "shop", Zone: zone.Secure, DefaultEnvironment: delivery.EnvPostRelease}})
	sha := strings.Repeat("a", 40)
	r := delivery.Release{Zone: zone.Secure, ProjectID: "prod", TargetIDs: []string{"prod", "after"}, StageUpstreams: map[string][]string{"after": {"prod"}}, TargetRepoID: "shop", ReleaseID: "REL-TAG", Version: "1.0.1", State: delivery.ReleaseTesting,
		Deployment:   delivery.DeploymentPlan{Environment: delivery.EnvProduction, CandidateSHA: sha, RollbackRef: "v1.0.0", Connector: "gh"},
		TestSchedule: []delivery.TestMilestone{{MilestoneID: "smoke", StageID: "prod", Status: delivery.MilestonePassed, VerifiedSHA: sha}, {MilestoneID: "ship", StageID: "after", Mode: "ci_auto", Workflow: "release-tag.yml", Trigger: "dispatch", Status: delivery.MilestonePending, WorkflowInputs: map[string]string{"version": "{version}", "sha": "{candidate_sha}"}}}}
	raw, _ := json.Marshal(r)
	if _, err = st.AppendGlobal(t.Context(), r.Zone, ledger.Event{Type: ledger.ReleasePlanned, Zone: r.Zone, Data: raw}); err != nil {
		t.Fatal(err)
	}
	return s, f, r, dir
}
func published(sha string) port.ReleaseTagObservation {
	return port.ReleaseTagObservation{Status: "match", ObjectType: "tag", ObjectSHA: strings.Repeat("b", 40), CommitSHA: sha}
}
func TestPublicationApprovalAndDeploy(t *testing.T) {
	ctx := t.Context()
	for _, status := range []string{"permission_denied", "missing_or_hidden", "unavailable", "invalid_response", "mismatch", "match", "missing"} {
		t.Run(status, func(t *testing.T) {
			s, f, r, _ := publicationFixture(t)
			sha := r.Deployment.CandidateSHA
			f.result.Status = status
			if status == "mismatch" || status == "match" {
				f.result = published(sha)
			}
			if status == "mismatch" {
				f.result.Status = status
				f.result.CommitSHA = strings.Repeat("d", 40)
			}
			err := s.RequestDeployApproval(ctx, "", "dec_tag", r.ReleaseID)
			if len(f.calls) != 1 {
				t.Fatalf("calls=%v err=%v", f.calls, err)
			}
			if status != "match" && status != "missing" {
				if err == nil || !strings.Contains(err.Error(), "태그") {
					t.Fatalf("accepted %s: %v", status, err)
				}
				if ds, _ := s.GlobalDecisions(ctx); len(ds) != 0 {
					t.Fatal(ds)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			receipt, err := s.InspectDecisionEvidence(ctx, "", "dec_tag", "web:manager")
			if err != nil {
				t.Fatal(err)
			}
			if err = s.ResolveDecisionVerified(ctx, "", "dec_tag", "approve_deploy", receipt.EvidenceToken, "web:manager"); err != nil {
				t.Fatal(err)
			}
			f.result = published(strings.Repeat("d", 40))
			f.result.Status = "mismatch"
			if _, err = s.deployRelease(ctx, r.ReleaseID, sha, "", "prod"); !errors.Is(err, ErrPublishedRelease) {
				t.Fatalf("unexpected deployment result %v", err)
			}
			rs, _ := s.ListReleases(ctx, r.Zone)
			if len(rs[r.ReleaseID].DeploymentReceipts) != 0 {
				t.Fatal("conflict emitted receipt")
			}
			f.result = published(sha)
			got, err := s.deployRelease(ctx, r.ReleaseID, sha, "", "prod")
			if err != nil || len(got.DeploymentReceipts) != 1 || got.PublishedTag == nil || got.PublishedTag.CommitSHA != sha {
				t.Fatalf("retry: %v calls=%v", err, f.calls)
			}
			if !slices.Equal(f.calls, []string{"v1.0.1@" + sha, "v1.0.1@" + sha, "v1.0.1@" + sha}) {
				t.Fatal(f.calls)
			}
		})
	}
}
func TestPublicationFreezeRestart(t *testing.T) {
	ctx := t.Context()
	s, f, r, dir := publicationFixture(t)
	sha := r.Deployment.CandidateSHA
	f.result = published(sha)
	next := strings.Repeat("c", 40)
	if _, err := s.UpdateReleasePlan(ctx, r.ReleaseID, ReleasePlanPatch{CandidateSHA: &next}); !errors.Is(err, ErrPublishedRelease) {
		t.Fatal(err)
	}
	st, err := jsonl.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	s = NewService(st, nil)
	for _, patch := range []ReleasePlanPatch{{Version: &next}, {HasIssues: true, IncludedIssues: []string{"i"}}, {addCaseID: "CASE-1"}, {HasCases: true, IncludedCases: []string{"CASE-1"}}, {HasPinnedPRs: true}, {CandidateSHA: &next}} {
		if _, err := s.UpdateReleasePlan(ctx, r.ReleaseID, patch); !errors.Is(err, ErrPublishedRelease) {
			t.Fatal(err)
		}
	}
	same, err := s.UpdateReleasePlan(ctx, r.ReleaseID, ReleasePlanPatch{CandidateSHA: &sha})
	if err != nil || same.PublishedTag == nil || same.TestSchedule[0].Status != "passed" || len(same.IncludedCases) != 0 || same.Version != r.Version {
		t.Fatal(err, same)
	}
	if err = s.ensureCaseIncludedInRelease(ctx, r.ReleaseID, "CASE-X"); !errors.Is(err, ErrPublishedRelease) {
		t.Fatal(err)
	}
}
func TestPublicationApprovalCAS(t *testing.T) {
	s, f, r, _ := publicationFixture(t)
	f.hook = func() { r.IncludedCases = []string{"CASE-ADDED"}; retryReleaseEvent(t, s, r) }
	err := s.RequestDeployApproval(t.Context(), "", "dec_tag", r.ReleaseID)
	if !errors.Is(err, port.ErrLedgerSeqConflict) {
		t.Fatal(err)
	}
	if ds, _ := s.GlobalDecisions(t.Context()); len(ds) != 0 {
		t.Fatal(ds)
	}
}
func TestPublicationNoTagAndPending(t *testing.T) {
	s, f, r, _ := publicationFixture(t)
	m := r.TestSchedule[1]
	r.TestDispatches = map[string]delivery.TestDispatch{delivery.TestDispatchKey(m.StageID, m.Workflow): {State: "sending", CandidateSHA: r.Deployment.CandidateSHA}}
	if s.requireUnusedVersion(t.Context(), r) == nil {
		t.Fatal("dispatch race")
	}
	r.TestSchedule[1].Workflow = "ordinary.yml"
	if err := s.checkProductionTag(t.Context(), &r); err != nil || len(f.calls) > 0 {
		t.Fatal(err, f.calls)
	}
}

func TestPublicationTransfer(t *testing.T) {
	ctx := t.Context()
	s, f, src, _ := publicationFixture(t)
	const id = "CASE-TRANSFER"
	if _, err := s.OpenCase(ctx, id, "additional work", zone.Secure, 30, 2); err != nil {
		t.Fatal(err)
	}
	f.result = published(src.Deployment.CandidateSHA)
	if _, err := s.UpdateCaseReleaseOptions(ctx, id, src.ReleaseID, true); !errors.Is(err, ErrPublishedRelease) {
		t.Fatal(err)
	}
	next := src
	next.ReleaseID = "REL-NEXT"
	if err := s.checkNewPublication(ctx, next, map[string]delivery.Release{src.ReleaseID: src}); !errors.Is(err, ErrPublishedRelease) {
		t.Fatal(err)
	}
	next.Version = "1.0.2"
	if err := s.checkNewPublication(ctx, next, nil); !errors.Is(err, ErrPublishedRelease) {
		t.Fatal(err)
	}
	f.result = port.ReleaseTagObservation{Status: "missing"}
	retryReleaseEvent(t, s, next)
	for range 2 {
		if _, err := s.UpdateCaseReleaseOptions(ctx, id, next.ReleaseID, true); err != nil {
			t.Fatal(err)
		}
	}
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil || len(rels[src.ReleaseID].IncludedCases) > 0 || rels[src.ReleaseID].PublishedTag == nil || !slices.Equal(rels[next.ReleaseID].IncludedCases, []string{id}) {
		t.Fatal(err, rels[next.ReleaseID].IncludedCases)
	}
}

func (f *publicationFake) CheckReleaseWorkflow(_ context.Context, workflow, sha string, inputs map[string]string) error {
	f.calls = append(f.calls, "preflight:"+inputs["version"]+"@"+sha)
	if f.result.Status != "missing" {
		return ErrPublishedRelease
	}
	return nil
}
func (f *publicationFake) DispatchReleaseWorkflow(_ context.Context, workflow, ref, sha string, inputs map[string]string) error {
	f.calls = append(f.calls, "dispatch:"+inputs["sha"])
	return nil
}
func TestPublicationWaitForReplacement(t *testing.T) {
	ctx := t.Context()
	s, f, r, _ := publicationFixture(t)
	sha := r.Deployment.CandidateSHA
	r.TestSchedule = append(r.TestSchedule, delivery.TestMilestone{StageID: "after", MilestoneID: "post-prod-self-deploy", Script: "scripts/start.sh", Status: delivery.MilestonePassed, VerifiedSHA: strings.Repeat("d", 40)})
	retryReleaseEvent(t, s, r)
	runner := ciAutoRunner{project: delivery.Project{CIConnector: "gh", DefaultBranch: "trunk"}, dispatched: map[string]bool{}, report: &delivery.ReleaseCIReport{Checks: []delivery.CIWorkflowCheck{{Workflow: "release-tag.yml", CommitSHA: sha, Status: delivery.CIStatusMissing}}}}
	run := func(force bool) error {
		_, err := runner.Run(ctx, s, &r, &r.TestSchedule[1], ReleaseTestStartOptions{Force: force})
		return err
	}
	if err := run(false); err != nil {
		t.Fatal(err)
	}
	if err := run(true); !errors.Is(err, errSelfDeployPending) || len(f.calls) > 0 {
		t.Fatal(err, f.calls)
	}
	r.TestSchedule[2].VerifiedSHA = sha
	retryReleaseEvent(t, s, r)
	f.result.Status = "mismatch"
	if err := run(false); !errors.Is(err, ErrPublishedRelease) {
		t.Fatal(err)
	}
	f.result.Status = "missing"
	if err := run(false); err != nil {
		t.Fatal(err)
	}
	if err := run(false); err != nil {
		t.Fatal(err)
	}
	pre := "preflight:1.0.1@" + sha
	if !slices.Equal(f.calls, []string{pre, pre, "dispatch:" + sha}) {
		t.Fatal(f.calls)
	}
}

func TestPublicationAutoApprovalAndReadOnly(t *testing.T) {
	ctx := t.Context()
	s, f, r, _ := publicationFixture(t)
	f.result = published(strings.Repeat("e", 40))
	f.result.Status = "mismatch"
	if err := s.InspectProductionTag(ctx, r); !errors.Is(err, ErrPublishedRelease) {
		t.Fatal(err)
	}
	rs, _ := s.ListReleases(ctx, r.Zone)
	if rs[r.ReleaseID].PublishedTag != nil {
		t.Fatal("display mutated release")
	}
	if err := s.RequestMilestoneWaive(ctx, "", "dec_ignore", r.ReleaseID, "ship", "blocked"); !errors.Is(err, ErrPublishedRelease) {
		t.Fatal(err)
	}
	if _, sent, err := s.autoRequestProductionDeployApproval(ctx, r, nil); sent || !errors.Is(err, ErrPublishedRelease) {
		t.Fatal(sent, err)
	}
	f.result = published(r.Deployment.CandidateSHA)
	rs, _ = s.ListReleases(ctx, r.Zone)
	r = rs[r.ReleaseID]
	if r.PublishedTag == nil {
		t.Fatal("failed to retain publication")
	}
	if _, sent, err := s.autoRequestProductionDeployApproval(ctx, r, nil); !sent || err != nil {
		t.Fatal(sent, err)
	}
	if _, sent, err := s.autoRequestProductionDeployApproval(ctx, r, nil); sent || err != nil {
		t.Fatal(sent, err)
	}
}

func TestPublicationRejectContradictions(t *testing.T) {
	s, f, r, _ := publicationFixture(t)
	sha := r.Deployment.CandidateSHA
	for _, o := range []port.ReleaseTagObservation{
		{Status: "missing", ObjectType: "tag"},
		{Status: "mismatch", ObjectType: "commit", CommitSHA: sha, ObjectSHA: sha},
		{Status: "candidate_unknown", ObjectType: "commit", CommitSHA: sha, ObjectSHA: sha},
		published(strings.Repeat("d", 40)),
	} {
		f.result = o
		if err := s.InspectProductionTag(t.Context(), r); err == nil {
			t.Fatal(o)
		}
	}
	r.TestSchedule[1].WorkflowInputs["version"] = "other"
	if err := s.InspectProductionTag(t.Context(), r); err == nil {
		t.Fatal("accepted overridden release version")
	}
}
