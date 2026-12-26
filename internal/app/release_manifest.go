package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// Resolve the manifest from the candidate's Git tree, including when a different
// revision is checked out in the agent's working directory.
func (s *Service) candidateTestPolicy(ctx context.Context, p delivery.Project, sha string) (delivery.Project, error) {
	if p.MilestoneSource != delivery.MilestoneSourceRepoFile && p.MilestoneSource != delivery.MilestoneSourceRepoFileWithFallback {
		return p, nil
	}
	if !ciCommitSHARe.MatchString(sha) || len(sha) != 40 && len(sha) != 64 {
		return p, errors.New("repository test policy requires a full candidate SHA")
	}
	dir := s.ConfiguredRepoPath(zone.Secure, p.RepoID)
	if dir == "" {
		return p, errors.New("deployment target repository unavailable")
	}
	entry, err := exec.CommandContext(ctx, "git", "--literal-pathspecs", "-C", dir, "ls-tree", "-z", sha, "--", p.RepoMilestoneFile).Output()
	if err != nil {
		return p, fmt.Errorf("read test policy tree: %w", err)
	}
	if len(entry) == 0 && p.MilestoneSource == delivery.MilestoneSourceRepoFileWithFallback {
		return p, nil
	}
	meta, _, ok := strings.Cut(string(entry), "\t")
	fields := strings.Fields(meta)
	if !ok || len(fields) != 3 || fields[0] != "100644" && fields[0] != "100755" || fields[1] != "blob" {
		return p, errors.New("candidate test policy is missing or not a regular file")
	}
	rawSize, err := exec.CommandContext(ctx, "git", "-C", dir, "cat-file", "-s", fields[2]).Output()
	if err != nil {
		return p, err
	}
	size, err := strconv.Atoi(strings.TrimSpace(string(rawSize)))
	if err != nil || size <= 0 || size > 1<<20 {
		return p, errors.New("invalid candidate test policy size")
	}
	raw, err := exec.CommandContext(ctx, "git", "-C", dir, "cat-file", "blob", fields[2]).Output()
	if err != nil {
		return p, err
	}
	var manifest struct {
		Version               int
		Repository, Connector string
		Milestones            map[string]struct {
			Title, Environment, Workflow, Trigger, Report string
			TestKind       string            `toml:"test_kind"`
			Required       []delivery.TestRequirement
			Platforms      map[string]string
			WorkflowInputs map[string]string `toml:"workflow_inputs"`
		}
	}
	if err = toml.NewDecoder(bytes.NewReader(raw)).DisallowUnknownFields().Decode(&manifest); err != nil {
		return p, fmt.Errorf("invalid candidate test policy: %w", err)
	}
	if manifest.Version != 1 || len(manifest.Milestones) == 0 || manifest.Connector != "" && manifest.Connector != p.CIConnector {
		return p, errors.New("invalid test policy version, milestones or connector")
	}
	if manifest.Repository != "" {
		conn := s.connectorsSnapshot()[p.CIConnector]
		if conn == nil || conn.Target() != manifest.Repository {
			return p, errors.New("manifest repository does not match configured connector")
		}
	}
	p.Milestones = nil
	for _, id := range slices.Sorted(maps.Keys(manifest.Milestones)) {
		m := manifest.Milestones[id]
		p.Milestones = append(p.Milestones, delivery.ProjectMilestoneSpec{MilestoneID: id, Title: m.Title, Mode: delivery.MilestoneModeCIAuto, Environment: m.Environment, TestKind: m.TestKind, Workflow: m.Workflow, Trigger: delivery.NormalizeMilestoneTrigger(m.Trigger), Platforms: m.Platforms, WorkflowInputs: m.WorkflowInputs, Report: m.Report, Required: m.Required})
	}
	p = delivery.NormalizeProject(p)
	return p, delivery.ValidateProject(p)
}
