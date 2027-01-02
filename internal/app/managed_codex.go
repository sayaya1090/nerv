package app

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync/atomic"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var errManagedScope = errors.New("codex_scope_denied")

func (s *Service) WithManagedCodex(m port.ManagedCodex) {
	if m != nil {
		s.managedCodex.CompareAndSwap(nil, &m)
	}
}

func (s *Service) managedProfile(ctx context.Context, b port.ManagedBinding) (zone.EndpointProfile, error) {
	var empty zone.EndpointProfile
	if b.Workspace == "" || b.Seat == "" || b.Profile == "" || b.Model == "" {
		return empty, errManagedScope
	}
	if _, ok := s.Workspace(b.Workspace); !ok {
		return empty, errManagedScope
	}
	seats, err := s.ListSeats(ctx, zone.Open)
	if err != nil {
		return empty, errManagedScope
	}
	st, ok := seats[b.Seat]
	if !ok || st.Delegate != "codex" || s.prepareWorkSeat(b.Workspace, zone.Open, st) != nil || s.IsSeatProvisionIncomplete(ctx, zone.Open, b.Seat) {
		return empty, errManagedScope
	}
	// Managed inquiries do not call Delegate.Consult. Honor the runtime
	// slot here as well, including every recheck during a running turn.
	d := s.delegates[st.Delegate]
	if d == nil {
		return empty, errors.New("codex_runtime_unavailable")
	}
	if reporter, ok := d.(port.RuntimeReporter); ok {
		if runtime, managed := reporter.RuntimePlugin(); managed && !runtime.Available {
			return empty, errors.New("codex_runtime_unavailable")
		}
	}
	if st.EndpointProfile == "" {
		return empty, errors.New("codex_endpoint_missing")
	}
	if st.EndpointProfile != b.Profile {
		return empty, errManagedScope
	}
	ep, err := s.resolveSeatEndpoint(zone.Open, b.Profile)
	if err != nil {
		for _, code := range []string{"codex_domain_denied", "codex_model_unsupported", "codex_auth_unsupported"} {
			if strings.HasPrefix(err.Error(), code+":") {
				return empty, errors.New(code)
			}
		}
	}
	if err != nil || ep == nil {
		return empty, errors.New("codex_endpoint_missing")
	}
	if ep.AuthMode != zone.AuthModeManagedCodex || ep.ValidateOpenCodex() != nil {
		return empty, errors.New("codex_auth_unsupported")
	}
	model, ok := ep.ResolveModel(st.Model)
	if !ok || model.Name != b.Model || strings.TrimSpace(b.Model) != b.Model {
		return empty, errors.New("codex_model_unsupported")
	}
	return *ep, nil
}

func (s *Service) ManageOpenCodex(ctx context.Context, b port.ManagedBinding, action string) (port.ManagedStatus, error) {
	var ep zone.EndpointProfile
	var err error
	// An administrator must still be able to revoke after removing a seat/profile.
	if action != "revoke" {
		ep, err = s.managedProfile(ctx, b)
		if err != nil {
			return port.ManagedStatus{}, err
		}
	}
	m := s.managedCodex.Load()
	if m == nil {
		return port.ManagedStatus{}, errors.New("codex_broker_unavailable")
	}
	return (*m).Control(ctx, b, action, ep)
}

func (s *Service) managedInquiry(ctx context.Context, ws string, req port.ConsultRequest) (port.RunOutput, error) {
	if req.Zone != zone.Open || req.Endpoint == nil || req.DisableSandbox {
		return port.RunOutput{}, errManagedScope
	}
	model, ok := req.Endpoint.ResolveModel(req.Model)
	if !ok {
		return port.RunOutput{}, errors.New("codex_model_unsupported")
	}
	b := port.ManagedBinding{Workspace: ws, Seat: req.SeatID, Profile: req.Endpoint.Name, Model: model.Name}
	check := func() error {
		ep, err := s.managedProfile(ctx, b)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(ep, *req.Endpoint) {
			return errManagedScope
		}
		return ctx.Err()
	}
	if err := check(); err != nil {
		return port.RunOutput{}, err
	}
	m := s.managedCodex.Load()
	if m == nil {
		return port.RunOutput{}, errors.New("codex_subscription_missing")
	}
	// Never forward the general-purpose MCP surface. A scheduled or manual
	// routine may write its configured artifact once, in its own namespace.
	var publish port.PeerTools
	if rc, ok := routineRunContextFrom(ctx); ok && rc.WorkspaceID == ws && rc.artifactTarget != "" {
		original := port.CasePeerTools(ctx)
		var used atomic.Bool
		publish = func(call context.Context, name string, raw json.RawMessage) (any, error) {
			var args struct{ Name, Content string }
			if original == nil || name != "nerv_hub_publish_artifact" || json.Unmarshal(raw, &args) != nil || args.Name != rc.artifactTarget || strings.Contains(args.Name, "@") || check() != nil {
				return nil, errManagedScope
			}
			seats, err := s.ListSeats(call, zone.Open)
			if err != nil || !seats[b.Seat].CanPublishArtifact(args.Name) || !used.CompareAndSwap(false, true) {
				return nil, errManagedScope
			}
			body, _ := json.Marshal(map[string]string{"name": args.Name, "content": args.Content})
			return original(call, name, body)
		}
	}
	return (*m).Research(port.WithOutputCallback(port.WithPeerTools(ctx, publish), req.OnOutput), b, *req.Endpoint, req.Prompt, check)
}
