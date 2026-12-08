// Package a2a defines pure Agent2Agent (A2A) protocol types, JSON-RPC 2.0 envelopes,
// Agent Card discovery models, and Task lifecycle state helpers with zero external dependencies.
package a2a

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const (
	// ProtocolVersion is the A2A specification version advertised by NERV A2A endpoints.
	ProtocolVersion = "0.2.5"

	// AgentCardPath is the standard discovery path for an A2A Agent Card.
	AgentCardPath = "/.well-known/agent.json"

	// RPCRoute is the default JSON-RPC 2.0 / SSE endpoint served by NERV A2A agents and nodes.
	RPCRoute = "/a2a"

	// Standard A2A JSON-RPC 2.0 method names.
	MethodMessageSend   = "message/send"
	MethodMessageStream = "message/stream"
	MethodTasksGet      = "tasks/get"
	MethodTasksCancel   = "tasks/cancel"
)

// Standard JSON-RPC 2.0 and A2A error codes.
const (
	ErrCodeParseError           = -32700
	ErrCodeInvalidRequest       = -32600
	ErrCodeMethodNotFound       = -32601
	ErrCodeInvalidParams        = -32602
	ErrCodeInternalError        = -32603
	ErrCodeTaskNotFound         = -32001
	ErrCodeTaskNotCancelable    = -32002
	ErrCodeUnsupportedOperation = -32004
)

// TaskState represents the canonical A2A task lifecycle state.
type TaskState string

const (
	StateSubmitted     TaskState = "submitted"
	StateWorking       TaskState = "working"
	StateInputRequired TaskState = "input-required"
	StateCompleted     TaskState = "completed"
	StateCanceled      TaskState = "canceled"
	StateFailed        TaskState = "failed"
	StateRejected      TaskState = "rejected"
	StateUnknown       TaskState = "unknown"
)

// Terminal reports whether s is a terminal A2A task state.
func (s TaskState) Terminal() bool {
	switch s {
	case StateCompleted, StateCanceled, StateFailed, StateRejected:
		return true
	default:
		return false
	}
}

// AgentCapabilities declares optional A2A transport capabilities supported by an agent.
type AgentCapabilities struct {
	Streaming              bool `json:"streaming,omitempty"`
	PushNotifications      bool `json:"pushNotifications,omitempty"`
	StateTransitionHistory bool `json:"stateTransitionHistory,omitempty"`
}

// AgentSkill describes an advertised capability or published NERV seat on an Agent Card.
type AgentSkill struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Tags        []string       `json:"tags,omitempty"`
	InputModes  []string       `json:"inputModes,omitempty"`
	OutputModes []string       `json:"outputModes,omitempty"`
	Metadata    map[string]any `json:"metadata,omitempty"`
}

// AgentCard is the A2A discovery document served at /.well-known/agent.json.
type AgentCard struct {
	ProtocolVersion    string            `json:"protocolVersion,omitempty"`
	Name               string            `json:"name"`
	Description        string            `json:"description,omitempty"`
	URL                string            `json:"url"`
	Version            string            `json:"version,omitempty"`
	Capabilities       AgentCapabilities `json:"capabilities"`
	DefaultInputModes  []string          `json:"defaultInputModes,omitempty"`
	DefaultOutputModes []string          `json:"defaultOutputModes,omitempty"`
	Skills             []AgentSkill      `json:"skills,omitempty"`
	Metadata           map[string]any    `json:"metadata,omitempty"`
}

// ValidateAgentCard verifies required A2A Agent Card fields.
func ValidateAgentCard(c AgentCard) error {
	if strings.TrimSpace(c.Name) == "" {
		return errors.New("a2a agent card missing name")
	}
	if strings.TrimSpace(c.URL) == "" {
		return errors.New("a2a agent card missing url")
	}
	return nil
}

// Part represents a typed content unit inside an A2A Message or Artifact.
type Part struct {
	Kind     string         `json:"kind"` // "text" | "data" | "file"
	Text     string         `json:"text,omitempty"`
	Data     map[string]any `json:"data,omitempty"`
	Metadata map[string]any `json:"metadata,omitempty"`
}

// TextPart creates a plain text A2A Part.
func TextPart(text string) Part {
	return Part{Kind: "text", Text: text}
}

// DataPart creates a structured JSON data A2A Part.
func DataPart(data map[string]any) Part {
	return Part{Kind: "data", Data: data}
}

