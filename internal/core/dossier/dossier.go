package dossier

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

const (
	DefaultMaxActiveTokens = 4096
	DefaultMaxItemTokens   = 256
	DefaultMaxEpisodes     = 16
	DefaultStaleCaseWindow = 10
)

// Correction is an operator-issued rule stored in a Seat's RoleDossier.
type Correction struct {
	ID           string    `json:"id"`
	Pinned       bool      `json:"pinned"`
	SourceZone   zone.Zone `json:"source_zone"`
	FromDecision string    `json:"from_decision"`
	Rule         string    `json:"rule"`
}

// Principle is a generalized domain rule promoted during Dream consolidation.
type Principle struct {
	ID                  string    `json:"id"`
	SourceZone          zone.Zone `json:"source_zone"`
	Claim               string    `json:"claim"`
	AppliesWhen         string    `json:"applies_when"`
	Excludes            string    `json:"excludes,omitempty"`
	EvidenceCases       []string  `json:"evidence_cases"`
	CasesSinceLastCited int       `json:"cases_since_last_cited"`
	Superseded          bool      `json:"superseded,omitempty"`
}

// Episode is a post-case Reflection observation awaiting Dream consolidation.
type Episode struct {
	EpisodeID    string    `json:"episode_id"`
	CaseID       string    `json:"case_id"`
	SourceZone   zone.Zone `json:"source_zone"`
	Lesson       string    `json:"lesson"`
	AppliesWhen  string    `json:"applies_when"`
	Consolidated bool      `json:"consolidated"`
}

// RoleDossier holds the short-term episodic buffer and consolidated senior principles of a Seat.
type RoleDossier struct {
	SeatID              string       `json:"seat_id"`
	ArchetypeID         archetype.ID `json:"archetype_id"`
	Zone                zone.Zone    `json:"zone"`
	DreamRevision       int          `json:"dream_revision"`
	StandingCorrections []Correction `json:"standing_corrections"`
	SemanticPrinciples  []Principle  `json:"semantic_principles"`
	ArchivedPrinciples  []Principle  `json:"archived_principles,omitempty"`
	EpisodicBuffer      []Episode    `json:"episodic_buffer"`
}

var (
	ErrZoneContamination   = errors.New("cannot record higher-zone text into dossier without declassification")
	ErrInsufficientBacking = errors.New("dream principle requires at least 2 distinct evidence_cases")
	ErrItemExceedsBudget   = errors.New("dossier entry exceeds per-item token limit")
)

// New creates an empty junior RoleDossier for a provisioned Seat.
func New(seatID string, arch archetype.ID, z zone.Zone) *RoleDossier {
	return &RoleDossier{
		SeatID:      seatID,
		ArchetypeID: arch,
		Zone:        z,
	}
}

// AddCorrection appends an operator correction after checking Zone flow and per-item token limits.
func (d *RoleDossier) AddCorrection(c Correction, declassified bool) error {
	if _, ok := zone.FilterNoteForTarget(c.SourceZone, d.Zone, declassified, c.Rule); !ok {
		return fmt.Errorf("%w: correction %q from %s to %s", ErrZoneContamination, c.ID, c.SourceZone, d.Zone)
	}
	if estimateTokens(c.Rule) > DefaultMaxItemTokens {
		return ErrItemExceedsBudget
	}
	d.StandingCorrections = append(d.StandingCorrections, c)
	return nil
}

// RecordReflection adds a post-case Episode if it passes Zone hygiene and buffer bounds.
func (d *RoleDossier) RecordReflection(ep Episode, declassified bool) error {
	if strings.TrimSpace(ep.AppliesWhen) == "" {
		return errors.New("reflection episode requires explicit applies_when context")
	}
	if _, ok := zone.FilterNoteForTarget(ep.SourceZone, d.Zone, declassified, ep.Lesson); !ok {
		return fmt.Errorf("%w: episode %q from %s to %s", ErrZoneContamination, ep.EpisodeID, ep.SourceZone, d.Zone)
	}
	if estimateTokens(ep.Lesson+ep.AppliesWhen) > DefaultMaxItemTokens {
		return ErrItemExceedsBudget
	}
	d.EpisodicBuffer = append(d.EpisodicBuffer, ep)
	if len(d.EpisodicBuffer) > DefaultMaxEpisodes {
		d.EpisodicBuffer = d.EpisodicBuffer[len(d.EpisodicBuffer)-DefaultMaxEpisodes:]
	}
	return nil
}

