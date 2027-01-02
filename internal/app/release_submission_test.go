package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// Real linked worktrees, checkpoint refs and merges. Replace only the remote.
type releaseTestCells struct {
	*cell.MultiRepoProvider
	tip, pushed string
	beforeFetch func()
}

func (p *releaseTestCells) RemoteWorkHead(context.Context, string, string, string) (string, error) {
	return p.pushed, nil
}
func (p *releaseTestCells) PushWorkBranchExpected(ctx context.Context, c port.Cell, b, t, expected string) error {
	if p.pushed != expected {
		return fmt.Errorf("changed")
	}
	return p.PushWorkBranch(ctx, c, b, t)
}
func (p *releaseTestCells) RemoteRepoSlug(context.Context, string) (string, error) {
	return "org/repo", nil
}
func (p *releaseTestCells) EnsureRemoteReleaseBranch(context.Context, string, string, string, string) (string, error) {
	return p.tip, nil
}
func (p *releaseTestCells) FetchRemoteBranch(_ context.Context, _, branch, _ string) (string, error) {
	if strings.HasPrefix(branch, "nerv/") {
		return p.pushed, nil
	}
	if p.beforeFetch != nil {
		p.beforeFetch()
	}
	return p.tip, nil
}
func (p *releaseTestCells) PushWorkBranch(_ context.Context, c port.Cell, _, _ string) error {
	p.pushed = c.HeadSHA
	return nil
}
func (p *releaseTestCells) PushWorkBranchFF(ctx context.Context, c port.Cell, b, t string) error {
	return p.PushWorkBranch(ctx, c, b, t)
}

type submissionRemote struct {
	*fakeReleasePRConnector
	creator *fakePRConnector
	cells   *releaseTestCells
}

func (f *submissionRemote) AutoPR() bool          { return true }
func (f *submissionRemote) PushAuthToken() string { return "" }
func (f *submissionRemote) CreatePullRequest(ctx context.Context, r port.CreatePRRequest) (port.CreatedPR, error) {
	return f.creator.CreatePullRequest(ctx, r)
}
func (f *submissionRemote) GetPullRequestDetail(ctx context.Context, n int) (port.GitHubPRDetail, error) {
	return f.GetLivePullRequestSummary(ctx, n)
}
func (f *submissionRemote) GetLivePullRequestSummary(_ context.Context, n int) (port.GitHubPRDetail, error) {
	return port.GitHubPRDetail{Number: n, HeadRepo: f.target, HeadRef: "nerv/case-resume", BaseRef: testDedicatedBranch, State: "open", HeadSHA: f.cells.pushed, BaseSHA: f.cells.tip}, nil
}

type releaseTestWorker struct {
	timeoutThenReportDelegate
	run func(context.Context, port.ExecuteRequest) error
}

func (d *releaseTestWorker) Execute(ctx context.Context, r port.ExecuteRequest) (port.RunOutput, error) {
	return port.RunOutput{Text: "resolved and verified in assigned checkout"}, d.run(ctx, r)
}

