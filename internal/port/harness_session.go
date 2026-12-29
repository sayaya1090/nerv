package port

import "context"

// NativeSession describes a top-level, resumable session. The application
// checks every workspace before showing content or requesting an import.
type NativeSession struct {
	ID, Title, UpdatedAt string
	WorkspaceURIs        string
	Directory            string
}

// Roots are resolved by the host, never supplied by an agent or extension.
// The catalog owns its storage layout and decoding.
type SessionCatalog interface {
	List(ctx context.Context, dataRoot string) ([]NativeSession, error)
}

// SessionImporter is optional for discovery-only stores. ImportSnapshot
// must leave the source untouched and preserve any existing continuation.
type SessionImporter interface {
	SessionCatalog
	Lookup(ctx context.Context, dataRoot, id string) (NativeSession, error)
	ImportSnapshot(ctx context.Context, dataRoot, sessionHome string, session NativeSession) error
}
