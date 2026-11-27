package zone

import (
	"errors"
	"fmt"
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
// Returns the permitted note text and whether the text was allowed through.
func FilterNoteForTarget(sourceZone, targetZone Zone, declassified bool, note string) (string, bool) {
	if CanFlowDirect(sourceZone, targetZone) || declassified {
		return note, true
	}
	return "", false
}

// IsTainted computes runtime taint status from immutable provenance facts.
// An artifact or task context is tainted if it originated externally or has a tainted ancestor,
// unless an explicit untaint approval (or strict numeric/enum schema extraction) cleared it.
func IsTainted(externalSourced bool, hasTaintedAncestor bool, untaintApprovalID string) bool {
	if untaintApprovalID != "" {
		return false
	}
	return externalSourced || hasTaintedAncestor
}
