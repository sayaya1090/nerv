package app

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

const hubDocManifestRelPath = "docs/hub-manifest.json"

// HubDocManifestEntry maps a repository Markdown document to its canonical /hub artifact URI and lineage.
type HubDocManifestEntry struct {
	Path          string               `json:"path"`
	ArtifactURI   string               `json:"artifact_uri"`
	Title         string               `json:"title,omitempty"`
	DerivedFrom   []string             `json:"derived_from,omitempty"`
	LineageReview *HubDocLineageReview `json:"lineage_review,omitempty"`
}

// HubDocLineageReview is a one-version attestation in the reviewed merge commit.
// The commit is the trust boundary. ResultSHA256 identifies the review evidence.
type HubDocLineageReview struct {
	WorkspaceID    string            `json:"workspace_id"`
	Zone           zone.Zone         `json:"zone"`
	Version        int               `json:"version"`
	SHA256         string            `json:"sha256"`
	UpstreamSHA256 map[string]string `json:"upstream_sha256"`
	CaseID         string            `json:"case_id"`
	ResultSHA256   string            `json:"result_sha256"`
}

// Only advance existing edges. Removing a dependency, reordering alone, or
// replaying a review after another upstream publication cannot clear stale.
func (r *HubDocLineageReview) matches(old port.ArtifactRecord, refs []string, latest map[string]port.ArtifactRecord) bool {
	if !old.Stale || !old.Canonical || old.ExternalSourced || old.Kind != "markdown_deliverable" ||
		old.ProducerSeat != "nerv-pr-sync" || old.Version != r.Version || old.SHA256 != r.SHA256 ||
		old.WorkspaceID != r.WorkspaceID || r.WorkspaceID == "" || old.OriginZone != r.Zone ||
		strings.TrimSpace(r.CaseID) == "" || len(r.ResultSHA256) != 64 ||
		len(refs) != len(old.DerivedFrom) || len(refs) != len(r.UpstreamSHA256) {
		return false
	}
	if _, err := hex.DecodeString(r.ResultSHA256); err != nil {
		return false
	}
	previous := make(map[string]int)
	for _, ref := range old.DerivedFrom {
		uri, v := parseArtifactVersion(ref)
		if ref != fmt.Sprintf("%s@v%d", uri, v) || previous[uri] != 0 {
			return false
		}
		previous[uri] = v
	}
	advanced := false
	for _, ref := range refs {
		uri, _, _ := strings.Cut(ref, "@v")
		up := latest[uri]
		v := previous[uri]
		if v == 0 || up.Version < v || up.Stale || !up.Canonical || up.ExternalSourced ||
			ref != fmt.Sprintf("%s@v%d", uri, up.Version) || len(up.SHA256) != 64 || r.UpstreamSHA256[ref] != up.SHA256 {
			return false
		}
		advanced = advanced || up.Version > v
		delete(previous, uri)
	}
	return advanced
}

// HubDocManifest is the repository-level manifest declaring which docs/*.md files sync to /hub.
type HubDocManifest struct {
	Version int                   `json:"version"`
	Entries []HubDocManifestEntry `json:"entries"`
	Ignore  []string              `json:"ignore,omitempty"`
}

// HubDocSyncResult summarizes a repository-to-/hub documentation sync run.
type HubDocSyncResult struct {
	ManifestFound bool     `json:"manifest_found"`
	Published     []string `json:"published"`
	Skipped       []string `json:"skipped"`
	StaleMarked   int      `json:"stale_marked"`
}

// LoadHubDocManifest loads docs/hub-manifest.json from disk.
// Returns (nil, false, nil) when the repository has no manifest file.
func LoadHubDocManifest(repoPath string) (*HubDocManifest, bool, error) {
	if strings.TrimSpace(repoPath) == "" {
		return nil, false, nil
	}
	raw, err := os.ReadFile(filepath.Join(repoPath, filepath.FromSlash(hubDocManifestRelPath)))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	m, err := parseHubDocManifest(raw)
	if err != nil {
		return nil, true, err
	}
	return m, true, nil
}

