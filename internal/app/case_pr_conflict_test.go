package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type fakeConflictSyncCellProvider struct {
	fakePRCellProvider
	fetchedBranch string
	fetchedToken  string
	fetchSHA      string
	fetchErr      error
	mergeResult   port.PRConflictMergeResult
	mergeErr      error
}

func (f *fakeConflictSyncCellProvider) FetchRemoteBranch(_ context.Context, _, branch, token string) (string, error) {
	f.fetchedBranch = branch
	f.fetchedToken = token
	if f.fetchErr != nil {
		return "", f.fetchErr
	}
	return f.fetchSHA, nil
}

func (f *fakeConflictSyncCellProvider) AttemptPRBaseMerge(_ context.Context, _, _, headBranch, baseBranch, token string) (port.PRConflictMergeResult, error) {
	f.pushedBranch = headBranch
	f.pushedToken = token
	if f.mergeErr != nil {
		return port.PRConflictMergeResult{}, f.mergeErr
	}
	res := f.mergeResult
	if res.HeadBranch == "" {
		res.HeadBranch = headBranch
	}
	if res.BaseBranch == "" {
		res.BaseBranch = baseBranch
	}
	return res, nil
}

func (f *fakeConflictSyncCellProvider) PrepareConflictWorkCell(_ context.Context, _, _, _, _, _, _ string) (port.Cell, []string, error) {
	return port.Cell{RepoBacked: true, Branch: "nerv/work/conflict"}, f.mergeResult.ConflictedFiles, nil
}

func TestSyncAutoPRBaseRefFetchesOrFallsBack(t *testing.T) {
	t.Parallel()
	remoteSHA := "1111111111111111111111111111111111111111"
	cellProv := &fakeConflictSyncCellProvider{
		fakePRCellProvider: fakePRCellProvider{slug: "sayaya1090/nerv"},
		fetchSHA:           remoteSHA,
	}
	prConn := &fakePRConnector{
		name:      "github-nerv",
		target:    "sayaya1090/nerv",
		autoPR:    true,
		allowPush: true,
		token:     "tok_sync_test",
	}
	svc := &Service{
		cells: cellProv,
		connectorState: connectorState{
			connectors: map[string]port.ExternalConnector{
				"github-nerv": prConn,
			},
		},
	}

	got := svc.syncAutoPRBaseRef(context.Background(), "", "", "main")
	if got != remoteSHA {
		t.Fatalf("syncAutoPRBaseRef = %q, want %q", got, remoteSHA)
	}
	if cellProv.fetchedBranch != "main" || cellProv.fetchedToken != "tok_sync_test" {
		t.Fatalf("unexpected fetch args: branch=%q token=%q", cellProv.fetchedBranch, cellProv.fetchedToken)
	}

	// Already a 40-char SHA should not trigger another fetch.
	cellProv.fetchedBranch = ""
	if got := svc.syncAutoPRBaseRef(context.Background(), "", "", remoteSHA); got != remoteSHA {
		t.Fatalf("expected SHA passthrough, got %q", got)
	}
	if cellProv.fetchedBranch != "" {
		t.Fatalf("should not fetch when baseRef is already a commit SHA")
	}

	// Network failure falls back safely to local branch name.
	cellProv.fetchErr = errors.New("offline")
	if got := svc.syncAutoPRBaseRef(context.Background(), "", "", "main"); got != "main" {
		t.Fatalf("expected fallback to local main on fetch error, got %q", got)
	}
}

func TestResolveCasePRConflictAutoMergeAndConflictDelegation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}

	prConn := &fakePRConnector{
		name:      "github-nerv",
		target:    "sayaya1090/nerv",
		autoPR:    true,
		allowPush: true,
		token:     "tok_conflict",
	}
	cellProv := &fakeConflictSyncCellProvider{
		fakePRCellProvider: fakePRCellProvider{slug: "sayaya1090/nerv"},
	}

	svc := NewService(st, nil).WithDeploymentTier("hybrid-zones")
	svc.cells = cellProv
	svc.connectors = map[string]port.ExternalConnector{
		"github-nerv": prConn,
	}

	// Seed a secure case with a linked PR event.
	c, err := svc.OpenCase(ctx, "CASE-76", "A2A 2단계 교체", zone.Secure, 60, 5.0)
	if err != nil {
		t.Fatalf("OpenCase: %v", err)
	}
	prPayload, _ := json.Marshal(caseflow.CasePullRequest{
		Connector:  "github-nerv",
		Repo:       "sayaya1090/nerv",
		Number:     62,
		URL:        "https://github.com/sayaya1090/nerv/pull/62",
		HeadBranch: "nerv/case-76",
		BaseBranch: "main",
		HeadSHA:    "aaaa1111aaaa1111aaaa1111aaaa1111aaaa1111",
		Title:      "[CASE-76] A2A 2단계 교체",
	})
	if _, err := st.AppendCase(ctx, c.ID, ledger.Event{
		Type:   ledger.CasePRLinked,
		CaseID: c.ID,
		Zone:   zone.Secure,
		Actor:  ledger.Actor{Kind: "coordinator", ID: "auto_pr"},
		Data:   prPayload,
	}); err != nil {
		t.Fatal(err)
	}

	// 1) Clean auto-merge case.
	cellProv.mergeResult = port.PRConflictMergeResult{
		AutoMerged: true,
		Pushed:     true,
		HeadSHA:    "bbbb2222bbbb2222bbbb2222bbbb2222bbbb2222",
		BaseSHA:    "cccc3333cccc3333cccc3333cccc3333cccc3333",
	}
	res, err := svc.ResolveCasePRConflict(ctx, "CASE-76")
	if err != nil {
		t.Fatalf("ResolveCasePRConflict (auto_merged): %v", err)
	}
	if res.Status != "auto_merged" || !res.Pushed || res.HeadSHA != "bbbb2222bbbb2222bbbb2222bbbb2222bbbb2222" {
		t.Fatalf("unexpected auto_merged result: %+v", res)
	}
	if cellProv.pushedBranch != "nerv/case-76" || cellProv.pushedToken != "tok_conflict" {
		t.Fatalf("unexpected merge call args: branch=%q token=%q", cellProv.pushedBranch, cellProv.pushedToken)
	}

	// 2) Conflict case -> returns needs_agent with conflicted file list and targeted prompt.
	cellProv.mergeResult = port.PRConflictMergeResult{
		AutoMerged:      false,
		Pushed:          false,
		HeadSHA:         "aaaa1111aaaa1111aaaa1111aaaa1111aaaa1111",
		BaseSHA:         "cccc3333cccc3333cccc3333cccc3333cccc3333",
		ConflictedFiles: []string{"docs/ARCHITECTURE.md"},
	}
	res2, err := svc.ResolveCasePRConflict(ctx, "CASE-76")
	if err != nil {
		t.Fatalf("ResolveCasePRConflict (needs_agent): %v", err)
	}
	if res2.Status != "needs_agent" || res2.Pushed {
		t.Fatalf("expected needs_agent, got %+v", res2)
	}
	if len(res2.ConflictedFiles) != 1 || res2.ConflictedFiles[0] != "docs/ARCHITECTURE.md" {
		t.Fatalf("unexpected ConflictedFiles: %v", res2.ConflictedFiles)
	}
	if !strings.Contains(res2.SolvePrompt, "docs/ARCHITECTURE.md") || !strings.Contains(res2.SolvePrompt, "get_assignment") {
		t.Fatalf("expected SolvePrompt to mention conflicted file and get_assignment, got:\n%s", res2.SolvePrompt)
	}
}
