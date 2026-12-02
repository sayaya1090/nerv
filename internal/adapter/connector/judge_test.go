package connector_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/connector"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestJudgeAgentCustomCompleterAndFencedJSON(t *testing.T) {
	ep := zone.EndpointProfile{
		Name:              "google-gemini",
		Zone:              zone.Secure,
		BaseURL:           "https://daily-cloudcode-pa.googleapis.com",
		ApprovedForSecure: true,
	}
	jpCfg := config.JudgeProfile{
		Zone:            zone.Secure,
		EndpointProfile: ep.Name,
		Model:           "gemini-4-hydrogen-medium",
	}
	j, err := connector.NewJudge(jpCfg, ep, false)
	if err != nil {
		t.Fatalf("NewJudge failed: %v", err)
	}
	var gotSys, gotUser string
	j.AttachCompleter(func(_ context.Context, sys, usr string) (string, error) {
		gotSys, gotUser = sys, usr
		return "```json\n{\"verdict\":\"complete\",\"reason\":\"요구된 변경과 검증이 모두 완료되었습니다.\"}\n```", nil
	}, nil)
	var jp port.JudgmentProvider = j
	res, err := jp.Judge(context.Background(), "Assess completion.", map[string]any{"goal": "fix bug"})
	if err != nil {
		t.Fatalf("Judge failed: %v", err)
	}
	if res.Verdict != "complete" || !strings.Contains(res.Reason, "완료되었습니다") {
		t.Fatalf("unexpected judgment: %+v", res)
	}
	if !strings.Contains(gotSys, "Assess completion.") || !strings.Contains(gotUser, `"fix bug"`) {
		t.Fatalf("unexpected prompts: sys=%q user=%q", gotSys, gotUser)
	}
}

func TestJudgeAgentFormatRetrySucceedsOnThirdAttempt(t *testing.T) {
	j, err := connector.NewDelegateJudge(config.JudgeProfile{
		Zone:     zone.Secure,
		Delegate: "opencode",
		Model:    "gpt-5.4",
	})
	if err != nil {
		t.Fatalf("NewDelegateJudge failed: %v", err)
	}
	responses := []string{
		"작업이 완료된 것 같습니다.",
		`{"verdict":"complete","reason":""}`,
		`{"verdict":"complete","reason":"형식 보정 후 정상 판정 완료"}`,
	}
	var calls int
	var sysPrompts []string
	j.AttachCompleter(func(_ context.Context, sys, _ string) (string, error) {
		sysPrompts = append(sysPrompts, sys)
		resp := responses[calls]
		calls++
		return resp, nil
	}, nil)

	res, err := j.Judge(context.Background(), "Assess completion.", map[string]any{"goal": "retry test"})
	if err != nil {
		t.Fatalf("Judge failed: %v", err)
	}
	if calls != 3 {
		t.Fatalf("expected 3 attempts, got %d", calls)
	}
	if res.Verdict != "complete" || !strings.Contains(res.Reason, "형식 보정") {
		t.Fatalf("unexpected judgment: %+v", res)
	}
	if strings.Contains(sysPrompts[0], "FORMAT CORRECTION") {
		t.Fatalf("first attempt should not contain FORMAT CORRECTION: %q", sysPrompts[0])
	}
	if !strings.Contains(sysPrompts[1], "FORMAT CORRECTION (retry 1/3)") || !strings.Contains(sysPrompts[1], "작업이 완료된 것 같습니다.") {
		t.Fatalf("second attempt missing retry 1/3 correction prompt: %q", sysPrompts[1])
	}
	if !strings.Contains(sysPrompts[2], "FORMAT CORRECTION (retry 2/3)") {
		t.Fatalf("third attempt missing retry 2/3 correction prompt: %q", sysPrompts[2])
	}
}

func TestJudgeAgentFormatRetryExhaustedReturnsSentinel(t *testing.T) {
	j, err := connector.NewDelegateJudge(config.JudgeProfile{
		Zone:     zone.Secure,
		Delegate: "opencode",
		Model:    "gpt-5.4",
	})
	if err != nil {
		t.Fatalf("NewDelegateJudge failed: %v", err)
	}
	var calls int
	j.AttachCompleter(func(_ context.Context, _, _ string) (string, error) {
		calls++
		return "not json at all", nil
	}, nil)

	_, err = j.Judge(context.Background(), "Assess completion.", map[string]any{"goal": "always broken"})
	if !errors.Is(err, connector.ErrInvalidJudgeFormat) {
		t.Fatalf("expected ErrInvalidJudgeFormat, got %v", err)
	}
	if calls != 4 {
		t.Fatalf("expected 4 total calls (1 initial + 3 retries), got %d", calls)
	}
}

func TestJudgeAgentExtractsJSONWrappedInProseOnFirstAttempt(t *testing.T) {
	j, err := connector.NewDelegateJudge(config.JudgeProfile{
		Zone:     zone.Secure,
		Delegate: "opencode",
		Model:    "gpt-5.4",
	})
	if err != nil {
		t.Fatalf("NewDelegateJudge failed: %v", err)
	}
	var calls int
	j.AttachCompleter(func(_ context.Context, _, _ string) (string, error) {
		calls++
		return "Here is the assessment:\n```json\n{\"verdict\":\"continue\",\"reason\":\"테스트가 아직 실행되지 않았습니다.\",\"ids\":[\"s1\"]}\n```\nPlease proceed.", nil
	}, nil)

	res, err := j.Judge(context.Background(), "Assess completion.", map[string]any{"goal": "prose wrap"})
	if err != nil {
		t.Fatalf("Judge failed: %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected 1 call, got %d", calls)
	}
	if res.Verdict != "continue" || len(res.IDs) != 1 || res.IDs[0] != "s1" {
		t.Fatalf("unexpected judgment: %+v", res)
	}
}
