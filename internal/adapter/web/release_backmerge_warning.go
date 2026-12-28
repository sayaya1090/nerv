package web

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// unmergedBackMergeWarning warns operators planning a new release from base_branch (e.g. main)
// when the previous released release's dedicated branch (e.g. release/v0.10.88) has not yet
// been back-merged into base_branch, risking regressions of already-fixed commits.
type unmergedBackMergeWarning struct {
	ReleaseID       string `json:"release_id"`
	Version         string `json:"version"`
	RepoID          string `json:"repo_id,omitempty"`
	ReleaseBranch   string `json:"release_branch"`
	BaseBranch      string `json:"base_branch"`
	SuggestedBase   string `json:"suggested_base_branch"`
	BackMergeCaseID string `json:"backmerge_case_id,omitempty"`
	Message         string `json:"message"`
}

func (s *Server) detectUnmergedBackMergeWarningsForScope(
	z zone.Zone,
	rels map[string]delivery.Release,
	loadedCases map[string]*caseflow.Case,
) []unmergedBackMergeWarning {
	return detectUnmergedBackMergeWarnings(
		rels,
		loadedCases,
		func(repoID string) string {
			return s.svc.ConfiguredRepoPath(z, repoID)
		},
		gitBranchIsAncestorOfBase,
	)
}

func detectUnmergedBackMergeWarnings(
	rels map[string]delivery.Release,
	loadedCases map[string]*caseflow.Case,
	repoPathFor func(repoID string) string,
	checkMerged func(repoPath, relBranch, candidateSHA, baseBranch string) (merged bool, known bool),
) []unmergedBackMergeWarning {
	if len(rels) == 0 {
		return nil
	}
	// Keep the latest released release per (repo, baseBranch) that used a dedicated release branch.
	type scopeKey struct {
		repo string
		base string
	}
	latestByScope := make(map[scopeKey]delivery.Release)
	for _, rel := range rels {
		if rel.BackMergeDisabled() {
			continue
		}
		if rel.BackMerge != nil || rel.State != delivery.ReleaseReleased {
			continue
		}
		relBranch := rel.EffectiveReleaseBranch()
		baseBranch := rel.EffectiveBaseBranch()
		if baseBranch == "" {
			baseBranch = "main"
		}
		if relBranch == "" || strings.EqualFold(relBranch, baseBranch) {
			continue
		}
		k := scopeKey{
			repo: strings.ToLower(strings.TrimSpace(rel.TargetRepoID)),
			base: strings.ToLower(strings.TrimSpace(baseBranch)),
		}
		prev, ok := latestByScope[k]
		if !ok || releaseNewerThan(rel, prev) {
			latestByScope[k] = rel
		}
	}
	if len(latestByScope) == 0 {
		return nil
	}

	var out []unmergedBackMergeWarning
	for _, rel := range latestByScope {
		relBranch := rel.EffectiveReleaseBranch()
		baseBranch := rel.EffectiveBaseBranch()
		if baseBranch == "" {
			baseBranch = "main"
		}
		if bc := loadedCases[rel.BackMergeCaseID]; bc != nil && bc.BackMerge != nil && bc.BackMerge.Status == "merged" && bc.State == caseflow.Verified {
			continue
		}
		backMergeCaseID := findOpenBackMergeCaseID(loadedCases, relBranch)
		unmerged := backMergeCaseID != ""
		if !unmerged && repoPathFor != nil && checkMerged != nil {
			if repoPath := strings.TrimSpace(repoPathFor(rel.TargetRepoID)); repoPath != "" {
				if merged, known := checkMerged(repoPath, relBranch, strings.TrimSpace(rel.Deployment.CandidateSHA), baseBranch); known && !merged {
					unmerged = true
				}
			}
		}
		if !unmerged {
			continue
		}
		verLabel := strings.TrimSpace(rel.Version)
		if verLabel == "" {
			verLabel = rel.ReleaseID
		}
		msg := fmt.Sprintf("직전 릴리즈 %s (%s)이(가) %s에 아직 백머지되지 않았습니다. 백머지 완료 후 분기하거나 %s을(를) 기준 브랜치로 사용하세요.",
			verLabel, relBranch, baseBranch, relBranch)
		out = append(out, unmergedBackMergeWarning{
			ReleaseID:       rel.ReleaseID,
			Version:         rel.Version,
			RepoID:          strings.TrimSpace(rel.TargetRepoID),
			ReleaseBranch:   relBranch,
			BaseBranch:      baseBranch,
			SuggestedBase:   relBranch,
			BackMergeCaseID: backMergeCaseID,
			Message:         msg,
		})
	}
	slices.SortFunc(out, func(a, b unmergedBackMergeWarning) int {
		if c := strings.Compare(a.RepoID, b.RepoID); c != 0 {
			return c
		}
		if c := strings.Compare(a.BaseBranch, b.BaseBranch); c != 0 {
			return c
		}
		return strings.Compare(a.ReleaseID, b.ReleaseID)
	})
	return out
}

