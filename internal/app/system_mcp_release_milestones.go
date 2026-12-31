package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func verificationView(r delivery.Release) delivery.Release {
	r.TestSchedule = slices.Clone(r.TestSchedule)
	for i, m := range r.TestSchedule {
		if !m.IndependentDeployment() {
			continue
		}
		checks := slices.Clone(m.Checklist)
		for j, item := range checks {
			checks[j].Label = verificationLabel(r.Policy, m, item)
		}
		r.TestSchedule[i].Checklist = checks
	}
	return r
}

func (s *Service) mcpReleaseUpdateMilestone(ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error) {
	if st.Zone != zone.Secure {
		return nil, zone.ErrZoneWriteDownDenied
	}
	var a struct {
		PublicationScope json.RawMessage           `json:"publication_scope"`
		PrerequisiteIDs  []string                  `json:"prerequisite_ids"`
		BlockReason      string                    `json:"block_reason"`
		NeededEvidence   string                    `json:"needed_evidence"`
		DefectRef        string                    `json:"defect_ref"`
		DeploymentProof  *delivery.DeploymentProof `json:"deployment_proof"`
		ReleaseID        string                    `json:"release_id"`
		MilestoneID      string                    `json:"milestone_id"`
		Status           string                    `json:"status"`
		ArtifactURI      string                    `json:"artifact_uri"`
		EvidenceName     string                    `json:"evidence_name"`
		EvidenceVal      string                    `json:"evidence_value"`
		EvidenceURL      string                    `json:"evidence_url"`
		Comment          string                    `json:"comment"`
		Report           string                    `json:"report"`
		Checklist        []struct {
			ID      string `json:"id"`
			Label   string `json:"label"`
			Checked bool   `json:"checked"`
		} `json:"checklist"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, fmt.Errorf("invalid arguments: %w", err)
	}
	if a.PublicationScope != nil {
		return nil, errors.New("only secure managers may approve publication scope through the console")
	}
	relID := strings.TrimSpace(a.ReleaseID)
	msID := strings.TrimSpace(a.MilestoneID)
	if relID == "" || msID == "" {
		return nil, errors.New("release_id and milestone_id are required")
	}
	// Hard Constraint 4: Verification case sessions may only update their own bound (release_id, milestone_id).
	if scope, ok := ctx.Value(mcpCallerScopeKey{}).(MCPCallerScope); ok && scope.VerificationTarget != nil {
		if relID != strings.TrimSpace(scope.VerificationTarget.ReleaseID) || msID != strings.TrimSpace(scope.VerificationTarget.MilestoneID) {
			return nil, fmt.Errorf("%w: allowed=%s:%s requested=%s:%s",
				ErrVerificationMilestoneScopeDenied,
				scope.VerificationTarget.ReleaseID, scope.VerificationTarget.MilestoneID,
				relID, msID)
		}
	}
	rels, err := s.ListReleases(ctx, st.Zone)
	if err != nil {
		return nil, err
	}
	rel, relFound := rels[relID]
	if wsScope, role, scoped := s.mcpScopedWorkspace(ctx); scoped {
		if role.IsReadOnly() {
			return nil, errors.New("viewer role cannot modify releases")
		}
		if !relFound || rel.WorkspaceID != wsScope.ID {
			return nil, fmt.Errorf("release %q not found", relID)
		}
	}
	status := delivery.MilestoneStatus(strings.TrimSpace(a.Status))
	if status == delivery.MilestoneWaived {
		return nil, errors.New("waived status requires operator approval in inbox")
	}
	if strings.TrimSpace(a.EvidenceName) == smokeName && strings.TrimSpace(a.EvidenceVal) == "" {
		return nil, errors.New("missing authenticated console smoke SHA/run ID")
	}
	var evs []delivery.TestEvidence
	if strings.TrimSpace(a.EvidenceName) != "" && strings.TrimSpace(a.EvidenceVal) != "" {
		evs = append(evs, delivery.TestEvidence{
			Name:  strings.TrimSpace(a.EvidenceName),
			Value: strings.TrimSpace(a.EvidenceVal),
			URL:   strings.TrimSpace(a.EvidenceURL),
		})
	}
	var metaPatch *MilestoneMetaPatch
	commentText := strings.TrimSpace(a.Comment)
	reportText := strings.TrimSpace(a.Report)
	if reportText != "" {
		if commentText != "" {
			commentText = commentText + "\n\n" + reportText
		} else {
			commentText = reportText
		}
	}
	if len(a.PrerequisiteIDs) > 0 || commentText != "" || len(a.Checklist) > 0 || a.BlockReason != "" || a.NeededEvidence != "" || a.DefectRef != "" || a.DeploymentProof != nil {
		mp := MilestoneMetaPatch{PrerequisiteIDs: a.PrerequisiteIDs, AddComment: commentText, BlockReason: a.BlockReason, NeededEvidence: a.NeededEvidence, DefectRef: a.DefectRef, DeploymentProof: a.DeploymentProof}
		if len(a.Checklist) > 0 {
			var existing []delivery.ChecklistItem
			var original delivery.TestMilestone
			if relFound {
				for _, m := range rel.TestSchedule {
					if m.MilestoneID == msID {
						original = m
						existing = slices.Clone(m.Checklist)
						break
					}
				}
			}
			byID := make(map[string]int, len(existing))
			for i, item := range existing {
				byID[strings.TrimSpace(item.ID)] = i
			}
			for _, upd := range a.Checklist {
				uid := strings.TrimSpace(upd.ID)
				ulbl := strings.TrimSpace(upd.Label)
				if idx, ok := byID[uid]; ok && uid != "" {
					existing[idx].Checked = upd.Checked
					if ulbl != "" && ulbl != verificationLabel(rel.Policy, original, existing[idx]) {
						existing[idx].Label = ulbl
					}
				} else if ulbl != "" || uid != "" {
					if uid == "" {
						uid = fmt.Sprintf("chk-%d", len(existing)+1)
					}
					if ulbl == "" {
						ulbl = uid
					}
					byID[uid] = len(existing)
					existing = append(existing, delivery.ChecklistItem{
						ID:      uid,
						Label:   ulbl,
						Checked: upd.Checked,
					})
				}
			}
			mp.Checklist = &existing
		}
		metaPatch = &mp
	}
	var independent bool
	var curStatus delivery.MilestoneStatus
	if relFound {
		for _, m := range rel.TestSchedule {
			if m.MilestoneID == msID {
				independent = m.IndependentDeployment()
				if err := validateSmoke(rel, msID, soakCandidate(rel, m), evs); err != nil {
					return nil, err
				}
				curStatus = m.Status
				break
			}
		}
	}
	var updated delivery.Release
	scope, _ := mcpCallerScopeFrom(ctx)
	if scope.VerificationTarget == nil && independent && (a.DefectRef != "" || status == delivery.MilestoneFailed || status == delivery.MilestoneBlocked || a.BlockReason != "" || a.NeededEvidence != "") {
		return nil, ErrVerificationMilestoneScopeDenied
	}
	if scope.VerificationTarget == nil && len(evs) > 0 && curStatus != "" && curStatus != status {
		// Transition status and checklist/comment first, then attach evidence in the target status.
		updated, _, err = s.UpdateReleaseMilestoneWithMeta(ctx, relID, msID, status, a.ArtifactURI, "", "agent:"+st.SeatID, metaPatch)
		if err != nil {
			return nil, err
		}
		updated, _, err = s.UpdateReleaseMilestone(ctx, relID, msID, status, a.ArtifactURI, "", "agent:"+st.SeatID, evs...)
		if err != nil {
			return nil, err
		}
	} else {
		updated, _, err = s.UpdateReleaseMilestoneWithMeta(ctx, relID, msID, status, a.ArtifactURI, "", "agent:"+st.SeatID, metaPatch, evs...)
		if err != nil {
			return nil, err
		}
	}
	for _, m := range updated.TestSchedule {
		if m.MilestoneID == msID {
			status = m.Status
			break
		}
	}
	if status == delivery.MilestonePassed && updated.State.CanDeploy() {
		// The milestone is already committed. Keep a transient promotion failure
		// separate from the tool result so callers do not replay evidence.
		if next, _, promoteErr := s.AutoPromoteNonProdStages(ctx, relID, nil); promoteErr != nil {
			log.Printf("release %s after MCP milestone %s: %v (retry on recovery)", relID, msID, promoteErr)
		} else if next.ReleaseID != "" {
			updated = next
		}
	}
	recordMCPChange(ctx, updated.ReleaseID, fmt.Sprintf("릴리즈 %s 검증 단계 %s 상태를 %s로 변경했습니다.", updated.ReleaseID, msID, status), "/releases")
	return map[string]any{
		"updated":      true,
		"release_id":   updated.ReleaseID,
		"milestone_id": msID,
		"status":       status,
		"release":      verificationView(updated),
	}, nil
}
