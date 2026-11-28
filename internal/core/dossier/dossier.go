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
	DefaultMaxActiveTokens      = 4096
	DefaultMaxItemTokens        = 256
	DefaultMaxEpisodes          = 16
	DefaultDreamTriggerEpisodes = 5
	DefaultStaleCaseWindow      = 10
)

// DeclassOrigin records the declassification receipt when a higher-zone note was sanitized into open.
type DeclassOrigin struct {
	DeclassID  string    `json:"declass_id"`
	OriginZone zone.Zone `json:"origin_zone"`
}

// Budgets captures the explicit token, buffer, and archival thresholds of a RoleDossier (docs/CONTRACTS.md §3.2).
type Budgets struct {
	MaxActiveTokens      int `json:"max_active_tokens"`
	MaxItemTokens        int `json:"max_item_tokens"`
	MaxEpisodicBuffer    int `json:"max_episodic_buffer"`
	DreamTriggerEpisodes int `json:"dream_trigger_episodes"`
	StaleCaseWindow      int `json:"stale_case_window"`
}

// Maturity tracks empirical experience counters with numeric handoff counts.
type Maturity struct {
	CompletedCases    int    `json:"completed_cases"`
	VerifiedArtifacts int    `json:"verified_artifacts"`
	UsefulHandoffs    int    `json:"useful_handoffs"`
	RatedHandoffs     int    `json:"rated_handoffs"`
	LastDreamAt       string `json:"last_dream_at,omitempty"`
}

// Correction is an operator-issued rule stored in a Seat's RoleDossier.
type Correction struct {
	ID               string         `json:"id"`
	Pinned           bool           `json:"pinned"`
	SourceZone       zone.Zone      `json:"source_zone"`
	DeclassifiedFrom *DeclassOrigin `json:"declassified_from,omitempty"`
	FromDecision     string         `json:"from_decision"`
	Rule             string         `json:"rule"`
}

// Principle is a generalized domain rule promoted during Dream consolidation.
type Principle struct {
	ID                  string    `json:"id"`
	SourceZone          zone.Zone `json:"source_zone"`
	Tainted             bool      `json:"tainted,omitempty"`
	Claim               string    `json:"claim"`
	AppliesWhen         string    `json:"applies_when"`
	Excludes            string    `json:"excludes,omitempty"`
	EvidenceCases       []string  `json:"evidence_cases"`
	CasesSinceLastCited int       `json:"cases_since_last_cited"`
	CitedRuns           int       `json:"cited_runs,omitempty"`
	CleanFirstPassRuns  int       `json:"clean_first_pass_runs,omitempty"`
	Superseded          bool      `json:"superseded,omitempty"`
}

// Episode is a post-case Reflection observation awaiting Dream consolidation.
type Episode struct {
	EpisodeID    string    `json:"episode_id"`
	CaseID       string    `json:"case_id"`
	SourceZone   zone.Zone `json:"source_zone"`
	Tainted      bool      `json:"tainted,omitempty"`
	Lesson       string    `json:"lesson"`
	AppliesWhen  string    `json:"applies_when"`
	Consolidated bool      `json:"consolidated"`
}

// RoleDossier holds the short-term episodic buffer and consolidated senior principles of a Seat.
type RoleDossier struct {
	Revision            int64        `json:"revision,omitempty"`
	SeatID              string       `json:"seat_id"`
	ArchetypeID         archetype.ID `json:"archetype_id"`
	Zone                zone.Zone    `json:"zone"`
	DreamRevision       int          `json:"dream_revision"`
	Budgets             Budgets      `json:"budgets"`
	Maturity            Maturity     `json:"maturity"`
	StandingCorrections []Correction `json:"standing_corrections"`
	SemanticPrinciples  []Principle  `json:"semantic_principles"`
	ArchivedPrinciples  []Principle  `json:"archived_principles,omitempty"`
	EpisodicBuffer      []Episode    `json:"episodic_buffer"`
	KeyArtifacts        []string     `json:"key_artifacts,omitempty"`
}

