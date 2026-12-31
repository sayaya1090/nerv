package app

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/docs"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

type guideAction struct {
	Path     string `json:"path"`
	Selector string `json:"selector"`
	Key      string `json:"key"`
	Ko       string `json:"ko"`
	En       string `json:"en"`
}

var guideActions = func() map[string]guideAction {
	data, err := docs.FS.ReadFile("guide-actions.json")
	if err != nil {
		panic(err)
	}
	var actions map[string]guideAction
	if err = json.Unmarshal(data, &actions); err != nil {
		panic(err)
	}
	return actions
}()

func resolveGuideAction(c *UICommand) error {
	if c.MilestoneID != "" && c.ActionID != "release.rerun" {
		return errors.New("milestone_id requires release.rerun")
	}
	if c.ActionID == "" {
		return nil
	}
	a, ok := guideActions[c.ActionID]
	if !ok || c.Type == UICmdNotify {
		return errors.New("invalid guide action")
	}
	stageAction := c.ActionID == "release.deploy" || c.ActionID == "release.request" || c.ActionID == "release.rerun"
	if stageAction != (c.StageID != "") || (stageAction && c.Type == UICmdNavigate) {
		return errors.New("stage_id requires a stage action and release target")
	}
	if c.Type == UICmdFill && (len(c.Fields) > 0 || !strings.HasPrefix(a.Selector, "md-outlined-text-field.")) {
		return errors.New("invalid fill action")
	}
	if strings.Contains(a.Path, "{id}") {
		if c.TargetID == "" || c.TargetID == "." || c.TargetID == ".." {
			return errors.New("action requires target_id")
		}
	} else if c.TargetID != "" {
		return errors.New("unexpected target_id")
	}
	c.Path = strings.ReplaceAll(a.Path, "{id}", url.PathEscape(c.TargetID))
	c.Selector = a.Selector
	c.LabelKey = a.Key
	return nil
}

type GuideResult struct {
	CommandID string   `json:"command_id"`
	Status    string   `json:"status"`
	Locale    string   `json:"locale,omitempty"`
	Label     string   `json:"label,omitempty"`
	Fields    []string `json:"fields,omitempty"`
}

func validGuideStatus(status string) bool {
	switch status {
	case "success", "missing", "duplicate", "forbidden", "disabled", "cancelled", "timeout", "mismatch", "dirty", "hidden":
		return true
	}
	return false
}

// Acknowledgements carry only enumerated statuses in selector order. Never
// forward browser text to the model. Labels come from the embedded packs.
func (s *Service) AcknowledgeGuide(r GuideResult) {
	pending, ok := s.guidePending.Load(r.CommandID)
	if !ok || (!validGuideStatus(r.Status) && r.Status != "partial") || len(r.Fields) > 20 {
		return
	}
	for _, status := range r.Fields {
		if !validGuideStatus(status) {
			return
		}
	}
	if r.Locale != "en" && r.Locale != "ko" {
		r.Locale = ""
	}
	r.Label = ""
	select {
	case pending.(chan GuideResult) <- r:
	default:
	}
}

