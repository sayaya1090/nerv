package web

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func (s *Server) handleUpdateReleaseMilestone(w http.ResponseWriter, r *http.Request) {
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	milestoneID := strings.TrimSpace(r.PathValue("milestoneID"))
	if releaseID == "" || milestoneID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing releaseID or milestoneID")
		return
	}
	var req struct {
		Status           string                          `json:"status"`
		StageID          *string                         `json:"stage_id,omitempty"`
		PublicationScope *app.PublicationApproval        `json:"publication_scope,omitempty"`
		OwnerSeat        *string                         `json:"owner_seat,omitempty"`
		DueDate          *string                         `json:"due_date,omitempty"`
		Labels           *[]string                       `json:"labels,omitempty"`
		AddComment       string                          `json:"add_comment,omitempty"`
		Attachments      *[]delivery.MilestoneAttachment `json:"attachments,omitempty"`
		Checklist        *[]delivery.ChecklistItem       `json:"checklist,omitempty"`
		Evidence         []delivery.TestEvidence         `json:"evidence,omitempty"`
		ArtifactURI      string                          `json:"artifact_uri,omitempty"`
		WaiveDecisionID  string                          `json:"waive_decision_id,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	var (
		rel delivery.Release
		uri string
		err error
	)
	hasMeta := req.StageID != nil || req.OwnerSeat != nil || req.DueDate != nil || req.Labels != nil || strings.TrimSpace(req.AddComment) != "" || req.Attachments != nil || req.Checklist != nil
	metaPatch := app.MilestoneMetaPatch{
		StageID:     req.StageID,
		OwnerSeat:   req.OwnerSeat,
		DueDate:     req.DueDate,
		Labels:      req.Labels,
		AddComment:  req.AddComment,
		Attachments: req.Attachments,
		Checklist:   req.Checklist,
	}
	if req.PublicationScope != nil {
		if s.authenticate(r) != privSecureManager {
			writeJSONError(w, http.StatusForbidden, "secure manager required")
			return
		}
		if hasMeta || req.Status != "" || req.ArtifactURI != "" || req.WaiveDecisionID != "" || len(req.Evidence) > 0 {
			writeJSONError(w, http.StatusBadRequest, "submit publication approval separately")
			return
		}
		metaPatch.PublicationApproval = req.PublicationScope
		hasMeta = true
	}
	if hasMeta && strings.TrimSpace(req.Status) == "" {
		rel, err = s.svc.UpdateReleaseMilestoneMeta(r.Context(), releaseID, milestoneID, metaPatch, s.webActorID(r))
	} else {
		var mp *app.MilestoneMetaPatch
		if hasMeta {
			mp = &metaPatch
		}
		rel, uri, err = s.svc.UpdateReleaseMilestoneWithMeta(
			r.Context(),
			releaseID,
			milestoneID,
			delivery.MilestoneStatus(strings.TrimSpace(req.Status)),
			strings.TrimSpace(req.ArtifactURI),
			strings.TrimSpace(req.WaiveDecisionID),
			s.webActorID(r),
			mp,
			req.Evidence...,
		)
	}
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, app.ErrReleaseFinalized), errors.Is(err, app.ErrInvalidReleaseState):
			status = http.StatusConflict
		case errors.Is(err, app.ErrWaiveApprovalRequired):
			status = http.StatusForbidden
		case strings.Contains(err.Error(), "not found"):
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	reqStatus := delivery.MilestoneStatus(strings.TrimSpace(req.Status))
	if (rel.State == delivery.ReleaseTesting || rel.State.CanDeploy()) && (reqStatus == delivery.MilestonePassed || reqStatus == delivery.MilestoneWaived) {
		prevDecID := rel.Deployment.DeployDecisionID
		if promotedRel, promoted, pErr := s.svc.AutoPromoteNonProdStages(r.Context(), rel.ReleaseID, nil); pErr == nil && (len(promoted) > 0 || promotedRel.Deployment.DeployDecisionID != prevDecID) {
			rel = promotedRel
			if releaseHasActiveCITests(rel) {
				s.watchReleaseTests(rel.ReleaseID)
			}
		}
	} else if reqStatus == delivery.MilestoneFailed {
		_, _ = s.svc.AutoRequestReleaseFailureTriage(r.Context(), rel.ReleaseID, nil)
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"updated":      true,
		"release":      rel,
		"artifact_uri": uri,
	})
}

var validAttachIDRe = regexp.MustCompile(`^att_[0-9a-f]{16}$`)

func (s *Server) releaseAttachmentDir(releaseID, milestoneID string) string {
	base := filepath.Join(os.TempDir(), "nerv-release-attachments")
	if strings.TrimSpace(s.configPath) != "" {
		base = filepath.Join(filepath.Dir(s.configPath), "state", "release-attachments")
	}
	cleanSeg := func(v string) string {
		var b strings.Builder
		for _, r := range strings.TrimSpace(v) {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
				b.WriteRune(r)
			} else {
				b.WriteByte('_')
			}
		}
		res := strings.Trim(b.String(), ".")
		if res == "" {
			return "item"
		}
		return res
	}
	return filepath.Join(base, cleanSeg(releaseID), cleanSeg(milestoneID))
}

func (s *Server) handleUploadMilestoneAttachment(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Nerv-Workspace") == "" && s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "manager privilege required to upload attachment")
		return
	}
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	milestoneID := strings.TrimSpace(r.PathValue("milestoneID"))
	if releaseID == "" || milestoneID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing releaseID or milestoneID")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 10<<20)
	if err := r.ParseMultipartForm(10 << 20); err != nil {
		writeJSONError(w, http.StatusBadRequest, "file too large or invalid multipart form (max 10MB)")
		return
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "missing file field")
		return
	}
	defer file.Close()

	origName := filepath.Base(strings.TrimSpace(hdr.Filename))
	if origName == "" || origName == "." || origName == "/" {
		origName = "attachment.bin"
	}
	safeName := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, origName)
	if len(safeName) > 80 {
		safeName = safeName[len(safeName)-80:]
	}
	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to allocate file id")
		return
	}
	fileID := "att_" + hex.EncodeToString(rnd[:])
	dir := s.releaseAttachmentDir(releaseID, milestoneID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to create attachment directory")
		return
	}
	dstPath := filepath.Join(dir, fileID+"_"+safeName)
	outFile, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to write attachment")
		return
	}
	if _, err := io.Copy(outFile, file); err != nil {
		outFile.Close()
		_ = os.Remove(dstPath)
		writeJSONError(w, http.StatusInternalServerError, "failed to save attachment")
		return
	}
	_ = outFile.Close()

	// Append to milestone's existing attachments list
	rels, err := s.svc.ListReleases(r.Context(), zone.Secure)
	if err != nil {
		_ = os.Remove(dstPath)
		writeJSONError(w, http.StatusInternalServerError, "failed to load release")
		return
	}
	curRel, ok := rels[releaseID]
	if !ok {
		_ = os.Remove(dstPath)
		writeJSONError(w, http.StatusNotFound, "release not found")
		return
	}
	var existingAtts []delivery.MilestoneAttachment
	for _, m := range curRel.TestSchedule {
		if m.MilestoneID == milestoneID {
			existingAtts = slices.Clone(m.Attachments)
			break
		}
	}
	attURL := fmt.Sprintf("/api/releases/%s/milestones/%s/attachments/%s", url.PathEscape(releaseID), url.PathEscape(milestoneID), fileID)
	newAtt := delivery.MilestoneAttachment{
		ID:      fileID,
		Title:   origName,
		URL:     attURL,
		AddedBy: s.webActorID(r),
		AddedAt: time.Now().UTC().Format(time.RFC3339),
	}
	existingAtts = append(existingAtts, newAtt)
	updatedRel, err := s.svc.UpdateReleaseMilestoneMeta(r.Context(), releaseID, milestoneID, app.MilestoneMetaPatch{
		Attachments: &existingAtts,
	}, s.webActorID(r))
	if err != nil {
		_ = os.Remove(dstPath)
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	artURI := ""
	if s.svc.Artifacts() != nil {
		if rawBytes, rErr := os.ReadFile(dstPath); rErr == nil {
			artURI = fmt.Sprintf("releases/%s/%s/%s", releaseID, milestoneID, safeName)
			ext := strings.ToLower(filepath.Ext(origName))
			isTextExt := ext == ".md" || ext == ".markdown" || ext == ".txt" || ext == ".json" || ext == ".yaml" || ext == ".yml" || ext == ".toml" || ext == ".csv" || ext == ".log" || ext == ".html" || ext == ".xml"
			kind := "attachment"
			content := fmt.Sprintf("# %s\n\n- 릴리즈: `%s` (%s)\n- 검증 항목: `%s`\n- 파일 다운로드: [%s](%s)\n", origName, releaseID, updatedRel.Version, milestoneID, origName, attURL)
			if isTextExt && len(rawBytes) <= 256*1024 && utf8.Valid(rawBytes) {
				content = string(rawBytes)
				if ext == ".md" || ext == ".markdown" {
					kind = "markdown_deliverable"
				} else {
					kind = "text_attachment"
				}
			}
			sum := sha256.Sum256(rawBytes)
			_ = s.svc.Artifacts().Publish(r.Context(), port.ArtifactRecord{
				ArtifactURI:       artURI,
				Version:           0,
				SHA256:            hex.EncodeToString(sum[:]),
				Title:             fmt.Sprintf("[%s] %s - %s", updatedRel.Version, milestoneID, origName),
				Kind:              kind,
				Canonical:         true,
				ProducerSeat:      s.webActorID(r),
				ProducerArchetype: "qa-release",
				OriginZone:        updatedRel.Zone,
				DerivedFrom:       []string{},
				Content:           content,
			})
		}
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	resp := map[string]any{
		"uploaded":   true,
		"attachment": newAtt,
		"release":    updatedRel,
	}
	if artURI != "" {
		resp["artifact_uri"] = artURI
	}
	writeNoStoreJSON(w, http.StatusOK, resp)
}

func (s *Server) handleGetMilestoneAttachment(w http.ResponseWriter, r *http.Request) {
	priv := s.authenticate(r)
	if priv == privUnauthenticated && strings.TrimSpace(r.Header.Get("X-Nerv-Workspace")) == "" {
		writeJSONError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	milestoneID := strings.TrimSpace(r.PathValue("milestoneID"))
	fileID := strings.TrimSpace(r.PathValue("fileID"))
	if releaseID == "" || milestoneID == "" || !validAttachIDRe.MatchString(fileID) {
		writeJSONError(w, http.StatusBadRequest, "invalid attachment reference")
		return
	}
	allowedZone := zone.Secure
	if priv == privOpenOnly {
		allowedZone = zone.Open
	}
	rels, err := s.svc.ListReleases(r.Context(), allowedZone)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to verify release access")
		return
	}
	rel, ok := rels[releaseID]
	if !ok {
		writeJSONError(w, http.StatusNotFound, "attachment not found")
		return
	}
	if wsID := strings.TrimSpace(r.Header.Get("X-Nerv-Workspace")); wsID != "" && rel.WorkspaceID != wsID {
		writeJSONError(w, http.StatusNotFound, "attachment not found")
		return
	}
	dir := s.releaseAttachmentDir(releaseID, milestoneID)
	entries, err := os.ReadDir(dir)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "attachment not found")
		return
	}
	prefix := fileID + "_"
	var foundName string
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), prefix) {
			foundName = e.Name()
			break
		}
	}
	if foundName == "" {
		writeJSONError(w, http.StatusNotFound, "attachment not found")
		return
	}
	origName := strings.TrimPrefix(foundName, prefix)
	ext := strings.ToLower(filepath.Ext(origName))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		w.Header().Set("Content-Disposition", fmt.Sprintf("inline; filename=%q", origName))
	default:
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", origName))
	}
	http.ServeFile(w, r, filepath.Join(dir, foundName))
}

func (s *Server) computeStageReadiness(rel delivery.Release, issues map[string]delivery.Issue, resolved map[string]delivery.VerifiedDecision, at time.Time) map[string]delivery.ReadinessReport {
	stageTargets := rel.TargetIDs
	if len(stageTargets) == 0 && strings.TrimSpace(rel.ProjectID) != "" {
		stageTargets = []string{strings.TrimSpace(rel.ProjectID)}
	}
	if len(stageTargets) == 0 {
		return nil
	}
	out := make(map[string]delivery.ReadinessReport, len(stageTargets))
	for _, stID := range stageTargets {
		stageEnv := rel.Deployment.Environment
		if proj, ok := s.svc.GetProject(stID, rel.Zone); ok && proj.DefaultEnvironment != "" {
			stageEnv = proj.DefaultEnvironment
		}
		out[stID] = rel.CheckStageReadiness(stID, stageEnv, issues, resolved, at)
	}
	return out
}

func (s *Server) pendingDeployDecisionIDs(ctx context.Context, z zone.Zone) map[string]bool {
	out := make(map[string]bool)
	if z != zone.Secure {
		return out
	}
	cards, err := s.reviewInbox(ctx)
	if err != nil {
		return out
	}
	for _, card := range cards {
		if card.Kind == caseflow.KindDeployApprove && card.DecisionID != "" {
			out[card.DecisionID] = true
		}
	}
	return out
}

func isDeployApprovalApproved(rel delivery.Release, resolved map[string]delivery.VerifiedDecision) bool {
	decID := strings.TrimSpace(rel.Deployment.DeployDecisionID)
	if decID == "" {
		return false
	}
	if vd, ok := resolved[decID]; ok && vd.Kind == string(caseflow.KindDeployApprove) && vd.SelectedOption == "approve_deploy" &&
		vd.ConsumedByEntity == "" &&
		(vd.TargetSHA == "" || strings.EqualFold(strings.TrimSpace(vd.TargetSHA), strings.TrimSpace(rel.Deployment.CandidateSHA))) {
		return true
	}
	return false
}

func isDeployApprovalRequested(rel delivery.Release, pending map[string]bool, resolved map[string]delivery.VerifiedDecision) bool {
	decID := strings.TrimSpace(rel.Deployment.DeployDecisionID)
	if decID == "" {
		return false
	}
	if pending[decID] {
		return true
	}
	return isDeployApprovalApproved(rel, resolved)
}

func (s *Server) handleRequestReleaseDeploy(w http.ResponseWriter, r *http.Request) {
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	if releaseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing releaseID")
		return
	}
	var req struct {
		CaseID       string `json:"case_id"`
		CandidateSHA string `json:"candidate_sha,omitempty"`
		DecisionID   string `json:"decision_id,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if ws := r.Header.Get("X-Nerv-Workspace"); ws != "" {
		rels, err := s.svc.ListReleases(r.Context(), zone.Secure)
		rel, exists := rels[releaseID]
		if err != nil || !exists || rel.WorkspaceID != ws || rel.Zone != zone.Secure {
			writeJSONError(w, 404, "release unavailable")
			return
		}
	}
	decID := strings.TrimSpace(req.DecisionID)
	if decID == "" {
		var err error
		decID, err = s.svc.NextDeployDecisionIDForCase(r.Context(), releaseID, "")
		if err != nil {
			writeJSONError(w, 500, "cannot read prior release approvals")
			return
		}
	}
	if err := s.svc.RequestDeployApprovalWithCandidate(r.Context(), "", decID, releaseID, strings.TrimSpace(req.CandidateSHA)); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrReleaseFinalized) || errors.Is(err, delivery.ErrReleaseNotReady) {
			status = http.StatusConflict
		} else if strings.Contains(err.Error(), "does not exist") || strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"requested":   true,
		"release_id":  releaseID,
		"decision_id": decID,
	})
}

