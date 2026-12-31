package plugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestHost(t *testing.T) {
	for _, tc := range []struct {
		name, op          string
		declared, granted []string
		want              error
	}{
		{"read", "read", []string{"workspace.read", "case.read"}, []string{"workspace.read", "case.read"}, nil},
		{"revoked", "read", []string{"workspace.read", "case.read"}, []string{"workspace.read"}, ErrDenied},
		{"undeclared", "read", []string{"workspace.read"}, []string{"workspace.read", "case.read"}, ErrDenied},
		{"no workspace", "read", []string{"workspace.read"}, nil, ErrDenied},
		{"command", "command", []string{"workspace.read", "plugin.data.write"}, []string{"workspace.read", "plugin.data.write"}, nil},
		{"no write", "command", []string{"workspace.read", "plugin.data.write"}, []string{"workspace.read"}, ErrDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := Plugin{ID: "ext-demo", Version: "1.0.0", Permissions: tc.declared,
				Read: func(h *Host, b json.RawMessage) (any, error) {
					if h.Workspace().ID != "qa" || h.Put("k", 1) != ErrDenied {
						t.Fatal("scope")
					}
					return h.Cases()
				}, Command: func(h *Host, b json.RawMessage) (any, error) { return true, h.Put("k", 1) }}
			raw, _ := json.Marshal(request{Contract: 1, ID: p.ID, Version: p.Version, Workspace: Workspace{ID: "qa"}, Grants: tc.granted, Operation: tc.op, RequestID: "abc", Cases: []Case{{ID: "one"}}})
			var out bytes.Buffer
			err := p.Serve(bytes.NewReader(raw), &out)
			if !errors.Is(err, tc.want) || err != nil && out.Len() != 0 {
				t.Fatal(err, out.String())
			}
			if err == nil && (tc.op == "read" && !strings.Contains(out.String(), "one") || tc.op == "command" && !strings.Contains(out.String(), `"writes":{"k":1}`)) {
				t.Fatal(out.String())
			}
		})
	}
}
func TestNoPartialResult(t *testing.T) {
	p := Plugin{ID: "ext-demo", Version: "1.0.0", Permissions: []string{"workspace.read", "plugin.data.write"}, Command: func(h *Host, _ json.RawMessage) (any, error) { h.Put("k", 1); return nil, errors.New("abort") }}
	req := request{Contract: 1, ID: p.ID, Version: p.Version, Workspace: Workspace{ID: "qa"}, Grants: p.Permissions, Operation: "command", RequestID: "abc"}
	raw, _ := json.Marshal(req)
	for _, in := range []string{string(raw), strings.Replace(string(raw), p.ID, "ext-other", 1), strings.Repeat(" ", MaxMessage) + string(raw)} {
		var out bytes.Buffer
		if p.Serve(strings.NewReader(in), &out) == nil || out.Len() != 0 {
			t.Fatal("partial response")
		}
	}
}

func TestAnalysisRequiresGrant(t *testing.T) {
	p := Plugin{ID: "ext-demo", Version: "1.0.0", Permissions: []string{"workspace.read", "org.analysis.read"}, Read: func(*Host, json.RawMessage) (any, error) { t.Fatal("read called without grant"); return nil, nil }}
	b, _ := json.Marshal(request{Contract: 1, ID: p.ID, Version: p.Version, Workspace: Workspace{ID: "test"}, Operation: "read", Grants: []string{"workspace.read"}})
	var out bytes.Buffer
	if err := p.Serve(bytes.NewReader(b), &out); err != ErrDenied || out.Len() != 0 {
		t.Fatal(err, out.String())
	}
}
