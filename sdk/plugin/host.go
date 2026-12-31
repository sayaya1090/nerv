// Package plugin provides the v1 single-request WASI entry point.
// The isolated host must enforce permissions before sending any data and
// recheck them before applying writes. Guest-side checks are defensive only.
package plugin

import (
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
)

const MaxMessage = 256 << 10

var ErrDenied = errors.New("permission_denied")

type Workspace struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type Case struct {
	ID    string `json:"case_id"`
	Title string `json:"title"`
	State string `json:"state"`
}
type request struct {
	Contract  int             `json:"contract_version"`
	ID        string          `json:"id"`
	Version   string          `json:"version"`
	Operation string          `json:"operation"`
	RequestID string          `json:"request_id"`
	Grants    []string        `json:"grants"`
	Workspace Workspace       `json:"workspace"`
	Cases     []Case          `json:"cases"`
	Payload   json.RawMessage `json:"payload"`
}
type Host struct {
	req         request
	permissions []string
	writes      map[string]json.RawMessage
}

func (h *Host) allowed(p string) bool {
	return slices.Contains(h.permissions, p) && slices.Contains(h.req.Grants, p)
}
func (h *Host) Workspace() Workspace { return h.req.Workspace }
func (h *Host) Cases() ([]Case, error) {
	if !h.allowed("case.read") {
		return nil, ErrDenied
	}
	return slices.Clone(h.req.Cases), nil
}

// Put stages a write to this plugin's private namespace for host approval.
func (h *Host) Put(key string, value any) error {
	if h.req.Operation != "command" || !h.allowed("plugin.data.write") {
		return ErrDenied
	}
	if key == "" || len(key) > 64 {
		return errors.New("invalid_key")
	}
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	h.writes[key] = b
	return nil
}

type Handler func(*Host, json.RawMessage) (any, error)
type Plugin struct {
	ID, Version   string
	Permissions   []string
	Read, Command Handler
}

// Serve processes one host projection. No response is committed on failure.
func (p Plugin) Serve(input io.Reader, output io.Writer) error {
	b, err := io.ReadAll(io.LimitReader(input, MaxMessage+1))
	if err != nil {
		return err
	}
	var r request
	if len(b) > MaxMessage || json.Unmarshal(b, &r) != nil || r.Contract != 1 || p.ID == "" || p.Version == "" || r.ID != p.ID || r.Version != p.Version || r.Workspace.ID == "" {
		return errors.New("invalid_request")
	}
	h := &Host{req: r, permissions: p.Permissions, writes: make(map[string]json.RawMessage)}
	if !h.allowed("workspace.read") || slices.Contains(p.Permissions, "org.analysis.read") && !h.allowed("org.analysis.read") {
		return ErrDenied
	}
	handler := p.Read
	switch r.Operation {
	case "read":
	case "command":
		if !h.allowed("plugin.data.write") || r.RequestID == "" {
			return ErrDenied
		}
		handler = p.Command
	default:
		return errors.New("unknown_operation")
	}
	if handler == nil {
		return errors.New("missing_handler")
	}
	data, err := handler(h, r.Payload)
	if err != nil {
		return err
	}
	b, err = json.Marshal(struct {
		Contract  int                        `json:"contract_version"`
		RequestID string                     `json:"request_id,omitempty"`
		Data      any                        `json:"data"`
		Writes    map[string]json.RawMessage `json:"writes,omitempty"`
	}{1, r.RequestID, data, h.writes})
	if err != nil {
		return err
	}
	if len(b) > MaxMessage {
		return errors.New("response_too_large")
	}
	_, err = output.Write(b)
	return err
}

var id, version, permissions string

// Release uses the linker values supplied to both WASI builds and local tests.
func Release(read, command Handler) Plugin {
	return Plugin{ID: id, Version: version, Permissions: strings.Split(permissions, ","), Read: read, Command: command}
}
