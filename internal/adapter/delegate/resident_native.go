package delegate

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// A cancelled turn gets a chance to drain its native interrupt acknowledgement.
// If it cannot, retire the worker before accepting another request on the stream.
func (d *CLIDelegate) nativeTurns(w *consultWorker, exited <-chan struct{}, run func(context.Context, residentTurn) (port.RunOutput, error)) error {
	if w.setRunning != nil {
		w.setRunning(true)
		defer w.setRunning(false)
	}
	if w.setState != nil {
		w.setState("idle")
	}
	for {
		select {
		case <-w.retire:
			return nil
		case <-exited:
			return errors.New("native session server exited")
		case <-w.ctx.Done():
			return w.ctx.Err()
		case t := <-w.turns:
			start := time.Now()
			ctx, cancel := context.WithCancel(t.ctx)
			stopShutdown := context.AfterFunc(w.ctx, cancel)
			done := make(chan struct{})
			ap := &activeProc{cancel: cancel, done: done}
			if strategyFor(d.cfg.Harness).capabilities().protocol != noRPC {
				steerCh := make(chan steerRequest, 4)
				t.steerCh = steerCh
				ap.steer = func(sctx context.Context, directive string) error {
					reply := make(chan error, 1)
					var claimed atomic.Bool
					claim := func() bool { return claimed.CompareAndSwap(false, true) }
					unconfirmed := func() error {
						select {
						case err := <-reply:
							return err
						default:
						}
						if claim() {
							return port.ErrInFlightSteerRejected
						}
						return port.ErrInFlightSteerUnconfirmed
					}
					select {
					case steerCh <- steerRequest{directive: directive, reply: reply, claim: claim}:
					case <-done:
						return port.ErrInFlightSteerRejected
					case <-sctx.Done():
						return sctx.Err()
					}
					select {
					case err := <-reply:
						return err
					case <-done:
						return unconfirmed()
					case <-sctx.Done():
						return unconfirmed()
					}
				}
			}
			d.mu.Lock()
			d.procs[t.id] = ap
			d.mu.Unlock()
			stopWatch := context.AfterFunc(ctx, func() {
				select {
				case <-done:
				case <-time.After(d.cfg.InterruptGrace):
					w.stop()
				}
			})
			unbind := w.peers.server.Bind(ctx)
			if w.refreshOAuth != nil {
				w.refreshOAuth(ctx)
			}
			if w.syncCreds != nil {
				w.syncCreds(w.forceCredSync.Swap(false))
			}
			origOutput := t.output
			t.output = func(line string) {
				if isNativeHarnessAuthFailureText(line) {
					w.forceCredSync.Store(true)
				}
				if origOutput != nil {
					origOutput(line)
				}
			}
			if w.setState != nil {
				w.setState("working")
			}
			out, err := run(ctx, t)
			if (err != nil && isNativeHarnessAuthFailureText(err.Error())) || isNativeHarnessAuthFailureText(out.Text) {
				w.forceCredSync.Store(true)
			}
			if w.setState != nil {
				w.setState("idle")
			}
			unbind()
			if ctx.Err() != nil {
				err = ctx.Err()
			}
			stopWatch()
			stopShutdown()
			d.mu.Lock()
			delete(d.procs, t.id)
			close(done)
			d.mu.Unlock()
			cancel()
			out.ModelFamily = d.ModelFamily()
			out.DurationMS = time.Since(start).Milliseconds()
			t.reply <- turnResult{out, err}
			if err != nil && !errors.Is(err, errHeadlessCommandDenied) && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
				return err
			}
		}
	}
}

