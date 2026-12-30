package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestInboxDecisionContexts_PopulatesCaseAndReleaseBriefAndEnforcesZone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New())

	c, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID:         "CASE-CTX-1",
		Goal:       "결제 웹훅 타임아웃 수정",
		Details:    "외부 PG 웹훅 지연 시 5초 타임아웃으로 재시도 누락 발생",
		Zone:       zone.Secure,
		MaxMinutes: 60,
		MaxCostUSD: 5.0,
	})
	if err != nil {
		t.Fatal(err)
	}
	prRaw, err := json.Marshal(caseflow.CasePullRequest{
		Repo:   "sayaya1090/nerv",
		Number: 42,
		Title:  "fix: webhook timeout",
		URL:    "https://github.com/sayaya1090/nerv/pull/42",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendCase(ctx, c.ID, ledger.Event{
		Type:   ledger.CasePRLinked,
		CaseID: c.ID,
		Zone:   zone.Secure,
		Data:   prRaw,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveCaseSteps(c.ID, zone.Secure, []app.CaseStep{
		{StepID: "s1", Title: "원인 재현 테스트 작성", Status: "done"},
		{StepID: "s2", Title: "타임아웃 상향 및 검증", Status: "in_progress"},
	}); err != nil {
		t.Fatal(err)
	}

	rel := delivery.Release{
		ReleaseID:     "REL-CTX-1",
		Version:       "v1.2.0",
		Title:         "웹훅 안정화 릴리즈",
		Zone:          zone.Secure,
		State:         delivery.ReleaseTesting,
		IncludedCases: []string{c.ID},
		TargetIDs:     []string{"staging", "prod"},
		StageStates: map[string]delivery.ReleaseState{
			"staging": delivery.ReleaseReleased,
			"prod":    delivery.ReleaseReadyForDeploy,
		},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "ms_stg_1", StageID: "staging", Title: "Staging CI", Status: delivery.MilestonePassed},
			{MilestoneID: "ms_prd_1", StageID: "prod", Title: "Prod Readiness", Status: delivery.MilestonePassed},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvProduction,
			Strategy:     delivery.StrategyRolling,
			CandidateSHA: "abcdef1234567890abcdef1234567890abcdef12",
			RollbackRef:  "v1.1.9",
		},
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatal(err)
	}
	if err := svc.RequestDeployApprovalWithCandidate(ctx, c.ID, "dec_ctx_deploy_1", rel.ReleaseID, rel.Deployment.CandidateSHA); err != nil {
		t.Fatal(err)
	}

	srv, err := web.NewServer(svc, st, web.Config{SessionToken: "mgr-tok", OpenToken: "open-tok"})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Secure manager gets rich decision_contexts for dec_ctx_deploy_1.
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18180/api/inbox", nil)
	req.Host = "127.0.0.1:18180"
	req.Header.Set("Authorization", "Bearer "+srv.Token())
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/inbox = %d (%s)", rec.Code, rec.Body.String())
	}

	var payload struct {
		DecisionContexts map[string]struct {
			CaseDetails string `json:"case_details"`
			Todos       []struct {
				Title  string `json:"title"`
				Status string `json:"status"`
			} `json:"todos"`
			PullRequests []struct {
				Number int    `json:"number"`
				Title  string `json:"title"`
				URL    string `json:"url"`
			} `json:"pull_requests"`
			Release *struct {
				ReleaseID     string `json:"release_id"`
				Version       string `json:"version"`
				Title         string `json:"title"`
				CandidateSHA  string `json:"candidate_sha"`
				RollbackRef   string `json:"rollback_ref"`
				IncludedCases []struct {
					CaseID       string `json:"case_id"`
					Goal         string `json:"goal"`
					PullRequests []struct {
						Number int `json:"number"`
					} `json:"pull_requests"`
				} `json:"included_cases"`
				StageSummaries []struct {
					StageID string `json:"stage_id"`
					Passed  int    `json:"passed"`
					Total   int    `json:"total"`
				} `json:"stage_summaries"`
			} `json:"release"`
		} `json:"decision_contexts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal inbox payload: %v", err)
	}

	dc, ok := payload.DecisionContexts["dec_ctx_deploy_1"]
	if !ok {
		t.Fatalf("expected decision_contexts[dec_ctx_deploy_1], got keys=%v", payload.DecisionContexts)
	}
	if dc.Release == nil || dc.Release.Version != "v1.2.0" || dc.Release.RollbackRef != "v1.1.9" {
		t.Fatalf("unexpected release context: %+v", dc.Release)
	}
	if len(dc.Release.IncludedCases) != 1 || dc.Release.IncludedCases[0].CaseID != c.ID || len(dc.Release.IncludedCases[0].PullRequests) != 1 || dc.Release.IncludedCases[0].PullRequests[0].Number != 42 {
		t.Fatalf("unexpected included_cases: %+v", dc.Release.IncludedCases)
	}
	if len(dc.Release.StageSummaries) != 2 || dc.Release.StageSummaries[0].Passed != 1 || dc.Release.StageSummaries[0].Total != 1 {
		t.Fatalf("unexpected stage_summaries: %+v", dc.Release.StageSummaries)
	}

	// 2. Open token MUST be forbidden from reading secure /api/inbox.
	openReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18180/api/inbox", nil)
	openReq.Host = "127.0.0.1:18180"
	openReq.Header.Set("Authorization", "Bearer "+srv.OpenToken())
	openRec := httptest.NewRecorder()
	srv.ServeHTTP(openRec, openReq)
	if openRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for open token on /api/inbox, got %d", openRec.Code)
	}
}

func TestAssessmentHoldRecoveredInInbox(t *testing.T) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)
	c, err := svc.OpenCase(ctx, "CASE-1418", "검증 보완", zone.Secure, 30, 1)
	if err != nil {
		t.Fatal(err)
	}
	const reason = "완료 증빙 보완 필요 · GWT 재빌드"
	hold, _ := json.Marshal(map[string]string{"assessment_hold": reason})
	move, _ := json.Marshal(map[string]string{"from": "cell_running", "to": "coordinating", "assigned_seat": "ui", "assigned_session": "sess", "reason": reason})
	if _, err = st.AppendCase(ctx, c.ID,
		ledger.Event{Type: ledger.CaseRetryUpdated, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "completion"}, Data: hold},
		ledger.Event{Type: ledger.HillMoved, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: move}); err != nil {
		t.Fatal(err)
	}
	srv, err := web.NewServer(svc, st, web.Config{SessionToken: "mgr-tok"})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	read := func(path string) []caseflow.DecisionItem {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18180/api/inbox"+path, nil)
		req.Header.Set("Authorization", "Bearer "+srv.Token())
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		var payload struct{ Items []caseflow.DecisionItem }
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &payload) != nil {
			t.Fatal(rec.Code, rec.Body.String())
		}
		return payload.Items
	}
	if got := read(""); len(got) != 0 {
		t.Fatal(got)
	}
	if err := svc.VisitConsultResumes(ctx, func(*caseflow.Case, int64) { t.Fatal("unexpected dispatch") }); err != nil {
		t.Fatal(err)
	}
	items := read("?view=summary")
	if len(items) != 1 || items[0].CaseID != c.ID || items[0].Kind != caseflow.KindRetriesExhausted {
		t.Fatal(items)
	}
	detail := read("/" + items[0].DecisionID + "?case_id=" + c.ID)
	if len(detail) != 1 || len(detail[0].Options) != 1 || detail[0].Options[0].OptionID != "retry_autonomous" || len(detail[0].TriedAndEvidence) != 1 || detail[0].TriedAndEvidence[0] != reason {
		t.Fatal(detail)
	}
}
