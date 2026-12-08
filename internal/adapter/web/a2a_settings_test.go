package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
)

func TestWebA2ASettingsRoundTripAndAgentCardEndpoint(t *testing.T) {
	dir := t.TempDir()
	st, err := jsonl.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)
	cfgPath := filepath.Join(dir, "nerv.toml")
	srv, err := NewServer(svc, st, Config{
		ConfigPath:   cfgPath,
		SessionToken: "sec-tok",
		OpenToken:    "open-tok",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	// Spin up a live A2ABridgeServer.
	bridgeDel := delegate.NewCLIDelegate(delegate.Config{Harness: "agy"})
	bridgeSrv := httptest.NewServer(delegate.NewA2ABridgeServer(bridgeDel, "", "bridge-secret", "live bridge"))
	defer bridgeSrv.Close()
	t.Setenv("TEST_WEB_A2A_TOKEN", "bridge-secret")

	// 1. Save A2A delegate via POST /api/settings.
	payload := map[string]any{
		"deployment_tier": "hybrid-zones",
		"delegates": []map[string]any{{
			"name":     "a2a-agy",
			"protocol": "a2a",
			"a2a_url":  bridgeSrv.URL,
			"auth_env": "TEST_WEB_A2A_TOKEN",
			"model":    "gemini-2.5",
		}},
	}
	body, _ := json.Marshal(payload)
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/settings", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer sec-tok")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/settings = %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Verify GET /api/settings returns saved A2A delegate.
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/settings?zone=secure", nil)
	req.Header.Set("Authorization", "Bearer sec-tok")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/settings = %d: %s", rec.Code, rec.Body.String())
	}
	var gotSettings struct {
		Delegates []webDelegateProfile `json:"delegates"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &gotSettings); err != nil {
		t.Fatal(err)
	}
	if len(gotSettings.Delegates) != 1 || gotSettings.Delegates[0].Name != "a2a-agy" || gotSettings.Delegates[0].A2AURL != bridgeSrv.URL {
		t.Fatalf("unexpected delegates: %+v", gotSettings.Delegates)
	}

	// 3. Verify GET /api/a2a/card?delegate=a2a-agy fetches the live Agent Card.
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/a2a/card?delegate=a2a-agy", nil)
	req.Header.Set("Authorization", "Bearer sec-tok")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/a2a/card = %d: %s", rec.Code, rec.Body.String())
	}
	var gotCard struct {
		Delegate string `json:"delegate"`
		Card     struct {
			Name string `json:"name"`
			URL  string `json:"url"`
		} `json:"card"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &gotCard); err != nil {
		t.Fatal(err)
	}
	if gotCard.Delegate != "a2a-agy" || gotCard.Card.Name != "agy" {
		t.Fatalf("unexpected a2a card response: %+v", gotCard)
	}

	// 4. Open viewer token must be rejected from /api/a2a/card.
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/a2a/card?delegate=a2a-agy", nil)
	req.Header.Set("Authorization", "Bearer open-tok")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for open token, got %d", rec.Code)
	}
}