func findOpenBackMergeCaseID(cases map[string]*caseflow.Case, relBranch string) string {
	if len(cases) == 0 || strings.TrimSpace(relBranch) == "" {
		return ""
	}
	wantBranch := strings.ToLower(strings.TrimSpace(relBranch))
	var matched []string
	for _, c := range cases {
		if c == nil || c.State == caseflow.Verified || c.IsDismissedProposal() {
			continue
		}
		goalLower := strings.ToLower(c.Goal)
		if (strings.Contains(goalLower, "back-merge") || strings.Contains(goalLower, "backmerge") || strings.Contains(goalLower, "백머지")) &&
			strings.Contains(goalLower, wantBranch) {
			matched = append(matched, c.ID)
		}
	}
	if len(matched) == 0 {
		return ""
	}
	slices.Sort(matched)
	return matched[len(matched)-1]
}

func releaseNewerThan(a, b delivery.Release) bool {
	if cmp := compareSemVerLoose(a.Version, b.Version); cmp != 0 {
		return cmp > 0
	}
	if a.ReleaseDate != b.ReleaseDate {
		return a.ReleaseDate > b.ReleaseDate
	}
	return a.ReleaseID > b.ReleaseID
}

func compareSemVerLoose(a, b string) int {
	pa := parseSemVerParts(a)
	pb := parseSemVerParts(b)
	if pa == nil || pb == nil {
		return strings.Compare(strings.TrimSpace(a), strings.TrimSpace(b))
	}
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			if pa[i] > pb[i] {
				return 1
			}
			return -1
		}
	}
	return 0
}

func parseSemVerParts(v string) []int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if idx := strings.IndexAny(v, "-+"); idx >= 0 {
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return nil
	}
	nums := make([]int, 3)
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil
		}
		nums[i] = n
	}
	return nums
}

// gitBranchIsAncestorOfBase reports whether relBranch (or candidateSHA) is already
// merged into baseBranch in repoPath. Returns (false, false) when refs cannot be resolved.
func gitBranchIsAncestorOfBase(repoPath, relBranch, candidateSHA, baseBranch string) (merged bool, known bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	resolveRef := func(candidates ...string) string {
		for _, ref := range candidates {
			ref = strings.TrimSpace(ref)
			if ref == "" {
				continue
			}
			cmd := exec.CommandContext(ctx, "git", "-C", repoPath, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
			if out, err := cmd.Output(); err == nil && strings.TrimSpace(string(out)) != "" {
				return strings.TrimSpace(string(out))
			}
		}
		return ""
	}

	baseCommit := resolveRef("refs/remotes/origin/"+baseBranch, "refs/heads/"+baseBranch, baseBranch)
	if baseCommit == "" {
		return false, false
	}
	relCommit := resolveRef("refs/remotes/origin/"+relBranch, "refs/heads/"+relBranch, candidateSHA)
	if relCommit == "" {
		return false, false
	}
	if strings.EqualFold(relCommit, baseCommit) {
		return true, true
	}

	cmd := exec.CommandContext(ctx, "git", "-C", repoPath, "merge-base", "--is-ancestor", relCommit, baseCommit)
	err := cmd.Run()
	if err == nil {
		return true, true
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return false, true
	}
	return false, false
}

func (s *Server) planReleaseBackMergeWarnings(ctx context.Context, rel delivery.Release) []unmergedBackMergeWarning {
	rels, err := s.svc.ListReleases(ctx, rel.Zone)
	if err != nil {
		return nil
	}
	// Exclude the newly planned release itself.
	filtered := make(map[string]delivery.Release, len(rels))
	for id, r := range rels {
		if id == rel.ReleaseID {
			continue
		}
		if rel.WorkspaceID != "" && r.WorkspaceID != rel.WorkspaceID {
			continue
		}
		filtered[id] = r
	}
	loadedCases := make(map[string]*caseflow.Case)
	if caseIDs, cErr := s.store.ListCases(ctx); cErr == nil {
		for _, cid := range caseIDs {
			if c, lErr := s.svc.LoadCase(ctx, cid); lErr == nil && c != nil {
				loadedCases[c.ID] = c
			}
		}
	}
	all := s.detectUnmergedBackMergeWarningsForScope(rel.Zone, filtered, loadedCases)
	if len(all) == 0 {
		return nil
	}
	targetBase := strings.TrimSpace(rel.EffectiveBaseBranch())
	if targetBase == "" {
		targetBase = "main"
	}
	targetRepo := strings.TrimSpace(rel.TargetRepoID)
	var matching []unmergedBackMergeWarning
	for _, w := range all {
		if targetRepo != "" && w.RepoID != "" && !strings.EqualFold(targetRepo, w.RepoID) {
			continue
		}
		if strings.EqualFold(w.BaseBranch, targetBase) {
			matching = append(matching, w)
		}
	}
	return matching
}
