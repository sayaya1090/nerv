package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// TransitiveTaintedArtifacts evaluates multi-hop taint closure across all visible artifacts in readerZone.
func (s *Service) TransitiveTaintedArtifacts(ctx context.Context, readerZone zone.Zone) (map[string]bool, error) {
	if s.artifacts == nil {
		return map[string]bool{}, nil
	}
	list, err := s.artifacts.ListVisible(ctx, readerZone)
	if err != nil {
		return nil, err
	}
	nodes := make([]zone.TaintNode, 0, len(list))
	for _, rec := range list {
		nodes = append(nodes, zone.TaintNode{
			Key:             fmt.Sprintf("%s@v%d", rec.ArtifactURI, rec.Version),
			ExternalSourced: rec.ExternalSourced,
			UntaintedVia:    rec.UntaintedVia,
			Inputs:          rec.DerivedFrom,
		})
	}
	return zone.ComputeTaintedSet(nodes), nil
}

func (s *Service) loadRatifiedPactDigest(ctx context.Context, caseID, pactID string) (string, error) {
	evs, err := s.store.ReadCase(ctx, caseID, 0)
	if err != nil {
		return "", err
	}
	var latestSHA string
	for _, ev := range evs {
		if ev.Type == ledger.PactRatified {
			var payload struct {
				PactID     string `json:"pact_id"`
				PactSHA256 string `json:"pact_sha256"`
			}
			if err := json.Unmarshal(ev.Data, &payload); err != nil {
				return "", err
			}
			if payload.PactID == pactID && payload.PactSHA256 != "" {
				latestSHA = payload.PactSHA256
			}
		}
	}
	if latestSHA == "" {
		return "", fmt.Errorf("%w: case=%s pact=%s", ErrPactNotRatified, caseID, pactID)
	}
	return latestSHA, nil
}

// LoadRatifiedPact reconstructs the latest ratified Pact and its pinned SHA-256 digest from caseID's ledger
// so `nerv case run -id CASE-ID` can execute directly from the ratified ledger record without requiring `-file`.
func (s *Service) LoadRatifiedPact(ctx context.Context, caseID string) (pact.Pact, string, error) {
	evs, err := s.store.ReadCase(ctx, caseID, 0)
	if err != nil {
		return pact.Pact{}, "", err
	}
	draftsBySHA := make(map[string]pact.Pact)
	var latestRatifiedSHA, latestPactID string
	for _, ev := range evs {
		switch ev.Type {
		case ledger.PactDrafted, ledger.PactRevised:
			var d struct {
				PactSHA256 string     `json:"pact_sha256"`
				Pact       *pact.Pact `json:"pact"`
			}
			if json.Unmarshal(ev.Data, &d) == nil && d.Pact != nil {
				sha := d.PactSHA256
				if sha == "" {
					sha, _ = pact.ComputeSHA256(*d.Pact)
				}
				if sha != "" {
					draftsBySHA[sha] = *d.Pact
				}
			}
		case ledger.PactRatified:
			var r struct {
				PactID     string `json:"pact_id"`
				PactSHA256 string `json:"pact_sha256"`
			}
			if json.Unmarshal(ev.Data, &r) == nil && r.PactSHA256 != "" {
				latestPactID = r.PactID
				latestRatifiedSHA = r.PactSHA256
			}
		}
	}
	if latestRatifiedSHA == "" {
		return pact.Pact{}, "", fmt.Errorf("%w: case=%s", ErrPactNotRatified, caseID)
	}
	p, ok := draftsBySHA[latestRatifiedSHA]
	if !ok {
		return pact.Pact{}, "", fmt.Errorf("%w: ratified pact %s (sha256=%s) body not found in case ledger", ErrPactIntegrityMismatch, latestPactID, latestRatifiedSHA)
	}
	computed, err := pact.ComputeSHA256(p)
	if err != nil {
		return pact.Pact{}, "", err
	}
	if computed != latestRatifiedSHA {
		return pact.Pact{}, "", fmt.Errorf("%w: computed %s vs ratified %s", ErrPactIntegrityMismatch, computed, latestRatifiedSHA)
	}
	return p, latestRatifiedSHA, nil
}

