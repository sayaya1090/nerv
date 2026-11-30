package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// TemplateRoute represents one compatible (Template, Delegate, Endpoint, Zone, Model) pairing ready for provisioning,
// along with the concrete Capabilities jointly supported by its Endpoint, Model, and installed Delegate adapter.
type TemplateRoute struct {
	Template     archetype.ID           `json:"template"`
	Delegate     string                 `json:"delegate"`
	Endpoint     string                 `json:"endpoint"`
	Zone         zone.Zone              `json:"zone"`
	Model        string                 `json:"model"`
	Capabilities []archetype.Capability `json:"capabilities,omitempty"`
}

func matchRequiredCapabilities(required []archetype.Capability, d port.DelegateAdapter) ([]archetype.Capability, error) {
	if d == nil {
		return nil, fmt.Errorf("delegate adapter is not registered")
	}
	runtime, ok := d.(port.TemplateRuntime)
	if !ok {
		return nil, fmt.Errorf("delegate %s does not declare template capabilities", d.Name())
	}
	caps := runtime.TemplateCapabilities()
	for _, reqCap := range required {
		if !slices.Contains(caps, reqCap) {
			return nil, fmt.Errorf("%w: adapter %s lacks capability %s", archetype.ErrTemplateDelegateIncompatible, d.Name(), reqCap)
		}
	}
	return caps, nil
}

// TemplateRoutes computes all valid (Template, Delegate, Endpoint, Zone, Model, Capabilities) pairings visible to reader.
func (s *Service) TemplateRoutes(reader zone.Zone) []TemplateRoute {
	routes := []TemplateRoute{}
	eps := s.endpointsSnapshot()
	fallbackByEP := make(map[string]string, len(eps))
	for _, ep := range eps {
		fallbackByEP[ep.Name] = strings.TrimSpace(ep.FallbackModel)
		if (reader == zone.Open && ep.Zone != zone.Open) || s.checkZoneAllowedByTier(ep.Zone) != nil || !s.isEndpointAuthAvailable(ep) {
			continue
		}
		declaredModels := ep.DeclaredModels()
		for _, spec := range archetype.All() {
			for _, m := range declaredModels {
				for _, name := range ep.Harnesses {
					if !archetype.IsEndpointHarnessProtocolCompatible(ep, name) {
						continue
					}
					modelCaps := archetype.EndpointHarnessModelCapabilities(ep, name, m)
					runtimeCaps, err := matchRequiredCapabilities(spec.RequiredCapabilities, s.delegates[name])
					if err != nil {
						continue
					}
					ns := spec.DefaultNamespace
					if ns == "" {
						ns = "services/**"
					}
					seat := archetype.Seat{
						SeatID:            "candidate",
						ArchetypeID:       spec.ID,
						Zone:              ep.Zone,
						EndpointProfile:   ep.Name,
						Delegate:          name,
						Model:             m.Name,
						AllowedNamespaces: []string{ns},
						ToolPresets:       spec.DefaultPresetsForZone(ep.Zone),
					}
					if archetype.ValidateSeat(seat, ep) != nil {
						continue
					}
					joint := archetype.IntersectCapabilities(modelCaps, runtimeCaps)
					var allowedJoint []archetype.Capability
					for _, c := range joint {
						if spec.AllowsCapability(c) && c.AllowedInZone(ep.Zone) {
							allowedJoint = append(allowedJoint, c)
						}
					}
					routes = append(routes, TemplateRoute{
						Template:     spec.ID,
						Delegate:     name,
						Endpoint:     ep.Name,
						Zone:         ep.Zone,
						Model:        m.Name,
						Capabilities: allowedJoint,
					})
				}
			}
		}
	}
	slices.SortFunc(routes, func(a, b TemplateRoute) int {
		if a.Template != b.Template {
			return strings.Compare(string(a.Template), string(b.Template))
		}
		if a.Endpoint != b.Endpoint {
			return strings.Compare(a.Endpoint, b.Endpoint)
		}
		fb := fallbackByEP[a.Endpoint]
		if fb != "" && (a.Model == fb) != (b.Model == fb) {
			if a.Model == fb {
				return -1
			}
			return 1
		}
		if a.Model != b.Model {
			return strings.Compare(a.Model, b.Model)
		}
		return strings.Compare(a.Delegate, b.Delegate)
	})
	return slices.CompactFunc(routes, func(a, b TemplateRoute) bool {
		return a.Template == b.Template &&
			a.Endpoint == b.Endpoint &&
			a.Zone == b.Zone &&
			a.Model == b.Model &&
			a.Delegate == b.Delegate &&
			slices.Equal(a.Capabilities, b.Capabilities)
	})
}