func (d *CLIDelegate) serveOpenCodeTurns(w *consultWorker, home, bin, cwd string, spec SandboxSpec, args, env, secrets []string) error {
	return d.nativeTurns(w, w.serverExited, func(ctx context.Context, t residentTurn) (port.RunOutput, error) {
		argv := args
		if id := readPersistedNativeSessionID(home, "opencode"); id != "" {
			var ok bool
			argv, ok = InjectNativeResumeArg("opencode", args, id)
			if !ok {
				return port.RunOutput{}, errors.New("invalid OpenCode session binding")
			}
		}
		argv, err := AppendImageInputArgs("opencode", argv, t.images)
		if err != nil {
			return port.RunOutput{}, err
		}
		exe, argv, err := WrapWithOSSandbox(bin, argv, spec)
		if err != nil {
			return port.RunOutput{}, err
		}
		cmd := exec.CommandContext(ctx, exe, argv...)
		cmd.Dir, cmd.Env = cwd, env
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
		cmd.WaitDelay = d.cfg.InterruptGrace
		cmd.Stdin = strings.NewReader(t.prompt)
		raw := &cappedBuffer{limit: maxDelegateCaptureBytes}
		log := &cappedBuffer{limit: 8192}
		cmd.Stderr = log
		output, err := cmd.StdoutPipe()
		if err != nil {
			return port.RunOutput{}, err
		}
		if err = cmd.Start(); err != nil {
			return port.RunOutput{}, err
		}
		lines := bufio.NewScanner(io.TeeReader(output, raw))
		lines.Buffer(make([]byte, 65536), maxDelegateCaptureBytes)
		strategy := strategyFor("opencode")
		bound := readPersistedNativeSessionID(home, "opencode")
		liveTokens := 0
		var liveCache *port.CacheUsage
		for lines.Scan() {
			line := lines.Text()
			if id := ExtractNativeSessionID("opencode", line); id != "" && id != bound {
				writePersistedNativeSessionID(home, "opencode", id, cwd)
				bound = id
			}
			if strings.Contains(line, `"tokens"`) {
				if _, stepTok := strategy.normalize(line, false); stepTok > 0 {
					liveTokens += stepTok
					if cu := readCacheUsage("opencode", line); cu != nil {
						if liveCache == nil {
							liveCache = &port.CacheUsage{}
						}
						liveCache.InputTokens += cu.InputTokens
						liveCache.ReadTokens += cu.ReadTokens
						liveCache.OutputTokens += cu.OutputTokens
						if cu.LastInputTokens > 0 {
							liveCache.LastInputTokens = cu.LastInputTokens
						}
					}
					port.ReportLiveUsage(ctx, liveTokens, liveCache)
				}
			}
			if text := strategy.parseLine(line); t.output != nil && text != "" {
				t.output(zone.RedactSecrets(text, secrets...) + "\n")
			}
		}
		if lines.Err() != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		err = cmd.Wait()
		if lines.Err() != nil {
			return port.RunOutput{}, lines.Err()
		}
		if err != nil {
			return port.RunOutput{}, fmt.Errorf("opencode run: %w: %s", err, zone.RedactSecrets(log.String(), secrets...))
		}
		result := raw.String()
		if msg := ExtractHarnessErrorMessage("opencode", result); msg != "" {
			return port.RunOutput{}, errors.New(zone.RedactSecrets(msg, secrets...))
		}
		if err := checkCLICompletion("opencode", result); err != nil {
			return port.RunOutput{}, err
		}
		text, tokens := strategy.normalize(result, false)
		return port.RunOutput{Text: zone.RedactSecrets(text, secrets...), TokensUsed: tokens, CacheUsage: readCacheUsage("opencode", result), NeedsUserInput: DetectHarnessUserInputRequest(result), QuestionText: zone.RedactSecrets(harnessQuestionText(result), secrets...)}, nil
	})
}

type rpcMessage struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

type nativeRPC struct {
	login        *openCodexLogin
	loginSecrets []string
	input        *json.Encoder
	frames       <-chan rpcMessage
	next         int
	acpSteering  bool
}

func (r *nativeRPC) send(method string, params any, request bool) (string, error) {
	msg := map[string]any{"jsonrpc": "2.0", "method": method, "params": params}
	id := ""
	if request {
		r.next++
		msg["id"] = r.next
		id = fmt.Sprint(r.next)
	}
	return id, r.input.Encode(msg)
}
func (r *nativeRPC) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id, err := r.send(method, params, true)
	if err != nil {
		return nil, err
	}
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case m, ok := <-r.frames:
			if !ok {
				return nil, io.ErrUnexpectedEOF
			}
			if m.Method != "" {
				if handled, err := r.handleLoginMessage(ctx, m); handled {
					if err != nil {
						return nil, err
					}
					continue
				}
				if len(m.ID) > 0 {
					if err := r.unsupported(m); err != nil {
						return nil, err
					}
				}
				continue
			}
			if string(m.ID) == id {
				if m.Error != nil {
					return nil, fmt.Errorf("%s: %s", method, m.Error.Message)
				}
				return m.Result, nil
			}
		}
	}
}
func (r *nativeRPC) unsupported(m rpcMessage) error {
	return r.input.Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": -32601, "message": "unsupported client request"}})
}

func firstArg(args []string, flag string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			return args[i+1]
		}
	}
	return ""
}

