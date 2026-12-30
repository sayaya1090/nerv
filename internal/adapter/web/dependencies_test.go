package web_test

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestDependencyAPI(t *testing.T) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	del := newGatedQueueDelegate("codex")
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true, Harnesses: []string{"codex"}, BaseURL: "https://gw.local/v1", FallbackModel: "m1"}
	svc := app.NewService(st, declass.New()).WithExecutionEngine(noopCellProvider{root: t.TempDir()}, nil, map[string]port.DelegateAdapter{"codex": del}).WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })
	svc.WithEndpoints([]zone.EndpointProfile{ep})
	if err := svc.ProvisionSeat(ctx, archetype.Seat{SeatID: "qa", ArchetypeID: archetype.CodeReadOnly, Zone: zone.Secure, EndpointProfile: "local", Delegate: "codex", Model: "m1", AllowedNamespaces: []string{"services/**"}}, ep); err != nil {
		t.Fatal(err)
	}
	srv, err := web.NewServer(svc, st, web.Config{SessionToken: "mgr-tok", OpenToken: "open-tok"})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	call := func(path, body, token string, status int) string {
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, "http://127.0.0.1:8570/api/cases"+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	const tok = "mgr-tok"
	for _, id := range []string{"CASE-A", "CASE-B"} {
		call("", `{"case_id":"`+id+`","goal":"review","zone":"secure","assigned_seat":"qa","auto_investigate":false}`, tok, 201)
	}
	const path = "/CASE-B/dependencies"
	get := func() app.DependencyGraph {
		var g app.DependencyGraph
		if err := json.Unmarshal([]byte(call(path, "", tok, 200)), &g); err != nil {
			t.Fatal(err)
		}
		return g
	}
	call(path+"?zone=open", "", "open-tok", 404)
	call(path+"?workspace_id=other", "", tok, 404)
	rev := get().Revision
	body := `{"expected_revision":"` + rev + `","prerequisite_cases":["CASE-A"]`
	call(path, body+`,"preview":true}`, tok, 200)
	if get().Waiting {
		t.Fatal("preview persisted")
	}
	call(path, body+"}", tok, 200)
	call(path, body+"}", tok, 409)
	cycle := call("/CASE-A/dependencies", `{"expected_revision":"`+get().Revision+`","prerequisite_cases":["CASE-B"],"preview":true}`, tok, 400)
	if !strings.Contains(cycle, `"cycle":["CASE-A","CASE-B","CASE-A"]`) {
		t.Fatal(cycle)
	}
	if !strings.Contains(call("", "", tok, 200), `"dependency_remaining":1`) {
		t.Fatal("list")
	}
	if !strings.Contains(call("/CASE-B/solve", `{"seat_id":"qa"}`, tok, 202), "dependency_wait") {
		t.Fatal("slot claimed")
	}
	if g := get(); !g.AutoResume || !g.Waiting || len(g.Edges) != 1 {
		t.Fatal(g)
	}
	select {
	case <-del.started:
		t.Fatal("early execution")
	default:
	}
	if _, err := st.AppendCase(ctx, "CASE-A", ledger.Event{Type: ledger.HillMoved, CaseID: "CASE-A", Zone: zone.Secure, Data: json.RawMessage(`{"from":"investigating","to":"verified","assigned_seat":"qa"}`)}); err != nil {
		t.Fatal(err)
	}
	if g := get(); g.Waiting || !g.AutoResume {
		t.Fatal(g)
	}
	srv.ResumeConsultations(ctx)
	srv.ResumeConsultations(ctx)
	select {
	case id := <-del.started:
		if !strings.HasPrefix(id, "CASE-B-uphill-") && id != "CASE-B" {
			t.Fatal(id)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("no resume")
	}
}
