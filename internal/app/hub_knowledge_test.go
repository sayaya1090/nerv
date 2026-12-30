package app_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestKnowledgeLedger(t *testing.T) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New())
	c, err := svc.OpenCase(ctx, "CASE-A", "demo", zone.Secure, 30, 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveCaseSteps(c.ID, c.Zone, []app.CaseStep{{Title: "review", StepID: "step1", Status: app.CaseStepPending}}); err != nil {
		t.Fatal(err)
	}
	event := func(kind ledger.Type, data any) {
		t.Helper()
		b, e := json.Marshal(data)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = st.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: kind, Zone: zone.Secure, Data: b}); e != nil {
			t.Fatal(e)
		}
	}
	sha := strings.Repeat("a", 40)
	rel := delivery.Release{ReleaseID: "REL-A", Zone: zone.Secure, WorkspaceID: c.WorkspaceID, IncludedCases: []string{c.ID}, TestSchedule: []delivery.TestMilestone{{MilestoneID: "gate", Status: delivery.MilestonePassed, ArtifactURI: "okf/qa@v1", VerifiedSHA: sha, Workflow: "ci.yml"}}}
	rel.Deployment.CandidateSHA = sha
	event(ledger.ReleasePlanned, rel)
	issue := delivery.Issue{IssueID: "ISS-A", Title: "missing endpoint", Zone: zone.Secure, WorkspaceID: c.WorkspaceID, Status: delivery.IssueOpen, ExternalPRRefs: []string{"demo#42"}}
	event(ledger.IssueOpened, issue)
	var records []port.ArtifactRecord
	doc := func(name, kind, fields string) {
		records = append(records, port.ArtifactRecord{ArtifactURI: "okf/" + name, Version: 1, OriginZone: zone.Secure, WorkspaceID: c.WorkspaceID, PublishedAt: time.Unix(int64(len(records)), 0), Content: "---\ntype: " + kind + "\nx-nerv: {" + fields + "}\n---\n# demo"})
	}
	binding := "release_id: REL-A, candidate_sha: " + sha
	doc("release", "release", "release_id: REL-A")
	doc("case", "case", "case_id: CASE-A")
	doc("qa", "qa", binding+", milestone: gate, case_id: CASE-A")
	doc("copy", "qa", binding+", milestone: gate")
	doc("retro", "retro", binding)
	doc("incident", "incident", "case_id: CASE-A, error_code: endpoint_missing, environment: open, solution: configure, verification: rerun, release_id: REL-A")
	records[len(records)-1].SourceCaseID = c.ID
	doc("handoff", "handoff", "case_id: CASE-A, rationale: isolation, contract: v2, remaining: check")
	doc("missing", "handoff", "case_id: CASE-X")
	doc("sdk1", "decision", "contract: v1")
	doc("sdk2", "decision", "contract: v2, supersedes: okf/sdk1@v1")
	doc("sdk3", "decision", "contract: v3, supersedes: okf/sdk2@v1, impact: tests")
	doc("unknown", "decision", "case_id: CASE-A, decision_id: dec_missing, supersedes: okf/sdk3@v1")
	doc("guide", "onboarding", "role: admin, repository: demo, stage: build, ci: gate, operations: rollback")
	doc("issue", "issue", "issue_id: ISS-A, symptom: missing, component: gateway")
	doc("other", "issue", "issue_id: ISS-X, release_id: REL-A")
	slices.Reverse(records)
	rows := map[string]*app.KnowledgeItem{}
	read := func(role zone.CallerRole) {
		clear(rows)
		for _, item := range svc.ProjectHubKnowledge(ctx, records, zone.Secure, c.WorkspaceID, role, nil).Items {
			rows[strings.TrimSuffix(strings.TrimPrefix(item.URI, "okf/"), "@v1")] = item
		}
	}
	check := func(name, status string) {
		t.Helper()
		if rows[name] == nil || rows[name].Status != status {
			t.Fatalf("%s expected %s: %+v", name, status, rows[name])
		}
	}
	pair := func(a, b string) {
		t.Helper()
		for _, p := range [][2]string{{a, b}, {b, a}} {
			if !slices.ContainsFunc(rows[p[0]].Links, func(l app.KnowledgeLink) bool { return l.URI == rows[p[1]].URI }) {
				t.Fatalf("missing %v: %+v", p, rows[p[0]])
			}
		}
	}
	read(zone.RoleViewer)
	check("qa", "confirmed")
	check("copy", "unverified")
	pair("release", "case")
	pair("case", "qa")
	pair("qa", "retro")
	check("incident", "hypothesis")
	check("missing", "unverified")
	check("sdk1", "superseded")
	check("sdk2", "superseded")
	check("sdk3", "current")
	check("unknown", "unverified")
	pair("sdk1", "sdk2")
	pair("sdk2", "sdk3")
	check("other", "unverified")
	check("issue", "current")
	if rows["guide"] != nil || len(rows["issue"].Issues) != 1 || rows["issue"].Issues[0].PR != "" {
		t.Fatal("privileged guide or unresolved PR")
	}
	rel.Deployment.CandidateSHA = strings.Repeat("b", 40)
	event(ledger.ReleaseTestUpdated, rel)
	issue.ExternalPRURLs = map[string]string{"demo#42": "https://github.com/example/demo/pull/42"}
	issue.Status = delivery.IssueClosed
	event(ledger.IssueUpdated, issue)
	if _, err = st.AppendCase(ctx, c.ID, ledger.Event{Type: ledger.HillMoved, Zone: zone.Secure, CaseID: c.ID, Data: json.RawMessage(`{"from":"triage","to":"verified"}`)}); err != nil {
		t.Fatal(err)
	}
	svc = app.NewService(st, declass.New())
	read(zone.RoleAdmin)
	check("qa", "historical")
	check("incident", "confirmed")
	check("guide", "current")
	if rows["handoff"].Fields["remaining_steps"] != "1" || rows["issue"].Issues[0].PRURL == "" || rows["issue"].Issues[0].PR != "demo#42" || rows["handoff"].Fields["case_state"] != "verified" || rows["handoff"].Fields["remaining"] != "check" {
		t.Fatal("resume lost source state")
	}
	if slices.ContainsFunc(rows["release"].Links, func(l app.KnowledgeLink) bool { return l.URI == rows["qa"].URI }) {
		t.Fatal("linked to obsolete evidence")
	}
}