func parseHubDocManifest(raw []byte) (*HubDocManifest, error) {
	return parseCaseHubManifest(raw, "")
}

// PR preflight validates only this case's lineage. Full synchronization
// still validates every path before publishing any document.
func parseCaseHubManifest(raw []byte, caseID string) (*HubDocManifest, error) {
	var m HubDocManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("parse %s: %w", hubDocManifestRelPath, err)
	}
	if caseID != "" {
		if m.Entries == nil {
			return nil, fmt.Errorf("%s: missing entries", hubDocManifestRelPath)
		}
		m.Entries = slices.DeleteFunc(m.Entries, func(e HubDocManifestEntry) bool { return e.LineageReview == nil || e.LineageReview.CaseID != caseID })
	}
	for i, e := range m.Entries {
		p := normalizeManifestRelPath(e.Path)
		if p == "" || strings.HasPrefix(p, "../") || p == ".." || filepath.IsAbs(e.Path) {
			return nil, fmt.Errorf("%s: invalid entry[%d].path %q", hubDocManifestRelPath, i, e.Path)
		}
		if strings.TrimSpace(e.ArtifactURI) == "" {
			return nil, fmt.Errorf("%s: empty entry[%d].artifact_uri", hubDocManifestRelPath, i)
		}
		m.Entries[i].Path = p
		m.Entries[i].ArtifactURI = strings.TrimSpace(e.ArtifactURI)
		m.Entries[i].Title = strings.TrimSpace(e.Title)
	}
	return &m, nil
}

func normalizeManifestRelPath(p string) string {
	s := strings.TrimSpace(p)
	if s == "" {
		return ""
	}
	s = filepath.ToSlash(filepath.Clean(s))
	s = strings.TrimPrefix(s, "./")
	if s == "." {
		return ""
	}
	return s
}

func readRepoFileAtRef(ctx context.Context, repoPath, gitRef, relPath string) ([]byte, bool, error) {
	cleanRel := normalizeManifestRelPath(relPath)
	if cleanRel == "" || strings.HasPrefix(cleanRel, "../") || cleanRel == ".." {
		return nil, false, fmt.Errorf("invalid relative path %q", relPath)
	}
	if strings.TrimSpace(gitRef) == "" {
		b, err := os.ReadFile(filepath.Join(repoPath, filepath.FromSlash(cleanRel)))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, false, nil
			}
			return nil, false, err
		}
		return b, true, nil
	}
	cmd := exec.CommandContext(ctx, "git", "-C", repoPath, "show", strings.TrimSpace(gitRef)+":"+cleanRel)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		stderr := strings.ToLower(errBuf.String())
		if strings.Contains(stderr, "does not exist") || strings.Contains(stderr, "exists on disk, but not in") || strings.Contains(stderr, "invalid object name") {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("git show %s:%s: %w (%s)", gitRef, cleanRel, err, strings.TrimSpace(errBuf.String()))
	}
	return out.Bytes(), true, nil
}

func gitChangedPathsBetween(ctx context.Context, repoPath, baseSHA, headSHA string) []string {
	if strings.TrimSpace(repoPath) == "" || strings.TrimSpace(baseSHA) == "" || strings.TrimSpace(headSHA) == "" || baseSHA == headSHA {
		return nil
	}
	cmd := exec.CommandContext(ctx, "git", "-C", repoPath, "diff", "--name-only", baseSHA+".."+headSHA)
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	var paths []string
	for _, line := range strings.Split(string(out), "\n") {
		if norm := normalizeManifestRelPath(line); norm != "" {
			paths = append(paths, norm)
		}
	}
	return paths
}

