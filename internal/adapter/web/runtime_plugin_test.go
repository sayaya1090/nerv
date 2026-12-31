package web

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/port"
	"github.com/sayaya1090/nerv/sdk/agentruntime"
)

func TestRuntimeSeatsAPI(t *testing.T) {
	root := t.TempDir()
	store, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	slot := delegate.NewRuntimeSlot(delegate.Config{Harness: "codex", StateRoot: root, BinaryOverride: "/bin/sh"})
	svc := app.NewService(store, nil).WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"codex": delegate.NewConsultOnlyDelegate(slot)})
	srv, err := NewServer(svc, store, Config{SessionToken: "sec-tok", OpenToken: "open-tok"})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	check := func(want bool) {
		t.Helper()
		req := httptest.NewRequest("GET", "http://127.0.0.1:8570/api/seats", nil)
		req.Header.Set("X-Nerv-Token", "sec-tok")
		req.Header.Set("Origin", "http://127.0.0.1:8570")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		var body struct {
			Plugins   map[string]port.RuntimePlugin `json:"runtime_plugins"`
			Providers map[string]json.RawMessage    `json:"runtime_providers"`
		}
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
			t.Fatal(rec.Code)
		}
		st, ok := body.Plugins["codex"]
		if !ok || st.Available != want || st.Features == nil || body.Providers == nil || body.Providers["codex"] != nil {
			t.Fatal(st)
		}
		if want && (st.Version != "1.0.0" || len(st.Features) != 1 || st.Features[0] != "resume") {
			t.Fatal(st)
		}
	}
	check(false)
	b, err := os.ReadFile("../../../sdk/agentruntime/bundled/codex/runtime.json")
	if err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	pin := agentruntime.Pin{ID: "ext-codex", Runtime: "codex", Version: "1.0.0", Publisher: pub, Digest: sha256.Sum256(b)}
	if err := slot.Install(pin, b, ed25519.Sign(priv, b)); err != nil {
		t.Fatal(err)
	}
	check(true)
	slot.Remove()
	check(false)
}
