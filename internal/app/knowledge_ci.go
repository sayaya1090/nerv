package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

const maxVaultMarkdownBytes = 512 << 10 // 512 KiB

var (
	ErrVaultNotConfigured    = errors.New("obsidian markdown vault is not configured")
	ErrVaultPathEscape       = errors.New("markdown document path escapes allowed vault directory or is not a .md file")
	ErrCaseNotClosedForRetro = errors.New("case must be verified or closed before exporting a retrospective note")
)

// WithVaults registers operator-configured Obsidian-compatible local Markdown vaults (`[vaults.<name>]`).
func (s *Service) WithVaults(vaults map[string]VaultConfig) *Service {
	s.vaults = make(map[string]VaultConfig, len(vaults))
	for k, v := range vaults {
		if strings.TrimSpace(v.Path) != "" {
			if v.Zone == "" {
				v.Zone = zone.Secure
			}
			s.vaults[k] = v
		}
	}
	return s
}

// ListVaults returns registered local Markdown vaults visible to readerZone.
func (s *Service) ListVaults(readerZone zone.Zone) []VaultConfig {
	if !readerZone.Valid() {
		return nil
	}
	names := make([]string, 0, len(s.vaults))
	for name, v := range s.vaults {
		if readerZone == zone.Open && v.Zone != zone.Open {
			continue
		}
		names = append(names, name)
	}
	slices.Sort(names)
	out := make([]VaultConfig, 0, len(names))
	for _, n := range names {
		out = append(out, s.vaults[n])
	}
	return out
}

// InspectReleaseCI evaluates read-only CI workflow runs strictly matching `(repo, required_workflow, candidate_sha)`
// for a Release visible to readerZone.
func (s *Service) InspectReleaseCI(ctx context.Context, releaseID string, readerZone zone.Zone) (*delivery.ReleaseCIReport, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	rels, err := s.ListReleases(ctx, readerZone)
	if err != nil {
		return nil, err
	}
	rel, ok := rels[strings.TrimSpace(releaseID)]
	if !ok {
		return nil, fmt.Errorf("release %q not found in zone %s", releaseID, readerZone)
	}
	return s.InspectCommitCI(ctx, rel, rel.Deployment.CandidateSHA, readerZone)
}

// InspectCommitCI queries the matching zone-safe CIStatusProvider for `rel` and `commitSHA` (never falling back to branch-latest runs).
func (s *Service) InspectCommitCI(ctx context.Context, rel delivery.Release, commitSHA string, readerZone zone.Zone) (*delivery.ReleaseCIReport, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	if readerZone == zone.Open && rel.Zone != zone.Open {
		return nil, zone.ErrZoneReadDenied
	}
	cleanSHA := strings.TrimSpace(commitSHA)
	if cleanSHA == "" {
		return nil, nil
	}
	if s.deploymentTier == "airgapped" {
		return nil, nil
	}
	conn, ciProv := s.selectCIConnectorForRelease(rel, readerZone)
	if conn == nil || ciProv == nil {
		if len(rel.Deployment.RequiredWorkflows) == 0 {
			return nil, nil
		}
		return &delivery.ReleaseCIReport{
			CandidateSHA:      cleanSHA,
			RequiredWorkflows: slices.Clone(rel.Deployment.RequiredWorkflows),
			OverallStatus:     delivery.CIStatusMissing,
			CheckedAt:         time.Now().UTC().Format(time.RFC3339),
			Error:             "no matching CI connector configured for release zone",
		}, nil
	}

	reqWFs := slices.Clone(rel.Deployment.RequiredWorkflows)
	if len(reqWFs) == 0 {
		reqWFs = slices.Clone(ciProv.RequiredWorkflows())
	}
	checks, err := ciProv.FetchCommitCIStatus(ctx, cleanSHA, reqWFs)
	rep := &delivery.ReleaseCIReport{
		Connector:         conn.Name(),
		Provider:          conn.Provider(),
		Repo:              conn.Target(),
		CandidateSHA:      cleanSHA,
		RequiredWorkflows: reqWFs,
		Checks:            checks,
		CheckedAt:         time.Now().UTC().Format(time.RFC3339),
	}
	if err != nil {
		rep.OverallStatus = delivery.CIStatusMissing
		rep.Error = err.Error()
		return rep, nil
	}
	rep.OverallStatus = aggregateCIStatus(checks)
	return rep, nil
}

