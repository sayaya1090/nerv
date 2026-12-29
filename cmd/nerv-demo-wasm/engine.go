package main

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/telemetry"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

type releaseReadinessInput struct {
	Release           delivery.Release                     `json:"release"`
	Issues            map[string]delivery.Issue            `json:"issues,omitempty"`
	ResolvedDecisions map[string]delivery.VerifiedDecision `json:"resolved_decisions,omitempty"`
	StageID           string                               `json:"stage_id,omitempty"`
	StageEnv          delivery.DeployEnvironment           `json:"stage_env,omitempty"`
}

type releaseReadinessOutput struct {
	Ready            bool     `json:"ready"`
	MilestonesPassed int      `json:"milestones_passed"`
	MilestonesTotal  int      `json:"milestones_total"`
	Blockers         []string `json:"blockers"`
	Error            string   `json:"error,omitempty"`
}

// EvaluateReleaseReadinessJSON executes internal/core/delivery readiness evaluation
// (whole-release or per-stage) from a JSON payload and returns the JSON ReadinessReport.
func EvaluateReleaseReadinessJSON(raw string) string {
	var in releaseReadinessInput
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		return marshalJSON(releaseReadinessOutput{Blockers: []string{}, Error: "invalid readiness input: " + err.Error()})
	}
	var rep delivery.ReadinessReport
	if sid := strings.TrimSpace(in.StageID); sid != "" {
		env := in.StageEnv
		if env == "" {
			env = in.Release.Deployment.Environment
		}
		rep = in.Release.CheckStageReadiness(sid, env, in.Issues, in.ResolvedDecisions, time.Now())
	} else {
		rep = in.Release.CheckReadiness(in.Issues, in.ResolvedDecisions, time.Now())
	}
	blockers := rep.Blockers
	if blockers == nil {
		blockers = []string{}
	}
	return marshalJSON(releaseReadinessOutput{
		Ready:            rep.Ready,
		MilestonesPassed: rep.MilestonesPassed,
		MilestonesTotal:  rep.MilestonesTotal,
		Blockers:         blockers,
	})
}

type zoneFlowInput struct {
	Src           zone.Zone `json:"src"`
	Dst           zone.Zone `json:"dst"`
	Text          string    `json:"text,omitempty"`
	ExtraLiterals []string  `json:"extra_literals,omitempty"`
}

type zoneFlowOutput struct {
	Allowed  bool   `json:"allowed"`
	SrcValid bool   `json:"src_valid"`
	DstValid bool   `json:"dst_valid"`
	Redacted string `json:"redacted,omitempty"`
	Error    string `json:"error,omitempty"`
}

// CheckZoneFlowJSON evaluates internal/core/zone directional flow rules and optional secret redaction.
func CheckZoneFlowJSON(raw string) string {
	var in zoneFlowInput
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		return marshalJSON(zoneFlowOutput{Error: "invalid zone flow input: " + err.Error()})
	}
	out := zoneFlowOutput{
		Allowed:  zone.CanFlowDirect(in.Src, in.Dst),
		SrcValid: in.Src.Valid(),
		DstValid: in.Dst.Valid(),
	}
	if in.Text != "" {
		out.Redacted = zone.RedactSecrets(in.Text, in.ExtraLiterals...)
	}
	return marshalJSON(out)
}

// RedactSecretsText masks secret tokens using internal/core/zone.RedactSecrets.
func RedactSecretsText(text string, extra ...string) string {
	return zone.RedactSecrets(text, extra...)
}

type approvalQualityInput struct {
	Samples []telemetry.DecisionAuditSample `json:"samples"`
}

// ComputeApprovalQualityJSON computes internal/core/telemetry.ComputeApprovalQuality metrics.
// Accepts either a JSON array of DecisionAuditSample or {"samples": [...]}.
func ComputeApprovalQualityJSON(raw string) string {
	trimmed := strings.TrimSpace(raw)
	var samples []telemetry.DecisionAuditSample
	if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal([]byte(trimmed), &samples); err != nil {
			return marshalJSON(map[string]string{"error": "invalid approval samples: " + err.Error()})
		}
	} else {
		var wrapped approvalQualityInput
		if err := json.Unmarshal([]byte(trimmed), &wrapped); err != nil {
			return marshalJSON(map[string]string{"error": "invalid approval samples: " + err.Error()})
		}
		samples = wrapped.Samples
	}
	return marshalJSON(telemetry.ComputeApprovalQuality(samples))
}

type caseTransitionInput struct {
	From   caseflow.HillState `json:"from"`
	To     caseflow.HillState `json:"to"`
	Action string             `json:"action,omitempty"`
}

type caseTransitionOutput struct {
	Valid      bool   `json:"valid"`
	FromUphill bool   `json:"from_uphill"`
	ToUphill   bool   `json:"to_uphill"`
	Reason     string `json:"reason,omitempty"`
	Error      string `json:"error,omitempty"`
}

var canonicalHillStates = map[caseflow.HillState]bool{
	caseflow.Triage:            true,
	caseflow.Investigating:     true,
	caseflow.AtRisk:            true,
	caseflow.Coordinating:      true,
	caseflow.PactDrafted:       true,
	caseflow.CrestReview:       true,
	caseflow.CellRunning:       true,
	caseflow.GateChecking:      true,
	caseflow.Integrating:       true,
	caseflow.BlockedOnDecision: true,
	caseflow.Verified:          true,
	caseflow.Closed:            true,
}

// ValidateCaseTransitionJSON validates canonical caseflow HillState transitions.
func ValidateCaseTransitionJSON(raw string) string {
	var in caseTransitionInput
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		return marshalJSON(caseTransitionOutput{Error: "invalid case transition input: " + err.Error()})
	}
	if !canonicalHillStates[in.From] {
		return marshalJSON(caseTransitionOutput{Valid: false, Reason: "unknown source state"})
	}
	out := caseTransitionOutput{
		FromUphill: in.From.IsUphill(),
		ToUphill:   in.To.IsUphill(),
	}
	if act := strings.TrimSpace(in.Action); act != "" {
		c := &caseflow.Case{ID: "CASE-WASM", State: in.From}
		var err error
		switch act {
		case "admit":
			err = c.Admit()
		case "start_coordinating":
			err = c.StartCoordinating()
		case "discard_integrating":
			err = c.DiscardIntegrating()
		default:
			return marshalJSON(caseTransitionOutput{Valid: false, FromUphill: out.FromUphill, Reason: "unknown action"})
		}
		if err != nil {
			out.Valid = false
			out.Reason = err.Error()
			return marshalJSON(out)
		}
		out.Valid = true
		out.ToUphill = c.State.IsUphill()
		return marshalJSON(out)
	}
	if !canonicalHillStates[in.To] {
		out.Valid = false
		out.Reason = "unknown target state"
		return marshalJSON(out)
	}
	if in.From == in.To {
		out.Valid = true
		return marshalJSON(out)
	}
	if in.From == caseflow.Closed {
		out.Valid = false
		out.Reason = "closed case cannot transition"
		return marshalJSON(out)
	}
	out.Valid = true
	return marshalJSON(out)
}

func marshalJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return `{"error":"marshal failure"}`
	}
	return string(b)
}
