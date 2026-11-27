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

// EndpointProfile describes where a Delegate sends model prompts and tool context.
// Security classification belongs to the endpoint + egress profile, never the CLI binary name.
type EndpointProfile struct {
	Name              string `json:"name"`
	Zone              Zone   `json:"zone"`
	BaseURL           string `json:"base_url"`
	ApprovedForSecure bool   `json:"approved_for_secure"`
}

const (
	UntaintStrictExtractPrefix = "strict_extract:"
	UntaintHumanApprovalPrefix = "human_approval:"
)

var (
	ErrInvalidZone             = errors.New("invalid security zone")
	ErrUnapprovedSecureProfile = errors.New("endpoint profile is not approved for secure zone")
	ErrZoneWriteDownDenied     = errors.New("direct secure-to-open write down is forbidden without declassification")
)

// ValidateSeatBinding ensures a Seat in the secure zone never binds to a public
// or unapproved model endpoint.
func ValidateSeatBinding(seatZone Zone, profile EndpointProfile) error {
	if !seatZone.Valid() || !profile.Zone.Valid() {
		return ErrInvalidZone
	}
	if seatZone == Secure {
		if profile.Zone != Secure || !profile.ApprovedForSecure {
			return fmt.Errorf("%w: endpoint %q (zone=%s)", ErrUnapprovedSecureProfile, profile.Name, profile.Zone)
		}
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
