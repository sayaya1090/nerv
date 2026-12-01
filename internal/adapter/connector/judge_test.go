package connector_test

import (
	"context"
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
