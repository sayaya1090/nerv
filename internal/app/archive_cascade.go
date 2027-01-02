package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// ReleaseArchiveMeta stores reversible archive state for a finalized Release without mutating the release ledger.
type ReleaseArchiveMeta struct {
	ReleaseID  string `json:"release_id"`
	Archived   bool   `json:"archived"`
	ArchivedAt string `json:"archived_at,omitempty"`
}

// IssueArchiveMeta stores reversible archive state for an Issue without mutating historical ledger entries.
type IssueArchiveMeta struct {
	IssueID    string `json:"issue_id"`
	Archived   bool   `json:"archived"`
	ArchivedAt string `json:"archived_at,omitempty"`
}

// FeedbackArchiveMeta stores reversible archive state for a Feedback signal without mutating the feedback ledger.
type FeedbackArchiveMeta struct {
	FeedbackID string `json:"feedback_id"`
	Archived   bool   `json:"archived"`
	ArchivedAt string `json:"archived_at,omitempty"`
}

func (s *Service) releaseArchiveFilePath(z zone.Zone, releaseID string) string {
	return filepath.Join(s.stateRoot, "release-archives", string(z), sanitizeSeatFilename(releaseID)+".json")
}

func (s *Service) issueArchiveFilePath(z zone.Zone, issueID string) string {
	return filepath.Join(s.stateRoot, "issue-archives", string(z), sanitizeSeatFilename(issueID)+".json")
}

func (s *Service) feedbackArchiveFilePath(z zone.Zone, feedbackID string) string {
	return filepath.Join(s.stateRoot, "feedback-archives", string(z), sanitizeSeatFilename(feedbackID)+".json")
}

// GetReleaseArchive returns the persisted archive metadata for `releaseID`, enforcing strict Zone isolation.
func (s *Service) GetReleaseArchive(releaseID string, readerZone, relZone zone.Zone) ReleaseArchiveMeta {
	cleanID := strings.TrimSpace(releaseID)
	if cleanID == "" || !relZone.Valid() || (readerZone == zone.Open && relZone != zone.Open) {
		return ReleaseArchiveMeta{}
	}
	memKey := string(relZone) + "/" + cleanID
	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()
	if s.stateRoot == "" {
		return s.memReleaseArchives[memKey]
	}
	if s.releaseArchiveLoaded != nil && s.releaseArchiveLoaded[memKey] {
		return s.memReleaseArchives[memKey]
	}
	var meta ReleaseArchiveMeta
	if raw, err := os.ReadFile(s.releaseArchiveFilePath(relZone, cleanID)); err == nil {
		if json.Unmarshal(raw, &meta) != nil || !meta.Archived {
			meta = ReleaseArchiveMeta{}
		}
	}
	if s.releaseArchiveLoaded == nil {
		s.releaseArchiveLoaded = make(map[string]bool)
	}
	if s.memReleaseArchives == nil {
		s.memReleaseArchives = make(map[string]ReleaseArchiveMeta)
	}
	s.releaseArchiveLoaded[memKey] = true
	if meta.Archived {
		s.memReleaseArchives[memKey] = meta
	} else {
		delete(s.memReleaseArchives, memKey)
	}
	return meta
}

// GetIssueArchive returns the persisted archive metadata for `issueID`, enforcing strict Zone isolation.
func (s *Service) GetIssueArchive(issueID string, readerZone, issueZone zone.Zone) IssueArchiveMeta {
	cleanID := strings.TrimSpace(issueID)
	if cleanID == "" || !issueZone.Valid() || (readerZone == zone.Open && issueZone != zone.Open) {
		return IssueArchiveMeta{}
	}
	memKey := string(issueZone) + "/" + cleanID
	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()
	if s.stateRoot == "" {
		return s.memIssueArchives[memKey]
	}
	if s.issueArchiveLoaded != nil && s.issueArchiveLoaded[memKey] {
		return s.memIssueArchives[memKey]
	}
	var meta IssueArchiveMeta
	if raw, err := os.ReadFile(s.issueArchiveFilePath(issueZone, cleanID)); err == nil {
		if json.Unmarshal(raw, &meta) != nil || !meta.Archived {
			meta = IssueArchiveMeta{}
		}
	}
	if s.issueArchiveLoaded == nil {
		s.issueArchiveLoaded = make(map[string]bool)
	}
	if s.memIssueArchives == nil {
		s.memIssueArchives = make(map[string]IssueArchiveMeta)
	}
	s.issueArchiveLoaded[memKey] = true
	if meta.Archived {
		s.memIssueArchives[memKey] = meta
	} else {
		delete(s.memIssueArchives, memKey)
	}
	return meta
}

