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
	"path/filepath"
	"strings"
	"sync/atomic"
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
	openLogin         *openCodexLogin
	seatID, sessionID string
	zone              zone.Zone
	peers             peerMCP
	retire            chan struct{}
	serverExited      <-chan struct{}
	nativeArgs        []string
	writeSession      bool
	setRunning        func(bool)
	setState          func(string)
	syncCreds         func(force bool)
	forceCredSync     atomic.Bool
	refreshOAuth      func(context.Context)
	ctx               context.Context
	stop              context.CancelFunc
	signature         [32]byte
	startedAt         time.Time
	turns             chan residentTurn
	done              chan struct{}
	err               error // published by closing done after process cleanup
}

func (d *CLIDelegate) consultResident(ctx context.Context, home string, signature [32]byte, turn residentTurn, rotateOAuth bool, start func(*consultWorker) error) (port.RunOutput, error) {
	turn.ctx = ctx
	turn.reply = make(chan turnResult, 1)
	retriedAuth := false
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
			if (d.cfg.Harness == "agy" || rotateOAuth) && isAntigravityAuthFailure(r.err) {
				w.stop()
				if !retriedAuth && ctx.Err() == nil && d.cfg.WorkerContext.Err() == nil && strings.TrimSpace(r.out.Text) == "" {
					retriedAuth = true
					select {
					case <-w.done:
						turn.reply = make(chan turnResult, 1)
						continue
					case <-ctx.Done():
						return port.RunOutput{}, ctx.Err()
					}
				}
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

func isAntigravityAuthFailure(err error) bool {
	if err == nil {
		return false
	}
	return isNativeHarnessAuthFailureText(err.Error())
}

// isNativeHarnessAuthFailureText detects authentication expiry/login errors emitted either as
// a worker error or inside streamed sub-process output (e.g., Magi council members printing
// "Not logged in · Please run /login").
func isNativeHarnessAuthFailureText(s string) bool {
	if strings.TrimSpace(s) == "" {
		return false
	}
	low := strings.ToLower(s)
	return strings.Contains(low, "oauth2: token expired") ||
		strings.Contains(low, "not logged in") ||
		strings.Contains(low, "please run /login") ||
		strings.Contains(low, "please log back in") ||
		strings.Contains(low, "authentication required") ||
		strings.Contains(low, "authentication expired") ||
		strings.Contains(low, "token has expired") ||
		strings.Contains(low, "invalid_grant")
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

// CloseWorkersForHome stops and waits for any resident worker bound to targetHome
// (or a subdirectory of targetHome), returning the number of stopped workers.
func (d *CLIDelegate) CloseWorkersForHome(targetHome string) int {
	cleanTarget := filepath.Clean(strings.TrimSpace(targetHome))
	if cleanTarget == "" || cleanTarget == "." {
		return 0
	}
	prefix := cleanTarget + string(filepath.Separator)
	d.mu.Lock()
	var pending []*consultWorker
	for h, w := range d.workers {
		cleanH := filepath.Clean(h)
		if cleanH == cleanTarget || strings.HasPrefix(cleanH, prefix) {
			w.stop()
			pending = append(pending, w)
		}
	}
	d.mu.Unlock()
	for _, w := range pending {
		<-w.done
	}
	return len(pending)
}

// ResetOAuthCache clears cached short-lived OAuth credentials and denial cooldowns
// so the next turn re-stages fresh credentials from the host keychain.
func (d *CLIDelegate) ResetOAuthCache() {
	ResetAntigravityOAuthCache()
}

func (c *consultOnlyDelegate) CloseWorkers() {
	if closer, ok := c.inner.(interface{ CloseWorkers() }); ok {
		closer.CloseWorkers()
	}
}

func (c *consultOnlyDelegate) CloseWorkersForHome(targetHome string) int {
	if closer, ok := c.inner.(interface{ CloseWorkersForHome(string) int }); ok {
		return closer.CloseWorkersForHome(targetHome)
	}
	return 0
}

func (c *consultOnlyDelegate) ResetOAuthCache() {
	if resetter, ok := c.inner.(interface{ ResetOAuthCache() }); ok {
		resetter.ResetOAuthCache()
	}
}

func (codexStrategy) residentArgs(_ []string, _ bool) []string {
	return []string{"app-server", "--listen", "stdio://"}
}

func (agyStrategy) residentArgs(argv []string, _ bool) []string {
	if hasFlagArg(argv, "--sandbox") {
		return []string{"acp", "--sandbox"}
	}
	return []string{"acp"}
}

func (openCodeStrategy) residentArgs(argv []string, darwinSandbox bool) []string {
	if darwinSandbox {
		return argv
	}
	return []string{"acp"}
}

func (baseStrategy) residentArgs(argv []string, _ bool) []string {
	return streamJSONArgs(argv, false)
}

func (claudeStrategy) residentArgs(argv []string, _ bool) []string {
	return streamJSONArgs(argv, true)
}

func streamJSONArgs(argv []string, stripVerbose bool) []string {
	out := make([]string, 0, len(argv)+5)
	for i := 0; i < len(argv); i++ {
		if argv[i] == "--output-format" {
			i++
			continue
		}
		if stripVerbose && argv[i] == "--verbose" {
			continue
		}
		out = append(out, argv[i])
	}
	return append(out, "--input-format", "stream-json", "--output-format", "stream-json", "--verbose")
}

func (magiStrategy) residentArgs(argv []string, _ bool) []string {
	out := make([]string, 0, len(argv)+3)
	for i := 0; i < len(argv); i++ {
		switch argv[i] {
		case "-p", "-output", "-session", "--output-format":
			i++
		default:
			out = append(out, argv[i])
		}
	}
	return append(out, "-daemon", "-client-owned", "-no-update-check")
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
		// Session relocation and stale-copy cleanup already ran under .nerv-worker.lock before
		// cmd.Start() in runProcessInternal; read the bound ID without mutating files while
		// the newly launched magi daemon is active.
		var resumeID string
		if binding, bErr := loadNativeSessionBinding(home, "magi"); bErr != nil {
			return fmt.Errorf("magi session binding: %w", bErr)
		} else {
			resumeID = binding.NativeSessionID
		}
		daemon, err = openMagiConversationForWorkdir(w.ctx, socketDir, resumeID, cmd.Dir, exited)
		if err != nil {
			select {
			case <-exited:
				return fmt.Errorf("magi daemon startup: %w (%s)", err, zone.RedactSecrets(stderr.String(), secrets...))
			default:
				return err
			}
		}
		defer daemon.close()
		if strings.TrimSpace(w.seatID) != "" {
			DefaultSessionControlRegistry().RegisterMagiSocket(string(w.zone), w.seatID, daemon.socket, w.sessionID, daemon.id)
			defer DefaultSessionControlRegistry().UnregisterMagiSocket(string(w.zone), w.seatID, daemon.socket)
		}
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
		var measured port.RunOutput
		usageTracker, emit := newResidentStreamEmitter(ctx, d.cfg.Harness, secrets, t.output, &emitted, &measured)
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
			if d.cfg.Harness == "claude" && out.CacheUsage != nil && usageTracker.LastClaudeInputTokens() > 0 {
				out.CacheUsage.LastInputTokens = usageTracker.LastClaudeInputTokens()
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

// newResidentStreamEmitter wires the shared liveUsageTracker into a resident harness line
// callback so Magi step summation and Claude message.id deduplication stay identical to one-shot CLI streams.
func newResidentStreamEmitter(
	ctx context.Context,
	harness string,
	secrets []string,
	output func(string),
	emitted *bool,
	measured *port.RunOutput,
) (*liveUsageTracker, func(string)) {
	tracker := newLiveUsageTracker(harness)
	emit := func(line string) {
		if tokens, cache, ok := tracker.FeedLine(line); ok && tokens > 0 {
			if measured != nil {
				measured.TokensUsed = tokens
				measured.CacheUsage = cache
			}
			port.ReportLiveUsage(ctx, tokens, cache)
		}
		if output != nil {
			if normalized := tracker.strategy.parseLine(line); normalized != "" {
				output(zone.RedactSecrets(normalized, secrets...) + "\n")
				if emitted != nil {
					*emitted = true
				}
			}
		}
	}
	return tracker, emit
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
			Subtype   string          `json:"subtype"`
		}
		if err := json.Unmarshal(rawLine, &frame); err != nil {
			return "", "", needsInput, err
		}
		if frame.Type == "assistant" {
			emit(stream.Text())
		}
		if frame.Type == "result" {
			if frame.IsError || strings.HasPrefix(frame.Subtype, "error") {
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