func (d *CLIDelegate) serveRPCTurns(w *consultWorker, cwd, home string, in io.Writer, stdout io.Reader, stderr *cappedBuffer, exited <-chan struct{}, secrets []string) error {
	frames := make(chan rpcMessage, 16)
	pump, stop := context.WithCancel(w.ctx)
	defer stop()
	go func() {
		defer close(frames)
		br := bufio.NewReaderSize(stdout, 64*1024)
		for {
			line, readErr := br.ReadBytes('\n')
			if len(line) > 0 {
				var m rpcMessage
				if json.Unmarshal(line, &m) == nil {
					select {
					case frames <- m:
					case <-pump.Done():
						return
					}
				}
			}
			if readErr != nil {
				return
			}
		}
	}()
	r := &nativeRPC{input: json.NewEncoder(in), frames: frames, login: w.openLogin}
	setup, cancel := context.WithTimeout(w.ctx, 60*time.Second)
	defer cancel()
	binding, _ := loadNativeSessionBinding(home, d.cfg.Harness)
	id := binding.NativeSessionID
	cwdChanged := binding.Cwd != "" && evalOrAbs(binding.Cwd) != evalOrAbs(cwd)
	var err error
	caps := strategyFor(d.cfg.Harness).capabilities()
	if caps.protocol == codexAppServer {
		id, err = r.codexSession(setup, cwd, id, cwdChanged, w.nativeArgs)
	} else {
		id, err = r.acpSession(setup, cwd, id, cwdChanged, w.nativeArgs, &w.peers)
	}
	if err != nil {
		msg := err.Error()
		if stderr != nil && r.login == nil {
			// stdout can close before os/exec finishes copying the Seatbelt diagnostic.
			if caps.protocol == codexAppServer && errors.Is(err, io.ErrUnexpectedEOF) {
				select {
				case <-exited:
				case <-time.After(250 * time.Millisecond):
				}
			}
			if se := d.launchStderr(stderr.String()); se != "" {
				msg += " (" + se + ")"
			}
		}
		return errors.New(zone.RedactSecrets(msg, append(secrets, r.loginSecrets...)...))
	}
	if id == "" {
		return errors.New("native server returned empty session id")
	}
	writePersistedNativeSessionID(home, d.cfg.Harness, id, cwd)
	cancel()
	return d.nativeTurns(w, exited, func(ctx context.Context, t residentTurn) (port.RunOutput, error) {
		var transcript string
		var offset int64
		if caps.transcriptUsage {
			transcript = agyTranscript(home, id)
			if info, e := os.Stat(transcript); e == nil {
				offset = info.Size()
			}
		}
		if r.login != nil {
			if err := r.loginOpen(ctx); err != nil {
				return port.RunOutput{}, err
			}
		}
		out, err := r.turn(ctx, w.ctx, d.cfg.Harness, id, w.nativeArgs, t, append(secrets, r.loginSecrets...))
		if transcript != "" {
			if usage := agyTranscriptUsage(transcript, offset); usage != nil {
				out.CacheUsage = usage
			}
		}
		if err != nil {
			return out, errors.New(zone.RedactSecrets(err.Error(), append(secrets, r.loginSecrets...)...))
		}
		return out, nil
	})
}
func (r *nativeRPC) codexSession(ctx context.Context, cwd, id string, cwdChanged bool, args []string) (string, error) {
	if _, err := r.call(ctx, "initialize", map[string]any{"clientInfo": map[string]string{"name": "nerv", "version": "1"}, "capabilities": map[string]bool{"experimentalApi": true}}); err != nil {
		return "", err
	}
	if _, err := r.send("initialized", map[string]any{}, false); err != nil {
		return "", err
	}
	if r.login != nil {
		if err := r.loginOpen(ctx); err != nil {
			return "", err
		}
	}
	params := map[string]any{"cwd": cwd, "approvalPolicy": "never", "sandbox": firstArg(args, "--sandbox")}
	if model := firstArg(args, "--model"); model != "" {
		params["model"] = model
	}
	method := "thread/start"
	if id != "" {
		method = "thread/resume"
		params["threadId"] = id
	}
	raw, err := r.call(ctx, method, params)
	if r.login != nil && err != nil && !strings.HasPrefix(err.Error(), "thread/resume:") {
		return "", err
	}
	if err != nil && id != "" && (cwdChanged || isCrossWorkspaceResumeErr(err)) {
		delete(params, "threadId")
		raw, err = r.call(ctx, "thread/start", params)
	}
	if err != nil {
		return "", err
	}
	var result struct{ Thread struct{ ID string } }
	err = json.Unmarshal(raw, &result)
	return result.Thread.ID, err
}
func (r *nativeRPC) acpSession(ctx context.Context, cwd, id string, cwdChanged bool, args []string, peers *peerMCP) (string, error) {
	initRaw, err := r.call(ctx, "initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{}})
	if err != nil {
		return "", err
	}
	var initRes struct {
		Meta struct {
			Steering struct {
				Supported bool `json:"supported"`
			} `json:"steering"`
		} `json:"_meta"`
		AgentCapabilities struct {
			Meta struct {
				Steering struct {
					Supported bool `json:"supported"`
				} `json:"steering"`
			} `json:"_meta"`
		} `json:"agentCapabilities"`
	}
	if json.Unmarshal(initRaw, &initRes) == nil && (initRes.Meta.Steering.Supported || initRes.AgentCapabilities.Meta.Steering.Supported) {
		r.acpSteering = true
	}
	params := map[string]any{"cwd": cwd, "mcpServers": []any{}}
	if peers.command != "" {
		params["mcpServers"] = []any{peers.acp()}
	}
	method := "session/new"
	if id != "" {
		method = "session/load"
		params["sessionId"] = id
	}
	raw, err := r.call(ctx, method, params)
	if err != nil && id != "" && (cwdChanged || isCrossWorkspaceResumeErr(err)) {
		delete(params, "sessionId")
		id = ""
		raw, err = r.call(ctx, "session/new", params)
	}
	if err != nil {
		return "", err
	}
	if id == "" {
		var result struct{ SessionID string }
		if err = json.Unmarshal(raw, &result); err != nil {
			return "", err
		}
		id = result.SessionID
	}
	for _, opt := range []struct{ key, flag string }{{"mode", "--agent"}, {"mode", "--mode"}, {"model", "--model"}} {
		if value := firstArg(args, opt.flag); value != "" {
			if opt.key == "mode" && strings.EqualFold(value, "plan") {
				continue
			}
			if opt.flag == "--mode" && value == "auto" {
				value = "accept-edits"
			}
			if _, err = r.call(ctx, "session/set_config_option", map[string]string{"sessionId": id, "configId": opt.key, "value": value}); err != nil {
				return "", err
			}
			if opt.key == "mode" {
				// Best-effort ACP session/set_mode for harnesses (such as OpenCode ACP) that track
				// active agent/mode separately from session/set_config_option across session/load.
				_, _ = r.call(ctx, "session/set_mode", map[string]string{"sessionId": id, "modeId": value})
			}
		}
	}
	return id, nil
}

func isCrossWorkspaceResumeErr(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "not found") ||
		strings.Contains(low, "no such") ||
		strings.Contains(low, "workspace") ||
		strings.Contains(low, "directory") ||
		strings.Contains(low, "unknown session") ||
		strings.Contains(low, "unknown thread")
}

