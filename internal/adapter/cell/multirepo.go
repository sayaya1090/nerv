package cell

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var (
	_ port.TransactionalRepoCellProvider = (*MultiRepoProvider)(nil)
	_ port.RemoteBranchSyncer            = (*MultiRepoProvider)(nil)
	_ port.RemoteBranchSyncer            = (*GitWorktreeProvider)(nil)
)

var ErrRepoNotRegistered = errors.New("repository id is not registered in MultiRepoProvider")

// MultiRepoProvider routes Cell creation, verification, and integration merges across multiple
// independent microservice Git repositories (Polyrepo MSA) while preserving open-zone zero-mount isolation.
type MultiRepoProvider struct {
	mu          sync.RWMutex
	cellsRoot   string
	defaultRepo string
	providers   map[string]*GitWorktreeProvider
}

// NewMultiRepoProvider initializes per-repository GitWorktreeProviders under cellsRoot/<repoID>.
func NewMultiRepoProvider(repos map[string]string, defaultRepo, cellsRoot string) (*MultiRepoProvider, error) {
	if len(repos) == 0 {
		return nil, errors.New("repos map must not be empty")
	}
	provMap := make(map[string]*GitWorktreeProvider, len(repos))
	var names []string
	for id, repoPath := range repos {
		cleanID := strings.TrimSpace(id)
		if cleanID == "" {
			continue
		}
		gp, err := NewGitWorktreeProvider(repoPath, filepath.Join(cellsRoot, sanitizeToken(cleanID)))
		if err != nil {
			return nil, fmt.Errorf("repo %q: %w", cleanID, err)
		}
		provMap[cleanID] = gp
		names = append(names, cleanID)
	}
	sort.Strings(names)
	if defaultRepo == "" {
		if _, ok := provMap["default"]; ok {
			defaultRepo = "default"
		} else {
			defaultRepo = names[0]
		}
	}
	if _, ok := provMap[defaultRepo]; !ok {
		return nil, fmt.Errorf("%w: default repo %q", ErrRepoNotRegistered, defaultRepo)
	}
	return &MultiRepoProvider{cellsRoot: cellsRoot, defaultRepo: defaultRepo, providers: provMap}, nil
}

// WithFolderRepositories keeps the default provider's existing on-disk layout.
func WithFolderRepositories(p *GitWorktreeProvider) *MultiRepoProvider {
	return &MultiRepoProvider{cellsRoot: p.cellsRoot, defaultRepo: "default", providers: map[string]*GitWorktreeProvider{"default": p}}
}

// BindFolderRepository routes a discovered Git seat folder without changing nerv.toml.
func (m *MultiRepoProvider) BindFolderRepository(root string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := fmt.Sprintf("folder-%x", sha256.Sum256([]byte(root)))
	if existing := m.providers[id]; existing != nil {
		if existing.repoRoot != root {
			return "", errors.New("folder repository ID conflict")
		}
		return id, nil
	}
	p, err := NewGitWorktreeProvider(root, filepath.Join(m.cellsRoot, id))
	if err != nil {
		return "", err
	}
	m.providers[id] = p
	return id, nil
}

// SyncRepos hot-reloads the configured [repos.*] map in place so newly added or updated
// repositories from POST /api/settings are immediately usable for worktree creation without
// restarting the server. Existing folder-* seat bindings are preserved.
func (m *MultiRepoProvider) SyncRepos(repos map[string]string) error {
	if len(repos) == 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	next := make(map[string]*GitWorktreeProvider, len(repos)+len(m.providers))
	// Preserve dynamic seat folder bindings (`folder-*`).
	for k, v := range m.providers {
		if strings.HasPrefix(k, "folder-") && v != nil {
			next[k] = v
		}
	}
	var names []string
	for id, repoPath := range repos {
		cleanID := strings.TrimSpace(id)
		cleanPath := strings.TrimSpace(repoPath)
		if cleanID == "" || cleanPath == "" {
			continue
		}
		absPath, err := evalExistingPath(cleanPath)
		if err != nil {
			return fmt.Errorf("repo %q: %w", cleanID, err)
		}
		if existing := m.providers[cleanID]; existing != nil && existing.repoRoot == absPath {
			next[cleanID] = existing
		} else {
			gp, err := NewGitWorktreeProvider(absPath, filepath.Join(m.cellsRoot, sanitizeToken(cleanID)))
			if err != nil {
				return fmt.Errorf("repo %q: %w", cleanID, err)
			}
			next[cleanID] = gp
		}
		names = append(names, cleanID)
	}
	if len(names) == 0 {
		return nil
	}
	sort.Strings(names)
	m.providers = next
	if _, ok := m.providers[m.defaultRepo]; !ok {
		if _, hasDefault := m.providers["default"]; hasDefault {
			m.defaultRepo = "default"
		} else {
			m.defaultRepo = names[0]
		}
	}
	return nil
}

