package port

import (
	"context"
	"time"
)

// ProviderQuotaReader is optional. Binding is an internal change detector, never a wire ID.
// An empty binding means this runtime cannot query its own provider.
type ProviderQuotaReader interface {
	QuotaBinding() string
	ReadProviderQuota(context.Context) QuotaReading
}

type QuotaReading struct {
	Status  string
	Windows []ProviderWindow
}

type ProviderWindow struct {
	ID              string     `json:"id"`
	DurationSeconds *int64     `json:"duration_seconds"`
	RemainingPct    *float64   `json:"remaining_pct"`
	Used            *float64   `json:"used"`
	Limit           *float64   `json:"limit"`
	Unit            *string    `json:"unit"`
	ResetAt         *time.Time `json:"reset_at"`
}
