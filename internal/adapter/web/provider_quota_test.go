package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/telemetry"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type quotaFixture struct {
	wsSeatStubDelegate
	binding string
	calls   atomic.Int32
	read    func() port.QuotaReading
}

func (f *quotaFixture) QuotaBinding() string { return f.binding }
func (f *quotaFixture) ReadProviderQuota(context.Context) port.QuotaReading {
	f.calls.Add(1)
	return f.read()
}
func quotaSuccess() port.QuotaReading {
	pct := 0.0
	return port.QuotaReading{Status: "ok", Windows: []port.ProviderWindow{{ID: "primary", RemainingPct: &pct}}}
}

func TestProviderQuotaAPI(t *testing.T) {
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &quotaFixture{wsSeatStubDelegate: wsSeatStubDelegate{name: "codex"}, binding: "private-account", read: quotaSuccess}
	svc := app.NewService(store, nil).WithDeploymentTier("hybrid-zones").WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"codex": f})
	ctx := context.Background()
	for _, id := range []string{"a", "b"} {
		if err := svc.ProvisionSeat(ctx, archetype.Seat{SeatID: id, ArchetypeID: archetype.BackendDev, Delegate: "codex", Zone: zone.Secure, AllowedNamespaces: []string{"services/orders/**"}}, zone.EndpointProfile{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.ApplyRuntimeConfig(app.RuntimeConfigBundle{Workspaces: map[string]workspace.Workspace{
		"alpha": {ID: "alpha", Name: "Alpha", Seats: []string{"a", "b"}},
		"beta":  {ID: "beta", Name: "Beta", Seats: []string{"b"}},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RecordDelegateStatus(ctx, telemetry.DelegateStatus{Delegate: "codex", Zone: zone.Secure, State: telemetry.StateHealthy, Quota: telemetry.QuotaWindow{RemainingPct: -1}}); err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(svc, store, Config{UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	viewer := createWorkspaceTestSession(t, srv, "viewer", "alpha", "viewer")
	op := createWorkspaceTestSession(t, srv, "op", "alpha", "operator")
	beta := createWorkspaceTestSession(t, srv, "other", "beta", "operator")
	call := func(who *http.Cookie, scope, body string, want int) []byte {
		t.Helper()
		method, path := "GET", "/api/agents"
		if body != "" {
			method, path = "POST", path+"/quota/refresh"
		}
		r := httptest.NewRequest(method, "https://localhost"+path+"?"+scope, strings.NewReader(body))
		r.Header.Set("Origin", "https://localhost")
		r.Header.Set("Content-Type", "application/json")
		if who != nil {
			r.AddCookie(who)
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		if w.Code != want || strings.Contains(w.Body.String(), f.binding) {
			t.Fatalf("HTTP %d want %d: %s", w.Code, want, w.Body.String())
		}
		if want >= 400 && !strings.Contains(w.Body.String(), `"error":`) {
			t.Fatal("error contract")
		}
		if want == 429 && w.Header().Get("Retry-After") == "" {
			t.Fatal("missing Retry-After")
		}
		return w.Body.Bytes()
	}
	const scope = "zone=secure&workspace_id=alpha"
	const other = "zone=secure&workspace_id=beta"
	list := func(who *http.Cookie, scope string) quotaAgent {
		t.Helper()
		var resp struct{ Agents []quotaAgent }
		if err := json.Unmarshal(call(who, scope, "", 200), &resp); err != nil || len(resp.Agents) != 1 {
			t.Fatalf("shared runtime must appear once: %+v %v", resp, err)
		}
		return resp.Agents[0]
	}
	a := list(op, scope)
	if a.RuntimeID == "" || a.ProviderQuota.Status != "unknown" || !a.ProviderQuota.CanRefresh || a.ProviderQuota.Windows == nil || f.calls.Load() != 0 {
		t.Fatal(a)
	}
	body := `{"runtime_id":"` + a.RuntimeID + `"}`
	call(nil, scope, body, 401)
	call(viewer, scope, body, 403)
	call(op, "zone=open&workspace_id=alpha", body, 403)
	call(op, other, body, 403)
	call(beta, other, body, 404)
	call(op, scope, `{"runtime_id":"rt","account":"x"}`, 400)
	if f.calls.Load() != 0 {
		t.Fatal("provider called on rejected request")
	}
	data := call(op, scope, body, 200)
	var resp struct {
		ID    string                     `json:"runtime_id"`
		Quota map[string]json.RawMessage `json:"provider_quota"`
	}
	if err := json.Unmarshal(data, &resp); err != nil || resp.ID != a.RuntimeID {
		t.Fatal(string(data))
	}
	for _, key := range []string{"status", "source", "windows", "observed_at", "stale", "can_refresh", "retry_at"} {
		if resp.Quota[key] == nil {
			t.Fatal("missing " + key)
		}
	}
	var windows []map[string]any
	if json.Unmarshal(resp.Quota["windows"], &windows) != nil || len(windows) != 1 || len(windows[0]) != 7 || windows[0]["remaining_pct"] != float64(0) {
		t.Fatal(string(data))
	}
	call(op, scope, body, 429)
	cached := list(viewer, scope)
	if cached.ProviderQuota.CanRefresh || cached.ProviderQuota.Status != "ok" || cached.Quota.RemainingPct != -1 || cached.State != telemetry.StateHealthy || cached.RuntimeID != a.RuntimeID {
		t.Fatal(cached)
	}
	if b := list(beta, other); b.RuntimeID == a.RuntimeID || b.ProviderQuota.ObservedAt != nil {
		t.Fatal("shared cache across workspaces")
	}
	f.binding = "new-account"
	if b := list(op, scope); b.RuntimeID == a.RuntimeID || b.ProviderQuota.ObservedAt != nil {
		t.Fatal("reused previous credentials")
	}
	call(op, scope, body, 404)
	if f.calls.Load() != 1 {
		t.Fatal("extra provider reads")
	}
	f.read = func() port.QuotaReading { return port.QuotaReading{Status: "auth_expired"} }
	next := list(op, scope)
	respBody := call(op, scope, `{"runtime_id":"`+next.RuntimeID+`"}`, 200)
	if !strings.Contains(string(respBody), `"status":"auth_expired"`) || !strings.Contains(string(respBody), `"windows":[]`) {
		t.Fatal(string(respBody))
	}
	if row := list(op, scope); row.State != telemetry.StateHealthy || row.ProviderQuota.Stale || row.ProviderQuota.ObservedAt != nil {
		t.Fatal(row)
	}
}

func TestProviderQuotaSupportAndBinding(t *testing.T) {
	f := &quotaFixture{wsSeatStubDelegate: wsSeatStubDelegate{name: "codex"}, binding: "private"}
	s := &Server{svc: app.NewService(nil, nil).WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"codex": f})}
	seat := archetype.Seat{Zone: zone.Secure, Delegate: "codex", Model: "m"}
	row := func(st archetype.Seat) quotaAgent {
		return s.quotaAgents(st.Zone, nil, map[string]archetype.Seat{st.SeatID: st}, nil, st.Zone == zone.Secure)[0]
	}
	id := row(seat).RuntimeID
	seat.SeatID = "renamed"
	if a := row(seat); a.RuntimeID != id || a.ProviderQuota.Status != "unknown" || !a.ProviderQuota.CanRefresh {
		t.Fatal(a)
	}
	for _, other := range []archetype.Seat{
		{Zone: zone.Open, Delegate: "codex"},
		{Zone: zone.Secure, Delegate: "codex", EndpointProfile: "custom"},
		{Zone: zone.Secure, Delegate: "other"},
	} {
		if a := row(other); a.RuntimeID == id || a.ProviderQuota.Status != "unsupported" || a.ProviderQuota.CanRefresh {
			t.Fatal(a)
		}
	}
	s.svc.WithDeploymentTier("airgapped")
	if row(seat).ProviderQuota.CanRefresh {
		t.Fatal("airgapped runtime exposed refresh")
	}
}

func TestProviderQuotaCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var c providerQuotaCache
		release := make(chan struct{})
		f := &quotaFixture{read: func() port.QuotaReading { <-release; return quotaSuccess() }}
		a := quotaAgent{RuntimeID: "rt", reader: f}
		results := make(chan providerQuota, 4)
		for range 4 {
			go func() { q, _ := c.refresh(context.Background(), a); results <- q }()
		}
		synctest.Wait()
		if f.calls.Load() != 1 {
			t.Fatal("overlapping reads not coalesced")
		}
		close(release)
		for range 4 {
			if q := <-results; q.Status != "ok" || q.Stale || q.ObservedAt == nil {
				t.Fatal(q)
			}
		}
		last := c.snapshot("rt", time.Now())
		time.Sleep(quotaTTL)
		if !c.snapshot("rt", time.Now()).Stale {
			t.Fatal("cache not stale")
		}
		for _, status := range []string{"rate_limited", "auth_expired", "error"} {
			f.read = func() port.QuotaReading { return port.QuotaReading{Status: status} }
			q, _ := c.refresh(context.Background(), a)
			if !q.Stale || q.ObservedAt != last.ObservedAt || q.Status != status || len(q.Windows) != 1 || q.RetryAt == nil {
				t.Fatal(q)
			}
			time.Sleep(time.Minute)
		}
		a.RuntimeID = "new"
		q, _ := c.refresh(context.Background(), a)
		if q.Stale || q.ObservedAt != nil || q.Windows == nil || len(q.Windows) != 0 || q.Status != "error" {
			t.Fatal(q)
		}
		// A provider reply arriving after a login change must never populate the old key.
		a.RuntimeID = "rotated"
		f.read = func() port.QuotaReading { f.binding = "replacement"; return quotaSuccess() }
		q, _ = c.refresh(context.Background(), a)
		if q.ObservedAt != nil || q.Status != "unknown" || len(q.Windows) != 0 {
			t.Fatal("accepted late response")
		}
	})
}
