package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

const sqliteFailure = "unexpected EOF (failed to initialize sqlite state runtime: failed to open state DB at /Users/private/.codex/state_5.sqlite (code: 14) unable to open database file)"

func TestRoutineDiagnosticMasking(t *testing.T) {
	for _, tc := range []struct{ raw, stage, code, detail string }{
		{sqliteFailure, "codex_startup", "sqlite_open_failed", "SQLITE_CANTOPEN(14)"},
		{"unexpected EOF", "rpc", "rpc_failed", ""},
		{"execvp: Operation not permitted", "startup", "operation_denied", "EPERM"},
		{"codex_endpoint_missing", "codex_startup", "endpoint_missing", ""},
		{"codex_subscription_missing", "authentication", "subscription_missing", ""},
		{"codex_auth_expired", "authentication", "auth_expired", ""},
		{"codex_auth_revoked", "authentication", "auth_revoked", ""},
		{"codex_auth_unsupported", "authentication", "auth_unsupported", ""},
		{"codex_broker_unavailable", "authentication", "broker_unavailable", ""},
		{"codex_endpoint_invalid: codex_domain_denied", "codex_startup", "domain_denied", ""},
		{"codex_auth_missing", "authentication", "auth_missing", ""},
		{"unexpected status 401 Unauthorized", "authentication", "auth_denied", "HTTP 401"},
		{"HTTP 403 permission denied", "authentication", "auth_denied", "HTTP 403"},
		{"HTTP/2 429", "model_call", "http_error", "HTTP 429"},
		{"opaque", "runtime", "runtime_error", ""},
	} {
		d := diagnoseRoutine(tc.raw + " /Users/private/secret token=sk-private prompt-private")
		if d.Stage != tc.stage || d.Code != tc.code || d.Detail != tc.detail || d.Action == "" || strings.Contains(d.Error(), "private") {
			t.Errorf("unexpected diagnostic %v", d)
		}
	}
}

func TestRoutineDiagnosticFailureRecord(t *testing.T) {
	d := diagnoseRoutine(sqliteFailure)
	d.RunID, d.RetryCount = "run", 2
	live := RoutineRunRecord{
		RunID: d.RunID, PreviousRunID: "prior", Trigger: RoutineTriggerScheduled,
		Status: RoutineStatusPaused, Stage: "paused", Diagnostic: d, Error: d.Error(),
		RequestPrompt: "prompt-private", RequestSummary: "summary-private",
		Activities:   []RoutineRunActivity{{Kind: "tool", Label: "label-private", Detail: "detail-private"}},
		LatestOutput: "stream-private", FinalAnswer: "answer-private",
		Artifacts: []RoutineRunArtifactRef{{URI: "uri-private", Version: 1, Title: "title-private"}},
	}
	got := routineFailureRecord(live)
	raw, err := json.Marshal(got)
	if err != nil || strings.Contains(string(raw), "private") {
		t.Fatal("unsafe failure record")
	}
	if got.RunID != "run" || got.PreviousRunID != "prior" || got.Trigger != RoutineTriggerScheduled ||
		got.Status != RoutineStatusPaused || got.Stage != "paused" || got.Error != d.Error() ||
		got.Diagnostic == nil || got.Diagnostic.Code != "sqlite_open_failed" || got.Diagnostic.RetryCount != 2 {
		t.Fatal("missing failure metadata")
	}
	if live.Activities[0].Label != "label-private" || live.Artifacts[0].Title != "title-private" {
		t.Fatal("changed shared live history")
	}
}

type researchDelegate struct {
	stubRoutineRunDelegate
	svc     *Service
	seat    archetype.Seat
	failure string
	version int
	check   func(port.ConsultRequest)
}

const trendsURI = "research/harness/omc-trends"

func (d *researchDelegate) Consult(ctx context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	if d.check != nil {
		d.check(req)
	}
	if d.failure != "" {
		req.OnOutput("[tool:fail] token-private\n")
		return port.RunOutput{Text: "partial-private"}, errors.New(d.failure + " token-private /Users/private/secure")
	}
	if d.version < 0 {
		return port.RunOutput{Text: "published"}, nil
	}
	d.version++
	content := fmt.Sprintf("fixture report %d", d.version)
	args, _ := json.Marshal(map[string]string{"name": trendsURI, "content": content, "title": "fixture"})
	_, err := d.svc.mcpHubPublishArtifact(ctx, d.seat, args)
	return port.RunOutput{Text: "published"}, err
}