func (s *Service) selectCIConnectorForRelease(rel delivery.Release, readerZone zone.Zone) (port.ExternalConnector, port.CIStatusProvider) {
	wantName := strings.TrimSpace(rel.Deployment.Connector)
	if wantName != "" {
		c, ok := s.connectors[wantName]
		if !ok {
			return nil, nil
		}
		if readerZone == zone.Open && c.Zone() != zone.Open {
			return nil, nil
		}
		if rel.Zone == zone.Open && c.Zone() != zone.Open {
			return nil, nil
		}
		if ci, ok := c.(port.CIStatusProvider); ok {
			return c, ci
		}
		return nil, nil
	}
	names := make([]string, 0, len(s.connectors))
	for k := range s.connectors {
		names = append(names, k)
	}
	slices.Sort(names)
	// Prefer same-zone CI connector first, then open connector for secure release if needed.
	for _, exactZone := range []bool{true, false} {
		for _, name := range names {
			c := s.connectors[name]
			if readerZone == zone.Open && c.Zone() != zone.Open {
				continue
			}
			if rel.Zone == zone.Open && c.Zone() != zone.Open {
				continue
			}
			if exactZone && c.Zone() != rel.Zone {
				continue
			}
			if ci, ok := c.(port.CIStatusProvider); ok {
				return c, ci
			}
		}
	}
	return nil, nil
}

func aggregateCIStatus(checks []delivery.CIWorkflowCheck) delivery.CIStatusState {
	if len(checks) == 0 {
		return delivery.CIStatusMissing
	}
	hasRunning := false
	hasMissing := false
	for _, c := range checks {
		switch c.Status {
		case delivery.CIStatusFailed, delivery.CIStatusCancelled:
			return delivery.CIStatusFailed
		case delivery.CIStatusRunning:
			hasRunning = true
		case delivery.CIStatusMissing:
			hasMissing = true
		}
	}
	if hasRunning {
		return delivery.CIStatusRunning
	}
	if hasMissing {
		return delivery.CIStatusMissing
	}
	return delivery.CIStatusPassed
}

// AttachVaultDoc reads a single Markdown file strictly inside an allowed Obsidian-compatible Vault directory
// and attaches an immutable, version/SHA-256-pinned `reference_only` DocReference onto `caseID` (and optional `decisionID`).
//
// SECURITY INVARIANTS:
//   - Symlink-safe confinement: `relFilePath` must resolve inside `vaultRoot` and end in `.md`.
//   - Zone isolation (`No-Write-Down`): a `secure` vault document can NEVER be attached onto an `open` Case!
//   - Unapproved reference separation: `Authority == "reference_only"` and `ExternalSourced == true` ensure
//     unreviewed notes NEVER enter `RoleDossier` or approved canonical Hub knowledge automatically.
func (s *Service) AttachVaultDoc(ctx context.Context, caseID, decisionID, vaultNameOrDir, relFilePath string) (delivery.DocReference, error) {
	c, err := s.LoadCase(ctx, strings.TrimSpace(caseID))
	if err != nil {
		return delivery.DocReference{}, err
	}
	if err := s.checkZoneAllowedByTier(c.Zone); err != nil {
		return delivery.DocReference{}, err
	}
	vc, err := s.resolveVault(vaultNameOrDir, c.Zone)
	if err != nil {
		return delivery.DocReference{}, err
	}
	if !zone.CanFlowDirect(vc.Zone, c.Zone) {
		return delivery.DocReference{}, fmt.Errorf("%w: cannot attach %s vault document to %s case %s",
			zone.ErrZoneWriteDownDenied, vc.Zone, c.Zone, c.ID)
	}
	snap, err := readVaultMarkdownSnapshot(vc, relFilePath)
	if err != nil {
		return delivery.DocReference{}, err
	}
	return s.recordDocReference(ctx, c, strings.TrimSpace(decisionID), snap)
}