type nativeUpdate struct {
	ThreadID, TurnID, SessionID, Delta string
	Turn                               struct {
		ID, Status string
		Error      *struct{ Message string }
	}
	Item struct {
		ID, Type, Text, Phase, Command, Name, Tool, Server string
		Status, Error, Output                              string
		AggregatedOutput                                   string `json:"aggregated_output"`
		ExitCode                                           *int   `json:"exit_code"`
		ExitCodeCamel                                      *int   `json:"exitCode"`
		DurationMs                                         int    `json:"duration_ms"`
		DurationMsCamel                                    int    `json:"durationMs"`
		Arguments                                          json.RawMessage
	}
	TokenUsage struct {
		Last struct{ TotalTokens, InputTokens, CachedInputTokens, OutputTokens int }
	}
	Questions []struct{ ID, Question string }
	Update    struct {
		SessionUpdate, Title string
		ToolCallID           string `json:"toolCallId"`
		Status               string `json:"status"`
		Content              json.RawMessage
		RawInput             json.RawMessage `json:"rawInput"`
		RawOutput            json.RawMessage `json:"rawOutput"`
		Entries              []struct{ Content, Status string }
	}
	Plan []struct {
		Step   string `json:"step"`
		Status string `json:"status"`
	}
	Options []struct{ OptionID, Kind string }
}

