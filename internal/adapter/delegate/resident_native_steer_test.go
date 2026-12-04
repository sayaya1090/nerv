package delegate

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/port"
)

func TestCodexTurnSteerRPC(t *testing.T) {
	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()
	defer clientR.Close()
	defer serverW.Close()
	defer serverR.Close()
	defer clientW.Close()

	type steerCapture struct {
		ThreadID       string              `json:"threadId"`
		ExpectedTurnID string              `json:"expectedTurnId"`
		Input          []map[string]string `json:"input"`
	}
	steerSeen := make(chan steerCapture, 2)
	turnStarted := make(chan struct{})
	finishTurn := make(chan struct{})

	go func() {
		sc := bufio.NewScanner(serverR)
		enc := json.NewEncoder(serverW)
		steerCount := 0
		for sc.Scan() {
			var req struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
				Params json.RawMessage `json:"params"`
			}
			if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
				return
			}
			switch req.Method {
			case "turn/start":
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result":  map[string]any{"turn": map[string]any{"id": "turn-42"}},
				})
				close(turnStarted)
			case "turn/steer":
				steerCount++
				var capParams steerCapture
				_ = json.Unmarshal(req.Params, &capParams)
				steerSeen <- capParams
				if steerCount == 1 {
					_ = enc.Encode(map[string]any{
						"jsonrpc": "2.0",
						"id":      req.ID,
						"result":  map[string]any{"turnId": "turn-42"},
					})
				} else {
					_ = enc.Encode(map[string]any{
						"jsonrpc": "2.0",
						"id":      req.ID,
						"error":   map[string]any{"code": -32000, "message": "turn cannot accept steer"},
					})
				}
			}
		}
	}()

	d := &CLIDelegate{
		cfg:   Config{Harness: "codex", InterruptGrace: time.Second},
		procs: make(map[string]*activeProc),
	}
	framesCh := make(chan rpcMessage, 16)
	rpc := &nativeRPC{input: json.NewEncoder(clientW), frames: framesCh}
	go func() {
		defer close(framesCh)
		sc := bufio.NewScanner(clientR)
		for sc.Scan() {
			var m rpcMessage
			if json.Unmarshal(sc.Bytes(), &m) == nil {
				framesCh <- m
			}
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan struct{})
	steerCh := make(chan steerRequest, 4)
	d.procs["run-codex-1"] = &activeProc{
		done: done,
		steer: func(sctx context.Context, directive string) error {
			reply := make(chan error, 1)
			select {
			case steerCh <- steerRequest{directive: directive, reply: reply}:
			case <-done:
				return port.ErrInFlightSteerRejected
			case <-sctx.Done():
				return sctx.Err()
			}
			select {
			case err := <-reply:
				return err
			case <-done:
				return port.ErrInFlightSteerRejected
			case <-sctx.Done():
				return sctx.Err()
			}
		},
	}

	turnErr := make(chan error, 1)
	go func() {
		_, err := rpc.turn(ctx, ctx, "codex", "thread-9", nil, residentTurn{
			id:      "run-codex-1",
			prompt:  "initial task",
			steerCh: steerCh,
		}, nil)
		close(done)
		turnErr <- err
	}()

	<-turnStarted
	if err := d.SteerInFlight(ctx, "run-codex-1", "focus on error path"); err != nil {
		t.Fatalf("expected first SteerInFlight to succeed, got %v", err)
	}
	got := <-steerSeen
	if got.ThreadID != "thread-9" || got.ExpectedTurnID != "turn-42" || len(got.Input) != 1 || got.Input[0]["text"] != "focus on error path" {
		t.Fatalf("unexpected turn/steer params: %+v", got)
	}

	// Second steer simulates server-side rejection -> must return ErrInFlightSteerRejected.
	if err := d.SteerInFlight(ctx, "run-codex-1", "late steer"); !errors.Is(err, port.ErrInFlightSteerRejected) {
		t.Fatalf("expected ErrInFlightSteerRejected on RPC error, got %v", err)
	}
	<-steerSeen

	// Complete the turn cleanly.
	_ = json.NewEncoder(serverW).Encode(map[string]any{
		"jsonrpc": "2.0",
		"method":  "turn/completed",
		"params":  map[string]any{"threadId": "thread-9", "turn": map[string]any{"id": "turn-42", "status": "completed"}},
	})
	close(finishTurn)
	if err := <-turnErr; err != nil {
		t.Fatalf("turn failed: %v", err)
	}

	// Post-completion steer must also fail cleanly with ErrInFlightSteerRejected (never block).
	if err := d.SteerInFlight(ctx, "run-codex-1", "after completion"); !errors.Is(err, port.ErrInFlightSteerRejected) {
		t.Fatalf("expected ErrInFlightSteerRejected after turn done, got %v", err)
	}
}
