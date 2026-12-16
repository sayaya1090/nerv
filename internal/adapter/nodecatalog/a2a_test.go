package nodecatalog

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/core/a2a"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestHandoffA2AStateMapping(t *testing.T) {
	t.Parallel()
	cases := map[string]a2a.TaskState{
		"pending":   a2a.StateInputRequired,
		"review":    a2a.StateInputRequired,
		"running":   a2a.StateWorking,
		"returned":  a2a.StateCompleted,
		"rejected":  a2a.StateRejected,
		"expired":   a2a.StateFailed,
		"uncertain": a2a.StateFailed,
		"failed":    a2a.StateFailed,
		"other":     a2a.StateUnknown,
	}
	for in, want := range cases {
		if got := HandoffA2AState(in); got != want {
			t.Errorf("HandoffA2AState(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidateRemoteRequestClockSkewAndDetailedErrors(t *testing.T) {
	t.Parallel()
	cat := &Catalog{
		local: func(context.Context, Peer) ([]Seat, error) {
			return []Seat{{ID: "tester", Handoff: true}}, nil
		},
		work: &handoffs{
			dir:  t.TempDir(),
			jobs: map[string]Handoff{},
			wake: map[string]chan struct{}{},
		},
	}
	peer := Peer{ID: "node-a", Zone: zone.Secure, Project: "nerv", CertSHA256: "pin-a"}

	baseTask := func(id string, expires time.Time) port.RemoteRequest {
		return port.RemoteRequest{
			ID:       id,
			Parent:   "CASE-260",
			Seat:     "tester",
			Project:  "nerv",
			Zone:     zone.Secure,
			Request:  "run verification",
			Expected: "summary",
			Expires:  expires,
		}
	}

	postA2A := func(task port.RemoteRequest) (int, a2a.RPCResponse) {
		params, _ := json.Marshal(a2a.MessageSendParams{
			Message:  a2a.Message{Role: "user", Parts: []a2a.Part{a2a.TextPart(task.Request)}},
			Metadata: map[string]any{"nerv_request": task},
		})
		rpcReq := a2a.RPCRequest{JSONRPC: "2.0", ID: task.ID, Method: a2a.MethodMessageSend, Params: params}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, a2a.RPCRoute, nil)
		cat.handleA2AMessageSend(rec, req, peer, rpcReq)
		var resp a2a.RPCResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		return rec.Code, resp
	}

	postHTTP := func(task port.RemoteRequest) (int, string) {
		body, _ := json.Marshal(task)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, handoffRoute, bytes.NewReader(body))
		cat.receive(rec, req, peer)
		return rec.Code, strings.TrimSpace(rec.Body.String())
	}

	// 1. Small clock skew (+1m past 24h) must be accepted by both A2A and legacy HTTP endpoints.
	skewOK := time.Now().UTC().Add(24*time.Hour + time.Minute)
	if code, resp := postA2A(baseTask("req-skew-a2a", skewOK)); code != http.StatusOK || resp.Error != nil {
		t.Fatalf("A2A should accept +1m clock skew, got status=%d err=%+v", code, resp.Error)
	}
	if code, body := postHTTP(baseTask("req-skew-http", skewOK)); code != http.StatusOK {
		t.Fatalf("HTTP handoff should accept +1m clock skew, got status=%d body=%q", code, body)
	}

	// 2. Excess clock skew (+10m past 24h) and invalid fields must return specific "invalid request: ..." reasons.
	tooFar := time.Now().UTC().Add(24*time.Hour + 10*time.Minute)
	cases := []struct {
		name     string
		mutate   func(*port.RemoteRequest)
		wantPart string
	}{
		{
			name:     "expires_exceeds_limit",
			mutate:   func(r *port.RemoteRequest) { r.Expires = tooFar },
			wantPart: "invalid request: expires",
		},
		{
			name:     "invalid_id",
			mutate:   func(r *port.RemoteRequest) { r.ID = "bad id!" },
			wantPart: "invalid request: invalid id",
		},
		{
			name:     "invalid_seat",
			mutate:   func(r *port.RemoteRequest) { r.Seat = "bad seat" },
			wantPart: "invalid request: invalid seat",
		},
		{
			name:     "empty_request",
			mutate:   func(r *port.RemoteRequest) { r.Request = "   " },
			wantPart: "invalid request: empty request",
		},
		{
			name:     "empty_expected",
			mutate:   func(r *port.RemoteRequest) { r.Expected = "" },
			wantPart: "invalid request: empty expected",
		},
		{
			name:     "payload_too_large",
			mutate:   func(r *port.RemoteRequest) { r.Request = strings.Repeat("a", 32769) },
			wantPart: "invalid request: payload exceeds",
		},
		{
			name:     "empty_parent",
			mutate:   func(r *port.RemoteRequest) { r.Parent = "" },
			wantPart: "invalid request: invalid parent",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			task := baseTask("req-bad-"+tc.name, time.Now().UTC().Add(time.Hour))
			tc.mutate(&task)

			_, a2aResp := postA2A(task)
			if a2aResp.Error == nil || a2aResp.Error.Code != a2a.ErrCodeInvalidParams || !strings.Contains(a2aResp.Error.Message, tc.wantPart) {
				t.Fatalf("A2A: want error containing %q, got %+v", tc.wantPart, a2aResp.Error)
			}

			code, body := postHTTP(task)
			if code != http.StatusBadRequest || !strings.Contains(body, tc.wantPart) {
				t.Fatalf("HTTP: want 400 containing %q, got %d %q", tc.wantPart, code, body)
			}
		})
	}
}
