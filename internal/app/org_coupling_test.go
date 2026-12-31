package app

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type panicJudgeProvider struct{}

func (panicJudgeProvider) Judge(context.Context, string, any) (port.Judgment, error) {
	panic("ComputeOrgCoupling must never invoke any LLM/Judge")
}

func initTestGitRepoForOrgCoupling(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-b", "main")
	return dir
}

func commitFilesInRepo(t *testing.T, dir, msg string, files map[string]string) string {
	t.Helper()
	for rel, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", full, err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", full, err)
		}
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	run("add", ".")
	run("commit", "-m", msg)
	sha := run("rev-parse", "HEAD")
	return sha[:len(sha)-1]
}

func TestClassifyRepoArea_LongestPrefixAndDepthTwoFallback(t *testing.T) {
	t.Parallel()
	bounds := []string{"internal/app", "internal/adapter", "internal/adapter/web"}
	cases := []struct {
		path string
		want string
	}{
		{"internal/adapter/web/server.go", "internal/adapter/web"},
		{"internal/adapter/store/jsonl/store.go", "internal/adapter"},
		{"internal/app/org_coupling.go", "internal/app"},
		{"clients/web/ui/seats-ui/Seats.java", "clients/web"},
		{"docs/ORG_OPTIMIZATION.md", "docs"},
		{"README.md", "."},
	}
	for _, tc := range cases {
		if got := ClassifyRepoArea(tc.path, bounds); got != tc.want {
			t.Errorf("ClassifyRepoArea(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

func TestComputeOrgCoupling_AcceptanceCriteria(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}

	repoA := initTestGitRepoForOrgCoupling(t)
	repoB := initTestGitRepoForOrgCoupling(t)

	// Repo A commits:
	// CASE-1 (PR MergeSHA): touches internal/app and internal/adapter/web (2 PRs unioned)
	shaC1PR1 := commitFilesInRepo(t, repoA, "merge pr 1", map[string]string{
		"internal/app/a.go": "package app\n",
	})
	shaC1PR2 := commitFilesInRepo(t, repoA, "merge pr 2", map[string]string{
		"internal/adapter/web/w.go": "package web\n",
	})
	// CASE-2 (merge_commits_by_repo): touches internal/app only
	shaC2 := commitFilesInRepo(t, repoA, "integrate case 2", map[string]string{
		"internal/app/b.go": "package app\n",
	})
	// CASE-3 (Priority 3 checkpoint ONLY — must NOT enter confirmed coupling!)
	shaC3Checkpoint := commitFilesInRepo(t, repoA, "wip checkpoint", map[string]string{
		"internal/adapter/web/wip.go": "package web\n",
	})
	// CASE-4 (Priority 4 commit message grep ONLY — must NOT enter confirmed coupling!)
	_ = commitFilesInRepo(t, repoA, "nerv(CASE-4): fallback commit message match", map[string]string{
		"clients/web/ui/app.js": "// js\n",
	})
	// Repo B commit for CASE-5 (same relative path internal/app as repoA — must be distinct domain!)
	shaC5 := commitFilesInRepo(t, repoB, "repoB change", map[string]string{
		"internal/app/other.go": "package app\n",
	})

	svc := NewService(st, declass.New()).WithRepositoryPorts(gitrepo.Local()).
		WithRepos(map[string]string{"repoA": repoA, "repoB": repoB}).
		WithRepoModuleBoundaries(map[string][]string{
			"repoA": {"internal/app", "internal/adapter", "internal/adapter/web"},
			"repoB": {"internal/app"},
		}).
		WithOrgOptimizationPolicy(OrgOptimizationPolicy{WindowDays: 30, MinSamples: 20, DeferCooldownDays: 14})
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-a": {ID: "ws-a", Name: "WS A", Repositories: []string{"repoA", "repoB"}, Seats: []string{"shared-seat", "seat-b"}},
		"ws-b": {ID: "ws-b", Name: "WS B", Repositories: []string{"repoA"}, Seats: []string{"shared-seat"}},
	})
	svc.WithJudges(map[zone.Zone]port.JudgmentProvider{
		zone.Secure: panicJudgeProvider{},
	})

	// Register seats directly in global ledger
	baseTS := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	for _, sr := range []archetype.Seat{
		{SeatID: "shared-seat", ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure, RepoID: "repoA"},
		{SeatID: "seat-b", ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure, RepoID: "repoB"},
	} {
		raw, _ := json.Marshal(sr)
		if _, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.SeatProvisioned, Zone: zone.Secure, TS: baseTS, Data: raw}); err != nil {
			t.Fatalf("append seat: %v", err)
		}
	}

	appendCaseEv := func(cid string, typ ledger.Type, ts time.Time, payload any) {
		t.Helper()
		raw, _ := json.Marshal(payload)
		if _, err := st.AppendCase(ctx, cid, ledger.Event{Type: typ, Zone: zone.Secure, CaseID: cid, TS: ts, Data: raw}); err != nil {
			t.Fatalf("append %s %s: %v", cid, typ, err)
		}
	}

	// CASE-1: ws-a, 2 PRs unioned -> repoA:internal/app + repoA:internal/adapter/web, with duplicate run_id and handoff
	appendCaseEv("CASE-1", ledger.CaseOpened, baseTS, map[string]any{
		"case_id": "CASE-1", "goal": "c1", "zone": "secure", "workspace_id": "ws-a", "assigned_seat": "shared-seat", "max_minutes": 30, "max_cost_usd": 10.0,
	})
	toks := 1500
	appendCaseEv("CASE-1", ledger.CellCompleted, baseTS.Add(2*time.Minute), map[string]any{
		"run_id": "run-dup-1", "task_id": "t1", "seat": "shared-seat", "status": "completed", "tokens_used": toks, "duration_ms": int64(30000),
	})
	appendCaseEv("CASE-1", ledger.CellCompleted, baseTS.Add(5*time.Minute), map[string]any{
		"run_id": "run-handoff-2", "task_id": "t2", "seat": "seat-b", "status": "completed", "duration_ms": int64(20000),
	})
	appendCaseEv("CASE-1", ledger.CasePRLinked, baseTS.Add(6*time.Minute), caseflow.CasePullRequest{
		Repo: "repoA", Number: 1, MergeSHA: shaC1PR1,
	})
	appendCaseEv("CASE-1", ledger.CasePRLinked, baseTS.Add(7*time.Minute), caseflow.CasePullRequest{
		Repo: "repoA", Number: 2, MergeSHA: shaC1PR2,
	})
	appendCaseEv("CASE-1", ledger.HillMoved, baseTS.Add(8*time.Minute), map[string]any{"to": "verified"})

	// CASE-2: ws-a, Priority 2 merge_commits_by_repo -> repoA:internal/app ONLY, plus duplicate run_id "run-dup-1" (must NOT double count!)
	appendCaseEv("CASE-2", ledger.CaseOpened, baseTS.Add(10*time.Minute), map[string]any{
		"case_id": "CASE-2", "goal": "c2", "zone": "secure", "workspace_id": "ws-a", "assigned_seat": "shared-seat", "max_minutes": 30, "max_cost_usd": 10.0,
	})
	appendCaseEv("CASE-2", ledger.CellCompleted, baseTS.Add(11*time.Minute), map[string]any{
		"run_id": "run-dup-1", "task_id": "t1", "seat": "shared-seat", "status": "completed", "tokens_used": 99999, "duration_ms": int64(1000),
	})
	appendCaseEv("CASE-2", ledger.HillMoved, baseTS.Add(12*time.Minute), map[string]any{
		"to": "verified", "merge_commits_by_repo": map[string]string{"repoA": shaC2},
	})

	// CASE-3: ws-a, Priority 3 checkpoint only -> must be in SupportingEvidence, NOT ConfirmedCaseSamples
	appendCaseEv("CASE-3", ledger.CaseOpened, baseTS.Add(15*time.Minute), map[string]any{
		"case_id": "CASE-3", "goal": "c3", "zone": "secure", "workspace_id": "ws-a", "assigned_seat": "shared-seat", "max_minutes": 30, "max_cost_usd": 10.0,
	})
	appendCaseEv("CASE-3", ledger.CellCheckpoint, baseTS.Add(16*time.Minute), map[string]any{
		"repo_id": "repoA", "commit_sha": shaC3Checkpoint,
	})
	appendCaseEv("CASE-3", ledger.HillMoved, baseTS.Add(17*time.Minute), map[string]any{"to": "verified"})

	// CASE-4: ws-a, Priority 4 commit message candidate only -> SupportingEvidence, NOT ConfirmedCaseSamples
	appendCaseEv("CASE-4", ledger.CaseOpened, baseTS.Add(20*time.Minute), map[string]any{
		"case_id": "CASE-4", "goal": "c4", "zone": "secure", "workspace_id": "ws-a", "assigned_seat": "shared-seat", "max_minutes": 30, "max_cost_usd": 10.0,
	})
	appendCaseEv("CASE-4", ledger.HillMoved, baseTS.Add(21*time.Minute), map[string]any{"to": "verified"})

	// CASE-5: ws-a, repoB -> repoB:internal/app (distinct from repoA:internal/app), missing tokens (must stay nil for seat-b!)
	appendCaseEv("CASE-5", ledger.CaseOpened, baseTS.Add(25*time.Minute), map[string]any{
		"case_id": "CASE-5", "goal": "c5", "zone": "secure", "workspace_id": "ws-a", "assigned_seat": "seat-b", "max_minutes": 30, "max_cost_usd": 10.0,
	})
	appendCaseEv("CASE-5", ledger.CasePRLinked, baseTS.Add(26*time.Minute), caseflow.CasePullRequest{
		Repo: "repoB", Number: 5, MergeSHA: shaC5,
	})
	appendCaseEv("CASE-5", ledger.HillMoved, baseTS.Add(27*time.Minute), map[string]any{"to": "verified"})

	// CASE-6: ws-a, non-repo case (no seat repo, no PR, no merge commit)
	appendCaseEv("CASE-6", ledger.CaseOpened, baseTS.Add(30*time.Minute), map[string]any{
		"case_id": "CASE-6", "goal": "non-repo", "zone": "secure", "workspace_id": "ws-a", "max_minutes": 30, "max_cost_usd": 10.0,
	})
	appendCaseEv("CASE-6", ledger.HillMoved, baseTS.Add(31*time.Minute), map[string]any{"to": "verified"})

	// CASE-7: ws-b (OTHER workspace using shared-seat) -> MUST be excluded from ws-a query!
	appendCaseEv("CASE-7", ledger.CaseOpened, baseTS.Add(35*time.Minute), map[string]any{
		"case_id": "CASE-7", "goal": "other ws", "zone": "secure", "workspace_id": "ws-b", "assigned_seat": "shared-seat", "max_minutes": 30, "max_cost_usd": 10.0,
	})
	appendCaseEv("CASE-7", ledger.CellCompleted, baseTS.Add(36*time.Minute), map[string]any{
		"run_id": "run-ws-b", "task_id": "t1", "seat": "shared-seat", "status": "completed", "tokens_used": 50000,
	})
	appendCaseEv("CASE-7", ledger.HillMoved, baseTS.Add(37*time.Minute), map[string]any{
		"to": "verified", "merge_commits_by_repo": map[string]string{"repoA": shaC2},
	})

	q := OrgCouplingQuery{Analyze: emptyPairFixture,
		NodeID:      "node-1",
		Zone:        zone.Secure,
		WorkspaceID: "ws-a",
		WindowDays:  30,
		Now:         baseTS.Add(2 * time.Hour),
	}
	snap1, err := svc.ComputeOrgCoupling(ctx, q)
	if err != nil {
		t.Fatalf("ComputeOrgCoupling: %v", err)
	}
	snap2, err := svc.ComputeOrgCoupling(ctx, q)
	if err != nil {
		t.Fatalf("ComputeOrgCoupling (repeat): %v", err)
	}
	if snap1.SnapshotID == "" || snap1.SnapshotID != snap2.SnapshotID {
		t.Fatalf("expected deterministic SnapshotID, got %q vs %q", snap1.SnapshotID, snap2.SnapshotID)
	}
	if snap1.ModelCalls != 0 {
		t.Fatalf("ModelCalls = %d, want 0", snap1.ModelCalls)
	}
	if snap1.ConfirmedCaseSamples != 3 {
		t.Fatalf("ConfirmedCaseSamples = %d, want 3 (CASE-1, CASE-2, CASE-5); refs=%v", snap1.ConfirmedCaseSamples, snap1.CaseRefs)
	}
	if snap1.NonRepoCases != 1 {
		t.Fatalf("NonRepoCases = %d, want 1 (CASE-6)", snap1.NonRepoCases)
	}

	// The plugin tests exercise ratios for these exact domain memberships.
	// Verify multi-repo distinction (repoB:internal/app exists separately from repoA:internal/app)
	domByID := map[string]OrgDomainSummary{}
	for _, d := range snap1.Domains {
		domByID[d.DomainID] = d
	}
	if !slices.Equal(domByID["repoA:internal/adapter/web"].CaseRefs, []string{"CASE-1"}) || !slices.Equal(domByID["repoA:internal/app"].CaseRefs, []string{"CASE-1", "CASE-2"}) || !slices.Equal(domByID["repoB:internal/app"].CaseRefs, []string{"CASE-5"}) {
		t.Fatalf("unexpected projection: %+v", domByID)
	}
	if domByID["repoA:internal/app"].CaseCount != 2 || domByID["repoB:internal/app"].CaseCount != 1 {
		t.Fatalf("multi-repo domain counts mismatch: %+v", domByID)
	}

	// Verify supporting evidence captured Priority 3 & 4 without polluting confirmed coupling
	hasCheckpoint, hasMsgCandidate := false, false
	for _, ev := range snap1.SupportingEvidence {
		if ev.CaseID == "CASE-3" && ev.Source == "cell_checkpoint" {
			hasCheckpoint = true
		}
		if ev.CaseID == "CASE-4" && ev.Source == "commit_message_candidate" {
			hasMsgCandidate = true
		}
	}
	if !hasCheckpoint || !hasMsgCandidate {
		t.Fatalf("expected Priority 3 & 4 in SupportingEvidence, got %+v", snap1.SupportingEvidence)
	}

	// Verify shared-seat isolation (ws-b's 50000 tokens & duplicate run-dup-1's 99999 tokens excluded)
	// and missing tokens on seat-b stay nil (not 0).
	seatByID := map[string]OrgSeatLoadRow{}
	for _, sr := range snap1.Seats {
		seatByID[sr.SeatID] = sr
	}
	shared := seatByID["shared-seat"]
	if !shared.SharedAcrossWorkspaces {
		t.Fatalf("expected shared-seat SharedAcrossWorkspaces=true")
	}
	if shared.TokensUsed == nil || *shared.TokensUsed != 1500 {
		t.Fatalf("shared-seat TokensUsed = %v, want 1500 (deduped & ws-a scoped)", shared.TokensUsed)
	}
	seatB := seatByID["seat-b"]
	if seatB.TokensUsed != nil {
		t.Fatalf("seat-b TokensUsed = %v, want nil (missing metrics must not be zero-filled)", *seatB.TokensUsed)
	}
	if len(snap1.Handoffs) != 1 || snap1.Handoffs[0].FromSeat != "shared-seat" || snap1.Handoffs[0].ToSeat != "seat-b" {
		t.Fatalf("expected 1 handoff shared-seat->seat-b, got %+v", snap1.Handoffs)
	}
}