func (s *Server) handleRequestMilestoneWaive(w http.ResponseWriter, r *http.Request) {
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	if releaseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing releaseID")
		return
	}
	var req struct {
		MilestoneID string `json:"milestone_id"`
		CaseID      string `json:"case_id"`
		Reason      string `json:"reason"`
		DecisionID  string `json:"decision_id,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	msID := strings.TrimSpace(req.MilestoneID)
	if ws := r.Header.Get("X-Nerv-Workspace"); ws != "" {
		rels, err := s.svc.ListReleases(r.Context(), zone.Secure)
		rel, exists := rels[releaseID]
		if err != nil || !exists || rel.WorkspaceID != ws || rel.Zone != zone.Secure {
			writeJSONError(w, 404, "release unavailable")
			return
		}
	}
	reason := strings.TrimSpace(req.Reason)
	if msID == "" || reason == "" {
		writeJSONError(w, http.StatusBadRequest, "milestone_id and reason are required")
		return
	}
	decID := strings.TrimSpace(req.DecisionID)
	if decID == "" {
		decID = fmt.Sprintf("dec_waive_%s_%s", releaseID, msID)
	}
	if err := s.svc.RequestMilestoneWaive(r.Context(), "", decID, releaseID, msID, reason); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrReleaseFinalized) || errors.Is(err, delivery.ErrReleaseNotReady) {
			status = http.StatusConflict
		} else if strings.Contains(err.Error(), "does not exist") || strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"requested":    true,
		"release_id":   releaseID,
		"milestone_id": msID,
		"decision_id":  decID,
	})
}
