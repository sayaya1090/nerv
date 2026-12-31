package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	org "github.com/sayaya1090/nerv/sdk/organalysis"
)

var (
	ErrOrgProposalNotFound       = errors.New("organization proposal not found")
	ErrStaleProposalApproval     = errors.New("organization proposal decision does not match current version, config hash, or target node")
	ErrOrgProposalCooldownActive = errors.New("organization proposal is deferred within cooldown window")
	ErrOrgProposalRejectedGuard  = errors.New("organization proposal was rejected and evidence has not changed")
	ErrOrgProposalNotApprovable  = errors.New("organization proposal requires edits or is no longer open")
	ErrOrgProposalScopeDenied    = errors.New("organization proposal belongs to a different workspace")
)

const (
	OrgActionProvisionSeat = "provision_seat"
	OrgActionMultiSession  = "multi_session"
	OrgActionMergeScope    = "merge_scope"
	OrgActionReassignScope = "reassign_scope"
	OrgActionKeep          = "keep"

	OrgProposalStateOpen      = "open"
	OrgProposalStateNeedsEdit = "needs_edit"
	OrgProposalStateApproved  = "approved"
	OrgProposalStateDeferred  = "deferred"
	OrgProposalStateRejected  = "rejected"
)

// OrgProposalScope identifies the authorized boundary of an org optimization diagnosis or proposal.
type OrgProposalScope struct {
	NodeID      string    `json:"node_id"`
	Zone        zone.Zone `json:"zone"`
	WorkspaceID string    `json:"workspace_id,omitempty"`
	RepoIDs     []string  `json:"repo_ids,omitempty"`
	WindowDays  int       `json:"window_days,omitempty"`
}

// OrgAlternative compares one of the three mandatory options: keep_current, multi_session, provision_seat.
type OrgAlternative = org.OrgAlternative

// OrgRoleDelta previews before/after R&R changes on an existing seat and affected workspaces.
type OrgRoleDelta struct {
	SeatID             string   `json:"seat_id"`
	Before             string   `json:"before"`
	After              string   `json:"after"`
	ImpactedWorkspaces []string `json:"impacted_workspaces,omitempty"`
}

// OrgSeatChangeConfig describes the proposed seat or role boundary change (drafted without mutating config).
type OrgSeatChangeConfig struct {
	SeatID               string         `json:"seat_id,omitempty"`
	Name                 string         `json:"name,omitempty"`
	ArchetypeID          string         `json:"archetype_id,omitempty"`
	Zone                 zone.Zone      `json:"zone,omitempty"`
	RepoID               string         `json:"repo_id,omitempty"`
	AreaKey              string         `json:"area_key,omitempty"`
	StartDir             string         `json:"start_dir,omitempty"`
	Folder               string         `json:"folder,omitempty"`
	Delegate             string         `json:"delegate,omitempty"`
	Model                string         `json:"model,omitempty"`
	EndpointProfile      string         `json:"endpoint_profile,omitempty"`
	WorkspaceIDs         []string       `json:"workspace_ids,omitempty"`
	Responsibility       string         `json:"responsibility,omitempty"`
	Instructions         string         `json:"instructions,omitempty"`
	UpdatedExistingRoles []OrgRoleDelta `json:"updated_existing_roles,omitempty"`
	ReferenceCases       []string       `json:"reference_cases,omitempty"`
	ReferenceArtifacts   []string       `json:"reference_artifacts,omitempty"`
}

// OrgProposalApproval records the version-, hash-, and node-bound operator approval fact.
type OrgProposalApproval struct {
	ApprovedBy      string    `json:"approved_by"`
	ApprovedAt      time.Time `json:"approved_at"`
	ApprovedVersion int       `json:"approved_version"`
	ApprovedHash    string    `json:"approved_hash"`
	TargetNode      string    `json:"target_node"`
}

// OrgProposal is a global-ledger-backed organization optimization proposal surfaced in /inbox.
type OrgProposal struct {
	ProposalID         string               `json:"proposal_id"`
	Version            int                  `json:"version"`
	Scope              OrgProposalScope     `json:"scope"`
	SnapshotID         string               `json:"snapshot_id"`
	ActionKind         string               `json:"action_kind"`
	Title              string               `json:"title"`
	Rationale          string               `json:"rationale"`
	Alternatives       []OrgAlternative     `json:"alternatives"`
	CounterEvidence    []string             `json:"counter_evidence,omitempty"`
	EvidenceCaseRefs   []string             `json:"evidence_case_refs,omitempty"`
	EstimatedAddedCost string               `json:"estimated_added_cost,omitempty"`
	ProposedConfig     OrgSeatChangeConfig  `json:"proposed_config"`
	ConfigHash         string               `json:"config_hash"`
	BaseConfigVersion  string               `json:"base_config_version,omitempty"`
	ValidationIssues   []string             `json:"validation_issues,omitempty"`
	State              string               `json:"state"`
	TargetNode         string               `json:"target_node"`
	DeferUntil         *time.Time           `json:"defer_until,omitempty"`
	DecisionReason     string               `json:"decision_reason,omitempty"`
	Approval           *OrgProposalApproval `json:"approval,omitempty"`
	CreatedBy          string               `json:"created_by,omitempty"`
	CreatedAt          time.Time            `json:"created_at"`
	UpdatedAt          time.Time            `json:"updated_at"`
	JudgeUsed          bool                 `json:"judge_used"`
}

