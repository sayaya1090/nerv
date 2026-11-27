package port

import (
	"context"

	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// ProbeResult reports a native agent harness's health, version, model family, and endpoint.
type ProbeResult struct {
	Delegate    string `json:"delegate"`
	Version     string `json:"version"`
	ModelFamily string `json:"model_family"`
	Healthy     bool   `json:"healthy"`
}

// ConsultRequest runs a strictly read-only investigation or coordination turn.
type ConsultRequest struct {
	RunID      string    `json:"run_id"`
	Workdir    string    `json:"workdir"`
	Zone       zone.Zone `json:"zone"`
	Prompt     string    `json:"prompt"`
	JSONSchema string    `json:"json_schema,omitempty"`
}

// ExecuteRequest runs a scoped task inside an isolated Cell directory.
type ExecuteRequest struct {
	RunID      string    `json:"run_id"`
	CellPath   string    `json:"cell_path"`
	Zone       zone.Zone `json:"zone"`
	Task       pact.Task `json:"task"`
	MaxCostUSD float64   `json:"max_cost_usd,omitempty"`
}

// VerifyRequest audits a candidate diff and runner output inside a disposable Verify Cell.
type VerifyRequest struct {
	RunID          string    `json:"run_id"`
	VerifyCellPath string    `json:"verify_cell_path"`
	Zone           zone.Zone `json:"zone"`
	SchemaPath     string    `json:"schema_path"`
	Prompt         string    `json:"prompt"`
}

// RunOutput captures normalized output and resource consumption from a Delegate turn.
type RunOutput struct {
	Text       string `json:"text"`
	TokensUsed int    `json:"tokens_used"`
	DurationMS int64  `json:"duration_ms"`
}

// DelegateAdapter wraps a native agent harness (magi, agy, claude, codex) behind 5 operations.
type DelegateAdapter interface {
	Name() string
	Probe(ctx context.Context) (ProbeResult, error)
	Consult(ctx context.Context, req ConsultRequest) (RunOutput, error)
	Execute(ctx context.Context, req ExecuteRequest) (RunOutput, error)
	Verify(ctx context.Context, req VerifyRequest) (RunOutput, error)
	Interrupt(ctx context.Context, runID string) error
}

// LedgerStore persists global (zone-separated) and per-case append-only JSONL event streams.
type LedgerStore interface {
	AppendGlobal(ctx context.Context, targetZone zone.Zone, evs ...ledger.Event) ([]int64, error)
	ReadGlobal(ctx context.Context, readerZone, targetZone zone.Zone, fromSeq int64) ([]ledger.Event, error)
	AppendCase(ctx context.Context, caseID string, evs ...ledger.Event) ([]int64, error)
	ReadCase(ctx context.Context, caseID string, fromSeq int64) ([]ledger.Event, error)
	ListCases(ctx context.Context) ([]string, error)
}

// ScanReceipt summarizes deterministic secret/path/domain checks on a declassification draft.
type ScanReceipt struct {
	Passed       bool     `json:"passed"`
	CheckedRules []string `json:"checked_rules"`
	Findings     []string `json:"findings"`
}

// Declassifier scans secure-to-open outbound summaries before queuing manager approval.
type Declassifier interface {
	Scan(text string) ScanReceipt
}
