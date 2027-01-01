//go:build coupling_integration

package web

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"github.com/sayaya1090/nerv/sdk/pluginbundle"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/features"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"github.com/sayaya1090/nerv/sdk/pluginmanifest"
)

type couplingHistory map[string]string

func (h couplingHistory) CommitPaths(_ context.Context, _, sha string) ([]byte, error) {
	return []byte(h[sha]), nil
}
func (h couplingHistory) CaseCommits(context.Context, string, string) ([]byte, error) {
	return nil, nil
}

// Run with two independently packaged releases, never against an operator store.
func TestCouplingLifecycle(t *testing.T) { runCouplingLifecycle(t, false) }

// Only the signed coupling releases are present in the host-only fixture.
func TestPinnedCouplingLifecycle(t *testing.T) { runCouplingLifecycle(t, true) }

// TestAnalysisOnlyFirstInstall verifies CASE-NERV-1493: on a fresh host where ext-org-coupling
// has NEVER been registered or installed, installing only ext-org-analysis 1.0.0 rejects bad
// signatures/unapproved projections, isolates workspaces, serves impact evaluation (200) while
// rejecting explicit diagnosis (403), serves the exact packaged frame.html, and revokes access
// cleanly on disable/remove.
func TestAnalysisOnlyFirstInstall(t *testing.T) {
	const couplingID = "ext-org-coupling"
	const analysisID = "ext-org-analysis"
	const impact = "/api/packages/ext-org-analysis/read?zone=secure&kind=impact"
	const diagnose = "/api/packages/ext-org-analysis/read?zone=secure&kind=diagnosis"
	const analysisRead = "/api/packages/ext-org-analysis/read"

	root := os.Getenv("COUPLING_RELEASES")
	if root == "" {
		t.Fatal("COUPLING_RELEASES is required")
	}
	ctx := t.Context()
	storeDir := t.TempDir()
	st, err := jsonl.New(storeDir)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := features.Builtins()
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil).WithRepos(map[string]string{"repo": "fixture"})
	svc.WithCapabilities(reg)
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"one": {ID: "one", Seats: []string{"dev"}, Repositories: []string{"repo"}},
		"two": {ID: "two", Repositories: []string{"repo"}},
	})
	s, err := NewServer(svc, st, Config{Capabilities: reg, SessionToken: "mgr"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	call, manage := pluginTestClient(t, &s)
	assertOrgRoutesAbsent(t, s, "initial", "one", "two")
	// Confirm zero coupling provider history on this fresh host.
	if _, exists := s.packages[couplingID]; exists {
		t.Fatalf("expected fresh host without %s", couplingID)
	}
	call("one", impact, "", 403)
	call("one", diagnose, "", 403)
	call("one", analysisRead, "", 403)

	// Register ONLY ext-org-analysis 1.0.0: verify unapproved projection and bad signature are rejected.
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	readDist := func(name string) []byte {
		b, e := os.ReadFile(filepath.Join(root, "analysis", "1.0.0", "dist", name))
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	raw, artifact := readDist("manifest.json"), readDist("artifact.bin")
	m, err := pluginmanifest.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	sig := ed25519.Sign(priv, raw)
	pin := pluginmanifest.Pin{ID: analysisID, Source: m.Source, KeyID: m.KeyID, PublicKey: pub}
	if e := s.LoadExternal(ctx, pin, "1.0.0", raw, sig, artifact); e != pluginmanifest.ErrSource {
		t.Fatalf("expected ErrSource for unapproved projection, got %v", e)
	}
	pin.Projection = pluginmanifest.AnalysisRead
	if e := s.LoadExternal(ctx, pin, "1.0.0", raw, make([]byte, ed25519.SignatureSize), artifact); e == nil {
		t.Fatal("invalid signature accepted for ext-org-analysis")
	}
	if e := s.LoadExternal(ctx, pin, "1.0.0", raw, sig, artifact); e != nil {
		t.Fatalf("LoadExternal ext-org-analysis 1.0.0: %v", e)
	}
	files, err := pluginbundle.Inspect(m, artifact)
	if err != nil || len(files["frame.html"]) == 0 {
		t.Fatalf("missing packaged frame.html: %v", err)
	}
	t.Logf("registered analysis-only 1.0.0 %x", sha256.Sum256(artifact))

	// Allow, install, and enable ONLY ext-org-analysis on workspace "one".
	manage(analysisID, "", "allow")
	manage(analysisID, "one", "install")
	call("one", impact, "", 403)
	manage(analysisID, "one", "enable")

	if b := call("one", analysisRead, "", 200).Body.String(); !strings.Contains(b, `"kind":"impact"`) || !strings.Contains(b, `"impact":{}`) {
		t.Fatal("missing empty standalone impact", b)
	}
	call("one", diagnose, "", 403)
	call("one", analysisRead+"?zone=secure&kind=other", "", 403)
	call("one", diagnose+"&kind=impact", "", 403)
	// Still zero coupling provider ever registered/installed.
	if _, exists := s.packages[couplingID]; exists {
		t.Fatalf("unexpected %s registered during analysis-only first install", couplingID)
	}

	// Workspace "two" isolation: impact, read, and module-session all return 403.
	call("two", impact, "", 403)
	call("two", analysisRead, "", 403)

	// Record one completed provision so impact evaluation can run without coupling data.
	applied := time.Now().UTC().Add(-48 * time.Hour)
	provData, _ := json.Marshal(map[string]any{
		"provision_id":  "orgprov_first_1",
		"proposal_id":   "prop_first_1",
		"seat_id":       "dev",
		"workspace_ids": []string{"one"},
		"repo_id":       "repo",
		"applied_at":    applied,
	})
	if _, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{
		Type:  ledger.Type("org.provision.completed"),
		Zone:  zone.Secure,
		TS:    applied,
		Actor: ledger.Actor{Kind: "manager", ID: "admin"},
		Data:  provData,
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Impact evaluation succeeds (200) without coupling provider.
	var report app.OrgImpactReport
	if err := inspectImpact(t, s, "orgprov_first_1", &report); err != nil ||
		report.LLMCalls != 0 || report.WindowDays != 14 || report.TargetProvision == nil ||
		report.TargetProvision.ProvisionID != "orgprov_first_1" || report.Before == nil || report.After == nil || report.Verdict != "inconclusive" {
		t.Fatalf("unexpected impact report on analysis-only first install: err=%v report=%+v", err, report)
	}
	// 2. Explicit diagnosis is rejected (403) because coupling provider is absent.
	call("one", diagnose, "", 403)
	// 3. Analysis plugin read succeeds (200) on workspace "one".
	call("one", analysisRead, "", 200)
	t.Logf("PASS analysis_only_first_install impact=200(verdict=%s) diagnose=403 analysis_read=200 workspace_two=403", report.Verdict)

	// 4. Frame session & isolation headers + disable/remove revocation.
	var catalog CapabilityCatalog
	if err := json.Unmarshal(call("one", capabilitiesPath, "", 200).Body.Bytes(), &catalog); err != nil || catalog.Revision == "" {
		t.Fatalf("missing catalog revision: %v", err)
	}
	const prefix = "/api/packages/ext-org-analysis/"
	query := "?zone=secure&v=" + catalog.Revision
	sessionPath := prefix + "module-session" + query
	call("two", sessionPath, "", 403)
	cookies := call("one", sessionPath, "", 200).Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != moduleCookie {
		t.Fatal("missing frame cookie on analysis-only first install")
	}
	fetchFrame := func(wantStatus int) {
		t.Helper()
		r := httptest.NewRequest("GET", "https://localhost"+prefix+"frame.html"+query+"&workspace_id=one", nil)
		r.Header.Set("Sec-Fetch-Dest", "iframe")
		r.AddCookie(cookies[0])
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != wantStatus {
			t.Fatalf("analysis-only frame got %d want %d", w.Code, wantStatus)
		}
		if wantStatus == 200 {
			if !bytes.Equal(w.Body.Bytes(), files["frame.html"]) ||
				w.Header().Get("Cache-Control") != "no-store" ||
				w.Header().Get("Referrer-Policy") != "no-referrer" ||
				!strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox allow-scripts; default-src 'none'") {
				t.Fatal("unexpected frame or isolation headers on analysis-only first install")
			}
		} else if strings.Contains(w.Body.String(), "nerv:init") || call("one", sessionPath, "", wantStatus).Header().Get("Set-Cookie") != "" {
			t.Fatal("stale frame or session issued after revocation")
		}
	}
	fetchFrame(200)
	manage(analysisID, "one", "disable")
	fetchFrame(403)
	call("one", impact, "", 403)
	call("one", analysisRead, "", 403)
	manage(analysisID, "one", "remove")
	fetchFrame(403)
	s.UnloadExternal(analysisID, "1.0.0")
	call("one", analysisRead, "", 403)
	// Core endpoints remain healthy on both workspaces.
	for _, ws := range []string{"one", "two"} {
		for _, p := range []string{"/api/cases", "/api/seats", "/api/telemetry/usage", "/api/org-optimization/proposals"} {
			if !json.Valid(call(ws, p, "", 200).Body.Bytes()) {
				t.Fatalf("core endpoint %s %s invalid after analysis-only removal", ws, p)
			}
		}
	}
	t.Logf("PASS analysis_only_first_install frame_match=true revoked_disable_remove=403 core_checks=8")
}

func runCouplingLifecycle(t *testing.T, pinned bool) {
	const couplingID = "ext-org-coupling"
	root := os.Getenv("COUPLING_RELEASES")
	if root == "" {
		t.Fatal("COUPLING_RELEASES is required")
	}
	ctx := t.Context()
	storeDir := t.TempDir()
	start := func() (*Server, *jsonl.Store) {
		t.Helper()
		st, err := jsonl.New(storeDir)
		if err != nil {
			t.Fatal(err)
		}
		reg, err := features.Builtins()
		if err != nil {
			t.Fatal(err)
		}
		history := fixtureHistory()
		svc := app.NewService(st, nil).WithRepositoryPorts(port.RepositoryPorts{History: history}).WithRepos(map[string]string{"repo": "fixture"})
		svc.WithCapabilities(reg)
		svc.WithWorkspaces(map[string]workspace.Workspace{"one": {ID: "one", Seats: []string{"dev"}, Repositories: []string{"repo"}}, "two": {ID: "two", Repositories: []string{"repo"}}})
		s, err := NewServer(svc, st, Config{Capabilities: reg, SessionToken: "mgr"})
		if err != nil {
			t.Fatal(err)
		}
		return s, st
	}
	s, st := start()
	defer func() {
		if s != nil {
			s.Close()
		}
	}()
	call, manage := pluginTestClient(t, &s)
	assertOrgRoutesAbsent(t, s, "initial", "one", "two")
	act := func(ws, action string) { manage(couplingID, ws, action) }
	// Test publisher only. No signing keys are available to the host.
	pub, err := base64.RawURLEncoding.DecodeString("IjpO_JgaP1JM9A6nY7yB6qFUhMviXa-HuFAzEPEu7-w")
	if err != nil {
		t.Fatal(err)
	}
	var priv ed25519.PrivateKey
	if !pinned {
		pub, priv, err = ed25519.GenerateKey(nil)
		if err != nil {
			t.Fatal(err)
		}
	}
	const analysisID = "ext-org-analysis"
	analysisFrames := make(map[string][]byte)
	publishRelease := func(id, projection, base, v string) {
		t.Helper()
		read := func(name string) []byte {
			b, e := os.ReadFile(filepath.Join(base, v, "dist", name))
			if e != nil {
				t.Fatal(e)
			}
			return b
		}
		raw, artifact := read("manifest.json"), read("artifact.bin")
		var signature []byte
		if pinned {
			signature = read("manifest.sig")
		} else {
			signature = ed25519.Sign(priv, raw)
		}
		m, e := pluginmanifest.Parse(raw)
		if e != nil {
			t.Fatal(e)
		}
		pin := pluginmanifest.Pin{ID: id, Source: m.Source, KeyID: m.KeyID, PublicKey: pub}
		if e := s.LoadExternal(ctx, pin, v, raw, signature, artifact); e != pluginmanifest.ErrSource {
			t.Fatalf("unapproved projection: %v", e)
		}
		pin.Projection = projection
		if e := s.LoadExternal(ctx, pin, v, raw, make([]byte, ed25519.SignatureSize), artifact); e == nil {
			t.Fatal("invalid signature accepted")
		}
		started := time.Now()
		if e := s.LoadExternal(ctx, pin, v, raw, signature, artifact); e != nil {
			t.Fatalf("register version=%s elapsed=%s: %v", v, time.Since(started), e)
		}
		if id == analysisID {
			files, err := pluginbundle.Inspect(m, artifact)
			if err != nil || len(files["frame.html"]) == 0 {
				t.Fatalf("missing or invalid packaged frame for %s: %v", v, err)
			}
			analysisFrames[v] = files["frame.html"]
		}
		t.Logf("registered %s %x", v, sha256.Sum256(artifact))
	}
	publish := func(v string) { publishRelease(couplingID, pluginmanifest.CouplingRead, root, v) }
	const impact = "/api/packages/ext-org-analysis/read?zone=secure&kind=impact"
	const analysisRead = "/api/packages/ext-org-analysis/read"
	analysisRoot := filepath.Join(root, "analysis")
	var checkImpact func(string)
	var openFrame func(string) func(int)
	analysis := func(action string) { manage(analysisID, "one", action) }
	const diagnose = "/api/packages/ext-org-analysis/read?zone=secure&kind=diagnosis"
	const read = "/api/packages/ext-org-coupling/read"
	call("one", read, "", 403)
	call("one", diagnose, "", 403)
	call("one", impact, "", 403)
	// Run the same core assertions against the same binary and persistent store.
	core := func(state string) {
		t.Helper()
		assertOrgRoutesAbsent(t, s, state, "one", "two")
		started := time.Now()
		for _, ws := range []string{"one", "two"} {
			var cases struct {
				Zone  string
				Cases []json.RawMessage
			}
			if err := json.Unmarshal(call(ws, "/api/cases", "", 200).Body.Bytes(), &cases); err != nil ||
				cases.Zone != "secure" || (len(cases.Cases) == 0) != (state == "absent" || state == "coupling_only") {
				t.Fatalf("%s %s cases=%d zone=%q err=%v", state, ws, len(cases.Cases), cases.Zone, err)
			}
			var proposals struct {
				Workspace string `json:"workspace_id"`
				Proposals json.RawMessage
			}
			if err := json.Unmarshal(call(ws, "/api/org-optimization/proposals", "", 200).Body.Bytes(), &proposals); err != nil ||
				proposals.Workspace != ws || len(proposals.Proposals) == 0 {
				t.Fatalf("%s %s proposal scope=%q err=%v", state, ws, proposals.Workspace, err)
			}
		}
		for _, ws := range []string{"one", "two"} {
			for _, path := range []string{"/api/seats", "/api/telemetry/usage"} {
				if !json.Valid(call(ws, path, "", 200).Body.Bytes()) {
					t.Fatalf("invalid %s %s %s", state, ws, path)
				}
			}
		}
		t.Logf("core elapsed=%s", time.Since(started))
		t.Logf("PASS core state=%s checks=8", state)
	}
	core("absent")
	publish("1.0.0")
	act("", "allow")
	act("one", "install")
	call("one", read, "", 403)
	act("one", "enable")
	call("two", read, "", 403)
	call("one", read+"?zone=secure&kind=diagnosis", "", 403)
	if !strings.Contains(call("one", read, "", 200).Body.String(), `"coupling_pairs":[]`) {
		t.Fatal("empty dataset")
	}
	call("one", diagnose, "", 403)
	if !pinned {
		core("coupling_only")

		publishRelease(analysisID, pluginmanifest.AnalysisRead, analysisRoot, "1.0.0")
		manage(analysisID, "", "allow")
		analysis("install")
		call("one", impact, "", 403)
		analysis("enable")
		call("two", impact, "", 403)
		call("two", analysisRead, "", 403)
		if b := call("one", analysisRead, "", 200).Body.String(); !strings.Contains(b, `"kind":"diagnosis"`) {
			t.Fatal("missing joint default", b)
		}
	}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	seat, _ := json.Marshal(archetype.Seat{SeatID: "dev", ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure, RepoID: "repo", EndpointProfile: "local", Delegate: "codex"})
	if _, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.SeatProvisioned, Zone: zone.Secure, TS: base, Data: seat}); err != nil {
		t.Fatal(err)
	}
	for i, item := range []struct{ id, ws, sha string }{{"CASE-A", "one", "both"}, {"CASE-B", "one", "only"}, {"CASE-C", "two", "other"}, {"CASE-D", "one", "only"}, {"CASE-E", "one", "only"}, {"CASE-F", "one", "only"}} {
		owner := ""
		if item.ws == "one" {
			owner = "dev"
		}
		opened, _ := json.Marshal(map[string]any{"assigned_seat": owner, "case_id": item.id, "workspace_id": item.ws, "goal": "hidden title", "zone": "secure", "max_minutes": 30, "max_cost_usd": 5.0})
		closed, _ := json.Marshal(map[string]any{"to": "verified", "merge_commits_by_repo": map[string]string{"repo": item.sha}})
		for n, event := range []ledger.Event{{Type: ledger.CaseOpened, Data: opened}, {Type: ledger.HillMoved, Data: closed}} {
			event.CaseID = item.id
			event.Zone = zone.Secure
			event.TS = base.Add(time.Duration(2*i+n) * time.Minute)
			if _, e := st.AppendCase(ctx, item.id, event); e != nil {
				t.Fatal(e)
			}
		}
	}
	for i, status := range []string{"failed", "completed"} {
		data, _ := json.Marshal(map[string]any{"seat_id": "dev", "run_id": status, "task_id": "work", "status": status})
		if _, e := st.AppendCase(ctx, "CASE-A", ledger.Event{Type: ledger.CellCompleted, Zone: zone.Secure, CaseID: "CASE-A", TS: base.Add(time.Duration(i+1) * time.Second), Data: data}); e != nil {
			t.Fatal(e)
		}
	}
	// Captured from the 8d02a764 local implementation with the same fixed ledger.
	var reference struct {
		Pairs        []app.OrgCouplingPair
		Snapshot     string
		Action       string
		Alternatives []app.OrgAlternative
		Factors      []app.OrgDecisionFactor
	}
	if err := json.Unmarshal([]byte(legacyDiagnosis), &reference); err != nil {
		t.Fatal(err)
	}
	check := func(version string) {
		t.Helper()
		_, entries, err := s.readPolicy(ctx)
		if err != nil || entries[couplingID].Versions["one"] != version {
			t.Fatal("version", version, err)
		}
		var snap app.OrgCouplingSnapshot
		if err := inspectSnapshot(t, s, &snap); err != nil || !reflect.DeepEqual(snap.CouplingPairs, reference.Pairs) || snap.SnapshotID != reference.Snapshot || snap.ModelCalls != 0 || snap.AggregationVersion != "org_coupling_v1" {
			t.Fatalf("snapshot %v %+v", err, snap)
		}
		pair := snap.CouplingPairs[0]
		if snap.ConfirmedCaseSamples != 5 || pair.CoChangeCount != 1 || pair.FromToRatio == nil || pair.ToFromRatio == nil || *pair.FromToRatio != 0.2 || *pair.ToFromRatio != 1 {
			t.Fatalf("unexpected coupling: %+v", snap)
		}
		t.Logf("version %s directional ratios %g / %g", version, *pair.FromToRatio, *pair.ToFromRatio)
		if !pinned {
			if b := call("one", diagnose, "", 200).Body.String(); !strings.Contains(b, `"kind":"diagnosis"`) || !strings.Contains(b, reference.Action) || strings.Contains(b, "CASE-") {
				t.Fatal("unsafe or missing diagnosis", b)
			}
			var got app.OrgDiagnosisResult
			if err := inspectDiagnosis(t, s, &got); err != nil || got.SnapshotID != reference.Snapshot || got.RecommendedAction != reference.Action || !reflect.DeepEqual(got.DecisionFactors, reference.Factors) || !reflect.DeepEqual(got.Alternatives, reference.Alternatives) {
				t.Fatalf("diagnosis %v %+v expected %+v", err, got, reference)
			}
		} else {
			call("one", diagnose, "", 403)
		}
		frame := call("one", read, "", 200).Body.String()
		if strings.Contains(frame, "private") || strings.Contains(frame, "CASE-") || !strings.Contains(frame, "repo:app") {
			t.Fatal(frame)
		}
		t.Logf("version %s samples %d pairs %d", version, snap.ConfirmedCaseSamples, len(snap.CouplingPairs))
	}
	check("1.0.0")
	if !pinned {
		applied := time.Now().UTC().Add(-48 * time.Hour)
		data, _ := json.Marshal(map[string]any{"provision_id": "orgprov_http_1", "proposal_id": "prop_1", "seat_id": "dev", "workspace_ids": []string{"one"}, "repo_id": "repo", "applied_at": applied})
		if _, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.Type("org.provision.completed"), Zone: zone.Secure, TS: applied, Actor: ledger.Actor{Kind: "manager", ID: "admin"}, Data: data}); err != nil {
			t.Fatal(err)
		}
		checkImpact = func(v string) {
			_, entries, err := s.readPolicy(ctx)
			if err != nil || entries[analysisID].Versions["one"] != v {
				t.Fatal("analysis version", v, err)
			}
			var report app.OrgImpactReport
			if err := inspectImpact(t, s, "orgprov_http_1", &report); err != nil || report.LLMCalls != 0 || report.WindowDays != 14 || report.TargetProvision == nil || report.TargetProvision.ProvisionID != "orgprov_http_1" || report.Before == nil || report.After == nil || report.Verdict != "inconclusive" {
				t.Fatal(err, report)
			}
		}
		// Exercise the iframe's cookie-only GET and retain its exact revision
		// for the next transition. Never log the cookie or the frame contents.
		openFrame = func(version string) func(int) {
			t.Helper()
			var catalog CapabilityCatalog
			if err := json.Unmarshal(call("one", capabilitiesPath, "", 200).Body.Bytes(), &catalog); err != nil || catalog.Revision == "" {
				t.Fatal("missing catalog revision", err)
			}
			const prefix = "/api/packages/ext-org-analysis/"
			query := "?zone=secure&v=" + catalog.Revision
			session := prefix + "module-session" + query
			call("two", session, "", 403)
			cookies := call("one", session, "", 200).Result().Cookies()
			if len(cookies) != 1 || cookies[0].Name != moduleCookie {
				t.Fatal("missing frame cookie")
			}
			want, ok := analysisFrames[version]
			if !ok {
				t.Fatalf("unregistered frame version %s", version)
			}
			fetch := func(status int) {
				t.Helper()
				r := httptest.NewRequest("GET", "https://localhost"+prefix+"frame.html"+query+"&workspace_id=one", nil)
				r.Header.Set("Sec-Fetch-Dest", "iframe")
				r.AddCookie(cookies[0])
				w := httptest.NewRecorder()
				s.ServeHTTP(w, r)
				if w.Code != status {
					t.Fatalf("frame %s got %d want %d", version, w.Code, status)
				}
				if status == 200 {
					if !bytes.Equal(w.Body.Bytes(), want) || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Referrer-Policy") != "no-referrer" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox allow-scripts; default-src 'none'") {
						t.Fatal("unexpected frame or isolation headers")
					}
					return
				}
				if strings.Contains(w.Body.String(), "nerv:init") || call("one", session, "", status).Header().Get("Set-Cookie") != "" {
					t.Fatal("stale frame or session issued")
				}
				call("one", analysisRead+query, "", status)
			}
			fetch(200)
			return fetch
		}
		checkImpact("1.0.0")
		core("active")
		publishRelease(analysisID, pluginmanifest.AnalysisRead, analysisRoot, "1.1.0")
		previous := openFrame("1.0.0")
		analysis("update")
		previous(403)
		call("one", impact, "", 403)
		analysis("enable")
		previous(409)
		checkImpact("1.1.0")
		check("1.0.0")
		core("updated")
		previous = openFrame("1.1.0")
		analysis("rollback")
		previous(403)
		call("one", analysisRead, "", 403)
		analysis("enable")
		previous(409)
		openFrame("1.0.0")
		checkImpact("1.0.0")
		check("1.0.0")
		core("rollback")
		broken := s.packages[analysisID].releases["1.0.0"].external
		saved := broken.wasm
		broken.wasm = nil
		call("one", impact, "", 503)
		broken.wasm = saved
		call("one", analysisRead, "", 403)
		call("one", read, "", 200)
		core("failure")
		analysis("enable")
	} else {
		core("active")
	}
	act("two", "install")
	act("two", "enable")
	other := call("two", read, "", 200).Body.String()
	if !strings.Contains(other, "private") || strings.Contains(other, "repo:app") {
		t.Fatal(other)
	}
	publish("1.1.0")
	act("one", "update")
	call("one", read, "", 403)
	act("one", "enable")
	check("1.1.0")
	if pinned {
		core("updated")
	}
	act("one", "rollback")
	call("one", read, "", 403)
	act("one", "enable")
	check("1.0.0")
	if pinned {
		core("rollback")
	}
	// A worker failure must stop diagnosis, revoke this grant and leave other workspaces intact.
	e := s.packages[couplingID].releases["1.0.0"].external
	wasm := e.wasm
	e.wasm = nil
	if pinned {
		call("one", read, "", 503)
	} else {
		call("one", diagnose, "", 503)
	}
	e.wasm = wasm
	call("one", read, "", 403)
	call("two", read, "", 200)
	if pinned {
		core("failure")
	}
	act("one", "enable")
	if !pinned {
		// Hold the repository projection before WASI starts. Revoking either
		// provider must interrupt the composite request, without touching two.
		for _, action := range []string{"disable", "deny", "remove"} {
			assertCancelRead(t, s, diagnose, func() {
				switch action {
				case "disable":
					act("one", "disable")
				case "deny":
					manage(analysisID, "", "deny")
				case "remove":
					analysis("remove")
				}
			})
			call("one", diagnose, "", 403)
			call("two", read, "", 200)
			call("two", diagnose, "", 403)
			switch action {
			case "disable":
				act("one", "enable")
			case "deny":
				manage(analysisID, "", "allow")
				call("one", diagnose, "", 403)
				analysis("enable")
			case "remove":
				analysis("install")
				call("one", diagnose, "", 403)
				analysis("enable")
			}
			t.Log("cancelled diagnosis", action)
		}
	}
	act("one", "disable")
	call("one", read, "", 403)
	call("one", diagnose, "", 403)
	if pinned {
		core("disabled")
	}
	act("one", "remove")
	call("one", read, "", 403)
	call("two", read, "", 200)
	call("one", "/api/cases", "", 200)
	act("two", "disable")
	act("two", "remove")
	// Reinstall after removal selects the newest available release.
	if !pinned {
		checkImpact("1.1.0")
		call("one", diagnose, "", 403)
		core("analysis_only")
		previous := openFrame("1.1.0")
		analysis("disable")
		previous(403)
		call("one", impact, "", 403)
		core("disabled")
		analysis("remove")
		previous(403)
		s.UnloadExternal(analysisID, "1.1.0")
		s.UnloadExternal(analysisID, "1.0.0")
		if _, ok := s.packages[analysisID]; ok {
			t.Fatal("analysis still registered")
		}
		call("one", analysisRead, "", 403)
	}
	s.UnloadExternal(couplingID, "1.1.0")
	s.UnloadExternal(couplingID, "1.0.0")
	if _, ok := s.packages[couplingID]; ok {
		t.Fatal("provider still registered")
	}
	call("two", read, "", 403)
	call("one", diagnose, "", 403)
	call("one", "/api/cases", "", 200)
	call("two", "/api/org-optimization/proposals", "", 200)
	core("removed")
	s.Close()
	s = nil
	s, _ = start()
	call("one", impact, "", 403)
	if _, ok := s.packages[couplingID]; ok {
		t.Fatal("provider restored after removal")
	}
	call("one", read, "", 403)
	call("two", read, "", 403)
	call("one", diagnose, "", 403)
	core("restarted")
}