// OrgDiagnosisRequest configures an on-demand org optimization diagnosis (read-only; never mutates config/ledger).
type OrgDiagnosisRequest struct {
	Analysis    OrgAnalyzer     `json:"-"`
	Analyze     OrgPairAnalyzer `json:"-"`
	NodeID      string          `json:"node_id,omitempty"`
	Zone        zone.Zone       `json:"zone"`
	WorkspaceID string          `json:"workspace_id,omitempty"`
	RepoIDs     []string        `json:"repo_ids,omitempty"`
	WindowDays  int             `json:"window_days,omitempty"`
	MinSamples  int             `json:"min_samples,omitempty"`
	UseJudge    *bool           `json:"use_judge,omitempty"`
	Now         time.Time       `json:"-"`
}

// OrgDecisionFactor explains how an individual observed metric influenced the 3-alternative recommendation.
type OrgDecisionFactor = org.OrgDecisionFactor

// OrgDiagnosisResult returns deterministic coupling/load metrics, 3-alternative comparison, and an optional draft proposal.
type OrgDiagnosisResult struct {
	Insufficient      bool                 `json:"insufficient_samples,omitempty"`
	Scope             OrgProposalScope     `json:"scope"`
	SnapshotID        string               `json:"snapshot_id"`
	Coupling          *OrgCouplingSnapshot `json:"coupling,omitempty"`
	SampleCases       int                  `json:"sample_cases"`
	SeatCaseCounts    map[string]int       `json:"seat_case_counts"`
	ConfirmedCaseRefs []string             `json:"confirmed_case_refs"`
	JudgeUsed         bool                 `json:"judge_used"`
	JudgeWarning      string               `json:"judge_warning,omitempty"`
	RecommendedAction string               `json:"recommended_action"`
	Summary           string               `json:"summary"`
	Alternatives      []OrgAlternative     `json:"alternatives"`
	DecisionFactors   []OrgDecisionFactor  `json:"decision_factors,omitempty"`
	CounterEvidence   []string             `json:"counter_evidence,omitempty"`
	DraftProposal     *OrgProposal         `json:"draft_proposal,omitempty"`
}

// CreateOrgProposalRequest creates or revises a persisted proposal in the zone's global ledger.
type CreateOrgProposalRequest struct {
	ProposalID          string              `json:"proposal_id,omitempty"`
	ExpectedWorkspaceID string              `json:"-"`
	Scope               OrgProposalScope    `json:"scope"`
	SnapshotID          string              `json:"snapshot_id,omitempty"`
	ActionKind          string              `json:"action_kind"`
	Title               string              `json:"title"`
	Rationale           string              `json:"rationale"`
	Alternatives        []OrgAlternative    `json:"alternatives,omitempty"`
	CounterEvidence     []string            `json:"counter_evidence,omitempty"`
	EvidenceCaseRefs    []string            `json:"evidence_case_refs,omitempty"`
	EstimatedAddedCost  string              `json:"estimated_added_cost,omitempty"`
	ProposedConfig      OrgSeatChangeConfig `json:"proposed_config"`
	BaseConfigVersion   string              `json:"base_config_version,omitempty"`
	TargetNode          string              `json:"target_node,omitempty"`
	CreatedBy           string              `json:"created_by,omitempty"`
	JudgeUsed           bool                `json:"judge_used,omitempty"`
	ForceReopen         bool                `json:"force_reopen,omitempty"`
	Now                 time.Time           `json:"-"`
}

// DecideOrgProposalRequest approves, defers, or rejects an organization proposal.
type DecideOrgProposalRequest struct {
	Zone                zone.Zone `json:"zone"`
	ExpectedWorkspaceID string    `json:"-"`
	ProposalID          string    `json:"proposal_id"`
	Action              string    `json:"action"` // "approve" | "defer" | "reject"
	Actor               string    `json:"actor,omitempty"`
	Reason              string    `json:"reason,omitempty"`
	ExpectedVersion     int       `json:"expected_version,omitempty"`
	ExpectedConfigHash  string    `json:"expected_config_hash,omitempty"`
	TargetNode          string    `json:"target_node,omitempty"`
	CooldownDays        int       `json:"cooldown_days,omitempty"`
	CooldownDaysSet     bool      `json:"-"`
	Now                 time.Time `json:"-"`
}

func defaultNodeID(explicit string) string {
	if clean := strings.TrimSpace(explicit); clean != "" {
		return clean
	}
	if hn, err := os.Hostname(); err == nil && strings.TrimSpace(hn) != "" {
		return strings.TrimSpace(hn)
	}
	return "local"
}

