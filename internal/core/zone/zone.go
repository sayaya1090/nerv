package zone

import (
	"errors"
	"fmt"
	"strings"
)

// Zone represents a mandatory security boundary governing model endpoints,
// workspace mounts, network egress, and cross-agent data flow.
type Zone string

const (
	Secure Zone = "secure"
	Open   Zone = "open"
)

// Valid reports whether z is a recognized security zone.
func (z Zone) Valid() bool {
	return z == Secure || z == Open
}

// EndpointModel declares a model identifier exposed on an EndpointProfile along with its supported
// modalities ("text", "multimodal", "image_gen") and optional explicit capabilities (e.g. "vision_input", "external_publish").
type EndpointModel struct {
	ContextTokens int      `json:"context_tokens,omitempty"`
	OutputTokens  int      `json:"output_tokens,omitempty"`
	Name          string   `json:"name"`
	Modalities    []string `json:"modalities,omitempty"`
	Capabilities  []string `json:"capabilities,omitempty"`
}

// EndpointProfile describes where a Delegate sends model prompts and tool context.
// Security classification belongs to the endpoint + egress profile, never the CLI binary name.
type EndpointProfile struct {
	Harnesses         []string        `json:"harnesses,omitempty"`
	ModelModalities   []string        `json:"model_modalities,omitempty"`
	Capabilities      []string        `json:"capabilities,omitempty"`
	Models            []EndpointModel `json:"models,omitempty"`
	Name              string          `json:"name"`
	Zone              Zone            `json:"zone"`
	BaseURL           string          `json:"base_url"`
	ApprovedForSecure bool            `json:"approved_for_secure"`
	AuthEnv           string          `json:"auth_env,omitempty"`        // operator-configured env var holding endpoint token
	AuthMode          string          `json:"auth_mode,omitempty"`       // open Codex subscriptions never use host OAuth
	FallbackModel     string          `json:"fallback_model,omitempty"`  // optional default/fallback model on this endpoint
	AllowedDomains    []string        `json:"allowed_domains,omitempty"` // optional domain allowlist for egress
}

func effectiveModalities(mods []string) []string {
	var out []string
	for _, m := range mods {
		if c := strings.TrimSpace(m); c != "" {
			dup := false
			for _, existing := range out {
				if existing == c {
					dup = true
					break
				}
			}
			if !dup {
				out = append(out, c)
			}
		}
	}
	if len(out) == 0 {
		return []string{"text"}
	}
	return out
}

func mergeUniqueStrings(base, extra []string) []string {
	var out []string
	for _, list := range [][]string{base, extra} {
		for _, raw := range list {
			s := strings.TrimSpace(raw)
			if s == "" {
				continue
			}
			dup := false
			for _, existing := range out {
				if existing == s {
					dup = true
					break
				}
			}
			if !dup {
				out = append(out, s)
			}
		}
	}
	return out
}

