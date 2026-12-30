package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/work"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestCasesListSlimsArchivedCasesAndPreservesDetailView(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := app.NewService(st, nil).WithDeploymentTier("hybrid-zones")
	srv, err := NewServer(svc, st, Config{
		SessionToken: "mgr-tok",
		OpenToken:    "open-tok",
		StaticRoot:   t.TempDir(),
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	// 1) Active case + Archived finalized case, both with outputs and steps.
	for _, tc := range []struct {
		id    string
		goal  string
		close bool
	}{
		{id: "CASE-ACT-1", goal: "활성 케이스", close: false},
		{id: "CASE-ARCH-1", goal: "아카이브 완료 케이스", close: true},
	} {
		if _, err := svc.OpenCase(ctx, tc.id, tc.goal, zone.Secure, 30, 5.0); err != nil {
			t.Fatalf("OpenCase(%s): %v", tc.id, err)
		}
		if err := svc.RecordCaseAgentOutput(zone.Secure, app.CaseAgentOutputEntry{
			RunID:    "run-" + tc.id,
			CaseID:   tc.id,
			TaskID:   "case_solve",
			SeatID:   "seat-1",
			Zone:     zone.Secure,
			Status:   "completed",
			Headline: "출력 헤드라인 " + tc.id,
			Excerpt:  "출력 본문 " + tc.id,
		}); err != nil {
			t.Fatalf("RecordCaseAgentOutput(%s): %v", tc.id, err)
		}
		if _, err := svc.SaveCaseSteps(tc.id, zone.Secure, []app.CaseStep{
			{StepID: "s1", Title: "단계 1", Status: "done"},
		}); err != nil {
			t.Fatalf("SaveCaseSteps(%s): %v", tc.id, err)
		}
		if tc.close {
			moveData, _ := json.Marshal(map[string]any{"from": caseflow.Investigating, "to": caseflow.Verified})
			if _, err := st.AppendCase(ctx, tc.id, ledger.Event{
				Type:   ledger.HillMoved,
				CaseID: tc.id,
				Zone:   zone.Secure,
				Data:   moveData,
			}); err != nil {
				t.Fatalf("AppendCase verified: %v", err)
			}
			if _, err := svc.SetCaseArchived(ctx, tc.id, true); err != nil {
				t.Fatalf("SetCaseArchived(%s): %v", tc.id, err)
			}
		}
	}

	doGet := func(path, ifNoneMatch string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8570"+path, nil)
		req.Header.Set("X-Nerv-Token", "mgr-tok")
		if ifNoneMatch != "" {
			req.Header.Set("If-None-Match", ifNoneMatch)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	type caseRespItem struct {
		CaseID        string `json:"case_id"`
		Goal          string `json:"goal"`
		Archived      bool   `json:"archived"`
		ArchivedAt    string `json:"archived_at"`
		RecentOutputs []any  `json:"recent_outputs"`
		SteeringNotes []any  `json:"steering_notes"`
		Steps         []any  `json:"steps"`
		DAGNodes      []any  `json:"dag_nodes"`
	}
	type casesPayload struct {
		Cases []caseRespItem `json:"cases"`
	}

	t.Run("summary detail and scope", func(t *testing.T) {
		for _, tc := range []struct {
			path   string
			count  int
			detail bool
		}{
			{"/api/cases?zone=secure", 1, false},
			{"/api/cases?zone=secure&include_archived=1", 2, false},
			{"/api/cases/CASE-ACT-1?zone=secure", 1, true},
			{"/api/cases/CASE-ARCH-1?zone=secure&report_case=CASE-ACT-1", 1, true},
		} {
			resp := doGet(tc.path, "")
			var body struct {
				Cases []map[string]any `json:"cases"`
				Meta  json.RawMessage  `json:"seat_session_meta"`
			}
			if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &body) != nil || len(body.Cases) != tc.count || body.Meta != nil {
				t.Fatalf("%s: %d %s", tc.path, resp.Code, resp.Body.String())
			}
			for _, row := range body.Cases {
				if tc.detail {
					if row["recent_outputs"] == nil || row["steps"] == nil || !strings.HasPrefix(tc.path, "/api/cases/"+row["case_id"].(string)+"?") {
						t.Fatalf("wrong detail %s: %v", tc.path, row)
					}
				} else {
					for _, k := range []string{"steps", "recent_outputs", "dispatch_history", "dag_nodes", "steering_notes", "submitted_results"} {
						if _, ok := row[k]; ok {
							t.Fatalf("%s leaked %s", tc.path, k)
						}
					}
				}
			}
			if tag := resp.Header().Get("ETag"); tag == "" || doGet(tc.path, tag).Code != 304 {
				t.Fatalf("ETag for %s", tc.path)
			}
		}
		hidden := doGet("/api/cases/CASE-ACT-1?zone=open", "")
		missing := doGet("/api/cases/missing?zone=open", "")
		if hidden.Code != 404 || missing.Code != 404 || hidden.Body.String() != missing.Body.String() {
			t.Fatalf("scope: %d %s vs %d %s", hidden.Code, hidden.Body.String(), missing.Code, missing.Body.String())
		}
	})
	// 2) Explicit full list view: active case keeps full fields, archived case is slimmed.
	rec := doGet("/api/cases?zone=secure&view=full", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/cases status=%d body=%s", rec.Code, rec.Body.String())
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatalf("expected ETag header on /api/cases")
	}
	var list casesPayload
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("unmarshal /api/cases: %v", err)
	}
	byID := map[string]caseRespItem{}
	for _, it := range list.Cases {
		byID[it.CaseID] = it
	}
	act, ok := byID["CASE-ACT-1"]
	if !ok || act.Archived {
		t.Fatalf("expected active CASE-ACT-1, got %+v", act)
	}
	if len(act.RecentOutputs) == 0 || len(act.Steps) == 0 {
		t.Fatalf("active case must retain outputs/steps, got %+v", act)
	}
	arch, ok := byID["CASE-ARCH-1"]
	if !ok || !arch.Archived || arch.Goal != "아카이브 완료 케이스" {
		t.Fatalf("expected archived CASE-ARCH-1 summary in list, got %+v", arch)
	}
	if len(arch.RecentOutputs) != 0 || len(arch.SteeringNotes) != 0 || len(arch.Steps) != 0 || len(arch.DAGNodes) != 0 {
		t.Fatalf("archived case in list view must omit heavy detail fields, got %+v", arch)
	}

	// 3) Conditional ETag revalidation returns 304 Not Modified.
	rec304 := doGet("/api/cases?zone=secure&view=full", etag)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified for matching ETag, got %d", rec304.Code)
	}

	// 4) include_archived=0 omits archived cases completely.
	recNoArch := doGet("/api/cases?zone=secure&include_archived=0", "")
	if recNoArch.Code != http.StatusOK {
		t.Fatalf("GET /api/cases?include_archived=0 status=%d", recNoArch.Code)
	}
	var noArchList casesPayload
	if err := json.Unmarshal(recNoArch.Body.Bytes(), &noArchList); err != nil {
		t.Fatalf("unmarshal include_archived=0: %v", err)
	}
	if len(noArchList.Cases) != 1 || noArchList.Cases[0].CaseID != "CASE-ACT-1" {
		t.Fatalf("expected only active CASE-ACT-1 when include_archived=0, got %+v", noArchList.Cases)
	}

	// 5) Detail view (?report_case=CASE-ARCH-1) returns full detail fields for the archived case.
	recDetail := doGet("/api/cases?zone=secure&report_case=CASE-ARCH-1", "")
	if recDetail.Code != http.StatusOK {
		t.Fatalf("GET /api/cases?report_case=CASE-ARCH-1 status=%d", recDetail.Code)
	}
	var detailList casesPayload
	if err := json.Unmarshal(recDetail.Body.Bytes(), &detailList); err != nil {
		t.Fatalf("unmarshal detail view: %v", err)
	}
	var archDetail caseRespItem
	for _, it := range detailList.Cases {
		if it.CaseID == "CASE-ARCH-1" {
			archDetail = it
		}
	}
	if len(archDetail.RecentOutputs) == 0 || len(archDetail.Steps) == 0 {
		t.Fatalf("detail view for archived case must include full outputs/steps, got %+v", archDetail)
	}

	t.Run("dashboard omits transcripts and keeps latest status", func(t *testing.T) {
		rec := doGet("/api/cases?zone=secure&dashboard=1&view=summary", "")
		var body struct {
			Cases []dashboardRow `json:"cases"`
		}
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &body) != nil || len(body.Cases) != 1 || len(body.Cases[0].OutputStatuses) != 1 || body.Cases[0].OutputStatuses[0].Status != app.OutputStatusCompleted || strings.Contains(rec.Body.String(), "출력 본문") {
			t.Fatal(rec.Body.String())
		}
	})
	t.Run("work archive scope and restore", func(t *testing.T) {
		get := func(path string, dst any) {
			t.Helper()
			rec := doGet("/api/"+path, "")
			if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), dst) != nil {
				t.Fatalf("%s: %d %s", path, rec.Code, rec.Body.String())
			}
		}
		var view app.WorkView
		get("work?zone=secure&range=all", &view)
		if len(view.Items) != 1 || view.Items[0].ID != "CASE-ACT-1" || len(view.Runs) != 2 {
			t.Fatalf("default view: %+v", view)
		}
		get("work?zone=secure&include_archived=1", &view)
		if len(view.Items) != 2 {
			t.Fatalf("include: %+v", view.Items)
		}
		var item work.WorkItem
		get("work-items/CASE-ARCH-1?zone=secure", &item)
		if !item.Archived {
			t.Fatalf("detail: %+v", item)
		}
		page := func(query string) work.ItemPage {
			var p work.ItemPage
			get("work-items?limit=1&"+query, &p)
			return p
		}
		if p := page("zone=secure"); p.Total != 1 || p.NextCursor != "" {
			t.Fatalf("default: %+v", p)
		}
		if p := page("zone=secure&q=ARCH"); p.Total != 0 {
			t.Fatalf("search: %+v", p)
		}
		if p := page("zone=open&include_archived=1"); p.Total != 0 {
			t.Fatalf("open: %+v", p)
		}
		const all = "zone=secure&include_archived=1"
		if p := page(all + "&workspace_id=another"); p.Total != 0 {
			t.Fatalf("workspace: %+v", p)
		}
		first := page(all)
		if first.Total != 2 || first.NextCursor == "" {
			t.Fatalf("first: %+v", first)
		}
		if p := page(all + "&cursor=" + first.NextCursor); p.Total != 2 || len(p.Items) != 1 || !p.Items[0].Archived {
			t.Fatalf("next: %+v", p)
		}
		if _, err := svc.SetCaseArchived(ctx, item.ID, false); err != nil {
			t.Fatal(err)
		}
		if p := page("zone=secure&q=ARCH&status=verified"); p.Total != 1 || len(p.Items) != 1 || p.Items[0].Archived {
			t.Fatalf("restored: %+v", p)
		}
	})
	t.Run("step mutation includes removed history", func(t *testing.T) {
		req := httptest.NewRequest("POST", "http://127.0.0.1:8570/api/cases/CASE-ACT-1/steps", strings.NewReader(`{"steps":[{"step_id":"s2","title":"replacement","status":"pending"}]}`))
		req.Header.Set("X-Nerv-Token", "mgr-tok")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		var plan struct {
			Steps   []app.CaseStep `json:"steps"`
			Removed []app.CaseStep `json:"removed_steps"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &plan) != nil || len(plan.Steps) != 1 || plan.Steps[0].StepID != "s2" || len(plan.Removed) != 1 || plan.Removed[0].StepID != "s1" {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
	})
}

func TestReleasesArchiveOptimizationAndETag304(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := app.NewService(st, nil).WithDeploymentTier("hybrid-zones")
	srv, err := NewServer(svc, st, Config{
		SessionToken: "mgr-tok",
		OpenToken:    "open-tok",
		StaticRoot:   t.TempDir(),
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	if _, err := svc.OpenCase(ctx, "CASE-REL-1", "릴리즈 케이스", zone.Secure, 30, 5.0); err != nil {
		t.Fatalf("OpenCase: %v", err)
	}
	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:     "REL-PERF-1",
		Version:       "v0.9.1",
		Title:         "Perf Release",
		Zone:          zone.Secure,
		IncludedCases: []string{"CASE-REL-1"},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "qa", Title: "QA", PlannedDate: "2026-12-25", Status: delivery.MilestonePassed},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			Strategy:     delivery.StrategyRolling,
			CandidateSHA: "1111111111111111111111111111111111111111",
			RollbackRef:  "v0.9.0",
		},
	}); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	req1 := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8570/api/releases?zone=secure", nil)
	req1.Header.Set("X-Nerv-Token", "mgr-tok")
	rec1 := httptest.NewRecorder()
	srv.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("GET /api/releases status=%d body=%s", rec1.Code, rec1.Body.String())
	}
	etag := rec1.Header().Get("ETag")
	if etag == "" {
		t.Fatalf("expected ETag header on /api/releases")
	}

	req2 := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8570/api/releases?zone=secure", nil)
	req2.Header.Set("X-Nerv-Token", "mgr-tok")
	req2.Header.Set("If-None-Match", etag)
	rec2 := httptest.NewRecorder()
	srv.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified on /api/releases with matching ETag, got %d", rec2.Code)
	}
}