// NativeTemplateRoutes computes profile-free (Template, Delegate, Zone, Capabilities) pairings
// backed directly by each installed CLI harness's native configuration and authentication (`Endpoint == ""`).
func (s *Service) NativeTemplateRoutes(reader zone.Zone) []TemplateRoute {
	var routes []TemplateRoute
	var delNames []string
	for name, d := range s.delegates {
		if d != nil && strings.TrimSpace(name) != "" {
			delNames = append(delNames, name)
		}
	}
	if len(delNames) == 0 {
		delNames = []string{"magi", "codex", "claude", "agy", "opencode"}
	}
	slices.Sort(delNames)

	candidateZones := []zone.Zone{zone.Secure, zone.Open}
	if reader == zone.Open {
		candidateZones = []zone.Zone{zone.Open}
	}

	for _, z := range candidateZones {
		if s.checkZoneAllowedByTier(z) != nil {
			continue
		}
		for _, spec := range archetype.All() {
			if len(spec.AllowedZones) > 0 && !slices.Contains(spec.AllowedZones, z) {
				continue
			}
			for _, name := range delNames {
				var runtimeCaps []archetype.Capability
				if d := s.delegates[name]; d != nil {
					var err error
					runtimeCaps, err = matchRequiredCapabilities(spec.RequiredCapabilities, d)
					if err != nil {
						continue
					}
				} else {
					runtimeCaps = defaultNativeHarnessCapabilities(name)
					missingReq := false
					for _, reqCap := range spec.RequiredCapabilities {
						if !slices.Contains(runtimeCaps, reqCap) {
							missingReq = true
							break
						}
					}
					if missingReq {
						continue
					}
				}
				var allowedJoint []archetype.Capability
				for _, c := range runtimeCaps {
					if spec.AllowsCapability(c) && c.AllowedInZone(z) {
						allowedJoint = append(allowedJoint, c)
					}
				}
				routes = append(routes, TemplateRoute{
					Template:     spec.ID,
					Delegate:     name,
					Endpoint:     "",
					Zone:         z,
					Model:        "",
					Capabilities: allowedJoint,
				})
			}
		}
	}
	return routes
}

func defaultNativeHarnessCapabilities(name string) []archetype.Capability {
	caps := []archetype.Capability{
		archetype.CapRepoRead,
		archetype.CapCellWrite,
		archetype.CapWebEgress,
		archetype.CapPublish,
	}
	if name == "codex" || name == "opencode" {
		caps = append(caps, archetype.CapVisionInput)
	}
	return caps
}