func TestRoutineDiagnosticPauseResumeAndPublish(t *testing.T) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	seat := archetype.Seat{SeatID: "harness-researcher", Zone: zone.Open, Delegate: "codex", Model: "fixture-model", ArchetypeID: archetype.ExternalResearch, AllowedNamespaces: []string{"research/"}, EndpointProfile: "fixture"}
	d := &researchDelegate{seat: seat, failure: sqliteFailure}
	svc := NewService(st, declass.New()).WithDeploymentTier("hybrid-zones").WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"codex": d})
	d.svc = svc
	if err := svc.ProvisionSeat(ctx, seat, zone.EndpointProfile{Name: "fixture", FallbackModel: seat.Model, Zone: zone.Open, BaseURL: "https://example.invalid", Harnesses: []string{"codex"}, Capabilities: []string{"web_egress"}}); err != nil {
		t.Fatal(err)
	}
	rt, err := svc.UpsertCompanionRoutine(ctx, CompanionRoutine{ID: "ai-oh-my-codemate", SeatID: seat.SeatID, Zone: zone.Open, Title: "research", Prompt: "prompt-private", Schedule: "0 9 * * *", Enabled: true, ArtifactURI: trendsURI, MaxConsecutiveErrors: 3})
	if err != nil {
		t.Fatal(err)
	}
	due := func() CompanionRoutine {
		next, err := time.Parse(time.RFC3339, rt.NextRunAt)
		if err != nil {
			t.Fatal(err)
		}
		svc.Scheduler().EvaluateDueRoutines(ctx, next.Add(time.Second))
		return svc.ListCompanionRoutines(zone.Open, "", seat.SeatID)[0]
	}
	for i, code := range []string{"sqlite_open_failed", "rpc_failed", "auth_denied"} {
		if i == 0 {
			rt, err = svc.TriggerRoutineNow(ctx, rt.ID)
			if err == nil {
				t.Fatal("false success")
			}
		} else {
			d.failure = []string{"", "unexpected EOF", "HTTP 403"}[i]
			rt = due()
		}
		run, ok := svc.GetRoutineRun(zone.Open, rt.LastRunID)
		if !ok || run.Diagnostic == nil || run.Diagnostic.Code != code || run.Diagnostic.RetryCount != i || run.Diagnostic.RunID != run.RunID || run.Model != seat.Model || run.Delegate != "codex" || run.InquiryID == "" || run.Status == "ok" || len(run.Artifacts) != 0 {
			t.Fatalf("run %d: %+v", i, run)
		}
		turns, err := svc.ListSeatInquiries(ctx, zone.Open)
		if err != nil {
			t.Fatal(err)
		}
		matched := false
		for _, inq := range turns[seat.SeatID] {
			if inq.InquiryID == run.InquiryID && inq.Diagnostic != nil && *inq.Diagnostic == *run.Diagnostic && inq.Status == "failed" {
				matched = true
			}
		}
		if !matched {
			t.Fatal("missing inquiry diagnostic")
		}
		ids, err := st.ListCases(ctx)
		if err != nil || len(ids) != 1 {
			t.Fatalf("proposals %v %v", ids, err)
		}
		c, err := svc.LoadCase(ctx, ids[0])
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{run.RunID, run.InquiryID, "SQLITE_CANTOPEN(14)", code, fmt.Sprintf("연속 실패 %d회", i+1)} {
			if !strings.Contains(c.Details, want) {
				t.Fatalf("missing %s in %s", want, c.Details)
			}
		}
		issues, err := svc.ListIssues(ctx, zone.Open)
		if err != nil || len(issues) != 1 || issues[routineIssueID(c)].Body != c.Details {
			t.Fatal("missing or stale local issue")
		}
		for name, obj := range map[string]any{"run": run, "inquiries": turns, "case": c, "issues": issues} {
			data, marshalErr := json.Marshal(obj)
			if marshalErr != nil || strings.Contains(string(data), "private") {
				t.Errorf("unsafe %s", name)
			}
		}
		if run.RequestPrompt != "" || run.RequestSummary != "" || len(run.Activities) != 0 || run.LatestOutput != "" || run.FinalAnswer != "" {
			t.Error("failure retained execution content")
		}
		stored, readErr := os.ReadFile(svc.Scheduler().routineRunsPath())
		var history []RoutineRunRecord
		if readErr != nil || json.Unmarshal(stored, &history) != nil || len(history) != i+1 ||
			history[i].RunID != run.RunID || history[i].Diagnostic == nil || history[i].Diagnostic.Code != code ||
			strings.Contains(string(stored), "private") {
			t.Error("unsafe persisted history")
		}
		raw, err := json.Marshal([]any{run, turns, c, issues})
		if err != nil || strings.Contains(string(raw), "private") {
			t.Fatal("unsafe diagnostic")
		}
	}
	if !rt.AutoPaused || rt.Enabled || rt.ConsecutiveErrors != 3 {
		t.Fatal("no auto pause")
	}
	d.failure = ""
	if _, err := svc.ToggleCompanionRoutine(rt.ID, true); err != nil {
		t.Fatal(err)
	}
	for version := 1; version <= 2; version++ {
		if version == 1 {
			rt, err = svc.TriggerRoutineNow(ctx, rt.ID)
			if err != nil {
				t.Fatal(err)
			}
		} else {
			rt = due()
		}
		content, rec, err := st.ReadContent(ctx, zone.Open, trendsURI)
		success, ok := svc.GetRoutineRun(zone.Open, rt.LastRunID)
		if !ok || success.Diagnostic != nil || !strings.Contains(success.RequestPrompt, "prompt-private") ||
			success.FinalAnswer != "published" || len(success.Artifacts) != 1 ||
			(version == 1 && success.Trigger != RoutineTriggerManual) || (version == 2 && success.Trigger != RoutineTriggerScheduled) {
			t.Fatal("missing successful run history")
		}
		if err != nil || rec.Version != version || rec.SourceRoutineRunID != rt.LastRunID || string(content) != fmt.Sprintf("fixture report %d", version) || rt.LastStatus != "ok" || rt.AutoPaused || rt.ConsecutiveErrors != 0 || rt.LastArtifactVersion != version {
			t.Fatalf("v%d recovery %+v %v", version, rt, err)
		}
	}
	d.version = -1
	rt, err = svc.TriggerRoutineNow(ctx, rt.ID)
	if err == nil || rt.LastStatus != "backoff" || !strings.Contains(rt.LastError, "artifact_missing") || rt.LastArtifactVersion != 2 {
		t.Fatal("missing publication recorded as success")
	}
}