// HasRepo reports whether repoID is explicitly registered in m.
func (m *MultiRepoProvider) HasRepo(repoID string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.providers[strings.TrimSpace(repoID)]
	return ok
}

// ForRepo resolves the GitWorktreeProvider for repoID (falling back to defaultRepo when empty).
func (m *MultiRepoProvider) ForRepo(repoID string) (*GitWorktreeProvider, string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	id := strings.TrimSpace(repoID)
	if id == "" {
		id = m.defaultRepo
	}
	p, ok := m.providers[id]
	if !ok {
		return nil, "", fmt.Errorf("%w: %q (save [repos.%s] in Settings or restart server if nerv.toml was edited directly)", ErrRepoNotRegistered, id, id)
	}
	return p, id, nil
}

func (m *MultiRepoProvider) CreateWorkCell(ctx context.Context, caseID, taskID string, z zone.Zone, baseRef string) (port.Cell, error) {
	return m.CreateWorkCellForRepo(ctx, m.defaultRepo, caseID, taskID, z, baseRef)
}

func (m *MultiRepoProvider) CreateWorkCellForRepo(ctx context.Context, repoID, caseID, taskID string, z zone.Zone, baseRef string) (port.Cell, error) {
	p, resolvedID, err := m.ForRepo(repoID)
	if err != nil {
		return port.Cell{}, err
	}
	c, err := p.CreateWorkCell(ctx, caseID, taskID, z, baseRef)
	if err != nil {
		return port.Cell{}, err
	}
	c.RepoID = resolvedID
	return c, nil
}

func (m *MultiRepoProvider) CommitWorkCell(ctx context.Context, c port.Cell, message string) (port.Cell, bool, error) {
	p, resolvedID, err := m.ForRepo(c.RepoID)
	if err != nil {
		return c, false, err
	}
	out, changed, err := p.CommitWorkCell(ctx, c, message)
	out.RepoID = resolvedID
	return out, changed, err
}

func (m *MultiRepoProvider) CreateVerifyCell(ctx context.Context, source port.Cell) (port.Cell, error) {
	p, resolvedID, err := m.ForRepo(source.RepoID)
	if err != nil {
		return port.Cell{}, err
	}
	vc, err := p.CreateVerifyCell(ctx, source)
	if err != nil {
		return port.Cell{}, err
	}
	vc.RepoID = resolvedID
	return vc, nil
}

func (m *MultiRepoProvider) CreateIntegrationCell(ctx context.Context, caseID, targetBranch string) (port.Cell, error) {
	return m.CreateIntegrationCellForRepo(ctx, m.defaultRepo, caseID, targetBranch)
}

func (m *MultiRepoProvider) PreparePeerIntegration(ctx context.Context, repoID, branch, tip string) error {
	p, _, err := m.ForRepo(repoID)
	if err != nil {
		return err
	}
	return p.PreparePeerIntegration(ctx, repoID, branch, tip)
}

func (m *MultiRepoProvider) CreateIntegrationCellForRepo(ctx context.Context, repoID, caseID, targetBranch string) (port.Cell, error) {
	p, resolvedID, err := m.ForRepo(repoID)
	if err != nil {
		return port.Cell{}, err
	}
	ic, err := p.CreateIntegrationCell(ctx, caseID, targetBranch)
	if err != nil {
		return port.Cell{}, err
	}
	ic.RepoID = resolvedID
	return ic, nil
}

