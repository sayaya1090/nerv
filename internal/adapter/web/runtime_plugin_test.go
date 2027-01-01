package web

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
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

func TestRuntimePluginsIndependentSwapRollbackAndRestartPersistence(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	pluginDir := filepath.Join(root, "installed-runtime-plugins")
	if err := os.MkdirAll(pluginDir, 0o700); err != nil {
		t.Fatal(err)
	}

	runtimes := []string{"opencode", "codex", "magi"}
	seatModels := map[string]string{
		"opencode": "opencode-pro",
		"codex":    "o3-mini",
		"magi":     "claudecode/opus",
	}
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}

	type bundle struct {
		pin  agentruntime.Pin
		data []byte
		sig  []byte
	}
	buildBundle := func(rt, version string) bundle {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join("../../../sdk/agentruntime/bundled", rt, "runtime.json"))
		if err != nil {
			t.Fatalf("read bundled %s: %v", rt, err)
		}
		patched := bytes.Replace(raw, []byte(`"version": "1.0.0"`), []byte(fmt.Sprintf(`"version": %q`, version)), 1)
		return bundle{
			pin: agentruntime.Pin{
				ID:        "ext-" + rt,
				Runtime:   rt,
				Version:   version,
				Publisher: pub,
				Digest:    sha256.Sum256(patched),
			},
			data: patched,
			sig:  ed25519.Sign(priv, patched),
		}
	}

	v100 := map[string]bundle{}
	v110 := map[string]bundle{}
	for _, rt := range runtimes {
		v100[rt] = buildBundle(rt, "1.0.0")
		v110[rt] = buildBundle(rt, "1.1.0")
	}

	// Persist installed manifest + signature on disk per runtime to model host restart reload.
	saveInstalledToDisk := func(rt string, b bundle) {
		t.Helper()
		dir := filepath.Join(pluginDir, rt)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "runtime.json"), b.data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "runtime.sig"), b.sig, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "version"), []byte(b.pin.Version), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	loadInstalledFromDisk := func(rt string, slot *delegate.RuntimeSlot) {
		t.Helper()
		dir := filepath.Join(pluginDir, rt)
		data, err := os.ReadFile(filepath.Join(dir, "runtime.json"))
		if err != nil {
			return
		}
		sig, err := os.ReadFile(filepath.Join(dir, "runtime.sig"))
		if err != nil {
			t.Fatal(err)
		}
		verBytes, err := os.ReadFile(filepath.Join(dir, "version"))
		if err != nil {
			t.Fatal(err)
		}
		pin := agentruntime.Pin{
			ID:        "ext-" + rt,
			Runtime:   rt,
			Version:   string(verBytes),
			Publisher: pub,
			Digest:    sha256.Sum256(data),
		}
		if err := slot.Install(pin, data, sig); err != nil {
			t.Fatalf("reload %s %s after restart: %v", rt, pin.Version, err)
		}
	}

	type hostInstance struct {
		store *jsonl.Store
		svc   *app.Service
		srv   *Server
		slots map[string]*delegate.RuntimeSlot
	}
	bootHost := func() *hostInstance {
		t.Helper()
		st, err := jsonl.New(root)
		if err != nil {
			t.Fatal(err)
		}
		slots := map[string]*delegate.RuntimeSlot{}
		adapters := map[string]port.DelegateAdapter{}
		for _, rt := range runtimes {
			sl := delegate.NewRuntimeSlot(delegate.Config{Harness: rt, StateRoot: root, BinaryOverride: "/bin/sh"})
			loadInstalledFromDisk(rt, sl)
			slots[rt] = sl
			adapters[rt] = delegate.NewConsultOnlyDelegate(sl)
		}
		svc := app.NewService(st, nil).WithExecutionEngine(nil, nil, adapters)
		srv, err := NewServer(svc, st, Config{SessionToken: "sec-tok", OpenToken: "open-tok"})
		if err != nil {
			t.Fatal(err)
		}
		return &hostInstance{store: st, svc: svc, srv: srv, slots: slots}
	}

	querySeats := func(srv *Server) (map[string]port.RuntimePlugin, map[string]archetype.Seat) {
		t.Helper()
		req := httptest.NewRequest("GET", "http://127.0.0.1:8570/api/seats?zone=secure", nil)
		req.Header.Set("X-Nerv-Token", "sec-tok")
		req.Header.Set("Origin", "http://127.0.0.1:8570")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("GET /api/seats status=%d body=%s", rec.Code, rec.Body.String())
		}
		var resp struct {
			Plugins map[string]port.RuntimePlugin `json:"runtime_plugins"`
			Seats   map[string]struct {
				SeatID   string `json:"seat_id"`
				Delegate string `json:"delegate"`
				Model    string `json:"model"`
			} `json:"seats"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode /api/seats: %v", err)
		}
		seatMap := map[string]archetype.Seat{}
		for k, s := range resp.Seats {
			id := s.SeatID
			if id == "" {
				id = k
			}
			seatMap[id] = archetype.Seat{SeatID: id, Delegate: s.Delegate, Model: s.Model}
		}
		return resp.Plugins, seatMap
	}

	type caseSnapshot struct {
		ID   string
		Goal string
	}
	queryCases := func(srv *Server) map[string]caseSnapshot {
		t.Helper()
		req := httptest.NewRequest("GET", "http://127.0.0.1:8570/api/cases?zone=secure", nil)
		req.Header.Set("X-Nerv-Token", "sec-tok")
		req.Header.Set("Origin", "http://127.0.0.1:8570")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("GET /api/cases status=%d body=%s", rec.Code, rec.Body.String())
		}
		var resp struct {
			Cases []struct {
				CaseID string `json:"case_id"`
				ID     string `json:"id"`
				Goal   string `json:"goal"`
			} `json:"cases"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode /api/cases: %v", err)
		}
		out := map[string]caseSnapshot{}
		for _, c := range resp.Cases {
			id := c.CaseID
			if id == "" {
				id = c.ID
			}
			out[id] = caseSnapshot{ID: id, Goal: c.Goal}
		}
		return out
	}

	assertVersionsAndWork := func(h *hostInstance, phase string, wantVers map[string]string) {
		t.Helper()
		plugins, seats := querySeats(h.srv)
		cases := queryCases(h.srv)
		for _, rt := range runtimes {
			st, ok := plugins[rt]
			if !ok {
				t.Fatalf("[%s] missing runtime_plugins[%s]", phase, rt)
			}
			wantVer := wantVers[rt]
			if wantVer == "" {
				if st.Available || st.Version != "" {
					t.Fatalf("[%s] %s expected uninstalled, got %+v", phase, rt, st)
				}
			} else {
				if !st.Available || st.Version != wantVer {
					t.Fatalf("[%s] %s expected available=true version=%s, got %+v", phase, rt, wantVer, st)
				}
			}
			seatID := "seat-" + rt
			seat, ok := seats[seatID]
			if !ok || seat.Delegate != rt || seat.Model != seatModels[rt] {
				t.Fatalf("[%s] seat %s not preserved: got %+v", phase, seatID, seat)
			}
			caseID := "CASE-RT-" + rt
			c, ok := cases[caseID]
			if !ok || c.ID != caseID || c.Goal != "preserve work for "+rt {
				t.Fatalf("[%s] case %s not preserved: got %+v (all=%+v)", phase, caseID, c, cases)
			}
		}
		t.Logf("[%s] verified plugins={opencode:%s, codex:%s, magi:%s} seats=3 cases=3 preserved",
			phase, plugins["opencode"].Version, plugins["codex"].Version, plugins["magi"].Version)
	}

	// Step 1: Initial install v1.0.0 for all three plugins + provision seats & open cases
	for _, rt := range runtimes {
		saveInstalledToDisk(rt, v100[rt])
	}
	host := bootHost()
	for _, rt := range runtimes {
		seatID := "seat-" + rt
		if err := host.svc.ProvisionSeat(ctx, archetype.Seat{
			SeatID:            seatID,
			ArchetypeID:       archetype.BackendDev,
			Zone:              zone.Secure,
			Delegate:          rt,
			Model:             seatModels[rt],
			EndpointProfile:   "local",
			AllowedNamespaces: []string{"services/**"},
		}, zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}); err != nil {
			t.Fatalf("ProvisionSeat(%s): %v", seatID, err)
		}
		if _, err := host.svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
			ID:           "CASE-RT-" + rt,
			Goal:         "preserve work for " + rt,
			Zone:         zone.Secure,
			AssignedSeat: seatID,
			MaxMinutes:   30,
			MaxCostUSD:   2,
		}); err != nil {
			t.Fatalf("OpenCase(%s): %v", rt, err)
		}
	}
	want := map[string]string{"opencode": "1.0.0", "codex": "1.0.0", "magi": "1.0.0"}
	assertVersionsAndWork(host, "initial-v1.0.0", want)

	// Step 2: For each plugin independently: swap 1.0.0 -> 1.1.0, restart host, rollback 1.1.0 -> 1.0.0, restart host
	for _, target := range runtimes {
		// Swap target 1.0.0 -> 1.1.0 without touching the other two plugins
		if err := host.slots[target].Install(v110[target].pin, v110[target].data, v110[target].sig); err != nil {
			t.Fatalf("swap %s to 1.1.0: %v", target, err)
		}
		saveInstalledToDisk(target, v110[target])
		want[target] = "1.1.0"
		assertVersionsAndWork(host, target+"-swap-1.0.0->1.1.0", want)

		// Isolated host restart after swap
		host.srv.Close()
		host = bootHost()
		assertVersionsAndWork(host, target+"-restart-after-swap-1.1.0", want)

		// Rollback target 1.1.0 -> 1.0.0 without touching the other two plugins
		if err := host.slots[target].Install(v100[target].pin, v100[target].data, v100[target].sig); err != nil {
			t.Fatalf("rollback %s to 1.0.0: %v", target, err)
		}
		saveInstalledToDisk(target, v100[target])
		want[target] = "1.0.0"
		assertVersionsAndWork(host, target+"-rollback-1.1.0->1.0.0", want)

		// Isolated host restart after rollback
		host.srv.Close()
		host = bootHost()
		assertVersionsAndWork(host, target+"-restart-after-rollback-1.0.0", want)
	}
	host.srv.Close()
}
