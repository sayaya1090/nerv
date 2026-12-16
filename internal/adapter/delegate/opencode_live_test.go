package delegate_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestLiveOpenCodeEndpointAndNative(t *testing.T) {
	t.Parallel()
	if os.Getenv("NERV_LIVE_OPENCODE") != "1" {
		t.Skip("set NERV_LIVE_OPENCODE=1")
	}
	repo := t.TempDir()
	state := t.TempDir()
	del := delegate.NewCLIDelegate(delegate.Config{
		Harness:          "opencode",
		Zone:             zone.Secure,
		RepoRoot:         repo,
		StateRoot:        state,
		DisableOSSandbox: false,
	})
	ep := zone.EndpointProfile{
		Name:              "openai-codex-v1",
		Zone:              zone.Secure,
		BaseURL:           "http://127.0.0.1:2455/v1",
		AuthMode:          zone.AuthModeCodexOAuth,
		Harnesses:         []string{"opencode"},
		FallbackModel:     "gpt-6.2-astra",
		ApprovedForSecure: true,
	}
	// Empty Model on endpoint (must auto-inject ep.FallbackModel = gpt-6.2-astra!)
	ctxFB, cancelFB := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancelFB()
	fbOut, fbErr := del.Consult(ctxFB, port.ConsultRequest{
		RunID:     "oc-consult-fb",
		SeatID:    "oc-seat",
		SessionID: "oc-sess-fb",
		Workdir:   repo,
		Zone:      zone.Secure,
		Endpoint:  &ep,
		Model:     "",
		Prompt:    "Reply with just FALLBACK_OK.",
	})
	t.Logf("Consult openai-codex-v1 (FallbackModel): err=%v text=%q tokens=%d dur=%dms", fbErr, fbOut.Text, fbOut.TokensUsed, fbOut.DurationMS)
	if fbErr != nil || fbOut.Text == "" {
		t.Errorf("Consult FallbackModel failed: err=%v text=%q", fbErr, fbOut.Text)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := del.Consult(ctx, port.ConsultRequest{
		RunID:     "oc-consult-1",
		SeatID:    "oc-seat",
		SessionID: "oc-sess-1",
		Workdir:   repo,
		Zone:      zone.Secure,
		Endpoint:  &ep,
		Model:     "gpt-6.2-astra",
		Prompt:    "Reply with just PONG.",
	})
	t.Logf("Consult openai-codex-v1: err=%v text=%q tokens=%d dur=%dms", err, out.Text, out.TokensUsed, out.DurationMS)
	if err != nil {
		t.Errorf("Consult failed: %v", err)
	}

	ctx2, cancel2 := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel2()
	eout, eerr := del.Execute(ctx2, port.ExecuteRequest{
		RunID:        "oc-exec-1",
		CellPath:     repo,
		Zone:         zone.Secure,
		Endpoint:     &ep,
		Model:        "gpt-6.2-astra",
		DirectPrompt: "Reply with just EXEC_OK without modifying any files.",
		Task: pact.Task{
			TaskID:    "t1",
			Seat:      "oc-seat",
			SessionID: "oc-sess-1",
			Zone:      zone.Secure,
			Delegate:  "opencode",
		},
	})
	t.Logf("Execute openai-codex-v1: err=%v text=%q tokens=%d dur=%dms", eerr, eout.Text, eout.TokensUsed, eout.DurationMS)
	if eerr != nil {
		t.Errorf("Execute failed: %v", eerr)
	}

	// Turn 2 on same session (tests --session resume)
	ctx3, cancel3 := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel3()
	eout2, eerr2 := del.Execute(ctx3, port.ExecuteRequest{
		RunID:        "oc-exec-2",
		CellPath:     repo,
		Zone:         zone.Secure,
		Endpoint:     &ep,
		Model:        "gpt-6.2-astra",
		DirectPrompt: "Reply with just TURN2_OK.",
		Task: pact.Task{
			TaskID:    "t2",
			Seat:      "oc-seat",
			SessionID: "oc-sess-1",
			Zone:      zone.Secure,
			Delegate:  "opencode",
		},
	})
	t.Logf("Execute Turn2 openai-codex-v1: err=%v text=%q tokens=%d dur=%dms", eerr2, eout2.Text, eout2.TokensUsed, eout2.DurationMS)
	if eerr2 != nil {
		t.Errorf("Execute Turn2 failed: %v", eerr2)
	}

	// Native auth with ollama/gpt-oss:20b (no endpoint)
	ctx4, cancel4 := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel4()
	nout, nerr := del.Consult(ctx4, port.ConsultRequest{
		RunID:     "oc-native-1",
		SeatID:    "oc-native-seat",
		SessionID: "oc-native-sess",
		Workdir:   repo,
		Zone:      zone.Secure,
		Model:     "ollama/gpt-oss:20b",
		Prompt:    "Reply with just NATIVE_OK.",
	})
	t.Logf("Consult native ollama: err=%v text=%q tokens=%d dur=%dms", nerr, nout.Text, nout.TokensUsed, nout.DurationMS)
	if nerr != nil {
		t.Errorf("Consult native ollama failed: %v", nerr)
	}
}