func (m *MultiRepoProvider) MergeIntoIntegration(ctx context.Context, integ port.Cell, commitSHA, message string) (string, error) {
	p, _, err := m.ForRepo(integ.RepoID)
	if err != nil {
		return "", err
	}
	return p.MergeIntoIntegration(ctx, integ, commitSHA, message)
}

func (m *MultiRepoProvider) AdvanceBranch(ctx context.Context, targetBranch, commitSHA string) error {
	return m.AdvanceBranchForRepo(ctx, m.defaultRepo, targetBranch, commitSHA)
}

func (m *MultiRepoProvider) AdvanceBranchForRepo(ctx context.Context, repoID, targetBranch, commitSHA string) error {
	p, _, err := m.ForRepo(repoID)
	if err != nil {
		return err
	}
	return p.AdvanceBranch(ctx, targetBranch, commitSHA)
}

func (m *MultiRepoProvider) CheckFastForwardForRepo(ctx context.Context, repoID, targetBranch, commitSHA string) (string, error) {
	p, _, err := m.ForRepo(repoID)
	if err != nil {
		return "", err
	}
	return p.CheckFastForward(ctx, targetBranch, commitSHA)
}

func (m *MultiRepoProvider) ResetBranchForRepo(ctx context.Context, repoID, targetBranch, expectedCurrentSHA, restoreSHA string) error {
	p, _, err := m.ForRepo(repoID)
	if err != nil {
		return err
	}
	return p.ResetBranch(ctx, targetBranch, expectedCurrentSHA, restoreSHA)
}

func (m *MultiRepoProvider) TreeHash(ctx context.Context, dir string) (string, error) {
	p, _, err := m.ForRepo(m.defaultRepo)
	if err != nil {
		return "", err
	}
	return p.TreeHash(ctx, dir)
}

// A fix may span several repositories in one workspace.
func (m *MultiRepoProvider) HasCaseWork(ctx context.Context, caseID, prBranch string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if len(m.providers) == 0 {
		return false, ErrRepoNotRegistered
	}
	for _, p := range m.providers {
		if found, err := p.HasCaseWork(ctx, caseID, prBranch); err != nil || found {
			return found, err
		}
	}
	return false, nil
}

func (m *MultiRepoProvider) PruneCaseCheckpoints(ctx context.Context, caseID string) error {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, gp := range m.providers {
		_ = gp.PruneCaseCheckpoints(ctx, caseID)
	}
	return nil
}

func (m *MultiRepoProvider) IsAncestor(ctx context.Context, repoID, ancestorSHA, descendantSHA string) (bool, error) {
	p, _, err := m.ForRepo(repoID)
	if err != nil {
		return false, err
	}
	return p.IsAncestor(ctx, repoID, ancestorSHA, descendantSHA)
}

func (m *MultiRepoProvider) Cleanup(ctx context.Context, c port.Cell) error {
	p, _, err := m.ForRepo(c.RepoID)
	if err != nil {
		return err
	}
	return p.Cleanup(ctx, c)
}

func (m *MultiRepoProvider) ReleaseCaseWorktree(ctx context.Context, c port.Cell) error {
	p, _, err := m.ForRepo(c.RepoID)
	if err != nil {
		return err
	}
	return p.ReleaseCaseWorktree(ctx, c)
}