func ComputeOrgConfigHash(cfg OrgSeatChangeConfig) string {
	raw, _ := json.Marshal(cfg)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func proposalDedupeKey(scope OrgProposalScope, actionKind string, cfg OrgSeatChangeConfig) string {
	target := strings.ToLower(strings.TrimSpace(cfg.SeatID))
	if target == "" {
		target = strings.ToLower(strings.TrimSpace(cfg.StartDir))
	}
	return strings.Join([]string{
		strings.TrimSpace(scope.NodeID),
		string(scope.Zone),
		strings.TrimSpace(scope.WorkspaceID),
		strings.TrimSpace(actionKind),
		target,
	}, "|")
}

func slugifyAreaToSeatID(area string) string {
	parts := strings.FieldsFunc(strings.ToLower(strings.TrimSpace(area)), func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'))
	})
	if len(parts) == 0 {
		return ""
	}
	if len(parts) > 2 {
		parts = parts[len(parts)-2:]
	}
	return strings.Join(parts, "-")
}

// DiagnoseOrgOptimization calls ComputeOrgCoupling directly to evaluate directional co-change coupling,
// seat load, handoffs, wait times, rework, and cache/compaction usage, optionally enriches with Judge
// using ONLY authorized scope summaries, cross-checks against host data, and returns a read-only
// 3-alternative comparison without mutating any config or ledger.
func (s *Service) DiagnoseOrgOptimization(ctx context.Context, req OrgDiagnosisRequest) (OrgDiagnosisResult, error) {
	if !req.Zone.Valid() {
		return OrgDiagnosisResult{}, zone.ErrInvalidZone
	}
	now := req.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}

	s.cfgMu.RLock()
	policy := s.orgOptPolicy
	endpointsCopy := slices.Clone(s.endpoints)
	reposCopy := make(map[string]string, len(s.repos))
	for k, v := range s.repos {
		reposCopy[k] = v
	}
	s.cfgMu.RUnlock()

	windowDays := req.WindowDays
	if windowDays <= 0 {
		windowDays = policy.WindowDays
	}
	minSamples := req.MinSamples
	if minSamples <= 0 {
		minSamples = policy.MinSamples
	}

	coupling, err := s.ComputeOrgCoupling(ctx, OrgCouplingQuery{
		Analyze:     req.Analyze,
		NodeID:      req.NodeID,
		Zone:        req.Zone,
		WorkspaceID: req.WorkspaceID,
		RepoIDs:     req.RepoIDs,
		WindowDays:  windowDays,
		Now:         now,
	})
	if err != nil {
		return OrgDiagnosisResult{}, err
	}

	seatsByID, err := s.ListSeats(ctx, req.Zone)
	if err != nil {
		return OrgDiagnosisResult{}, err
	}

	seatCaseCounts := make(map[string]int, len(coupling.Seats))
	seatIDList := make([]string, 0, len(coupling.Seats))
	for _, sr := range coupling.Seats {
		seatCaseCounts[sr.SeatID] = sr.CaseCount
		seatIDList = append(seatIDList, sr.SeatID)
	}
	// Optional harness specialized-session stats (e.g. MAGI): match strictly at the
	// same (seat, area) granularity as coupling analysis so high reuse in one area
	// (e.g. frontend) never suppresses splitting an unrelated area (e.g. backend).
	_, specStats := s.collectSpecializedSessionStats(ctx, req.Zone, strings.TrimSpace(req.WorkspaceID), seatIDList, now.Add(-time.Duration(windowDays)*24*time.Hour), now)
	// MAGI v1 hashes JSON [clean workdir, clean relative directory].
	// Derive candidate IDs locally from confirmed changes, never decode hashes as paths.
	matchAreaSpecStats := func(seatID string, d OrgDomainSummary) []port.SpecializedSessionStat {
		st, ok := seatsByID[seatID]
		if !ok || len(specStats) == 0 || st.RepoID != "" && st.RepoID != d.RepoID {
			return nil
		}
		root := canonicalRepoPath(s.ConfiguredRepoPath(req.Zone, d.RepoID))
		cwd := canonicalRepoPath(s.seatHarnessProjectPath(st))
		if root == "" || cwd == "" {
			return nil
		}
		keys := map[string]bool{}
		for _, dir := range d.directories {
			rel, err := filepath.Rel(cwd, filepath.Join(root, dir))
			if err != nil || !filepath.IsLocal(rel) {
				continue
			}
			b, _ := json.Marshal([]string{cwd, filepath.Clean(rel)})
			sum := sha256.Sum256(b)
			keys[hex.EncodeToString(sum[:12])] = true
		}
		var matched []port.SpecializedSessionStat
		for _, row := range specStats {
			if row.SeatID != seatID || row.Harness != "magi" {
				continue
			}
			matches := func(a string) bool { return keys[a] }
			if len(row.AreaRuns) == 0 {
				if len(row.Areas) == 1 && matches(row.Areas[0]) {
					matched = append(matched, row)
				}
				continue
			}
			scoped := port.SpecializedSessionStat{SeatID: seatID, Harness: row.Harness, SessionKey: row.SessionKey}
			for _, run := range row.AreaRuns {
				if !slices.ContainsFunc(run.Areas, matches) {
					continue
				}
				scoped.RunCount++
				if run.Reused {
					scoped.ReuseCount++
				} else {
					scoped.CreationCount++
				}
				if run.Interrupted {
					scoped.InterruptedCount++
				}
			}
			if scoped.RunCount > 0 {
				matched = append(matched, scoped)
			}
		}
		return matched
	}

	decision, err := runDiagnosis(ctx, req.Analysis, coupling, minSamples, matchAreaSpecStats)
	if err != nil {
		return OrgDiagnosisResult{}, err
	}
	recommended, summary, decisionFactors, alts, counterEvidence := decision.Action, decision.Summary, decision.Factors, decision.Alternatives, decision.Counter
	var bestSplitDomain *OrgDomainSummary
	if decision.Split != "" {
		for i := range coupling.Domains {
			if coupling.Domains[i].DomainID == decision.Split {
				bestSplitDomain = &coupling.Domains[i]
			}
		}
	}
	// Derive realistic domain-based draft config (not seat+"-specialist" cloning!).
	var draftCfg OrgSeatChangeConfig
	draftTitle := "에이전트 구성 최적화 검토"
	draftRationale := summary
	var evidenceRefs []string
	if bestSplitDomain != nil {
		evidenceRefs = slices.Clone(bestSplitDomain.CaseRefs)
		derivedSeatID := slugifyAreaToSeatID(bestSplitDomain.Area)
		if derivedSeatID == "" {
			derivedSeatID = strings.ToLower(bestSplitDomain.RepoID) + "-domain"
		}
		draftTitle = "신규 에이전트 생성 제안 — " + bestSplitDomain.Area
		// Find primary existing seat currently handling this domain to inherit runtime/endpoint & compute R&R delta.
		ownerSeatID := ""
		ownerCount := 0
		for sid, cnt := range bestSplitDomain.Seats {
			if cnt > ownerCount || (cnt == ownerCount && sid < ownerSeatID) {
				ownerSeatID = sid
				ownerCount = cnt
			}
		}
		draftCfg = OrgSeatChangeConfig{
			SeatID:         derivedSeatID,
			Name:           bestSplitDomain.Area + " (" + bestSplitDomain.RepoID + ")",
			Zone:           req.Zone,
			RepoID:         bestSplitDomain.RepoID,
			AreaKey:        bestSplitDomain.Area,
			StartDir:       bestSplitDomain.Area,
			Responsibility: fmt.Sprintf("%s 저장소의 %s 영역 전담 (외부 동시 변경률 %.0f%%)", bestSplitDomain.RepoID, bestSplitDomain.Area, *decision.Ratio*100),
			ReferenceCases: slices.Clone(bestSplitDomain.CaseRefs),
		}
		if req.WorkspaceID != "" {
			draftCfg.WorkspaceIDs = []string{strings.TrimSpace(req.WorkspaceID)}
		}
		if ownerSeatID != "" {
			if st, ok := seatsByID[ownerSeatID]; ok {
				draftCfg.ArchetypeID = string(st.ArchetypeID)
				draftCfg.Delegate = st.Delegate
				draftCfg.Model = st.Model
				draftCfg.EndpointProfile = st.EndpointProfile
				draftCfg.UpdatedExistingRoles = []OrgRoleDelta{
					{
						SeatID: ownerSeatID,
						Before: st.Responsibility,
						After:  strings.TrimSpace(st.Responsibility + " (" + bestSplitDomain.Area + " 영역은 " + derivedSeatID + "로 이관)"),
					},
				}
			}
		}
	} else {
		evidenceRefs = slices.Clone(coupling.CaseRefs)
	}

	// Optional Judge enrichment receiving FULL scoped coupling/load/handoff summary.
	judgeUsed := false
	judgeWarning := ""
	useJudge := req.UseJudge == nil || *req.UseJudge
	if useJudge {
		s.cfgMu.RLock()
		judge := s.judges[req.Zone]
		s.cfgMu.RUnlock()
		if judge != nil {
			prompt := "Evaluate agent organization optimization strictly from the provided deterministic coupling, handoff, wait, rework, and usage snapshot. " +
				"Compare three alternatives (keep_current, multi_session, provision_seat). " +
				"Return verdict as one of keep|multi_session|provision_seat|merge_scope|reassign_scope, " +
				"reason as concise rationale, and ids as suggested domain seat IDs."
			jResp, jErr := judge.Judge(ctx, prompt, map[string]any{
				"scope":                 coupling.Zone,
				"workspace_id":          coupling.WorkspaceID,
				"snapshot_id":           coupling.SnapshotID,
				"confirmed_samples":     coupling.ConfirmedCaseSamples,
				"missing_coverage_rate": coupling.MissingCoverageRate,
				"domains":               coupling.Domains,
				"coupling_pairs":        coupling.CouplingPairs,
				"seats":                 coupling.Seats,
				"handoffs":              coupling.Handoffs,
				"counter_evidence":      counterEvidence,
			})
			if jErr != nil {
				judgeWarning = "judge unavailable; fell back to deterministic coupling metrics: " + jErr.Error()
			} else {
				judgeUsed = true
				if strings.TrimSpace(jResp.Reason) != "" {
					summary = strings.TrimSpace(jResp.Reason)
					draftRationale = summary
				}
				switch strings.ToLower(strings.TrimSpace(jResp.Verdict)) {
				case OrgActionProvisionSeat, OrgActionMultiSession, OrgActionMergeScope, OrgActionReassignScope, OrgActionKeep:
					recommended = strings.ToLower(strings.TrimSpace(jResp.Verdict))
					for i := range alts {
						alts[i].Recommended = (recommended == OrgActionKeep && alts[i].Option == "keep_current") ||
							(recommended == OrgActionMultiSession && alts[i].Option == "multi_session") ||
							(recommended == OrgActionProvisionSeat && alts[i].Option == "provision_seat")
					}
				}
				// Reconcile draft config with the final Judge verdict so stale seat drafts never linger.
				switch recommended {
				case OrgActionKeep:
					draftCfg = OrgSeatChangeConfig{Zone: req.Zone}
					draftTitle = "현행 에이전트 구성 유지 검토"
				case OrgActionMultiSession:
					draftCfg = OrgSeatChangeConfig{Zone: req.Zone}
					draftCfg.SeatID = decision.Overloaded
					draftTitle = "기존 에이전트 멀티세션 병렬 실행 검토"
				case OrgActionProvisionSeat:
					if len(jResp.IDs) > 0 && strings.TrimSpace(jResp.IDs[0]) != "" {
						draftCfg.SeatID = strings.TrimSpace(jResp.IDs[0])
						draftTitle = "신규 에이전트 생성 제안 — " + draftCfg.SeatID
					}
					if draftCfg.Zone == "" {
						draftCfg.Zone = req.Zone
					}
				case OrgActionMergeScope, OrgActionReassignScope:
					if len(jResp.IDs) > 0 && strings.TrimSpace(jResp.IDs[0]) != "" {
						draftCfg.SeatID = strings.TrimSpace(jResp.IDs[0])
					}
					draftTitle = "에이전트 담당 영역 조정 제안"
				}
			}
		} else {
			judgeWarning = "no judge configured for zone; deterministic coupling metrics and manual drafting remain available"
		}
	}

	scope := OrgProposalScope{
		NodeID:      coupling.NodeID,
		Zone:        coupling.Zone,
		WorkspaceID: coupling.WorkspaceID,
		RepoIDs:     slices.Clone(coupling.RepoIDs),
		WindowDays:  coupling.WindowDays,
	}

	estAddedCost := "1 additional resident slot + cross-seat handoff overhead"
	switch recommended {
	case OrgActionKeep:
		estAddedCost = "No additional resident slot cost"
	case OrgActionMultiSession:
		estAddedCost = "Additional session prefill tokens; no new resident slot"
	}
	draft := &OrgProposal{
		ProposalID:         "",
		Version:            1,
		Scope:              scope,
		SnapshotID:         coupling.SnapshotID,
		ActionKind:         recommended,
		Title:              draftTitle,
		Rationale:          draftRationale,
		Alternatives:       alts,
		CounterEvidence:    counterEvidence,
		EvidenceCaseRefs:   evidenceRefs,
		EstimatedAddedCost: estAddedCost,
		ProposedConfig:     draftCfg,
		ConfigHash:         ComputeOrgConfigHash(draftCfg),
		State:              OrgProposalStateOpen,
		TargetNode:         coupling.NodeID,
		JudgeUsed:          judgeUsed,
	}
	if recommended == OrgActionProvisionSeat || recommended == OrgActionMergeScope || recommended == OrgActionReassignScope {
		issues := validateProposedOrgConfig(draftCfg, req.Zone, endpointsCopy, reposCopy)
		if len(issues) > 0 {
			draft.State = OrgProposalStateNeedsEdit
			draft.ValidationIssues = issues
		}
	}

	return OrgDiagnosisResult{
		Scope:             scope,
		SnapshotID:        coupling.SnapshotID,
		Coupling:          &coupling,
		Insufficient:      decision.Insufficient,
		SampleCases:       coupling.ConfirmedCaseSamples,
		SeatCaseCounts:    seatCaseCounts,
		ConfirmedCaseRefs: coupling.CaseRefs,
		JudgeUsed:         judgeUsed,
		JudgeWarning:      judgeWarning,
		RecommendedAction: recommended,
		Summary:           summary,
		Alternatives:      alts,
		DecisionFactors:   decisionFactors,
		CounterEvidence:   counterEvidence,
		DraftProposal:     draft,
	}, nil
}