// Message is a single turn exchanged between a client ("user") and an A2A agent ("agent").
type Message struct {
	Role      string         `json:"role"` // "user" | "agent"
	Parts     []Part         `json:"parts"`
	MessageID string         `json:"messageId,omitempty"`
	TaskID    string         `json:"taskId,omitempty"`
	ContextID string         `json:"contextId,omitempty"`
	Metadata  map[string]any `json:"metadata,omitempty"`
}

// TextMessage constructs a single-text-part A2A Message.
func TextMessage(role, text string) Message {
	return Message{
		Role:  role,
		Parts: []Part{TextPart(text)},
	}
}

// Artifact holds a structured or textual output produced by a Task.
type Artifact struct {
	ArtifactID  string         `json:"artifactId"`
	Name        string         `json:"name,omitempty"`
	Description string         `json:"description,omitempty"`
	Parts       []Part         `json:"parts"`
	Metadata    map[string]any `json:"metadata,omitempty"`
}

// TaskStatus captures the current state of an A2A Task.
type TaskStatus struct {
	State     TaskState `json:"state"`
	Message   *Message  `json:"message,omitempty"`
	Timestamp string    `json:"timestamp,omitempty"`
}

// Task is the stateful unit of work in the A2A protocol.
type Task struct {
	ID        string         `json:"id"`
	ContextID string         `json:"contextId,omitempty"`
	Status    TaskStatus     `json:"status"`
	Artifacts []Artifact     `json:"artifacts,omitempty"`
	History   []Message      `json:"history,omitempty"`
	Metadata  map[string]any `json:"metadata,omitempty"`
}

// MessageSendConfiguration controls blocking/output behavior of message/send.
type MessageSendConfiguration struct {
	AcceptedOutputModes []string `json:"acceptedOutputModes,omitempty"`
	Blocking            *bool    `json:"blocking,omitempty"`
}

// MessageSendParams is the JSON-RPC params payload for message/send and message/stream.
type MessageSendParams struct {
	Message       Message                   `json:"message"`
	Configuration *MessageSendConfiguration `json:"configuration,omitempty"`
	Metadata      map[string]any            `json:"metadata,omitempty"`
}

// TaskQueryParams is the JSON-RPC params payload for tasks/get.
type TaskQueryParams struct {
	ID            string         `json:"id"`
	HistoryLength *int           `json:"historyLength,omitempty"`
	Metadata      map[string]any `json:"metadata,omitempty"`
}

// TaskIDParams is the JSON-RPC params payload for tasks/cancel.
type TaskIDParams struct {
	ID       string         `json:"id"`
	Metadata map[string]any `json:"metadata,omitempty"`
}

// TaskStatusUpdateEvent is emitted over SSE during message/stream.
type TaskStatusUpdateEvent struct {
	Kind      string         `json:"kind"` // "status-update"
	TaskID    string         `json:"taskId"`
	ContextID string         `json:"contextId,omitempty"`
	Status    TaskStatus     `json:"status"`
	Final     bool           `json:"final"`
	Metadata  map[string]any `json:"metadata,omitempty"`
}

// TaskArtifactUpdateEvent streams incremental or final artifacts over SSE.
type TaskArtifactUpdateEvent struct {
	Kind      string         `json:"kind"` // "artifact-update"
	TaskID    string         `json:"taskId"`
	ContextID string         `json:"contextId,omitempty"`
	Artifact  Artifact       `json:"artifact"`
	Append    bool           `json:"append,omitempty"`
	LastChunk bool           `json:"lastChunk,omitempty"`
	Metadata  map[string]any `json:"metadata,omitempty"`
}

// RPCRequest is a JSON-RPC 2.0 request envelope.
type RPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// RPCError is a JSON-RPC 2.0 error object.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *RPCError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("a2a rpc error %d: %s", e.Code, e.Message)
}

// RPCResponse is a JSON-RPC 2.0 response envelope.
type RPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// ExtractText concatenates all text parts in parts.
func ExtractText(parts []Part) string {
	var b strings.Builder
	for _, p := range parts {
		if (p.Kind == "" || p.Kind == "text") && p.Text != "" {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

// ExtractTaskText returns the primary textual output of a Task, preferring artifacts over status message.
func ExtractTaskText(t Task) string {
	var b strings.Builder
	for _, art := range t.Artifacts {
		if txt := ExtractText(art.Parts); txt != "" {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(txt)
		}
	}
	if b.Len() > 0 {
		return b.String()
	}
	if t.Status.Message != nil {
		return ExtractText(t.Status.Message.Parts)
	}
	return ""
}
