package app

import (
	"context"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type fakePRCellProvider struct {
	port.CellProvider
	slug         string
	pushedBranch string
	pushedSHA    string
	pushedToken  string
}

func (f *fakePRCellProvider) RemoteRepoSlug(_ context.Context, _ string) (string, error) {
	return f.slug, nil
}

func (f *fakePRCellProvider) PushWorkBranch(_ context.Context, c port.Cell, remoteBranch, token string) error {
	f.pushedBranch = remoteBranch
	f.pushedSHA = c.HeadSHA
	f.pushedToken = token
	return nil
}

type fakePRConnector struct {
	name      string
	target    string
	autoPR    bool
	allowPush bool
	token     string
	lastReq   port.CreatePRRequest
}

func (f *fakePRConnector) Name() string           { return f.name }
func (f *fakePRConnector) Provider() string       { return "github" }
func (f *fakePRConnector) Target() string         { return f.target }
func (f *fakePRConnector) Zone() zone.Zone        { return zone.Secure }
func (f *fakePRConnector) AutoPR() bool           { return f.autoPR }
func (f *fakePRConnector) AllowsPublicPush() bool { return f.allowPush }
func (f *fakePRConnector) PushAuthToken() string  { return f.token }
func (f *fakePRConnector) FetchOpenItems(_ context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, nil
}
func (f *fakePRConnector) VerifyAndParseWebhook(_ map[string]string, _ []byte) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, nil
}
func (f *fakePRConnector) PushGovernanceStatus(_ context.Context, _ port.ExternalStatusPush) error {
	return nil
}
func (f *fakePRConnector) CreatePullRequest(_ context.Context, req port.CreatePRRequest) (port.CreatedPR, error) {
	f.lastReq = req
	return port.CreatedPR{
		Number:  123,
		URL:     "https://github.com/" + f.target + "/pull/123",
		HeadRef: req.HeadBranch,
		BaseRef: req.BaseBranch,
	}, nil
}

func TestFindPRConnectorAndDeliverCasePR(t *testing.T) {
	t.Parallel()
	cellProv := &fakePRCellProvider{slug: "sayaya1090/nerv"}
	prConn := &fakePRConnector{
		name:      "github-nerv",
		target:    "sayaya1090/nerv",
		autoPR:    true,
		allowPush: true,
		token:     "tok_pr_secret",
	}
	svc := &Service{
		cells:      cellProv,
		repository: gitrepo.Local(),
		connectorState: connectorState{
			connectors: map[string]port.ExternalConnector{
				"github-nerv": prConn,
			},
		},
		workspaces: map[string]workspace.Workspace{
			"nerv": {ID: "nerv", Name: "NERV", Connectors: []string{"github-nerv"}},
		},
		caseRuntimeState: newCaseRuntimeState(),
	}

	conn, creator, ok := svc.findPRConnectorForRepo(context.Background(), "nerv", "nerv")
	if !ok || conn.Name() != "github-nerv" || creator == nil {
		t.Fatalf("expected github-nerv PR connector, got ok=%v", ok)
	}

	c := &caseflow.Case{
		ID:          "CASE-99",
		WorkspaceID: "nerv",
		Goal:        "PR 워크플로우 자동화",
		Zone:        zone.Secure,
	}
	seat := archetype.Seat{SeatID: "agy", Zone: zone.Secure, RepoID: "nerv"}
	committed := port.Cell{RepoBacked: true, RepoID: "nerv", HeadSHA: "abcdef1234567890"}

	created, err := svc.deliverCasePR(context.Background(), c, seat, "sess-1", "case_solve", committed, "main", "테스트 완료", conn, creator)
	if err != nil {
		t.Fatalf("deliverCasePR failed: %v", err)
	}
	if created.Number != 123 || created.URL != "https://github.com/sayaya1090/nerv/pull/123" {
		t.Fatalf("unexpected created PR: %+v", created)
	}
	if cellProv.pushedBranch != "nerv/case-99" || cellProv.pushedSHA != "abcdef1234567890" || cellProv.pushedToken != "tok_pr_secret" {
		t.Fatalf("unexpected push args: branch=%q sha=%q tok=%q", cellProv.pushedBranch, cellProv.pushedSHA, cellProv.pushedToken)
	}
	if prConn.lastReq.HeadBranch != "nerv/case-99" || prConn.lastReq.BaseBranch != "main" || !strings.Contains(prConn.lastReq.Title, "CASE-99") {
		t.Fatalf("unexpected PR request: %+v", prConn.lastReq)
	}
	var outs []CaseAgentOutputEntry
	for _, list := range svc.memCaseOutputs {
		outs = append(outs, list...)
	}
	if len(outs) != 1 {
		t.Fatalf("expected 1 auto_pr output record, got %d: %+v", len(outs), outs)
	}
	if outs[0].Mode != "auto_pr" || outs[0].RequestSummary != "" || outs[0].Delegate != "nerv" {
		t.Fatalf("expected Mode=auto_pr, empty RequestSummary, Delegate=nerv; got %+v", outs[0])
	}
	if !strings.Contains(outs[0].Excerpt, created.URL) || !strings.Contains(outs[0].Excerpt, prConn.lastReq.Title) {
		t.Fatalf("expected auto_pr excerpt to include PR title and URL, got %q", outs[0].Excerpt)
	}
}
