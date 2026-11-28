package app

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/forecast"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// DefaultRunnerAllowlist returns NERV's built-in safe verification runner IDs (docs/CONTRACTS.md §4.1).
func DefaultRunnerAllowlist() map[string]bool {
	return map[string]bool{
		"nerv-check-json-schema":    true,
		"nerv-check-citations":      true,
		"nerv-check-strict-extract": true,
		"go-test":                   true,
		"gradle-test":               true,
		"cargo-test":                true,
		"buf-lint":                  true,
		"buf-breaking":              true,
		"oasdiff-breaking":          true,
	}
}

// Service coordinates Case lifecycle, Decision Inbox, Declassification Gate, Seat/Artifact Hub,
// and Downhill Cell execution & topological Integration Cell merges.
type Service struct {
	store       port.LedgerStore
	declass     port.Declassifier
	cells       port.CellProvider
	runners     port.RunnerExecutor
	artifacts   port.ArtifactStore
	dossiers    port.DossierStore
	delegates   map[string]port.DelegateAdapter
	endpoints   []zone.EndpointProfile
	runnerAllow map[string]bool
	releaseMu   sync.Mutex
}

// NewService constructs the core NERV application coordinator.
func NewService(store port.LedgerStore, declass port.Declassifier) *Service {
	svc := &Service{
		store:       store,
		declass:     declass,
		runnerAllow: DefaultRunnerAllowlist(),
	}
	if as, ok := store.(port.ArtifactStore); ok {
		svc.artifacts = as
	}
	if ds, ok := store.(port.DossierStore); ok {
		svc.dossiers = ds
	}
	return svc
}

// WithExecutionEngine attaches isolated CellProvider, allowlisted RunnerExecutor, and DelegateAdapters.
func (s *Service) WithExecutionEngine(
	cells port.CellProvider,
	runners port.RunnerExecutor,
	delegates map[string]port.DelegateAdapter,
) *Service {
	s.cells = cells
	s.runners = runners
	s.delegates = delegates
	return s
}

// WithEndpoints registers operator-configured EndpointProfiles (from nerv.toml) for failover planning.
func (s *Service) WithEndpoints(eps []zone.EndpointProfile) *Service {
	s.endpoints = slices.Clone(eps)
	return s
}

// Artifacts returns the bound ArtifactStore port.
func (s *Service) Artifacts() port.ArtifactStore {
	return s.artifacts
}

// Dossiers returns the bound DossierStore port.
func (s *Service) Dossiers() port.DossierStore {
	return s.dossiers
}

type caseOpenedPayload struct {
	Goal       string    `json:"goal"`
	Zone       zone.Zone `json:"zone"`
	MaxMinutes int       `json:"max_minutes"`
	MaxCostUSD float64   `json:"max_cost_usd"`
}

type hillMovedPayload struct {
	From         caseflow.HillState `json:"from"`
	To           caseflow.HillState `json:"to"`
	ResumeTarget caseflow.HillState `json:"resume_target,omitempty"`
	Reason       string             `json:"reason,omitempty"`
}

type decisionResolvedPayload struct {
	DecisionID     string    `json:"decision_id"`
	Action         string    `json:"action"`
	ExtendMinutes  int       `json:"extend_minutes,omitempty"`
	ExtendCostUSD  float64   `json:"extend_cost_usd,omitempty"`
	CorrectionNote string    `json:"correction_note,omitempty"`
	SourceZone     zone.Zone `json:"source_zone"`
}