func (r *nativeRPC) turn(ctx, lifetime context.Context, harness, id string, args []string, t residentTurn, secrets []string) (port.RunOutput, error) {
	var out port.RunOutput
	if err := ctx.Err(); err != nil {
		return out, err
	}
	caps := strategyFor(harness).capabilities()
	codex := caps.protocol == codexAppServer
	input := []map[string]string{{"type": "text", "text": t.prompt}}
	method := "session/prompt"
	params := map[string]any{"sessionId": id}
	if codex {
		method = "turn/start"
		params = map[string]any{"threadId": id}
		for _, path := range t.images {
			input = append(input, map[string]string{"type": "localImage", "path": path})
		}
		params["input"] = input
	} else {
		for _, path := range t.images {
			u := url.URL{Scheme: "file", Path: path}
			input = append(input, map[string]string{"type": "resource_link", "uri": u.String(), "name": filepath.Base(path), "mimeType": mime.TypeByExtension(filepath.Ext(path))})
		}
		params["prompt"] = input
	}
	request, err := r.send(method, params, true)
	if err != nil {
		return out, err
	}
	var turnID string
	cancelled := false
	cancelCh := ctx.Done()
	interrupt := func() error {
		if !codex {
			_, err := r.send("session/cancel", map[string]string{"sessionId": id}, false)
			return err
		}
		if turnID != "" {
			_, err := r.send("turn/interrupt", map[string]string{"threadId": id, "turnId": turnID}, true)
			return err
		}
		return nil
	}
	text := &cappedBuffer{limit: maxDelegateCaptureBytes}
	fallbackText := ""
	emit, emitStructuredLine := newNativeStreamEmitter(t.output, secrets)
	type pendingSteer struct {
		reply          chan error
		steeringMethod bool
	}
	pendingSteers := make(map[string]pendingSteer)
	var earlySteers []steerRequest
	sendSteer := func(sr steerRequest) {
		if cancelled {
			sr.reply <- port.ErrInFlightSteerRejected
			return
		}
		if sr.claim != nil && !sr.claim() {
			return
		}
		var steerReqID string
		var sErr error
		useACPSteering := false
		if codex {
			steerReqID, sErr = r.send("turn/steer", map[string]any{
				"threadId":       id,
				"expectedTurnId": turnID,
				"input":          []map[string]string{{"type": "text", "text": sr.directive}},
			}, true)
		} else if caps.protocol == acpWithSteeringExtension {
			// OpenCode ACP rejects concurrent session/prompt requests; use its advertised
			// _session/steering extension to inject into the active session loop safely.
			useACPSteering = true
			steerReqID, sErr = r.send("_session/steering", map[string]any{
				"sessionId": id,
				"prompt":    []map[string]string{{"type": "text", "text": sr.directive}},
			}, true)
		} else {
			steerReqID, sErr = r.send("session/prompt", map[string]any{
				"sessionId": id,
				"prompt":    []map[string]string{{"type": "text", "text": sr.directive}},
			}, true)
		}
		if sErr != nil {
			sr.reply <- fmt.Errorf("%w: %v", port.ErrInFlightSteerUnconfirmed, sErr)
			return
		}
		pendingSteers[steerReqID] = pendingSteer{reply: sr.reply, steeringMethod: useACPSteering}
	}
	defer func() {
		for _, sr := range earlySteers {
			sr.reply <- port.ErrInFlightSteerRejected
		}
		earlySteers = nil
		for idKey, ps := range pendingSteers {
			ps.reply <- port.ErrInFlightSteerUnconfirmed
			delete(pendingSteers, idKey)
		}
		if t.steerCh != nil {
			for {
				select {
				case sr := <-t.steerCh:
					sr.reply <- port.ErrInFlightSteerRejected
				default:
					return
				}
			}
		}
	}()
	for {
		select {
		case <-lifetime.Done():
			return out, lifetime.Err()
		case <-cancelCh:
			cancelled = true
			cancelCh = nil
			for _, sr := range earlySteers {
				sr.reply <- port.ErrInFlightSteerRejected
			}
			earlySteers = nil
			if err := interrupt(); err != nil {
				return out, err
			}
		case sr := <-t.steerCh:
			if caps.protocol == noRPC {
				sr.reply <- port.ErrInFlightSteerUnsupported
				continue
			}
			// OpenCode ACP serializes one session/prompt per session; only allow in-flight
			// steering when the server advertises the _session/steering extension.
			if caps.protocol == acpWithSteeringExtension && !r.acpSteering {
				sr.reply <- port.ErrInFlightSteerUnsupported
				continue
			}
			if cancelled {
				sr.reply <- port.ErrInFlightSteerRejected
				continue
			}
			if codex && turnID == "" {
				earlySteers = append(earlySteers, sr)
				continue
			}
			sendSteer(sr)
		case m, ok := <-r.frames:
			if !ok {
				return out, io.ErrUnexpectedEOF
			}
			if m.Method == "" {
				if ps, ok := pendingSteers[string(m.ID)]; ok {
					delete(pendingSteers, string(m.ID))
					if m.Error != nil {
						ps.reply <- fmt.Errorf("%w: %s", port.ErrInFlightSteerRejected, m.Error.Message)
					} else if ps.steeringMethod {
						ps.reply <- parseOpenCodeSteeringResult(m.Result)
					} else {
						ps.reply <- nil
					}
					continue
				}
				if string(m.ID) != request {
					continue
				}
				if m.Error != nil {
					return out, errors.New(m.Error.Message)
				}
				if !codex {
					var result struct {
						StopReason string
						Usage      *struct{ TotalTokens, InputTokens, OutputTokens, CachedReadTokens, CachedWriteTokens int }
					}
					if err := json.Unmarshal(m.Result, &result); err != nil {
						return out, err
					}
					switch result.StopReason {
					case "end_turn":
					case "cancelled", "canceled":
						return out, context.Canceled
					case "":
						return out, fmt.Errorf("ACP missing stopReason: %w", io.ErrUnexpectedEOF)
					default:
						return out, fmt.Errorf("ACP turn stopped: %s", zone.RedactSecrets(result.StopReason, secrets...))
					}
					if u := result.Usage; u != nil {
						out.TokensUsed = u.TotalTokens
						inTok := u.InputTokens + u.CachedWriteTokens + u.CachedReadTokens
						outTok := u.OutputTokens
						if outTok == 0 && u.TotalTokens > inTok {
							outTok = u.TotalTokens - inTok
						}
						out.CacheUsage = &port.CacheUsage{
							InputTokens:     inTok,
							ReadTokens:      u.CachedReadTokens,
							OutputTokens:    outTok,
							LastInputTokens: inTok,
						}
					}
					finalText := strings.TrimSpace(text.String())
					if finalText == "" {
						finalText = strings.TrimSpace(fallbackText)
					}
					out.Text = zone.RedactSecrets(finalText, secrets...)
					return out, nil
				}
				var started nativeUpdate
				if err := json.Unmarshal(m.Result, &started); err != nil {
					return out, err
				}
				turnID = started.Turn.ID
				if turnID == "" {
					return out, errors.New("turn/start returned no turn id")
				}
				if cancelled {
					if err := interrupt(); err != nil {
						return out, err
					}
				} else if len(earlySteers) > 0 {
					for _, sr := range earlySteers {
						sendSteer(sr)
					}
					earlySteers = nil
				}
				continue
			}
			if handled, err := r.handleLoginMessage(ctx, m); handled {
				if err != nil {
					return out, err
				}
				secrets = append(secrets, r.loginSecrets...)
				emit, emitStructuredLine = newNativeStreamEmitter(t.output, secrets)
				continue
			}
			var ev nativeUpdate
			if err := json.Unmarshal(m.Params, &ev); err != nil {
				return out, err
			}
			if (ev.ThreadID != "" && ev.ThreadID != id) || (ev.SessionID != "" && ev.SessionID != id) {
				if len(m.ID) > 0 {
					if err := r.unsupported(m); err != nil {
						return out, err
					}
				}
				continue
			}
			if turnID != "" && ev.TurnID != "" && ev.TurnID != turnID {
				continue
			}
			switch m.Method {
			case "item/agentMessage/delta":
				emit(ev.Delta)
			case "item/reasoning/summaryTextDelta", "item/reasoning/textDelta":
				if tl := formatThinkingLine(ev.Delta); tl != "" {
					emitStructuredLine(tl)
				}
			case "item/started":
				if itemType := strings.ToLower(strings.TrimSpace(ev.Item.Type)); itemType == "compaction" || itemType == "context_compaction" {
					emitStructuredLine(formatCompactionStart(""))
					continue
				}
				if cmd := formatSingleLineText(ev.Item.Command); cmd != "" {
					if cleanID := cleanToolCallID(ev.Item.ID); cleanID != "" {
						emitStructuredLine(formatToolStartLine("cmd", cleanID, map[string]string{"command": cmd}))
					} else {
						emitStructuredLine("[cmd] " + cmd)
					}
				} else {
					tn := formatSingleLineText(ev.Item.Tool)
					if tn == "" {
						tn = formatSingleLineText(ev.Item.Name)
					}
					if tn != "" {
						if line, ok := formatSubagentToolCall(tn, ev.Item.Arguments); ok {
							emitStructuredLine(line)
							continue
						}
						if srv := formatSingleLineText(ev.Item.Server); srv != "" {
							tn = srv + "/" + tn
						}
						if line := formatToolStartLine(tn, ev.Item.ID, ev.Item.Arguments); line != "" {
							emitStructuredLine(line)
						}
					}
				}
			case "item/completed":
				itemType := strings.ToLower(strings.TrimSpace(ev.Item.Type))
				exitCode := 0
				if ev.Item.ExitCode != nil {
					exitCode = *ev.Item.ExitCode
				} else if ev.Item.ExitCodeCamel != nil {
					exitCode = *ev.Item.ExitCodeCamel
				}
				durMs := ev.Item.DurationMs
				if durMs == 0 {
					durMs = ev.Item.DurationMsCamel
				}
				stLower := strings.ToLower(strings.TrimSpace(ev.Item.Status))
				if itemType == "compaction" || itemType == "context_compaction" {
					emitStructuredLine(formatCompactionDone(0, 0, ""))
				} else if exitCode != 0 || stLower == "failed" || stLower == "error" || strings.TrimSpace(ev.Item.Error) != "" {
					name := strings.TrimSpace(ev.Item.Command)
					if name == "" {
						name = strings.TrimSpace(ev.Item.Tool)
					}
					if name == "" {
						name = strings.TrimSpace(ev.Item.Name)
					}
					if name == "" {
						name = strings.TrimSpace(ev.Item.Type)
					}
					detail := strings.TrimSpace(ev.Item.Error)
					if detail == "" {
						detail = strings.TrimSpace(ev.Item.AggregatedOutput)
					}
					if detail == "" {
						detail = strings.TrimSpace(ev.Item.Output)
					}
					if detail == "" {
						detail = strings.TrimSpace(ev.Item.Text)
					}
					emitStructuredLine(formatToolFailLineWithMeta(name, ev.Item.ID, exitCode, durMs, detail))
				} else if itemType == "reasoning" && strings.TrimSpace(ev.Item.Text) != "" {
					if tl := formatThinkingLine(ev.Item.Text); tl != "" {
						emitStructuredLine(tl)
					}
				} else if ev.Item.Type == "agentMessage" && ev.Item.Text != "" {
					out.Text = zone.RedactSecrets(ev.Item.Text, secrets...)
				} else if cleanID := cleanToolCallID(ev.Item.ID); cleanID != "" && (ev.Item.Command != "" || ev.Item.Tool != "" || ev.Item.Name != "") {
					name := strings.TrimSpace(ev.Item.Tool)
					if name == "" {
						name = strings.TrimSpace(ev.Item.Name)
					}
					if name == "" && ev.Item.Command != "" {
						name = "cmd"
					}
					detail := strings.TrimSpace(ev.Item.AggregatedOutput)
					if detail == "" {
						detail = strings.TrimSpace(ev.Item.Output)
					}
					if line := formatToolDoneLine(name, cleanID, durMs, detail); line != "" {
						emitStructuredLine(line)
					}
				}
			case "thread/compacted", "context/compacted", "thread/contextCompacted":
				emitStructuredLine(formatCompactionDone(0, 0, ""))
			case "thread/compacting", "context/compacting":
				emitStructuredLine(formatCompactionStart(""))
			case "thread/tokenUsage/updated":
				u := ev.TokenUsage.Last
				prevLastIn := 0
				if out.CacheUsage != nil {
					prevLastIn = out.CacheUsage.LastInputTokens
				}
				out.TokensUsed += u.TotalTokens
				if out.CacheUsage == nil {
					out.CacheUsage = &port.CacheUsage{}
				}
				out.CacheUsage.InputTokens += u.InputTokens
				out.CacheUsage.ReadTokens += u.CachedInputTokens
				outTok := u.OutputTokens
				if outTok == 0 && u.TotalTokens > u.InputTokens {
					outTok = u.TotalTokens - u.InputTokens
				}
				out.CacheUsage.OutputTokens += outTok
				if u.InputTokens > 0 {
					out.CacheUsage.LastInputTokens = u.InputTokens
					if line, dropped := detectCompactionDrop(prevLastIn, u.InputTokens); dropped {
						emit(line + "\n")
					}
				}
				port.ReportLiveUsage(ctx, out.TokensUsed, out.CacheUsage)
			case "turn/plan/updated":
				line, _ := json.Marshal(map[string]any{"plan": ev.Plan})
				// Match the native CLI's lower-case Todo field names.
				emit(string(line) + "\n")
			case "turn/completed":
				if ev.Turn.ID != turnID {
					continue
				}
				switch ev.Turn.Status {
				case "completed":
					return out, nil
				case "interrupted":
					return out, context.Canceled
				default:
					if ev.Turn.Error != nil {
						return out, errors.New(ev.Turn.Error.Message)
					}
					return out, fmt.Errorf("Codex turn %s", ev.Turn.Status)
				}
			case "item/tool/requestUserInput":
				out.NeedsUserInput = true
				for _, q := range ev.Questions {
					out.QuestionText += zone.RedactSecrets(q.Question, secrets...) + "\n"
				}
				if err := r.input.Encode(map[string]any{"id": m.ID, "result": map[string]any{"answers": map[string]any{}}}); err != nil {
					return out, err
				}
			case "session/request_permission":
				kind := "reject_once"
				if hasFlagArg(args, "--auto") || firstArg(args, "--mode") == "auto" {
					kind = "allow_once"
				}
				outcome := map[string]string{"outcome": "cancelled"}
				for _, opt := range ev.Options {
					if opt.Kind == kind {
						outcome = map[string]string{"outcome": "selected", "optionId": opt.OptionID}
						break
					}
				}
				if err := r.input.Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{"outcome": outcome}}); err != nil {
					return out, err
				}
			case "session/update":
				switch ev.Update.SessionUpdate {
				case "agent_message_chunk":
					chunk := extractUpdateText(ev.Update.Content)
					text.Write([]byte(chunk))
					emit(chunk)
				case "agent_thought_chunk":
					if tl := formatThinkingLine(extractUpdateText(ev.Update.Content)); tl != "" {
						emitStructuredLine(tl)
					}
				case "tool_call":
					if cur := strings.TrimSpace(text.String()); cur != "" {
						fallbackText = cur
					}
					text = &cappedBuffer{limit: maxDelegateCaptureBytes}
					title := formatSingleLineText(ev.Update.Title)
					if line, ok := formatSubagentToolCall(title, ev.Update.RawInput); ok {
						emitStructuredLine(line)
					} else if line := formatToolStartLine(title, ev.Update.ToolCallID, ev.Update.RawInput); line != "" {
						emitStructuredLine(line)
					}
				case "tool_call_update":
					title := formatSingleLineText(ev.Update.Title)
					stLower := strings.ToLower(strings.TrimSpace(ev.Update.Status))
					outSummary := extractUpdateText(ev.Update.RawOutput)
					if outSummary == "" {
						outSummary = extractUpdateText(ev.Update.Content)
					}
					switch stLower {
					case "completed", "done", "success":
						if line := formatToolDoneLine(title, ev.Update.ToolCallID, 0, outSummary); line != "" {
							emitStructuredLine(line)
						}
					case "failed", "error":
						emitStructuredLine(formatToolFailLineWithMeta(title, ev.Update.ToolCallID, 0, 0, outSummary))
					}
				case "plan":
					rows := make([]map[string]string, 0, len(ev.Update.Entries))
					for _, e := range ev.Update.Entries {
						rows = append(rows, map[string]string{"content": e.Content, "status": e.Status})
					}
					raw, _ := json.Marshal(map[string]any{"todos": rows})
					emitStructuredLine(string(raw))
				case "compaction_started", "compacting", "context_compacting":
					emitStructuredLine(formatCompactionStart(""))
				case "compaction_completed", "compacted", "session_compacted", "context_compacted":
					emitStructuredLine(formatCompactionDone(0, 0, ""))
				}
			default:
				if len(m.ID) > 0 {
					if err := r.unsupported(m); err != nil {
						return out, err
					}
				}
			}
		}
	}
}