// PruneCaseWorkBranches prunes leftover non-checked-out nerv/work/<caseID>-* branches across all registered repos.
func (m *MultiRepoProvider) PruneCaseWorkBranches(ctx context.Context, caseID string) error {
	m.mu.RLock()
	provs := make([]*GitWorktreeProvider, 0, len(m.providers))
	for _, p := range m.providers {
		provs = append(provs, p)
	}
	m.mu.RUnlock()
	var firstErr error
	for _, p := range provs {
		if err := p.PruneCaseWorkBranches(ctx, caseID); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// PruneStaleWorkBranches prunes orphaned worktrees and stale nerv/work/* branches across all registered repos.
func (m *MultiRepoProvider) PruneStaleWorkBranches(ctx context.Context, isCaseActive func(caseID string) bool) (int, int, error) {
	m.mu.RLock()
	provs := make([]*GitWorktreeProvider, 0, len(m.providers))
	for _, p := range m.providers {
		provs = append(provs, p)
	}
	m.mu.RUnlock()
	var totalBranches, totalWorktrees int
	var firstErr error
	for _, p := range provs {
		b, w, err := p.PruneStaleWorkBranches(ctx, isCaseActive)
		totalBranches += b
		totalWorktrees += w
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return totalBranches, totalWorktrees, firstErr
}

func (m *MultiRepoProvider) RemoteRepoSlug(ctx context.Context, repoID string) (string, error) {
	p, _, err := m.ForRepo(repoID)
	if err != nil {
		return "", err
	}
	return p.RemoteRepoSlug(ctx, repoID)
}

func (m *MultiRepoProvider) PushWorkBranchFF(ctx context.Context, c port.Cell, remoteBranch, token string) error {
	p, _, err := m.ForRepo(c.RepoID)
	if err != nil {
		return err
	}
	return p.PushWorkBranchFF(ctx, c, remoteBranch, token)
}

func (m *MultiRepoProvider) PushWorkBranch(ctx context.Context, c port.Cell, remoteBranch, token string) error {
	p, _, err := m.ForRepo(c.RepoID)
	if err != nil {
		return err
	}
	return p.PushWorkBranch(ctx, c, remoteBranch, token)
}

func (m *MultiRepoProvider) FetchRemoteBranch(ctx context.Context, repoID, branch, token string) (string, error) {
	p, _, err := m.ForRepo(repoID)
	if err != nil {
		return "", err
	}
	return p.FetchRemoteBranch(ctx, repoID, branch, token)
}

func (m *MultiRepoProvider) EnsureRemoteReleaseBranch(ctx context.Context, repoID, releaseBranch, baseBranch, token string) (string, error) {
	p, _, err := m.ForRepo(repoID)
	if err != nil {
		return "", err
	}
	return p.EnsureRemoteReleaseBranch(ctx, repoID, releaseBranch, baseBranch, token)
}

func (m *MultiRepoProvider) AttemptPRBaseMerge(ctx context.Context, repoID, caseID, headBranch, baseBranch, token string) (port.PRConflictMergeResult, error) {
	p, _, err := m.ForRepo(repoID)
	if err != nil {
		return port.PRConflictMergeResult{}, err
	}
	return p.AttemptPRBaseMerge(ctx, repoID, caseID, headBranch, baseBranch, token)
}

func (m *MultiRepoProvider) PrepareConflictWorkCell(ctx context.Context, repoID, caseID, taskID, headBranch, baseBranch, token string) (port.Cell, []string, error) {
	p, resolvedID, err := m.ForRepo(repoID)
	if err != nil {
		return port.Cell{}, nil, err
	}
	wc, conflicted, err := p.PrepareConflictWorkCell(ctx, repoID, caseID, taskID, headBranch, baseBranch, token)
	if err != nil {
		return port.Cell{}, nil, err
	}
	wc.RepoID = resolvedID
	return wc, conflicted, nil
}

func (m *MultiRepoProvider) PrepareReleaseConflict(ctx context.Context, repoID, caseID, taskID, head, base, token string) (port.Cell, []string, error) {
	p, id, err := m.ForRepo(repoID)
	if err != nil {
		return port.Cell{}, nil, err
	}
	c, files, err := p.PrepareReleaseConflict(ctx, id, caseID, taskID, head, base, token)
	c.RepoID = id
	return c, files, err
}
func (m *MultiRepoProvider) PushReleaseResolution(ctx context.Context, c port.Cell, head, base, expectedHead, expectedBase, token string) error {
	p, _, err := m.ForRepo(c.RepoID)
	if err != nil {
		return err
	}
	return p.PushReleaseResolution(ctx, c, head, base, expectedHead, expectedBase, token)
}
