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

func TestJudgeConnectorCustomCompleterAndFencedJSON(t *testing.T) {
	cfg := &config.Config{
		Integrations: map[string]config.IntegrationProfile{
			"judge": {
				Name:       "judge",
				Provider:   "llm_judge",
				Zone:       zone.Secure,
				APIBaseURL: "https://daily-cloudcode-pa.googleapis.com",
				Model:      "gemini-4-hydrogen-medium",
			},
		},
	}
	conns, err := connector.BuildFromConfig(cfg, false)
	if err != nil {
		t.Fatalf("BuildFromConfig failed: %v", err)
	}
	conn := conns["judge"]
	if conn == nil {
		t.Fatal("expected judge connector")
	}
	var gotSys, gotUser string
	if !connector.AttachJudgeCompleter(conn, func(_ context.Context, sys, usr string) (string, error) {
		gotSys, gotUser = sys, usr
		return "```json\n{\"verdict\":\"complete\",\"reason\":\"요구된 변경과 검증이 모두 완료되었습니다.\"}\n```", nil
	}, nil) {
		t.Fatal("expected AttachJudgeCompleter to bind onto judge connector")
	}
	jp, ok := conn.(port.JudgmentProvider)
	if !ok {
		t.Fatal("expected connector to implement port.JudgmentProvider")
	}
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
