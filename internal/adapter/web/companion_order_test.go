package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func orderRequest(s *Server, token, query, body, header string) *httptest.ResponseRecorder {
	method := "GET"
	if body != "" {
		method = "PUT"
	}
	r := httptest.NewRequest(method, "https://localhost"+companionOrderPath+"?"+query, strings.NewReader(body))
	r.Header.Set("Origin", "https://localhost")
	r.Header.Set("X-Nerv-Workspace", header)
	if token == "shared" {
		r.Header.Set("X-Nerv-Token", token)
	} else if token != "" {
		r.AddCookie(&http.Cookie{Name: "nerv_sso", Value: token})
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func TestCompanionOrder(t *testing.T) {
	ctx := t.Context()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	seat := func(kind ledger.Type, id, name string) {
		t.Helper()
		data, _ := json.Marshal(map[string]string{"seat_id": id, "display_name": name, "archetype_id": "code-readwrite", "zone": "secure", "delegate": "codex"})
		if _, err := store.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: kind, Zone: zone.Secure, Actor: ledger.Actor{Kind: "manager", ID: "test"}, Data: data}); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"qa", "dev", "ops", "private"} {
		seat(ledger.SeatProvisioned, id, id)
	}
	cfg := Config{UserFile: filepath.Join(t.TempDir(), "users.json"), SessionToken: "shared"}
	workspaces := map[string]workspace.Workspace{
		"team":   {ID: "team", Name: "Team", Seats: []string{"dev", "qa", "ops"}},
		"other":  {ID: "other", Name: "Other", Seats: []string{"dev", "qa"}},
		"hidden": {ID: "hidden", Name: "Hidden", Seats: []string{"private"}},
	}
	start := func() *Server {
		svc := app.NewService(store, nil)
		svc.WithWorkspaces(workspaces)
		s, err := NewServer(svc, store, cfg)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := start()
	defer func() { s.Close() }()
	member := userGrant{Issuer: localIssuer, Subject: "alice", Role: "member", Scope: zone.Secure, WorkspaceRoles: map[string]string{"team": "viewer", "other": "viewer"}}
	bob := member
	bob.Subject = "bob"
	admin := userGrant{Issuer: localIssuer, Subject: "admin", Role: "admin", Scope: zone.Secure}
	openMember := member
	openMember.Subject = "open-only"
	openMember.Scope = zone.Open
	for _, g := range []userGrant{member, bob, admin, openMember} {
		if err := s.users.update(g, false); err != nil {
			t.Fatal(err)
		}
	}
	login := func(g userGrant) string {
		s.users.mu.Lock()
		defer s.users.mu.Unlock()
		token, err := s.users.sessionLocked(ctx, g, time.Now().Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	a, b, root := login(member), login(member), login(admin)
	const team = "zone=secure&workspace_id=team"
	const node = "zone=secure"
	call := func(token, q, body string, status int) companionOrder {
		t.Helper()
		w := orderRequest(s, token, q, body, "")
		if w.Code != status {
			t.Fatalf("want %d, got %d %s", status, w.Code, w.Body.String())
		}
		if status != 200 {
			var msg struct{ Error, Code string }
			if json.Unmarshal(w.Body.Bytes(), &msg) != nil || msg.Error == "" || (token == "shared") != (msg.Code == "personal_scope_unavailable") {
				t.Fatal(w.Body.String())
			}
			return companionOrder{}
		}
		var got companionOrder
		if json.Unmarshal(w.Body.Bytes(), &got) != nil || got.SeatIDs == nil || got.Revision == "" || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(w.Body.String())
		}
		return got
	}
	put := func(rev, ids string) string { return fmt.Sprintf(`{"revision":%q,"seat_ids":%s}`, rev, ids) }
	initial := call(a, team, "", 200)
	if initial.Initialized || len(initial.SeatIDs) != 0 {
		t.Fatal(initial)
	}
	body := put(initial.Revision, `["qa","dev"]`)
	crossOrigin := httptest.NewRequest("PUT", "https://localhost"+companionOrderPath+"?"+team, strings.NewReader(body))
	crossOrigin.AddCookie(&http.Cookie{Name: "nerv_sso", Value: a})
	crossOrigin.Header.Set("Origin", "https://other.invalid")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, crossOrigin)
	if w.Code != 403 {
		t.Fatalf("cross-origin PUT: %d", w.Code)
	}
	openToken := login(openMember)
	for _, payload := range []string{"", body} {
		call(openToken, team, payload, 403)
		call("", team, payload, 401)
		call("shared", team, payload, 403)
		for _, q := range []string{node, team + "&workspace_id=other", "workspace_id=hidden", "workspace_id="} {
			call(a, q, payload, 403)
		}
		if orderRequest(s, a, team, payload, "other").Code != 403 {
			t.Fatal("conflicting workspace")
		}
	}
	for _, ids := range []string{`null`, `{}`, `[""]`, `["qa","qa"]`, `[5]`} {
		call(a, team, put(initial.Revision, ids), 400)
	}
	call(a, team, `{"user_id":"bob","seat_ids":[],"revision":"x"}`, 400)
	call(a, team, body+`{}`, 400)
	call(a, team, put(initial.Revision, `["private"]`), 403)
	if orderRequest(s, a, team, put(initial.Revision, `["private"]`), "").Body.String() != orderRequest(s, a, team, put(initial.Revision, `["absent"]`), "").Body.String() {
		t.Fatal("existence leak")
	}
	if _, err := s.svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{ID: "CASE-ORDER", Goal: "백엔드 API 버그 수정 및 테스트 구현", Zone: zone.Secure, WorkspaceID: "team", AssignedSeat: "dev", MaxMinutes: 30, MaxCostUSD: 2}); err != nil {
		t.Fatal(err)
	}
	snapshot := func() string {
		c, err := s.svc.LoadCase(ctx, "CASE-ORDER")
		if err != nil {
			t.Fatal(err)
		}
		rec, _, err := s.svc.RecommendSeatForCase(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		schedule := s.svc.SchedulerStatus(zone.Secure)
		schedule.UpdatedAt = ""
		data, err := json.Marshal([]any{rec, c.AssignedSeat, schedule, s.svc.Workspaces()})
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	before := snapshot()
	saved := call(a, team+"&user_id=bob", body, 200)
	if !saved.Initialized || saved.Revision == initial.Revision || !slices.Equal(saved.SeatIDs, []string{"qa", "dev", "ops"}) {
		t.Fatal(saved)
	}
	if after := snapshot(); before != after {
		t.Fatal("routing changed", before, after)
	}
	if !reflect.DeepEqual(call(b, team, "", 200), saved) {
		t.Fatal("device mismatch")
	}
	call(a, team, body, 409)
	for _, p := range [][2]string{{login(bob), team}, {a, "workspace_id=other"}, {a, "zone=open&workspace_id=team"}, {root, node}} {
		if call(p[0], p[1], "", 200).Initialized {
			t.Fatal("scope leak")
		}
	}
	call(a, "zone=open&workspace_id=team", body, 403)
	call(root, node, body, 200)
	if call(root, team, "", 200).Initialized {
		t.Fatal("node order leaked")
	}
	s.Close()
	s = start()
	a, b = login(member), login(member)
	if !reflect.DeepEqual(call(a, team, "", 200), saved) {
		t.Fatal("restart lost order")
	}
	seat(ledger.SeatProvisioned, "qa", "renamed")
	seat(ledger.SeatRetired, "dev", "dev")
	seat(ledger.SeatProvisioned, "aaa", "new")
	workspaces["team"] = workspace.Workspace{ID: "team", Seats: []string{"qa", "ops", "dev", "aaa"}}
	s.svc.WithWorkspaces(workspaces)
	if got := call(b, team, "", 200); !slices.Equal(got.SeatIDs, []string{"qa", "aaa", "ops"}) {
		t.Fatal(got)
	}
	workspaces["team"] = workspace.Workspace{ID: "team", Seats: []string{"ops", "aaa"}}
	s.svc.WithWorkspaces(workspaces)
	if got := call(b, team, "", 200); !slices.Equal(got.SeatIDs, []string{"aaa", "ops"}) {
		t.Fatal(got)
	}
	call(b, team, put(saved.Revision, `["qa"]`), 403)
	results := make(chan int, 2)
	for token, ids := range map[string]string{a: `["ops"]`, b: `["aaa"]`} {
		go func() { results <- orderRequest(s, token, team, put(saved.Revision, ids), "").Code }()
	}
	statuses := []int{<-results, <-results}
	slices.Sort(statuses)
	if !slices.Equal(statuses, []int{200, 409}) {
		t.Fatal(statuses)
	}
	latest := call(a, team, "", 200)
	reset := call(b, team, put(latest.Revision, "[]"), 200)
	if !reset.Initialized || len(reset.SeatIDs) != 0 || reset.Revision == latest.Revision || !reflect.DeepEqual(call(a, team, "", 200), reset) {
		t.Fatal(reset)
	}
	member.WorkspaceRoles = map[string]string{"other": "viewer"}
	if err := s.users.update(member, false); err != nil {
		t.Fatal(err)
	}
	call(a, team, "", 401)
	call(login(member), team, "", 403)
}

func TestCompanionOrderStorageScope(t *testing.T) {
	u := nodeUsers{path: filepath.Join(t.TempDir(), "users.json")}
	g := userGrant{Issuer: localIssuer, Subject: "alice"}
	other := g
	other.Issuer = "another"
	paths := []string{
		u.orderPath("A", g, zone.Secure, "team"),
		u.orderPath("B", g, zone.Secure, "team"),
		u.orderPath("A", other, zone.Secure, "team"),
	}
	session := &loginSession{life: t.Context()}
	initial, status := u.compareOrder(session, paths[0], orderUpdate{})
	if status != 200 {
		t.Fatal(status)
	}
	if _, status = u.compareOrder(session, paths[0], orderUpdate{SeatIDs: []string{"private"}, Revision: initial.Revision}); status != 200 {
		t.Fatal(status)
	}
	for _, path := range paths[1:] {
		if got, status := u.compareOrder(session, path, orderUpdate{}); status != 200 || got.Initialized || len(got.SeatIDs) != 0 {
			t.Fatal(status, got)
		}
	}
}