func validateProposedOrgConfig(cfg OrgSeatChangeConfig, z zone.Zone, endpoints []zone.EndpointProfile, repos map[string]string) []string {
	var issues []string
	if strings.TrimSpace(cfg.SeatID) == "" {
		issues = append(issues, "seat_id is required")
	}
	if cfg.Zone != "" && cfg.Zone != z {
		issues = append(issues, fmt.Sprintf("proposed zone %q does not match scope zone %q", cfg.Zone, z))
	}
	if cfg.RepoID != "" && len(repos) > 0 {
		if _, ok := repos[cfg.RepoID]; !ok {
			issues = append(issues, fmt.Sprintf("repo_id %q is not registered on this node", cfg.RepoID))
		}
	}
	if cfg.EndpointProfile != "" && len(endpoints) > 0 {
		found := false
		for _, ep := range endpoints {
			if ep.Name == cfg.EndpointProfile {
				found = true
				if ep.Zone != z {
					issues = append(issues, fmt.Sprintf("endpoint %q zone %q does not match %q", ep.Name, ep.Zone, z))
				}
				break
			}
		}
		if !found {
			issues = append(issues, fmt.Sprintf("endpoint_profile %q is not configured", cfg.EndpointProfile))
		}
	}
	if cfg.ArchetypeID != "" {
		if _, ok := archetype.Lookup(archetype.ID(cfg.ArchetypeID)); !ok {
			issues = append(issues, fmt.Sprintf("unknown archetype_id %q", cfg.ArchetypeID))
		}
	}
	return issues
}

