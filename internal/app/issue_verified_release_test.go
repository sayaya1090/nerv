package app

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type stubReleaseCloseConnector struct {
	name          string
	zone          zone.Zone
	pushes        []port.ExternalStatusPush
	failRemaining int
	failErr       error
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
	if s.failRemaining > 0 {
		s.failRemaining--
		if s.failErr != nil {
			return s.failErr
		}
		return errors.New("HTTP 429 secondary rate limit")
	}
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
	if rel.CheckReadiness(rawIssues, nil, time.Now()).Ready {
		t.Fatal("raw in_case issue should still fail raw CheckReadiness before effective projection")
	}
	eff := svc.EffectiveIssuesForReadiness(ctx, rel, rawIssues)
	if rep := rel.CheckReadiness(eff, nil, time.Now()); !rep.Ready {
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

func TestCloseExternalIssueOnRelease_RetriesTransientErrorAndSucceeds(t *testing.T) {
	origDelays := releaseIssueCloseRetryDelays
	releaseIssueCloseRetryDelays = []time.Duration{time.Millisecond, time.Millisecond}
	t.Cleanup(func() { releaseIssueCloseRetryDelays = origDelays })

	ctx := context.Background()
	st, err := jsonl.New(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	conn := &stubReleaseCloseConnector{
		name:          "github-nerv",
		zone:          zone.Secure,
		failRemaining: 1,
		failErr:       errors.New("HTTP 429 secondary rate limit"),
	}
	svc := NewService(st, nil)
	svc.connectors = map[string]port.ExternalConnector{conn.Name(): conn}

	rel := delivery.Release{
		ReleaseID: "REL-2026.12.24-v0.10.74",
		Version:   "v0.10.74",
		Zone:      zone.Secure,
	}
	iss := delivery.Issue{
		IssueID:         "ISS-RETRY-1",
		Title:           "Retry close on 429",
		Status:          delivery.IssueReleased,
		Zone:            zone.Secure,
		ActiveCaseID:    "CASE-NERV-495",
		ExternalRef:     "github:sayaya1090/nerv#495",
		SourceConnector: "github-nerv",
	}

	note, closed := svc.closeExternalIssueOnRelease(ctx, rel, iss)
	if !closed || note == "" {
		t.Fatalf("expected retry to succeed on 2nd attempt, got closed=%v note=%q", closed, note)
	}
	if len(conn.pushes) != 2 {
		t.Fatalf("expected 2 push attempts (1 transient 429 + 1 retry success), got %d", len(conn.pushes))
	}
}

func TestReconcilePendingReleaseCloses_HealsMissedExternalCloses(t *testing.T) {
	origPace := releaseIssueClosePaceDelay
	releaseIssueClosePaceDelay = time.Millisecond
	t.Cleanup(func() { releaseIssueClosePaceDelay = origPace })

	ctx := context.Background()
	st, err := jsonl.New(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	conn := &stubReleaseCloseConnector{name: "github-nerv", zone: zone.Secure}
	svc := NewService(st, nil)
	svc.connectors = map[string]port.ExternalConnector{conn.Name(): conn}

	// Seed a released issue whose initial external close failed (ClosedBySeat == "")
	// alongside an already-closed released issue (ClosedBySeat == "nerv-release").
	missed := delivery.Issue{
		IssueID:         "ISS-MISSED-495",
		Title:           "Missed close issue",
		Kind:            "bug",
		Severity:        delivery.SeverityMedium,
		Status:          delivery.IssueReleased,
		Zone:            zone.Secure,
		ActiveCaseID:    "CASE-NERV-495",
		ExternalRef:     "github:sayaya1090/nerv#495",
		SourceConnector: "github-nerv",
	}
	alreadyClosed := delivery.Issue{
		IssueID:         "ISS-DONE-573",
		Title:           "Already closed issue",
		Kind:            "feature",
		Severity:        delivery.SeverityMedium,
		Status:          delivery.IssueReleased,
		Zone:            zone.Secure,
		ActiveCaseID:    "CASE-NERV-573",
		ExternalRef:     "github:sayaya1090/nerv#573",
		SourceConnector: "github-nerv",
		ClosedBySeat:    "nerv-release",
	}
	if err := svc.UpdateIssue(ctx, missed); err != nil {
		t.Fatal(err)
	}
	if err := svc.UpdateIssue(ctx, alreadyClosed); err != nil {
		t.Fatal(err)
	}

	if svc.ReconcilePendingReleaseCloses(ctx, zone.Secure) != 0 || len(conn.pushes) != 0 {
		t.Fatal("unbound issue was closed")
	}
	rel := delivery.Release{ReleaseID: "REL-495", Zone: zone.Secure, State: delivery.ReleaseReleased, IncludedIssue: []string{missed.IssueID, alreadyClosed.IssueID}}
	raw, _ := json.Marshal(rel)
	if _, err := st.AppendGlobal(ctx, rel.Zone, ledger.Event{Type: ledger.ReleaseDeployed, Zone: rel.Zone, Actor: ledger.Actor{Kind: "manager", ID: "test"}, Data: raw}); err != nil {
		t.Fatal(err)
	}
	reconciled := svc.ReconcilePendingReleaseCloses(ctx, zone.Secure)
	if reconciled != 1 {
		t.Fatalf("expected 1 missed released issue reconciled, got %d", reconciled)
	}
	if len(conn.pushes) != 1 || conn.pushes[0].TargetRef != missed.ExternalRef || !conn.pushes[0].CloseIssue {
		t.Fatalf("expected exactly 1 close push for missed issue, got %+v", conn.pushes)
	}
	after, err := svc.ListIssues(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	if after[missed.IssueID].ClosedBySeat != "nerv-release" {
		t.Fatalf("expected ClosedBySeat=nerv-release after reconciliation, got %+v", after[missed.IssueID])
	}

	// Second call must be idempotent (0 additional pushes).
	if again := svc.ReconcilePendingReleaseCloses(ctx, zone.Secure); again != 0 {
		t.Fatalf("expected 0 reconciled on second pass, got %d", again)
	}
}

type faultyIssueLedgerStore struct {
	port.LedgerStore
	failReadGlobal   atomic.Bool
	failAppendGlobal atomic.Bool
}

func (f *faultyIssueLedgerStore) ReadGlobal(ctx context.Context, readerZone, streamZone zone.Zone, fromSeq int64) ([]ledger.Event, error) {
	if f.failReadGlobal.Load() {
		return nil, errors.New("injected delivery read failure")
	}
	return f.LedgerStore.ReadGlobal(ctx, readerZone, streamZone, fromSeq)
}

func (f *faultyIssueLedgerStore) AppendGlobal(ctx context.Context, streamZone zone.Zone, events ...ledger.Event) ([]int64, error) {
	if f.failAppendGlobal.Load() {
		return nil, errors.New("injected delivery write failure")
	}
	return f.LedgerStore.AppendGlobal(ctx, streamZone, events...)
}

func TestCompleteAutonomousVerified_SurfacesIssueListFailureAndRetriesViaInboxDecision(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	baseStore, err := jsonl.New(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	st := &faultyIssueLedgerStore{LedgerStore: baseStore}
	svc := NewService(st, nil)

	c, err := svc.OpenCase(ctx, "CASE-SYNC-LIST-258", "이슈 조회 실패 노출 및 재시도 검증", zone.Secure, 30, 1.0)
	if err != nil {
		t.Fatal(err)
	}
	iss := delivery.Issue{
		IssueID:      "ISS-LIST-258",
		Title:        "Linked issue for list failure test",
		Kind:         "bug",
		Severity:     delivery.SeverityMedium,
		Status:       delivery.IssueInCase,
		Zone:         zone.Secure,
		ActiveCaseID: c.ID,
	}
	if err := svc.UpdateIssue(ctx, iss); err != nil {
		t.Fatal(err)
	}

	// Inject delivery read failure so ListIssues inside markLinkedIssuesVerified fails.
	st.failReadGlobal.Store(true)
	prURL := "https://github.com/sayaya1090/nerv/pull/2581"
	res, err := svc.completeAutonomousVerified(ctx, c, "magi", "sess-258", 5, "done", "sha123", prURL, "verified")
	if err != nil {
		t.Fatalf("completeAutonomousVerified should keep case verified even when issue sync fails: %v", err)
	}
	if res.ResultingHillState != caseflow.Verified {
		t.Fatalf("expected Verified state, got %s", res.ResultingHillState)
	}
	if !strings.Contains(res.IssueSyncError, "injected delivery read failure") {
		t.Fatalf("expected IssueSyncError to surface list failure, got %q", res.IssueSyncError)
	}

	// Operator-visible case output must record the failure.
	outputs, err := svc.ListCaseAgentOutputs(ctx, c.ID, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	foundOutput := false
	for _, o := range outputs {
		if o.Mode == "issue_sync" && o.Status == "failed" && strings.Contains(o.RuntimeError, "injected delivery read failure") {
			foundOutput = true
			break
		}
	}
	if !foundOutput {
		t.Fatalf("expected failed issue_sync case output visible to operator, got %+v", outputs)
	}

	// Non-blocking Inbox decision with retry_issue_sync must be recorded.
	loaded, err := svc.LoadCase(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	var syncDecID string
	for _, d := range loaded.Decisions {
		if !d.Resolved && !d.BlockingCase && hasDecisionOption(d, "retry_issue_sync") && strings.Contains(strings.Join(d.TriedAndEvidence, " "), "injected delivery read failure") {
			syncDecID = d.DecisionID
			break
		}
	}
	if syncDecID == "" {
		t.Fatalf("expected unresolved non-blocking retry_issue_sync Inbox decision, got %+v", loaded.Decisions)
	}

	// Recover delivery store and retry ONLY issue sync via Inbox decision (no work/PR repeat).
	st.failReadGlobal.Store(false)
	if err := svc.ResolveDecision(ctx, c.ID, syncDecID, "retry_issue_sync"); err != nil {
		t.Fatalf("ResolveDecision(retry_issue_sync): %v", err)
	}

	after, err := svc.ListIssues(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	got := after[iss.IssueID]
	if got.Status != delivery.IssueVerified {
		t.Fatalf("expected issue status %q after sync retry, got %q", delivery.IssueVerified, got.Status)
	}
	if got.ExternalPRURLs["github:sayaya1090/nerv#2581"] != prURL {
		t.Fatalf("expected PR URL %q attached after sync retry, got %#v", prURL, got.ExternalPRURLs)
	}
	reloaded, err := svc.LoadCase(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reloaded.Decisions[syncDecID].Resolved {
		t.Fatal("expected retry_issue_sync decision to be marked resolved after sync succeeded")
	}
}

func TestCompleteAutonomousVerified_SurfacesIssueUpdateRetryFailureAndRetriesSyncOnly(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	baseStore, err := jsonl.New(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	st := &faultyIssueLedgerStore{LedgerStore: baseStore}
	svc := NewService(st, nil)

	c, err := svc.OpenCase(ctx, "CASE-SYNC-WRITE-258", "이슈 저장 재시도 실패 노출 및 단독 재시도 검증", zone.Secure, 30, 1.0)
	if err != nil {
		t.Fatal(err)
	}
	iss := delivery.Issue{
		IssueID:      "ISS-WRITE-258",
		Title:        "Linked issue for write retry failure test",
		Kind:         "bug",
		Severity:     delivery.SeverityMedium,
		Status:       delivery.IssueInCase,
		Zone:         zone.Secure,
		ActiveCaseID: c.ID,
	}
	if err := svc.UpdateIssue(ctx, iss); err != nil {
		t.Fatal(err)
	}

	// Inject persistent delivery write failure so both UpdateIssue and its internal retry fail.
	st.failAppendGlobal.Store(true)
	prURL := "https://github.com/sayaya1090/nerv/pull/2582"
	res, err := svc.completeAutonomousVerified(ctx, c, "magi", "sess-258w", 5, "done", "sha456", prURL, "verified")
	if err != nil {
		t.Fatalf("completeAutonomousVerified: %v", err)
	}
	if !strings.Contains(res.IssueSyncError, "ISS-WRITE-258") || !strings.Contains(res.IssueSyncError, "injected delivery write failure") {
		t.Fatalf("expected IssueSyncError with issue ID and write error, got %q", res.IssueSyncError)
	}

	loaded, err := svc.LoadCase(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	var syncDecID string
	for _, d := range loaded.Decisions {
		if !d.Resolved && hasDecisionOption(d, "retry_issue_sync") {
			syncDecID = d.DecisionID
			break
		}
	}
	if syncDecID == "" {
		t.Fatalf("expected open retry_issue_sync decision on write failure, got %+v", loaded.Decisions)
	}

	// While delivery write is still failing, retrying via ResolveDecision must fail and keep decision open.
	if err := svc.ResolveDecision(ctx, c.ID, syncDecID, "retry_issue_sync"); err == nil {
		t.Fatal("expected retry_issue_sync to return error while delivery writes still fail")
	}
	stillOpen, err := svc.LoadCase(ctx, c.ID)
	if err != nil || stillOpen.Decisions[syncDecID].Resolved {
		t.Fatalf("expected retry_issue_sync decision to remain unresolved after failed retry (err=%v)", err)
	}

	// Recover delivery write and retry via standalone SyncLinkedIssuesForVerifiedCase (no agent/PR repeat).
	st.failAppendGlobal.Store(false)
	if err := svc.SyncLinkedIssuesForVerifiedCase(ctx, c.ID); err != nil {
		t.Fatalf("SyncLinkedIssuesForVerifiedCase: %v", err)
	}

	after, err := svc.ListIssues(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	got := after[iss.IssueID]
	if got.Status != delivery.IssueVerified || got.ExternalPRURLs["github:sayaya1090/nerv#2582"] != prURL {
		t.Fatalf("expected verified issue with PR link after standalone sync retry, got %+v", got)
	}
	finalCase, err := svc.LoadCase(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !finalCase.Decisions[syncDecID].Resolved {
		t.Fatal("expected standalone SyncLinkedIssuesForVerifiedCase to auto-resolve open retry_issue_sync decision")
	}
}

type releaseTracker struct {
	fakeReleasePRConnector
	close *stubReleaseCloseConnector
}

func (f *releaseTracker) SupportsIssueClose(ref string) bool { return f.close.SupportsIssueClose(ref) }
func (f *releaseTracker) PushGovernanceStatus(ctx context.Context, p port.ExternalStatusPush) error {
	return f.close.PushGovernanceStatus(ctx, p)
}

func TestReleaseIssuePRAndRestart(t *testing.T) {
	ctx := t.Context()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	conn := &stubReleaseCloseConnector{name: "gh", zone: zone.Secure, failRemaining: 1, failErr: errors.New("HTTP 401 sensitive response")}
	tracker := &releaseTracker{fakeReleasePRConnector: fakeReleasePRConnector{name: "gh", target: conn.Target(), allowPush: true, prs: map[int]port.GitHubPRDetail{123: {Number: 123, Merged: true, State: "closed", HeadRef: "nerv/case-pr-1", BaseRef: "main", HeadSHA: "abcdef1234567890", MergeSHA: strings.Repeat("a", 40)}}}, close: conn}
	restart := func() *Service {
		return NewService(store, nil).WithRepositoryPorts(gitrepo.Local()).WithDeploymentTier("hybrid-zones").WithConnectors(map[string]port.ExternalConnector{"gh": tracker})
	}
	s := restart()
	c, err := s.OpenCase(ctx, "CASE-PR-1", "fix layout", zone.Secure, 30, 2)
	if err != nil {
		t.Fatal(err)
	}
	i := delivery.Issue{IssueID: "ISS-A", Title: "original", Kind: "bug", Severity: delivery.SeverityMedium, Zone: c.Zone, ActiveCaseID: c.ID, Status: delivery.IssueInCase, ExternalRef: "github:sayaya1090/nerv#10", SourceConnector: "gh"}
	j := i
	j.IssueID = "ISS-B"
	j.ActiveCaseID = ""
	j.ExternalRef = "github:sayaya1090/nerv#11"
	j.Status = delivery.IssueVerified
	excluded := j
	excluded.IssueID = "ISS-X"
	excluded.ExternalRef = "github:sayaya1090/nerv#12"
	if err := s.UpdateIssuesBatch(ctx, []delivery.Issue{i, j, excluded}); err != nil {
		t.Fatal(err)
	}
	pr := &fakePRConnector{name: "gh", target: conn.Target(), autoPR: true, allowPush: true}
	s.connectors["gh"] = pr
	s.cells = &fakePRCellProvider{slug: conn.Target()}
	get := func(id string) delivery.Issue {
		t.Helper()
		items, e := s.ListIssues(ctx, c.Zone)
		if e != nil {
			t.Fatal(e)
		}
		return items[id]
	}
	for range 2 {
		_, err = s.deliverCasePR(ctx, c, archetype.Seat{SeatID: "dev", RepoID: "repo", Zone: c.Zone}, "sess", "case_solve", port.Cell{RepoBacked: true, RepoID: "repo", HeadSHA: "abcdef1234567890"}, "main", "Fixes #10", pr, pr)
		if err != nil {
			t.Fatal(err)
		}
		got := get(i.IssueID)
		if got.Status != delivery.IssueInCase || len(got.ExternalPRRefs) != 1 || got.ExternalPRURLs["github:sayaya1090/nerv#123"] != "https://github.com/sayaya1090/nerv/pull/123" || !strings.Contains(pr.lastReq.Body, "\nRefs #10\n") || strings.Contains(pr.lastReq.Body, "Fixes #10") || strings.Contains(pr.lastReq.Body, "#11") {
			t.Fatal(got, pr.lastReq.Body)
		}
	}
	_, err = store.AppendCase(ctx, c.ID, ledger.Event{Type: ledger.HillMoved, CaseID: c.ID, Zone: c.Zone, Data: []byte(`{"from":"triage","to":"verified","reason":"done"}`)})
	if err != nil {
		t.Fatal(err)
	}
	s = restart()
	sha := strings.Repeat("a", 40)
	r := delivery.Release{ReleaseID: "REL-TEST-1127", Version: "v1.0.0", Title: "test", Zone: c.Zone, ReleaseBranch: "none", IncludedIssue: []string{j.IssueID}, IncludedCases: []string{c.ID}, TestSchedule: []delivery.TestMilestone{{MilestoneID: "ci", Title: "ci", Status: delivery.MilestonePassed, VerifiedSHA: sha}}, Deployment: delivery.DeploymentPlan{Environment: delivery.EnvStaging, CandidateSHA: sha, RollbackRef: "v0"}}
	if _, err = s.PlanRelease(ctx, r); err != nil {
		t.Fatal(err)
	}
	if _, err = s.DeployRelease(ctx, r.ReleaseID, strings.Repeat("b", 40)); err == nil || len(conn.pushes) != 0 {
		t.Fatal("invalid deployment closed issues", err)
	}
	if _, err = s.DeployRelease(ctx, r.ReleaseID, sha); err != nil {
		t.Fatal(err)
	}
	a := get(i.IssueID)
	if len(conn.pushes) != 2 || a.Status != delivery.IssueReleased || a.ClosedBySeat != "" || !strings.Contains(a.ResolutionNote, "HTTP 401") || strings.Contains(a.ResolutionNote, "sensitive") || get(j.IssueID).ClosedBySeat != "nerv-release" || get(excluded.IssueID).Status != delivery.IssueVerified {
		t.Fatal(a, conn.pushes)
	}
	s = restart()
	for _, want := range []int{1, 0} {
		if sum, err := s.PullExternalConnector(ctx, "gh"); err != nil || sum.IssuesUpdated != want {
			t.Fatal(sum, err)
		}
	}
	if len(conn.pushes) != 3 || conn.pushes[2].TargetRef != i.ExternalRef || get(i.IssueID).ClosedBySeat != "nerv-release" || len(get(i.IssueID).ExternalPRRefs) != 1 {
		t.Fatal(conn.pushes, get(i.IssueID))
	}
}

func TestReleaseCloseCaseGateRestart(t *testing.T) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tracker := &stubReleaseCloseConnector{name: "tracker", zone: zone.Secure}
	gh := &fakeBackMergeConnector{fakeReleasePRConnector: fakeReleasePRConnector{name: "gh", target: tracker.Target(), allowPush: true, mergeSHA: strings.Repeat("b", 40)}}
	restart := func() *Service {
		return NewService(st, nil).WithConnectors(map[string]port.ExternalConnector{"gh": gh, "tracker": tracker})
	}
	s := restart()
	i := delivery.Issue{IssueID: "ISS-CASE", Title: "pending", Kind: "bug", Severity: delivery.SeverityMedium, Zone: zone.Secure, Status: delivery.IssueVerified, ExternalRef: "github:sayaya1090/nerv#123", SourceConnector: "tracker"}
	r := delivery.Release{ReleaseID: "REL-CASE", State: delivery.ReleaseReleased, Version: "v1.0", Zone: i.Zone, ReleaseBranch: "release/v1.0", BaseBranch: "main", Deployment: delivery.DeploymentPlan{Connector: "gh"}, IncludedIssue: []string{i.IssueID}}
	r.BackMergeCaseID = backMergeCaseID(r)
	raw, _ := json.Marshal(r)
	if err := s.appendReleaseAndIssues(ctx, r, 0, ledger.Event{Type: ledger.ReleaseDeployed, Zone: r.Zone, Actor: ledger.Actor{Kind: "manager", ID: "test"}, Data: raw}, map[string]delivery.Issue{i.IssueID: i}); err != nil {
		t.Fatal(err)
	}
	// Simulate process exit between the terminal append and finishReleased.
	s = restart()
	if s.ReconcilePendingReleaseCloses(ctx, i.Zone) != 0 || len(tracker.pushes) != 0 {
		t.Fatal("premature close")
	}
	if res := s.BackMergeReleasedBranchToMain(ctx, r); !res.Merged {
		t.Fatal(res)
	}
	if len(tracker.pushes) != 1 || restart().ReconcilePendingReleaseCloses(ctx, i.Zone) != 0 {
		t.Fatal(tracker.pushes)
	}
}
