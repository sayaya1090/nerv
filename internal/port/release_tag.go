package port

import "context"

// ReleaseTagReader has no dispatch, fetch-to-disk or ref mutation capability.
type ReleaseTagReader interface {
	ReadReleaseTag(ctx context.Context, tag, candidate string) ReleaseTagObservation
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
