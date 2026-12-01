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

const workerIdle = 10 * time.Minute

type residentTurn struct {
	question   port.NativeQuestionHandler
	ctx        context.Context
	id, prompt string
	output     func(string)
	reply      chan turnResult
}
type turnResult struct {
	out port.RunOutput
	err error
}
type consultWorker struct {
	writeSession bool
	setRunning   func(bool)
	ctx          context.Context
	stop         context.CancelFunc
	signature    [32]byte
	startedAt    time.Time
	turns        chan residentTurn
	done         chan struct{}
	err          error // published by closing done after process cleanup
}

func (d *CLIDelegate) consultResident(ctx context.Context, home string, signature [32]byte, id, prompt string, output func(string), question port.NativeQuestionHandler, start func(*consultWorker) error) (port.RunOutput, error) {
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
			w = &consultWorker{ctx: lifetime, stop: stop, signature: signature, startedAt: time.Now(), turns: make(chan residentTurn), done: make(chan struct{})}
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
		oauthStale := d.cfg.Harness == "agy" && !w.startedAt.IsZero() && time.Since(w.startedAt) > 30*time.Minute
		if w.signature != signature || oauthStale {
			w.stop()
			select {
			case <-w.done:
				continue
			case <-ctx.Done():
				return port.RunOutput{}, ctx.Err()
			}
		}
		turn := residentTurn{ctx: ctx, id: id, prompt: prompt, output: output, question: question, reply: make(chan turnResult, 1)}
		select {
		case w.turns <- turn:
			// The worker owns cancellation and will never replay a submitted turn.
			r := <-turn.reply
			if d.cfg.Harness == "agy" && ((r.err != nil && strings.Contains(r.err.Error(), "oauth2: token expired")) || strings.Contains(r.out.Text, "oauth2: token expired")) {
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
		if harness == "agy" && strings.HasPrefix(a, "--print=") {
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
	case "agy":
		return append(out, "--input-format", "stream-json", "--output-format", "stream-json", "--print=")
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
	var waitErr error
	go func() { waitErr = cmd.Wait(); close(exited) }()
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
	stream := bufio.NewScanner(reader)
	stream.Buffer(make([]byte, 65536), maxDelegateCaptureBytes)
	var daemon magiConversation
	if d.cfg.Harness == "magi" {
		daemon, err = openMagiConversation(w.ctx, socketDir, readPersistedNativeSessionID(home, "magi"), exited)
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
	if w.setRunning != nil {
		w.setRunning(true)
		defer w.setRunning(false)
	}
	idle := time.NewTimer(workerIdle)
	defer idle.Stop()
	for {
		select {
		case <-w.ctx.Done():
			return w.ctx.Err()
		case <-idle.C:
			return nil
		case <-exited:
			if waitErr != nil {
				return fmt.Errorf("%s worker exited: %w", d.cfg.Harness, waitErr)
			}
			return io.EOF
		case t := <-w.turns:
			now := time.Now()
			var transcript string
			var offset int64
			if d.cfg.Harness == "agy" {
				transcript = agyTranscript(home, readPersistedNativeSessionID(home, "agy"))
				if fi, e := os.Stat(transcript); e == nil {
					offset = fi.Size()
				}
			}
			ap := &activeProc{pgid: cmd.Process.Pid, done: exited}
			d.mu.Lock()
			if t.id != "" {
				d.procs[t.id] = ap
			}
			d.mu.Unlock()
			stopTurn := context.AfterFunc(t.ctx, w.stop)
			emitted := false
			emit := func(line string) {
				if t.output != nil {
					if normalized := normalizeAgentStreamLine(line); normalized != "" {
						t.output(zone.RedactSecrets(normalized, secrets...) + "\n")
						emitted = true
					}
				}
			}
			var raw, native string
			var needsInput bool
			var questionText string
			if d.cfg.Harness == "magi" {
				raw, native, needsInput, err = daemon.turn(w.ctx, t.prompt, w.writeSession, emit, t.question)
			} else {
				raw, native, needsInput, err = streamTurn(d.cfg.Harness, in, stream, t.prompt, emit, w.writeSession, &questionText)
			}
			stopTurn()
			d.mu.Lock()
			delete(d.procs, t.id)
			d.mu.Unlock()
			var out port.RunOutput
			if err == nil {
				if native != "" {
					writePersistedNativeSessionID(home, d.cfg.Harness, native)
				}
				out.Text, out.TokensUsed = NormalizeHarnessOutput(d.cfg.Harness, raw, false)
				out.CacheUsage = readCacheUsage(d.cfg.Harness, raw)
				out.QuestionText = zone.RedactSecrets(questionText, secrets...)
				out.NeedsUserInput = needsInput || ((t.question == nil || d.cfg.Harness != "magi") && DetectHarnessUserInputRequest(raw))
				if d.cfg.Harness == "agy" {
					path := agyTranscript(home, native)
					if path != transcript {
						offset = 0
					}
					out.CacheUsage = agyTranscriptUsage(path, offset)
				}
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
			if t.ctx.Err() != nil {
				err = t.ctx.Err()
			} else if err != nil && !errors.Is(err, errHeadlessCommandDenied) {
				err = errors.New(zone.RedactSecrets(err.Error(), secrets...))
			}
			out.ModelFamily = d.ModelFamily()
			out.DurationMS = time.Since(now).Milliseconds()
			t.reply <- turnResult{out, err}
			if err != nil && !errors.Is(err, errHeadlessCommandDenied) {
				return err
			}
			idle.Reset(workerIdle)
		}
	}
}

func streamTurn(harness string, in io.Writer, stream *bufio.Scanner, prompt string, emit func(string), writeSession bool, questionText *string) (string, string, bool, error) {
	kind := "type"
	if harness == "agy" {
		kind = "event"
		if !writeSession {
			prompt += headlessConsultGuidance
		}
	}
	if err := json.NewEncoder(in).Encode(map[string]any{kind: "user", "message": map[string]string{"role": "user", "content": prompt}}); err != nil {
		return "", "", false, err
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
			Event      string          `json:"event"`
			Type       string          `json:"type"`
			Result     json.RawMessage `json:"result"`
			StepUpdate *struct {
				StepType  string `json:"step_type"`
				State     string `json:"state"`
				TextDelta string `json:"text_delta"`
				ToolName  string `json:"tool_name"`
				Summary   string `json:"summary"`
				Message   string `json:"message"`
			} `json:"step_update"`
			SessionID string `json:"session_id"`
			IsError   bool   `json:"is_error"`
		}
		if err := json.Unmarshal(rawLine, &frame); err != nil {
			return "", "", needsInput, err
		}
		if harness == "agy" && frame.Event == "step_update" && frame.StepUpdate != nil {
			su := frame.StepUpdate
			if su.TextDelta != "" {
				emit(su.TextDelta)
			} else if su.State == "ACTIVE" && su.StepType != "" && su.StepType != "user_input" && su.StepType != "agent_response" {
				label := strings.TrimSpace(su.ToolName)
				if label == "" {
					label = strings.TrimSpace(su.StepType)
				}
				detail := strings.TrimSpace(su.Summary)
				if detail == "" {
					detail = strings.TrimSpace(su.Message)
				}
				if detail != "" {
					emit("[" + label + "] " + detail + "\n")
				} else {
					emit("[" + label + "] 실행 중…\n")
				}
			}
		}
		if harness == "agy" && frame.Event == "result" {
			raw := string(frame.Result)
			return raw, ExtractNativeSessionID("agy", raw), needsInput, nil
		}
		if harness == "claude" && frame.Type == "assistant" {
			emit(stream.Text())
		}
		if harness == "claude" && frame.Type == "result" {
			if frame.IsError {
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
