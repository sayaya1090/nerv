package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type SeatFolder struct {
	Path     string `json:"path"`
	RepoRoot string `json:"repo_root"`
	RepoID   string `json:"repo_id,omitempty"`
}

func (s *Service) InspectSeatFolder(ctx context.Context, path string) (SeatFolder, error) {
	path = strings.TrimSpace(path)
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return SeatFolder{}, err
		}
		path = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(path, "~"), "/"))
	}
	if !filepath.IsAbs(path) {
		return SeatFolder{}, errors.New("enter an absolute folder path or ~/…")
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return SeatFolder{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return SeatFolder{}, err
	}
	if !info.IsDir() {
		return SeatFolder{}, errors.New("path is not a directory")
	}
	folder := SeatFolder{Path: path}
	cmd := seatFolderGit(ctx, path, "--show-toplevel")
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && strings.Contains(string(exit.Stderr), "not a git repository") {
			return folder, nil
		}
		return SeatFolder{}, fmt.Errorf("could not inspect Git repository: %w", err)
	}
	folder.RepoRoot = canonicalRepoPath(strings.TrimSuffix(string(out), "\n"))
	// A linked worktree has a different checkout root but shares the registered repository.
	var common string
	if marker, err := os.Stat(filepath.Join(folder.RepoRoot, ".git")); err == nil && !marker.IsDir() {
		if raw, err := seatFolderGit(ctx, path, "--path-format=absolute", "--git-common-dir").Output(); err == nil {
			common = canonicalRepoPath(strings.TrimSuffix(string(raw), "\n"))
		}
	}
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	for id, root := range s.repos {
		matches := canonicalRepoPath(root) == folder.RepoRoot
		if !matches && common != "" {
			raw, err := seatFolderGit(ctx, root, "--path-format=absolute", "--git-common-dir").Output()
			matches = err == nil && canonicalRepoPath(strings.TrimSuffix(string(raw), "\n")) == common
		}
		if matches && (folder.RepoID == "" || id < folder.RepoID) {
			folder.RepoID = id
		}
	}
	return folder, nil
}

func seatFolderGit(ctx context.Context, path string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", path, "rev-parse"}, args...)...)
	cmd.Env = []string{"LC_ALL=C", "HOME=" + os.Getenv("HOME"), "PATH=" + os.Getenv("PATH")}
	return cmd
}

// A user-owned working folder is never cleaned, auto-committed or merged as a managed cell.
func (s *Service) directSeatFolder(seat archetype.Seat) (port.Cell, func(), error) {
	canonical, err := filepath.EvalSymlinks(seat.Folder)
	if err != nil {
		return port.Cell{}, nil, err
	}
	if canonical != seat.Folder || seat.Zone != zone.Secure {
		return port.Cell{}, nil, errors.New("working folder binding has changed")
	}
	info, err := os.Stat(seat.Folder)
	if err != nil {
		return port.Cell{}, nil, err
	}
	if !info.IsDir() {
		return port.Cell{}, nil, fmt.Errorf("not a folder: %s", seat.Folder)
	}
	lock := s.consultSessionLock("folder:" + seat.Folder)
	if !lock.TryLock() {
		return port.Cell{}, nil, fmt.Errorf("working folder already in use: %s", seat.Folder)
	}
	return port.Cell{Path: seat.Folder, Zone: zone.Secure, Kind: port.CellWork, RepoID: seat.RepoID}, lock.Unlock, nil
}

func (s *Service) validateManagedFolderRepo(seat archetype.Seat, repoID string) error {
	if seat.Folder == "" || repoID != "" {
		return nil
	}
	if provider, ok := s.cells.(interface{ RepositoryRoot(string) string }); ok && seat.RepoRoot != "" && canonicalRepoPath(provider.RepositoryRoot("")) == seat.RepoRoot {
		return nil
	}
	return errors.New("isolated repository operation requires a matching repository")
}

// Resolve the configured working folder at assignment time, including folders
// that became Git repositories after the seat was provisioned.
func (s *Service) caseWorktreeSeat(ctx context.Context, seat archetype.Seat) (archetype.Seat, error) {
	if seat.Folder == "" {
		return seat, nil
	}
	f, err := s.InspectSeatFolder(ctx, seat.Folder)
	if err != nil {
		return seat, err
	}
	if seat.Zone != zone.Secure || f.Path != seat.Folder || (seat.RepoRoot != "" && seat.RepoRoot != f.RepoRoot) {
		return seat, errors.New("working folder binding has changed")
	}
	if f.RepoRoot == "" {
		return seat, nil
	}
	id := f.RepoID
	if id == "" {
		if roots, ok := s.cells.(interface{ RepositoryRoot(string) string }); !ok || canonicalRepoPath(roots.RepositoryRoot("")) != f.RepoRoot {
			binder, ok := s.cells.(interface{ BindFolderRepository(string) (string, error) })
			if !ok {
				return seat, errors.New("worktree provider unavailable for seat repository")
			}
			id, err = binder.BindFolderRepository(f.RepoRoot)
			if err != nil {
				return seat, err
			}
		}
	}
	rel, err := filepath.Rel(f.RepoRoot, f.Path)
	if err != nil {
		return seat, err
	}
	seat.Folder, seat.RepoID, seat.StartDir = "", id, rel
	if rel == "." {
		seat.StartDir = ""
	}
	return seat, nil
}