func (s *Service) appendGlobalProposalCAS(ctx context.Context, z zone.Zone, expectedLastSeq int64, ev ledger.Event) error {
	if casStore, ok := s.store.(interface {
		AppendGlobalIfSeq(context.Context, zone.Zone, int64, ...ledger.Event) ([]int64, error)
	}); ok {
		_, err := casStore.AppendGlobalIfSeq(ctx, z, expectedLastSeq, ev)
		return err
	}
	_, err := s.store.AppendGlobal(ctx, z, ev)
	return err
}

// CreateOrReviseOrgProposal persists a new org proposal or revises the single open proposal
// for the same (scope, action, target) in the zone's global ledger via AppendGlobalIfSeq CAS.
func (s *Service) CreateOrReviseOrgProposal(ctx context.Context, req CreateOrgProposalRequest) (OrgProposal, error) {
	if !req.Scope.Zone.Valid() {
		return OrgProposal{}, zone.ErrInvalidZone
	}
	action := strings.TrimSpace(req.ActionKind)
	if action == "" {
		action = OrgActionProvisionSeat
	}
	switch action {
	case OrgActionProvisionSeat, OrgActionMultiSession, OrgActionMergeScope, OrgActionReassignScope, OrgActionKeep:
	default:
		return OrgProposal{}, fmt.Errorf("invalid action_kind %q", action)
	}
	now := req.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}

	s.proposalMu.Lock()
	defer s.proposalMu.Unlock()

	req.Scope.NodeID = defaultNodeID(req.Scope.NodeID)
	targetNode := strings.TrimSpace(req.TargetNode)
	if targetNode == "" {
		targetNode = req.Scope.NodeID
	}

	existing, lastSeq, err := s.replayOrgProposalsLocked(ctx, req.Scope.Zone)
	if err != nil {
		return OrgProposal{}, err
	}

	s.cfgMu.RLock()
	endpointsCopy := slices.Clone(s.endpoints)
	reposCopy := make(map[string]string, len(s.repos))
	for k, v := range s.repos {
		reposCopy[k] = v
	}
	s.cfgMu.RUnlock()

	issues := validateProposedOrgConfig(req.ProposedConfig, req.Scope.Zone, endpointsCopy, reposCopy)
	nextState := OrgProposalStateOpen
	if len(issues) > 0 {
		nextState = OrgProposalStateNeedsEdit
	}
	cfgHash := ComputeOrgConfigHash(req.ProposedConfig)
	dedupeKey := proposalDedupeKey(req.Scope, action, req.ProposedConfig)

	var matched *OrgProposal
	if strings.TrimSpace(req.ProposalID) != "" {
		if p, ok := existing[strings.TrimSpace(req.ProposalID)]; ok {
			cp := p
			matched = &cp
		}
	}
	if matched == nil {
		for _, p := range existing {
			if proposalDedupeKey(p.Scope, p.ActionKind, p.ProposedConfig) == dedupeKey {
				cp := p
				matched = &cp
				break
			}
		}
	}

	if matched != nil {
		// P1-3: Enforce workspace ownership so a workspace caller cannot revise another workspace's proposal.
		if expWS := strings.TrimSpace(req.ExpectedWorkspaceID); expWS != "" && strings.TrimSpace(matched.Scope.WorkspaceID) != expWS {
			return OrgProposal{}, ErrOrgProposalScopeDenied
		}
		switch matched.State {
		case OrgProposalStateDeferred:
			if matched.DeferUntil != nil && now.Before(*matched.DeferUntil) && !req.ForceReopen {
				return OrgProposal{}, fmt.Errorf("%w: until %s", ErrOrgProposalCooldownActive, matched.DeferUntil.UTC().Format(time.RFC3339))
			}
		case OrgProposalStateRejected:
			if !req.ForceReopen && strings.TrimSpace(req.SnapshotID) == strings.TrimSpace(matched.SnapshotID) {
				return OrgProposal{}, ErrOrgProposalRejectedGuard
			}
		}
		revised := *matched
		revised.Version = matched.Version + 1
		revised.Scope = req.Scope
		if strings.TrimSpace(req.SnapshotID) != "" {
			revised.SnapshotID = strings.TrimSpace(req.SnapshotID)
		}
		revised.ActionKind = action
		if strings.TrimSpace(req.Title) != "" {
			revised.Title = strings.TrimSpace(req.Title)
		}
		if strings.TrimSpace(req.Rationale) != "" {
			revised.Rationale = strings.TrimSpace(req.Rationale)
		}
		if len(req.Alternatives) > 0 {
			revised.Alternatives = slices.Clone(req.Alternatives)
		}
		revised.CounterEvidence = slices.Clone(req.CounterEvidence)
		revised.EvidenceCaseRefs = slices.Clone(req.EvidenceCaseRefs)
		if strings.TrimSpace(req.EstimatedAddedCost) != "" {
			revised.EstimatedAddedCost = strings.TrimSpace(req.EstimatedAddedCost)
		}
		revised.ProposedConfig = req.ProposedConfig
		revised.ConfigHash = cfgHash
		if strings.TrimSpace(req.BaseConfigVersion) != "" {
			revised.BaseConfigVersion = strings.TrimSpace(req.BaseConfigVersion)
		}
		revised.ValidationIssues = issues
		revised.State = nextState
		revised.TargetNode = targetNode
		revised.DeferUntil = nil
		revised.DecisionReason = ""
		revised.Approval = nil
		revised.UpdatedAt = now
		revised.JudgeUsed = req.JudgeUsed

		raw, _ := json.Marshal(revised)
		if err := s.appendGlobalProposalCAS(ctx, req.Scope.Zone, lastSeq, ledger.Event{
			Type: ledger.OrgProposalRevised,
			Zone: req.Scope.Zone,
			TS:   now,
			Data: raw,
		}); err != nil {
			return OrgProposal{}, err
		}
		return revised, nil
	}

	propID := strings.TrimSpace(req.ProposalID)
	if propID == "" {
		sum := sha256.Sum256([]byte(dedupeKey + "|" + now.UTC().Format(time.RFC3339Nano)))
		propID = "orgp_" + hex.EncodeToString(sum[:6])
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = "에이전트 구성 최적화 제안 — " + strings.TrimSpace(req.ProposedConfig.SeatID)
	}
	created := OrgProposal{
		ProposalID:         propID,
		Version:            1,
		Scope:              req.Scope,
		SnapshotID:         strings.TrimSpace(req.SnapshotID),
		ActionKind:         action,
		Title:              title,
		Rationale:          strings.TrimSpace(req.Rationale),
		Alternatives:       slices.Clone(req.Alternatives),
		CounterEvidence:    slices.Clone(req.CounterEvidence),
		EvidenceCaseRefs:   slices.Clone(req.EvidenceCaseRefs),
		EstimatedAddedCost: strings.TrimSpace(req.EstimatedAddedCost),
		ProposedConfig:     req.ProposedConfig,
		ConfigHash:         cfgHash,
		BaseConfigVersion:  strings.TrimSpace(req.BaseConfigVersion),
		ValidationIssues:   issues,
		State:              nextState,
		TargetNode:         targetNode,
		CreatedBy:          strings.TrimSpace(req.CreatedBy),
		CreatedAt:          now,
		UpdatedAt:          now,
		JudgeUsed:          req.JudgeUsed,
	}
	raw, _ := json.Marshal(created)
	if err := s.appendGlobalProposalCAS(ctx, req.Scope.Zone, lastSeq, ledger.Event{
		Type: ledger.OrgProposalCreated,
		Zone: req.Scope.Zone,
		TS:   now,
		Data: raw,
	}); err != nil {
		return OrgProposal{}, err
	}
	return created, nil
}

