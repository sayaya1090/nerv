package app

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type stubReleaseCloseConnector struct {
	name   string
	zone   zone.Zone
	pushes []port.ExternalStatusPush
}

func (s *stubReleaseCloseConnector) Name() string     { return s.name }
func (s *stubReleaseCloseConnector) Provider() string { return "github" }
func (s *stubReleaseCloseConnector) Target() string   { return "sayaya1090/nerv" }
func (s *stubReleaseCloseConnector) Zone() zone.Zone  { return s.zone }
func (s *stubReleaseCloseConnector) FetchOpenItems(context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, nil
}
func (s *stubReleaseCloseConnector) VerifyAndParseWebhook(map[string]string, []byte) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, nil
}
func (s *stubReleaseCloseConnector) PushGovernanceStatus(_ context.Context, push port.ExternalStatusPush) error {
	s.pushes = append(s.pushes, push)
	return nil
}
func (s *stubReleaseCloseConnector) SupportsIssueClose(ref string) bool {
	return strings.HasPrefix(strings.TrimSpace(ref), "github:")
}
func (s *stubReleaseCloseConnector) EndpointOrigin() string { return "http://127.0.0.1:8080" }
func (s *stubReleaseCloseConnector) AllowsPublicPush() bool { return false }

func TestMarkLinkedIssuesVerified_LinksPRAndUnblocksReadiness(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)

	c, err := svc.OpenCase(ctx, "CASE-V-1", "Fix dock overflow", zone.Secure, 30, 2.0)
	if err != nil {
		t.Fatal(err)
	}
	iss := delivery.Issue{
		IssueID:         "ISS-V-1",
		Title:           "Dock button overflow",
		Kind:            "bug",
		Severity:        delivery.SeverityMedium,
		Status:          delivery.IssueInCase,
		Zone:            zone.Secure,
		ActiveCaseID:    c.ID,
		ExternalRef:     "github:sayaya1090/nerv#223",
		SourceConnector: "github-nerv",
	}
	if err := svc.UpdateIssue(ctx, iss); err != nil {
		t.Fatal(err)
	}

	// Verify EffectiveIssuesForReadiness unblocks stale in_case issue once case is Verified.
	_, err = st.AppendCase(ctx, c.ID, ledger.Event{
		Type:   ledger.HillMoved,
		CaseID: c.ID,
		Zone:   zone.Secure,
		Data:   []byte(`{"from":"triage","to":"verified","reason":"done"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	rel := delivery.Release{
		ReleaseID:     "REL-TEST-1",
		Version:       "v0.10.41",
		Title:         "Dock fixes",
		Zone:          zone.Secure,
		IncludedCases: []string{c.ID},
		IncludedIssue: []string{iss.IssueID},
	}
	rawIssues, err := svc.ListIssues(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	if rel.CheckReadiness(rawIssues, nil).Ready {
		t.Fatal("raw in_case issue should still fail raw CheckReadiness before effective projection")
	}
	eff := svc.EffectiveIssuesForReadiness(ctx, rel, rawIssues)
	if rep := rel.CheckReadiness(eff, nil); !rep.Ready {
		t.Fatalf("expected EffectiveIssuesForReadiness to unblock verified linked case issue, blockers=%v", rep.Blockers)
	}

	// Verify markLinkedIssuesVerified persists IssueVerified and links PR URL/ref.
	prURL := "https://github.com/sayaya1090/nerv/pull/225"
	svc.markLinkedIssuesVerified(ctx, c.ID, prURL)
	after, err := svc.ListIssues(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	got := after[iss.IssueID]
	if got.Status != delivery.IssueVerified {
		t.Fatalf("expected status %q, got %q", delivery.IssueVerified, got.Status)
	}
	wantRef := "github:sayaya1090/nerv#225"
	if got.ExternalPRURLs[wantRef] != prURL {
		t.Fatalf("expected linked PR %q -> %q, got %#v", wantRef, prURL, got.ExternalPRURLs)
	}
	if cLoaded, loadErr := svc.LoadCase(ctx, c.ID); loadErr != nil || cLoaded.State != caseflow.Verified {
		t.Fatalf("unexpected case state: %v %v", cLoaded, loadErr)
	}
}

func TestCloseExternalIssueOnRelease_PostsCommentAndCloses(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	conn := &stubReleaseCloseConnector{name: "github-nerv", zone: zone.Secure}
	svc := NewService(st, nil)
	svc.connectors = map[string]port.ExternalConnector{conn.Name(): conn}

	rel := delivery.Release{
		ReleaseID: "REL-2026.12.16-v0.10.42",
		Version:   "v0.10.42",
		Title:     "이슈 자동 종결 및 UI 최적화",
		Zone:      zone.Secure,
		Deployment: delivery.DeploymentPlan{
			CandidateSHA: "1234567890abcdef",
		},
	}
	iss := delivery.Issue{
		IssueID:         "ISS-REL-1",
		Title:           "Dock button overflow",
		Status:          delivery.IssueReleased,
		Zone:            zone.Secure,
		ActiveCaseID:    "CASE-NERV-223",
		ExternalRef:     "github:sayaya1090/nerv#223",
		SourceConnector: "github-nerv",
		ExternalPRURLs:  map[string]string{"github:sayaya1090/nerv#225": "https://github.com/sayaya1090/nerv/pull/225"},
	}

	note, closed := svc.closeExternalIssueOnRelease(ctx, rel, iss)
	if !closed {
		t.Fatal("expected external issue to be closed on release")
	}
	if len(conn.pushes) != 1 {
		t.Fatalf("expected 1 push, got %d", len(conn.pushes))
	}
	p := conn.pushes[0]
	if !p.CloseIssue || p.TargetRef != iss.ExternalRef {
		t.Fatalf("expected CloseIssue=true target=%q, got %+v", iss.ExternalRef, p)
	}
	for _, want := range []string{"v0.10.42", "CASE-NERV-223", "https://github.com/sayaya1090/nerv/pull/225"} {
		if !strings.Contains(p.CommentBody, want) || !strings.Contains(note, want) {
			t.Fatalf("expected release close comment to contain %q, got %q", want, p.CommentBody)
		}
	}
}
