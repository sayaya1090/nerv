package delegate

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/port"
)

func TestCodexTurnSteerRPC(t *testing.T) {
	t.Parallel()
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

func TestACPSteerInFlightForAgy(t *testing.T) {
	t.Parallel()
	harness := "agy"
	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()
	defer clientR.Close()
	defer serverW.Close()
	defer serverR.Close()
	defer clientW.Close()

	type acpPromptCapture struct {
		SessionID string              `json:"sessionId"`
		Prompt    []map[string]string `json:"prompt"`
	}
	initialSeen := make(chan json.RawMessage, 1)
	steerSeen := make(chan acpPromptCapture, 2)

	go func() {
		sc := bufio.NewScanner(serverR)
		enc := json.NewEncoder(serverW)
		promptCount := 0
		for sc.Scan() {
			var req struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
				Params json.RawMessage `json:"params"`
			}
			if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
				return
			}
			if req.Method == "session/prompt" {
				promptCount++
				var capParams acpPromptCapture
				_ = json.Unmarshal(req.Params, &capParams)
				if promptCount == 1 {
					initialSeen <- req.ID
					continue
				}
				steerSeen <- capParams
				if promptCount == 2 {
					_ = enc.Encode(map[string]any{
						"jsonrpc": "2.0",
						"id":      req.ID,
						"result":  map[string]any{"stopReason": "end_turn"},
					})
				} else {
					_ = enc.Encode(map[string]any{
						"jsonrpc": "2.0",
						"id":      req.ID,
						"error":   map[string]any{"code": -32000, "message": "session busy"},
					})
				}
			}
		}
	}()

	d := &CLIDelegate{
		cfg:   Config{Harness: harness, InterruptGrace: time.Second},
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
	runID := "run-" + harness + "-1"
	d.procs[runID] = &activeProc{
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
		_, err := rpc.turn(ctx, ctx, harness, "sess-acp-1", nil, residentTurn{
			id:      runID,
			prompt:  "initial task",
			steerCh: steerCh,
		}, nil)
		close(done)
		turnErr <- err
	}()

	initialID := <-initialSeen
	if err := d.SteerInFlight(ctx, runID, "진행 상황 알려줘"); err != nil {
		t.Fatalf("%s: expected first SteerInFlight to succeed, got %v", harness, err)
	}
	got := <-steerSeen
	if got.SessionID != "sess-acp-1" || len(got.Prompt) != 1 || got.Prompt[0]["text"] != "진행 상황 알려줘" {
		t.Fatalf("%s: unexpected ACP session/prompt params: %+v", harness, got)
	}

	if err := d.SteerInFlight(ctx, runID, "late chat"); !errors.Is(err, port.ErrInFlightSteerRejected) {
		t.Fatalf("%s: expected ErrInFlightSteerRejected on ACP error, got %v", harness, err)
	}
	<-steerSeen

	_ = json.NewEncoder(serverW).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      initialID,
		"result":  map[string]any{"stopReason": "end_turn"},
	})
	if err := <-turnErr; err != nil {
		t.Fatalf("%s: turn failed: %v", harness, err)
	}
}

