package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestWebReleaseFailureTriage_WorkspaceScopingStaleFilterAndResolve(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(store, nil).WithDeploymentTier("hybrid-zones")
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-a": {ID: "ws-a", Name: "Workspace A"},
		"ws-b": {ID: "ws-b", Name: "Workspace B"},
	})

	s, err := NewServer(svc, store, Config{
		UserFile:     filepath.Join(t.TempDir(), "users.json"),
		SessionToken: "admin-tok-325",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	sha := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	rel := delivery.Release{
		ReleaseID:   "REL-WEB-325",
		Version:     "v0.12.0",
		Title:       "Web Triage Release",
		Zone:        zone.Secure,
		WorkspaceID: "ws-a",
		State:       delivery.ReleaseTesting,
		TestSchedule: []delivery.TestMilestone{
			{
				MilestoneID:    "ms-build",
				StageID:        "stg",
				Title:          "Build",
				Workflow:       "ci.yml",
				Status:         delivery.MilestoneFailed,
				VerifiedSHA:    sha,
				FailureSummary: "compile error in handler.go",
				FailureLog:     "handler.go:12: undefined: foo",
			},
			{
				MilestoneID:    "ms-smoke",
				StageID:        "stg",
				Title:          "Smoke",
				Script:         "echo smoke",
				Status:         delivery.MilestoneFailed,
				VerifiedSHA:    sha,
				FailureSummary: "smoke failed",
			},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			CandidateSHA: sha,
		},
	}
	raw, _ := json.Marshal(rel)
	if _, err := store.AppendGlobal(ctx, zone.Secure, ledger.Event{
		Type:  ledger.ReleasePlanned,
		Zone:  zone.Secure,
		Actor: ledger.Actor{Kind: "manager", ID: "test"},
		Data:  raw,
	}); err != nil {
		t.Fatal(err)
	}

	if created, err := svc.AutoRequestReleaseFailureTriage(ctx, rel.ReleaseID, nil); err != nil || created != 2 {
		t.Fatalf("AutoRequestReleaseFailureTriage: created=%d err=%v", created, err)
	}

	// 1. Workspace scoping: ws-a sees both triage cards; ws-b sees neither.
	reqA := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/inbox", nil)
	reqA.Header.Set("Authorization", "Bearer admin-tok-325")
	reqA.Header.Set("X-Nerv-Workspace", "ws-a")
	wA := httptest.NewRecorder()
	s.ServeHTTP(wA, reqA)
	if wA.Code != http.StatusOK {
		t.Fatalf("GET /api/inbox (ws-a): status=%d body=%s", wA.Code, wA.Body.String())
	}
	var inboxA struct {
		SnapshotToken string                  `json:"snapshot_token"`
		Items         []caseflow.DecisionItem `json:"items"`
		Contexts      map[string]struct {
			Release *struct {
				ReleaseID string `json:"release_id"`
			} `json:"release"`
		} `json:"decision_contexts"`
	}
	if err := json.Unmarshal(wA.Body.Bytes(), &inboxA); err != nil {
		t.Fatalf("decode inboxA: %v", err)
	}
	if len(inboxA.Items) != 2 {
		t.Fatalf("expected 2 triage items in ws-a, got %d", len(inboxA.Items))
	}
	var buildCard caseflow.DecisionItem
	for _, it := range inboxA.Items {
		if it.RefID == "REL-WEB-325:ms-build" {
			buildCard = it
		}
		if ctxObj, ok := inboxA.Contexts[it.DecisionID]; !ok || ctxObj.Release == nil || ctxObj.Release.ReleaseID != "REL-WEB-325" {
			t.Fatalf("expected release context for %s, got %+v", it.DecisionID, ctxObj)
		}
	}
	if buildCard.DecisionID == "" {
		t.Fatalf("ms-build triage card not found in ws-a inbox")
	}

	reqB := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/inbox", nil)
	reqB.Header.Set("Authorization", "Bearer admin-tok-325")
	reqB.Header.Set("X-Nerv-Workspace", "ws-b")
	wB := httptest.NewRecorder()
	s.ServeHTTP(wB, reqB)
	if wB.Code != http.StatusOK {
		t.Fatalf("GET /api/inbox (ws-b): status=%d", wB.Code)
	}
	var inboxB struct {
		Items []caseflow.DecisionItem `json:"items"`
	}
	if err := json.Unmarshal(wB.Body.Bytes(), &inboxB); err != nil {
		t.Fatalf("decode inboxB: %v", err)
	}
	if len(inboxB.Items) != 0 {
		t.Fatalf("expected 0 triage items in ws-b, got %d", len(inboxB.Items))
	}

	// 2. Resolve ms-build with create_fix_case -> creates fix case in ws-a.
	body, _ := json.Marshal(map[string]any{
		"case_id":        "",
		"decision_id":    buildCard.DecisionID,
		"option":         "create_fix_case",
		"snapshot_token": inboxA.SnapshotToken,
	})
	resolveReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/decisions/resolve", strings.NewReader(string(body)))
	resolveReq.Header.Set("Authorization", "Bearer admin-tok-325")
	resolveReq.Header.Set("X-Nerv-Workspace", "ws-a")
	resolveReq.Header.Set("Content-Type", "application/json")
	wRes := httptest.NewRecorder()
	s.ServeHTTP(wRes, resolveReq)
	if wRes.Code != http.StatusOK {
		t.Fatalf("POST /api/decisions/resolve: status=%d body=%s", wRes.Code, wRes.Body.String())
	}
	var resPayload struct {
		Resolved      bool   `json:"resolved"`
		CreatedCaseID string `json:"created_case_id"`
		ReleaseID     string `json:"release_id"`
		MilestoneID   string `json:"milestone_id"`
	}
	if err := json.Unmarshal(wRes.Body.Bytes(), &resPayload); err != nil {
		t.Fatalf("decode resolve response: %v", err)
	}
	if !resPayload.Resolved || resPayload.CreatedCaseID == "" || resPayload.ReleaseID != "REL-WEB-325" || resPayload.MilestoneID != "ms-build" {
		t.Fatalf("unexpected resolve response: %+v", resPayload)
	}
	createdCase, err := svc.LoadCase(ctx, resPayload.CreatedCaseID)
	if err != nil || createdCase == nil {
		t.Fatalf("LoadCase(%s): %v", resPayload.CreatedCaseID, err)
	}
	if createdCase.WorkspaceID != "ws-a" {
		t.Fatalf("expected created case in ws-a, got %q", createdCase.WorkspaceID)
	}

	// 3. Stale filtering: passing ms-smoke removes its pending triage card from /api/inbox.
	if _, _, err := svc.UpdateReleaseMilestone(ctx, rel.ReleaseID, "ms-smoke", delivery.MilestonePassed, "", "", "manager"); err != nil {
		t.Fatalf("UpdateReleaseMilestone(ms-smoke passed): %v", err)
	}
	reqAfter := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/inbox", nil)
	reqAfter.Header.Set("Authorization", "Bearer admin-tok-325")
	reqAfter.Header.Set("X-Nerv-Workspace", "ws-a")
	wAfter := httptest.NewRecorder()
	s.ServeHTTP(wAfter, reqAfter)
	if wAfter.Code != http.StatusOK {
		t.Fatalf("GET /api/inbox (after pass): status=%d", wAfter.Code)
	}
	var inboxAfter struct {
		Items []caseflow.DecisionItem `json:"items"`
	}
	if err := json.Unmarshal(wAfter.Body.Bytes(), &inboxAfter); err != nil {
		t.Fatalf("decode inboxAfter: %v", err)
	}
	if len(inboxAfter.Items) != 0 {
		t.Fatalf("expected 0 items after resolving ms-build and passing ms-smoke, got %+v", inboxAfter.Items)
	}
}

type triageConsult struct {
	wsAutoCaseDelegate
	svc     *app.Service
	start   chan port.ConsultRequest
	proceed chan struct{}
	result  chan error
}

func (d *triageConsult) Consult(ctx context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	d.start <- req
	<-d.proceed
	_, _, err := d.svc.UpdateReleaseMilestone(ctx, "REL-425", "post-release-retro", delivery.MilestonePassed, "", "", "qa", delivery.TestEvidence{Name: "retro", Value: "v2"})
	d.result <- err
	return port.RunOutput{Text: "recorded"}, err
}

func TestInboxAgentTriageRerun(t *testing.T) {
	for _, available := range []bool{true, false} {
		t.Run(map[bool]string{true: "accepted", false: "unavailable"}[available], func(t *testing.T) {
			ctx := t.Context()
			st, err := jsonl.New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			svc := app.NewService(st, nil).WithDeploymentTier("hybrid-zones")
			server, err := NewServer(svc, st, Config{SessionToken: "manager", UserFile: filepath.Join(t.TempDir(), "users.json")})
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			d := &triageConsult{svc: svc, start: make(chan port.ConsultRequest, 1), proceed: make(chan struct{}), result: make(chan error, 1)}
			if available {
				svc.WithExecutionEngine(&wsNoopCellProvider{root: t.TempDir()}, nil, map[string]port.DelegateAdapter{"spy": d})
				ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}
				if err := svc.ProvisionSeat(ctx, archetype.Seat{SeatID: "qa", Zone: zone.Secure, Delegate: "spy", EndpointProfile: "local", ArchetypeID: archetype.BackendDev, AllowedNamespaces: []string{"services/**"}}, ep); err != nil {
					t.Fatal(err)
				}
			}
			r := delivery.Release{Zone: zone.Secure, ReleaseID: "REL-425", Version: "v1", Title: "retrospective", State: delivery.ReleaseTesting, Deployment: delivery.DeploymentPlan{CandidateSHA: strings.Repeat("a", 40), Environment: delivery.EnvStaging}, TestSchedule: []delivery.TestMilestone{{MilestoneID: "post-release-retro", StageID: "after", Title: "retrospective", OwnerSeat: "qa", Mode: "agent_auto", Status: delivery.MilestoneFailed}}}
			raw, _ := json.Marshal(r)
			if _, err := st.AppendGlobal(ctx, r.Zone, ledger.Event{Type: ledger.ReleasePlanned, Zone: r.Zone, Actor: ledger.Actor{Kind: "manager", ID: "test"}, Data: raw}); err != nil {
				t.Fatal(err)
			}
			if n, err := svc.AutoRequestReleaseFailureTriage(ctx, r.ReleaseID, nil); n != 1 || err != nil {
				t.Fatal(n, err)
			}
			call := func(method, path, body string, status int) string {
				t.Helper()
				req := httptest.NewRequest(method, path, strings.NewReader(body))
				req.Host = "localhost"
				req.Header.Set("X-Nerv-Token", "manager")
				req.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				server.ServeHTTP(w, req)
				if w.Code != status {
					t.Fatalf("%s %d %s", path, w.Code, w.Body.String())
				}
				return w.Body.String()
			}
			var box struct {
				Items    []caseflow.DecisionItem `json:"items"`
				Snapshot string                  `json:"snapshot_token"`
			}
			if err := json.Unmarshal([]byte(call("GET", "/api/inbox", "", 200)), &box); err != nil || len(box.Items) != 1 {
				t.Fatal(box, err)
			}
			id := box.Items[0].DecisionID
			body, _ := json.Marshal(map[string]string{"decision_id": id, "option": "rerun_milestone", "snapshot_token": box.Snapshot})
			var resp map[string]any
			if err := json.Unmarshal([]byte(call("POST", "/api/decisions/resolve", string(body), 200)), &resp); err != nil {
				t.Fatal(err)
			}
			cards, _ := svc.GlobalDecisions(ctx)
			if resp["resolved"] != true || cards[id].SelectedOption != "rerun_milestone" || resp["created_case_id"] != nil || resp["auto_investigating"] != nil {
				t.Fatal(resp, cards)
			}
			call("POST", "/api/decisions/resolve", string(body), 409)
			if strings.Contains(call("GET", "/api/inbox", "", 200), id) {
				t.Fatal("resolved card still visible")
			}
			if !available {
				if resp["action_error"] == nil || resp["rerun_dispatched"] != nil {
					t.Fatal(resp)
				}
				rels, _ := svc.ListReleases(ctx, r.Zone)
				if rels[r.ReleaseID].TestSchedule[0].Status != delivery.MilestoneFailed {
					t.Fatal("false running")
				}
				return
			}
			if resp["rerun_dispatched"] != true || resp["verification_case_id"] == nil {
				t.Fatal(resp)
			}
			select {
			case req := <-d.start:
				if req.SeatID != "qa" || req.RunID == "" {
					t.Fatal(req.SeatID, req.RunID)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no consultation")
			}
			view := call("GET", "/api/releases?zone=secure", "", 200)
			close(d.proceed)
			if !strings.Contains(view, `"post-release-retro":"started"`) {
				t.Fatal(view)
			}
			select {
			case err := <-d.result:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no result")
			}
			if view := call("GET", "/api/releases?zone=secure", "", 200); !strings.Contains(view, `"completion_kind":"agent"`) || !strings.Contains(view, `"status":"passed"`) {
				t.Fatal(view)
			}
			for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
				c, events, err := svc.LoadCaseWithEvents(ctx, resp["verification_case_id"].(string))
				if err == nil && c.State == caseflow.Verified {
					for _, ev := range events {
						var update struct{ Verification struct{ RunID, End string } }
						if ev.Type == ledger.CaseRetryUpdated && json.Unmarshal(ev.Data, &update) == nil && update.Verification.RunID != "" && update.Verification.End == "returned" {
							return
						}
					}
				}
			}
			t.Fatal("verification did not finish")
		})
	}
}
