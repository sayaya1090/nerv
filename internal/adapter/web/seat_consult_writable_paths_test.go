package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestSeatAPI_ConsultWritablePathsProvisionSwitchAndRejectProtected(t *testing.T) {
	t.Parallel()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true, Harnesses: []string{"opencode"}}
	svc := app.NewService(st, declass.New()).WithEndpoints([]zone.EndpointProfile{ep})
	srv, err := NewServer(svc, st, Config{SessionToken: "mgr-tok", UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	postJSON := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+path, strings.NewReader(body))
		req.Header.Set("X-Nerv-Token", "mgr-tok")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		return w
	}

	// 1. Provisioning with protected path must fail with 400.
	badProv := postJSON("/api/seats", `{
		"seat_id":"oc-bad",
		"archetype_id":"backend-dev",
		"zone":"secure",
		"delegate":"opencode",
		"endpoint_profile":"local",
		"allowed_namespaces":["services/**"],
		"consult_writable_paths":["GEMINI.md"]
	}`)
	if badProv.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for protected consult_writable_paths, got %d (%s)", badProv.Code, badProv.Body.String())
	}

	// 2. Provisioning with .omc succeeds and persists normalized consult_writable_paths.
	goodProv := postJSON("/api/seats", `{
		"seat_id":"oc-mem",
		"archetype_id":"backend-dev",
		"zone":"secure",
		"delegate":"opencode",
		"endpoint_profile":"local",
		"allowed_namespaces":["services/**"],
		"consult_writable_paths":[".omc/"]
	}`)
	if goodProv.Code != http.StatusCreated {
		t.Fatalf("expected 201 for valid consult_writable_paths, got %d (%s)", goodProv.Code, goodProv.Body.String())
	}

	getSeats := func() map[string]archetype.Seat {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/seats?zone=secure", nil)
		req.Header.Set("X-Nerv-Token", "mgr-tok")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("GET /api/seats failed: %d (%s)", w.Code, w.Body.String())
		}
		var payload struct {
			Seats map[string]archetype.Seat `json:"seats"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode /api/seats: %v", err)
		}
		return payload.Seats
	}

	seats := getSeats()
	if got := seats["oc-mem"].ConsultWritablePaths; !slices.Equal(got, []string{".omc"}) {
		t.Fatalf("expected ConsultWritablePaths=[.omc], got %v", got)
	}

	// 3. Switch with protected path (.git) must fail with 400.
	badSw := postJSON("/api/seats/oc-mem/switch", `{"zone":"secure","new_consult_writable_paths":[".git"]}`)
	if badSw.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for protected path in switch, got %d (%s)", badSw.Code, badSw.Body.String())
	}

	// 4. Switch updating and then clearing consult_writable_paths works.
	updSw := postJSON("/api/seats/oc-mem/switch", `{"zone":"secure","new_consult_writable_paths":[".omc","cache/notes"]}`)
	if updSw.Code != http.StatusOK {
		t.Fatalf("expected 200 updating consult_writable_paths, got %d (%s)", updSw.Code, updSw.Body.String())
	}
	if got := getSeats()["oc-mem"].ConsultWritablePaths; !slices.Equal(got, []string{".omc", "cache/notes"}) {
		t.Fatalf("expected updated ConsultWritablePaths=[.omc cache/notes], got %v", got)
	}

	clearSw := postJSON("/api/seats/oc-mem/switch", `{"zone":"secure","new_consult_writable_paths":[]}`)
	if clearSw.Code != http.StatusOK {
		t.Fatalf("expected 200 clearing consult_writable_paths, got %d (%s)", clearSw.Code, clearSw.Body.String())
	}
	if got := getSeats()["oc-mem"].ConsultWritablePaths; len(got) != 0 {
		t.Fatalf("expected empty ConsultWritablePaths after clear, got %v", got)
	}
}
