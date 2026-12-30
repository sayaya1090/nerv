package delegate

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/core/a2a"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// A2AConfig parameterizes an A2ADelegate that communicates with a native A2A agent server
// or an A2ABridgeServer wrapping an existing harness.
type A2AConfig struct {
	Name        string
	BaseURL     string
	AuthEnv     string
	Model       string
	ModelFamily string
	HTTPClient  *http.Client
	Timeout     time.Duration
}

// A2ADelegate implements port.DelegateAdapter, port.TemplateRuntime, and port.InFlightSteerer
// over the standard Agent2Agent (A2A) JSON-RPC 2.0 + SSE protocol.
type A2ADelegate struct {
	cfg    A2AConfig
	client *http.Client

	mu          sync.Mutex
	activeTasks map[string]a2aActiveTask
	cardCache   *a2a.AgentCard
}

type a2aActiveTask struct {
	taskID    string
	contextID string
	rpcURL    string
}

var (
	_ port.DelegateAdapter = (*A2ADelegate)(nil)
	_ port.TemplateRuntime = (*A2ADelegate)(nil)
	_ port.InFlightSteerer = (*A2ADelegate)(nil)
)

// NewA2ADelegate creates a DelegateAdapter speaking A2A to cfg.BaseURL.
func NewA2ADelegate(cfg A2AConfig) *A2ADelegate {
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if strings.TrimSpace(cfg.Name) == "" {
		cfg.Name = "a2a"
	}
	client := cfg.HTTPClient
	if client == nil {
		timeout := cfg.Timeout
		if timeout <= 0 {
			timeout = 10 * time.Minute
		}
		client = &http.Client{Timeout: timeout}
	}
	return &A2ADelegate{
		cfg:         cfg,
		client:      client,
		activeTasks: make(map[string]a2aActiveTask),
	}
}

func (d *A2ADelegate) Name() string { return d.cfg.Name }

func (d *A2ADelegate) ModelFamily() string {
	if strings.TrimSpace(d.cfg.ModelFamily) != "" {
		return strings.TrimSpace(d.cfg.ModelFamily)
	}
	return "a2a"
}

func (d *A2ADelegate) TemplateCapabilities() []archetype.Capability {
	return []archetype.Capability{
		archetype.CapRepoRead,
		archetype.CapCellWrite,
	}
}

func (d *A2ADelegate) authHeader() string {
	if env := strings.TrimSpace(d.cfg.AuthEnv); env != "" {
		if tok := strings.TrimSpace(os.Getenv(env)); tok != "" {
			return "Bearer " + tok
		}
	}
	return ""
}

// FetchAgentCard retrieves and validates the remote agent's /.well-known/agent.json card.
func (d *A2ADelegate) FetchAgentCard(ctx context.Context) (a2a.AgentCard, error) {
	if d.cfg.BaseURL == "" {
		return a2a.AgentCard{}, errors.New("a2a_url is empty")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.cfg.BaseURL+a2a.AgentCardPath, nil)
	if err != nil {
		return a2a.AgentCard{}, err
	}
	if auth := d.authHeader(); auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return a2a.AgentCard{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return a2a.AgentCard{}, fmt.Errorf("a2a agent card HTTP %d", resp.StatusCode)
	}
	var card a2a.AgentCard
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256<<10)).Decode(&card); err != nil {
		return a2a.AgentCard{}, fmt.Errorf("decode a2a agent card: %w", err)
	}
	if err := a2a.ValidateAgentCard(card); err != nil {
		return a2a.AgentCard{}, err
	}
	d.mu.Lock()
	cp := card
	d.cardCache = &cp
	d.mu.Unlock()
	return card, nil
}

func (d *A2ADelegate) resolveEndpoint(ctx context.Context) (rpcURL string, streaming bool) {
	d.mu.Lock()
	cached := d.cardCache
	d.mu.Unlock()
	if cached == nil {
		if card, err := d.FetchAgentCard(ctx); err == nil {
			cached = &card
		}
	}
	if cached != nil {
		rpcURL = strings.TrimSpace(cached.URL)
		streaming = cached.Capabilities.Streaming
	}
	if rpcURL == "" {
		rpcURL = d.cfg.BaseURL + a2a.RPCRoute
	}
	return rpcURL, streaming
}

