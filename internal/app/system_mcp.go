package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// UICommandType classifies interactive console UI commands emitted by nerv_ui_guide / nerv_render_diagram.
type UICommandType string

const (
	UICmdNavigate  UICommandType = "navigate"
	UICmdHighlight UICommandType = "highlight"
	UICmdAttention UICommandType = "attention"
	UICmdScroll    UICommandType = "scroll"
	UICmdNotify    UICommandType = "notify"
	UICmdFill      UICommandType = "fill"
	UICmdDiagram   UICommandType = "diagram"
)

// NormalizeUICommandType trims whitespace and lowercases a raw UI command type.
func NormalizeUICommandType(raw string) UICommandType {
	return UICommandType(strings.ToLower(strings.TrimSpace(raw)))
}

// Valid reports whether t is a recognized UICommandType enum value.
func (t UICommandType) Valid() bool {
	switch t {
	case UICmdNavigate, UICmdHighlight, UICmdAttention, UICmdScroll, UICmdNotify, UICmdFill, UICmdDiagram:
		return true
	default:
		return false
	}
}

type UICommand struct {
	LabelKey      string   `json:"label_key,omitempty"`
	FieldOrder    []string `json:"field_order,omitempty"`
	CommandID     string   `json:"command_id,omitempty"`
	ActionID      string   `json:"action_id,omitempty"`
	StageID       string   `json:"stage_id,omitempty"`
	MilestoneID   string   `json:"milestone_id,omitempty"`
	PluginID      string   `json:"plugin_id,omitempty"`
	PluginVersion string   `json:"plugin_version,omitempty"`
	WorkspaceID   string   `json:"workspace_id,omitempty"`

	Type        UICommandType     `json:"type"`                  // navigate | highlight | attention | scroll | notify | fill | diagram
	Path        string            `json:"path,omitempty"`        // internal console path for navigate (e.g. /releases)
	Selector    string            `json:"selector,omitempty"`    // canonical CSS selector
	TargetID    string            `json:"target_id,omitempty"`   // domain ID (REL-42, CASE-18, etc.)
	Style       string            `json:"style,omitempty"`       // coachmark | spotlight | pulse
	Message     string            `json:"message,omitempty"`     // coachmark / spotlight / notify text
	Position    string            `json:"position,omitempty"`    // top | bottom | left | right
	Level       string            `json:"level,omitempty"`       // info | warning | error (for notify)
	Description string            `json:"description,omitempty"` // human-readable step description
	Value       string            `json:"value,omitempty"`       // single value for fill (paired with selector)
	Fields      map[string]string `json:"fields,omitempty"`      // multi-field selector->value map for fill
}

// UIGuideEvent is emitted immediately when an agent invokes nerv_ui_guide or nerv_render_diagram
// so the web console can push interactive UI commands over WebSocket without waiting for turn completion.
type UIGuideEvent struct {
	Zone        zone.Zone   `json:"zone"`
	WorkspaceID string      `json:"workspace_id,omitempty"`
	SeatID      string      `json:"seat_id"`
	SessionID   string      `json:"session_id,omitempty"`
	InquiryID   string      `json:"inquiry_id,omitempty"`
	RequestID   string      `json:"request_id,omitempty"`
	GuideSeq    int         `json:"guide_seq"`
	Commands    []UICommand `json:"commands"`
}

type uiCommandCollectorKey struct{}

type uiCommandCollector struct {
	live  bool
	mu    sync.Mutex
	cmds  []UICommand
	seq   int
	onAdd func(seq int, cmds []UICommand)
}

func (c *uiCommandCollector) add(cmds ...UICommand) int {
	c.mu.Lock()
	var added []UICommand
	for _, cmd := range cmds {
		if len(c.cmds) >= 20 {
			break
		}
		c.cmds = append(c.cmds, cmd)
		added = append(added, cmd)
	}
	var seq int
	var cb func(int, []UICommand)
	if len(added) > 0 && c.onAdd != nil {
		c.seq++
		seq = c.seq
		cb = c.onAdd
	}
	c.mu.Unlock()
	if cb != nil {
		cb(seq, added)
	}
	return len(added)
}

func (c *uiCommandCollector) snapshot() []UICommand {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.cmds) == 0 {
		return nil
	}
	return slices.Clone(c.cmds)
}

func withUICommandCollector(ctx context.Context, col *uiCommandCollector) context.Context {
	return context.WithValue(ctx, uiCommandCollectorKey{}, col)
}

// MCPCallerScope binds the authenticated operator's workspace and role to an MCP turn
// so read and write MCP tools enforce the exact same workspace isolation as the web API.
type MCPCallerScope struct {
	WorkspaceID        string
	Role               zone.CallerRole // RoleNodeAdmin, RoleAdmin, RoleOperator, RoleViewer, ""
	CaseID             string
	VerificationTarget *caseflow.VerificationTarget
}

