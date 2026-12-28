package delegate

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/core/a2a"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"github.com/sayaya1090/nerv/internal/soak"
)

// A2ABridgeServer exposes any existing port.DelegateAdapter (e.g. CLIDelegate for agy, codex,
// claude, opencode, magi) as a standard Agent2Agent (A2A) JSON-RPC 2.0 + SSE HTTP handler.
type A2ABridgeServer struct {
	delegate    port.DelegateAdapter
	baseURL     string
	bearerToken string
	description string

	mu    sync.Mutex
	tasks map[string]*a2a.Task
}

// NewA2ABridgeServer constructs an A2A HTTP handler backed by del.
func NewA2ABridgeServer(del port.DelegateAdapter, baseURL, bearerToken, description string) *A2ABridgeServer {
	return &A2ABridgeServer{
		delegate:    del,
		baseURL:     strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		bearerToken: strings.TrimSpace(bearerToken),
		description: strings.TrimSpace(description),
		tasks:       make(map[string]*a2a.Task),
	}
}

func (s *A2ABridgeServer) authorized(r *http.Request) bool {
	if s.bearerToken == "" {
		return true
	}
	got := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	if got == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.bearerToken)) == 1
}

// ServeHTTP handles /.well-known/agent.json and /a2a JSON-RPC 2.0 requests.
func (s *A2ABridgeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	switch {
	case r.URL.Path == a2a.AgentCardPath && r.Method == http.MethodGet:
		s.serveCard(w, r)
	case (r.URL.Path == a2a.RPCRoute || r.URL.Path == "/") && r.Method == http.MethodPost:
		s.serveRPC(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (s *A2ABridgeServer) serveCard(w http.ResponseWriter, r *http.Request) {
	rpcURL := s.baseURL + a2a.RPCRoute
	if s.baseURL == "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		rpcURL = scheme + "://" + r.Host + a2a.RPCRoute
	}
	card := a2a.AgentCard{
		ProtocolVersion: a2a.ProtocolVersion,
		Name:            s.delegate.Name(),
		Description:     firstNonEmpty(s.description, "NERV A2A delegate bridge for "+s.delegate.Name()),
		URL:             rpcURL,
		Version:         "1.0.0",
		Capabilities: a2a.AgentCapabilities{
			Streaming:              true,
			StateTransitionHistory: true,
		},
		DefaultInputModes:  []string{"text/plain"},
		DefaultOutputModes: []string{"text/plain", "application/json"},
		Skills: []a2a.AgentSkill{{
			ID:          s.delegate.Name(),
			Name:        s.delegate.Name(),
			Description: "Delegate runtime (" + s.delegate.ModelFamily() + ")",
			Tags:        []string{"nerv", "delegate", s.delegate.Name()},
		}},
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(card)
}

func (s *A2ABridgeServer) serveRPC(w http.ResponseWriter, r *http.Request) {
	var rpcReq a2a.RPCRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&rpcReq); err != nil {
		writeA2ARPCError(w, nil, a2a.ErrCodeParseError, "invalid JSON-RPC request")
		return
	}
	switch rpcReq.Method {
	case a2a.MethodMessageSend:
		s.handleMessageSend(w, r, rpcReq, false)
	case a2a.MethodMessageStream:
		s.handleMessageSend(w, r, rpcReq, true)
	case a2a.MethodTasksGet:
		s.handleTasksGet(w, rpcReq)
	case a2a.MethodTasksCancel:
		s.handleTasksCancel(w, r, rpcReq)
	default:
		writeA2ARPCError(w, rpcReq.ID, a2a.ErrCodeMethodNotFound, "method not found: "+rpcReq.Method)
	}
}

func (s *A2ABridgeServer) handleMessageSend(w http.ResponseWriter, r *http.Request, rpcReq a2a.RPCRequest, stream bool) {
	var params a2a.MessageSendParams
	if err := json.Unmarshal(rpcReq.Params, &params); err != nil {
		writeA2ARPCError(w, rpcReq.ID, a2a.ErrCodeInvalidParams, "invalid message/send params")
		return
	}
	prompt := a2a.ExtractText(params.Message.Parts)
	taskID := strings.TrimSpace(params.Message.TaskID)
	if taskID == "" {
		taskID = fmt.Sprintf("task-%d", time.Now().UnixNano())
	}
	ctxID := strings.TrimSpace(params.Message.ContextID)
	if ctxID == "" {
		ctxID = taskID
	}

	// Steering directive targeting an existing active task.
	if steer, _ := params.Metadata["steer"].(bool); steer {
		if steerer, ok := s.delegate.(port.InFlightSteerer); ok {
			if err := steerer.SteerInFlight(r.Context(), taskID, prompt); err != nil {
				writeA2ARPCError(w, rpcReq.ID, a2a.ErrCodeInternalError, err.Error())
				return
			}
		}
		s.mu.Lock()
		t := s.tasks[taskID]
		if t == nil {
			t = &a2a.Task{ID: taskID, ContextID: ctxID, Status: a2a.TaskStatus{State: a2a.StateWorking}}
		}
		cp := *t
		s.mu.Unlock()
		writeA2ARPCResult(w, rpcReq.ID, cp)
		return
	}

	task := &a2a.Task{
		ID:        taskID,
		ContextID: ctxID,
		Status:    a2a.TaskStatus{State: a2a.StateWorking, Timestamp: time.Now().UTC().Format(time.RFC3339)},
		History:   []a2a.Message{params.Message},
	}
	s.mu.Lock()
	s.tasks[taskID] = task
	s.mu.Unlock()

	var flusher http.Flusher
	var sseMu sync.Mutex
	if stream {
		observed := soak.Process.SSEWriter(w)
		defer func() {
			if r.Context().Err() != nil {
				observed.Abnormal()
			}
			observed.Close()
		}()
		w = observed
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Connection", "keep-alive")
		flusher, _ = w.(http.Flusher)
		writeSSEEvent(w, flusher, rpcReq.ID, a2a.TaskStatusUpdateEvent{
			Kind:      "status-update",
			TaskID:    taskID,
			ContextID: ctxID,
			Status:    task.Status,
			Final:     false,
		})
	}

	onOutput := func(chunk string) {
		if !stream || chunk == "" {
			return
		}
		sseMu.Lock()
		defer sseMu.Unlock()
		writeSSEEvent(w, flusher, rpcReq.ID, a2a.TaskArtifactUpdateEvent{
			Kind:      "artifact-update",
			TaskID:    taskID,
			ContextID: ctxID,
			Artifact: a2a.Artifact{
				ArtifactID: "stream",
				Parts:      []a2a.Part{a2a.TextPart(chunk)},
			},
			Append: true,
		})
	}

	out, runErr := s.dispatchToDelegate(r.Context(), taskID, ctxID, prompt, params.Metadata, onOutput)

	finalState := a2a.StateCompleted
	finalText := out.Text
	if runErr != nil {
		if r.Context().Err() != nil {
			finalState = a2a.StateCanceled
		} else {
			finalState = a2a.StateFailed
		}
		if finalText == "" {
			finalText = runErr.Error()
		}
	} else if out.NeedsUserInput {
		finalState = a2a.StateInputRequired
		if out.QuestionText != "" {
			finalText = out.QuestionText
		}
	}

	msg := a2a.TextMessage("agent", finalText)
	s.mu.Lock()
	task.Status = a2a.TaskStatus{
		State:     finalState,
		Message:   &msg,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	}
	if finalText != "" {
		task.Artifacts = []a2a.Artifact{{
			ArtifactID: "result",
			Parts:      []a2a.Part{a2a.TextPart(finalText)},
		}}
	}
	cp := *task
	s.mu.Unlock()

	if stream {
		sseMu.Lock()
		writeSSEEvent(w, flusher, rpcReq.ID, a2a.TaskStatusUpdateEvent{
			Kind:      "status-update",
			TaskID:    taskID,
			ContextID: ctxID,
			Status:    cp.Status,
			Final:     true,
		})
		sseMu.Unlock()
		return
	}
	writeA2ARPCResult(w, rpcReq.ID, cp)
}

func (s *A2ABridgeServer) dispatchToDelegate(
	ctx context.Context,
	taskID, ctxID, prompt string,
	meta map[string]any,
	onOutput func(string),
) (port.RunOutput, error) {
	strMeta := func(k string) string {
		v, _ := meta[k].(string)
		return strings.TrimSpace(v)
	}
	z := zone.Zone(strMeta("zone"))
	if !z.Valid() {
		z = zone.Secure
	}
	switch strMeta("mode") {
	case "execute":
		return s.delegate.Execute(ctx, port.ExecuteRequest{
			RunID:        taskID,
			CellPath:     strMeta("cell_path"),
			StartDir:     strMeta("start_dir"),
			Zone:         z,
			DirectPrompt: prompt,
			Task:         pact.Task{TaskID: firstNonEmpty(strMeta("task_id"), taskID)},
			Model:        strMeta("model"),
			OnOutput:     onOutput,
		})
	case "verify":
		return s.delegate.Verify(ctx, port.VerifyRequest{
			RunID:          taskID,
			VerifyCellPath: strMeta("verify_cell_path"),
			Zone:           z,
			SchemaPath:     strMeta("schema_path"),
			Prompt:         prompt,
			Model:          strMeta("model"),
			OnOutput:       onOutput,
		})
	default:
		return s.delegate.Consult(ctx, port.ConsultRequest{
			RunID:      taskID,
			SeatID:     strMeta("seat_id"),
			SessionID:  firstNonEmpty(strMeta("session_id"), ctxID),
			Workdir:    strMeta("workdir"),
			StartDir:   strMeta("start_dir"),
			Zone:       z,
			Prompt:     prompt,
			JSONSchema: strMeta("json_schema"),
			Model:      strMeta("model"),
			OnOutput:   onOutput,
		})
	}
}

func (s *A2ABridgeServer) handleTasksGet(w http.ResponseWriter, rpcReq a2a.RPCRequest) {
	var params a2a.TaskQueryParams
	if err := json.Unmarshal(rpcReq.Params, &params); err != nil || strings.TrimSpace(params.ID) == "" {
		writeA2ARPCError(w, rpcReq.ID, a2a.ErrCodeInvalidParams, "missing task id")
		return
	}
	s.mu.Lock()
	t, ok := s.tasks[params.ID]
	var cp a2a.Task
	if ok {
		cp = *t
	}
	s.mu.Unlock()
	if !ok {
		writeA2ARPCError(w, rpcReq.ID, a2a.ErrCodeTaskNotFound, "task not found")
		return
	}
	writeA2ARPCResult(w, rpcReq.ID, cp)
}

func (s *A2ABridgeServer) handleTasksCancel(w http.ResponseWriter, r *http.Request, rpcReq a2a.RPCRequest) {
	var params a2a.TaskIDParams
	if err := json.Unmarshal(rpcReq.Params, &params); err != nil || strings.TrimSpace(params.ID) == "" {
		writeA2ARPCError(w, rpcReq.ID, a2a.ErrCodeInvalidParams, "missing task id")
		return
	}
	_ = s.delegate.Interrupt(r.Context(), params.ID)
	s.mu.Lock()
	t, ok := s.tasks[params.ID]
	if ok {
		t.Status = a2a.TaskStatus{
			State:     a2a.StateCanceled,
			Timestamp: time.Now().UTC().Format(time.RFC3339),
		}
		cp := *t
		s.mu.Unlock()
		writeA2ARPCResult(w, rpcReq.ID, cp)
		return
	}
	s.mu.Unlock()
	writeA2ARPCError(w, rpcReq.ID, a2a.ErrCodeTaskNotFound, "task not found")
}

func writeA2ARPCResult(w http.ResponseWriter, id any, result any) {
	raw, _ := json.Marshal(result)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(a2a.RPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  raw,
	})
}

func writeA2ARPCError(w http.ResponseWriter, id any, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(a2a.RPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &a2a.RPCError{Code: code, Message: msg},
	})
}

func writeSSEEvent(w http.ResponseWriter, flusher http.Flusher, id any, payload any) {
	raw, _ := json.Marshal(payload)
	env, _ := json.Marshal(a2a.RPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  raw,
	})
	_, _ = fmt.Fprintf(w, "data: %s\n\n", env)
	if flusher != nil {
		flusher.Flush()
	}
}