func (d *A2ADelegate) Probe(ctx context.Context) (port.ProbeResult, error) {
	card, err := d.FetchAgentCard(ctx)
	if err != nil {
		return port.ProbeResult{
			Delegate:    d.Name(),
			ModelFamily: d.ModelFamily(),
			Healthy:     false,
		}, err
	}
	ver := strings.TrimSpace(card.Version)
	if ver == "" {
		ver = "a2a/" + a2a.ProtocolVersion
	}
	return port.ProbeResult{
		Delegate:    d.Name(),
		BinaryPath:  card.URL,
		Version:     ver,
		ModelFamily: d.ModelFamily(),
		Healthy:     true,
	}, nil
}

func (d *A2ADelegate) Consult(ctx context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	if req.Endpoint != nil && req.Endpoint.AuthMode == zone.AuthModeOpenCodex {
		return port.RunOutput{}, errLoginUnsupported
	}
	meta := map[string]any{
		"mode":        "consult",
		"run_id":      req.RunID,
		"seat_id":     req.SeatID,
		"session_id":  req.SessionID,
		"workdir":     req.Workdir,
		"start_dir":   req.StartDir,
		"zone":        string(req.Zone),
		"model":       firstNonEmpty(req.Model, d.cfg.Model),
		"json_schema": req.JSONSchema,
	}
	return d.runA2ATurn(ctx, req.RunID, req.SessionID, req.Prompt, meta, req.OnOutput, req.OnQuestion)
}

func (d *A2ADelegate) Execute(ctx context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	if req.Endpoint != nil && req.Endpoint.AuthMode == zone.AuthModeOpenCodex {
		return port.RunOutput{}, errLoginUnsupported
	}
	prompt := strings.TrimSpace(req.DirectPrompt)
	if prompt == "" {
		prompt = req.Task.TaskID
		if strings.TrimSpace(req.RecallContext) != "" {
			prompt = req.RecallContext + "\n\n" + prompt
		}
	}
	meta := map[string]any{
		"mode":      "execute",
		"run_id":    req.RunID,
		"cell_path": req.CellPath,
		"start_dir": req.StartDir,
		"zone":      string(req.Zone),
		"model":     firstNonEmpty(req.Model, d.cfg.Model),
		"task_id":   req.Task.TaskID,
	}
	return d.runA2ATurn(ctx, req.RunID, req.Task.TaskID, prompt, meta, req.OnOutput, req.OnQuestion)
}

func (d *A2ADelegate) Verify(ctx context.Context, req port.VerifyRequest) (port.RunOutput, error) {
	if req.Endpoint != nil && req.Endpoint.AuthMode == zone.AuthModeOpenCodex {
		return port.RunOutput{}, errLoginUnsupported
	}
	meta := map[string]any{
		"mode":             "verify",
		"run_id":           req.RunID,
		"verify_cell_path": req.VerifyCellPath,
		"zone":             string(req.Zone),
		"model":            firstNonEmpty(req.Model, d.cfg.Model),
		"schema_path":      req.SchemaPath,
	}
	return d.runA2ATurn(ctx, req.RunID, req.RunID, req.Prompt, meta, req.OnOutput, nil)
}