var (
	ErrZoneContamination      = errors.New("cannot record higher-zone text into dossier without declassification")
	ErrInsufficientBacking    = errors.New("dream principle requires at least 2 distinct evidence_cases")
	ErrItemExceedsBudget      = errors.New("dossier entry exceeds per-item token limit")
	ErrConcurrentModification = errors.New("dossier changed since read")
)

// New creates an empty junior RoleDossier for a provisioned Seat with canonical default budgets.
func New(seatID string, arch archetype.ID, z zone.Zone) *RoleDossier {
	return &RoleDossier{
		SeatID:      seatID,
		ArchetypeID: arch,
		Zone:        z,
		Budgets: Budgets{
			MaxActiveTokens:      DefaultMaxActiveTokens,
			MaxItemTokens:        DefaultMaxItemTokens,
			MaxEpisodicBuffer:    DefaultMaxEpisodes,
			DreamTriggerEpisodes: DefaultDreamTriggerEpisodes,
			StaleCaseWindow:      DefaultStaleCaseWindow,
		},
	}
}

// AddCorrection appends an operator correction after checking Zone flow and per-item token limits.
func (d *RoleDossier) AddCorrection(c Correction, declassified bool) error {
	hasReceipt := declassified || (c.DeclassifiedFrom != nil && strings.TrimSpace(c.DeclassifiedFrom.DeclassID) != "")
	if _, ok := zone.FilterNoteForTarget(c.SourceZone, d.Zone, hasReceipt, c.Rule); !ok {
		return fmt.Errorf("%w: correction %q from %s to %s", ErrZoneContamination, c.ID, c.SourceZone, d.Zone)
	}
	if estimateTokens(c.Rule) > d.maxItemTokens() {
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
	if estimateTokens(ep.Lesson+ep.AppliesWhen) > d.maxItemTokens() {
		return ErrItemExceedsBudget
	}
	d.EpisodicBuffer = append(d.EpisodicBuffer, ep)
	maxBuf := d.Budgets.MaxEpisodicBuffer
	if maxBuf <= 0 {
		maxBuf = DefaultMaxEpisodes
	}
	if len(d.EpisodicBuffer) > maxBuf {
		d.EpisodicBuffer = d.EpisodicBuffer[len(d.EpisodicBuffer)-maxBuf:]
	}
	return nil
}

// ShouldTriggerDream reports whether enough unconsolidated episodes have accumulated for idle Dream consolidation.
func (d *RoleDossier) ShouldTriggerDream() bool {
	trigger := d.Budgets.DreamTriggerEpisodes
	if trigger <= 0 {
		trigger = DefaultDreamTriggerEpisodes
	}
	unconsolidated := 0
	for _, ep := range d.EpisodicBuffer {
		if !ep.Consolidated {
			unconsolidated++
		}
	}
	return unconsolidated >= trigger
}

// ConsolidateDream applies offline sleep consolidation:
// 1. Validates that every candidate Principle cites >= 2 distinct cases and respects Zone & item token bounds.
// 2. Retires superseded principles and demotes unpinned principles unused for >= StaleCaseWindow cases.
// 3. Clears consolidated episodes and trims active items to stay within MaxActiveTokens (never dropping pinned corrections).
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
		if estimateTokens(cand.Claim+cand.AppliesWhen+cand.Excludes) > d.maxItemTokens() {
			return ErrItemExceedsBudget
		}
	}

	staleWin := d.Budgets.StaleCaseWindow
	if staleWin <= 0 {
		staleWin = DefaultStaleCaseWindow
	}
	active := make([]Principle, 0, len(d.SemanticPrinciples)+len(candidates))
	for _, p := range d.SemanticPrinciples {
		if supersedeIDs[p.ID] {
			p.Superseded = true
			d.ArchivedPrinciples = append(d.ArchivedPrinciples, p)
			continue
		}
		if p.CasesSinceLastCited >= staleWin {
			d.ArchivedPrinciples = append(d.ArchivedPrinciples, p)
			continue
		}
		// Effectiveness demotion: if a principle was cited >= 3 times with 0 clean first-pass successes,
		// demote immediately without waiting for StaleCaseWindow!
		if p.CitedRuns >= 3 && p.CleanFirstPassRuns == 0 {
			d.ArchivedPrinciples = append(d.ArchivedPrinciples, p)
			continue
		}
		active = append(active, p)
	}
	active = append(active, candidates...)

	maxActive := d.Budgets.MaxActiveTokens
	if maxActive <= 0 {
		maxActive = DefaultMaxActiveTokens
	}
	used := 0
	for _, c := range d.StandingCorrections {
		used += estimateTokens(c.Rule)
	}
	kept := make([]Principle, 0, len(active))
	for _, p := range active {
		cost := estimateTokens(p.Claim + p.AppliesWhen + p.Excludes)
		if used+cost <= maxActive {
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

// RecallBundle captures prioritized RoleDossier entries formatted within MaxActiveTokens (ARCHITECTURE.md §5.2).
type RecallBundle struct {
	FormattedPrompt   string   `json:"formatted_prompt"`
	TokensUsed        int      `json:"tokens_used"`
	CitedPrincipleIDs []string `json:"cited_principle_ids,omitempty"`
}

// Recall builds a budget-bounded memory prompt in strict priority order:
//  1. Pinned StandingCorrections (then unpinned StandingCorrections)
//  2. SemanticPrinciples whose AppliesWhen matches taskContext (most recently cited first)
//  3. Unconsolidated EpisodicBuffer entries (most recent first)
func (d *RoleDossier) Recall(taskContext string) RecallBundle {
	if d == nil {
		return RecallBundle{}
	}
	maxActive := d.Budgets.MaxActiveTokens
	if maxActive <= 0 {
		maxActive = DefaultMaxActiveTokens
	}
	used := 0
	var lines []string
	var cited []string

	tryAppend := func(line string) bool {
		cost := estimateTokens(line)
		if used+cost > maxActive {
			return false
		}
		used += cost
		lines = append(lines, line)
		return true
	}

	// Priority 1a: Pinned operator corrections.
	for _, c := range d.StandingCorrections {
		if c.Pinned {
			_ = tryAppend(fmt.Sprintf("[PINNED CORRECTION %s] %s", c.ID, c.Rule))
		}
	}
	// Priority 1b: Unpinned operator corrections.
	for _, c := range d.StandingCorrections {
		if !c.Pinned {
			_ = tryAppend(fmt.Sprintf("[CORRECTION %s] %s", c.ID, c.Rule))
		}
	}

	// Priority 2: Matching semantic principles (excluding tainted principles in secure Zone!).
	for _, p := range d.SemanticPrinciples {
		if p.Superseded || (d.Zone == zone.Secure && (p.Tainted || p.SourceZone == zone.Open)) || !matchesAppliesWhen(p.AppliesWhen, p.Excludes, taskContext) {
			continue
		}
		if tryAppend(fmt.Sprintf("[PRINCIPLE %s | when: %s] %s", p.ID, p.AppliesWhen, p.Claim)) {
			cited = append(cited, p.ID)
		}
	}

	// Priority 3: Recent unconsolidated reflection episodes (newest first; excluding tainted episodes in secure Zone!).
	for i := len(d.EpisodicBuffer) - 1; i >= 0; i-- {
		ep := d.EpisodicBuffer[i]
		if ep.Consolidated || (d.Zone == zone.Secure && (ep.Tainted || ep.SourceZone == zone.Open)) {
			continue
		}
		_ = tryAppend(fmt.Sprintf("[EPISODE %s | when: %s] %s", ep.CaseID, ep.AppliesWhen, ep.Lesson))
	}

	if len(lines) == 0 {
		return RecallBundle{}
	}
	return RecallBundle{
		FormattedPrompt:   "=== Role Dossier (" + d.SeatID + ") ===\n" + strings.Join(lines, "\n"),
		TokensUsed:        used,
		CitedPrincipleIDs: cited,
	}
}

// MarkCaseCompleted increments completed case maturity and updates principle citation & effectiveness counters.
func (d *RoleDossier) MarkCaseCompleted(citedPrincipleIDs []string, verifiedArtifactsDelta int) {
	d.MarkCaseCompletedWithOutcome(citedPrincipleIDs, verifiedArtifactsDelta, true)
}

// MarkCaseCompletedWithOutcome tracks whether cited principles produced a clean first-pass gate pass.
func (d *RoleDossier) MarkCaseCompletedWithOutcome(citedPrincipleIDs []string, verifiedArtifactsDelta int, cleanFirstPass bool) {
	d.Maturity.CompletedCases++
	if verifiedArtifactsDelta > 0 {
		d.Maturity.VerifiedArtifacts += verifiedArtifactsDelta
	}
	citedSet := make(map[string]bool, len(citedPrincipleIDs))
	for _, id := range citedPrincipleIDs {
		citedSet[id] = true
	}
	for i := range d.SemanticPrinciples {
		if citedSet[d.SemanticPrinciples[i].ID] {
			d.SemanticPrinciples[i].CasesSinceLastCited = 0
			d.SemanticPrinciples[i].CitedRuns++
			if cleanFirstPass {
				d.SemanticPrinciples[i].CleanFirstPassRuns++
			}
		} else {
			d.SemanticPrinciples[i].CasesSinceLastCited++
		}
	}
}

// ExtractAutoDreamCandidates groups unconsolidated episodes by (AppliesWhen, SourceZone) and promotes
// patterns backed by >= 2 distinct CaseIDs into candidate Principles for ConsolidateDream.
func (d *RoleDossier) ExtractAutoDreamCandidates() []Principle {
	type group struct {
		appliesWhen string
		sourceZone  zone.Zone
		tainted     bool
		cases       []string
		latestClaim string
	}
	var order []string
	byKey := make(map[string]*group)
	for _, ep := range d.EpisodicBuffer {
		if ep.Consolidated || strings.TrimSpace(ep.AppliesWhen) == "" {
			continue
		}
		// Never promote tainted episodes into active secure principles!
		if d.Zone == zone.Secure && (ep.Tainted || ep.SourceZone == zone.Open) {
			continue
		}
		key := fmt.Sprintf("%s|%s|tainted=%t", strings.ToLower(strings.TrimSpace(ep.AppliesWhen)), ep.SourceZone, ep.Tainted)
		g, ok := byKey[key]
		if !ok {
			g = &group{appliesWhen: strings.TrimSpace(ep.AppliesWhen), sourceZone: ep.SourceZone, tainted: ep.Tainted}
			byKey[key] = g
			order = append(order, key)
		}
		g.cases = append(g.cases, ep.CaseID)
		g.latestClaim = ep.Lesson
	}

	var out []Principle
	for idx, key := range order {
		g := byKey[key]
		if countUnique(g.cases) < 2 {
			continue
		}
		cand := Principle{
			ID:            fmt.Sprintf("prin_%s_r%d_%d", d.SeatID, d.DreamRevision+1, idx+1),
			SourceZone:    g.sourceZone,
			Tainted:       g.tainted,
			Claim:         g.latestClaim,
			AppliesWhen:   g.appliesWhen,
			EvidenceCases: uniqueStrings(g.cases),
		}
		if estimateTokens(cand.Claim+cand.AppliesWhen) <= d.maxItemTokens() {
			out = append(out, cand)
		}
	}
	return out
}

func matchesAppliesWhen(appliesWhen, excludes, contextStr string) bool {
	aw := strings.ToLower(strings.TrimSpace(appliesWhen))
	ctxLower := strings.ToLower(contextStr)
	if excludes != "" && ctxLower != "" && strings.Contains(ctxLower, strings.ToLower(strings.TrimSpace(excludes))) {
		return false
	}
	if aw == "" || aw == "*" || aw == "all" || aw == "always" || ctxLower == "" {
		return true
	}
	if strings.Contains(ctxLower, aw) {
		return true
	}
	for _, tok := range strings.FieldsFunc(aw, func(r rune) bool {
		return r == ' ' || r == ',' || r == '/' || r == ':' || r == ';'
	}) {
		if len(tok) >= 3 && strings.Contains(ctxLower, tok) {
			return true
		}
	}
	return false
}

func uniqueStrings(items []string) []string {
	seen := make(map[string]bool, len(items))
	var out []string
	for _, s := range items {
		s = strings.TrimSpace(s)
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func (d *RoleDossier) maxItemTokens() int {
	if d.Budgets.MaxItemTokens > 0 {
		return d.Budgets.MaxItemTokens
	}
	return DefaultMaxItemTokens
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
