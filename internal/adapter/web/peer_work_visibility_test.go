package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type webPeerTestRunner struct{}

func (webPeerTestRunner) RunTaskChecks(context.Context, string, pact.Task) ([]port.RunnerResult, error) {
	return nil, nil
}

type webPeerTestDelegate struct {
	run func(context.Context, port.ExecuteRequest) (port.RunOutput, error)
}

func (d *webPeerTestDelegate) Name() string        { return "magi" }
func (d *webPeerTestDelegate) ModelFamily() string { return "magi" }
func (d *webPeerTestDelegate) Execute(ctx context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	return d.run(ctx, req)
}
func (d *webPeerTestDelegate) Consult(context.Context, port.ConsultRequest) (port.RunOutput, error) {
	return port.RunOutput{Text: "ok"}, nil
}
func (d *webPeerTestDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{Verdict: &port.VerifyVerdict{Passed: true, Summary: "ok"}}, nil
}
func (d *webPeerTestDelegate) Interrupt(context.Context, string) error { return nil }
func (d *webPeerTestDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{Delegate: "magi", Healthy: true}, nil
}
func (d *webPeerTestDelegate) TemplateCapabilities() []archetype.Capability {
	return []archetype.Capability{archetype.CapRepoRead, archetype.CapCellWrite}
}

