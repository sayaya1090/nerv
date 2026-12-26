package web

import (
	"context"
	"errors"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

type mergePreview struct {
	HeadSHA string   `json:"head_sha"`
	BaseSHA string   `json:"base_sha"`
	Files   []string `json:"files,omitempty"`
	PRs     []string `json:"prs,omitempty"`
}

func previewKey(r delivery.Release) string {
	return strings.Join([]string{r.WorkspaceID, r.TargetRepoID, r.ReleaseID, r.EffectiveReleaseBranch(), r.EffectiveBaseBranch()}, "\x00")
}

func (s *Server) releaseMergePreview(r delivery.Release) *mergePreview {
	if r.Zone != zone.Secure || !r.State.CanUpdateMilestones() {
		return nil
	}
	entry, _ := s.mergePreviews.Load(previewKey(r))
	preview, _ := entry.(*mergePreview)
	return preview
}

func (s *Server) refreshMergePreviews(ctx context.Context) {
	rels, err := s.svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		return
	}
	for _, r := range rels {
		if ctx.Err() != nil {
			return
		}
		if r.Zone != zone.Secure || !r.State.CanUpdateMilestones() || r.EffectiveReleaseBranch() == "" || s.svc.GetReleaseArchive(r.ReleaseID, r.Zone, r.Zone).Archived {
			continue
		}
		repo := s.svc.ConfiguredRepoPath(r.Zone, r.TargetRepoID)
		if repo == "" {
			continue
		}
		head, base, err := s.svc.ReleaseMergeHeads(ctx, r)
		if err != nil {
			s.mergePreviews.Delete(previewKey(r))
			continue
		}
		if old := s.releaseMergePreview(r); old != nil && old.HeadSHA == head && old.BaseSHA == base {
			continue
		}
		preview := previewReleaseMerge(ctx, repo, head, base)
		if preview == nil {
			s.mergePreviews.Delete(previewKey(r))
			continue
		}
		s.mergePreviews.Store(previewKey(r), preview)
		s.broadcastSSE(zone.Secure)
	}
}

var prMention = regexp.MustCompile(`#[0-9]+`)

// merge-tree writes only unreachable objects. Never update an index, ref or working tree.
func previewReleaseMerge(ctx context.Context, repo, head, base string) *mergePreview {
	if !delivery.ValidCommitRevision(head) || !delivery.ValidCommitRevision(base) {
		return nil
	}
	result := &mergePreview{HeadSHA: head, BaseSHA: base}
	cmd := exec.CommandContext(ctx, "git", "-C", repo, "merge-tree", "--write-tree", "--name-only", "-z", base, head)
	raw, err := cmd.Output()
	if err == nil {
		return result
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		return nil
	}
	for _, name := range strings.Split(string(raw), "\x00")[1:] {
		if name == "" {
			break
		}
		result.Files = append(result.Files, name)
	}
	if len(result.Files) == 0 {
		return nil
	}
	args := []string{"-C", repo, "log", "--format=%s", "-100", base + "..." + head, "--"}
	subjects, _ := exec.CommandContext(ctx, "git", append(args, result.Files...)...).Output()
	for _, pr := range prMention.FindAllString(string(subjects), -1) {
		if !slices.Contains(result.PRs, pr) {
			result.PRs = append(result.PRs, pr)
		}
	}
	return result
}