// OpenCase creates a new Case, admits it to Uphill Investigating, and records facts to the case ledger.
func (s *Service) OpenCase(ctx context.Context, id, goal string, z zone.Zone, maxMinutes int, maxCostUSD float64) (*caseflow.Case, error) {
	c, err := caseflow.New(id, goal, z, maxMinutes, maxCostUSD)
	if err != nil {
		return nil, err
	}
	openData, err := json.Marshal(caseOpenedPayload{
		Goal: goal, Zone: z, MaxMinutes: maxMinutes, MaxCostUSD: maxCostUSD,
	})
	if err != nil {
		return nil, err
	}
	moveData, err := json.Marshal(hillMovedPayload{
		From: caseflow.Triage, To: caseflow.Investigating, Reason: "admitted from CLI",
	})
	if err != nil {
		return nil, err
	}
	if _, err := s.store.AppendCase(ctx, id,
		ledger.Event{Type: ledger.CaseOpened, CaseID: id, Zone: z, Actor: ledger.Actor{Kind: "manager", ID: "local"}, Data: openData},
		ledger.Event{Type: ledger.HillMoved, CaseID: id, Zone: z, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: moveData},
	); err != nil {
		return nil, err
	}
	_ = c.Admit()
	return c, nil
}

// RequestDeclassification runs the deterministic scanner first; if clean, queues a DecisionItem
// (decision_id = "dec_*", ref_id = "decl_*") in the Manager Decision Inbox; if dirty, records
// artifact.declass_rejected to the secure global ledger.
func (s *Service) RequestDeclassification(ctx context.Context, caseID, decisionID, sourceURI, summary string) (port.ScanReceipt, error) {
	if !strings.HasPrefix(decisionID, "dec_") {
		decisionID = "dec_" + decisionID
	}
	declassID := "decl_" + strings.TrimPrefix(decisionID, "dec_")
	receipt := s.declass.Scan(summary)
	if !receipt.Passed {
		rejData, _ := json.Marshal(map[string]any{
			"declass_id":  declassID,
			"decision_id": decisionID,
			"source_uri":  sourceURI,
			"stage":       "scanner",
			"reasons":     receipt.Findings,
		})
		_, err := s.store.AppendGlobal(ctx, zone.Secure, ledger.Event{
			Type: ledger.ArtifactDeclassRejected, CaseID: caseID, Zone: zone.Secure,
			Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: rejData,
		})
		return receipt, err
	}

	c, err := s.LoadCase(ctx, caseID)
	if err != nil {
		return receipt, err
	}
	if c.Zone != zone.Secure {
		return receipt, fmt.Errorf("declassification review requires a secure case")
	}
	pubHash := sha256Hex([]byte(summary))
	targetPubURI := sourceURI
	if !strings.HasSuffix(targetPubURI, ".public") {
		targetPubURI += ".public"
	}
	var srcSHA, prodSeat, prodArch string
	if s.artifacts != nil {
		if srcRec, found, lErr := s.artifacts.Lookup(ctx, zone.Secure, sourceURI); lErr == nil && found {
			srcSHA = srcRec.SHA256
			prodSeat = srcRec.ProducerSeat
			prodArch = srcRec.ProducerArchetype
		}
	}

	dec := caseflow.DecisionItem{
		DecisionID:   decisionID,
		RefID:        declassID,
		TargetSHA256: pubHash,
		Declassify: &caseflow.DeclassifySpec{
			DeclassID:           declassID,
			SourceURI:           sourceURI,
			SourceSHA256:        srcSHA,
			TargetPublicURI:     targetPubURI,
			PublicPayload:       summary,
			PublicPayloadSHA256: pubHash,
			ProducerSeat:        prodSeat,
			ProducerArchetype:   prodArch,
		},
		CaseID:         caseID,
		Kind:           caseflow.KindDeclassify,
		RiskTier:       caseflow.DefaultRiskTier(caseflow.KindDeclassify),
		BlockingCase:   false,
		Headline:       fmt.Sprintf("산출물 %s 비식별 공개본(.public) 반출 승인 요청", sourceURI),
		BlockingImpact: "반출 승인 전까지 open 구역 후속 태스크 대기",
		TriedAndEvidence: []string{
			fmt.Sprintf("자동 스캐너 규칙 %d개 통과: %s", len(receipt.CheckedRules), strings.Join(receipt.CheckedRules, ", ")),
			fmt.Sprintf("public_payload_sha256: %s", pubHash),
		},
		Options: []caseflow.DecisionOption{
			{OptionID: "approve_public", Label: "(권장) 공개본 허브 게시 승인", ExpectedOutcome: "open 뷰에 .public 파생본 등재", Risk: "문맥상 비정형 기밀 유무 최종 확인 필요"},
			{OptionID: "reject_declass", Label: "반출 거절", ExpectedOutcome: "외부 공유 차단", Risk: "open 구역 태스크 수행 불가"},
		},
		ApproveOptions: []string{"approve_public"},
		SystemActions:  []string{"defer", "abort_case"},
		Recommendation: "approve_public",
	}
	b, err := json.Marshal(dec)
	if err != nil {
		return receipt, err
	}
	_, err = s.store.AppendCase(ctx, caseID, ledger.Event{
		Type: ledger.DecisionRequested, CaseID: caseID, Zone: zone.Secure,
		Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: b,
	})
	return receipt, err
}