func TestParentCaseHTTPViewIncludesPeerActiveRunsAndRecentOutputs(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	repo := t.TempDir()
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.name", "Test"},
		{"config", "user.email", "test@local.invalid"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, string(out))
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("init\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-m", "init"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, string(out))
		}
	}

	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cells, err := cell.NewMultiRepoProvider(map[string]string{"billing": repo}, "billing", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New()).WithRepositoryPorts(gitrepo.Local()).
		WithHomeDir(t.TempDir()).
		WithRepos(map[string]string{"billing": repo}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })

	peerStreaming := make(chan struct{})
	releasePeer := make(chan struct{})
	ownerCalls := 0
	del := &webPeerTestDelegate{
		run: func(runCtx context.Context, r port.ExecuteRequest) (port.RunOutput, error) {
			if r.Task.Seat == "peer-b" {
				if r.OnOutput != nil {
					r.OnOutput("[tool] grep_search handler\n실시간 핸드오프 진행 중")
				}
				close(peerStreaming)
				select {
				case <-releasePeer:
				case <-runCtx.Done():
					return port.RunOutput{}, runCtx.Err()
				}
				return port.RunOutput{Text: "피어 완료 보고서", TokensUsed: 90, DurationMS: 25}, nil
			}
			ownerCalls++
			if ownerCalls == 1 {
				tool := port.CasePeerTools(runCtx)
				args, _ := json.Marshal(map[string]string{
					"key":      "peer-check",
					"seat":     "peer-b",
					"request":  "핸들러 확인",
					"expected": "확인 결과",
				})
				if _, err := tool(runCtx, "request_work", args); err != nil {
					return port.RunOutput{}, err
				}
			}
			return port.RunOutput{Text: "부모 완료", TokensUsed: 60, DurationMS: 15}, nil
		},
	}
	svc.WithExecutionEngine(cells, webPeerTestRunner{}, map[string]port.DelegateAdapter{"magi": del})
	ep := zone.EndpointProfile{Name: "corp", Zone: zone.Secure, Harnesses: []string{"magi"}, BaseURL: "http://127.0.0.1:8080/v1", FallbackModel: "m1", ApprovedForSecure: true}
	svc.WithEndpoints([]zone.EndpointProfile{ep})
	for _, seatID := range []string{"owner", "peer-b"} {
		if err := svc.ProvisionSeat(ctx, archetype.Seat{
			SeatID: seatID, ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure,
			RepoID: "billing", Delegate: "magi", EndpointProfile: "corp", Model: "m1",
			AllowedNamespaces: []string{"services/**"},
		}, ep); err != nil {
			t.Fatal(err)
		}
	}
	c, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID: "CASE-WEB-PEER", Goal: "웹 부모 케이스 핸드오프 표시",
		AssignedSeat: "owner", AssignedSession: "owner-sess", Zone: zone.Secure,
		MaxMinutes: 3, MaxCostUSD: 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	srv, err := web.NewServer(svc, st, web.Config{SessionToken: "mgr-tok", OpenToken: "open-tok"})
	if err != nil {
		t.Fatal(err)
	}

	solveErrCh := make(chan error, 1)
	go func() {
		_, sErr := svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{CaseID: c.ID})
		solveErrCh <- sErr
	}()

	select {
	case <-peerStreaming:
	case sErr := <-solveErrCh:
		t.Fatalf("solve finished early: %v", sErr)
	case <-ctx.Done():
		t.Fatal("timed out waiting for peer streaming")
	}

	getJSON := func(path string, dst any) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "127.0.0.1:8080"
		req.Header.Set("Authorization", "Bearer mgr-tok")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", path, rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), dst); err != nil {
			t.Fatalf("decode %s: %v", path, err)
		}
	}

	// 1. While running: /api/cases must expose live peer active_run on the parent case.
	var casesLive struct {
		Cases []struct {
			CaseID     string              `json:"case_id"`
			ActiveRuns []app.ActiveRunInfo `json:"active_runs"`
		} `json:"cases"`
	}
	getJSON("/api/cases?zone=secure&view=full", &casesLive)
	var parentHasLivePeer bool
	for _, row := range casesLive.Cases {
		if row.CaseID != "CASE-WEB-PEER" {
			continue
		}
		for _, ar := range row.ActiveRuns {
			if ar.Mode == "peer" && ar.SeatID == "peer-b" && strings.Contains(ar.LatestOutput, "실시간 핸드오프 진행 중") {
				parentHasLivePeer = true
			}
		}
	}
	if !parentHasLivePeer {
		t.Fatalf("expected parent case CASE-WEB-PEER active_runs to contain live peer run, got %+v", casesLive.Cases)
	}

	// 2. While running: /api/seats must expose live peer output in inquiries[peer-b].
	var seatsLive struct {
		Inquiries map[string][]app.SeatInquiry `json:"inquiries"`
	}
	getJSON("/api/seats?zone=secure", &seatsLive)
	var dockHasLivePeer bool
	for _, inq := range seatsLive.Inquiries["peer-b"] {
		if inq.Status == "running" && strings.Contains(inq.Answer, "실시간 핸드오프 진행 중") {
			dockHasLivePeer = true
		}
	}
	if !dockHasLivePeer {
		t.Fatalf("expected /api/seats inquiries[peer-b] to include live peer output, got %+v", seatsLive.Inquiries["peer-b"])
	}

	// Complete the peer handoff and wait for solve to finish.
	close(releasePeer)
	if sErr := <-solveErrCh; sErr != nil {
		t.Fatalf("SolveCaseAutonomously failed: %v", sErr)
	}

	// 3. After completion: /api/cases must include completed peer output in parent's recent_outputs.
	var casesDone struct {
		Cases []struct {
			CaseID        string                     `json:"case_id"`
			RecentOutputs []app.CaseAgentOutputEntry `json:"recent_outputs"`
		} `json:"cases"`
	}
	getJSON("/api/cases?zone=secure&view=full", &casesDone)
	var parentHasCompletedPeer bool
	for _, row := range casesDone.Cases {
		if row.CaseID != "CASE-WEB-PEER" {
			continue
		}
		for _, ro := range row.RecentOutputs {
			if ro.Mode == "peer" && ro.SeatID == "peer-b" && strings.Contains(ro.Excerpt, "피어 완료 보고서") {
				parentHasCompletedPeer = true
			}
		}
	}
	if !parentHasCompletedPeer {
		t.Fatalf("expected parent case CASE-WEB-PEER recent_outputs to contain completed peer output, got %+v", casesDone.Cases)
	}
}
