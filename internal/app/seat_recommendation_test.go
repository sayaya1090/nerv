package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type routingJudge struct {
	ids  []string
	err  error
	seen map[string]string
}

func (j *routingJudge) Judge(_ context.Context, _ string, raw any) (port.Judgment, error) {
	j.seen = raw.(map[string]any)["candidates"].(map[string]string)
	return port.Judgment{IDs: j.ids, Reason: "private-reason"}, j.err
}

func TestSeatRecommendationRequirements(t *testing.T) {
	for goal, want := range map[string]string{
		"읽기 전용 QA를 제외하고 UI 수정 구현": writeTask,
		"UI 버그 수정 후 테스트":          writeTask,
		"프론트엔드 구현":                writeTask,
		"코드 수정 없이 검증":             readTask,
		"수정 사항 독립 검증":             readTask,
		"읽기 전용 조사: UI 수정 영향":      readTask,
		"verify the fix":          readTask,
		"대시보드 관련":                 unclearTask,
	} {
		if got := taskRequirement(goal); got != want {
			t.Errorf("%s: got %s want %s", goal, got, want)
		}
	}
	if issueRequirement([]delivery.Issue{{Title: "fix UI"}, {Title: "?"}}) != unclearTask {
		t.Fatal("ambiguous batch")
	}
}

func TestSeatRecommendationEligibility(t *testing.T) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(st, nil)
	seats := map[string]archetype.Seat{}
	for _, id := range []string{"a", "b", "c", "d", "x"} {
		seat := archetype.Seat{SeatID: id, RepoID: "widget", ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure}
		switch id {
		case "a":
			seat.ArchetypeID = archetype.CodeReadOnly
			seat.Responsibility = "QA 독립 검증"
		case "b":
			seat.Responsibility = "서버 구현"
		case "c":
			seat.Responsibility = "프론트엔드 UI 개발"
		case "d":
			seat.ToolPresets = []archetype.ToolPreset{archetype.PresetRepoReadonly}
		case "x":
			seat.Zone = zone.Open
		}
		seats[id] = seat
	}
	for _, tc := range []struct {
		name         string
		ids          []string
		err          error
		path, reason string
	}{
		{"success", []string{"c"}, nil, "judge", "eligible_selection"},
		{"failure", nil, errors.New("secret-error"), "fallback", "judge_failed"},
		{"empty", []string{}, nil, "fallback", "judge_empty"},
		{"excluded", []string{"a"}, nil, "fallback", "judge_failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := &routingJudge{ids: tc.ids, err: tc.err}
			s.WithJudges(map[zone.Zone]port.JudgmentProvider{zone.Secure: j})
			a, e := s.recommendedSeat(ctx, zone.Secure, "UI 코드 수정 private-input", writeTask, "widget", seats)
			if e != nil || a.Selected != "c" || a.Path != tc.path || a.Reason != tc.reason || len(j.seen) != 2 || j.seen["b"] == "" || j.seen["c"] == "" {
				t.Fatal(a, e, j.seen)
			}
			if len(a.Candidates) != 4 || a.Candidates[0].Eligible || a.Candidates[3].Eligible {
				t.Fatal(a)
			}
			data, _ := json.Marshal(a)
			if strings.Contains(string(data), "secret") || strings.Contains(string(data), "private") {
				t.Fatal(string(data))
			}
		})
	}
	s.WithJudges(nil)
	other := seats["c"]
	other.RepoID = "different"
	blocked, err := s.recommendedSeat(ctx, zone.Secure, "fix UI", writeTask, "widget", map[string]archetype.Seat{"a": seats["a"], "c": other})
	if err != nil || blocked.Selected != "" || blocked.Candidates[1].Reason != "repository_mismatch" {
		t.Fatal(err, blocked)
	}
	s.WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"": retryConsultDelegate{}})
	if got := s.seatExclusion(other, writeTask); got != "write_unavailable" {
		t.Fatal(got)
	}
	s.WithExecutionEngine(nil, nil, nil)
	a, e := s.recommendedSeat(ctx, zone.Secure, "화면 독립 검증", readTask, "widget", seats)
	if e != nil || a.Selected != "a" {
		t.Fatal(e, a)
	}
}