const legacyDiagnosis = `{
  "action": "provision_seat",
  "alternatives": [
    {
      "option": "keep_current",
      "summary": "Keep current seat topology without adding coordination overhead.",
      "expected_benefit": "Zero new resident resource or handoff overhead; preserves shared context.",
      "expected_cost": "Continued queue wait and longer context on overloaded seats.",
      "limitations": "Does not isolate recurring sub-domain expertise."
    },
    {
      "option": "multi_session",
      "summary": "Use multiple parallel sessions on the existing seat for bursty/coupled work.",
      "expected_benefit": "Immediate parallelism while preserving shared domain context and permissions.",
      "expected_cost": "Extra prefill tokens and manual synthesis across sessions.",
      "limitations": "Shares permissions/environment; no persistent specialized role boundary."
    },
    {
      "option": "provision_seat",
      "summary": "Provision a dedicated seat for a low-coupling, recurring domain boundary.",
      "expected_benefit": "Independent domain specialization, isolated start_dir, and reduced queue contention.",
      "expected_cost": "Initial discovery cost, resident slot overhead, and cross-seat handoffs.",
      "limitations": "Requires node-admin approval and ongoing R\u0026R boundary maintenance.",
      "recommended": true
    }
  ],
  "factors": [
    {
      "domain_id": "repo:app",
      "seat_id": "dev",
      "metric": "domain_isolation",
      "observed": "5 cases, 20% external co-change",
      "favors": "provision_seat",
      "impact": 3,
      "summary": "Domain repo:app has 5 confirmed cases with 20% external co-change."
    },
    {
      "domain_id": "repo:app",
      "seat_id": "dev",
      "metric": "owner_contention",
      "observed": "wait=1000ms, retry=1, rework=0, seat_cases=5",
      "favors": "provision_seat",
      "impact": 0.5,
      "summary": "Contention gate=true (wait\u003e=5000ms:false, retry/rework/compaction:true, multi-domain:false)."
    },
    {
      "domain_id": "repo:app",
      "seat_id": "dev",
      "metric": "resident_overhead",
      "observed": "overhead=1.5, coupling_coord=1.00",
      "favors": "multi_session",
      "impact": -2.5,
      "summary": "Ongoing resident seat slot and cross-seat handoff coordination cost."
    }
  ],
  "pairs": [
    {
      "from_domain": "repo:app",
      "to_domain": "repo:lib",
      "from_count": 5,
      "to_count": 1,
      "co_change_count": 1,
      "from_to_ratio": 0.2,
      "to_from_ratio": 1,
      "case_refs": [
        "CASE-A"
      ]
    }
  ],
  "snapshot": "snap_1546bc565b130f8d"
}`