// DeclaredModels returns the ordered model catalog for ep, placing FallbackModel first when set so default
// route selection prefers FallbackModel while preserving per-model modalities and capabilities.
func (ep EndpointProfile) DeclaredModels() []EndpointModel {
	fb := strings.TrimSpace(ep.FallbackModel)
	if len(ep.Models) == 0 {
		return []EndpointModel{{
			Name:         fb,
			Modalities:   effectiveModalities(ep.ModelModalities),
			Capabilities: mergeUniqueStrings(ep.Capabilities, nil),
		}}
	}
	normalized := make([]EndpointModel, 0, len(ep.Models)+1)
	seen := make(map[string]int, len(ep.Models)+1)
	for _, m := range ep.Models {
		name := strings.TrimSpace(m.Name)
		mods := m.Modalities
		if len(mods) == 0 {
			mods = ep.ModelModalities
		}
		entry := EndpointModel{
			ContextTokens: m.ContextTokens, OutputTokens: m.OutputTokens,
			Name:         name,
			Modalities:   effectiveModalities(mods),
			Capabilities: mergeUniqueStrings(ep.Capabilities, m.Capabilities),
		}
		if idx, exists := seen[name]; exists {
			entry.Modalities = mergeUniqueStrings(normalized[idx].Modalities, entry.Modalities)
			entry.Capabilities = mergeUniqueStrings(normalized[idx].Capabilities, entry.Capabilities)
			if entry.ContextTokens == 0 {
				entry.ContextTokens, entry.OutputTokens = normalized[idx].ContextTokens, normalized[idx].OutputTokens
			}
			normalized[idx] = entry
			continue
		}
		seen[name] = len(normalized)
		normalized = append(normalized, entry)
	}
	if fb != "" {
		if idx, exists := seen[fb]; exists {
			if idx > 0 {
				fbEntry := normalized[idx]
				copy(normalized[1:idx+1], normalized[0:idx])
				normalized[0] = fbEntry
			}
		} else {
			fbEntry := EndpointModel{
				Name:         fb,
				Modalities:   effectiveModalities(ep.ModelModalities),
				Capabilities: mergeUniqueStrings(ep.Capabilities, nil),
			}
			normalized = append([]EndpointModel{fbEntry}, normalized...)
		}
	}
	return normalized
}

// ResolveModel looks up modelName against DeclaredModels (returning the default first entry when modelName is empty).
func (ep EndpointProfile) ResolveModel(modelName string) (EndpointModel, bool) {
	declared := ep.DeclaredModels()
	clean := strings.TrimSpace(modelName)
	if clean == "" {
		if len(declared) == 0 {
			return EndpointModel{}, false
		}
		return declared[0], true
	}
	for _, m := range declared {
		if m.Name == clean {
			return m, true
		}
	}
	return EndpointModel{}, false
}

const (
	AuthModeNone         = "none"
	AuthModeCodexOAuth   = "codex_oauth"
	AuthModeManagedCodex = "open_codex_managed"
	AuthModeOpenCodex    = "open_codex_chatgpt"
	AuthModeGeminiOAuth  = "gemini_oauth"

	UntaintStrictExtractPrefix = "strict_extract:"
	UntaintHumanApprovalPrefix = "human_approval:"
)

var (
	ErrInvalidZone             = errors.New("invalid security zone")
	ErrUnapprovedSecureProfile = errors.New("endpoint profile is not approved for secure zone")
	ErrEndpointZoneMismatch    = errors.New("seat zone must match endpoint profile zone")
	ErrZoneWriteDownDenied     = errors.New("direct secure-to-open write down is forbidden without declassification")
	ErrZoneReadDenied          = errors.New("open-zone reader cannot access secure-zone entity")
)

// ValidateSeatBinding ensures a Seat's security zone matches its EndpointProfile zone
// and that a Seat in the secure zone never binds to an unapproved model endpoint.
func ValidateSeatBinding(seatZone Zone, profile EndpointProfile) error {
	if err := profile.ValidateOpenCodex(); err != nil {
		return err
	}
	if !seatZone.Valid() || !profile.Zone.Valid() {
		return ErrInvalidZone
	}
	if seatZone == Secure {
		if profile.Zone != Secure || !profile.ApprovedForSecure {
			return fmt.Errorf("%w: endpoint %q (zone=%s)", ErrUnapprovedSecureProfile, profile.Name, profile.Zone)
		}
	}
	if seatZone != profile.Zone {
		return fmt.Errorf("%w: seat zone=%s vs endpoint %q (zone=%s)", ErrEndpointZoneMismatch, seatZone, profile.Name, profile.Zone)
	}
	return nil
}

// CanReadLedger enforces physical ledger separation: open readers cannot read secure ledgers.
func CanReadLedger(readerZone, ledgerZone Zone) bool {
	if !readerZone.Valid() || !ledgerZone.Valid() {
		return false
	}
	if readerZone == Open && ledgerZone == Secure {
		return false
	}
	return true
}