func TestReleaseSubmission(t *testing.T) {
	for _, scenario := range []string{"1604-resume", "1604-advance", "1604-limit", "clean", "conflict", "generated", "move", "lateMove", "interrupt", "unresolved"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			worker := &releaseTestWorker{}
			judge := &strictWorktreeJudge{}
			s, repo := setupCheckpointTestEnv(t, worker, judge)
			git := func(args ...string) string {
				t.Helper()
				cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=test", "-c", "user.email=t@example.com"}, args...)...)
				o, e := cmd.CombinedOutput()
				if e != nil {
					t.Fatalf("git %v: %v %s", args, e, o)
				}
				return strings.TrimSpace(string(o))
			}
			write := func(dir, name, data string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, name), []byte(data+"\n"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			tip := func(name, value string) string {
				write(repo, name, value)
				git("add", name)
				git("commit", "-m", value)
				return git("rev-parse", "HEAD")
			}
			base := git("rev-parse", "HEAD")
			checkpoint := tip("README.md", "draft")
			git("checkout", "-b", "candidate", base)
			p := &releaseTestCells{MultiRepoProvider: s.cells.(*cell.MultiRepoProvider)}
			p.tip = tip("asset.js", "v2")
			conflict := scenario == "conflict" || scenario == "interrupt" || scenario == "unresolved"
			if conflict {
				p.tip = tip("README.md", "upstream")
			}
			s.cells = p
			conn := &fakePRConnector{name: "gh", target: "org/repo", autoPR: true, allowPush: true}
			s.WithConnectors(map[string]port.ExternalConnector{"gh": &submissionRemote{&fakeReleasePRConnector{name: "gh", target: "org/repo", allowPush: true}, conn, p}})
			c, e := s.OpenCase(ctx, "CASE-RESUME", "resume", zone.Secure, 45, 2)
			if e != nil {
				t.Fatal(e)
			}
			r := delivery.Release{ReleaseID: "REL-SCOPE", Version: "9.1", ReleaseBranch: testDedicatedBranch, BaseBranch: "main", Zone: zone.Secure, Title: "dedicated", TestSchedule: []delivery.TestMilestone{{MilestoneID: "qa", Title: "qa", Status: delivery.MilestonePassed}}, Deployment: delivery.DeploymentPlan{Connector: "gh", CandidateSHA: p.tip, Environment: delivery.EnvStaging, RollbackRef: "v9"}}
			if _, e = s.PlanRelease(ctx, r); e != nil {
				t.Fatal(e)
			}
			if _, e = s.UpdateReleasePlan(ctx, r.ReleaseID, ReleasePlanPatch{HasCases: true, IncludedCases: []string{c.ID}}); e != nil {
				t.Fatal(e)
			}
			k := caseCheckpoint{Step: "case_solve", Seat: "magi", Session: "old", Repo: "default", Branch: testDedicatedBranch}
			ordinary := scenario == "1604-resume" || scenario == "1604-advance"
			if ordinary {
				p.pushed = checkpoint
				data, _ := json.Marshal(caseflow.CasePullRequest{Number: 123, Connector: "gh", Repo: "org/repo", HeadBranch: casePRBranchName(c.ID), BaseBranch: testDedicatedBranch, HeadSHA: checkpoint, URL: "https://github.com/org/repo/pull/123"})
				if _, e = s.store.AppendCase(ctx, c.ID, ledger.Event{Type: ledger.CasePRLinked, CaseID: c.ID, Zone: c.Zone, Data: data}); e != nil {
					t.Fatal(e)
				}
			} else if e = k.record(ctx, s, c, port.Cell{BaseSHA: base, HeadSHA: checkpoint}); e != nil {
				t.Fatal(e)
			}
			if scenario == "lateMove" {
				p.beforeFetch = func() {
					if len(judge.calls) == 1 {
						p.beforeFetch = nil
						p.tip = tip("moved", "new")
					}
				}
			}
			calls := 0
			worker.run = func(ctx context.Context, req port.ExecuteRequest) error {
				calls++
				read := func(name string) string {
					b, _ := os.ReadFile(filepath.Join(req.CellPath, name))
					return strings.TrimSpace(string(b))
				}
				if !strings.Contains(req.DirectPrompt, p.tip) || read("asset.js") != "v2" || !strings.Contains(read("README.md"), "draft") {
					return fmt.Errorf("wrong checkout %q %q: %s", read("asset.js"), read("README.md"), req.DirectPrompt)
				}
				if conflict {
					if !strings.Contains(read("README.md"), "<<<<<<<") {
						return fmt.Errorf("missing conflict")
					}
					if scenario == "interrupt" && calls == 1 {
						return errCaseTimeExhausted
					}
					if scenario != "unresolved" {
						write(req.CellPath, "README.md", "upstream + draft")
					}
				}
				if (scenario == "move" || scenario == "lateMove") && calls == 2 && read("moved") != "new" {
					return fmt.Errorf("stale tip")
				}
				write(req.CellPath, "bundle", "v2 + draft")
				write(req.CellPath, "ci-browser-files.txt", "regression")
				submit := port.CasePeerTools(ctx)
				args := json.RawMessage(fmt.Sprintf(`{"key":"test%d","report":"verified checkout %s"}`, calls, p.tip+" "+fmt.Sprint(calls)))
				if _, err := submit(ctx, "submit_result", args); err != nil {
					return err
				}
				if scenario == "generated" {
					write(req.CellPath, "bundle", fmt.Sprintf("untested %d", calls))
				}
				if scenario == "1604-limit" {
					p.tip = tip("move", fmt.Sprint(calls))
				}
				if scenario == "1604-advance" && calls == 1 {
					git("checkout", "-b", "external", checkpoint)
					p.pushed = tip("external.txt", "external")
					git("checkout", "candidate")
				}
				if scenario == "move" && calls == 1 {
					p.tip = tip("moved", "new")
				}
				return nil
			}
			req := AutonomousSolveRequest{CaseID: c.ID, SeatID: "magi", SessionID: "resume", TargetBranch: testDedicatedBranch}
			res, e := s.SolveCaseAutonomously(ctx, req)
			if scenario == "1604-limit" && e != nil && strings.Contains(e.Error(), "재통합 한도") {
				e = nil
			}
			if e != nil {
				t.Fatal(e)
			}
			if scenario == "interrupt" {
				paused, _ := s.LoadCase(ctx, c.ID)
				for _, d := range paused.Decisions {
					if !d.Resolved && d.BlockingCase {
						if e = s.ResolveDecision(ctx, c.ID, d.DecisionID, "extend_15m"); e != nil {
							t.Fatal(e)
						}
					}
				}
				res, e = s.SolveCaseAutonomously(ctx, req)
				if e != nil {
					t.Fatal(e)
				}
			}
			if scenario == "1604-limit" {
				if calls != 3 || p.pushed != "" || len(judge.calls) != 0 {
					t.Fatalf("retry budget calls=%d result=%+v", calls, res)
				}
				return
			}
			if ordinary {
				git("merge-base", "--is-ancestor", checkpoint, p.pushed)
				git("merge-base", "--is-ancestor", p.tip, p.pushed)
				if conn.lastReq.HeadBranch != "" || git("show", p.pushed+":bundle") != "v2 + draft" || len(judge.calls) == 0 {
					t.Fatal(res)
				}
				if scenario == "1604-advance" && (calls != 2 || git("show", p.pushed+":external.txt") != "external") {
					t.Fatal(calls, res)
				}
				return
			}
			if scenario == "generated" || scenario == "unresolved" {
				if calls < 1 || p.pushed != "" || conn.lastReq.HeadBranch != "" || len(judge.calls) != 0 {
					t.Fatalf("unverified delivery %+v calls=%d", res, calls)
				}
				return
			}
			if p.pushed == "" || conn.lastReq.BaseBranch != testDedicatedBranch || len(judge.calls) == 0 {
				t.Fatalf("missing PR: %+v calls=%d judge=%d", res, calls, len(judge.calls))
			}
			git("merge-base", "--is-ancestor", checkpoint, p.pushed)
			git("merge-base", "--is-ancestor", p.tip, p.pushed)
			if git("show", p.pushed+":bundle") != "v2 + draft" || git("show", p.pushed+":ci-browser-files.txt") != "regression" {
				t.Fatal("assets omitted")
			}
			if (scenario == "move" || scenario == "lateMove") && calls != 2 {
				t.Fatal(calls)
			}
			outputs, err := s.ListCaseAgentOutputs(ctx, c.ID, zone.Secure)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, o := range outputs {
				if strings.Contains(o.Excerpt, "verified_tree="+git("rev-parse", p.pushed+"^{tree}")) && strings.Contains(o.Excerpt, "ci-browser-files.txt") && strings.Contains(o.Excerpt, p.tip) {
					found = true
				}
			}
			if !found {
				t.Fatal("missing tree audit")
			}
			t.Logf("candidate=%s checkpoint=%s submitted=%s calls=%d PR=%s", p.tip, checkpoint, p.pushed, calls, conn.lastReq.HeadBranch)
		})
	}
}