// ListOrgProposals replays global-ledger org proposals within readerZone and optional workspaceID.
func (s *Service) ListOrgProposals(ctx context.Context, readerZone zone.Zone, workspaceID string, includeClosed bool) ([]OrgProposal, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	byID, _, err := s.replayOrgProposalsLocked(ctx, readerZone)
	if err != nil {
		return nil, err
	}
	wsID := strings.TrimSpace(workspaceID)
	out := make([]OrgProposal, 0, len(byID))
	for _, p := range byID {
		if wsID != "" && strings.TrimSpace(p.Scope.WorkspaceID) != wsID {
			continue
		}
		if !includeClosed && p.State != OrgProposalStateOpen && p.State != OrgProposalStateNeedsEdit {
			continue
		}
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b OrgProposal) int {
		if !a.UpdatedAt.Equal(b.UpdatedAt) {
			if a.UpdatedAt.After(b.UpdatedAt) {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ProposalID, b.ProposalID)
	})
	return out, nil
}

// DecideOrgProposal records approve, defer, or reject on an org proposal via AppendGlobalIfSeq CAS.
// Enforces workspace ownership, terminal-state transition guards, and version/hash/node binding.
func (s *Service) GetOrgProposal(ctx context.Context, readerZone zone.Zone, proposalID string) (OrgProposal, error) {
	cleanID := strings.TrimSpace(proposalID)
	if cleanID == "" {
		return OrgProposal{}, ErrOrgProposalNotFound
	}
	list, err := s.ListOrgProposals(ctx, readerZone, "", true)
	if err != nil {
		return OrgProposal{}, err
	}
	for _, p := range list {
		if p.ProposalID == cleanID {
			return p, nil
		}
	}
	return OrgProposal{}, ErrOrgProposalNotFound
}