// topologicalSortManifestEntries orders entries so upstream derived_from entries are synced before dependents.
func topologicalSortManifestEntries(entries []HubDocManifestEntry) []HubDocManifestEntry {
	byURI := make(map[string]HubDocManifestEntry, len(entries))
	order := make([]string, 0, len(entries))
	for _, e := range entries {
		if _, exists := byURI[e.ArtifactURI]; !exists {
			order = append(order, e.ArtifactURI)
		}
		byURI[e.ArtifactURI] = e
	}
	visited := make(map[string]int, len(entries)) // 0=unvisited, 1=visiting, 2=done
	out := make([]HubDocManifestEntry, 0, len(entries))
	var visit func(uri string)
	visit = func(uri string) {
		if visited[uri] != 0 {
			return
		}
		visited[uri] = 1
		e, ok := byURI[uri]
		if !ok {
			visited[uri] = 2
			return
		}
		for _, dep := range e.DerivedFrom {
			baseDep := strings.TrimSpace(dep)
			if idx := strings.LastIndex(baseDep, "@v"); idx > 0 {
				baseDep = baseDep[:idx]
			}
			if _, inManifest := byURI[baseDep]; inManifest {
				visit(baseDep)
			}
		}
		visited[uri] = 2
		out = append(out, e)
	}
	for _, uri := range order {
		visit(uri)
	}
	return out
}

// SyncRepoDocsToHub synchronizes docs/hub-manifest.json entries from disk into /hub for targetZone.
// If changedPaths is non-empty, only manifest entries matching changedPaths are evaluated.
// Unchanged files (matching latest SHA-256) are skipped idempotently.
func (s *Service) SyncRepoDocsToHub(
	ctx context.Context,
	targetZone zone.Zone,
	workspaceID, repoPath, caseID, seatID string,
	changedPaths []string,
) (HubDocSyncResult, error) {
	return s.SyncRepoDocsToHubAtRef(ctx, targetZone, workspaceID, repoPath, "", caseID, seatID, changedPaths)
}

// SyncRepoDocsToHubAtRef synchronizes docs/hub-manifest.json entries from gitRef (or disk when gitRef=="")
// into /hub for targetZone. Only merged PR sync may also apply explicit lineage reviews.
func (s *Service) SyncRepoDocsToHubAtRef(
	ctx context.Context,
	targetZone zone.Zone,
	workspaceID, repoPath, gitRef, caseID, seatID string,
	changedPaths []string,
) (HubDocSyncResult, error) {
	return s.syncRepoDocsAtRef(ctx, targetZone, workspaceID, repoPath, gitRef, caseID, seatID, changedPaths, nil)
}

