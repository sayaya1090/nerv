package delegate

import (
	"context"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type stubDelegate struct {
	mu           sync.Mutex
	steered      []string
	interrupted  []string
	needsInput   bool
	questionText string
	blockCh      chan struct{}
}

func (s *stubDelegate) Name() string        { return "stub" }
func (s *stubDelegate) ModelFamily() string { return "stub-family" }
func (s *stubDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{Delegate: "stub", Version: "1.0", ModelFamily: "stub-family", Healthy: true}, nil
}
func (s *stubDelegate) Consult(ctx context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	if req.OnOutput != nil {
		req.OnOutput("chunk-1 ")
		req.OnOutput("chunk-2")
	}
	if s.needsInput {
		return port.RunOutput{NeedsUserInput: true, QuestionText: s.questionText, Text: s.questionText}, nil
	}
	return port.RunOutput{Text: "chunk-1 chunk-2", ModelFamily: "stub-family"}, nil
}
func (s *stubDelegate) Execute(ctx context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	s.mu.Lock()
	ch := s.blockCh
	s.mu.Unlock()
	if ch != nil {
		select {
		case <-ctx.Done():
			return port.RunOutput{}, ctx.Err()
		case <-ch:
		}
	}
	if req.OnOutput != nil {
		req.OnOutput("exec:" + req.DirectPrompt)
	}
	return port.RunOutput{Text: "exec:" + req.DirectPrompt, ModelFamily: "stub-family"}, nil
}
func (s *stubDelegate) Verify(ctx context.Context, req port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{Text: "verified", ModelFamily: "stub-family"}, nil
}
func (s *stubDelegate) Interrupt(_ context.Context, runID string) error {
	s.mu.Lock()
	s.interrupted = append(s.interrupted, runID)
	ch := s.blockCh
	s.blockCh = nil
	s.mu.Unlock()
	if ch != nil {
		close(ch)
	}
	return nil
}
func (s *stubDelegate) SteerInFlight(_ context.Context, runID, directive string) error {
	s.mu.Lock()
	s.steered = append(s.steered, runID+":"+directive)
	s.mu.Unlock()
	return nil
}

func TestA2ADelegateAndBridgeLifecycle(t *testing.T) {
	stub := &stubDelegate{}
	srv := httptest.NewServer(NewA2ABridgeServer(stub, "", "secret-token", "test bridge"))
	defer srv.Close()

	t.Setenv("TEST_A2A_TOKEN", "secret-token")
	del := NewA2ADelegate(A2AConfig{
		Name:        "a2a-stub",
		BaseURL:     srv.URL,
		AuthEnv:     "TEST_A2A_TOKEN",
		ModelFamily: "a2a-test",
	})

	// 1. Unauthorized probe fails when token is missing.
	unauth := NewA2ADelegate(A2AConfig{Name: "unauth", BaseURL: srv.URL})
	if res, err := unauth.Probe(t.Context()); err == nil || res.Healthy {
		t.Fatalf("expected unauthorized probe failure, got res=%+v err=%v", res, err)
	}

	// 2. Authorized probe reads /.well-known/agent.json.
	res, err := del.Probe(t.Context())
	if err != nil || !res.Healthy || !strings.Contains(res.BinaryPath, "/a2a") {
		t.Fatalf("Probe failed: res=%+v err=%v", res, err)
	}

	// 3. Streaming Consult receives incremental SSE chunks via OnOutput.
	var chunks []string
	out, err := del.Consult(t.Context(), port.ConsultRequest{
		RunID:     "run-1",
		SessionID: "sess-1",
		Zone:      zone.Secure,
		Prompt:    "hello a2a",
		OnOutput:  func(c string) { chunks = append(chunks, c) },
	})
	if err != nil {
		t.Fatalf("Consult failed: %v", err)
	}
	if out.Text != "chunk-1 chunk-2" || len(chunks) != 2 {
		t.Fatalf("unexpected consult output=%q chunks=%v", out.Text, chunks)
	}

	// 4. input-required state propagates NeedsUserInput & QuestionText.
	stub.needsInput = true
	stub.questionText = "Proceed with migration?"
	qOut, err := del.Consult(t.Context(), port.ConsultRequest{
		RunID:  "run-q",
		Zone:   zone.Secure,
		Prompt: "ask me",
	})
	if err != nil || !qOut.NeedsUserInput || qOut.QuestionText != "Proceed with migration?" {
		t.Fatalf("expected input-required output, got out=%+v err=%v", qOut, err)
	}
	stub.needsInput = false

	// 5. In-flight steering + tasks/cancel interrupt.
	stub.blockCh = make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, e := del.Execute(t.Context(), port.ExecuteRequest{
			RunID:        "run-exec-1",
			Zone:         zone.Secure,
			DirectPrompt: "long task",
		})
		done <- e
	}()

	// Wait briefly for activeTasks registration.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := del.SteerInFlight(t.Context(), "run-exec-1", "focus on tests"); err == nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if err := del.Interrupt(t.Context(), "run-exec-1"); err != nil {
		t.Fatalf("Interrupt failed: %v", err)
	}
	<-done

	stub.mu.Lock()
	defer stub.mu.Unlock()
	if len(stub.steered) == 0 || stub.steered[0] != "run-exec-1:focus on tests" {
		t.Fatalf("expected steer directive recorded, got %v", stub.steered)
	}
	if len(stub.interrupted) == 0 || stub.interrupted[0] != "run-exec-1" {
		t.Fatalf("expected interrupt recorded, got %v", stub.interrupted)
	}
}
