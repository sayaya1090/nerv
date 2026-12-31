package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/sdk/pluginmanifest"
)

// PluginGuideDescriptor is the host-verified, workspace-scoped guide metadata
// exposed dynamically by an installed, approved external plugin.
type PluginGuideDescriptor struct {
	ContractVersion int                                      `json:"contract_version"`
	PluginID        string                                   `json:"plugin_id"`
	PluginVersion   string                                   `json:"plugin_version"`
	WorkspaceID     string                                   `json:"workspace_id"`
	Route           string                                   `json:"route"`
	Actions         map[string]pluginmanifest.GuideActionSpec `json:"actions"`
	Tutorials       []pluginmanifest.GuideTutorial           `json:"tutorials,omitempty"`
}

// PluginGuideProvider supplies authorized plugin guide descriptors for a workspace.
type PluginGuideProvider interface {
	ListPluginGuides(ctx context.Context, workspaceID string) []PluginGuideDescriptor
}

// PluginGuideAuditRecord records host-side audit entries for plugin UI guide executions.
type PluginGuideAuditRecord struct {
	At            time.Time `json:"at"`
	WorkspaceID   string    `json:"workspace_id"`
	PluginID      string    `json:"plugin_id"`
	PluginVersion string    `json:"plugin_version"`
	ActionID      string    `json:"action_id"`
	CommandType   string    `json:"command_type"`
	CommandID     string    `json:"command_id"`
	Status        string    `json:"status"`
	Fields        []string  `json:"fields,omitempty"`
}

// SetPluginGuideProvider attaches the dynamic plugin guide discovery provider.
func (s *Service) SetPluginGuideProvider(p PluginGuideProvider) {
	if s == nil {
		return
	}
	s.pluginGuideMu.Lock()
	s.pluginGuideProvider = p
	s.pluginGuideMu.Unlock()
}

// PluginGuideAuditSnapshot returns a copy of recorded plugin UI guide audit entries.
func (s *Service) PluginGuideAuditSnapshot() []PluginGuideAuditRecord {
	if s == nil {
		return nil
	}
	s.pluginGuideMu.RLock()
	defer s.pluginGuideMu.RUnlock()
	if len(s.pluginGuideAudit) == 0 {
		return nil
	}
	out := make([]PluginGuideAuditRecord, len(s.pluginGuideAudit))
	copy(out, s.pluginGuideAudit)
	return out
}

func (s *Service) recordPluginGuideAudit(rec PluginGuideAuditRecord) {
	if s == nil || rec.PluginID == "" {
		return
	}
	s.pluginGuideMu.Lock()
	defer s.pluginGuideMu.Unlock()
	if len(s.pluginGuideAudit) >= 200 {
		s.pluginGuideAudit = append(s.pluginGuideAudit[1:], rec)
	} else {
		s.pluginGuideAudit = append(s.pluginGuideAudit, rec)
	}
}

func (s *Service) callerWorkspaceForPluginGuide(ctx context.Context) string {
	if sc, ok := mcpCallerScopeFrom(ctx); ok {
		return strings.TrimSpace(sc.WorkspaceID)
	}
	return ""
}

func (s *Service) listPluginGuides(ctx context.Context) []PluginGuideDescriptor {
	if s == nil {
		return nil
	}
	wsID := s.callerWorkspaceForPluginGuide(ctx)
	if wsID == "" {
		return nil
	}
	s.pluginGuideMu.RLock()
	provider := s.pluginGuideProvider
	s.pluginGuideMu.RUnlock()
	if provider == nil {
		return nil
	}
	return provider.ListPluginGuides(ctx, wsID)
}

func (s *Service) findPluginGuideAction(ctx context.Context, actionID, wantPluginID, wantVersion string) (PluginGuideDescriptor, pluginmanifest.GuideActionSpec, bool) {
	guides := s.listPluginGuides(ctx)
	for _, g := range guides {
		if wantPluginID != "" && g.PluginID != wantPluginID {
			continue
		}
		if wantVersion != "" && g.PluginVersion != wantVersion {
			continue
		}
		if act, ok := g.Actions[actionID]; ok {
			return g, act, true
		}
	}
	return PluginGuideDescriptor{}, pluginmanifest.GuideActionSpec{}, false
}

// resolvePluginGuideCommand resolves a non-core action_id against authorized plugins
// for the caller's workspace. Returns (true, nil) when handled as a plugin action.
func (s *Service) resolvePluginGuideCommand(ctx context.Context, c *UICommand) (bool, error) {
	if c == nil || c.ActionID == "" {
		return false, nil
	}
	if _, isCore := guideActions[c.ActionID]; isCore {
		return false, nil
	}
	g, act, ok := s.findPluginGuideAction(ctx, c.ActionID, c.PluginID, c.PluginVersion)
	if !ok {
		return false, nil
	}
	if c.Type == UICmdNotify || c.Type == UICmdDiagram {
		return true, errors.New("invalid plugin guide command type")
	}
	if c.StageID != "" || c.MilestoneID != "" {
		return true, errors.New("stage_id/milestone_id not valid for plugin guide action")
	}
	if c.Type != UICmdNavigate && !slices.Contains(act.Supports, string(c.Type)) {
		return true, errors.New("unsupported command type for plugin guide action")
	}
	if c.Type == UICmdFill {
		if len(c.Fields) > 0 {
			for k := range c.Fields {
				if pluginmanifest.IsSensitiveGuideField(k) {
					return true, errors.New("refusing to fill sensitive plugin field")
				}
				if len(act.Fields) > 0 && !slices.Contains(act.Fields, k) {
					return true, errors.New("undeclared plugin fill field")
				}
			}
		} else {
			fieldKey := strings.TrimSpace(c.Selector)
			if fieldKey == "" && len(act.Fields) == 1 {
				fieldKey = act.Fields[0]
				c.Selector = fieldKey
			}
			if fieldKey == "" || pluginmanifest.IsSensitiveGuideField(fieldKey) {
				return true, errors.New("invalid or sensitive plugin fill field")
			}
			if len(act.Fields) > 0 && !slices.Contains(act.Fields, fieldKey) {
				return true, errors.New("undeclared plugin fill field")
			}
		}
	}
	c.PluginID = g.PluginID
	c.PluginVersion = g.PluginVersion
	c.WorkspaceID = g.WorkspaceID
	c.Path = g.Route
	c.LabelKey = c.ActionID
	// Never inject core DOM selectors for plugins; target resolution is plugin-owned.
	if c.Type != UICmdFill {
		c.Selector = ""
	}
	return true, nil
}
