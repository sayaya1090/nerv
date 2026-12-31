package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var (
	ErrSettingsDenied  = errors.New("project_settings_denied")
	ErrSettingsStale   = errors.New("revision_conflict")
	ErrSettingsInvalid = errors.New("invalid_project_settings")
	ErrSettingsSave    = errors.New("project_settings_save_failed")
	settingsFields     = []string{"stages", "order", "dependencies", "milestones", "scripts", "workflows", "release_policy", "back_merge"}
)

// The projection deliberately excludes connector credentials, workflow inputs,
// script arguments, verification instructions and repository access grants.
type StageCheck struct {
	ID       string                 `json:"milestone_id"`
	Title    string                 `json:"title"`
	Mode     delivery.MilestoneMode `json:"mode"`
	Script   string                 `json:"script,omitempty"`
	Workflow string                 `json:"workflow,omitempty"`
}
type StageSetting struct {
	ID       string       `json:"id"`
	Name     string       `json:"name"`
	Repo     string       `json:"repo_id"`
	Upstream []string     `json:"upstream_targets"`
	Checks   []StageCheck `json:"milestones"`
	Prefix   string       `json:"release_branch_prefix"`
	Back     string       `json:"back_merge_mode"`
}
type SettingsCommand struct {
	Action   string         `json:"action"`
	Revision string         `json:"expected_revision"`
	Fields   []string       `json:"fields,omitempty"`
	Proposal string         `json:"proposal_id,omitempty"`
	Reason   string         `json:"reason,omitempty"`
	Stages   []StageSetting `json:"stages,omitempty"`
}
type SettingsProposal struct {
	ID       string         `json:"id"`
	Base     string         `json:"base"`
	Before   []StageSetting `json:"before"`
	After    []StageSetting `json:"after"`
	Reason   string         `json:"reason"`
	Stale    bool           `json:"stale,omitempty"`
	Approval bool           `json:"approval_required"`
	Approver string         `json:"approver,omitempty"`
	Restore  string         `json:"restore_from,omitempty"`
}
type SettingsAudit struct {
	Action         string         `json:"action"`
	Actor          string         `json:"actor"`
	At             string         `json:"at"`
	Reason         string         `json:"reason"`
	Proposal       string         `json:"proposal_id,omitempty"`
	Approver       string         `json:"approver,omitempty"`
	Before         []StageSetting `json:"before,omitempty"`
	After          []StageSetting `json:"after,omitempty"`
	PreviousFields []string       `json:"previous_fields,omitempty"`
	Fields         []string       `json:"fields"`
	Result         string         `json:"result,omitempty"`
}
type SettingsView struct {
	Case      string            `json:"case_id"`
	Workspace string            `json:"workspace_id"`
	Project   string            `json:"project_id"`
	Revision  string            `json:"revision"`
	Fields    []string          `json:"fields"`
	Allowed   []string          `json:"allowed_fields"`
	Stages    []StageSetting    `json:"stages"`
	Active    []string          `json:"active_releases"`
	Effective string            `json:"effective"`
	Pending   *SettingsProposal `json:"pending,omitempty"`
	History   []SettingsAudit   `json:"history"`
}
type settingsRecord struct {
	Workspace string            `json:"workspace_id"`
	Project   string            `json:"project_id"`
	Audit     SettingsAudit     `json:"audit"`
	Pending   *SettingsProposal `json:"pending,omitempty"`
}

type SettingsCatalog struct {
	Workspace workspace.Workspace
	Targets   map[string]delivery.Project
}

// Save runs under the same lock as the ordinary settings editor. It must
// preserve the previous catalog if the conditional audit append fails.
type ProjectSettingsSave func(before, after SettingsCatalog, record func() error) error

func (s *Service) BindProjectSettings(lock sync.Locker, save ProjectSettingsSave) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	s.projectSettingsLock, s.saveProjectSettings = lock, save
}

func DecodeSettingsCommand(r io.Reader) (SettingsCommand, error) {
	var cmd SettingsCommand
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if dec.Decode(&cmd) != nil || dec.Decode(new(any)) != io.EOF || cmd.Action == "" {
		return cmd, ErrSettingsInvalid
	}
	return cmd, nil
}

func (g *peerGroup) caseProjectSettings(ctx context.Context, args json.RawMessage) (any, error) {
	cmd, err := DecodeSettingsCommand(bytes.NewReader(args))
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(g.step, "peer-") || g.owner.Zone != zone.Secure || g.c.Zone != zone.Secure || g.owner.SeatID == "" || g.session == "" || g.c.ParentCase != "" || g.c.WorkspaceID == "" || g.c.ProjectID == "" {
		return nil, ErrSettingsDenied
	}
	return g.svc.projectSettings(ctx, g.c.ID, g.c.WorkspaceID, g.c.ProjectID, g.owner.SeatID, g.session, false, cmd)
}

func (s *Service) ManagerProjectSettings(ctx context.Context, id, ws, actor string, cmd SettingsCommand) (SettingsView, error) {
	return s.projectSettings(ctx, id, ws, "", actor, "", true, cmd)
}