func TestOpenCodexRoutineProfile(t *testing.T) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	seat := archetype.Seat{SeatID: "harness-researcher", Zone: zone.Open, Delegate: "codex", Model: "fixture-model", ArchetypeID: archetype.ExternalResearch, AllowedNamespaces: []string{"research/"}, EndpointProfile: "research"}
	ep := zone.EndpointProfile{Name: seat.EndpointProfile, Zone: zone.Open, AuthMode: zone.AuthModeOpenCodex, Harnesses: []string{"codex"}, AllowedDomains: []string{"chatgpt.com"}, FallbackModel: seat.Model, Capabilities: []string{"web_egress"}}
	d := &researchDelegate{seat: seat, check: func(req port.ConsultRequest) {
		if req.Zone != zone.Open || req.SeatID != seat.SeatID || req.SessionID == "" || req.Endpoint == nil || req.Endpoint.Name != ep.Name || req.Endpoint.AuthMode != ep.AuthMode || req.Endpoint.AuthEnv != "" {
			t.Error("missing or incorrect open subscription binding")
		}
	}}
	svc := NewService(st, declass.New()).WithDeploymentTier("hybrid-zones").WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"codex": d}).WithEndpoints([]zone.EndpointProfile{ep})
	d.svc = svc
	if svc.defaultZoneEndpoint(zone.Open) != nil {
		t.Fatal("implicit subscription")
	}
	if err := svc.ProvisionSeat(ctx, seat, ep); err != nil {
		t.Fatal(err)
	}
	rt, err := svc.UpsertCompanionRoutine(ctx, CompanionRoutine{ID: "ai-oh-my-codemate", SeatID: seat.SeatID, Zone: zone.Open, Title: "research", Prompt: "fixture", Schedule: "0 9 * * *", Enabled: true, ArtifactURI: trendsURI})
	if err != nil {
		t.Fatal(err)
	}
	rt, err = svc.TriggerRoutineNow(ctx, rt.ID)
	if err != nil || rt.LastArtifactVersion != 1 {
		t.Fatalf("manual %v %+v", err, rt)
	}
	first := rt.LastRunID
	next, err := time.Parse(time.RFC3339, rt.NextRunAt)
	if err != nil {
		t.Fatal(err)
	}
	svc.Scheduler().EvaluateDueRoutines(ctx, next.Add(time.Second))
	rt = svc.ListCompanionRoutines(zone.Open, "", seat.SeatID)[0]
	if rt.LastRunID == first || rt.LastArtifactVersion != 2 {
		t.Fatalf("scheduled %+v", rt)
	}
	second := rt.LastRunID
	for _, code := range []string{"auth_revoked", "endpoint_missing"} {
		d.failure = "codex_" + code
		if code == "endpoint_missing" {
			svc.WithEndpoints([]zone.EndpointProfile{})
			d.failure = ""
		}
		rt, err = svc.TriggerRoutineNow(ctx, rt.ID)
		run, ok := svc.GetRoutineRun(zone.Open, rt.LastRunID)
		if err == nil || !ok || run.Diagnostic == nil || run.Diagnostic.Code != code {
			t.Fatalf("%s %v %+v", code, err, run)
		}
		_, rec, err := st.ReadContent(ctx, zone.Open, trendsURI)
		if err != nil || rec.Version != 2 || rec.SourceRoutineRunID != second {
			t.Fatal("failed run replaced report")
		}
	}
}
