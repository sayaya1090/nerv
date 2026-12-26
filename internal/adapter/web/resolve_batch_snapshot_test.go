package web_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestResolveDecisionSequentialSnapshotTokenChain(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New())

	caseIDs := make([]string, 0, 3)
	decIDs := make([]string, 0, 3)
	for i := 1; i <= 3; i++ {
		c, dec, err := svc.ProposeCaseForRoutineError(ctx, app.CompanionRoutine{
			ID:    fmt.Sprintf("rt-batch-%d", i),
			Title: fmt.Sprintf("저위험 루틴 %d", i),
			Zone:  zone.Secure,
		}, "transient timeout", "stderr excerpt")
		if err != nil {
			t.Fatalf("ProposeCaseForRoutineError #%d: %v", i, err)
		}
		caseIDs = append(caseIDs, c.ID)
		decIDs = append(decIDs, dec.DecisionID)
	}

	srv, err := web.NewServer(svc, st, web.Config{
		SessionToken: "tok-batch-833",
		OpenToken:    "tok-open-833",
		StaticRoot:   t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}

	doReq := func(method, target string, payload any) *httptest.ResponseRecorder {
		var body []byte
		if payload != nil {
			var mErr error
			body, mErr = json.Marshal(payload)
			if mErr != nil {
				t.Fatal(mErr)
			}
		}
		req := httptest.NewRequest(method, "http://127.0.0.1:18180"+target, bytes.NewReader(body))
		req.Header.Set("X-Nerv-Token", srv.Token())
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	// 1. Fetch initial snapshot_token from /api/inbox
	inboxRec := doReq(http.MethodGet, "/api/inbox?zone=secure", nil)
	if inboxRec.Code != http.StatusOK {
		t.Fatalf("GET /api/inbox = %d (%s)", inboxRec.Code, inboxRec.Body.String())
	}
	var inboxResp struct {
		SnapshotToken string `json:"snapshot_token"`
		Items         []any  `json:"items"`
	}
	if err := json.Unmarshal(inboxRec.Body.Bytes(), &inboxResp); err != nil {
		t.Fatal(err)
	}
	if inboxResp.SnapshotToken == "" || len(inboxResp.Items) != 3 {
		t.Fatalf("expected non-empty snapshot_token and 3 items, got token=%q len=%d", inboxResp.SnapshotToken, len(inboxResp.Items))
	}

	// 2. Sequentially resolve all 3 low-risk case_propose decisions using next_snapshot_token chain (3/3 must succeed)
	snap := inboxResp.SnapshotToken
	staleSnap := snap
	for i := range caseIDs {
		rec := doReq(http.MethodPost, "/api/decisions/resolve", map[string]any{
			"case_id":        caseIDs[i],
			"decision_id":    decIDs[i],
			"option":         "admit_case",
			"snapshot_token": snap,
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("resolve #%d (%s) = %d (%s), want 200 OK", i+1, decIDs[i], rec.Code, rec.Body.String())
		}
		var res struct {
			Resolved          bool   `json:"resolved"`
			SnapshotToken     string `json:"snapshot_token"`
			NextSnapshotToken string `json:"next_snapshot_token"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		if !res.Resolved {
			t.Fatalf("resolve #%d returned resolved=false", i+1)
		}
		if res.NextSnapshotToken == "" || res.SnapshotToken == "" || res.NextSnapshotToken != res.SnapshotToken {
			t.Fatalf("resolve #%d must return matching snapshot_token and next_snapshot_token, got %+v", i+1, res)
		}
		if res.NextSnapshotToken == snap {
			t.Fatalf("resolve #%d snapshot_token did not advance after resolving item", i+1)
		}
		snap = res.NextSnapshotToken

		// Verify stale token is rejected with 409 and returns fresh snapshot_token
		if i == 0 {
			staleRec := doReq(http.MethodPost, "/api/decisions/resolve", map[string]any{
				"case_id":        caseIDs[1],
				"decision_id":    decIDs[1],
				"option":         "admit_case",
				"snapshot_token": staleSnap,
			})
			if staleRec.Code != http.StatusConflict {
				t.Fatalf("expected 409 Conflict for stale snapshot_token, got %d (%s)", staleRec.Code, staleRec.Body.String())
			}
			var conflictResp struct {
				SnapshotToken string `json:"snapshot_token"`
			}
			if err := json.Unmarshal(staleRec.Body.Bytes(), &conflictResp); err != nil {
				t.Fatal(err)
			}
			if conflictResp.SnapshotToken != snap {
				t.Fatalf("409 response snapshot_token = %q, want %q", conflictResp.SnapshotToken, snap)
			}
		}
	}

	// 3. Final inbox must have 0 pending items
	finalRec := doReq(http.MethodGet, "/api/inbox?zone=secure", nil)
	if finalRec.Code != http.StatusOK {
		t.Fatalf("final GET /api/inbox = %d", finalRec.Code)
	}
	var finalInbox struct {
		Items []any `json:"items"`
	}
	if err := json.Unmarshal(finalRec.Body.Bytes(), &finalInbox); err != nil {
		t.Fatal(err)
	}
	if len(finalInbox.Items) != 0 {
		t.Fatalf("expected 0 remaining inbox items after 3/3 sequential resolves, got %d", len(finalInbox.Items))
	}
}