func TestKnowledgeBoundaries(t *testing.T) {
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New())
	doc := func(name, meta, body string) port.ArtifactRecord {
		return port.ArtifactRecord{ArtifactURI: "okf/" + name, Version: 1, OriginZone: zone.Secure, Content: "---\ntype: custom\nx-nerv: {" + meta + "}\n---\n" + body}
	}
	visible := doc("visible", "", "[private](nerv://hub/okf/hidden@v1)\n[private](/hub/okf%2Fhidden?v=1)\n[public](nerv://hub/docs/plain@v1)")
	visible.DerivedFrom = []string{"docs/plain", "okf/hidden", "missing"}
	records := []port.ArtifactRecord{visible, doc("hidden", "role: admin", ""), doc("null", "role: null", ""), doc("chat", "", `{"role":"user","content":"hello"}`), doc("dup", "role: admin, role: viewer", ""), {ArtifactURI: "docs/plain", Version: 1, OriginZone: zone.Secure}}
	view := svc.ProjectHubKnowledge(t.Context(), records, zone.Secure, "", zone.RoleViewer, nil)
	_, out, ok := view.Export("okf/visible@v1")
	if !ok || len(view.Items) != 1 || len(view.Items[0].Links) != 1 || strings.Contains(out, "private") || strings.Contains(out, "hidden") || !strings.Contains(out, "[public]") || !slices.Equal(view.Records[0].DerivedFrom, []string{"docs/plain"}) {
		t.Fatalf("unsafe projection: %+v %s", view, out)
	}
}
