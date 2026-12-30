package port

import "context"

// IssueDependencyReader returns complete official issue references in both directions.
// A partial read must fail, never represent a deletion.
type IssueDependencyReader interface {
	FetchIssueDependencies(context.Context, string) (IssueDependencies, error)
}
type IssueDependencies struct {
	BlockedBy []string
	Blocking  []string
}