// ResolveDecision appends a manager decision resolution to the case ledger.
// When resolving a delegate_failover card with "failover_<agent>", it automatically hot-swaps
// the affected Seat's Delegate while preserving its RoleDossier.
func (s *Service) ResolveDecision(ctx context.Context, caseID, decisionID, option string) error {
	c, err := s.LoadCase(ctx, caseID)
	if err != nil {
		return err
	}
	decItem := c.Decisions[decisionID]
	if decItem.Kind == caseflow.KindDeclassify && decItem.Declassify != nil {
		allowed := decItem.ApproveOptions
		if len(allowed) == 0 {
			allowed = []string{"approve_public", "approve_declass"}
		}
		if slices.Contains(allowed, option) {
			return s.ApproveDeclassification(ctx, DeclassifyApproval{
				CaseID:               caseID,
				DecisionID:           decisionID,
				DeclassID:            decItem.Declassify.DeclassID,
				ApprovalOption:       option,
				ApprovedBy:           "manager",
				SourceArtifactURI:    decItem.Declassify.SourceURI,
				ExpectedSourceSHA256: decItem.Declassify.SourceSHA256,
				TargetPublicURI:      decItem.Declassify.TargetPublicURI,
				PublicPayload:        decItem.Declassify.PublicPayload,
				ExpectedPublicSHA256: decItem.Declassify.PublicPayloadSHA256,
				ProducerSeat:         decItem.Declassify.ProducerSeat,
				ProducerArchetype:    decItem.Declassify.ProducerArchetype,
			})
		}
	}
	return s.resolveDecisionRecordOnly(ctx, c, caseID, decisionID, option)
}

func (s *Service) resolveDecisionRecordOnly(ctx context.Context, c *caseflow.Case, caseID, decisionID, option string) error {
	decItem := c.Decisions[decisionID]
	prev := c.State
	if err := c.ResolveDecision(decisionID, option, 0, 0); err != nil {
		return err
	}
	if decItem.Kind == caseflow.KindDelegateFailover && decItem.RefID != "" {
		seats, sErr := s.ListSeats(ctx, zone.Secure)
		if sErr != nil {
			return sErr
		}
		st, exists := seats[decItem.RefID]
		if !exists {
			return fmt.Errorf("failover target seat %q not found", decItem.RefID)
		}
		switch {
		case strings.HasPrefix(option, "failover_"):
			newDel := strings.TrimPrefix(option, "failover_")
			if err := s.SwitchSeatRouting(ctx, st.SeatID, st.Zone, SeatRoutingUpdate{
				NewDelegate: newDel, Reason: "delegate_failover approved", DecisionID: decisionID,
			}); err != nil {
				return err
			}
		case strings.HasPrefix(option, "switch_model:"):
			newMod := strings.TrimPrefix(option, "switch_model:")
			if err := s.SwitchSeatRouting(ctx, st.SeatID, st.Zone, SeatRoutingUpdate{
				NewModel: newMod, Reason: "model failover approved", DecisionID: decisionID,
			}); err != nil {
				return err
			}
		case strings.HasPrefix(option, "switch_endpoint:"):
			epName := strings.TrimPrefix(option, "switch_endpoint:")
			foundEP := false
			for i := range s.endpoints {
				if s.endpoints[i].Name == epName {
					foundEP = true
					if err := s.SwitchSeatRouting(ctx, st.SeatID, st.Zone, SeatRoutingUpdate{
						NewEndpoint: &s.endpoints[i], Reason: "endpoint failover approved", DecisionID: decisionID,
					}); err != nil {
						return err
					}
					break
				}
			}
			if !foundEP {
				return fmt.Errorf("failover endpoint %q is not configured", epName)
			}
		}
	}
	resData, _ := json.Marshal(decisionResolvedPayload{
		DecisionID: decisionID, Action: option, SourceZone: c.Zone,
	})
	evs := []ledger.Event{{
		Type: ledger.DecisionResolved, CaseID: caseID, Zone: c.Zone,
		Actor: ledger.Actor{Kind: "manager", ID: "local"}, Data: resData,
	}}
	if c.State != prev {
		mvData, _ := json.Marshal(hillMovedPayload{From: prev, To: c.State, Reason: "decision resolved"})
		evs = append(evs, ledger.Event{
			Type: ledger.HillMoved, CaseID: caseID, Zone: c.Zone,
			Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: mvData,
		})
	}
	_, err := s.store.AppendCase(ctx, caseID, evs...)
	return err
}