// CanFlowDirect reports whether data from src may flow directly into dst without
// passing through the Declassification Gate.
func CanFlowDirect(src, dst Zone) bool {
	if !src.Valid() || !dst.Valid() {
		return false
	}
	if src == Secure && dst == Open {
		return false
	}
	return true
}

// EffectiveItemVisibility computes the reader zone required to view a Case-scoped item
// (task, active run, agent output, or inquiry). Fail-closed: only when BOTH parentCaseZone and itemZone
// are explicitly `open` is visibility `open`; any `secure`, empty, or unrecognized zone resolves to `secure`.
func EffectiveItemVisibility(parentCaseZone, itemZone Zone) Zone {
	if parentCaseZone != Open || itemZone != Open {
		return Secure
	}
	return Open
}

// CanReaderSeeCaseItem reports whether readerZone is permitted to observe an item belonging
// to parentCaseZone and itemZone.
func CanReaderSeeCaseItem(readerZone, parentCaseZone, itemZone Zone) bool {
	if !readerZone.Valid() {
		return false
	}
	if readerZone == Secure {
		return true
	}
	return EffectiveItemVisibility(parentCaseZone, itemZone) == Open
}

// FilterNoteForTarget enforces No-Write-Down on free-text notes (such as handoff.rated.note
// and decision.resolved.correction_note) entering a target Seat's RoleDossier.
func FilterNoteForTarget(sourceZone, targetZone Zone, declassified bool, note string) (string, bool) {
	if CanFlowDirect(sourceZone, targetZone) || declassified {
		return note, true
	}
	return "", false
}

// ValidUntaintedVia reports whether via is a recognized taint-clearance receipt
// ("strict_extract:<gate_receipt_id>" or "human_approval:<decision_id>").
func ValidUntaintedVia(via string) bool {
	if rest, ok := strings.CutPrefix(via, UntaintStrictExtractPrefix); ok {
		return strings.TrimSpace(rest) != ""
	}
	if rest, ok := strings.CutPrefix(via, UntaintHumanApprovalPrefix); ok {
		return strings.TrimSpace(rest) != ""
	}
	return false
}

// IsTainted computes runtime taint status from immutable provenance facts (docs/CONTRACTS.md §2):
//
//	is_tainted = (external_sourced || has_tainted_input) && untainted_via == null
//
// where untainted_via must carry a valid strict_extract:<receipt> or human_approval:<decision> token.
func IsTainted(externalSourced bool, hasTaintedInput bool, untaintedVia string) bool {
	if ValidUntaintedVia(untaintedVia) {
		return false
	}
	return externalSourced || hasTaintedInput
}

// TaintNode describes an artifact's provenance for transitive taint closure evaluation.
type TaintNode struct {
	Key             string
	ExternalSourced bool
	UntaintedVia    string
	Inputs          []string // union of derived_from, hub_inputs, and local_inputs
}

// ComputeTaintedSet computes the multi-hop transitive closure of taint across arbitrary-depth
// lineage chains (A -> B -> C ...), stopping propagation at any node carrying a valid untainted_via receipt.
func ComputeTaintedSet(nodes []TaintNode) map[string]bool {
	tainted := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		if IsTainted(n.ExternalSourced, false, n.UntaintedVia) {
			tainted[n.Key] = true
		}
	}
	changed := true
	for changed {
		changed = false
		for _, n := range nodes {
			if tainted[n.Key] {
				continue
			}
			hasTaintedIn := false
			for _, inKey := range n.Inputs {
				if tainted[inKey] {
					hasTaintedIn = true
					break
				}
			}
			if hasTaintedIn && IsTainted(n.ExternalSourced, true, n.UntaintedVia) {
				tainted[n.Key] = true
				changed = true
			}
		}
	}
	return tainted
}