// SelectNativeTemplateRouteWithCapabilities resolves and validates a profile-free (Delegate, Zone, optional Model)
// pairing using the installed CLI harness's native configuration and authentication (`Endpoint == ""`).
func (s *Service) SelectNativeTemplateRouteWithCapabilities(
	id archetype.ID,
	z zone.Zone,
	delegateName, model string,
	requiredCaps []archetype.Capability,
) (TemplateRoute, error) {
	spec, ok := archetype.Lookup(id)
	if !ok {
		return TemplateRoute{}, fmt.Errorf("%w: %q", archetype.ErrUnknownArchetype, id)
	}
	normCaps, err := archetype.NormalizeCapabilities(requiredCaps)
	if err != nil {
		return TemplateRoute{}, err
	}
	for _, c := range normCaps {
		if !c.AllowedInZone(z) {
			return TemplateRoute{}, fmt.Errorf("%w: capability %q is forbidden in zone %s", archetype.ErrTemplateZoneIncompatible, c, z)
		}
		if !spec.Legacy && !spec.AllowsCapability(c) {
			return TemplateRoute{}, fmt.Errorf("%w: capability %q is not permitted on template %q", archetype.ErrDisallowedCapability, c, id)
		}
	}
	cleanMod := strings.TrimSpace(model)
	if err := archetype.ValidateModelIdentifier(cleanMod); err != nil {
		return TemplateRoute{}, err
	}
	cleanDel := strings.TrimSpace(delegateName)
	for _, r := range s.NativeTemplateRoutes(z) {
		if r.Template != id || r.Zone != z {
			continue
		}
		if cleanDel != "" && r.Delegate != cleanDel {
			continue
		}
		allPresent := true
		for _, reqCap := range normCaps {
			if !slices.Contains(r.Capabilities, reqCap) {
				allPresent = false
				break
			}
		}
		if allPresent {
			r.Model = cleanMod
			return r, nil
		}
	}
	return TemplateRoute{}, fmt.Errorf("no installed harness satisfies template %q (required_capabilities=%v) in zone %s", id, normCaps, z)
}

// SelectTemplateRoute resolves and validates a compatible (Delegate, Endpoint, Zone, Model) pairing for id.
func (s *Service) SelectTemplateRoute(id archetype.ID, z zone.Zone, endpoint, delegate, model string) (TemplateRoute, error) {
	return s.SelectTemplateRouteWithCapabilities(id, z, endpoint, delegate, model, nil)
}

// SelectTemplateRouteWithCapabilities resolves and validates a compatible (Delegate, Endpoint, Zone, Model) pairing
// that satisfies both template id's boundary capabilities and all operator-selected requiredCaps.
func (s *Service) SelectTemplateRouteWithCapabilities(
	id archetype.ID,
	z zone.Zone,
	endpoint, delegate, model string,
	requiredCaps []archetype.Capability,
) (TemplateRoute, error) {
	spec, ok := archetype.Lookup(id)
	if !ok {
		return TemplateRoute{}, fmt.Errorf("%w: %q", archetype.ErrUnknownArchetype, id)
	}
	normCaps, err := archetype.NormalizeCapabilities(requiredCaps)
	if err != nil {
		return TemplateRoute{}, err
	}
	for _, c := range normCaps {
		if !c.AllowedInZone(z) {
			return TemplateRoute{}, fmt.Errorf("%w: capability %q is forbidden in zone %s", archetype.ErrTemplateZoneIncompatible, c, z)
		}
		if !spec.Legacy && !spec.AllowsCapability(c) {
			return TemplateRoute{}, fmt.Errorf("%w: capability %q is not permitted on template %q", archetype.ErrDisallowedCapability, c, id)
		}
	}

	cleanEP := strings.TrimSpace(endpoint)
	cleanDel := strings.TrimSpace(delegate)
	cleanMod := strings.TrimSpace(model)

	for _, r := range s.TemplateRoutes(z) {
		if id != r.Template || z != r.Zone {
			continue
		}
		if cleanEP != "" && cleanEP != r.Endpoint {
			continue
		}
		if cleanDel != "" && cleanDel != r.Delegate {
			continue
		}
		if cleanMod != "" && cleanMod != r.Model {
			continue
		}
		allPresent := true
		for _, reqCap := range normCaps {
			if !slices.Contains(r.Capabilities, reqCap) {
				allPresent = false
				break
			}
		}
		if allPresent {
			return r, nil
		}
	}
	return TemplateRoute{}, fmt.Errorf("no installed harness and configured model endpoint satisfy template %q (required_capabilities=%v) in zone %s", id, normCaps, z)
}

func effectiveTaskDelegateName(t pact.Task, seat archetype.Seat) string {
	if sd := strings.TrimSpace(seat.Delegate); sd != "" {
		return sd
	}
	return strings.TrimSpace(t.Delegate)
}