func hasStrictExtractRunner(t pact.Task) bool {
	for _, vc := range t.VerifyCmds {
		if vc.RunnerID == "nerv-check-strict-extract" {
			return true
		}
	}
	return false
}

func combineLineage(
	hubInputs []string,
	localInputs []string,
	localProvenance map[string][]string,
	untaintedOutputs map[string]string,
) []string {
	var out []string
	out = append(out, hubInputs...)
	for _, loc := range localInputs {
		// Propagate only canonical upstream Hub URIs (`domain/name@vN`) when the local input was NOT
		// cleared by strict_extract, keeping `derived_from` strictly canonical!
		if untaintedOutputs[loc] != "" {
			continue
		}
		out = append(out, localProvenance[loc]...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func sanitizeArtifactFilename(uri string) string {
	r := strings.NewReplacer("/", "__", "@", "_")
	return r.Replace(uri) + ".dat"
}

type taskCheckpoint struct {
	TaskID                string
	RepoID                string
	BaseSHA               string
	HeadSHA               string
	UntaintedVia          string
	LocalOutputs          map[string][]byte
	LocalProvenance       map[string][]string
	PendingPublishes      []port.ArtifactRecord
	AlreadyPassedInLedger bool
	ContestDecisionID     string
	RunnerResults         []port.RunnerResult
	ProducerDelegate      string
	ProducerModelFamily   string
	VerifierDelegate      string
	VerifierModelFamily   string
}

func (s *Service) loadTaskCheckpoints(ctx context.Context, c *caseflow.Case, pactDigest string) map[string]taskCheckpoint {
	if c == nil {
		return nil
	}
	evs, err := s.store.ReadCase(ctx, c.ID, 0)
	if err != nil {
		return nil
	}
	out := make(map[string]taskCheckpoint)
	for _, ev := range evs {
		if ev.Type != ledger.GateEvaluated {
			continue
		}
		var payload struct {
			PactSHA256          string                `json:"pact_sha256"`
			Scope               string                `json:"scope"`
			TaskID              string                `json:"task_id"`
			RepoID              string                `json:"repo_id"`
			BaseSHA             string                `json:"base_sha"`
			HeadSHA             string                `json:"head_sha"`
			UntaintedVia        string                `json:"untainted_via"`
			Passed              bool                  `json:"passed"`
			Reason              string                `json:"reason"`
			ContestDecisionID   string                `json:"contest_decision_id"`
			CandidateSHA256     string                `json:"candidate_sha256"`
			RunnerResults       []port.RunnerResult   `json:"runner_results"`
			ProducerDelegate    string                `json:"producer_delegate"`
			ProducerModelFamily string                `json:"producer_model_family"`
			VerifierDelegate    string                `json:"verifier_delegate"`
			VerifierModelFamily string                `json:"verifier_model_family"`
			LocalOutputs        map[string][]byte     `json:"local_outputs"`
			LocalProvenance     map[string][]string   `json:"local_provenance"`
			PendingPublishes    []port.ArtifactRecord `json:"pending_publishes"`
		}
		if json.Unmarshal(ev.Data, &payload) != nil {
			continue
		}
		if payload.Scope != "task" || payload.PactSHA256 != pactDigest || payload.TaskID == "" {
			continue
		}
		if payload.Passed {
			out[payload.TaskID] = taskCheckpoint{
				TaskID:                payload.TaskID,
				RepoID:                payload.RepoID,
				BaseSHA:               payload.BaseSHA,
				HeadSHA:               payload.HeadSHA,
				UntaintedVia:          payload.UntaintedVia,
				LocalOutputs:          payload.LocalOutputs,
				LocalProvenance:       payload.LocalProvenance,
				PendingPublishes:      payload.PendingPublishes,
				AlreadyPassedInLedger: true,
			}
			continue
		}
		if payload.Reason == "verify_quorum_split" && payload.ContestDecisionID != "" {
			dec, exists := c.Decisions[payload.ContestDecisionID]
			if exists && dec.Resolved && dec.SelectedOption == "accept_task_output" &&
				(dec.TargetSHA256 == "" || dec.TargetSHA256 == payload.CandidateSHA256) {
				out[payload.TaskID] = taskCheckpoint{
					TaskID:                payload.TaskID,
					RepoID:                payload.RepoID,
					BaseSHA:               payload.BaseSHA,
					HeadSHA:               payload.HeadSHA,
					UntaintedVia:          payload.UntaintedVia,
					LocalOutputs:          payload.LocalOutputs,
					LocalProvenance:       payload.LocalProvenance,
					PendingPublishes:      payload.PendingPublishes,
					AlreadyPassedInLedger: false,
					ContestDecisionID:     payload.ContestDecisionID,
					RunnerResults:         payload.RunnerResults,
					ProducerDelegate:      payload.ProducerDelegate,
					ProducerModelFamily:   payload.ProducerModelFamily,
					VerifierDelegate:      payload.VerifierDelegate,
					VerifierModelFamily:   payload.VerifierModelFamily,
				}
			}
		}
	}
	return out
}

func computeCandidateOutputSHA256(pactDigest, taskID string, wc port.Cell, blobs map[string][]byte, publishes []port.ArtifactRecord) string {
	if wc.HeadSHA != "" && len(blobs) == 0 && len(publishes) == 0 {
		return wc.HeadSHA
	}
	h := sha256.New()
	fmt.Fprintf(h, "pact:%s\ntask:%s\nrepo:%s\nbase:%s\nhead:%s\n", pactDigest, taskID, wc.RepoID, wc.BaseSHA, wc.HeadSHA)
	keys := make([]string, 0, len(blobs))
	for k := range blobs {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		fmt.Fprintf(h, "blob:%s:%s\n", k, sha256Hex(blobs[k]))
	}
	for _, pub := range publishes {
		fmt.Fprintf(h, "pub:%s@v%d:%s\n", pub.ArtifactURI, pub.Version, pub.SHA256)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (s *Service) pickCrossModelVerifier(ctx context.Context, z zone.Zone, producerFamily string) (port.DelegateAdapter, bool) {
	unhealthy := make(map[string]bool)
	if fleet, err := s.ListDelegateStatuses(ctx, z); err == nil {
		for _, ds := range fleet {
			if ds.Zone == z && !ds.State.CanAcceptNewWork() {
				unhealthy[ds.Delegate] = true
			}
		}
	}
	var names []string
	for name := range s.delegates {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		if unhealthy[name] {
			continue
		}
		cand := s.delegates[name]
		if cand.ModelFamily() != "" && cand.ModelFamily() != producerFamily {
			return cand, true
		}
	}
	return nil, false
}

func buildTopologicalWaves(order []string, taskByID map[string]pact.Task) [][]string {
	waveOf := make(map[string]int, len(order))
	maxWave := -1
	for _, tid := range order {
		w := 0
		for _, dep := range taskByID[tid].DependsOn {
			if depTask, ok := strings.CutPrefix(dep, "task:"); ok {
				if dw, exists := waveOf[depTask]; exists && dw+1 > w {
					w = dw + 1
				}
			}
		}
		waveOf[tid] = w
		if w > maxWave {
			maxWave = w
		}
	}
	if maxWave < 0 {
		return nil
	}
	waves := make([][]string, maxWave+1)
	for _, tid := range order {
		w := waveOf[tid]
		waves[w] = append(waves[w], tid)
	}
	return waves
}

func effectiveTaskRepoID(task pact.Task, seat archetype.Seat) string {
	if strings.TrimSpace(task.RepoID) != "" {
		return strings.TrimSpace(task.RepoID)
	}
	return strings.TrimSpace(seat.RepoID)
}

func (s *Service) validateSeatRepoID(repoID string) error {
	clean := strings.TrimSpace(repoID)
	if clean == "" {
		return nil
	}
	if s.cells != nil {
		rcp, ok := s.cells.(port.RepoCellProvider)
		if !ok {
			return fmt.Errorf("%w: repo_id=%q", ErrRepoProviderRequired, clean)
		}
		if hr, hasCheck := rcp.(interface{ HasRepo(string) bool }); hasCheck && !hr.HasRepo(clean) {
			return fmt.Errorf("unknown repo_id %q", clean)
		}
		return nil
	}
	s.cfgMu.RLock()
	hasRepo := len(s.repos) > 0 && s.repos[clean] != ""
	repoCount := len(s.repos)
	s.cfgMu.RUnlock()
	if repoCount == 0 {
		return fmt.Errorf("%w: repo_id=%q (no [repos] configured)", ErrRepoProviderRequired, clean)
	}
	if !hasRepo {
		return fmt.Errorf("unknown repo_id %q", clean)
	}
	return nil
}

func (s *Service) createTaskWorkCell(ctx context.Context, repoID, caseID, taskID string, z zone.Zone, baseRef string) (port.Cell, error) {
	if z == zone.Secure {
		c, err := s.LoadCase(ctx, caseID)
		if err != nil {
			return port.Cell{}, err
		}
		r, err := s.worktreeRelease(ctx, c, repoID)
		if err != nil {
			return port.Cell{}, err
		}
		if rb := r.EffectiveReleaseBranch(); rb != "" {
			if rb != baseRef {
				return port.Cell{}, branchMismatch(baseRef, rb)
			}
			if isPeerChild(c) {
				tip, err := s.peerReleaseTip(ctx, c, repoID, rb)
				if err != nil {
					return port.Cell{}, err
				}
				wc, err := s.createWorkCellForSeat(ctx, archetype.Seat{RepoID: repoID, Zone: z}, caseID, taskID, z, tip)
				if err != nil {
					return port.Cell{}, err
				}
				if err = checkPeerCheckout(ctx, wc, r, tip, tip); err != nil {
					_ = s.cells.Cleanup(context.WithoutCancel(ctx), wc)
					return port.Cell{}, err
				}
				return wc, nil
			}
			baseRef, err = s.ensureRemoteReleaseBranch(ctx, c.WorkspaceID, repoID, rb, r.EffectiveBaseBranch())
			if err != nil {
				return port.Cell{}, err
			}
		} else {
			baseRef = s.syncAutoPRBaseRef(ctx, c.WorkspaceID, repoID, baseRef)
		}
	}
	if repoID != "" {
		rcp, ok := s.cells.(port.RepoCellProvider)
		if !ok {
			return port.Cell{}, fmt.Errorf("%w: repo_id=%q", ErrRepoProviderRequired, repoID)
		}
		return rcp.CreateWorkCellForRepo(ctx, repoID, caseID, taskID, z, baseRef)
	}
	return s.cells.CreateWorkCell(ctx, caseID, taskID, z, baseRef)
}

func (s *Service) createRepoIntegrationCell(ctx context.Context, repoID, caseID, targetBranch string) (port.Cell, error) {
	if repoID != "" {
		rcp, ok := s.cells.(port.RepoCellProvider)
		if !ok {
			return port.Cell{}, fmt.Errorf("%w: repo_id=%q", ErrRepoProviderRequired, repoID)
		}
		return rcp.CreateIntegrationCellForRepo(ctx, repoID, caseID, targetBranch)
	}
	return s.cells.CreateIntegrationCell(ctx, caseID, targetBranch)
}

func (s *Service) advanceRepoBranch(ctx context.Context, repoID, targetBranch, commitSHA string) error {
	if repoID != "" {
		rcp, ok := s.cells.(port.RepoCellProvider)
		if !ok {
			return fmt.Errorf("%w: repo_id=%q", ErrRepoProviderRequired, repoID)
		}
		return rcp.AdvanceBranchForRepo(ctx, repoID, targetBranch, commitSHA)
	}
	return s.cells.AdvanceBranch(ctx, targetBranch, commitSHA)
}

func (s *Service) preflightRepoBranchAdvance(ctx context.Context, repoID, targetBranch, commitSHA string) (string, error) {
	if txp, ok := s.cells.(port.TransactionalRepoCellProvider); ok {
		return txp.CheckFastForwardForRepo(ctx, repoID, targetBranch, commitSHA)
	}
	if repoID != "" {
		if _, ok := s.cells.(port.RepoCellProvider); !ok {
			return "", fmt.Errorf("%w: repo_id=%q", ErrRepoProviderRequired, repoID)
		}
	}
	if ffChecker, ok := s.cells.(interface {
		CheckFastForward(ctx context.Context, targetBranch, commitSHA string) (string, error)
	}); ok && repoID == "" {
		return ffChecker.CheckFastForward(ctx, targetBranch, commitSHA)
	}
	return "", nil
}

func (s *Service) rollbackRepoBranchAdvance(ctx context.Context, repoID, targetBranch, expectedCurrentSHA, restoreSHA string) error {
	if restoreSHA == "" {
		return nil
	}
	if txp, ok := s.cells.(port.TransactionalRepoCellProvider); ok {
		return txp.ResetBranchForRepo(ctx, repoID, targetBranch, expectedCurrentSHA, restoreSHA)
	}
	if resetter, ok := s.cells.(interface {
		ResetBranch(ctx context.Context, targetBranch, expectedCurrentSHA, restoreSHA string) error
	}); ok && repoID == "" {
		return resetter.ResetBranch(ctx, targetBranch, expectedCurrentSHA, restoreSHA)
	}
	return nil
}

func (s *Service) markPublishedArtifactsStale(ctx context.Context, caseID, targetBranch string, pendingPublishes []port.ArtifactRecord) {
	for _, rec := range pendingPublishes {
		staleBytes, _ := json.Marshal(map[string]any{
			"artifact_uri":         rec.ArtifactURI,
			"version":              rec.Version,
			"updated_upstream_uri": "branch_advance_failed:" + targetBranch,
		})
		_, _ = s.store.AppendGlobal(ctx, rec.OriginZone, ledger.Event{
			Type: ledger.ArtifactStaleMarked, CaseID: caseID, Zone: rec.OriginZone,
			Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: staleBytes,
		})
	}
}

func (s *Service) pruneCaseCheckpoints(ctx context.Context, caseID string) {
	if pruner, ok := s.cells.(interface {
		PruneCaseCheckpoints(ctx context.Context, caseID string) error
	}); ok {
		_ = pruner.PruneCaseCheckpoints(ctx, caseID)
	}
}

func (s *Service) appendHillMove(ctx context.Context, caseID string, z zone.Zone, from, to caseflow.HillState, reason string) error {
	b, _ := json.Marshal(hillMovedPayload{From: from, To: to, Reason: reason})
	_, err := s.store.AppendCase(ctx, caseID, ledger.Event{
		Type: ledger.HillMoved, CaseID: caseID, Zone: z,
		Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: b,
	})
	return err
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func parseArtifactVersion(uri string) (string, int) {
	base, verStr, ok := strings.Cut(uri, "@v")
	if !ok {
		return uri, 1
	}
	var v int
	_, _ = fmt.Sscanf(verStr, "%d", &v)
	if v <= 0 {
		v = 1
	}
	return base, v
}

func splitPublicURI(uri string) (string, int) {
	if strings.HasSuffix(uri, ".public") {
		trimmed := strings.TrimSuffix(uri, ".public")
		base, v := parseArtifactVersion(trimmed)
		return base + ".public", v
	}
	return parseArtifactVersion(uri)
}

var protectedCellRelPaths = []string{
	".claude",
	".codex",
	".gemini",
	".agents",
	".cursor",
	".vscode",
	".git/hooks",
	".git/config",
	".github",
	".gitmodules",
	".gitattributes",
	".gitconfig",
	".nerv",
	"AGENTS.md",
	"CLAUDE.md",
	"GEMINI.md",
	"nerv.toml",
}

func isProtectedPathComponent(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case ".claude", ".codex", ".gemini", ".agents", ".cursor", ".vscode",
		".github", ".gitmodules", ".gitattributes", ".gitconfig", ".nerv",
		"agents.md", "claude.md", "gemini.md", "nerv.toml":
		return true
	default:
		return false
	}
}

// isThirdPartyDependencyOrCacheDir identifies package-manager install trees and build caches whose upstream
// tarballs routinely ship `.github`, `.vscode`, `.claude`, or `.gitattributes` metadata unrelated to repo control files.
func isThirdPartyDependencyOrCacheDir(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "node_modules", ".bun", ".pnpm-store", "bower_components",
		".venv", "venv", "__pycache__", ".pytest_cache", ".tox",
		".gradle", ".cargo", ".next", ".nuxt", ".turbo", ".magi":
		return true
	default:
		return false
	}
}

func snapshotProtectedCellPaths(cellPath string) map[string]string {
	out := make(map[string]string, len(protectedCellRelPaths)+4)
	for _, rel := range protectedCellRelPaths {
		out[rel] = hashProtectedSubtree(filepath.Join(cellPath, filepath.FromSlash(rel)), true)
	}
	// Protect git worktree `.git` pointer file (when `.git` is a file or symlink rather than a directory).
	gitRoot := filepath.Join(cellPath, ".git")
	if fi, err := os.Lstat(gitRoot); err == nil && !fi.IsDir() {
		out[".git"] = hashProtectedSubtree(gitRoot, false)
	} else if err != nil && !os.IsNotExist(err) {
		out[".git"] = fmt.Sprintf("error:before:%v:%d", err, time.Now().UnixNano())
	} else {
		out[".git"] = "dir_or_absent"
	}
	// Also scan nested subdirectories for case-insensitive instruction/config files (e.g. `services/api/AGENTS.md`).
	_ = filepath.WalkDir(cellPath, func(p string, d os.DirEntry, wErr error) error {
		if p == cellPath {
			if wErr != nil {
				cause := "unreadable"
				switch {
				case os.IsNotExist(wErr):
					cause = "missing"
				case os.IsPermission(wErr):
					cause = "permission"
				}
				out["__cell_root__"] = fmt.Sprintf("error:root:%s:%d", cause, time.Now().UnixNano())
			}
			return nil
		}
		if wErr != nil {
			if !os.IsNotExist(wErr) {
				key := "__walk_error__:" + p
				if rel, rErr := filepath.Rel(cellPath, p); rErr == nil {
					key = filepath.ToSlash(rel)
				}
				out[key] = fmt.Sprintf("error:walk:%v:%d", wErr, time.Now().UnixNano())
			}
			return nil
		}
		base := filepath.Base(p)
		if d.IsDir() && isThirdPartyDependencyOrCacheDir(base) {
			return filepath.SkipDir
		}
		if strings.EqualFold(base, ".git") {
			rel, rErr := filepath.Rel(cellPath, p)
			if rErr == nil && rel != ".git" {
				out[filepath.ToSlash(rel)] = hashProtectedSubtree(p, false)
			}
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if isProtectedPathComponent(base) {
			if rel, rErr := filepath.Rel(cellPath, p); rErr == nil {
				slash := filepath.ToSlash(rel)
				if _, exists := out[slash]; !exists {
					out[slash] = hashProtectedSubtree(p, false)
				}
			}
			if d.IsDir() {
				return filepath.SkipDir
			}
		}
		return nil
	})
	return out
}

func hasProtectedSnapshotError(snap map[string]string) bool {
	for _, v := range snap {
		if strings.HasPrefix(v, "error:") {
			return true
		}
	}
	return false
}

func diffProtectedCellPaths(cellPath string, before map[string]string) []string {
	return compareProtectedCellPaths(cellPath, before, snapshotProtectedCellPaths(cellPath))
}

func peerProtectedReadError(snapshot map[string]string) error {
	var paths []string
	for path, value := range snapshot {
		if strings.HasPrefix(value, "error:") {
			paths = append(paths, path)
		}
	}
	if len(paths) == 0 {
		return nil
	}
	slices.Sort(paths)
	if root := snapshot["__cell_root__"]; strings.HasPrefix(root, "error:root:") {
		cause := "읽기 오류"
		if strings.HasPrefix(root, "error:root:missing:") {
			cause = "작업트리 경로 없음"
		} else if strings.HasPrefix(root, "error:root:permission:") {
			cause = "읽기 권한 부족"
		}
		return fmt.Errorf("peer protected path inspection failed: %q (%s). 변경 여부 미확인. 작업트리 수명과 권한을 확인하세요. 읽기 전용 검토는 보안구역의 실행 권한 없는 좌석에 원본 증빙 URI로 요청하세요", paths, cause)
	}
	return fmt.Errorf("peer protected path inspection failed: %q. 변경 여부 미확인. NERV 읽기 권한과 경로 상태를 확인한 뒤 재할당하세요", paths)
}

func compareProtectedCellPaths(cellPath string, before, after map[string]string) []string {
	seen := make(map[string]bool)
	var changed []string
	checkKey := func(k, bVal, aVal string) {
		if seen[k] {
			return
		}
		if strings.HasPrefix(bVal, "error:") || strings.HasPrefix(aVal, "error:") || bVal != aVal {
			seen[k] = true
			changed = append(changed, k)
		}
	}
	for k, bVal := range before {
		aVal, ok := after[k]
		if !ok {
			aVal = hashProtectedSubtree(filepath.Join(cellPath, filepath.FromSlash(k)), true)
		}
		checkKey(k, bVal, aVal)
	}
	for k, aVal := range after {
		bVal, ok := before[k]
		if !ok {
			bVal = "absent"
		}
		checkKey(k, bVal, aVal)
	}
	slices.Sort(changed)
	return changed
}

func hashProtectedSubtree(root string, allowNotDir bool) string {
	info, err := os.Lstat(root)
	if err != nil {
		if os.IsNotExist(err) || (allowNotDir && strings.Contains(strings.ToLower(err.Error()), "not a directory")) {
			return "absent"
		}
		return fmt.Sprintf("error:%v:%d", err, time.Now().UnixNano())
	}
	h := sha256.New()
	if info.Mode()&os.ModeSymlink != 0 {
		target, lErr := os.Readlink(root)
		if lErr != nil {
			return fmt.Sprintf("error:%v:%d", lErr, time.Now().UnixNano())
		}
		fmt.Fprintf(h, "symlink:%s", target)
		return hex.EncodeToString(h.Sum(nil))
	}
	if !info.IsDir() {
		b, rErr := os.ReadFile(root)
		if rErr != nil {
			return fmt.Sprintf("error:%v:%d", rErr, time.Now().UnixNano())
		}
		fmt.Fprintf(h, "file:%o:", info.Mode().Perm())
		h.Write(b)
		return hex.EncodeToString(h.Sum(nil))
	}
	var entries []string
	var walkFailure error
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, wErr error) error {
		if wErr != nil {
			walkFailure = wErr
			return wErr
		}
		rel, rErr := filepath.Rel(root, p)
		if rErr != nil || rel == "." {
			return nil
		}
		entries = append(entries, filepath.ToSlash(rel))
		return nil
	})
	if walkFailure != nil {
		return fmt.Sprintf("error:%v:%d", walkFailure, time.Now().UnixNano())
	}
	slices.Sort(entries)
	for _, rel := range entries {
		full := filepath.Join(root, filepath.FromSlash(rel))
		fi, stErr := os.Lstat(full)
		if stErr != nil {
			return fmt.Sprintf("error:%v:%d", stErr, time.Now().UnixNano())
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			target, lErr := os.Readlink(full)
			if lErr != nil {
				return fmt.Sprintf("error:%v:%d", lErr, time.Now().UnixNano())
			}
			fmt.Fprintf(h, "L:%s->%s\n", rel, target)
			continue
		}
		if fi.IsDir() {
			fmt.Fprintf(h, "D:%s:%o\n", rel, fi.Mode().Perm())
			continue
		}
		b, rErr := os.ReadFile(full)
		if rErr != nil {
			return fmt.Sprintf("error:%v:%d", rErr, time.Now().UnixNano())
		}
		fmt.Fprintf(h, "F:%s:%o:%s\n", rel, fi.Mode().Perm(), sha256Hex(b))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (s *Service) selectSecondVerifier(prodDel, firstVer port.DelegateAdapter) (port.DelegateAdapter, error) {
	names := make([]string, 0, len(s.delegates))
	for k := range s.delegates {
		names = append(names, k)
	}
	slices.Sort(names)
	// Prefer a verifier whose model family differs from BOTH producer and first verifier.
	for _, k := range names {
		cand := s.delegates[k]
		if k == firstVer.Name() || k == prodDel.Name() {
			continue
		}
		if cand.ModelFamily() != prodDel.ModelFamily() && cand.ModelFamily() != firstVer.ModelFamily() {
			return cand, nil
		}
	}
	// Fallback to any distinct non-producer delegate in a different model family from producer.
	for _, k := range names {
		cand := s.delegates[k]
		if k == firstVer.Name() || k == prodDel.Name() {
			continue
		}
		if cand.ModelFamily() != prodDel.ModelFamily() {
			return cand, nil
		}
	}
	return nil, fmt.Errorf("verify_quorum=2 requires two distinct cross-model verifier delegates (producer=%s, first=%s)", prodDel.Name(), firstVer.Name())
}

func (s *Service) escalateVerifySplitContest(
	ctx context.Context,
	p pact.Pact,
	task pact.Task,
	decID string,
	candidateSHA256 string,
	v1 port.DelegateAdapter, out1 port.RunOutput, pass1 bool,
	v2 port.DelegateAdapter, out2 port.RunOutput, pass2 bool,
) error {
	sum1, sum2 := "", ""
	var cits1, cits2 []string
	if out1.Verdict != nil {
		sum1 = out1.Verdict.Summary
		cits1 = out1.Verdict.Citations
	}
	if out2.Verdict != nil {
		sum2 = out2.Verdict.Summary
		cits2 = out2.Verdict.Citations
	}
	evLines := []string{
		fmt.Sprintf("검증기 #1 (%s / %s): passed=%v — %s", v1.Name(), v1.ModelFamily(), pass1, sum1),
		fmt.Sprintf("검증기 #2 (%s / %s): passed=%v — %s", v2.Name(), v2.ModelFamily(), pass2, sum2),
	}
	if len(cits1) > 0 {
		evLines = append(evLines, fmt.Sprintf("검증기 #1 citations: %s", strings.Join(cits1, ", ")))
	}
	if len(cits2) > 0 {
		evLines = append(evLines, fmt.Sprintf("검증기 #2 citations: %s", strings.Join(cits2, ", ")))
	}
	dec := caseflow.DecisionItem{
		DecisionID:       decID,
		RefID:            task.TaskID,
		TargetSHA256:     candidateSHA256,
		CaseID:           p.CaseID,
		Kind:             caseflow.KindContest,
		RiskTier:         caseflow.DefaultRiskTier(caseflow.KindContest),
		BlockingCase:     true,
		Headline:         fmt.Sprintf("태스크 %s 2인 이종 검증 판정 불일치(1:1) — 관리자 재정 요청", task.TaskID),
		BlockingImpact:   "관리자 재정 전까지 통합 병합 보류",
		TriedAndEvidence: evLines,
		Options: []caseflow.DecisionOption{
			{OptionID: "retry_task", Label: "(권장) 두 검증 지적을 반영해 태스크 재실행", ExpectedOutcome: "CellRunning 복귀", Risk: "추가 토큰 소모"},
			{OptionID: "accept_task_output", Label: "현재 태스크 산출물 채택 승인", ExpectedOutcome: "관문 통과 처리", Risk: "반대 검증기 지적 사항 감수"},
		},
		ApproveOptions: []string{"accept_task_output"},
		SystemActions:  []string{"defer", "abort_case"},
		Recommendation: "retry_task",
	}
	decBytes, _ := json.Marshal(dec)
	mvBytes, _ := json.Marshal(hillMovedPayload{
		From: caseflow.GateChecking, To: caseflow.BlockedOnDecision, ResumeTarget: caseflow.CellRunning,
		Reason: "verify_quorum=2 split verdict",
	})
	_, _ = s.store.AppendCase(ctx, p.CaseID,
		ledger.Event{Type: ledger.DecisionRequested, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: decBytes},
		ledger.Event{Type: ledger.HillMoved, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: mvBytes},
	)
	return fmt.Errorf("%w: task=%s (%s=%v vs %s=%v)", ErrVerifyQuorumSplitContest, task.TaskID, v1.Name(), pass1, v2.Name(), pass2)
}
