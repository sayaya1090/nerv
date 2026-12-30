package web

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestBackMergeRetryAuthorization(t *testing.T) {
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil).WithDeploymentTier("hybrid-zones")
	s, err := NewServer(svc, st, Config{SessionToken: "manager", OpenToken: "viewer", UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, action := range []string{"observe", "retry"} {
		for _, tc := range []struct {
			token string
			want  int
		}{{"viewer", 403}, {"manager", 409}} {
			req := httptest.NewRequest("POST", "/api/releases/REL-ACTOR/back-merge/"+action, strings.NewReader(`{"attempt":0,"intent":"stale","candidate_sha":"stale"}`))
			req.Host = "localhost"
			req.Header.Set("X-Nerv-Token", tc.token)
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			s.ServeHTTP(w, req)
			if w.Code != tc.want {
				t.Fatalf("%d: %s", w.Code, w.Body.String())
			}
		}
	}
}

type observeHTTPConnector struct {
	fakeBackMergeWebConnector
	port.BackMergeActions
	reads int
}

func (*observeHTTPConnector) EndpointOrigin() string { return "https://api.github.com" }

func (f *observeHTTPConnector) ObserveBackMerge(_ context.Context, m delivery.BackMergeMilestone) (delivery.BackMergeMilestone, error) {
	f.reads++
	m.Status, m.Pending, m.PRNumber = "ci_running", false, 1058
	return m, nil
}

func TestBackMergeObserveHTTP(t *testing.T) {
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	conn := &observeHTTPConnector{}
	sha := strings.Repeat("a", 40)
	m := delivery.BackMergeMilestone{ID: "back-merge", Connector: conn.Name(), Intent: "intent", Candidate: sha, Repo: conn.Target(), Branch: "release/v1", Status: "running", RunID: 33, Attempt: 1, Pending: true, Started: time.Now().Unix(), RetryAt: time.Now().Unix() + 300}
	rel := delivery.Release{ReleaseID: "REL-OBSERVE", Zone: zone.Secure, TargetRepoID: "nerv", ReleaseBranch: m.Branch, State: delivery.ReleaseBackMerging, Deployment: delivery.DeploymentPlan{Connector: m.Connector, CandidateSHA: sha}, BackMerge: &m}
	data, _ := json.Marshal(rel)
	if _, err = st.AppendGlobal(t.Context(), zone.Secure, ledger.Event{Type: ledger.ReleaseDeployed, Zone: zone.Secure, Data: data}); err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil).WithDeploymentTier("hybrid-zones").WithConnectors(map[string]port.ExternalConnector{conn.Name(): conn})
	server, err := NewServer(svc, st, Config{SessionToken: "manager", UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	call := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/releases/REL-OBSERVE/back-merge/observe", strings.NewReader(body))
		req.Host = "localhost"
		req.Header.Set("X-Nerv-Token", "manager")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		server.ServeHTTP(w, req)
		return w
	}
	if w := call(`{"intent":"intent"}`); w.Code != 400 {
		t.Fatal(w.Code)
	}
	body := `{"intent":"intent","attempt":1,"candidate_sha":"` + sha + `"}`
	w := call(body)
	var gate delivery.BackMergeMilestone
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &gate) != nil || gate.Status != "ci_running" || gate.Pending || gate.ObserveAfter <= time.Now().Unix() {
		t.Fatal(w.Code, w.Body.String())
	}
	w = call(body)
	retry, err := strconv.Atoi(w.Header().Get("Retry-After"))
	if w.Code != 429 || err != nil || retry < 1 || retry > 8 || conn.reads != 1 {
		t.Fatal(w.Code, retry, conn.reads)
	}
}