type stubOrgPRConnector struct {
	port.ExternalConnector
	name    string
	target  string
	details map[int]port.GitHubPRDetail
}

func (c *stubOrgPRConnector) Name() string   { return c.name }
func (c *stubOrgPRConnector) Target() string { return c.target }
func (c *stubOrgPRConnector) GetPullRequestDetail(_ context.Context, number int) (port.GitHubPRDetail, error) {
	if d, ok := c.details[number]; ok {
		return d, nil
	}
	return port.GitHubPRDetail{}, os.ErrNotExist
}

func TestComputeOrgCoupling_ProductionLedgerMappingEmptyWorkspaceAndPartialCoverage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	repoA := initTestGitRepoForOrgCoupling(t)
	shaDirect := commitFilesInRepo(t, repoA, "direct merge", map[string]string{"internal/app/direct.go": "package app\n"})
	shaRelMerged := commitFilesInRepo(t, repoA, "release merged pr", map[string]string{"internal/adapter/web/rel.go": "package web\n"})
	shaConnRetro := commitFilesInRepo(t, repoA, "retro connector pr", map[string]string{"internal/app/retro.go": "package app\n"})

	svc := NewService(st, declass.New()).WithRepositoryPorts(gitrepo.Local()).
		WithRepos(map[string]string{"repoA": repoA}).
		WithRepoModuleBoundaries(map[string][]string{"repoA": {"internal/app", "internal/adapter/web"}}).
		WithConnectors(map[string]port.ExternalConnector{
			"gh-repoA": &stubOrgPRConnector{
				name:   "gh-repoA",
				target: "org/repoA",
				details: map[int]port.GitHubPRDetail{
					30: {Number: 30, Merged: true, MergeSHA: shaConnRetro},
				},
			},
		})
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-prod":  {ID: "ws-prod", Name: "Prod", Connectors: []string{"gh-repoA"}, Repositories: []string{"repoA"}, Seats: []string{"dev-1"}},
		"ws-empty": {ID: "ws-empty", Name: "Empty", Repositories: nil, Seats: nil},
	})

	baseTS := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	seatRaw, _ := json.Marshal(archetype.Seat{SeatID: "dev-1", ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure, RepoID: "repoA"})
	_, _ = st.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.SeatProvisioned, Zone: zone.Secure, TS: baseTS, Data: seatRaw})

	appendEv := func(cid string, typ ledger.Type, ts time.Time, payload any) {
		raw, _ := json.Marshal(payload)
		if _, err := st.AppendCase(ctx, cid, ledger.Event{Type: typ, Zone: zone.Secure, CaseID: cid, TS: ts, Data: raw}); err != nil {
			t.Fatalf("append %s: %v", cid, err)
		}
	}

	// 1. Real pipeline.go CaseClosed with `merge_commit_sha`
	appendEv("CASE-DIRECT", ledger.CaseOpened, baseTS, map[string]any{
		"case_id": "CASE-DIRECT", "goal": "direct", "zone": "secure", "workspace_id": "ws-prod", "assigned_seat": "dev-1", "max_minutes": 30, "max_cost_usd": 5.0,
	})
	appendEv("CASE-DIRECT", ledger.HillMoved, baseTS.Add(time.Minute), map[string]any{"to": "verified"})
	appendEv("CASE-DIRECT", ledger.CaseClosed, baseTS.Add(2*time.Minute), map[string]any{"resolution": "verified", "merge_commit_sha": shaDirect})

	// 2. Historical PR without MergeSHA on CasePRLinked, resolved via global `release.pr_merged`
	appendEv("CASE-RELMERGED", ledger.CaseOpened, baseTS.Add(3*time.Minute), map[string]any{
		"case_id": "CASE-RELMERGED", "goal": "rel merged", "zone": "secure", "workspace_id": "ws-prod", "assigned_seat": "dev-1", "max_minutes": 30, "max_cost_usd": 5.0,
	})
	appendEv("CASE-RELMERGED", ledger.CasePRLinked, baseTS.Add(4*time.Minute), caseflow.CasePullRequest{
		Connector: "gh-repoA", Repo: "org/repoA", Number: 20, HeadSHA: "deadbeef",
	})
	appendEv("CASE-RELMERGED", ledger.HillMoved, baseTS.Add(5*time.Minute), map[string]any{"to": "verified"})
	relMergedRaw, _ := json.Marshal(map[string]any{
		"release_id": "REL-1", "case_id": "CASE-RELMERGED", "connector": "gh-repoA", "repo": "org/repoA", "pr_number": 20, "merge_sha": shaRelMerged, "merged": true,
	})
	_, _ = st.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.ReleasePRMerged, Zone: zone.Secure, TS: baseTS.Add(6 * time.Minute), Data: relMergedRaw})

	// 3. Historical PR resolved retroactively via read-only connector GetPullRequestDetail
	appendEv("CASE-RETRO", ledger.CaseOpened, baseTS.Add(7*time.Minute), map[string]any{
		"case_id": "CASE-RETRO", "goal": "retro", "zone": "secure", "workspace_id": "ws-prod", "assigned_seat": "dev-1", "max_minutes": 30, "max_cost_usd": 5.0,
	})
	appendEv("CASE-RETRO", ledger.CasePRLinked, baseTS.Add(8*time.Minute), caseflow.CasePullRequest{
		Connector: "gh-repoA", Repo: "org/repoA", Number: 30, HeadSHA: "cafe0000",
	})
	appendEv("CASE-RETRO", ledger.HillMoved, baseTS.Add(9*time.Minute), map[string]any{"to": "verified"})

	// 4. Partial coverage case (1 valid PR + 1 unresolvable PR) -> MUST be excluded as partial_repo_file_coverage!
	appendEv("CASE-PARTIAL", ledger.CaseOpened, baseTS.Add(10*time.Minute), map[string]any{
		"case_id": "CASE-PARTIAL", "goal": "partial", "zone": "secure", "workspace_id": "ws-prod", "assigned_seat": "dev-1", "max_minutes": 30, "max_cost_usd": 5.0,
	})
	appendEv("CASE-PARTIAL", ledger.CasePRLinked, baseTS.Add(11*time.Minute), caseflow.CasePullRequest{
		Connector: "gh-repoA", Repo: "org/repoA", Number: 40, MergeSHA: shaDirect,
	})
	appendEv("CASE-PARTIAL", ledger.CasePRLinked, baseTS.Add(12*time.Minute), caseflow.CasePullRequest{
		Connector: "gh-repoA", Repo: "org/repoA", Number: 41, MergeSHA: "0000000000000000000000000000000000000000",
	})
	appendEv("CASE-PARTIAL", ledger.HillMoved, baseTS.Add(13*time.Minute), map[string]any{"to": "verified"})

	snap, err := svc.ComputeOrgCoupling(ctx, OrgCouplingQuery{Analyze: emptyPairFixture,
		NodeID: "node-1", Zone: zone.Secure, WorkspaceID: "ws-prod", Now: baseTS.Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("ComputeOrgCoupling(ws-prod): %v", err)
	}
	if snap.ConfirmedCaseSamples != 3 {
		t.Fatalf("ConfirmedCaseSamples = %d, want 3 (DIRECT, RELMERGED, RETRO); refs=%v excluded=%+v", snap.ConfirmedCaseSamples, snap.CaseRefs, snap.ExcludedCases)
	}
	if snap.MissingCoverageRate == nil || math.Abs(*snap.MissingCoverageRate-0.25) > 1e-9 {
		t.Fatalf("MissingCoverageRate = %v, want 0.25 (1 partial of 4 completed repo cases)", snap.MissingCoverageRate)
	}
	foundPartial := false
	for _, ex := range snap.ExcludedCases {
		if ex.CaseID == "CASE-PARTIAL" && ex.Reason == "partial_repo_file_coverage" {
			foundPartial = true
		}
	}
	if !foundPartial {
		t.Fatalf("expected CASE-PARTIAL excluded with partial_repo_file_coverage, got %+v", snap.ExcludedCases)
	}

	// 5. Empty workspace MUST NOT widen to node-wide repos or seats!
	emptySnap, err := svc.ComputeOrgCoupling(ctx, OrgCouplingQuery{Analyze: emptyPairFixture,
		NodeID: "node-1", Zone: zone.Secure, WorkspaceID: "ws-empty", Now: baseTS.Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("ComputeOrgCoupling(ws-empty): %v", err)
	}
	if len(emptySnap.RepoIDs) != 0 || len(emptySnap.Seats) != 0 {
		t.Fatalf("empty workspace widened scope: repos=%v seats=%+v", emptySnap.RepoIDs, emptySnap.Seats)
	}
}

// Host-only tests supply a successful empty response. No guest implementation is linked.
func emptyPairFixture(context.Context, []OrgDomainSummary) ([]OrgCouplingPair, error) {
	return []OrgCouplingPair{}, nil
}

func TestOrgCouplingRequiresScopedAnalyzer(t *testing.T) {
	svc := NewService(nil, nil)
	for _, q := range []OrgCouplingQuery{
		{Zone: zone.Secure, WorkspaceID: "one"},
		{Zone: zone.Open, WorkspaceID: "one", Analyze: emptyPairFixture},
		{Zone: zone.Secure, Analyze: emptyPairFixture},
	} {
		if _, err := svc.ComputeOrgCoupling(t.Context(), q); err != ErrCapabilityDenied {
			t.Fatalf("unguarded request: %v", err)
		}
	}
}