// AttachConfluenceDoc fetches a read-only Confluence runbook/ADR snapshot and records its pinned integer version
// (`reviewed_version`) and content SHA-256 on `caseID` / `decisionID` as `reference_only` evidence.
func (s *Service) AttachConfluenceDoc(ctx context.Context, caseID, decisionID, connectorName, pageRef string) (delivery.DocReference, error) {
	c, err := s.LoadCase(ctx, strings.TrimSpace(caseID))
	if err != nil {
		return delivery.DocReference{}, err
	}
	conn, err := s.resolveConnector(connectorName)
	if err != nil {
		return delivery.DocReference{}, err
	}
	kp, ok := conn.(port.KnowledgeDocProvider)
	if !ok {
		return delivery.DocReference{}, fmt.Errorf("connector %q (%s) does not support knowledge document snapshots", conn.Name(), conn.Provider())
	}
	if !zone.CanFlowDirect(kp.Zone(), c.Zone) {
		return delivery.DocReference{}, fmt.Errorf("%w: cannot attach %s confluence page to %s case %s",
			zone.ErrZoneWriteDownDenied, kp.Zone(), c.Zone, c.ID)
	}
	snap, err := kp.FetchDocSnapshot(ctx, pageRef)
	if err != nil {
		return delivery.DocReference{}, err
	}
	return s.recordDocReference(ctx, c, strings.TrimSpace(decisionID), snap)
}

func (s *Service) recordDocReference(ctx context.Context, c *caseflow.Case, decisionID string, snap delivery.DocSnapshot) (delivery.DocReference, error) {
	if decisionID != "" {
		if _, exists := c.Decisions[decisionID]; !exists {
			return delivery.DocReference{}, fmt.Errorf("decision %q not found on case %q", decisionID, c.ID)
		}
	}
	ref := delivery.DocReference{
		RefID:           "docref_" + shortRefDigest(fmt.Sprintf("%s|%s|%s|%s|%s", c.ID, decisionID, snap.Provider, snap.SourceName, snap.DocID)),
		CaseID:          c.ID,
		DecisionID:      decisionID,
		Provider:        snap.Provider,
		SourceName:      snap.SourceName,
		DocID:           snap.DocID,
		Title:           snap.Title,
		OriginZone:      snap.OriginZone,
		Authority:       delivery.DocAuthorityReferenceOnly,
		ExternalSourced: true,
		ReviewedVersion: snap.Version,
		ReviewedSHA256:  snap.SHA256,
		URL:             snap.URL,
		SnapshotExcerpt: snap.SnapshotExcerpt,
		AttachedAt:      time.Now().UTC().Format(time.RFC3339),
	}
	b, err := json.Marshal(ref)
	if err != nil {
		return delivery.DocReference{}, err
	}
	evZone := c.Zone
	if decisionID != "" {
		evZone = zone.Secure
	}
	if _, err := s.store.AppendCase(ctx, c.ID, ledger.Event{
		Type:   ledger.DocReferenced,
		CaseID: c.ID,
		Zone:   evZone,
		Actor:  ledger.Actor{Kind: "manager", ID: "local"},
		Data:   b,
	}); err != nil {
		return delivery.DocReference{}, err
	}
	return ref, nil
}