func TestConsultPlanToExecuteModeTransitionPromptAndPersistence(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	cwd := t.TempDir()

	writePersistedNativeSessionID(home, "opencode", "oc-sess-1", cwd)
	updatePersistedSessionMode(home, "opencode", true)

	b1, err := loadNativeSessionBinding(home, "opencode")
	if err != nil {
		t.Fatalf("loadNativeSessionBinding after consult: %v", err)
	}
	if b1.LastMode != "consult" {
		t.Fatalf("expected last_mode=consult, got %+v", b1)
	}

	// Updating cwd/session ID must preserve last_mode until an execute turn completes.
	writePersistedNativeSessionID(home, "opencode", "oc-sess-1", cwd)
	b2, err := loadNativeSessionBinding(home, "opencode")
	if err != nil || b2.LastMode != "consult" {
		t.Fatalf("expected writePersistedNativeSessionID to preserve last_mode=consult, got (%+v, %v)", b2, err)
	}

	// Resuming a prior consult (or legacy plan) session into writable execute mode must prepend transition notice.
	got := applyExecutionModeTransitionPrompt("실제 코드 수정 진행해", b2.LastMode, true, false)
	if !strings.Contains(got, "[NERV 실행 모드 전환]") || !strings.Contains(got, "실제 코드 수정 진행해") {
		t.Fatalf("expected execution mode transition banner, got %q", got)
	}
	if legacy := applyExecutionModeTransitionPrompt("실제 코드 수정 진행해", "plan", true, false); !strings.Contains(legacy, "[NERV 실행 모드 전환]") {
		t.Fatalf("expected legacy plan->execute transition banner, got %q", legacy)
	}
	// Consult (readOnly=true), fresh session (resumed=false), or prior execute mode must NOT prepend it.
	if same := applyExecutionModeTransitionPrompt("질문", "consult", true, true); same != "질문" {
		t.Fatalf("readOnly consult should not get execute transition banner: %q", same)
	}
	if same := applyExecutionModeTransitionPrompt("작업", "consult", false, false); same != "작업" {
		t.Fatalf("non-resumed turn should not get transition banner: %q", same)
	}
	if same := applyExecutionModeTransitionPrompt("후속", "execute", true, false); same != "후속" {
		t.Fatalf("execute->execute turn should not get transition banner: %q", same)
	}

	// After execute turn finishes, last_mode updates to "execute".
	updatePersistedSessionMode(home, "opencode", false)
	b3, err := loadNativeSessionBinding(home, "opencode")
	if err != nil || b3.LastMode != "execute" {
		t.Fatalf("expected last_mode=execute after execute turn, got (%+v, %v)", b3, err)
	}
}