type mcpCallerScopeKey struct{}

// WithMCPCallerScope attaches caller workspace/role scope to ctx for MCP tool authorization.
func WithMCPCallerScope(ctx context.Context, scope MCPCallerScope) context.Context {
	return context.WithValue(ctx, mcpCallerScopeKey{}, scope)
}

func mcpCallerScopeFrom(ctx context.Context) (MCPCallerScope, bool) {
	sc, ok := ctx.Value(mcpCallerScopeKey{}).(MCPCallerScope)
	return sc, ok
}

// mcpScopedWorkspace returns the bound workspace and role when the MCP turn is restricted
// to a specific workspace (i.e. non-node-admin workspace user, or explicit workspace scope).
func (s *Service) mcpScopedWorkspace(ctx context.Context) (workspace.Workspace, zone.CallerRole, bool) {
	sc, ok := mcpCallerScopeFrom(ctx)
	if !ok {
		return workspace.Workspace{}, "", false
	}
	wsID := strings.TrimSpace(sc.WorkspaceID)
	role := zone.NormalizeCallerRole(string(sc.Role))
	if wsID == "" || role == zone.RoleNodeAdmin {
		return workspace.Workspace{}, role, false
	}
	ws, exists := s.Workspace(wsID)
	if !exists {
		return workspace.Workspace{ID: wsID}, role, true
	}
	return ws, role, true
}

// mcpChangeRecord captures a verified mutating MCP tool result for SeatInquiry.
type mcpChangeRecord struct {
	Target  string
	Summary string
	Path    string
}

type mcpChangeCollectorKey struct{}

type mcpChangeCollector struct {
	mu   sync.Mutex
	last *mcpChangeRecord
}

func (c *mcpChangeCollector) record(target, summary, path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.last = &mcpChangeRecord{
		Target:  strings.TrimSpace(target),
		Summary: strings.TrimSpace(summary),
		Path:    strings.TrimSpace(path),
	}
}

func (c *mcpChangeCollector) snapshot() *mcpChangeRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.last == nil {
		return nil
	}
	cp := *c.last
	return &cp
}

func withMCPChangeCollector(ctx context.Context, col *mcpChangeCollector) context.Context {
	return context.WithValue(ctx, mcpChangeCollectorKey{}, col)
}

func recordMCPChange(ctx context.Context, target, summary, path string) {
	if col, ok := ctx.Value(mcpChangeCollectorKey{}).(*mcpChangeCollector); ok && col != nil {
		col.record(target, summary, path)
	}
}

// handleSystemMCP is implemented in system_mcp_registry.go via the declarative SystemMCPToolSpec table.

func normalizeGuideSelector(sel string) string {
	s := strings.TrimSpace(sel)
	for len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}

var sensitiveFillValuePatterns = []*regexp.Regexp{
	regexp.MustCompile(`nerv_(?:sec|open|tok|key)_[A-Za-z0-9._-]{8,}`),
	regexp.MustCompile(`gh[pousr]_[A-Za-z0-9_]{16,}`),
	regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`),
	regexp.MustCompile(`glpat-[A-Za-z0-9_-]{16,}`),
	regexp.MustCompile(`sk-(?:proj-|live-|test-)?[A-Za-z0-9_-]{20,}`),
	regexp.MustCompile(`AIza[0-9A-Za-z_-]{30,}`),
	regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`),
	regexp.MustCompile(`(?i)\b(?:bearer|basic)\s+[A-Za-z0-9._~+/=-]{16,}`),
}

