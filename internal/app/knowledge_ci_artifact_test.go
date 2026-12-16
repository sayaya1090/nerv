package app_test

import (
	"context"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type stubDeliverableConnector struct {
	port.ExternalConnector
	name     string
	provider string
	target   string
	z        zone.Zone
	checks   []delivery.CIWorkflowCheck
	fileName string
	content  []byte
	fetched  int
}

func (s *stubDeliverableConnector) Name() string     { return s.name }
func (s *stubDeliverableConnector) Provider() string { return s.provider }
func (s *stubDeliverableConnector) Target() string   { return s.target }
func (s *stubDeliverableConnector) Zone() zone.Zone  { return s.z }
func (s *stubDeliverableConnector) FetchOpenItems(context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, nil
}
func (s *stubDeliverableConnector) PushGovernanceStatus(context.Context, port.ExternalStatusPush) error {
	return nil
}
func (s *stubDeliverableConnector) EndpointOrigin() string { return "http://127.0.0.1" }
func (s *stubDeliverableConnector) AllowsPublicPush() bool { return true }
func (s *stubDeliverableConnector) RequiredWorkflows() []string { return nil }
func (s *stubDeliverableConnector) FetchCommitCIStatus(context.Context, string, []string) ([]delivery.CIWorkflowCheck, error) {
	return s.checks, nil
}
func (s *stubDeliverableConnector) FetchReleaseArtifact(_ context.Context, _ delivery.CIWorkflowCheck, spec string) (string, []byte, error) {
	s.fetched++
	if strings.TrimSpace(spec) == "" {
		return "", nil, nil
	}
	return s.fileName, s.content, nil
}

func TestInspectCommitCIPublishesArtifactWithoutRequiredJobs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	conn := &stubDeliverableConnector{
		name:     "gh-nerv",
		provider: "github",
		target:   "sayaya1090/nerv",
		z:        zone.Secure,
		checks: []delivery.CIWorkflowCheck{
			{
				Workflow: "release-notes.yml",
				Status:   delivery.CIStatusPassed,
				RunID:    "47619211192",
				RunURL:   "https://github.com/sayaya1090/nerv/actions/runs/47619211192",
			},
		},
		fileName: "release-notes.md",
		content:  []byte("# v0.4.0 Release Notes\n\n- Added PR merge gate\n"),
	}
	svc := app.NewService(st, declass.New()).
		WithConnectors(map[string]port.ExternalConnector{"gh-nerv": conn})

	rel := delivery.Release{
		ReleaseID: "REL-040",
		Version:   "v0.4.0",
		Zone:      zone.Secure,
		Deployment: delivery.DeploymentPlan{
			Connector:         "gh-nerv",
			CandidateSHA:      "1199599",
			RequiredWorkflows: []string{"release-notes.yml"},
		},
		TestSchedule: []delivery.TestMilestone{
			{
				MilestoneID:     "release-notes-generate",
				Title:           "릴리즈 노트 생성",
				Workflow:        "release-notes.yml",
				PublishArtifact: "release-notes:release-notes.md",
				// RequiredJobs intentionally empty
			},
		},
	}

	rep, err := svc.InspectCommitCI(ctx, rel, "1199599", zone.Secure)
	if err != nil {
		t.Fatalf("InspectCommitCI error: %v", err)
	}
	if rep.OverallStatus != delivery.CIStatusPassed {
		t.Fatalf("want OverallStatus=passed, got %s (err=%q)", rep.OverallStatus, rep.Error)
	}
	if conn.fetched != 1 {
		t.Fatalf("want FetchReleaseArtifact called once, got %d", conn.fetched)
	}

	arts, err := st.ListVisible(ctx, zone.Secure)
	if err != nil {
		t.Fatalf("ListVisible error: %v", err)
	}
	found := false
	for _, a := range arts {
		if a.ArtifactURI == "releases/REL-040/release-notes-generate" {
			found = true
			if !strings.Contains(a.Title, "v0.4.0") || !strings.Contains(a.Title, "release-notes.md") {
				t.Fatalf("unexpected artifact title: %q", a.Title)
			}
			if a.GateReceipt.ReceiptID != "ci-artifact:47619211192" {
				t.Fatalf("unexpected receipt id: %q", a.GateReceipt.ReceiptID)
			}
		}
	}
	if !found {
		t.Fatalf("expected artifact releases/REL-040/release-notes-generate to be published to hub, got %+v", arts)
	}
}
