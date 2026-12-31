package port

import "time"

// PullRequestChange is a lookup hint only. Authority, repository and zone
// come from the registered connector. Never use webhook status for a gate.
type PullRequestChange struct {
	Number     int
	CIOnly     bool
	HeadSHA    string
	ProviderAt time.Time
}

// PullRequestChangeSource is optional. The host calls it only after the same
// connector has authenticated this body through VerifyAndParseWebhook.
type PullRequestChangeSource interface {
	PullRequestChanges(headers map[string]string, body []byte) []PullRequestChange
}