// ListCaseDocReferences reconstructs pinned DocReferences for `caseID` visible to `readerZone` and checks
// live version/hash drift (`검토한 버전 12 · 현재 버전 13`) for unresolved decisions or active cases
// WITHOUT mutating the originally recorded `ReviewedVersion`, `ReviewedSHA256`, or `SnapshotExcerpt`.
func (s *Service) ListCaseDocReferences(ctx context.Context, caseID string, readerZone zone.Zone, checkLiveDrift bool) ([]delivery.DocReference, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	c, err := s.LoadCase(ctx, strings.TrimSpace(caseID))
	if err != nil {
		return nil, err
	}
	if readerZone == zone.Open && c.Zone != zone.Open {
		return nil, zone.ErrZoneReadDenied
	}
	evs, err := s.store.ReadCase(ctx, c.ID, 0)
	if err != nil {
		return nil, err
	}
	var order []string
	byRef := make(map[string]delivery.DocReference)
	for _, ev := range evs {
		if ev.Type != ledger.DocReferenced {
			continue
		}
		var ref delivery.DocReference
		if json.Unmarshal(ev.Data, &ref) != nil || ref.RefID == "" {
			continue
		}
		if readerZone == zone.Open && (ref.OriginZone != zone.Open || ref.DecisionID != "" || ev.Zone == zone.Secure) {
			continue
		}
		ref.Authority = delivery.DocAuthorityReferenceOnly
		ref.ExternalSourced = true
		if _, seen := byRef[ref.RefID]; !seen {
			order = append(order, ref.RefID)
		}
		byRef[ref.RefID] = ref
	}
	out := make([]delivery.DocReference, 0, len(order))
	for _, id := range order {
		ref := byRef[id]
		if checkLiveDrift && s.shouldCheckDocDrift(c, ref) {
			s.populateLiveDocDrift(ctx, &ref, readerZone)
		}
		out = append(out, ref)
	}
	return out, nil
}

func (s *Service) shouldCheckDocDrift(c *caseflow.Case, ref delivery.DocReference) bool {
	if ref.DecisionID != "" {
		dec, exists := c.Decisions[ref.DecisionID]
		return exists && !dec.Resolved
	}
	return c.State != caseflow.Closed && c.State != caseflow.Verified
}

func (s *Service) populateLiveDocDrift(ctx context.Context, ref *delivery.DocReference, readerZone zone.Zone) {
	switch ref.Provider {
	case "obsidian":
		vc, ok := s.vaults[ref.SourceName]
		if !ok || (readerZone == zone.Open && vc.Zone != zone.Open) {
			return
		}
		cur, err := readVaultMarkdownSnapshot(vc, ref.DocID)
		if err != nil {
			return
		}
		ref.CurrentVersion = cur.Version
		ref.CurrentSHA256 = cur.SHA256
		if cur.SHA256 != ref.ReviewedSHA256 || cur.Version != ref.ReviewedVersion {
			ref.Drifted = true
			if cur.Version != ref.ReviewedVersion {
				ref.DriftNotice = fmt.Sprintf("검토한 버전 %s · 현재 버전 %s", ref.ReviewedVersion, cur.Version)
			} else {
				ref.DriftNotice = fmt.Sprintf("검토 해시 %s · 현재 해시 %s (문서 편집됨)", shortHex(ref.ReviewedSHA256), shortHex(cur.SHA256))
			}
		}
	case "confluence":
		if s.deploymentTier == "airgapped" {
			return
		}
		conn, ok := s.connectors[ref.SourceName]
		if !ok || (readerZone == zone.Open && conn.Zone() != zone.Open) {
			return
		}
		kp, isKP := conn.(port.KnowledgeDocProvider)
		if !isKP {
			return
		}
		cur, err := kp.FetchDocSnapshot(ctx, ref.DocID)
		if err != nil {
			return
		}
		ref.CurrentVersion = cur.Version
		ref.CurrentSHA256 = cur.SHA256
		if cur.Version != ref.ReviewedVersion || cur.SHA256 != ref.ReviewedSHA256 {
			ref.Drifted = true
			ref.DriftNotice = fmt.Sprintf("검토한 버전 %s · 현재 버전 %s", ref.ReviewedVersion, cur.Version)
		}
	}
}

