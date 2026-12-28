package port

import "context"

// ReleaseWorkflowPreflight checks immutable publication targets before the
// dispatcher records a sending receipt. It must not mutate remote state.
type ReleaseWorkflowPreflight interface {
	CheckReleaseWorkflow(ctx context.Context, workflow, candidate string, inputs map[string]string) error
}

// ReleaseTagPreflight checks the exact tag resolved from pinned input mappings.
type ReleaseTagPreflight interface {
	CheckReleaseTag(ctx context.Context, tag, candidate string) error
}

// ReleaseTagReader has no dispatch, fetch-to-disk or ref mutation capability.
type ReleaseTagReader interface {
	ReadReleaseTag(ctx context.Context, tag, candidate string) ReleaseTagObservation
}

// ReleaseTagRefReader omits release notes from time-sensitive gate checks.
type ReleaseTagRefReader interface {
	ReadReleaseTagRef(ctx context.Context, tag, candidate string) ReleaseTagObservation
}

type ReleaseTagObservation struct {
	Status      string `json:"status"`
	ObjectType  string `json:"object_type,omitempty"`
	ObjectSHA   string `json:"object_sha,omitempty"`
	CommitSHA   string `json:"commit_sha,omitempty"`
	NotesStatus string `json:"notes_status"`
	NotesBase   string `json:"notes_compare_base,omitempty"`
	NotesHead   string `json:"notes_head,omitempty"`
}