// Inspect the full evidence only inside the test host. The HTTP frame gets
// the reduced view and must never receive the ledger snapshot or draft.
func orgTestScope(s *Server) (*http.Request, port.FeatureScope) {
	r := httptest.NewRequest("GET", "https://localhost/api/packages/ext-org-analysis/read?zone=secure&workspace_id=one", nil)
	r.Header.Set("X-Nerv-Token", "mgr")
	r.Header.Set("X-Nerv-Workspace", "one")
	return r, port.FeatureScope{Node: s.settingsNode(), Zone: zone.Secure, Workspace: "one"}
}
func testAnalysis(t *testing.T, s *Server, r *http.Request, scope port.FeatureScope) app.OrgAnalyzer {
	t.Helper()
	p, rev := s.packageAccess(r, scope, "ext-org-analysis")
	if rev == "" {
		t.Fatal("missing analysis grant")
	}
	fn, valid := s.analysisForRequest(httptest.NewRecorder(), r, scope, p, rev)
	if !valid() {
		t.Fatal("invalid analysis grant")
	}
	return fn
}
func inspectImpact(t *testing.T, s *Server, id string, out *app.OrgImpactReport) error {
	t.Helper()
	call, _ := pluginTestClient(t, &s)
	if b := call("one", "/api/packages/ext-org-analysis/read?zone=secure&kind=impact", "", 200).Body.String(); !strings.Contains(b, `"kind":"impact"`) || strings.Contains(b, id) {
		t.Fatal("unsafe or missing impact", b)
	}
	r, scope := orgTestScope(s)
	var err error
	*out, err = s.svc.EvaluateOrgImpact(r.Context(), app.OrgImpactRequest{Analysis: testAnalysis(t, s, r, scope), Zone: scope.Zone, WorkspaceID: scope.Workspace, WindowDays: 14, ProvisionID: id})
	return err
}
func inspectSnapshot(t *testing.T, s *Server, out *app.OrgCouplingSnapshot) error {
	t.Helper()
	r, scope := orgTestScope(s)
	p, rev := s.couplingProvider(r, scope)
	if rev == "" {
		t.Fatal("missing coupling grant")
	}
	var err error
	*out, err = s.svc.ComputeOrgCoupling(r.Context(), app.OrgCouplingQuery{Analyze: s.couplingAnalyzer(r, scope, p, rev), Zone: scope.Zone, WorkspaceID: scope.Workspace})
	return err
}
func inspectDiagnosis(t *testing.T, s *Server, out *app.OrgDiagnosisResult) error {
	t.Helper()
	r, scope := orgTestScope(s)
	p, rev := s.couplingProvider(r, scope)
	if rev == "" {
		t.Fatal("missing coupling grant")
	}
	var err error
	*out, err = s.svc.DiagnoseOrgOptimization(r.Context(), app.OrgDiagnosisRequest{Analyze: s.couplingAnalyzer(r, scope, p, rev), Analysis: testAnalysis(t, s, r, scope), Zone: scope.Zone, WorkspaceID: scope.Workspace})
	return err
}