func TestOpenCodeACPSteerInFlightExtensionAndFallback(t *testing.T) {
	t.Parallel()
	t.Run("supported_uses_session_steering_never_second_prompt", func(t *testing.T) {
		clientR, serverW := io.Pipe()
		serverR, clientW := io.Pipe()
		defer clientR.Close()
		defer serverW.Close()
		defer serverR.Close()
		defer clientW.Close()

		type acpSteerCapture struct {
			Method    string
			SessionID string              `json:"sessionId"`
			Prompt    []map[string]string `json:"prompt"`
		}
		initialSeen := make(chan json.RawMessage, 1)
		steerSeen := make(chan acpSteerCapture, 4)
		extraPromptErr := make(chan error, 1)

		go func() {
			sc := bufio.NewScanner(serverR)
			enc := json.NewEncoder(serverW)
			promptCount := 0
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
				case "initialize":
					_ = enc.Encode(map[string]any{
						"jsonrpc": "2.0",
						"id":      req.ID,
						"result": map[string]any{
							"protocolVersion": 1,
							"_meta":           map[string]any{"steering": map[string]any{"supported": true}},
						},
					})
				case "session/new":
					_ = enc.Encode(map[string]any{
						"jsonrpc": "2.0",
						"id":      req.ID,
						"result":  map[string]any{"sessionId": "sess-oc-1"},
					})
				case "session/prompt":
					promptCount++
					if promptCount == 1 {
						initialSeen <- req.ID
					} else {
						extraPromptErr <- errors.New("unexpected second session/prompt sent to opencode")
					}
				case "_session/steering":
					steerCount++
					var capParams acpSteerCapture
					_ = json.Unmarshal(req.Params, &capParams)
					capParams.Method = req.Method
					steerSeen <- capParams
					switch steerCount {
					case 1:
						_ = enc.Encode(map[string]any{
							"jsonrpc": "2.0",
							"id":      req.ID,
							"result":  map[string]any{"outcome": "injected"},
						})
					case 2:
						_ = enc.Encode(map[string]any{
							"jsonrpc": "2.0",
							"id":      req.ID,
							"result":  map[string]any{"outcome": "promptRequired", "reason": "noRunningTurn"},
						})
					default:
						_ = enc.Encode(map[string]any{
							"jsonrpc": "2.0",
							"id":      req.ID,
							"error":   map[string]any{"code": -32000, "message": "steering failed"},
						})
					}
				}
			}
		}()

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
		sessID, err := rpc.acpSession(ctx, t.TempDir(), "", false, nil, &peerMCP{})
		if err != nil || sessID != "sess-oc-1" || !rpc.acpSteering {
			t.Fatalf("acpSession failed: sess=%q acpSteering=%v err=%v", sessID, rpc.acpSteering, err)
		}

		d := &CLIDelegate{
			cfg:   Config{Harness: "opencode", InterruptGrace: time.Second},
			procs: make(map[string]*activeProc),
		}
		done := make(chan struct{})
		steerCh := make(chan steerRequest, 4)
		runID := "run-opencode-steer-1"
		d.procs[runID] = &activeProc{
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
			_, err := rpc.turn(ctx, ctx, "opencode", sessID, nil, residentTurn{
				id:      runID,
				prompt:  "initial task",
				steerCh: steerCh,
			}, nil)
			close(done)
			turnErr <- err
		}()

		initialID := <-initialSeen
		if err := d.SteerInFlight(ctx, runID, "check edge cases"); err != nil {
			t.Fatalf("expected _session/steering injected to succeed, got %v", err)
		}
		got := <-steerSeen
		if got.Method != "_session/steering" || got.SessionID != "sess-oc-1" || len(got.Prompt) != 1 || got.Prompt[0]["text"] != "check edge cases" {
			t.Fatalf("unexpected _session/steering params: %+v", got)
		}

		if err := d.SteerInFlight(ctx, runID, "too late"); !errors.Is(err, port.ErrInFlightSteerRejected) {
			t.Fatalf("expected ErrInFlightSteerRejected on promptRequired outcome, got %v", err)
		}
		<-steerSeen

		if err := d.SteerInFlight(ctx, runID, "error path"); !errors.Is(err, port.ErrInFlightSteerRejected) {
			t.Fatalf("expected ErrInFlightSteerRejected on RPC error, got %v", err)
		}
		<-steerSeen

		select {
		case err := <-extraPromptErr:
			t.Fatal(err)
		default:
		}

		_ = json.NewEncoder(serverW).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      initialID,
			"result":  map[string]any{"stopReason": "end_turn"},
		})
		if err := <-turnErr; err != nil {
			t.Fatalf("turn failed: %v", err)
		}
	})

	t.Run("unsupported_falls_back_to_ErrInFlightSteerUnsupported", func(t *testing.T) {
		clientR, serverW := io.Pipe()
		serverR, clientW := io.Pipe()
		defer clientR.Close()
		defer serverW.Close()
		defer serverR.Close()
		defer clientW.Close()

		initialSeen := make(chan json.RawMessage, 1)
		unexpectedReq := make(chan string, 2)

		go func() {
			sc := bufio.NewScanner(serverR)
			promptCount := 0
			for sc.Scan() {
				var req struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
				}
				if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
					return
				}
				if req.Method == "session/prompt" {
					promptCount++
					if promptCount == 1 {
						initialSeen <- req.ID
						continue
					}
				}
				unexpectedReq <- req.Method
			}
		}()

		framesCh := make(chan rpcMessage, 16)
		rpc := &nativeRPC{input: json.NewEncoder(clientW), frames: framesCh} // acpSteering == false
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

		d := &CLIDelegate{
			cfg:   Config{Harness: "opencode", InterruptGrace: time.Second},
			procs: make(map[string]*activeProc),
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		done := make(chan struct{})
		steerCh := make(chan steerRequest, 4)
		runID := "run-opencode-fallback-1"
		d.procs[runID] = &activeProc{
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
			_, err := rpc.turn(ctx, ctx, "opencode", "sess-oc-old", nil, residentTurn{
				id:      runID,
				prompt:  "initial task",
				steerCh: steerCh,
			}, nil)
			close(done)
			turnErr <- err
		}()

		initialID := <-initialSeen
		if err := d.SteerInFlight(ctx, runID, "should fallback"); !errors.Is(err, port.ErrInFlightSteerUnsupported) {
			t.Fatalf("expected ErrInFlightSteerUnsupported when opencode steering unsupported, got %v", err)
		}
		select {
		case m := <-unexpectedReq:
			t.Fatalf("unexpected RPC method %q sent when opencode steering unsupported", m)
		default:
		}

		_ = json.NewEncoder(serverW).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      initialID,
			"result":  map[string]any{"stopReason": "end_turn"},
		})
		if err := <-turnErr; err != nil {
			t.Fatalf("turn failed: %v", err)
		}
	})

	t.Run("unconfirmed_on_null_empty_or_malformed_result", func(t *testing.T) {
		clientR, serverW := io.Pipe()
		serverR, clientW := io.Pipe()
		defer clientR.Close()
		defer serverW.Close()
		defer serverR.Close()
		defer clientW.Close()

		type steerCase struct {
			name    string
			result  any
			wantErr error
		}
		cases := []steerCase{
			{name: "null_result", result: nil, wantErr: port.ErrInFlightSteerUnconfirmed},
			{name: "empty_object", result: map[string]any{}, wantErr: port.ErrInFlightSteerUnconfirmed},
			{name: "empty_outcome", result: map[string]any{"outcome": ""}, wantErr: port.ErrInFlightSteerUnconfirmed},
			{name: "string_result", result: "injected", wantErr: port.ErrInFlightSteerUnconfirmed},
			{name: "array_result", result: []string{"injected"}, wantErr: port.ErrInFlightSteerUnconfirmed},
			{name: "non_string_outcome", result: map[string]any{"outcome": 123}, wantErr: port.ErrInFlightSteerUnconfirmed},
			{name: "explicit_rejected", result: map[string]any{"outcome": "promptRequired", "reason": "noRunningTurn"}, wantErr: port.ErrInFlightSteerRejected},
			{name: "explicit_injected", result: map[string]any{"outcome": "injected"}, wantErr: nil},
		}

		initialSeen := make(chan json.RawMessage, 1)
		go func() {
			sc := bufio.NewScanner(serverR)
			enc := json.NewEncoder(serverW)
			idx := 0
			for sc.Scan() {
				var req struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
				}
				if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
					return
				}
				switch req.Method {
				case "initialize":
					_ = enc.Encode(map[string]any{
						"jsonrpc": "2.0",
						"id":      req.ID,
						"result": map[string]any{
							"protocolVersion": 1,
							"_meta":           map[string]any{"steering": map[string]any{"supported": true}},
						},
					})
				case "session/new":
					_ = enc.Encode(map[string]any{
						"jsonrpc": "2.0",
						"id":      req.ID,
						"result":  map[string]any{"sessionId": "sess-oc-strict"},
					})
				case "session/prompt":
					initialSeen <- req.ID
				case "_session/steering":
					res := cases[idx].result
					idx++
					_ = enc.Encode(map[string]any{
						"jsonrpc": "2.0",
						"id":      req.ID,
						"result":  res,
					})
				}
			}
		}()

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
		sessID, err := rpc.acpSession(ctx, t.TempDir(), "", false, nil, &peerMCP{})
		if err != nil || sessID != "sess-oc-strict" || !rpc.acpSteering {
			t.Fatalf("acpSession failed: sess=%q acpSteering=%v err=%v", sessID, rpc.acpSteering, err)
		}

		d := &CLIDelegate{
			cfg:   Config{Harness: "opencode", InterruptGrace: time.Second},
			procs: make(map[string]*activeProc),
		}
		done := make(chan struct{})
		steerCh := make(chan steerRequest, 16)
		runID := "run-opencode-strict-1"
		d.procs[runID] = &activeProc{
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
			_, err := rpc.turn(ctx, ctx, "opencode", sessID, nil, residentTurn{
				id:      runID,
				prompt:  "initial task",
				steerCh: steerCh,
			}, nil)
			close(done)
			turnErr <- err
		}()

		initialID := <-initialSeen
		for _, tc := range cases {
			err := d.SteerInFlight(ctx, runID, tc.name)
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("%s: expected nil error, got %v", tc.name, err)
				}
			} else if !errors.Is(err, tc.wantErr) {
				t.Fatalf("%s: expected %v, got %v", tc.name, tc.wantErr, err)
			}
		}

		_ = json.NewEncoder(serverW).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      initialID,
			"result":  map[string]any{"stopReason": "end_turn"},
		})
		if err := <-turnErr; err != nil {
			t.Fatalf("turn failed: %v", err)
		}
	})
}
