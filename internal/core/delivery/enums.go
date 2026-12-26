package delivery

import "strings"

// MilestoneTrigger controls whether a CI milestone observes existing runs or dispatches workflows.
type MilestoneTrigger string

const (
	TriggerObserve  MilestoneTrigger = "observe"
	TriggerDispatch MilestoneTrigger = "dispatch"
)

// NormalizeMilestoneTrigger trims whitespace and lowercases a raw trigger value.
func NormalizeMilestoneTrigger(raw string) MilestoneTrigger {
	return MilestoneTrigger(strings.ToLower(strings.TrimSpace(raw)))
}

// Valid reports whether t is a recognized MilestoneTrigger value (or empty default).
func (t MilestoneTrigger) Valid() bool {
	switch t {
	case "", TriggerObserve, TriggerDispatch:
		return true
	default:
		return false
	}
}

// Effective returns t when set to a recognized value, defaulting to TriggerObserve.
func (t MilestoneTrigger) Effective() MilestoneTrigger {
	if t == TriggerDispatch {
		return TriggerDispatch
	}
	return TriggerObserve
}

// DeploymentMode declares whether a deployment stage records rollouts or syncs via GitOps.
type DeploymentMode string

const (
	DeployModeRecord DeploymentMode = "record"
	DeployModeSync   DeploymentMode = "sync"
)

// NormalizeDeploymentMode trims whitespace and lowercases a raw deployment_mode value.
func NormalizeDeploymentMode(raw string) DeploymentMode {
	return DeploymentMode(strings.ToLower(strings.TrimSpace(raw)))
}

// Valid reports whether m is a recognized DeploymentMode value (or empty default).
func (m DeploymentMode) Valid() bool {
	switch m {
	case "", DeployModeRecord, DeployModeSync:
		return true
	default:
		return false
	}
}

// Effective returns m when set to DeployModeSync, defaulting to DeployModeRecord.
func (m DeploymentMode) Effective() DeploymentMode {
	if m == DeployModeSync {
		return DeployModeSync
	}
	return DeployModeRecord
}

// IssueHandling classifies how an inbound issue should be handled during triage and routing.
type IssueHandling string

const (
	HandlingDefect       IssueHandling = "defect"
	HandlingEnvironment  IssueHandling = "environment"
	HandlingEnhancement  IssueHandling = "enhancement"
	HandlingQuestion     IssueHandling = "question"
	HandlingOther        IssueHandling = "other"
	HandlingUnclassified IssueHandling = "unclassified"
	HandlingAutoCase     IssueHandling = "auto_case"
	HandlingManual       IssueHandling = "manual"
	HandlingIgnore       IssueHandling = "ignore"
)

// NormalizeIssueHandling trims whitespace and lowercases a raw handling value.
func NormalizeIssueHandling(raw string) IssueHandling {
	return IssueHandling(strings.ToLower(strings.TrimSpace(raw)))
}

// Valid reports whether h is a recognized non-empty IssueHandling enum value.
func (h IssueHandling) Valid() bool {
	switch h {
	case HandlingDefect, HandlingEnvironment, HandlingEnhancement, HandlingQuestion, HandlingOther, HandlingUnclassified,
		HandlingAutoCase, HandlingManual, HandlingIgnore:
		return true
	default:
		return false
	}
}

// ValidTriageCategory reports whether h is a recognized issue classification category (or empty to clear).
func (h IssueHandling) ValidTriageCategory() bool {
	switch h {
	case "", HandlingDefect, HandlingEnvironment, HandlingEnhancement, HandlingQuestion, HandlingOther, HandlingUnclassified:
		return true
	default:
		return false
	}
}