// Workspace.Projects is intentionally hidden from ordinary workspace JSON.
// Include it explicitly so project membership and target order participate in CAS.
func (c SettingsCatalog) Revision() string {
	return settingsHash([]any{c.Workspace, c.Workspace.Projects, c.Targets})
}

func settingsHash(v any) string {
	raw, _ := json.Marshal(v)
	return sha256Hex(raw)
}

func (s *Service) projectSettings(ctx context.Context, id, ws, project, actor, session string, manager bool, cmd SettingsCommand) (SettingsView, error) {
	var empty SettingsView
	s.cfgMu.RLock()
	lock := s.projectSettingsLock
	s.cfgMu.RUnlock()
	if lock == nil || actor == "" || ws == "" {
		return empty, ErrSettingsDenied
	}
	lock.Lock()
	defer lock.Unlock()
	if ctx.Err() != nil {
		return empty, ErrSettingsDenied
	}
	c, events, err := s.LoadCaseWithEvents(ctx, id)
	if err != nil || c == nil || len(events) == 0 || c.Zone != zone.Secure || c.WorkspaceID != ws || c.ProjectID == "" || c.Aborted || s.GetCaseArchive(id, c.Zone, c.Zone).Archived || c.State == caseflow.Closed || c.State == caseflow.Verified || c.ParentCase != "" || c.RemoteHandoff != nil || c.VerificationTarget != nil {
		return empty, ErrSettingsDenied
	}
	if !manager && (project != c.ProjectID || actor != c.AssignedSeat || session != c.AssignedSession || (cmd.Action != "get" && c.State != caseflow.CellRunning)) {
		return empty, ErrSettingsDenied
	}
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return empty, ErrSettingsSave
	}
	secrets := s.collectRuntimeSecretLiterals()
	cmd.Reason = zone.RedactSecrets(strings.TrimSpace(cmd.Reason), secrets...)
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	w, ok := s.workspaces[ws]
	pr := w.Projects[c.ProjectID]
	if !ok || pr.ID != c.ProjectID || (!manager && !slices.Contains(w.Seats, actor)) {
		return empty, ErrSettingsDenied
	}
	catalog := SettingsCatalog{Workspace: w, Targets: s.projects}
	v := SettingsView{Case: id, Workspace: ws, Project: c.ProjectID, Fields: []string{}, Allowed: slices.Clone(settingsFields), Active: []string{}, History: []SettingsAudit{}, Effective: "next_release", Stages: []StageSetting{}}
	for _, target := range pr.Targets {
		p, ok := s.projects[target]
		if !ok || p.Zone != c.Zone || p.WorkspaceID != ws || !slices.Contains(pr.Repositories, p.RepoID) || !slices.Contains(w.Repositories, p.RepoID) {
			return empty, ErrSettingsDenied
		}
		v.Stages = append(v.Stages, stageView(p))
	}
	if !safeStageText(v.Stages, secrets) {
		return empty, ErrSettingsDenied
	}
	for _, r := range rels {
		if r.WorkspaceID == ws && r.Zone == c.Zone && r.State != delivery.ReleaseReleased && r.State != delivery.ReleaseRolledBack && (slices.Contains(pr.Targets, r.ProjectID) || slices.ContainsFunc(r.TargetIDs, func(t string) bool { return slices.Contains(pr.Targets, t) })) {
			v.Active = append(v.Active, r.ReleaseID)
		}
	}
	slices.Sort(v.Active)
	var seq int64
	for _, ev := range events {
		if settingsExpired(ev) {
			v.Fields = []string{}
			v.Pending = nil
			seq = ev.Seq
		}
		if ev.Type != ledger.CaseProjectSettings || ev.Zone != c.Zone {
			continue
		}
		var rec settingsRecord
		if json.Unmarshal(ev.Data, &rec) != nil {
			return empty, ErrSettingsSave
		}
		if rec.Workspace != ws || rec.Project != pr.ID {
			continue
		}
		seq = ev.Seq
		v.History = append(v.History, rec.Audit)
		v.Fields = rec.Audit.Fields
		v.Pending = rec.Pending
	}
	base := settingsHash([]any{catalog.Revision(), v.Active})
	v.Revision = settingsHash([]any{id, ws, pr.ID, base, seq})
	if cmd.Action == "get" {
		if v.Pending != nil {
			v.Pending.Stale = v.Pending.Base != base
		}
		return v, nil
	}
	if cmd.Revision != v.Revision {
		return empty, ErrSettingsStale
	}
	if cmd.Action != "validate" && (cmd.Reason == "" || len(cmd.Reason) > 1000) {
		return empty, ErrSettingsInvalid
	}
	if cmd.Fields != nil && cmd.Action != "grant" || cmd.Stages != nil && cmd.Action != "preview" && cmd.Action != "validate" {
		return empty, ErrSettingsInvalid
	}
	a := SettingsAudit{Action: cmd.Action, Actor: actor, At: time.Now().UTC().Format(time.RFC3339Nano), Reason: cmd.Reason}
	var next *SettingsCatalog
	switch cmd.Action {
	case "grant", "revoke":
		if !manager {
			return empty, ErrSettingsDenied
		}
		if cmd.Action == "grant" && len(cmd.Fields) == 0 {
			return empty, ErrSettingsInvalid
		}
		a.PreviousFields = v.Fields
		v.Fields = []string{}
		for _, f := range cmd.Fields {
			if !slices.Contains(settingsFields, f) || slices.Contains(v.Fields, f) {
				return empty, ErrSettingsInvalid
			}
			v.Fields = append(v.Fields, f)
		}
		v.Pending = nil
		a.Approver = actor
	case "reject":
		if !manager {
			return empty, ErrSettingsDenied
		}
		if v.Pending == nil || v.Pending.ID != cmd.Proposal {
			return empty, ErrSettingsStale
		}
		a.Proposal = cmd.Proposal
		v.Pending = nil
	case "preview", "restore", "validate", "approve", "apply":
		if len(v.Fields) == 0 || cmd.Action == "approve" && !manager || !s.permitsLocked(c.Zone, ws, port.StageExecution, port.RepositoryAccess) {
			return empty, ErrSettingsDenied
		}
		proposal := &SettingsProposal{Base: base, Before: v.Stages, After: cmd.Stages, Reason: cmd.Reason}
		if cmd.Action == "restore" {
			for _, old := range v.History {
				if old.Action == "apply" && old.Proposal == cmd.Proposal && old.Result == catalog.Revision() {
					proposal.After = old.Before
					proposal.Restore = cmd.Proposal
				}
			}
			if proposal.Restore == "" {
				return empty, ErrSettingsStale
			}
		}
		if cmd.Action == "approve" || cmd.Action == "apply" {
			proposal = v.Pending
			if proposal == nil || proposal.ID != cmd.Proposal || proposal.Base != base {
				return empty, ErrSettingsStale
			}
		}
		if !safeStageText(proposal.After, secrets) {
			return empty, ErrSettingsInvalid
		}
		candidate, approval, err := s.planSettings(catalog, pr, proposal.After, v.Fields, proposal.Restore != "", v.Active)
		if err != nil {
			return empty, err
		}
		proposal.Approval = approval
		v.Pending = proposal
		switch cmd.Action {
		case "validate", "preview", "restore":
			proposal.ID = settingsHash([]any{v.Revision, proposal})
			if cmd.Action == "validate" {
				return v, nil
			}
		case "approve":
			if !approval || proposal.Approver != "" {
				return empty, ErrSettingsInvalid
			}
			proposal.Approver = actor
		case "apply":
			if approval && proposal.Approver == "" {
				return empty, ErrSettingsDenied
			}
			next = &candidate
			a.Before, a.After = proposal.Before, proposal.After
			a.Result = candidate.Revision()
			v.Pending = nil
		}
		a.Proposal, a.Approver = proposal.ID, proposal.Approver
	default:
		return empty, ErrSettingsInvalid
	}
	a.Fields = v.Fields
	data, err := json.Marshal(settingsRecord{ws, pr.ID, a, v.Pending})
	if err != nil || len(data) > 512<<10 {
		return empty, ErrSettingsInvalid
	}
	kind := "seat"
	if manager {
		kind = "manager"
	}
	record := func() error {
		if ctx.Err() != nil {
			return ErrSettingsDenied
		}
		return s.appendCaseIfSeq(ctx, id, events[len(events)-1].Seq, ledger.Event{CaseID: id, Zone: c.Zone, Type: ledger.CaseProjectSettings, Actor: ledger.Actor{Kind: kind, ID: actor}, Data: data})
	}
	if next != nil {
		if s.saveProjectSettings == nil {
			return empty, ErrSettingsSave
		}
		if err := s.saveProjectSettings(catalog, *next, record); err != nil {
			return empty, err
		}
		s.projects = next.Targets
		s.workspaces[ws] = next.Workspace
		s.connectorRevision++
		v.Stages = a.After
		base = settingsHash([]any{next.Revision(), v.Active})
	} else if err := record(); err != nil {
		return empty, ErrSettingsStale
	}
	v.History = append(v.History, a)
	v.Revision = settingsHash([]any{id, ws, pr.ID, base, events[len(events)-1].Seq + 1})
	return v, nil
}
func settingsExpired(e ledger.Event) bool {
	switch e.Type {
	case ledger.CaseWorkspaceAssigned, ledger.CaseClosed:
		return true
	case ledger.DecisionResolved:
		var d decisionResolvedPayload
		if json.Unmarshal(e.Data, &d) != nil {
			return true
		}
		return d.Action == "abort_case" || d.Action == "complete_without_changes" || d.Action == "admit_case" && d.ProposalOverride != nil && (d.ProposalOverride.WorkspaceID != "" || d.ProposalOverride.ProjectID != "")
	case ledger.HillMoved:
	default:
		return false
	}
	var h hillMovedPayload
	return json.Unmarshal(e.Data, &h) != nil || h.To == caseflow.Verified || h.To == caseflow.Closed
}
