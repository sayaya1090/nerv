package port

import (
	"context"
	"errors"
)

var (
	ErrRepositoryUnavailable = errors.New("repository adapter unavailable")
	ErrNotRepository         = errors.New("not a git repository")
	ErrNotAncestor           = errors.New("commit is not an ancestor")
)

// RepositoryPorts keeps optional analytics and release operations out of
// work cell and peer consumers. Only the composition root supplies these.
type RepositoryPorts struct {
	Read     RepositoryReader
	History  RepositoryHistory
	Checkout ReleaseCheckout
}

type RepositoryReader interface {
	BranchReader
	PeerReader
	RepositoryFiles
	FolderReader
	ResolveCommit(ctx context.Context, dir, ref string) (string, error)
	LocalTag(ctx context.Context, dir, ref string) (string, error)
}

type BranchReader interface {
	ValidRef(ctx context.Context, ref string) error
	RemoteRefs(ctx context.Context, dir string) (string, error)
	Remotes(ctx context.Context, dir string) (string, error)
	LocalBranches(ctx context.Context, dir string) (string, error)
}

type PeerReader interface {
	Tracked(ctx context.Context, dir, path string) (bool, error)
	Head(ctx context.Context, dir string) (string, error)
	GitDir(ctx context.Context, dir string) (string, error)
	LocalTip(ctx context.Context, dir, branch string) (string, error)
	CheckAncestor(ctx context.Context, dir, base, tip string) error
	Cherry(ctx context.Context, dir, base, head, limit string) (string, error)
	DiffStat(ctx context.Context, dir, base, head string) (string, error)
}

type RepositoryFiles interface {
	ChangedPaths(ctx context.Context, dir, base, head string) (string, error)
	FileAt(ctx context.Context, dir, ref, path string) ([]byte, bool, error)
	TreeEntry(ctx context.Context, dir, sha, path string) ([]byte, error)
	BlobSize(ctx context.Context, dir, oid string) (int, error)
	Blob(ctx context.Context, dir, oid string) ([]byte, error)
}

type FolderReader interface {
	TopLevel(ctx context.Context, dir string) (string, error)
	CommonDir(ctx context.Context, dir string) (string, error)
}

type RepositoryHistory interface {
	CommitPaths(ctx context.Context, dir, sha string) ([]byte, error)
	CaseCommits(ctx context.Context, dir, caseID string) ([]byte, error)
}

type ReleaseCheckout interface {
	OriginBranch(ctx context.Context, dir string) (string, error)
	CurrentBranch(ctx context.Context, dir string) (string, error)
	FetchOrigin(ctx context.Context, dir, branch string) error
	CheckoutCandidate(ctx context.Context, dir, commit string) (CandidateWorktree, error)
}

// CandidateWorktree owns only the temporary detached checkout it created.
type CandidateWorktree interface {
	Path() string
	Remove(context.Context) error
	// DetachedWrapper returns a fixed shell prefix for cleanup after server exit.
	DetachedWrapper() []string
}