// GetFeedbackArchive returns the persisted archive metadata for `feedbackID`, enforcing strict Zone isolation.
func (s *Service) GetFeedbackArchive(feedbackID string, readerZone, fbZone zone.Zone) FeedbackArchiveMeta {
	cleanID := strings.TrimSpace(feedbackID)
	if cleanID == "" || !fbZone.Valid() || (readerZone == zone.Open && fbZone != zone.Open) {
		return FeedbackArchiveMeta{}
	}
	memKey := string(fbZone) + "/" + cleanID
	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()
	if s.stateRoot == "" {
		return s.memFeedbackArchives[memKey]
	}
	if s.feedbackArchiveLoaded != nil && s.feedbackArchiveLoaded[memKey] {
		return s.memFeedbackArchives[memKey]
	}
	var meta FeedbackArchiveMeta
	if raw, err := os.ReadFile(s.feedbackArchiveFilePath(fbZone, cleanID)); err == nil {
		if json.Unmarshal(raw, &meta) != nil || !meta.Archived {
			meta = FeedbackArchiveMeta{}
		}
	}
	if s.feedbackArchiveLoaded == nil {
		s.feedbackArchiveLoaded = make(map[string]bool)
	}
	if s.memFeedbackArchives == nil {
		s.memFeedbackArchives = make(map[string]FeedbackArchiveMeta)
	}
	s.feedbackArchiveLoaded[memKey] = true
	if meta.Archived {
		s.memFeedbackArchives[memKey] = meta
	} else {
		delete(s.memFeedbackArchives, memKey)
	}
	return meta
}

