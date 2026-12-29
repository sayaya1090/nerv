package app

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

type genericStageEvent struct {
	WorkspaceID string `json:"workspace_id"`
	delivery.GenericCommand
}

func (s *Service) GenericStage(ctx context.Context, ws, id string) (delivery.GenericStage, int64, error) {
	stages, seq, err := s.replayGenericStages(ctx, ws, id)
	return stages[id], seq, err
}

func (s *Service) ListGenericStages(ctx context.Context, ws string) ([]delivery.GenericStage, error) {
	stages, _, err := s.replayGenericStages(ctx, ws, "")
	if err != nil {
		return nil, err
	}
	out := make([]delivery.GenericStage, 0, len(stages))
	for _, id := range slices.Sorted(maps.Keys(stages)) {
		out = append(out, stages[id])
	}
	return out, nil
}

// Replay accepted commands so a malformed event cannot synthesize approval.
func (s *Service) replayGenericStages(ctx context.Context, ws, id string) (map[string]delivery.GenericStage, int64, error) {
	stages := map[string]delivery.GenericStage{}
	events, err := s.store.ReadGlobal(ctx, zone.Secure, zone.Secure, 0)
	if err != nil {
		return nil, 0, err
	}
	var seq int64
	for _, ev := range events {
		seq = ev.Seq
		if ev.Type != ledger.GenericStageChanged {
			continue
		}
		var fact genericStageEvent
		if err = json.Unmarshal(ev.Data, &fact); err != nil {
			return nil, 0, err
		}
		if fact.WorkspaceID != ws || id != "" && fact.ID != id {
			continue
		}
		stages[fact.ID], err = stages[fact.ID].Transition(ws, fact.GenericCommand)
		if err != nil {
			return nil, 0, errors.New("invalid generic stage history")
		}
	}
	return stages, seq, nil
}

func (s *Service) ChangeGenericStage(ctx context.Context, ws, actor string, cmd delivery.GenericCommand) (delivery.GenericStage, error) {
	return s.appendGenericStage(ctx, ws, actor, cmd, false)
}

// ChangePackageStage requires the scoped host grant while the host serializes
// command dispatch with package removal and revocation.
func (s *Service) ChangePackageStage(ctx context.Context, ws, actor string, cmd delivery.GenericCommand, authorized func() bool) (delivery.GenericStage, error) {
	if authorized == nil || !authorized() {
		return delivery.GenericStage{}, ErrCapabilityDenied
	}
	return s.appendGenericStage(ctx, ws, actor, cmd, true)
}

func (s *Service) appendGenericStage(ctx context.Context, ws, actor string, cmd delivery.GenericCommand, packageAuthorized bool) (delivery.GenericStage, error) {
	state, seq, err := s.GenericStage(ctx, ws, cmd.ID)
	if err != nil {
		return state, err
	}
	next, err := state.Transition(ws, cmd)
	if err != nil {
		return state, err
	}
	data, err := json.Marshal(genericStageEvent{ws, cmd})
	if err != nil {
		return state, err
	}
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	if _, ok := s.workspaces[ws]; !ok || actor == "" {
		return state, ErrCapabilityDenied
	}
	if !packageAuthorized {
		snap := c.Snapshot{Features: s.capabilities.Catalog(c.Workspace, nil)}
		if !ResolveCapabilities(snap, map[string]c.Selection{"stages": {Enabled: true, Options: map[string]string{"stage_kind": "generic"}}}).Valid() {
			return state, ErrCapabilityDenied
		}
	}
	if err = ctx.Err(); err != nil {
		return state, err
	}
	err = s.appendGlobalCAS(ctx, zone.Secure, seq, ledger.Event{Type: ledger.GenericStageChanged, Actor: ledger.Actor{Kind: "manager", ID: actor}, Data: data})
	if err != nil {
		return state, err
	}
	return next, nil
}