func fixtureHistory() couplingHistory {
	return couplingHistory{"both": "app/a.go\nlib/b.go", "only": "app/c.go", "other": "private/hidden.go"}
}

type delayedOrgHistory struct {
	couplingHistory
	entered chan struct{}
}

func (h delayedOrgHistory) CommitPaths(ctx context.Context, repo, sha string) ([]byte, error) {
	select {
	case h.entered <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

func assertCancelRead(t *testing.T, s *Server, path string, revoke func()) {
	t.Helper()
	history := fixtureHistory()
	defer s.svc.WithRepositoryPorts(port.RepositoryPorts{History: history})
	h := delayedOrgHistory{couplingHistory: history, entered: make(chan struct{}, 1)}
	s.svc.WithRepositoryPorts(port.RepositoryPorts{History: h})
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	r := httptest.NewRequestWithContext(ctx, "GET", "https://localhost"+path+"&workspace_id=one", nil)
	r.Header.Set("X-Nerv-Token", "mgr")
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { defer close(done); s.ServeHTTP(w, r) }()
	defer func() { cancel(); <-done }()
	select {
	case <-h.entered:
	case <-done:
		t.Fatalf("early result %d", w.Code)
	case <-ctx.Done():
		t.Fatal("projection not started")
	}
	revoke()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("revocation left a live projection")
	}
	if ctx.Err() != nil || w.Code != 403 || strings.Contains(w.Body.String(), "recommended_action") {
		t.Fatalf("late diagnosis status=%d", w.Code)
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	for id, p := range s.packages {
		if p.external != nil && (len(p.external.reads["one"]) != 0 || len(p.external.calls["one"]) != 0) {
			t.Fatalf("unfinished %s", id)
		}
	}
}
