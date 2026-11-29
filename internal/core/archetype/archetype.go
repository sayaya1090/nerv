package archetype

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

// ID identifies one of the 8 built-in standard job archetypes.
type ID string

const (
	BackendDev       ID = "backend-dev"
	FrontendDev      ID = "frontend-dev"
	Architect        ID = "architect"
	SREOps           ID = "sre-ops"
	QARelease        ID = "qa-release"
	ProductDesigner  ID = "product-designer"
	MarketResearcher ID = "market-researcher"
	GrowthMarketer   ID = "growth-marketer"
	SecurityAuditor  ID = "security-auditor"
)

// ToolPreset names an operator-governed capability bundle (docs/ARCHITECTURE.md §5.1).
type ToolPreset string

const (
	PresetRepoReadonly    ToolPreset = "repo-readonly"
	PresetCellWrite       ToolPreset = "cell-write"
	PresetWebResearch     ToolPreset = "web-research"
	PresetBrowserReadonly ToolPreset = "browser-readonly"
)

// AllowedInZone enforces that external web/browser presets never run inside a secure Zone.
func (p ToolPreset) AllowedInZone(z zone.Zone) bool {
	switch p {
	case PresetRepoReadonly, PresetCellWrite:
		return z.Valid()
	case PresetWebResearch, PresetBrowserReadonly:
		return z == zone.Open
	default:
		return false
	}
}

// Spec defines a predefined job archetype in the operator catalog.
type Spec struct {
	ID                 ID           `json:"id"`
	DefaultZone        zone.Zone    `json:"default_zone"`
	DefaultToolPresets []ToolPreset `json:"default_tool_presets"`
	NamespacePrefixes  []string     `json:"namespace_prefixes"`
	DefaultPlaybookID  string       `json:"default_playbook_id"`
}

var catalog = map[ID]Spec{
	BackendDev:       {ID: BackendDev, DefaultZone: zone.Secure, DefaultToolPresets: []ToolPreset{PresetRepoReadonly, PresetCellWrite}, NamespacePrefixes: []string{"services/"}, DefaultPlaybookID: "backend-dev-v1"},
	FrontendDev:      {ID: FrontendDev, DefaultZone: zone.Secure, DefaultToolPresets: []ToolPreset{PresetRepoReadonly, PresetCellWrite}, NamespacePrefixes: []string{"ui/"}, DefaultPlaybookID: "frontend-dev-v1"},
	Architect:        {ID: Architect, DefaultZone: zone.Secure, DefaultToolPresets: []ToolPreset{PresetRepoReadonly, PresetCellWrite}, NamespacePrefixes: []string{"contracts/", "specs/"}, DefaultPlaybookID: "architect-v1"},
	SREOps:           {ID: SREOps, DefaultZone: zone.Secure, DefaultToolPresets: []ToolPreset{PresetRepoReadonly, PresetCellWrite}, NamespacePrefixes: []string{"ops/", "perf/"}, DefaultPlaybookID: "sre-ops-v1"},
	QARelease:        {ID: QARelease, DefaultZone: zone.Secure, DefaultToolPresets: []ToolPreset{PresetRepoReadonly, PresetCellWrite}, NamespacePrefixes: []string{"qa/", "releases/"}, DefaultPlaybookID: "qa-release-v1"},
	ProductDesigner:  {ID: ProductDesigner, DefaultZone: zone.Secure, DefaultToolPresets: []ToolPreset{PresetRepoReadonly, PresetCellWrite}, NamespacePrefixes: []string{"design/", "specs/"}, DefaultPlaybookID: "product-designer-v1"},
	MarketResearcher: {ID: MarketResearcher, DefaultZone: zone.Open, DefaultToolPresets: []ToolPreset{PresetWebResearch, PresetBrowserReadonly}, NamespacePrefixes: []string{"market/"}, DefaultPlaybookID: "market-researcher-v1"},
	GrowthMarketer:   {ID: GrowthMarketer, DefaultZone: zone.Open, DefaultToolPresets: []ToolPreset{PresetWebResearch, PresetBrowserReadonly}, NamespacePrefixes: []string{"marketing/"}, DefaultPlaybookID: "growth-marketer-v1"},
	SecurityAuditor:  {ID: SecurityAuditor, DefaultZone: zone.Secure, DefaultToolPresets: []ToolPreset{PresetRepoReadonly}, NamespacePrefixes: []string{"security/"}, DefaultPlaybookID: "security-auditor-v1"},
}

// Lookup returns the predefined archetype specification if it exists.
func Lookup(id ID) (Spec, bool) {
	s, ok := catalog[id]
	return s, ok
}