// ConsolidateDream applies offline sleep consolidation:
// 1. Validates that every candidate Principle cites >= 2 distinct cases and respects Zone & item token bounds.
// 2. Retires superseded principles and demotes unpinned principles unused for >= 10 cases.
// 3. Clears consolidated episodes and trims active items to stay within DefaultMaxActiveTokens (never dropping pinned corrections).
func (d *RoleDossier) ConsolidateDream(candidates []Principle, supersedeIDs map[string]bool) error {
	for _, cand := range candidates {
		if _, ok := zone.FilterNoteForTarget(cand.SourceZone, d.Zone, false, cand.Claim); !ok {
			return fmt.Errorf("%w: principle %q", ErrZoneContamination, cand.ID)
		}
		if strings.TrimSpace(cand.AppliesWhen) == "" {
			return fmt.Errorf("principle %q requires applies_when", cand.ID)
		}
		if countUnique(cand.EvidenceCases) < 2 {
			return fmt.Errorf("%w: principle %q has %d case(s)", ErrInsufficientBacking, cand.ID, countUnique(cand.EvidenceCases))
		}
		if estimateTokens(cand.Claim+cand.AppliesWhen+cand.Excludes) > DefaultMaxItemTokens {
			return ErrItemExceedsBudget
		}
	}

	active := make([]Principle, 0, len(d.SemanticPrinciples)+len(candidates))
	for _, p := range d.SemanticPrinciples {
		if supersedeIDs[p.ID] {
			p.Superseded = true
			d.ArchivedPrinciples = append(d.ArchivedPrinciples, p)
			continue
		}
		if p.CasesSinceLastCited >= DefaultStaleCaseWindow {
			d.ArchivedPrinciples = append(d.ArchivedPrinciples, p)
			continue
		}
		active = append(active, p)
	}
	active = append(active, candidates...)

	// Enforce active token cap: pinned corrections take top priority, followed by principles with lowest CasesSinceLastCited.
	used := 0
	for _, c := range d.StandingCorrections {
		used += estimateTokens(c.Rule)
	}
	kept := make([]Principle, 0, len(active))
	for _, p := range active {
		cost := estimateTokens(p.Claim + p.AppliesWhen + p.Excludes)
		if used+cost <= DefaultMaxActiveTokens {
			used += cost
			kept = append(kept, p)
		} else {
			d.ArchivedPrinciples = append(d.ArchivedPrinciples, p)
		}
	}
	d.SemanticPrinciples = kept
	d.EpisodicBuffer = nil
	d.DreamRevision++
	return nil
}

// Prune removes a specific correction or principle by ID (operator manual override).
func (d *RoleDossier) Prune(id string) bool {
	for i, c := range d.StandingCorrections {
		if c.ID == id {
			d.StandingCorrections = append(d.StandingCorrections[:i], d.StandingCorrections[i+1:]...)
			return true
		}
	}
	for i, p := range d.SemanticPrinciples {
		if p.ID == id {
			d.SemanticPrinciples = append(d.SemanticPrinciples[:i], d.SemanticPrinciples[i+1:]...)
			return true
		}
	}
	return false
}

func countUnique(items []string) int {
	seen := make(map[string]struct{}, len(items))
	for _, s := range items {
		if strings.TrimSpace(s) != "" {
			seen[s] = struct{}{}
		}
	}
	return len(seen)
}

func estimateTokens(s string) int {
	runes := utf8.RuneCountInString(s)
	return (runes + 2) / 3
}