// LoadCase reconstructs a Case deterministically by replaying its JSONL event stream.
func (s *Service) LoadCase(ctx context.Context, caseID string) (*caseflow.Case, error) {
	evs, err := s.store.ReadCase(ctx, caseID, 0)
	if err != nil {
		return nil, err
	}
	if len(evs) == 0 {
		return nil, fmt.Errorf("case %q not found", caseID)
	}
	var c *caseflow.Case
	for _, ev := range evs {
		switch ev.Type {
		case ledger.CaseOpened:
			var p caseOpenedPayload
			if err := json.Unmarshal(ev.Data, &p); err != nil {
				return nil, err
			}
			c, err = caseflow.New(caseID, p.Goal, p.Zone, p.MaxMinutes, p.MaxCostUSD)
			if err != nil {
				return nil, err
			}
		case ledger.HillMoved:
			if c == nil {
				continue
			}
			var p hillMovedPayload
			if err := json.Unmarshal(ev.Data, &p); err != nil {
				return nil, err
			}
			c.State = p.To
			if p.ResumeTarget != "" {
				c.ResumeTarget = p.ResumeTarget
			}
		case ledger.EvidenceRecorded:
			if c != nil {
				c.RecordEvidence()
			}
		case ledger.DecisionRequested:
			if c == nil {
				continue
			}
			var d caseflow.DecisionItem
			if err := json.Unmarshal(ev.Data, &d); err != nil {
				return nil, err
			}
			_ = c.RequestDecision(d)
		case ledger.DecisionResolved:
			if c == nil {
				continue
			}
			var p decisionResolvedPayload
			if err := json.Unmarshal(ev.Data, &p); err != nil {
				return nil, err
			}
			_ = c.ResolveDecision(p.DecisionID, p.Action, p.ExtendMinutes, p.ExtendCostUSD)
		}
	}
	return c, nil
}

// DashboardRow pairs a reconstructed Case with its computed ForecastView.
type DashboardRow struct {
	Case     *caseflow.Case
	Forecast forecast.View
}

// Dashboard reconstructs all Cases and pending Decision Inbox items from the ledger.
func (s *Service) Dashboard(ctx context.Context) ([]DashboardRow, []caseflow.DecisionItem, error) {
	ids, err := s.store.ListCases(ctx)
	if err != nil {
		return nil, nil, err
	}
	rows := make([]DashboardRow, 0, len(ids))
	var inbox []caseflow.DecisionItem
	for _, id := range ids {
		c, err := s.LoadCase(ctx, id)
		if err != nil {
			return nil, nil, err
		}
		fv := forecast.Compute(c, nil, nil, nil, nil, 1)
		rows = append(rows, DashboardRow{Case: c, Forecast: fv})
		for _, d := range c.Decisions {
			if !d.Resolved {
				inbox = append(inbox, d)
			}
		}
	}
	return rows, inbox, nil
}
