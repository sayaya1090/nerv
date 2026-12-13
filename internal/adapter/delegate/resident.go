package delegate

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type steerRequest struct {
	claim     func() bool
	directive string
	reply     chan error
}

type residentTurn struct {
	images     []string
	question   port.NativeQuestionHandler
	ctx        context.Context
	id, prompt string
	output     func(string)
	reply      chan turnResult
	steerCh    chan steerRequest
}
type turnResult struct {
	out port.RunOutput
	err error
}
type consultWorker struct {
	peers        peerMCP
	retire       chan struct{}
	serverExited <-chan struct{}
	nativeArgs   []string
	writeSession bool
	setRunning   func(bool)
	setState     func(string)
	ctx          context.Context
	stop         context.CancelFunc
	signature    [32]byte
	startedAt    time.Time
	turns        chan residentTurn
	done         chan struct{}
	err          error // published by closing done after process cleanup
}

func (d *CLIDelegate) consultResident(ctx context.Context, home string, signature [32]byte, turn residentTurn, rotateOAuth bool, start func(*consultWorker) error) (port.RunOutput, error) {
	turn.ctx = ctx
	turn.reply = make(chan turnResult, 1)
	for {
		if err := ctx.Err(); err != nil {
			return port.RunOutput{}, err
		}
		if err := d.cfg.WorkerContext.Err(); err != nil {
			return port.RunOutput{}, err
		}
		d.mu.Lock()
		w := d.workers[home]
		if w == nil {
			lifetime, stop := context.WithCancel(d.cfg.WorkerContext)
			w = &consultWorker{ctx: lifetime, stop: stop, signature: signature, startedAt: time.Now(), retire: make(chan struct{}), turns: make(chan residentTurn), done: make(chan struct{})}
			d.workers[home] = w
			go func() {
				w.err = start(w)
				w.stop()
				d.mu.Lock()
				delete(d.workers, home)
				close(w.done)
				d.mu.Unlock()
			}()
		}
		d.mu.Unlock()
		oauthStale := rotateOAuth && !w.startedAt.IsZero() && time.Since(w.startedAt) > 30*time.Minute
		if w.signature != signature || oauthStale {
			select {
			case w.retire <- struct{}{}:
			case <-w.done:
				continue
			case <-ctx.Done():
				return port.RunOutput{}, ctx.Err()
			}
			select {
			case <-w.done:
				continue
			case <-ctx.Done():
				return port.RunOutput{}, ctx.Err()
			}
		}
		select {
		case w.turns <- turn:
			// The worker owns cancellation and will never replay a submitted turn.
			r := <-turn.reply
			if (d.cfg.Harness == "agy" || rotateOAuth) && isAntigravityAuthFailure(r.err, r.out.Text) {
				w.stop()
			}
			return r.out, r.err
		case <-ctx.Done():
			return port.RunOutput{}, ctx.Err()
		case <-w.done:
			if w.err != nil {
				return port.RunOutput{}, w.err
			}
		}
	}
}

func isAntigravityAuthFailure(err error, text string) bool {
	check := func(s string) bool {
		low := strings.ToLower(s)
		return strings.Contains(low, "oauth2: token expired") ||
			strings.Contains(low, "agy did not take the message") ||
			strings.Contains(low, "not logged in") ||
			strings.Contains(low, "authentication required")
	}
	return (err != nil && check(err.Error())) || check(text)
}

func (d *CLIDelegate) CloseWorkers() {
	d.mu.Lock()
	pending := make([]*consultWorker, 0, len(d.workers))
	for _, w := range d.workers {
		w.stop()
		pending = append(pending, w)
	}
	d.mu.Unlock()
	for _, w := range pending {
		<-w.done
	}
}

func (c *consultOnlyDelegate) CloseWorkers() {
	if closer, ok := c.inner.(interface{ CloseWorkers() }); ok {
		closer.CloseWorkers()
	}
}