func writeArchiveFileAtomically(path string, archived bool, payload any) error {
	if !archived {
		err := os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, encoded, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (s *Service) setIssueArchiveFlag(issueID string, z zone.Zone, archived bool) error {
	cleanID := strings.TrimSpace(issueID)
	if cleanID == "" || !z.Valid() {
		return errors.New("invalid archive identity")
	}
	meta := IssueArchiveMeta{IssueID: cleanID, Archived: archived}
	if archived {
		meta.ArchivedAt = time.Now().UTC().Format(time.RFC3339)
	}
	memKey := string(z) + "/" + cleanID
	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()
	if s.stateRoot != "" {
		if err := writeArchiveFileAtomically(s.issueArchiveFilePath(z, cleanID), archived, meta); err != nil {
			return err
		}
	}
	if s.memIssueArchives == nil {
		s.memIssueArchives = make(map[string]IssueArchiveMeta)
	}
	if s.issueArchiveLoaded == nil {
		s.issueArchiveLoaded = make(map[string]bool)
	}
	s.issueArchiveLoaded[memKey] = true
	if archived {
		s.memIssueArchives[memKey] = meta
	} else {
		delete(s.memIssueArchives, memKey)
	}
	return nil
}

func (s *Service) setFeedbackArchiveFlag(feedbackID string, z zone.Zone, archived bool) error {
	cleanID := strings.TrimSpace(feedbackID)
	if cleanID == "" || !z.Valid() {
		return errors.New("invalid archive identity")
	}
	meta := FeedbackArchiveMeta{FeedbackID: cleanID, Archived: archived}
	if archived {
		meta.ArchivedAt = time.Now().UTC().Format(time.RFC3339)
	}
	memKey := string(z) + "/" + cleanID
	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()
	if s.stateRoot != "" {
		if err := writeArchiveFileAtomically(s.feedbackArchiveFilePath(z, cleanID), archived, meta); err != nil {
			return err
		}
	}
	if s.memFeedbackArchives == nil {
		s.memFeedbackArchives = make(map[string]FeedbackArchiveMeta)
	}
	if s.feedbackArchiveLoaded == nil {
		s.feedbackArchiveLoaded = make(map[string]bool)
	}
	s.feedbackArchiveLoaded[memKey] = true
	if archived {
		s.memFeedbackArchives[memKey] = meta
	} else {
		delete(s.memFeedbackArchives, memKey)
	}
	return nil
}

// cascadeArchiveForCase archives (or unarchives) all Issues linked to `caseID` and all Feedbacks linked to those Issues.
func (s *Service) cascadeArchiveForCase(ctx context.Context, caseID string, z zone.Zone, archived bool) error {
	cleanCase := strings.TrimSpace(caseID)
	if cleanCase == "" || !z.Valid() {
		return errors.New("invalid case identity")
	}
	issues, err := s.ListIssues(ctx, z)
	if err != nil {
		return err
	}
	linkedIssues := make(map[string]delivery.Issue)
	linkedFeedbackIDs := make(map[string]bool)
	for _, iss := range issues {
		if strings.TrimSpace(iss.ActiveCaseID) != cleanCase {
			continue
		}
		linkedIssues[iss.IssueID] = iss
		for _, fid := range iss.FeedbackIDs {
			if cleanFid := strings.TrimSpace(fid); cleanFid != "" {
				linkedFeedbackIDs[cleanFid] = true
			}
		}
	}
	return s.archiveLinkedIssues(ctx, z, archived, linkedIssues, linkedFeedbackIDs)
}

func (s *Service) archiveLinkedIssues(ctx context.Context, z zone.Zone, archived bool, linkedIssues map[string]delivery.Issue, linkedFeedbackIDs map[string]bool) error {
	ids := slices.Sorted(maps.Keys(linkedIssues))
	for i, id := range ids {
		iss := linkedIssues[id]
		if err := s.setIssueArchiveFlag(iss.IssueID, iss.Zone, archived); err != nil {
			return fmt.Errorf("processed issues %v; issue %s archive: %w", ids[:i], id, err)
		}
		if archived && iss.Status != delivery.IssueReleased && iss.Status != delivery.IssueClosed && iss.Status != delivery.IssueWontFix {
			iss.Status = delivery.IssueClosed
			if err := s.UpdateIssue(ctx, iss); err != nil {
				return fmt.Errorf("processed issues %v; issue %s archive flag saved, status update: %w", ids[:i], id, err)
			}
		}
	}
	if len(linkedIssues) == 0 {
		return nil
	}
	var completedFeedback []string
	feedbacks, err := s.ListFeedback(ctx, z)
	if err != nil {
		return err
	}
	for _, fb := range feedbacks {
		if linkedFeedbackIDs[fb.FeedbackID] || (fb.LinkedIssueID != "" && linkedIssues[fb.LinkedIssueID].IssueID != "") {
			if err := s.setFeedbackArchiveFlag(fb.FeedbackID, fb.OriginZone, archived); err != nil {
				return fmt.Errorf("processed issues %v, feedback %v; feedback %s archive: %w", ids, completedFeedback, fb.FeedbackID, err)
			}
			completedFeedback = append(completedFeedback, fb.FeedbackID)
		}
	}
	return nil
}

// SetReleaseArchived persists the reversible archive flag for a Release.
// Finalized (released / rolled_back) releases cascade archive/unarchive to all linked Cases,
// Issues, and Feedbacks. Non-finalized releases (planning / testing / ready_for_deploy / rollback_failed)
// are archived standalone without cascading so linked cases remain active for replacement releases.
// In-flight releases (deploying / rolling_back) cannot be archived.
func (s *Service) SetReleaseArchived(ctx context.Context, releaseID string, archived bool) (ReleaseArchiveMeta, error) {
	s.archiveMu.Lock()
	defer s.archiveMu.Unlock()
	cleanID := strings.TrimSpace(releaseID)
	if cleanID == "" {
		return ReleaseArchiveMeta{}, errors.New("release_id is required")
	}
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return ReleaseArchiveMeta{}, err
	}
	rel, ok := rels[cleanID]
	if !ok {
		return ReleaseArchiveMeta{}, fmt.Errorf("release %q not found", cleanID)
	}
	if err := s.checkZoneAllowedByTier(rel.Zone); err != nil {
		return ReleaseArchiveMeta{}, err
	}
	if archived && (rel.State == delivery.ReleaseDeploying || rel.State == delivery.ReleaseRollingBack) {
		return ReleaseArchiveMeta{}, errors.New("cannot archive a release while deployment or rollback is in flight")
	}
	isFinalized := rel.State == delivery.ReleaseReleased || rel.State == delivery.ReleaseRolledBack

	meta := ReleaseArchiveMeta{
		ReleaseID: rel.ReleaseID,
		Archived:  archived,
	}
	if archived {
		meta.ArchivedAt = time.Now().UTC().Format(time.RFC3339)
	}

	if isFinalized {
		if err := s.cascadeArchiveForRelease(ctx, rel, archived); err != nil {
			s.notifyRuntimeChange(rel.Zone)
			return ReleaseArchiveMeta{}, err
		}
	}
	memKey := string(rel.Zone) + "/" + rel.ReleaseID
	s.inquiryMu.Lock()
	if s.stateRoot != "" {
		if writeErr := writeArchiveFileAtomically(s.releaseArchiveFilePath(rel.Zone, rel.ReleaseID), archived, meta); writeErr != nil {
			s.inquiryMu.Unlock()
			s.notifyRuntimeChange(rel.Zone)
			return ReleaseArchiveMeta{}, fmt.Errorf("linked items processed; release %s archive: %w", rel.ReleaseID, writeErr)
		}
	}
	if s.memReleaseArchives == nil {
		s.memReleaseArchives = make(map[string]ReleaseArchiveMeta)
	}
	if s.releaseArchiveLoaded == nil {
		s.releaseArchiveLoaded = make(map[string]bool)
	}
	s.releaseArchiveLoaded[memKey] = true
	if archived {
		s.memReleaseArchives[memKey] = meta
	} else {
		delete(s.memReleaseArchives, memKey)
	}
	s.inquiryMu.Unlock()

	s.notifyRuntimeChange(rel.Zone)
	return meta, nil
}

func (s *Service) cascadeArchiveForRelease(ctx context.Context, rel delivery.Release, archived bool) error {
	linkedCaseIDs := make(map[string]bool)
	for _, cid := range rel.IncludedCases {
		if clean := strings.TrimSpace(cid); clean != "" {
			linkedCaseIDs[clean] = true
		}
	}
	if dep := strings.TrimSpace(rel.Deployment.DeployCaseID); dep != "" {
		linkedCaseIDs[dep] = true
	}

	includedIssueIDs := make(map[string]bool)
	for _, iid := range rel.IncludedIssue {
		if clean := strings.TrimSpace(iid); clean != "" {
			includedIssueIDs[clean] = true
		}
	}

	issues, err := s.ListIssues(ctx, rel.Zone)
	if err != nil {
		return err
	}
	linkedIssues := make(map[string]delivery.Issue)
	linkedFeedbackIDs := make(map[string]bool)
	for _, iss := range issues {
		matchesRel := includedIssueIDs[iss.IssueID] || strings.TrimSpace(iss.TargetReleaseID) == rel.ReleaseID
		matchesCase := iss.ActiveCaseID != "" && linkedCaseIDs[strings.TrimSpace(iss.ActiveCaseID)]
		if !matchesRel && !matchesCase {
			continue
		}
		linkedIssues[iss.IssueID] = iss
		if cid := strings.TrimSpace(iss.ActiveCaseID); cid != "" {
			linkedCaseIDs[cid] = true
		}
		for _, fid := range iss.FeedbackIDs {
			if cleanFid := strings.TrimSpace(fid); cleanFid != "" {
				linkedFeedbackIDs[cleanFid] = true
			}
		}
	}

	// Second pass: capture any additional issues linked to newly discovered cases.
	for _, iss := range issues {
		if _, already := linkedIssues[iss.IssueID]; already {
			continue
		}
		if iss.ActiveCaseID != "" && linkedCaseIDs[strings.TrimSpace(iss.ActiveCaseID)] {
			linkedIssues[iss.IssueID] = iss
			for _, fid := range iss.FeedbackIDs {
				if cleanFid := strings.TrimSpace(fid); cleanFid != "" {
					linkedFeedbackIDs[cleanFid] = true
				}
			}
		}
	}

	ids := slices.Sorted(maps.Keys(linkedCaseIDs))
	for _, cid := range ids {
		c, err := s.LoadCase(ctx, cid)
		if err != nil || c == nil {
			return fmt.Errorf("cannot load linked case %s: %v", cid, err)
		}
		if err := s.checkZoneAllowedByTier(c.Zone); err != nil {
			return err
		}
		if rel.Zone == zone.Open && c.Zone != zone.Open {
			return fmt.Errorf("case %s is outside release zone", cid)
		}
		if err := s.validateCaseArchive(ctx, c, archived); err != nil {
			return fmt.Errorf("case %s: %w", cid, err)
		}
	}
	for index, cid := range ids {
		c, err := s.LoadCase(ctx, cid)
		if err == nil && c != nil {
			err = s.validateCaseArchive(ctx, c, archived)
			if err == nil {
				_, err = s.persistCaseArchive(c, archived)
				if err == nil {
					err = s.syncPeerArchivesLocked(ctx, c.ID)
				}
			}
		}
		if err != nil || c == nil {
			return fmt.Errorf("processed cases %v; case %s: %v", ids[:index], cid, err)
		}
	}
	if err := s.archiveLinkedIssues(ctx, rel.Zone, archived, linkedIssues, linkedFeedbackIDs); err != nil {
		return fmt.Errorf("processed cases %v: %w", ids, err)
	}
	return nil
}