func (d *A2ADelegate) runA2ATurn(
	ctx context.Context,
	runID, contextID, prompt string,
	metadata map[string]any,
	onOutput func(string),
	onQuestion port.NativeQuestionHandler,
) (port.RunOutput, error) {
	start := time.Now()
	rpcURL, streaming := d.resolveEndpoint(ctx)
	if strings.TrimSpace(contextID) == "" {
		contextID = runID
	}
	taskID := runID
	if taskID == "" {
		taskID = fmt.Sprintf("task-%d", time.Now().UnixNano())
	}

	d.mu.Lock()
	d.activeTasks[runID] = a2aActiveTask{taskID: taskID, contextID: contextID, rpcURL: rpcURL}
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		delete(d.activeTasks, runID)
		d.mu.Unlock()
	}()

	blocking := true
	params := a2a.MessageSendParams{
		Message: a2a.Message{
			Role:      "user",
			Parts:     []a2a.Part{a2a.TextPart(prompt)},
			TaskID:    taskID,
			ContextID: contextID,
		},
		Configuration: &a2a.MessageSendConfiguration{
			AcceptedOutputModes: []string{"text/plain", "application/json"},
			Blocking:            &blocking,
		},
		Metadata: metadata,
	}

	var task a2a.Task
	var err error
	if streaming {
		task, err = d.callStream(ctx, rpcURL, params, onOutput)
	} else {
		task, err = d.callSend(ctx, rpcURL, params)
		if err == nil && onOutput != nil {
			if txt := a2a.ExtractTaskText(task); txt != "" {
				onOutput(txt)
			}
		}
	}
	if err != nil {
		return port.RunOutput{ModelFamily: d.ModelFamily(), DurationMS: time.Since(start).Milliseconds()}, err
	}

	out := port.RunOutput{
		Text:        a2a.ExtractTaskText(task),
		ModelFamily: d.ModelFamily(),
		DurationMS:  time.Since(start).Milliseconds(),
	}
	switch task.Status.State {
	case a2a.StateInputRequired:
		q := out.Text
		if task.Status.Message != nil {
			if mt := a2a.ExtractText(task.Status.Message.Parts); mt != "" {
				q = mt
			}
		}
		out.NeedsUserInput = true
		out.QuestionText = q
		if onQuestion != nil && q != "" {
			if withdraw, qErr := onQuestion(task.ID, q, nil, func(aCtx context.Context, ans string) error {
				_, sErr := d.callSend(aCtx, rpcURL, a2a.MessageSendParams{
					Message: a2a.Message{
						Role:      "user",
						Parts:     []a2a.Part{a2a.TextPart(ans)},
						TaskID:    task.ID,
						ContextID: contextID,
					},
				})
				return sErr
			}); qErr == nil && withdraw != nil {
				defer withdraw()
			}
		}
	case a2a.StateFailed, a2a.StateRejected:
		msg := out.Text
		if msg == "" {
			msg = string(task.Status.State)
		}
		return out, fmt.Errorf("a2a task %s %s: %s", task.ID, task.Status.State, msg)
	case a2a.StateCanceled:
		return out, context.Canceled
	}
	return out, nil
}

