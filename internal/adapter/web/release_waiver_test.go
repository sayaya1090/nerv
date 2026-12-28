package web_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestAgentWaiverHTTP(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	st, err := jsonl.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)
	const id, ms, dec = "REL-WAIVER", "out-of-band-deploy", "dec_waiver"
	rel := delivery.Release{ReleaseID: id, Version: "v1.0.0", Title: "Waiver test", Zone: zone.Secure, State: delivery.ReleaseTesting,
		Deployment:   delivery.DeploymentPlan{Environment: delivery.EnvProduction, CandidateSHA: strings.Repeat("b", 40)},
		TestSchedule: []delivery.TestMilestone{{MilestoneID: ms, Title: "Independent deployment", Mode: delivery.MilestoneModeAgentAuto, Status: delivery.MilestoneFailed}}}
	rel.TestSchedule = append(rel.TestSchedule, delivery.TestMilestone{MilestoneID: "other", Title: "Other", Status: delivery.MilestoneFailed})
	raw, err := json.Marshal(rel)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.ReleasePlanned, Zone: zone.Secure, Data: raw}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RequestMilestoneWaive(ctx, "", dec, id, ms, "reviewed"); err != nil {
		t.Fatal(err)
	}

	srv, err := web.NewServer(svc, st, web.Config{SessionToken: "test-manager"})
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, body string, want int) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1"+path, strings.NewReader(body))
		req.Header.Set("X-Nerv-Token", "test-manager")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: %d want %d: %.200s", method, path, w.Code, want, w.Body.String())
		}
		if want == 403 && !strings.Contains(w.Body.String(), "approve_waive") {
			t.Fatalf("wrong rejection: %s", w.Body.String())
		}
		return w
	}
	read := func() delivery.TestMilestone {
		w := call("GET", "/api/releases?zone=secure&async=1", "", 200)
		var data struct {
			Releases []struct {
				Release delivery.Release `json:"release"`
			} `json:"releases"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil || len(data.Releases) != 1 {
			t.Fatalf("GET: %v %.160s", err, w.Body.String())
		}
		return data.Releases[0].Release.TestSchedule[0]
	}
	const path = "/api/releases/" + id + "/milestones/" + ms
	const body = `{"status":"waived","waive_decision_id":"dec_waiver","add_comment":"  reviewed outage  "}`
	call(http.MethodPost, path, body, 403)
	receipt, err := svc.InspectDecisionEvidence(ctx, "", dec, "web:mgr")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.ResolveDecisionVerified(ctx, "", dec, "approve_waive", receipt.EvidenceToken, "web:mgr"); err != nil {
		t.Fatal(err)
	}
	call(http.MethodPost, path, strings.Replace(body, dec, "dec_other", 1), 403)
	call(http.MethodPost, "/api/releases/"+id+"/milestones/other", body, 403)
	if m := read(); m.Status != delivery.MilestoneFailed || len(m.Comments) > 0 {
		t.Fatal("rejected waiver changed gate")
	}
	call(http.MethodPost, path, body, 200)
	call(http.MethodPost, path, body, 409)
	if m := read(); m.Status != delivery.MilestoneWaived || m.WaiveDecisionID != dec || m.CompletionReason != "reviewed outage" || m.CompletionKind != "waived" || len(m.Comments) != 1 {
		t.Fatalf("readback %+v", m)
	}
}