func (s *Service) dispatchGuide(ctx context.Context, cmds []UICommand) map[string]any {
	col, _ := ctx.Value(uiCommandCollectorKey{}).(*uiCommandCollector)
	results := make([]GuideResult, len(cmds))
	replies := make(chan GuideResult, len(cmds))
	for i := range cmds {
		id := rand.Text()
		cmds[i].CommandID = id
		for key := range cmds[i].Fields {
			cmds[i].FieldOrder = append(cmds[i].FieldOrder, key)
		}
		slices.Sort(cmds[i].FieldOrder)
		results[i] = GuideResult{CommandID: id, Status: "unconfirmed"}
		if col != nil && col.live {
			s.guidePending.Store(id, replies)
			defer s.guidePending.Delete(id)
		}
	}
	n := 0
	if col != nil {
		n = col.add(cmds...)
	}
	for i := range cmds {
		if i >= n {
			results[i].Status = "not_queued"
		}
		cmds[i].Value = ""
		if cmds[i].Type == UICmdFill {
			cmds[i].Message = ""
			cmds[i].Description = ""
		}
		cmds[i].Fields = nil
	}
	if col != nil && col.live && n > 0 {
		timer := time.NewTimer(20 * time.Second)
		defer timer.Stop()
	wait:
		for remaining := n; remaining > 0; {
			select {
			case <-ctx.Done():
				break wait
			case <-timer.C:
				break wait
			case r := <-replies:
				for i, c := range cmds[:n] {
					if c.CommandID != r.CommandID || results[i].Status != "unconfirmed" {
						continue
					}
					if c.Type == UICmdFill {
						count := max(1, len(c.FieldOrder))
						if len(r.Fields) != count {
							continue
						}
						r.Status = r.Fields[0]
						for _, st := range r.Fields {
							if st != r.Status {
								r.Status = "partial"
								break
							}
						}
					} else if len(r.Fields) > 0 || r.Status == "partial" {
						continue
					}
					if r.Status == "success" && c.ActionID != "" && c.Type != UICmdNavigate {
						if c.PluginID != "" {
							if _, act, ok := s.findPluginGuideAction(ctx, c.ActionID, c.PluginID, c.PluginVersion); ok {
								switch r.Locale {
								case "ko":
									r.Label = act.Ko
								case "en":
									r.Label = act.En
								}
							}
						} else {
							a := guideActions[c.ActionID]
							switch r.Locale {
							case "ko":
								r.Label = a.Ko
							case "en":
								r.Label = a.En
							}
						}
					}
					results[i] = r
					remaining--
				}
			}
		}
	}
	for i, c := range cmds {
		if c.PluginID == "" {
			continue
		}
		s.recordPluginGuideAudit(PluginGuideAuditRecord{
			At:            time.Now().UTC(),
			WorkspaceID:   c.WorkspaceID,
			PluginID:      c.PluginID,
			PluginVersion: c.PluginVersion,
			ActionID:      c.ActionID,
			CommandType:   string(c.Type),
			CommandID:     c.CommandID,
			Status:        results[i].Status,
			Fields:        slices.Clone(results[i].Fields),
		})
	}
	return map[string]any{"queued": n, "commands": cmds, "results": results}
}

func isSafeInternalGuidePath(raw string) bool {
	p := strings.TrimSpace(raw)
	return strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "//") && !strings.Contains(p, "\\") && !strings.Contains(p, "..") && !strings.Contains(p, "://")
}

// buildReplayUICommands builds a sanitized, chronological manual-replay sequence
// separated from auto-execution UICommands. Live command IDs are cleared and
// sensitive selectors or credential/secret values are never persisted for replay.
func buildReplayUICommands(cmds []UICommand, secrets []string) []UICommand {
	if len(cmds) == 0 {
		return nil
	}
	replay := make([]UICommand, 0, len(cmds))
	hasActionable := false
	for _, orig := range cmds {
		cmd := orig
		cmd.CommandID = ""
		cmd.FieldOrder = nil
		cmd.Fields = nil
		switch cmd.Type {
		case UICmdNavigate:
			if !isSafeInternalGuidePath(cmd.Path) {
				continue
			}
			replay = append(replay, cmd)
		case UICmdFill:
			if cmd.Path != "" && !isSafeInternalGuidePath(cmd.Path) {
				continue
			}
			if len(orig.Fields) > 0 {
				safeFields := make(map[string]string, len(orig.Fields))
				for k, v := range orig.Fields {
					sel := normalizeGuideSelector(k)
					if sel == "" || isSensitiveFillSelector(sel) || isSensitiveFillValue(v, secrets) {
						continue
					}
					safeFields[sel] = v
				}
				if len(safeFields) == 0 {
					continue
				}
				cmd.Fields = safeFields
				cmd.Value = ""
				cmd.FieldOrder = make([]string, 0, len(safeFields))
				for k := range safeFields {
					cmd.FieldOrder = append(cmd.FieldOrder, k)
				}
				slices.Sort(cmd.FieldOrder)
				replay = append(replay, cmd)
				hasActionable = true
			} else {
				sel := normalizeGuideSelector(cmd.Selector)
				if sel == "" || isSensitiveFillSelector(sel) || isSensitiveFillValue(cmd.Value, secrets) {
					continue
				}
				cmd.Selector = sel
				replay = append(replay, cmd)
				hasActionable = true
			}
		case UICmdHighlight, UICmdAttention, UICmdScroll:
			if cmd.Selector == "" && cmd.TargetID == "" {
				continue
			}
			if cmd.Path != "" && !isSafeInternalGuidePath(cmd.Path) {
				continue
			}
			if cmd.Message != "" && len(secrets) > 0 {
				cmd.Message = zone.RedactSecrets(cmd.Message, secrets...)
			}
			if cmd.Description != "" && len(secrets) > 0 {
				cmd.Description = zone.RedactSecrets(cmd.Description, secrets...)
			}
			replay = append(replay, cmd)
			hasActionable = true
		}
	}
	if !hasActionable {
		return nil
	}
	return replay
}