func (d *A2ADelegate) callSend(ctx context.Context, rpcURL string, params a2a.MessageSendParams) (a2a.Task, error) {
	rawParams, err := json.Marshal(params)
	if err != nil {
		return a2a.Task{}, err
	}
	reqBody, err := json.Marshal(a2a.RPCRequest{
		JSONRPC: "2.0",
		ID:      params.Message.TaskID,
		Method:  a2a.MethodMessageSend,
		Params:  rawParams,
	})
	if err != nil {
		return a2a.Task{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rpcURL, bytes.NewReader(reqBody))
	if err != nil {
		return a2a.Task{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if auth := d.authHeader(); auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return a2a.Task{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return a2a.Task{}, fmt.Errorf("a2a message/send HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var rpcResp a2a.RPCResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&rpcResp); err != nil {
		return a2a.Task{}, err
	}
	if rpcResp.Error != nil {
		return a2a.Task{}, rpcResp.Error
	}
	var task a2a.Task
	if err := json.Unmarshal(rpcResp.Result, &task); err != nil {
		return a2a.Task{}, fmt.Errorf("decode a2a task: %w", err)
	}
	return task, nil
}

func (d *A2ADelegate) callStream(ctx context.Context, rpcURL string, params a2a.MessageSendParams, onOutput func(string)) (a2a.Task, error) {
	rawParams, err := json.Marshal(params)
	if err != nil {
		return a2a.Task{}, err
	}
	reqBody, err := json.Marshal(a2a.RPCRequest{
		JSONRPC: "2.0",
		ID:      params.Message.TaskID,
		Method:  a2a.MethodMessageStream,
		Params:  rawParams,
	})
	if err != nil {
		return a2a.Task{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rpcURL, bytes.NewReader(reqBody))
	if err != nil {
		return a2a.Task{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if auth := d.authHeader(); auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return a2a.Task{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return a2a.Task{}, fmt.Errorf("a2a message/stream HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	// If server returned plain JSON instead of SSE, decode as single Task response.
	if !strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		var rpcResp a2a.RPCResponse
		if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&rpcResp); err != nil {
			return a2a.Task{}, err
		}
		if rpcResp.Error != nil {
			return a2a.Task{}, rpcResp.Error
		}
		var task a2a.Task
		if err := json.Unmarshal(rpcResp.Result, &task); err != nil {
			return a2a.Task{}, err
		}
		if onOutput != nil {
			if txt := a2a.ExtractTaskText(task); txt != "" {
				onOutput(txt)
			}
		}
		return task, nil
	}

	task := a2a.Task{
		ID:        params.Message.TaskID,
		ContextID: params.Message.ContextID,
		Status:    a2a.TaskStatus{State: a2a.StateWorking},
	}
	var textBuf strings.Builder
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var env a2a.RPCResponse
		if err := json.Unmarshal([]byte(payload), &env); err != nil {
			continue
		}
		if env.Error != nil {
			return task, env.Error
		}
		var probe struct {
			Kind string `json:"kind"`
		}
		if json.Unmarshal(env.Result, &probe) != nil {
			continue
		}
		switch probe.Kind {
		case "artifact-update":
			var ev a2a.TaskArtifactUpdateEvent
			if json.Unmarshal(env.Result, &ev) == nil {
				if ev.TaskID != "" {
					task.ID = ev.TaskID
				}
				if chunk := a2a.ExtractText(ev.Artifact.Parts); chunk != "" {
					textBuf.WriteString(chunk)
					if onOutput != nil {
						onOutput(chunk)
					}
				}
			}
		case "status-update":
			var ev a2a.TaskStatusUpdateEvent
			if json.Unmarshal(env.Result, &ev) == nil {
				if ev.TaskID != "" {
					task.ID = ev.TaskID
				}
				task.Status = ev.Status
				if ev.Status.Message != nil && textBuf.Len() == 0 && ev.Final {
					if mt := a2a.ExtractText(ev.Status.Message.Parts); mt != "" {
						textBuf.WriteString(mt)
					}
				}
			}
		default:
			var full a2a.Task
			if json.Unmarshal(env.Result, &full) == nil && full.ID != "" {
				task = full
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return task, err
	}
	if textBuf.Len() > 0 && len(task.Artifacts) == 0 {
		task.Artifacts = []a2a.Artifact{{
			ArtifactID: "output",
			Parts:      []a2a.Part{a2a.TextPart(textBuf.String())},
		}}
	}
	return task, nil
}

// SteerInFlight sends a steering directive to an active A2A task via message/send.
func (d *A2ADelegate) SteerInFlight(ctx context.Context, runID, directive string) error {
	d.mu.Lock()
	active, ok := d.activeTasks[runID]
	d.mu.Unlock()
	if !ok || active.taskID == "" {
		return port.ErrInFlightSteerRejected
	}
	_, err := d.callSend(ctx, active.rpcURL, a2a.MessageSendParams{
		Message: a2a.Message{
			Role:      "user",
			Parts:     []a2a.Part{a2a.TextPart(directive)},
			TaskID:    active.taskID,
			ContextID: active.contextID,
		},
		Metadata: map[string]any{"steer": true},
	})
	return err
}

// Interrupt cancels an active A2A task via tasks/cancel.
func (d *A2ADelegate) Interrupt(ctx context.Context, runID string) error {
	d.mu.Lock()
	active, ok := d.activeTasks[runID]
	d.mu.Unlock()
	if !ok || active.taskID == "" {
		return nil
	}
	rawParams, _ := json.Marshal(a2a.TaskIDParams{ID: active.taskID})
	reqBody, _ := json.Marshal(a2a.RPCRequest{
		JSONRPC: "2.0",
		ID:      "cancel-" + active.taskID,
		Method:  a2a.MethodTasksCancel,
		Params:  rawParams,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, active.rpcURL, bytes.NewReader(reqBody))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if auth := d.authHeader(); auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("a2a tasks/cancel HTTP %d", resp.StatusCode)
	}
	return nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// Ensure zone package reference is kept for future zone-bound A2A headers.
var _ = zone.Secure