func (s *Service) DecideOrgProposal(ctx context.Context, req DecideOrgProposalRequest) (OrgProposal, error) {
	if !req.Zone.Valid() {
		return OrgProposal{}, zone.ErrInvalidZone
	}
	pid := strings.TrimSpace(req.ProposalID)
	if pid == "" {
		return OrgProposal{}, ErrOrgProposalNotFound
	}
	now := req.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}

	s.proposalMu.Lock()
	defer s.proposalMu.Unlock()

	byID, lastSeq, err := s.replayOrgProposalsLocked(ctx, req.Zone)
	if err != nil {
		return OrgProposal{}, err
	}
	cur, ok := byID[pid]
	if !ok {
		return OrgProposal{}, ErrOrgProposalNotFound
	}

	// P1-3: Enforce workspace ownership on proposal decisions.
	if expWS := strings.TrimSpace(req.ExpectedWorkspaceID); expWS != "" && strings.TrimSpace(cur.Scope.WorkspaceID) != expWS {
		return OrgProposal{}, ErrOrgProposalScopeDenied
	}

	action := strings.ToLower(strings.TrimSpace(req.Action))
	var evType ledger.Type
	next := cur
	next.UpdatedAt = now
	next.DecisionReason = strings.TrimSpace(req.Reason)

	switch action {
	case "approve":
		if cur.State != OrgProposalStateOpen {
			return OrgProposal{}, fmt.Errorf("%w: current state is %q", ErrOrgProposalNotApprovable, cur.State)
		}
		if req.ExpectedVersion != cur.Version ||
			strings.TrimSpace(req.ExpectedConfigHash) != cur.ConfigHash ||
			(strings.TrimSpace(req.TargetNode) != "" && strings.TrimSpace(req.TargetNode) != cur.TargetNode) {
			return OrgProposal{}, ErrStaleProposalApproval
		}
		next.State = OrgProposalStateApproved
		next.Approval = &OrgProposalApproval{
			ApprovedBy:      strings.TrimSpace(req.Actor),
			ApprovedAt:      now,
			ApprovedVersion: cur.Version,
			ApprovedHash:    cur.ConfigHash,
			TargetNode:      cur.TargetNode,
		}
		evType = ledger.OrgProposalApproved
	case "defer":
		if cur.State != OrgProposalStateOpen && cur.State != OrgProposalStateNeedsEdit {
			return OrgProposal{}, fmt.Errorf("%w: cannot defer proposal in state %q", ErrOrgProposalNotApprovable, cur.State)
		}
		if req.ExpectedVersion > 0 && req.ExpectedVersion != cur.Version {
			return OrgProposal{}, ErrStaleProposalApproval
		}
		var cooldown int
		switch {
		case req.CooldownDaysSet || req.CooldownDays > 0:
			cooldown = req.CooldownDays
			if cooldown < 0 {
				cooldown = 0
			}
		default:
			s.cfgMu.RLock()
			policyDays := s.orgOptPolicy.DeferCooldownDays
			policySet := s.orgOptPolicy.DeferCooldownSet
			s.cfgMu.RUnlock()
			if policySet || policyDays > 0 {
				cooldown = policyDays
				if cooldown < 0 {
					cooldown = 0
				}
			} else {
				cooldown = 14
			}
		}
		next.State = OrgProposalStateDeferred
		if cooldown == 0 {
			next.DeferUntil = nil
		} else {
			until := now.Add(time.Duration(cooldown) * 24 * time.Hour).UTC()
			next.DeferUntil = &until
		}
		evType = ledger.OrgProposalDeferred
	case "reject":
		if cur.State != OrgProposalStateOpen && cur.State != OrgProposalStateNeedsEdit && cur.State != OrgProposalStateDeferred {
			return OrgProposal{}, fmt.Errorf("%w: cannot reject proposal in state %q", ErrOrgProposalNotApprovable, cur.State)
		}
		if req.ExpectedVersion > 0 && req.ExpectedVersion != cur.Version {
			return OrgProposal{}, ErrStaleProposalApproval
		}
		next.State = OrgProposalStateRejected
		next.DeferUntil = nil
		evType = ledger.OrgProposalRejected
	default:
		return OrgProposal{}, fmt.Errorf("unsupported proposal decision action %q", req.Action)
	}

	raw, _ := json.Marshal(next)
	if err := s.appendGlobalProposalCAS(ctx, req.Zone, lastSeq, ledger.Event{
		Type: evType,
		Zone: req.Zone,
		TS:   now,
		Data: raw,
	}); err != nil {
		return OrgProposal{}, err
	}
	return next, nil
}

func (s *Service) replayOrgProposalsLocked(ctx context.Context, z zone.Zone) (map[string]OrgProposal, int64, error) {
	evs, err := s.store.ReadGlobal(ctx, z, z, 0)
	if err != nil {
		return nil, 0, err
	}
	var lastSeq int64
	byID := make(map[string]OrgProposal)
	for _, ev := range evs {
		if ev.Seq > lastSeq {
			lastSeq = ev.Seq
		}
		switch ev.Type {
		case ledger.OrgProposalCreated, ledger.OrgProposalRevised, ledger.OrgProposalApproved, ledger.OrgProposalDeferred, ledger.OrgProposalRejected:
			var p OrgProposal
			if json.Unmarshal(ev.Data, &p) == nil && p.ProposalID != "" {
				byID[p.ProposalID] = p
			}
		}
	}
	return byID, lastSeq, nil
}