func TestSeatRecommendationLifecycle(t *testing.T) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(st, nil).WithRepos(map[string]string{"widget": t.TempDir()})
	setSeats := func(ids ...string) {
		s.WithWorkspaces(map[string]workspace.Workspace{"w": {ID: "w", Repositories: []string{"widget"}, Seats: ids}})
	}
	setSeats("reviewer", "editor")
	ep := zone.EndpointProfile{Name: "local", Harnesses: []string{"codex"}, FallbackModel: "test-model", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	s.WithEndpoints([]zone.EndpointProfile{ep}).WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"codex": &timeoutThenReportDelegate{}})
	for _, id := range []string{"reviewer", "editor", "outside"} {
		seat := archetype.Seat{SeatID: id, Zone: zone.Secure, RepoID: "widget", Delegate: "codex", Model: "test-model", ArchetypeID: archetype.CodeReadWrite, EndpointProfile: "local", AllowedNamespaces: []string{"services/**"}}
		if id == "reviewer" {
			seat.ArchetypeID = archetype.CodeReadOnly
			seat.Responsibility = "QA"
		}
		if e := s.ProvisionSeat(ctx, seat, ep); e != nil {
			t.Fatal(e)
		}
	}
	issue := delivery.Issue{IssueID: "ISS-ROUTE", Title: "[리팩토링/UI] 죽은 코드 제거", ExternalRef: "github:example/widget#19", Zone: zone.Secure, Status: delivery.IssueOpen, Severity: delivery.SeverityMedium}
	if e := s.OpenIssue(ctx, issue); e != nil {
		t.Fatal(e)
	}
	c, d, e := s.ProposeCaseForIssuesInWorkspace(ctx, []string{issue.IssueID}, "w")
	if e != nil || c.AssignedSeat != "editor" || d.CaseProposal.SuggestedSeat != "editor" || len(c.SeatRecommendation.Candidates) != 2 {
		t.Fatal(e, c)
	}
	replay, e := NewService(st, nil).LoadCase(ctx, c.ID)
	if e != nil || replay.SeatRecommendation.Selected != "editor" || replay.SeatRecommendation.Required != writeTask {
		t.Fatal(e, replay)
	}
	setSeats("reviewer")
	if e = s.ResolveDecision(ctx, c.ID, d.DecisionID, "admit_case"); e != nil {
		t.Fatal(e)
	}
	replay, e = s.LoadCase(ctx, c.ID)
	if e != nil || replay.AssignedSeat != "" || replay.AssignedSession != "" || replay.SeatRecommendation.Path != "blocked" {
		t.Fatal(e, replay)
	}
	if id, _, e := s.RecommendSeatForCase(ctx, replay); id != "" || e == nil {
		t.Fatal(id, e)
	}
	setSeats("reviewer", "editor")
	for range 2 {
		if id, _, err := s.RecommendSeatForCase(ctx, replay); err != nil || id != "editor" {
			t.Fatal(id, err)
		}
	}
	refreshed, events, err := NewService(st, nil).LoadCaseWithEvents(ctx, c.ID)
	if err != nil || refreshed.SeatRecommendation.Selected != "editor" || refreshed.AssignedSeat != "" {
		t.Fatal(err, refreshed)
	}
	n := 0
	for _, ev := range events {
		if ev.Type == "case.seat_recommended" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("got %d refresh events", n)
	}
	setSeats("reviewer")
	for _, tc := range []struct{ id, goal, explicit, want string }{
		{"CASE-UNKNOWN", "대시보드 관련", "", ""},
		{"CASE-QA", "코드 수정 없이 독립 검증", "", "reviewer"},
		{"CASE-MANUAL", "대시보드 관련", "reviewer", "reviewer"},
	} {
		c, e := s.OpenCaseWithOptions(ctx, OpenCaseOptions{WorkspaceID: "w", ID: tc.id, Goal: tc.goal, AssignedSeat: tc.explicit, Zone: zone.Secure, MaxMinutes: 15, MaxCostUSD: 1})
		if e != nil || c.AssignedSeat != tc.want {
			t.Fatal(e, c)
		}
		if tc.want == "" && (c.SeatRecommendation.Path != "blocked" || c.SeatRecommendation.Required != unclearTask) {
			t.Fatal(c.SeatRecommendation)
		}
	}
}
