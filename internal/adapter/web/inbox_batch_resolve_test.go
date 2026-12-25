package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestResolveDecision_ReturnsUpdatedSnapshotTokenForConsecutiveBatchResolve(t *testing.T) {
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := app.NewService(store, declass.New())
	srv, err := NewServer(svc, store, Config{SessionToken: "sec-token", OpenToken: "open-token"})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	// Create two low-risk pending decisions in the secure inbox.
	for _, cid := range []string{"CASE-BATCH-1", "CASE-BATCH-2"} {
		c, err := svc.OpenCase(ctx, cid, "Batch triage test "+cid, zone.Secure, 30, 5)
		if err != nil {
			t.Fatalf("OpenCase %s: %v", cid, err)
		}
		dec := caseflow.DecisionItem{
			DecisionID:     "dec_" + strings.ToLower(cid),
			CaseID:         cid,
			Zone:           zone.Secure,
			Kind:           caseflow.KindAgentClarify,
			Headline:       "Confirm approach for " + cid,
			BlockingImpact:   "Waiting for operator confirmation",
			TriedAndEvidence: []string{"Verified low-risk patch"},
			RiskTier:       caseflow.RiskLow,
			Recommendation: "proceed",
			ApproveOptions: []string{"proceed"},
			SystemActions:  []string{"defer"},
			Options: []caseflow.DecisionOption{
				{OptionID: "proceed", Label: "Proceed", ExpectedOutcome: "Proceed", Risk: "Low"},
				{OptionID: "defer", Label: "Defer", ExpectedOutcome: "Defer", Risk: "None"},
			},
		}
		if err := c.RequestDecision(dec); err != nil {
			t.Fatalf("RequestDecision %s: %v", cid, err)
		}
		decRaw, err := json.Marshal(c.Decisions[dec.DecisionID])
		if err != nil {
			t.Fatalf("marshal decision %s: %v", cid, err)
		}
		if _, err := store.AppendCase(ctx, cid, ledger.Event{
			Type:   ledger.DecisionRequested,
			CaseID: cid,
			Zone:   zone.Secure,
			Data:   decRaw,
		}); err != nil {
			t.Fatalf("AppendCase decision %s: %v", cid, err)
		}
	}

	// Fetch initial inbox snapshot token.
	inboxReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/inbox?zone=secure", nil)
	inboxReq.Header.Set("Authorization", "Bearer sec-token")
	inboxRec := httptest.NewRecorder()
	srv.ServeHTTP(inboxRec, inboxReq)
	if inboxRec.Code != http.StatusOK {
		t.Fatalf("GET /api/inbox: %d %s", inboxRec.Code, inboxRec.Body.String())
	}
	var inboxResp struct {
		SnapshotToken string `json:"snapshot_token"`
	}
	if err := json.Unmarshal(inboxRec.Body.Bytes(), &inboxResp); err != nil || inboxResp.SnapshotToken == "" {
		t.Fatalf("expected non-empty snapshot_token, got %q (err=%v)", inboxResp.SnapshotToken, err)
	}

	// 1. Resolve first decision with initial snapshot_token -> must return updated snapshot_token.
	r1Body := `{"case_id":"CASE-BATCH-1","decision_id":"dec_case-batch-1","option":"proceed","snapshot_token":"` + inboxResp.SnapshotToken + `"}`
	r1 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/decisions/resolve", strings.NewReader(r1Body))
	r1.Header.Set("Authorization", "Bearer sec-token")
	rec1 := httptest.NewRecorder()
	srv.ServeHTTP(rec1, r1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("first resolve expected 200, got %d: %s", rec1.Code, rec1.Body.String())
	}
	var res1 struct {
		Resolved      bool   `json:"resolved"`
		SnapshotToken string `json:"snapshot_token"`
	}
	if err := json.Unmarshal(rec1.Body.Bytes(), &res1); err != nil {
		t.Fatalf("unmarshal res1: %v", err)
	}
	if !res1.Resolved || res1.SnapshotToken == "" {
		t.Fatalf("expected resolved=true and non-empty updated snapshot_token, got %+v", res1)
	}
	if res1.SnapshotToken == inboxResp.SnapshotToken {
		t.Fatalf("expected updated snapshot_token to differ from initial snapshot_token %q", inboxResp.SnapshotToken)
	}

	// 2. Reusing stale initial snapshot_token for 2nd decision must still return 409 Conflict.
	staleBody := `{"case_id":"CASE-BATCH-2","decision_id":"dec_case-batch-2","option":"proceed","snapshot_token":"` + inboxResp.SnapshotToken + `"}`
	rStale := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/decisions/resolve", strings.NewReader(staleBody))
	rStale.Header.Set("Authorization", "Bearer sec-token")
	recStale := httptest.NewRecorder()
	srv.ServeHTTP(recStale, rStale)
	if recStale.Code != http.StatusConflict {
		t.Fatalf("stale snapshot_token expected 409, got %d: %s", recStale.Code, recStale.Body.String())
	}

	// 3. Chaining the fresh snapshot_token returned by resolve #1 succeeds on decision #2!
	r2Body := `{"case_id":"CASE-BATCH-2","decision_id":"dec_case-batch-2","option":"proceed","snapshot_token":"` + res1.SnapshotToken + `"}`
	r2 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/decisions/resolve", strings.NewReader(r2Body))
	r2.Header.Set("Authorization", "Bearer sec-token")
	rec2 := httptest.NewRecorder()
	srv.ServeHTTP(rec2, r2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("second resolve with chained snapshot_token expected 200, got %d: %s", rec2.Code, rec2.Body.String())
	}
}