func (s *Service) syncRepoDocsAtRef(ctx context.Context, targetZone zone.Zone,
	workspaceID, repoPath, gitRef, caseID, seatID string, changedPaths []string, allowReview func(string) bool,
) (HubDocSyncResult, error) {
	res := HubDocSyncResult{
		Published: []string{},
		Skipped:   []string{},
	}
	if s == nil || s.artifacts == nil || strings.TrimSpace(repoPath) == "" {
		return res, nil
	}
	if targetZone == "" {
		targetZone = zone.Secure
	}
	if err := s.checkZoneAllowedByTier(targetZone); err != nil {
		return res, err
	}

	rawManifest, found, err := readRepoFileAtRef(ctx, repoPath, gitRef, hubDocManifestRelPath)
	if err != nil {
		return res, err
	}
	if !found {
		return res, nil
	}
	manifest, err := parseHubDocManifest(rawManifest)
	if err != nil {
		return res, err
	}
	res.ManifestFound = true
	if len(manifest.Entries) == 0 {
		return res, nil
	}

	var changedSet map[string]bool
	if len(changedPaths) > 0 {
		changedSet = make(map[string]bool, len(changedPaths))
		for _, p := range changedPaths {
			if norm := normalizeManifestRelPath(p); norm != "" {
				changedSet[norm] = true
			}
		}
	}

	s.hubPublishMu.Lock()
	defer s.hubPublishMu.Unlock()
	maxVersion := map[string]int{}
	latestByURI := make(map[string]port.ArtifactRecord)
	refresh := func() error {
		existing, lErr := s.artifacts.ListVisible(ctx, targetZone)
		if lErr != nil {
			return lErr
		}
		for _, rec := range existing {
			if rec.OriginZone != targetZone {
				continue
			}
			maxVersion[rec.ArtifactURI] = max(maxVersion[rec.ArtifactURI], rec.Version)
			if rec.WorkspaceID != workspaceID {
				continue
			}
			cur, ok := latestByURI[rec.ArtifactURI]
			if !ok || rec.Version >= cur.Version {
				latestByURI[rec.ArtifactURI] = rec
			}
		}

		return nil
	}
	if err := refresh(); err != nil {
		return res, err
	}

	producerSeat := strings.TrimSpace(seatID)
	if producerSeat == "" {
		producerSeat = "nerv-doc-sync"
	}

	ordered := topologicalSortManifestEntries(manifest.Entries)
	for _, entry := range ordered {
		review := entry.LineageReview
		canReview := review != nil && producerSeat == "nerv-pr-sync" && isHexCommitSHA(gitRef) && (allowReview == nil || allowReview(review.CaseID))
		if len(changedSet) > 0 && !changedSet[entry.Path] && !(canReview && changedSet[hubDocManifestRelPath]) {
			continue
		}
		contentBytes, exists, rErr := readRepoFileAtRef(ctx, repoPath, gitRef, entry.Path)
		if rErr != nil {
			return res, rErr
		}
		if !exists {
			continue
		}
		content := string(contentBytes)
		digest := sha256Hex(contentBytes)

		// Earlier publications in this batch may have marked a parent or this document stale.
		if canReview && len(res.Published) > 0 {
			if err := refresh(); err != nil {
				return res, err
			}
		}
		latest, existsInHub := latestByURI[entry.ArtifactURI]
		unchanged := existsInHub && latest.SHA256 == digest
		if !unchanged && len(changedSet) > 0 && !changedSet[entry.Path] {
			continue
		}

		derivedFrom := make([]string, 0, len(entry.DerivedFrom))
		for _, dep := range entry.DerivedFrom {
			clean := strings.TrimSpace(dep)
			if clean == "" {
				continue
			}
			if !strings.Contains(clean, "@v") {
				if up, ok := latestByURI[clean]; ok && up.Version > 0 {
					clean = fmt.Sprintf("%s@v%d", clean, up.Version)
				}
			}
			derivedFrom = append(derivedFrom, clean)
		}

		title := entry.Title
		if title == "" {
			title = entry.ArtifactURI
		}
		if unchanged {
			if !canReview || !review.matches(latest, derivedFrom, latestByURI) {
				res.Skipped = append(res.Skipped, fmt.Sprintf("%s@v%d", entry.ArtifactURI, latest.Version))
				continue
			}
			title = latest.Title
		}
		if targetZone == zone.Open {
			if s.declass == nil {
				return res, fmt.Errorf("%w: open-zone secret scanner is not configured", zone.ErrZoneWriteDownDenied)
			}
			if scan := s.declass.Scan(title + "\n" + content); !scan.Passed {
				return res, fmt.Errorf("%w: open-zone doc %q blocked by secret scan (%s)", zone.ErrZoneWriteDownDenied, entry.Path, strings.Join(scan.Findings, ", "))
			}
		}
		nextVer := maxVersion[entry.ArtifactURI] + 1

		rec := port.ArtifactRecord{
			ArtifactURI:  entry.ArtifactURI,
			Version:      nextVer,
			SHA256:       digest,
			Title:        title,
			Kind:         "markdown_deliverable",
			Canonical:    true,
			ProducerSeat: producerSeat,
			SourceCaseID: strings.TrimSpace(caseID),
			WorkspaceID:  strings.TrimSpace(workspaceID),
			OriginZone:   targetZone,
			DerivedFrom:  derivedFrom,
			Content:      content,
		}
		if unchanged {
			rec.LineageReviewCommit = gitRef
		}
		if err := s.artifacts.Publish(ctx, rec); err != nil {
			return res, err
		}
		maxVersion[entry.ArtifactURI] = nextVer
		latestByURI[entry.ArtifactURI] = rec
		res.Published = append(res.Published, fmt.Sprintf("%s@v%d", entry.ArtifactURI, nextVer))

		if nextVer > 1 {
			if staleIssues, pErr := s.PropagateUpstreamArtifactSupersede(ctx, rec); pErr == nil {
				res.StaleMarked += len(staleIssues)
			}
		}
	}

	if len(res.Published) > 0 {
		s.notifyRuntimeChange(targetZone)
	}
	return res, nil
}