// ExportCaseRetrospective exports a verified or closed Case as an Obsidian-compatible Markdown note
// (`<vault>/retrospectives/<CASE-ID>.md`) with YAML frontmatter and `[[wiki-links]]` so humans can edit and link it.
//
// SECURITY INVARIANTS:
//   - Requires `c.State == Verified || c.State == Closed`.
//   - Enforces `No-Write-Down` (`secure` Case cannot export to an `open` Vault!).
//   - Marks exported Markdown `authority: retrospective_draft` and NEVER auto-ingests it into `RoleDossier`.
func (s *Service) ExportCaseRetrospective(ctx context.Context, caseID, vaultNameOrDir string) (delivery.RetroExportReceipt, error) {
	c, err := s.LoadCase(ctx, strings.TrimSpace(caseID))
	if err != nil {
		return delivery.RetroExportReceipt{}, err
	}
	if err := s.checkZoneAllowedByTier(c.Zone); err != nil {
		return delivery.RetroExportReceipt{}, err
	}
	if c.State != caseflow.Closed && c.State != caseflow.Verified {
		return delivery.RetroExportReceipt{}, fmt.Errorf("%w: case %s is in state %s", ErrCaseNotClosedForRetro, c.ID, c.State)
	}
	vc, err := s.resolveVault(vaultNameOrDir, c.Zone)
	if err != nil {
		return delivery.RetroExportReceipt{}, err
	}
	if !zone.CanFlowDirect(c.Zone, vc.Zone) {
		return delivery.RetroExportReceipt{}, fmt.Errorf("%w: %s case %s cannot export retrospective to %s vault %q",
			zone.ErrZoneWriteDownDenied, c.Zone, c.ID, vc.Zone, vc.Name)
	}
	vaultRoot, err := evalExistingVaultDir(vc.Path)
	if err != nil {
		return delivery.RetroExportReceipt{}, err
	}
	retroDir := filepath.Join(vaultRoot, "retrospectives")
	if err := os.MkdirAll(retroDir, 0o700); err != nil {
		return delivery.RetroExportReceipt{}, err
	}
	realRetroDir, err := filepath.EvalSymlinks(retroDir)
	if err != nil || !isPathWithinBase(vaultRoot, realRetroDir) {
		return delivery.RetroExportReceipt{}, fmt.Errorf("%w: retrospectives directory escapes vault root", ErrVaultPathEscape)
	}
	safeCaseFile := sanitizeVaultFilename(c.ID) + ".md"
	outPath := filepath.Join(realRetroDir, safeCaseFile)
	if lstat, lErr := os.Lstat(outPath); lErr == nil && (lstat.Mode()&os.ModeSymlink != 0 || lstat.IsDir()) {
		return delivery.RetroExportReceipt{}, fmt.Errorf("%w: refusing to overwrite symlink or directory %s", ErrVaultPathEscape, safeCaseFile)
	}

	refs, _ := s.ListCaseDocReferences(ctx, c.ID, c.Zone, false)
	nowStr := time.Now().UTC().Format(time.RFC3339)
	md := renderObsidianRetrospectiveMarkdown(c, refs, nowStr)
	sum := sha256.Sum256([]byte(md))
	digest := hex.EncodeToString(sum[:])

	tmpPath := outPath + ".tmp"
	if err := os.WriteFile(tmpPath, []byte(md), 0o600); err != nil {
		return delivery.RetroExportReceipt{}, err
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		_ = os.Remove(tmpPath)
		return delivery.RetroExportReceipt{}, err
	}

	relPath := filepath.ToSlash(filepath.Join("retrospectives", safeCaseFile))
	receipt := delivery.RetroExportReceipt{
		CaseID:     c.ID,
		Vault:      vc.Name,
		RelPath:    relPath,
		AbsPath:    outPath,
		SHA256:     digest,
		Zone:       vc.Zone,
		Authority:  delivery.DocAuthorityRetrospectiveDraft,
		ExportedAt: nowStr,
	}
	evData := receipt
	evData.AbsPath = "" // do not persist local host absolute paths into ledger
	b, _ := json.Marshal(evData)
	if _, err := s.store.AppendCase(ctx, c.ID, ledger.Event{
		Type:   ledger.RetroExported,
		CaseID: c.ID,
		Zone:   c.Zone,
		Actor:  ledger.Actor{Kind: "manager", ID: "local"},
		Data:   b,
	}); err != nil {
		return delivery.RetroExportReceipt{}, err
	}
	return receipt, nil
}

