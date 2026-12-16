package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
)

func TestHandleCreateCase_IdempotencyKeyPreventsDuplicateCreation(t *testing.T) {
	t.Parallel()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := app.NewService(st, declass.New())
	srv, err := NewServer(svc, st, Config{
		SessionToken: "sec-tok",
		OpenToken:    "open-tok",
		StaticRoot:   t.TempDir(),
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	body := []byte(`{"goal":"중복 생성 방지 테스트","zone":"secure","idempotency_key":"guide:inq-dup-1"}`)
	doPost := func(payload []byte) (*httptest.ResponseRecorder, caseflow.Case) {
		req := httptest.NewRequest(http.MethodPost, "/api/cases", bytes.NewReader(payload))
		req.Host = "127.0.0.1:18180"
		req.Header.Set("X-Nerv-Token", "sec-tok")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		var out caseflow.Case
		_ = json.NewDecoder(rec.Body).Decode(&out)
		return rec, out
	}

	rec1, c1 := doPost(body)
	if rec1.Code != http.StatusCreated {
		t.Fatalf("first create expected 201, got %d (%s)", rec1.Code, rec1.Body.String())
	}
	if c1.ID == "" {
		t.Fatal("first create returned empty case ID")
	}

	rec2, c2 := doPost(body)
	if rec2.Code != http.StatusOK {
		t.Fatalf("duplicate create with same idempotency_key expected 200, got %d (%s)", rec2.Code, rec2.Body.String())
	}
	if c2.ID != c1.ID {
		t.Fatalf("duplicate create returned different case ID: got %q, want %q", c2.ID, c1.ID)
	}

	// Distinct idempotency_key creates a new case normally.
	rec3, c3 := doPost([]byte(`{"goal":"다른 키 테스트","zone":"secure","idempotency_key":"guide:inq-dup-2"}`))
	if rec3.Code != http.StatusCreated {
		t.Fatalf("distinct idempotency_key expected 201, got %d", rec3.Code)
	}
	if c3.ID == "" || c3.ID == c1.ID {
		t.Fatalf("expected new case ID for distinct key, got %q (same as %q)", c3.ID, c1.ID)
	}
}