func (s *Service) validateTaskDelegateForSeat(t pact.Task, seat archetype.Seat, delName string) error {
	cleanDel := strings.TrimSpace(delName)
	if cleanDel == "" {
		return fmt.Errorf("task %q has no resolved delegate", t.TaskID)
	}
	spec, hasSpec := archetype.Lookup(seat.ArchetypeID)
	explicitTaskCaps := len(t.RequiredCapabilities) > 0 || len(t.ImageInputs) > 0
	if (!hasSpec || spec.Legacy) && !explicitTaskCaps && len(seat.RequiredCapabilities) == 0 {
		return nil
	}
	taskCaps, err := t.EffectiveRequiredCapabilities()
	if err != nil {
		return fmt.Errorf("task %q: %w", t.TaskID, err)
	}
	mergedCaps, err := archetype.NormalizeCapabilities(append(slices.Clone(seat.EffectiveRequiredCapabilities()), taskCaps...))
	if err != nil {
		return fmt.Errorf("task %q: %w", t.TaskID, err)
	}
	if hasSpec && !spec.Legacy {
		if _, err := matchRequiredCapabilities(mergedCaps, s.delegates[cleanDel]); err != nil {
			return fmt.Errorf("task %q delegate %q: %w", t.TaskID, cleanDel, err)
		}
		if epPtr, epErr := s.resolveSeatEndpoint(seat.Zone, seat.EndpointProfile); epErr == nil && epPtr != nil {
			if !slices.Contains(epPtr.Harnesses, cleanDel) {
				return fmt.Errorf("%w: task %q delegate %q is not declared on endpoint %q", archetype.ErrTemplateDelegateIncompatible, t.TaskID, cleanDel, epPtr.Name)
			}
			if !archetype.IsEndpointHarnessProtocolCompatible(*epPtr, cleanDel) {
				return fmt.Errorf("%w: task %q delegate %q is protocol-incompatible with endpoint %q (auth_mode=%s)", archetype.ErrTemplateDelegateIncompatible, t.TaskID, cleanDel, epPtr.Name, epPtr.AuthMode)
			}
			m, hasModel := epPtr.ResolveModel(seat.Model)
			if !hasModel {
				return fmt.Errorf("%w: seat %q model %q is not declared on endpoint %q", archetype.ErrTemplateModalityIncompatible, seat.SeatID, seat.Model, epPtr.Name)
			}
			modelCaps := archetype.EndpointHarnessModelCapabilities(*epPtr, cleanDel, m)
			for _, rc := range mergedCaps {
				if !slices.Contains(modelCaps, rc) {
					return fmt.Errorf("%w: task %q requires capability %s unavailable on endpoint %q (model %q, delegate %q)", archetype.ErrTemplateModalityIncompatible, t.TaskID, rc, epPtr.Name, m.Name, cleanDel)
				}
			}
		}
		return nil
	}
	if s.delegates != nil && s.delegates[cleanDel] != nil {
		var extraCaps []archetype.Capability
		extraCaps = append(extraCaps, seat.RequiredCapabilities...)
		extraCaps = append(extraCaps, t.RequiredCapabilities...)
		if len(t.ImageInputs) > 0 {
			extraCaps = append(extraCaps, archetype.CapVisionInput)
		}
		normExtra, _ := archetype.NormalizeCapabilities(extraCaps)
		if len(normExtra) > 0 {
			if _, err := matchRequiredCapabilities(normExtra, s.delegates[cleanDel]); err != nil {
				return fmt.Errorf("task %q delegate %q: %w", t.TaskID, cleanDel, err)
			}
		}
	}
	return nil
}

func (s *Service) validatePactTaskRuntimes(p pact.Pact, seats map[string]archetype.Seat) error {
	for _, t := range p.Tasks {
		seat, ok := seats[t.Seat]
		if !ok {
			continue
		}
		effDel := effectiveTaskDelegateName(t, seat)
		if err := s.validateTaskDelegateForSeat(t, seat, effDel); err != nil {
			return err
		}
		if rawTaskDel := strings.TrimSpace(t.Delegate); rawTaskDel != "" && rawTaskDel != effDel {
			if err := s.validateTaskDelegateForSeat(t, seat, rawTaskDel); err != nil {
				return err
			}
		}
	}
	return nil
}