func isSensitiveFillSelector(sel string) bool {
	low := strings.ToLower(normalizeGuideSelector(sel))
	for _, kw := range []string{"password", "passwd", "secret", "credential", "api-key", "apikey", "private-key", "private_key", "token", "bearer", "cookie", "authorization"} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func isSensitiveFillValue(val string, secrets []string) bool {
	if val == "" {
		return false
	}
	if len(secrets) > 0 && zone.RedactSecrets(val, secrets...) != val {
		return true
	}
	for _, pat := range sensitiveFillValuePatterns {
		if pat.MatchString(val) {
			return true
		}
	}
	return false
}

func (s *Service) mcpUIGuide(ctx context.Context, args json.RawMessage) (any, error) {
	var a struct {
		Commands []UICommand `json:"commands"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, fmt.Errorf("invalid ui guide arguments: %w", err)
	}
	if len(a.Commands) == 0 {
		return nil, errors.New("commands array must not be empty")
	}
	if len(a.Commands) > 20 {
		return nil, errors.New("at most 20 commands")
	}
	var accepted []UICommand
	for _, raw := range a.Commands {
		cmd := UICommand{
			ActionID:      raw.ActionID,
			StageID:       raw.StageID,
			MilestoneID:   raw.MilestoneID,
			PluginID:      strings.TrimSpace(raw.PluginID),
			PluginVersion: strings.TrimSpace(raw.PluginVersion),
			Type:          NormalizeUICommandType(string(raw.Type)),
			Path:          strings.TrimSpace(raw.Path),
			Selector:      normalizeGuideSelector(raw.Selector),
			TargetID:      strings.TrimSpace(raw.TargetID),
			Style:         strings.ToLower(strings.TrimSpace(raw.Style)),
			Message:       strings.TrimSpace(raw.Message),
			Position:      strings.ToLower(strings.TrimSpace(raw.Position)),
			Level:         strings.ToLower(strings.TrimSpace(raw.Level)),
			Description:   strings.TrimSpace(raw.Description),
			Value:         raw.Value,
			Fields:        raw.Fields,
		}
		isPluginAction, pluginErr := s.resolvePluginGuideCommand(ctx, &cmd)
		if pluginErr != nil {
			return nil, pluginErr
		}
		if !isPluginAction {
			cmd.Fields = nil
			if err := resolveGuideAction(&cmd); err != nil {
				return nil, err
			}
		}
		switch cmd.Type {
		case UICmdNavigate:
			if !strings.HasPrefix(cmd.Path, "/") || strings.HasPrefix(cmd.Path, "//") || strings.Contains(cmd.Path, "\\") || strings.Contains(cmd.Path, "..") || strings.Contains(cmd.Path, "://") {
				return nil, fmt.Errorf("invalid navigate path %q", cmd.Path)
			}
		case UICmdHighlight, UICmdScroll:
			if !isPluginAction && cmd.Selector == "" && cmd.TargetID == "" {
				return nil, fmt.Errorf("%s requires selector or target_id", cmd.Type)
			}
		case UICmdAttention:
			if !isPluginAction && cmd.Selector == "" && cmd.TargetID == "" {
				return nil, errors.New("attention requires selector or target_id")
			}
			if cmd.Style == "" {
				cmd.Style = "coachmark"
			}
		case UICmdNotify:
			if cmd.Message == "" {
				return nil, errors.New("notify requires message")
			}
			if cmd.Level == "" {
				cmd.Level = "info"
			}
		case UICmdFill:
			if len(raw.Fields) > 0 {
				if len(raw.Fields) > 20 {
					return nil, errors.New("fill fields cannot exceed 20 entries per command")
				}
				cleaned := make(map[string]string, len(raw.Fields))
				for k, v := range raw.Fields {
					sel := normalizeGuideSelector(k)
					if sel == "" {
						return nil, errors.New("fill fields contains empty selector")
					}
					if isSensitiveFillSelector(sel) {
						return nil, fmt.Errorf("refusing to fill sensitive field %q", sel)
					}
					if len(v) > 8192 {
						return nil, fmt.Errorf("fill value for %q exceeds 8192 bytes", sel)
					}
					if _, exists := cleaned[sel]; exists {
						return nil, errors.New("duplicate fill selector")
					}
					cleaned[sel] = v
				}
				cmd.Fields = cleaned
			} else {
				if cmd.Selector == "" {
					return nil, errors.New("fill requires selector (with value) or non-empty fields map")
				}
				if isSensitiveFillSelector(cmd.Selector) {
					return nil, fmt.Errorf("refusing to fill sensitive field %q", cmd.Selector)
				}
				if len(cmd.Value) > 8192 {
					return nil, fmt.Errorf("fill value for %q exceeds 8192 bytes", cmd.Selector)
				}
			}
		default:
			return nil, fmt.Errorf("unsupported ui command type %q", cmd.Type)
		}
		accepted = append(accepted, cmd)
	}
	return s.dispatchGuide(ctx, accepted), nil
}

func (s *Service) mcpRenderDiagram(ctx context.Context, args json.RawMessage) (any, error) {
	var a struct {
		Title   string `json:"title"`
		Mermaid string `json:"mermaid"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, fmt.Errorf("invalid diagram arguments: %w", err)
	}
	src := strings.TrimSpace(a.Mermaid)
	src = strings.TrimPrefix(src, "```mermaid")
	src = strings.TrimPrefix(src, "```")
	src = strings.TrimSuffix(src, "```")
	src = strings.TrimSpace(src)
	if src == "" {
		return nil, errors.New("mermaid source is required")
	}
	if len(src) > 32768 {
		return nil, errors.New("mermaid source exceeds 32 KiB limit")
	}
	cmd := UICommand{
		Type:        UICmdDiagram,
		Description: strings.TrimSpace(a.Title),
		Message:     src,
	}
	if col, ok := ctx.Value(uiCommandCollectorKey{}).(*uiCommandCollector); ok && col != nil {
		col.add(cmd)
	}
	return map[string]any{
		"rendered": true,
		"title":    cmd.Description,
	}, nil
}