func (s *Service) resolveVault(nameOrDir string, defaultZone zone.Zone) (VaultConfig, error) {
	clean := strings.TrimSpace(nameOrDir)
	if clean == "" {
		// Pick first configured vault matching defaultZone.
		for _, v := range s.ListVaults(zone.Secure) {
			if v.Zone == defaultZone {
				if err := s.checkZoneAllowedByTier(v.Zone); err != nil {
					return VaultConfig{}, err
				}
				return v, nil
			}
		}
		return VaultConfig{}, ErrVaultNotConfigured
	}
	if v, ok := s.vaults[clean]; ok {
		if err := s.checkZoneAllowedByTier(v.Zone); err != nil {
			return VaultConfig{}, err
		}
		return v, nil
	}
	// If no named vaults are registered (e.g. direct local CLI invocation `-vault /path/to/vault`),
	// allow explicit local directory bound to defaultZone; when `[vaults.*]` IS configured, require named vaults!
	if len(s.vaults) > 0 {
		return VaultConfig{}, fmt.Errorf("%w: %q", ErrVaultNotConfigured, clean)
	}
	if err := s.checkZoneAllowedByTier(defaultZone); err != nil {
		return VaultConfig{}, err
	}
	return VaultConfig{Name: "local", Path: clean, Zone: defaultZone}, nil
}

func evalExistingVaultDir(rawVaultPath string) (string, error) {
	absVault, err := filepath.Abs(strings.TrimSpace(rawVaultPath))
	if err != nil {
		return "", err
	}
	realVault, err := filepath.EvalSymlinks(absVault)
	if err != nil {
		return "", fmt.Errorf("vault root %q is not accessible: %w", rawVaultPath, err)
	}
	info, err := os.Stat(realVault)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("vault root %q is not a directory", rawVaultPath)
	}
	return realVault, nil
}

func readVaultMarkdownSnapshot(vc VaultConfig, relFile string) (delivery.DocSnapshot, error) {
	vaultRoot, err := evalExistingVaultDir(vc.Path)
	if err != nil {
		return delivery.DocSnapshot{}, err
	}
	cleanRel := filepath.Clean(strings.TrimSpace(relFile))
	if cleanRel == "." || cleanRel == "" || filepath.IsAbs(cleanRel) || strings.HasPrefix(cleanRel, "..") {
		return delivery.DocSnapshot{}, fmt.Errorf("%w: %q", ErrVaultPathEscape, relFile)
	}
	if !strings.EqualFold(filepath.Ext(cleanRel), ".md") {
		return delivery.DocSnapshot{}, fmt.Errorf("%w: %q (only .md files allowed)", ErrVaultPathEscape, relFile)
	}
	candidate := filepath.Join(vaultRoot, cleanRel)
	realFile, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return delivery.DocSnapshot{}, fmt.Errorf("%w: %v", ErrVaultPathEscape, err)
	}
	if !isPathWithinBase(vaultRoot, realFile) {
		return delivery.DocSnapshot{}, fmt.Errorf("%w: %q resolves outside vault root", ErrVaultPathEscape, relFile)
	}
	st, err := os.Stat(realFile)
	if err != nil || !st.Mode().IsRegular() {
		return delivery.DocSnapshot{}, fmt.Errorf("%w: %q is not a regular file", ErrVaultPathEscape, relFile)
	}
	if st.Size() > maxVaultMarkdownBytes {
		return delivery.DocSnapshot{}, fmt.Errorf("vault markdown %q exceeds %d bytes limit", relFile, maxVaultMarkdownBytes)
	}
	raw, err := os.ReadFile(realFile)
	if err != nil {
		return delivery.DocSnapshot{}, err
	}
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	normRel := filepath.ToSlash(cleanRel)
	title, version, excerpt := parseObsidianMarkdownMeta(string(raw), strings.TrimSuffix(filepath.Base(normRel), filepath.Ext(normRel)), digest)
	return delivery.DocSnapshot{
		Provider:        "obsidian",
		SourceName:      vc.Name,
		DocID:           normRel,
		Title:           title,
		OriginZone:      vc.Zone,
		Version:         version,
		SHA256:          digest,
		SnapshotExcerpt: excerpt,
	}, nil
}