// newNativeStreamEmitter returns (emitRaw, emitStructuredLine) so structured markers
// ([tool], [cmd], [thinking], [subagent:*], [compaction:*], {"todos":...}) always begin
// on a fresh line even when immediately preceded by a text delta without a trailing newline.
func newNativeStreamEmitter(output func(string), secrets []string) (func(string), func(string)) {
	endedWithNewline := true
	emit := func(s string) {
		if output != nil && s != "" {
			redacted := zone.RedactSecrets(s, secrets...)
			output(redacted)
			endedWithNewline = strings.HasSuffix(redacted, "\n")
		}
	}
	emitStructuredLine := func(line string) {
		if line == "" {
			return
		}
		if !endedWithNewline {
			emit("\n")
		}
		emit(line + "\n")
	}
	return emit, emitStructuredLine
}

func compactToolArgs(raw json.RawMessage) string {
	return formatToolArgsJSON(raw, defaultToolArgsMaxBytes)
}

func extractUpdateText(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	if strings.HasPrefix(trimmed, "{") {
		var block struct{ Type, Text string }
		if json.Unmarshal(raw, &block) == nil {
			return block.Text
		}
		return ""
	}
	if strings.HasPrefix(trimmed, "[") {
		var blocks []struct{ Type, Text string }
		if json.Unmarshal(raw, &blocks) == nil {
			var b strings.Builder
			for _, bl := range blocks {
				b.WriteString(bl.Text)
			}
			return b.String()
		}
	}
	return ""
}