// All returns all 9 built-in archetypes in deterministic order.
func All() []Spec {
	order := []ID{
		BackendDev, FrontendDev, Architect, SREOps, QARelease,
		ProductDesigner, MarketResearcher, GrowthMarketer, SecurityAuditor,
	}
	out := make([]Spec, 0, len(order))
	for _, id := range order {
		out = append(out, catalog[id])
	}
	return out
}

// Seat is a domain-specific standing instance provisioned from an Archetype (Seat : Archetype = N : 1).
type Seat struct {
	SeatID            string       `json:"seat_id"`
	ArchetypeID       ID           `json:"archetype_id"`
	Zone              zone.Zone    `json:"zone"`
	RepoID            string       `json:"repo_id,omitempty"`
	EndpointProfile   string       `json:"endpoint_profile"`
	Delegate          string       `json:"delegate"`
	Model             string       `json:"model,omitempty"`
	ToolPresets       []ToolPreset `json:"tool_presets,omitempty"`
	AllowedNamespaces []string     `json:"allowed_namespaces"`
}

var (
	ErrUnknownArchetype       = errors.New("unknown archetype id")
	ErrSeatMatchesArchetypeID = errors.New("seat_id must be a domain identifier distinct from archetype_id")
	ErrNamespaceOutOfBounds   = errors.New("seat allowed_namespace exceeds archetype namespace prefix")
	ErrDisallowedToolPreset   = errors.New("tool preset is not permitted in seat zone")
	ErrInvalidModelName       = errors.New("invalid model identifier")
	ErrInvalidRepoID          = errors.New("invalid repository identifier")
)

var (
	safeModelNameRe = regexp.MustCompile(`^[A-Za-z0-9_.:/#-]{1,96}$`)
	safeRepoIDRe    = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
)

// ValidateModelIdentifier enforces the exact CLI model-flag grammar accepted by DelegateAdapters.
func ValidateModelIdentifier(model string) error {
	if model == "" {
		return nil
	}
	if !safeModelNameRe.MatchString(model) {
		return fmt.Errorf("%w: %q", ErrInvalidModelName, model)
	}
	return nil
}

// ValidateRepoID checks that a non-empty repository identifier is a safe single token.
func ValidateRepoID(repoID string) error {
	if repoID == "" {
		return nil
	}
	if !safeRepoIDRe.MatchString(repoID) {
		return fmt.Errorf("%w: %q", ErrInvalidRepoID, repoID)
	}
	return nil
}

// ValidateSeat checks N:1 naming discipline, endpoint zone safety, model/repo identifiers, tool presets, and artifact namespace bounds.
func ValidateSeat(s Seat, ep zone.EndpointProfile) error {
	if strings.TrimSpace(s.SeatID) == "" {
		return errors.New("seat_id is required")
	}
	spec, ok := Lookup(s.ArchetypeID)
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknownArchetype, s.ArchetypeID)
	}
	if s.SeatID == string(s.ArchetypeID) {
		return fmt.Errorf("%w: %q", ErrSeatMatchesArchetypeID, s.SeatID)
	}
	if err := zone.ValidateSeatBinding(s.Zone, ep); err != nil {
		return err
	}
	if err := ValidateModelIdentifier(s.Model); err != nil {
		return err
	}
	if err := ValidateRepoID(s.RepoID); err != nil {
		return err
	}
	for _, preset := range s.ToolPresets {
		if !preset.AllowedInZone(s.Zone) {
			return fmt.Errorf("%w: preset %q in zone %s", ErrDisallowedToolPreset, preset, s.Zone)
		}
	}
	if len(s.AllowedNamespaces) == 0 {
		return errors.New("allowed_namespaces must not be empty")
	}
	for _, ns := range s.AllowedNamespaces {
		clean := strings.TrimSuffix(ns, "**")
		allowed := false
		for _, pfx := range spec.NamespacePrefixes {
			if strings.HasPrefix(clean, pfx) {
				allowed = true
				break
			}
		}
		if !allowed {
			return fmt.Errorf("%w: %q not permitted for archetype %q", ErrNamespaceOutOfBounds, ns, s.ArchetypeID)
		}
	}
	return nil
}

// CanPublishArtifact checks whether s is authorized to publish an artifact URI (e.g. "contracts/billing@v1").
func (s Seat) CanPublishArtifact(artifactURI string) bool {
	uri := artifactURI
	if idx := strings.IndexByte(uri, '@'); idx >= 0 {
		uri = uri[:idx]
	}
	for _, pattern := range s.AllowedNamespaces {
		pfx := strings.TrimSuffix(pattern, "**")
		if strings.HasPrefix(uri, pfx) {
			return true
		}
	}
	return false
}