func residentArgs(harness string, argv []string) []string {
	out := make([]string, 0, len(argv)+5)
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		if harness == "magi" && (a == "-p" || a == "-output" || a == "-session") {
			i++
			continue
		}
		if a == "--verbose" && harness == "claude" {
			continue
		}
		if a == "--output-format" {
			i++
			continue
		}
		out = append(out, a)
	}
	switch harness {
	case "magi":
		return append(out, "-daemon", "-client-owned", "-no-update-check")
	default:
		return append(out, "--input-format", "stream-json", "--output-format", "stream-json", "--verbose")
	}
}

func (d *CLIDelegate) serveResident(w *consultWorker, cmd *exec.Cmd, socketDir, home string, secrets []string) error {
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer in.Close()
	reader, writer, err := os.Pipe()
	if err != nil {
		return err
	}
	defer reader.Close()
	cmd.Stdout = writer
	stderr := &cappedBuffer{limit: 8192}
	cmd.Stderr = stderr
	if d.cfg.Harness == "magi" {
		cmd.Stdout = io.Discard
	}
	err = cmd.Start()
	writer.Close()
	if err != nil {
		return err
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	kill := func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	stopWatch := context.AfterFunc(w.ctx, kill)
	// Close the owner pipe as well as reaping the process group, including provider plugins.
	defer func() {
		stopWatch()
		in.Close()
		select {
		case <-exited:
		case <-time.After(500 * time.Millisecond):
			kill()
			<-exited
		}
	}()
	if d.cfg.Harness == "codex" || d.cfg.Harness == "opencode" || d.cfg.Harness == "agy" {
		return d.serveRPCTurns(w, cmd.Dir, home, in, reader, stderr, exited, secrets)
	}
	stream := bufio.NewScanner(reader)
	stream.Buffer(make([]byte, 65536), maxDelegateCaptureBytes)
	var daemon magiConversation
	if d.cfg.Harness == "magi" {
		daemon, err = openMagiConversation(w.ctx, socketDir, readPersistedNativeSessionIDForCwd(home, "magi", cmd.Dir), exited)
		if err != nil {
			select {
			case <-exited:
				return fmt.Errorf("magi daemon startup: %w (%s)", err, zone.RedactSecrets(stderr.String(), secrets...))
			default:
				return err
			}
		}
		defer daemon.close()
		stopRead := context.AfterFunc(w.ctx, daemon.close)
		defer stopRead()
	}
	return d.nativeTurns(w, exited, func(ctx context.Context, t residentTurn) (port.RunOutput, error) {
		var err error
		onSubmitted := func() func() {
			finished := make(chan struct{})
			stop := context.AfterFunc(ctx, func() {
				defer close(finished)
				if d.cfg.Harness == "magi" {
					request, cancel := context.WithTimeout(w.ctx, d.cfg.InterruptGrace)
					defer cancel()
					_ = daemon.call(request, "interrupt", "")
				} else {
					_ = json.NewEncoder(in).Encode(map[string]any{"type": "control_request", "request_id": t.id, "request": map[string]string{"subtype": "interrupt"}})
				}
			})
			return func() {
				if !stop() {
					<-finished
				}
			}
		}
		var transcripts *claudeTranscriptWindow
		if d.cfg.Harness == "magi" {
			transcripts = startClaudeTranscriptWindow(home)
			if transcripts != nil {
				defer transcripts.home.Close()
			}
		}
		emitted := false
		type claudeStepUsage struct {
			total int
			in    int
			read  int
			out   int
		}
		claudeByMsg := map[string]claudeStepUsage{}
		claudeSeq := 0
		lastClaudeStepIn := 0
		var measured port.RunOutput
		report := func(tokens int, cache *port.CacheUsage) {
			if tokens <= 0 {
				return
			}
			measured.TokensUsed = tokens
			measured.CacheUsage = cache
			port.ReportLiveUsage(ctx, tokens, cache)
		}
		var magiSteps port.CacheUsage
		allStepCacheKnown := true
		emit := func(line string) {
			if d.cfg.Harness == "magi" && strings.Contains(line, `"usage"`) {
				var ev struct {
					Type string
					Data struct {
						Usage struct {
							In, Out, Cached int
							CacheReported   bool
						}
					}
				}
				if json.Unmarshal([]byte(line), &ev) == nil {
					u := ev.Data.Usage
					switch ev.Type {
					case "step.finished":
						magiSteps.InputTokens += u.In
						magiSteps.OutputTokens += u.Out
						magiSteps.ReadTokens += u.Cached
						magiSteps.LastInputTokens = u.In
						allStepCacheKnown = allStepCacheKnown && (u.CacheReported || u.Cached > 0)
						var cache *port.CacheUsage
						if allStepCacheKnown {
							copy := magiSteps
							cache = &copy
						}
						report(magiSteps.InputTokens+magiSteps.OutputTokens, cache)
					case "usage.updated", "turn.usage", "turn.finished":
						var cache *port.CacheUsage
						if u.CacheReported {
							cache = &port.CacheUsage{InputTokens: u.In, OutputTokens: u.Out, ReadTokens: u.Cached, LastInputTokens: firstPositiveInt(magiSteps.LastInputTokens, u.In)}
						}
						report(u.In+u.Out, cache)
					}
				}
			}
			if d.cfg.Harness == "claude" && strings.Contains(line, `"usage"`) {
				var ev struct {
					Type    string `json:"type"`
					Message struct {
						ID    string `json:"id"`
						Usage struct {
							InputTokens              int `json:"input_tokens"`
							CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
							CacheReadInputTokens     int `json:"cache_read_input_tokens"`
							OutputTokens             int `json:"output_tokens"`
						} `json:"usage"`
					} `json:"message"`
					Usage struct {
						InputTokens              int `json:"input_tokens"`
						CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
						CacheReadInputTokens     int `json:"cache_read_input_tokens"`
						OutputTokens             int `json:"output_tokens"`
					} `json:"usage"`
				}
				if json.Unmarshal([]byte(line), &ev) == nil {
					switch ev.Type {
					case "assistant":
						u := ev.Message.Usage
						stepIn := u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens
						tot := stepIn + u.OutputTokens
						if tot > 0 {
							key := ev.Message.ID
							if key == "" {
								claudeSeq++
								key = fmt.Sprintf("anon-%d", claudeSeq)
							}
							claudeByMsg[key] = claudeStepUsage{
								total: tot,
								in:    stepIn,
								read:  u.CacheReadInputTokens,
								out:   u.OutputTokens,
							}
							if stepIn > 0 {
								lastClaudeStepIn = stepIn
							}
							var sumTot, sumIn, sumRead, sumOut int
							for _, s := range claudeByMsg {
								sumTot += s.total
								sumIn += s.in
								sumRead += s.read
								sumOut += s.out
							}
							var cu *port.CacheUsage
							if sumIn > 0 {
								cu = &port.CacheUsage{
									InputTokens:     sumIn,
									ReadTokens:      sumRead,
									OutputTokens:    sumOut,
									LastInputTokens: lastClaudeStepIn,
								}
							}
							report(sumTot, cu)
						}
					case "result":
						u := ev.Usage
						in := u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens
						tot := in + u.OutputTokens
						if tot > 0 {
							var cu *port.CacheUsage
							if in > 0 {
								lastIn := lastClaudeStepIn
								if lastIn == 0 {
									lastIn = in
								}
								cu = &port.CacheUsage{
									InputTokens:     in,
									ReadTokens:      u.CacheReadInputTokens,
									OutputTokens:    u.OutputTokens,
									LastInputTokens: lastIn,
								}
							}
							report(tot, cu)
						}
					}
				}
			}
			if t.output != nil {
				if normalized := normalizeAgentStreamLine(line); normalized != "" {
					t.output(zone.RedactSecrets(normalized, secrets...) + "\n")
					emitted = true
				}
			}
		}
		var raw, native string
		var needsInput bool
		var handledLiveQuestion bool
		var questionText string
		if d.cfg.Harness == "magi" {
			raw, native, needsInput, handledLiveQuestion, err = daemon.turn(ctx, t.prompt, w.writeSession, emit, t.question, &questionText, onSubmitted)
		} else {
			raw, native, needsInput, err = claudeTurn(in, stream, t.prompt, emit, &questionText, onSubmitted)
		}
		out := measured
		if err == nil {
			if native != "" && !(d.cfg.Harness == "magi" && daemon.detachedWorkspace) {
				writePersistedNativeSessionID(home, d.cfg.Harness, native, cmd.Dir)
			}
			text, tokens := NormalizeHarnessOutput(d.cfg.Harness, raw, false)
			out.Text = text
			if tokens > 0 {
				out.TokensUsed = tokens
			}
			if cache := readCacheUsage(d.cfg.Harness, raw); cache != nil && (cache.InputTokens > 0 || out.CacheUsage == nil) {
				out.CacheUsage = cache
			}
			if d.cfg.Harness == "claude" && out.CacheUsage != nil && lastClaudeStepIn > 0 {
				out.CacheUsage.LastInputTokens = lastClaudeStepIn
			}
			if questionText == "" {
				questionText = harnessQuestionText(raw)
			}
			out.QuestionText = zone.RedactSecrets(questionText, secrets...)
			out.NeedsUserInput = needsInput || (!handledLiveQuestion && DetectHarnessUserInputRequest(raw))
			out.Text = zone.RedactSecrets(out.Text, secrets...)
			if msg := ExtractHarnessErrorMessage(d.cfg.Harness, raw); msg != "" && out.Text == "" {
				if msg == errHeadlessCommandDenied.Error() {
					err = errHeadlessCommandDenied
				} else {
					err = errors.New(msg)
				}
			}
			if out.Text == "" && err == nil && !out.NeedsUserInput {
				err = errors.New("worker returned an empty response")
			}
			if !emitted && t.output != nil && out.Text != "" {
				t.output(out.Text)
			}
		}
		if transcripts != nil && (err != nil || out.TokensUsed == 0) {
			if tokens, cache := transcripts.usage(); tokens > 0 && tokens >= out.TokensUsed {
				out.TokensUsed, out.CacheUsage = tokens, cache
				port.ReportLiveUsage(ctx, tokens, cache)
			}
		}
		if t.ctx.Err() != nil {
			err = t.ctx.Err()
		} else if err != nil && !errors.Is(err, errHeadlessCommandDenied) {
			err = errors.New(zone.RedactSecrets(err.Error(), secrets...))
		}
		return out, err
	})
}

func claudeTurn(in io.Writer, stream *bufio.Scanner, prompt string, emit func(string), questionText *string, onSubmitted func() func()) (string, string, bool, error) {
	if err := json.NewEncoder(in).Encode(map[string]any{"type": "user", "message": map[string]string{"role": "user", "content": prompt}}); err != nil {
		return "", "", false, err
	}
	if onSubmitted != nil {
		defer onSubmitted()()
	}
	needsInput := false
	for stream.Scan() {
		rawLine := stream.Bytes()
		if frameRequestsUserInput(rawLine) {
			if q := harnessQuestionText(string(rawLine)); q != "" {
				*questionText = q
			}
			needsInput = true
		}
		var frame struct {
			Type      string          `json:"type"`
			Result    json.RawMessage `json:"result"`
			SessionID string          `json:"session_id"`
			IsError   bool            `json:"is_error"`
		}
		if err := json.Unmarshal(rawLine, &frame); err != nil {
			return "", "", needsInput, err
		}
		if frame.Type == "assistant" {
			emit(stream.Text())
		}
		if frame.Type == "result" {
			if frame.IsError {
				emit(stream.Text())
				return "", "", needsInput, fmt.Errorf("claude: %s", frame.Result)
			}
			return stream.Text(), frame.SessionID, needsInput, nil
		}
	}
	if err := stream.Err(); err != nil {
		return "", "", needsInput, err
	}
	return "", "", needsInput, io.ErrUnexpectedEOF
}