// parseOpenCodeSteeringResult strictly validates the JSON-RPC result of OpenCode's
// `_session/steering` extension. Only an explicit `{"outcome":"injected"}` counts as
// confirmed delivery; null, empty objects, missing outcomes, or malformed payloads
// return ErrInFlightSteerUnconfirmed so callers mark receipt unconfirmed without
// duplicate re-sending, while explicit non-injected outcomes return ErrInFlightSteerRejected.
func parseOpenCodeSteeringResult(raw json.RawMessage) error {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return fmt.Errorf("%w: empty or null _session/steering result", port.ErrInFlightSteerUnconfirmed)
	}
	var steerRes struct {
		Outcome string `json:"outcome"`
		Reason  string `json:"reason"`
	}
	if err := json.Unmarshal(raw, &steerRes); err != nil {
		return fmt.Errorf("%w: malformed _session/steering result", port.ErrInFlightSteerUnconfirmed)
	}
	outcome := strings.TrimSpace(steerRes.Outcome)
	if outcome == "" {
		return fmt.Errorf("%w: missing _session/steering outcome", port.ErrInFlightSteerUnconfirmed)
	}
	if outcome == "injected" {
		return nil
	}
	reason := outcome
	if r := strings.TrimSpace(steerRes.Reason); r != "" {
		reason += ": " + r
	}
	return fmt.Errorf("%w: %s", port.ErrInFlightSteerRejected, reason)
}