func isPathWithinBase(baseReal, targetReal string) bool {
	rel, err := filepath.Rel(baseReal, targetReal)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func parseObsidianMarkdownMeta(content, fallbackTitle, shaHex string) (title, version, excerpt string) {
	title = fallbackTitle
	version = "sha:" + shortHex(shaHex)
	body := content
	trimmed := strings.TrimLeft(content, "\ufeff\r\n ")
	if strings.HasPrefix(trimmed, "---\n") || strings.HasPrefix(trimmed, "---\r\n") {
		lines := strings.Split(trimmed, "\n")
		endIdx := -1
		for i := 1; i < len(lines); i++ {
			if strings.TrimSpace(lines[i]) == "---" {
				endIdx = i
				break
			}
			k, v, ok := strings.Cut(lines[i], ":")
			if !ok {
				continue
			}
			key := strings.ToLower(strings.TrimSpace(k))
			val := strings.Trim(strings.TrimSpace(v), `"'`)
			if val == "" {
				continue
			}
			switch key {
			case "title":
				title = val
			case "version", "rev", "revision":
				version = val
			}
		}
		if endIdx > 0 && endIdx+1 < len(lines) {
			body = strings.Join(lines[endIdx+1:], "\n")
		}
	}
	var excerptLines []string
	for _, rawLine := range strings.Split(body, "\n") {
		ln := strings.TrimSpace(rawLine)
		if ln == "" {
			continue
		}
		if strings.HasPrefix(ln, "# ") && title == fallbackTitle {
			title = strings.TrimSpace(strings.TrimPrefix(ln, "# "))
			continue
		}
		excerptLines = append(excerptLines, ln)
	}
	collapsed := strings.Join(strings.Fields(strings.Join(excerptLines, " ")), " ")
	runes := []rune(collapsed)
	if len(runes) > 500 {
		excerpt = string(runes[:500]) + "…"
	} else {
		excerpt = collapsed
	}
	return title, version, excerpt
}

func renderObsidianRetrospectiveMarkdown(c *caseflow.Case, refs []delivery.DocReference, exportedAt string) string {
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "case_id: %q\n", c.ID)
	fmt.Fprintf(&b, "zone: %q\n", c.Zone)
	fmt.Fprintf(&b, "state: %q\n", c.State)
	fmt.Fprintf(&b, "authority: %q\n", delivery.DocAuthorityRetrospectiveDraft)
	b.WriteString("approved_knowledge: false\n")
	fmt.Fprintf(&b, "exported_at: %q\n", exportedAt)
	fmt.Fprintf(&b, "tags:\n  - nerv/retrospective\n  - zone/%s\n", c.Zone)
	b.WriteString("---\n\n")

	fmt.Fprintf(&b, "# %s 회고 노트 — %s\n\n", c.ID, c.Goal)
	b.WriteString("> [!NOTE] 미승인 회고 초안 (`retrospective_draft`)\n")
	b.WriteString("> 이 문서는 NERV 종료 케이스에서 내보낸 사람이 편집 가능한 옵시디언 마크다운 노트입니다. 편집하더라도 이미 기록된 결정 원장이나 직무 보관함(`Role Dossier`)의 공식 지침으로 자동 반영되지 않습니다.\n\n")

	b.WriteString("## 1. 케이스 실행 요약\n\n")
	fmt.Fprintf(&b, "- **케이스 ID**: `%s` · **보안 구역**: `%s`\n", c.ID, c.Zone)
	fmt.Fprintf(&b, "- **최종 상태**: `%s` · **검증 관문**: `%d / %d`\n", c.State, c.GatesPassed, c.GatesTotal)
	fmt.Fprintf(&b, "- **소요 예산**: `%d / %d분`\n", c.Appetite.SpentMinutes, c.Appetite.MaxMinutes)
	if c.ExternalRef != "" {
		fmt.Fprintf(&b, "- **외부 티켓**: `%s`\n", c.ExternalRef)
	}
	b.WriteString("\n")

	b.WriteString("## 2. 결정 당시 참조 문서 스냅샷 (버전·해시 고정)\n\n")
	if len(refs) == 0 {
		b.WriteString("- 첨부된 외부 런북·마크다운 참조 문서가 없습니다.\n\n")
	} else {
		for _, r := range refs {
			wikiLink := fmt.Sprintf("[[%s|%s]]", strings.TrimSuffix(r.DocID, ".md"), r.Title)
			if r.Provider != "obsidian" {
				wikiLink = r.Title
				if r.URL != "" {
					wikiLink = fmt.Sprintf("[%s](%s)", r.Title, r.URL)
				}
			}
			decTag := "케이스 공통"
			if r.DecisionID != "" {
				decTag = "결정 `" + r.DecisionID + "`"
			}
			fmt.Fprintf(&b, "- %s (`%s:%s`, %s) — 고정 버전 `%s` · SHA-256 `%s`\n",
				wikiLink, r.Provider, r.DocID, decTag, r.ReviewedVersion, shortHex(r.ReviewedSHA256))
		}
		b.WriteString("\n")
	}

	b.WriteString("## 3. 관리자 결정 기록\n\n")
	if len(c.Decisions) == 0 {
		b.WriteString("- 상정된 관리자 결정이 없습니다.\n\n")
	} else {
		decIDs := make([]string, 0, len(c.Decisions))
		for id := range c.Decisions {
			decIDs = append(decIDs, id)
		}
		slices.Sort(decIDs)
		for _, id := range decIDs {
			d := c.Decisions[id]
			choice := "미결"
			if d.Resolved {
				choice = d.SelectedOption
			}
			fmt.Fprintf(&b, "- `%s` (`%s`): %s → **%s**\n", d.DecisionID, d.Kind, d.Headline, choice)
		}
		b.WriteString("\n")
	}

	b.WriteString("## 4. 회고 및 후속 연결 (사람 작성란)\n\n")
	b.WriteString("- **잘 작동한 검증·설계**: \n")
	b.WriteString("- **개선할 런북·지침 후보**: \n")
	b.WriteString("- **연결 노트**: \n")
	return b.String()
}

func sanitizeVaultFilename(raw string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteRune('_')
		}
	}
	res := b.String()
	if res == "" {
		return "CASE"
	}
	return res
}

func shortHex(h string) string {
	s := strings.TrimSpace(h)
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

func mergeUniquePreserveCase(a, b []string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, list := range [][]string{a, b} {
		for _, v := range list {
			clean := strings.TrimSpace(v)
			low := strings.ToLower(clean)
			if clean != "" && !seen[low] {
				seen[low] = true
				out = append(out, clean)
			}
		}
	}
	return out
}
