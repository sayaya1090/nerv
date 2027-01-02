package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

func (s *Service) GlobalDecisions(ctx context.Context) (map[string]caseflow.DecisionItem, error) {
	evs, err := s.store.ReadGlobal(ctx, zone.Secure, zone.Secure, 0)
	if err != nil {
		return nil, err
	}
	out := make(map[string]caseflow.DecisionItem)
	for _, ev := range evs {
		switch ev.Type {
		case ledger.DecisionRequested:
			var d caseflow.DecisionItem
			if err := json.Unmarshal(ev.Data, &d); err != nil {
				continue
			}
			if d.DecisionID == "" {
				continue
			}
			if d.Zone == "" {
				d.Zone = ev.Zone
			}
			out[d.DecisionID] = d
		case ledger.DecisionResolved:
			var p decisionResolvedPayload
			if err := json.Unmarshal(ev.Data, &p); err != nil {
				continue
			}
			if d, ok := out[p.DecisionID]; ok {
				d.Resolved = true
				d.SelectedOption = p.Action
				out[p.DecisionID] = d
			}
		}
	}
	return out, nil
}

// loadDecisionForAction resolves a decision from either a case stream (when caseID is provided and contains it)
// or the secure global ledger (for release-scoped decisions such as deploy_approve and milestone_waive).
func (s *Service) loadDecisionForAction(ctx context.Context, caseID, decisionID string) (*caseflow.Case, caseflow.DecisionItem, error) {
	cleanCase := strings.TrimSpace(caseID)
	if cleanCase != "" {
		if c, err := s.LoadCase(ctx, cleanCase); err == nil && c != nil {
			if dec, ok := c.Decisions[decisionID]; ok {
				return c, dec, nil
			}
		}
	}
	globalDecs, gErr := s.GlobalDecisions(ctx)
	if gErr == nil {
		if dec, ok := globalDecs[decisionID]; ok {
			return nil, dec, nil
		}
	}
	if cleanCase != "" {
		return nil, caseflow.DecisionItem{}, fmt.Errorf("decision %q not found in case %q", decisionID, cleanCase)
	}
	return nil, caseflow.DecisionItem{}, fmt.Errorf("unknown decision %q", decisionID)
}

// InspectDecisionEvidence loads the decision card, returns its full verification evidence and SHA-256 digests,
// and mints a single-use server token (`evtok_*`) bound to `(caseID, decisionID, card.EvidenceDigest())`.
// Both Web (`POST /api/decisions/evidence`) and CLI (`nerv decide inspect`) call this before approving high-risk cards.
func (s *Service) InspectDecisionEvidence(ctx context.Context, caseID, decisionID, channel string) (EvidenceInspectionReceipt, error) {
	_, dec, err := s.loadDecisionForAction(ctx, caseID, decisionID)
	if err != nil {
		return EvidenceInspectionReceipt{}, err
	}
	canonicalCaseID := strings.TrimSpace(dec.CaseID)
	retryableDeclass := dec.Resolved && dec.Kind == caseflow.KindDeclassify && dec.IsApprovalOption(dec.SelectedOption)
	if dec.Resolved && !retryableDeclass {
		return EvidenceInspectionReceipt{}, fmt.Errorf("이미 처리된 결정입니다")
	}

	var randBuf [16]byte
	if _, err := rand.Read(randBuf[:]); err != nil {
		return EvidenceInspectionReceipt{}, fmt.Errorf("mint evidence token: %w", err)
	}
	rawToken := "evtok_" + hex.EncodeToString(randBuf[:])
	tokenHash := sha256Hex([]byte(rawToken))
	evDigest := dec.EvidenceDigest()
	now := time.Now()
	if strings.TrimSpace(channel) == "" {
		channel = "operator"
	}
	entry := storedEvidenceToken{
		TokenSHA256:    tokenHash,
		CaseID:         canonicalCaseID,
		DecisionID:     decisionID,
		EvidenceDigest: evDigest,
		Channel:        channel,
		IssuedAtUnix:   now.Unix(),
		ExpiresAtUnix:  now.Add(2 * time.Hour).Unix(),
	}

	if err := s.mutateEvidenceTokens(now.Unix(), func(tokens map[string]storedEvidenceToken) error {
		tokens[tokenHash] = entry
		return nil
	}); err != nil {
		return EvidenceInspectionReceipt{}, err
	}

	return EvidenceInspectionReceipt{
		EvidenceToken:    rawToken,
		CaseID:           canonicalCaseID,
		DecisionID:       decisionID,
		Kind:             dec.Kind,
		RiskTier:         dec.EffectiveRiskTier(),
		TargetSHA256:     dec.TargetSHA256,
		TriedAndEvidence: slices.Clone(dec.TriedAndEvidence),
		Declassify:       dec.Declassify,
		EvidenceDigest:   evDigest,
		IssuedAt:         now.Format(time.RFC3339),
	}, nil
}

// ResolveDecisionVerified enforces mandatory server/coordinator-issued one-time `evidence_token` verification
// on all RiskHigh affirmative approvals (determined via DecisionItem.IsApprovalOption allow-list),
// recording the exact verification mode and token SHA-256 in the audit ledger.
func (s *Service) ResolveDecisionVerified(ctx context.Context, caseID, decisionID, option, evidenceToken, channel string) error {
	return s.ResolveDecisionVerifiedWithOverride(ctx, caseID, decisionID, option, evidenceToken, channel, nil)
}

// ResolveDecisionVerifiedWithOverride resolves a decision like ResolveDecisionVerified while optionally
// applying operator edits (`override`) onto a `case_propose` card during `admit_case` and recording them
// in the `decision.resolved` audit ledger event.
func (s *Service) ResolveDecisionVerifiedWithOverride(ctx context.Context, caseID, decisionID, option, evidenceToken, channel string, override *CaseProposalOverride) error {
	c, decItem, err := s.loadDecisionForAction(ctx, caseID, decisionID)
	if err != nil {
		return err
	}
	canonicalCaseID := strings.TrimSpace(decItem.CaseID)
	evMode := "not_required"
	var tokenHash string
	if decItem.EffectiveRiskTier() == caseflow.RiskHigh && decItem.IsApprovalOption(option) {
		if decItem.Resolved && decItem.Kind == caseflow.KindDeclassify && option == decItem.SelectedOption {
			// Decision was already durably approved under a verified token; completing interrupted Hub publish.
			evMode = "prior_resolved_retry"
		} else {
			var cErr error
			tokenHash, cErr = s.consumeEvidenceToken(canonicalCaseID, decisionID, decItem.EvidenceDigest(), evidenceToken)
			if cErr != nil {
				return cErr
			}
			if strings.TrimSpace(channel) != "" {
				evMode = "one_time_token:" + strings.TrimSpace(channel)
			} else {
				evMode = "one_time_token"
			}
		}
	}
	if c == nil {
		return s.resolveGlobalDecision(ctx, decItem, option, evMode, tokenHash)
	}
	ctx = context.WithValue(ctx, proposalActorKey{}, channel)
	return s.resolveDecisionWithProvenance(ctx, c, canonicalCaseID, decisionID, option, evMode, tokenHash, override)
}

// ResolveDecision appends a programmatic manager decision resolution to the case or global ledger,
// explicitly marking `evidence_verification: "self_reported_programmatic"` so audit trails
// distinguish internal programmatic calls from operator `one_time_token` approvals.
func (s *Service) ResolveDecision(ctx context.Context, caseID, decisionID, option string) error {
	c, decItem, err := s.loadDecisionForAction(ctx, caseID, decisionID)
	if err != nil {
		return err
	}
	if c == nil {
		return s.resolveGlobalDecision(ctx, decItem, option, "self_reported_programmatic", "")
	}
	return s.resolveDecisionWithProvenance(ctx, c, strings.TrimSpace(decItem.CaseID), decisionID, option, "self_reported_programmatic", "", nil)
}

func (s *Service) resolveGlobalDecision(ctx context.Context, decItem caseflow.DecisionItem, option, evVerification, tokenSHA string) error {
	opt := strings.TrimSpace(option)
	if opt == "" {
		return errors.New("option is required")
	}
	if decItem.Resolved {
		if decItem.SelectedOption == opt {
			return nil
		}
		return fmt.Errorf("decision %q is already resolved", decItem.DecisionID)
	}
	allowed := slices.ContainsFunc(decItem.Options, func(o caseflow.DecisionOption) bool { return o.OptionID == opt }) ||
		slices.Contains(decItem.SystemActions, opt)
	if !allowed {
		return fmt.Errorf("invalid option %q for decision %q", opt, decItem.DecisionID)
	}
	decZone := decItem.Zone
	if decZone == "" {
		decZone = zone.Secure
	}
	resData, err := json.Marshal(decisionResolvedPayload{
		DecisionID:           decItem.DecisionID,
		Action:               opt,
		SourceZone:           decZone,
		EvidenceVerification: evVerification,
		EvidenceTokenSHA256:  tokenSHA,
	})
	if err != nil {
		return err
	}
	_, err = s.store.AppendGlobal(ctx, decZone, ledger.Event{
		Type:  ledger.DecisionResolved,
		Zone:  decZone,
		Actor: ledger.Actor{Kind: "manager", ID: "local"},
		Data:  resData,
	})
	return err
}

func (s *Service) resolveDecisionWithProvenance(ctx context.Context, c *caseflow.Case, caseID, decisionID, option, evVerification, tokenSHA string, override *CaseProposalOverride) error {
	decItem := c.Decisions[decisionID]
	if decItem.Kind == caseflow.KindDeclassify && decItem.Declassify != nil && decItem.IsApprovalOption(option) {
		return s.ApproveDeclassification(ctx, DeclassifyApproval{
			CaseID:               caseID,
			DecisionID:           decisionID,
			DeclassID:            decItem.Declassify.DeclassID,
			ApprovalOption:       option,
			ApprovedBy:           "manager",
			SourceArtifactURI:    decItem.Declassify.SourceURI,
			ExpectedSourceSHA256: decItem.Declassify.SourceSHA256,
			TargetPublicURI:      decItem.Declassify.TargetPublicURI,
			PublicPayload:        decItem.Declassify.PublicPayload,
			ExpectedPublicSHA256: decItem.Declassify.PublicPayloadSHA256,
			ProducerSeat:         decItem.Declassify.ProducerSeat,
			ProducerArchetype:    decItem.Declassify.ProducerArchetype,
			EvidenceVerification: evVerification,
			EvidenceTokenSHA256:  tokenSHA,
		})
	}
	if option == "retry_issue_sync" && hasDecisionOption(decItem, "retry_issue_sync") {
		if err := s.syncLinkedIssuesForCaseOnly(ctx, c); err != nil {
			return err
		}
	}
	return s.resolveDecisionRecordOnly(ctx, c, caseID, decisionID, option, evVerification, tokenSHA, override)
}

func (s *Service) consumeEvidenceToken(caseID, decisionID, expectedDigest, rawToken string) (string, error) {
	tok := strings.TrimSpace(rawToken)
	if !strings.HasPrefix(tok, "evtok_") || len(tok) < 16 {
		return "", ErrEvidenceTokenRequired
	}
	tokenHash := sha256Hex([]byte(tok))
	nowUnix := time.Now().Unix()

	if err := s.mutateEvidenceTokens(nowUnix, func(tokens map[string]storedEvidenceToken) error {
		entry, ok := tokens[tokenHash]
		if !ok || entry.Consumed || entry.ExpiresAtUnix < nowUnix ||
			entry.CaseID != caseID || entry.DecisionID != decisionID || entry.EvidenceDigest != expectedDigest {
			return ErrEvidenceTokenRequired
		}
		entry.Consumed = true
		tokens[tokenHash] = entry
		return nil
	}); err != nil {
		return "", err
	}
	return tokenHash, nil
}

// mutateEvidenceTokens serializes read -> validate/mint/consume -> atomic write+rename across BOTH
// goroutines (`s.evidenceMu`) AND OS processes (`nerv-web` vs `nerv decide`, via `syscall.Flock` on
// `<stateRoot>/evidence-tokens.json.lock`), reading authoritative disk state inside the exclusive lock
// so concurrent processes can neither double-consume a single-use token nor clobber each other's mints.
func (s *Service) mutateEvidenceTokens(nowUnix int64, fn func(tokens map[string]storedEvidenceToken) error) error {
	s.evidenceMu.Lock()
	defer s.evidenceMu.Unlock()

	if s.stateRoot == "" {
		active := make(map[string]storedEvidenceToken, len(s.memEvidenceTokens))
		for k, v := range s.memEvidenceTokens {
			if v.ExpiresAtUnix >= nowUnix {
				active[k] = v
			}
		}
		if err := fn(active); err != nil {
			return err
		}
		s.memEvidenceTokens = active
		return nil
	}

	if err := os.MkdirAll(s.stateRoot, 0o700); err != nil {
		return err
	}
	lockPath := filepath.Join(s.stateRoot, "evidence-tokens.json.lock")
	target := filepath.Join(s.stateRoot, "evidence-tokens.json")

	return withExclusiveFileLock(lockPath, func() error {
		active := make(map[string]storedEvidenceToken)
		raw, rErr := os.ReadFile(target)
		if rErr == nil && len(strings.TrimSpace(string(raw))) > 0 {
			var onDisk map[string]storedEvidenceToken
			if uErr := json.Unmarshal(raw, &onDisk); uErr != nil {
				return fmt.Errorf("corrupt evidence token store %s: %w", target, uErr)
			}
			for k, v := range onDisk {
				if v.ExpiresAtUnix >= nowUnix {
					active[k] = v
				}
			}
		} else if rErr != nil && !os.IsNotExist(rErr) {
			return rErr
		}

		if err := fn(active); err != nil {
			return err
		}

		data, mErr := json.Marshal(active)
		if mErr != nil {
			return mErr
		}
		tmp := target + ".tmp"
		tf, oErr := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if oErr != nil {
			return oErr
		}
		if _, wErr := tf.Write(data); wErr != nil {
			_ = tf.Close()
			return wErr
		}
		if sErr := tf.Sync(); sErr != nil {
			_ = tf.Close()
			return sErr
		}
		if cErr := tf.Close(); cErr != nil {
			return cErr
		}
		if rnErr := os.Rename(tmp, target); rnErr != nil {
			return rnErr
		}
		s.memEvidenceTokens = active
		return nil
	})
}

// AnswerNativeQuestion submits a free-form operator reply to the call bound to this card.
func (s *Service) AnswerNativeQuestion(ctx context.Context, caseID, decisionID, answer string) error {
	c, err := s.LoadCase(ctx, caseID)
	if err != nil {
		return err
	}
	d := c.Decisions[decisionID]
	if d.NativeQuestion == nil || d.Resolved || strings.TrimSpace(answer) == "" {
		return errors.New("응답 가능한 질문과 답변이 필요합니다")
	}
	if c.Zone == zone.Open && s.declass != nil && !s.declass.Scan(answer).Passed {
		return zone.ErrZoneWriteDownDenied
	}
	return s.resolveDecisionRecordOnly(ctx, c, caseID, decisionID, "answer_text", "native_question", "", nil, answer)
}

// HasLiveQuestion reports whether decisionID currently has an open in-memory MCP question channel.
func (s *Service) HasLiveQuestion(decisionID string) bool {
	_, live := s.liveQuestions.Load(decisionID)
	return live
}

func (s *Service) resolveDecisionRecordOnly(ctx context.Context, c *caseflow.Case, caseID, decisionID, option, evVerification, tokenSHA string, override *CaseProposalOverride, nativeText ...string) error {
	decItem := c.Decisions[decisionID]
	if strings.HasPrefix(decisionID, transferPrefix) && option == acceptTransfer && (!strings.HasPrefix(evVerification, "one_time_token") || tokenSHA == "") {
		return errTransfer
	}
	var proposalEvents []ledger.Event
	if decItem.Defect != nil {
		return s.resolveDefect(ctx, caseID, decisionID, option, evVerification, tokenSHA, override)
	}
	if decItem.Kind == caseflow.KindCasePropose && decItem.CaseProposal != nil {
		// A sync can invalidate a decision between inbox inspection and acceptance.
		// Keep the final read, decision append and issue assignment in one critical section.
		s.issueProposalMu.Lock()
		defer s.issueProposalMu.Unlock()
		var err error
		c, proposalEvents, err = s.LoadCaseWithEvents(ctx, caseID)
		if err != nil {
			return err
		}
		decItem = c.Decisions[decisionID]
		if option == "custom_directive" {
			if _, err := s.validateCaseProposalAdmit(ctx, c, decItem); err != nil {
				return err
			}
		}
	}
	if option == caseflow.AssignRepair || (decItem.Repair != nil && option != "defer" && option != "abort_case" && option != "reject_repair") {
		return errors.New("수정 배정은 수신함의 전용 승인으로 처리하세요")
	}
	var receipt *ProposalAudit
	if decItem.Kind == caseflow.KindCasePropose && decItem.CaseProposal != nil && option == "admit_case" {
		if decItem.Resolved {
			if decItem.SelectedOption != option {
				return alreadyResolved()
			}
			if err := proposalRetry(proposalEvents, decisionID, option, override); err != nil {
				return err
			}
		} else {
			if err := s.validateProposalEdit(c, override); err != nil {
				return err
			}
			if o := override.Normalized(); o != nil {
				if o.TargetCaseID != "" && o.TargetCaseID != c.ID {
					return targetRequired(nil)
				}
				if o.Paths != "" || o.Criteria != "" || o.Checks != "" {
					return invalidProposal("paths")
				}
				if o.ExpectedSnapshot != "" && o.ExpectedSnapshot != defectSnapshot(c) {
					return proposalChanged(c, proposalEvents, o.ExpectedSnapshot)
				}
			}
			receipt = newAudit(ctx, decisionID, ProposalContent{ProposalValues: proposalCase(c).ProposalValues, TargetCaseID: c.ID}, override)
		}
	}
	if decItem.Resolved && decItem.Kind == caseflow.KindCasePropose && decItem.CaseProposal != nil && decItem.SelectedOption == option {
		if option == "admit_case" && c.TargetReleaseID != "" {
			if err := s.ensureCaseIncludedInRelease(ctx, c.TargetReleaseID, caseID); err != nil {
				return err
			}
		}
		return s.applyCaseProposalResolution(ctx, c, decItem, option)
	}
	if decItem.NativeQuestion != nil && option == "answer_text" && len(nativeText) != 1 {
		return errors.New("답변을 입력하세요")
	}
	answeredLive := false
	fallbackReply := ""
	if decItem.NativeQuestion != nil && !decItem.NativeQuestion.NextTurn && option != "defer" && option != "abort_case" {
		if option == "resume_autonomous" {
			for _, run := range s.ListActiveRuns(c.Zone) {
				if run.RunID == decItem.NativeQuestion.RunID {
					return errors.New("질문을 발행한 실행이 아직 진행 중입니다")
				}
			}
			if _, live := s.liveQuestions.Load(decisionID); live {
				return errors.New("질문이 열려 있습니다. 답변을 선택하세요")
			}
		} else if strings.HasPrefix(option, "answer_") {
			value, live := s.liveQuestions.Load(decisionID)
			if !live {
				// Live MCP question socket closed (e.g. after server restart): fall back to recording
				// the chosen answer on the ledger so the next autonomous turn resumes with it.
				for _, run := range s.ListActiveRuns(c.Zone) {
					if run.RunID == decItem.NativeQuestion.RunID {
						return errors.New("질문을 발행한 실행이 아직 진행 중입니다")
					}
				}
				if option == "answer_text" && len(nativeText) == 1 {
					fallbackReply = strings.TrimSpace(nativeText[0])
				} else {
					for _, opt := range decItem.Options {
						if opt.OptionID == option && strings.TrimSpace(opt.Label) != "" {
							fallbackReply = strings.TrimSpace(opt.Label)
							break
						}
					}
					if fallbackReply == "" {
						fallbackReply = option
					}
				}
			} else {
				q := value.(*liveQuestion)
				q.mu.Lock()
				defer q.mu.Unlock()
				idx, ok := q.choices[option]
				if option == "answer_text" && len(nativeText) == 1 {
					idx, ok = nativeText[0], true
				}
				if decItem.Resolved || !ok || q.closed || q.sent {
					return errors.New("이 질문은 이미 종료되었거나 응답했습니다")
				}
				if err := q.answer(ctx, idx); err != nil {
					return err
				}
				q.sent = true
				answeredLive = true
			}
		}
	}
	if decItem.Kind == caseflow.KindAgentClarify && option == "complete_without_changes" {
		caseEvents, err := s.store.ReadCase(ctx, caseID, 0)
		if err != nil {
			return err
		}
		if pendingPostMerge(caseEvents) != nil {
			return errors.New("병합 후 검증 증빙이 필요합니다")
		}
		if c.Repair != nil {
			return errors.New("수정 배정은 독립 검증 후 완료할 수 있습니다")
		}
		if reason := unfinishedTodoReason(s.ListCaseSteps(caseID, c.Zone, c.Zone)); reason != "" {
			return errors.New(reason)
		}
	}
	prev := c.State
	extendMinutes := 0
	if decItem.Kind == caseflow.KindBudgetTripped {
		if mins, ok := ParseExtendMinutesOption(option); ok {
			extendMinutes = mins
		}
	}
	if err := c.ResolveDecision(decisionID, option, extendMinutes, 0); err != nil {
		return err
	}
	var postAppendProposalAdmit bool
	var appliedOverride *CaseProposalOverride
	if decItem.Kind == caseflow.KindCasePropose && decItem.CaseProposal != nil && option != "defer" && option != "abort_case" {
		if option == "admit_case" {
			if _, err := s.validateCaseProposalAdmit(ctx, c, decItem); err != nil {
				return err
			}
			norm := override.Normalized()
			if norm != nil {
				if norm.MaxMinutes < 0 {
					return errors.New("max_minutes must be non-negative")
				}
				if norm.WorkspaceID != "" {
					if _, ok := s.Workspace(norm.WorkspaceID); !ok {
						return invalidProposal("workspace_id")
					}
					if c.WorkspaceID != norm.WorkspaceID && (c.WorkspaceID != "" || c.ParentCase != "" || c.ProjectID != "" && norm.ProjectID == "" || c.TargetReleaseID != "" && !norm.TargetReleaseIDSet) {
						return forbiddenProposal()
					}
					c.WorkspaceID = norm.WorkspaceID
				}
				if norm.AssignedSeat != "" {
					eligibleSeats, sErr := s.caseSeats(ctx, c)
					if sErr != nil {
						return sErr
					}
					st, ok := eligibleSeats[norm.AssignedSeat]
					if !ok {
						return invalidProposal("assigned_seat")
					}
					if st.Zone != c.Zone || s.IsSeatProvisionIncomplete(ctx, c.Zone, norm.AssignedSeat) {
						return forbiddenProposal()
					}
					c.AssignedSeat = norm.AssignedSeat
					c.AssignedSession = ""
				}
				if norm.Goal != "" {
					c.Goal = norm.Goal
				}
				if norm.Details != "" {
					c.Details = norm.Details
				}
				if norm.MaxMinutes > 0 {
					c.Appetite.MaxMinutes = norm.MaxMinutes
				}
				if norm.TargetBranch != "" {
					c.TargetBranch = norm.TargetBranch
				}
				if norm.ProjectID != "" {
					ws, ok := s.Workspace(c.WorkspaceID)
					if !ok || ws.Projects[norm.ProjectID].ID == "" || c.Zone != zone.Secure {
						return invalidProposal("project_id")
					}
					c.ProjectID = norm.ProjectID
				}
			}
			resolvedDefaults, branch, err := s.proposalDefaults(ctx, c, norm)
			if err != nil {
				return err
			}
			if branch != c.TargetBranch {
				if norm == nil {
					norm = &CaseProposalOverride{}
				}
				norm.TargetBranch = branch
				c.TargetBranch = branch
			}
			if resolvedDefaults.TargetReleaseID != "" {
				if !slices.Contains(s.ActiveReleaseIDsForWorkspace(ctx, c.Zone, c.WorkspaceID), resolvedDefaults.TargetReleaseID) {
					return invalidProposal("target_release_id")
				}
				if err := s.validateTargetReleaseForCase(ctx, resolvedDefaults.TargetReleaseID, c.WorkspaceID); err != nil {
					return err
				}
			}
			if resolvedDefaults.TargetReleaseID != c.TargetReleaseID || resolvedDefaults.AutoMergeOnVerify != c.AutoMergeOnVerify {
				c.TargetReleaseID = resolvedDefaults.TargetReleaseID
				c.AutoMergeOnVerify = resolvedDefaults.AutoMergeOnVerify
				if norm == nil {
					norm = &CaseProposalOverride{}
				}
				norm.TargetReleaseID = resolvedDefaults.TargetReleaseID
				norm.TargetReleaseIDSet = true
				norm.AutoMergeOnVerify = resolvedDefaults.AutoMergeOnVerify
				norm.AutoMergeOnVerifySet = true
			}
			appliedOverride = norm
			postAppendProposalAdmit = true
		} else {
			if err := s.applyCaseProposalResolution(ctx, c, decItem, option); err != nil {
				return err
			}
		}
	}
	if decItem.Kind == caseflow.KindDelegateFailover && decItem.RefID != "" {
		if strings.HasPrefix(decItem.RefID, "verifier:") || strings.HasPrefix(decItem.RefID, "verifier2:") {
			// Task-scoped verifier failover: NEVER mutate the producer Seat's routing!
			if newVer, ok := strings.CutPrefix(option, "failover_"); ok {
				if len(s.delegates) > 0 && s.delegates[newVer] == nil {
					return fmt.Errorf("failover verifier delegate %q is not registered", newVer)
				}
			}
		} else {
			seats, sErr := s.ListSeats(ctx, zone.Secure)
			if sErr != nil {
				return sErr
			}
			st, exists := seats[decItem.RefID]
			if !exists {
				return fmt.Errorf("failover target seat %q not found", decItem.RefID)
			}
			switch {
			case strings.HasPrefix(option, "failover_"):
				newDel := strings.TrimPrefix(option, "failover_")
				if err := s.SwitchSeatRouting(ctx, st.SeatID, st.Zone, SeatRoutingUpdate{
					NewDelegate: newDel, Reason: "delegate_failover approved", DecisionID: decisionID,
				}); err != nil {
					return err
				}
			case strings.HasPrefix(option, "switch_model:"):
				newMod := strings.TrimPrefix(option, "switch_model:")
				if err := s.SwitchSeatRouting(ctx, st.SeatID, st.Zone, SeatRoutingUpdate{
					NewModel: newMod, Reason: "model failover approved", DecisionID: decisionID,
				}); err != nil {
					return err
				}
			case strings.HasPrefix(option, "switch_endpoint:"):
				epName := strings.TrimPrefix(option, "switch_endpoint:")
				eps := s.endpointsSnapshot()
				foundEP := false
				for i := range eps {
					if eps[i].Name == epName {
						foundEP = true
						epCopy := eps[i]
						if err := s.SwitchSeatRouting(ctx, st.SeatID, st.Zone, SeatRoutingUpdate{
							NewEndpoint: &epCopy, Reason: "endpoint failover approved", DecisionID: decisionID,
						}); err != nil {
							return err
						}
						break
					}
				}
				if !foundEP {
					return fmt.Errorf("failover endpoint %q is not configured", epName)
				}
			}
		}
	}
	var replyNote string
	if len(nativeText) == 1 {
		replyNote = s.redactObservabilityText(nativeText[0])
	} else if fallbackReply != "" {
		replyNote = s.redactObservabilityText(fallbackReply)
	} else if decItem.NativeQuestion != nil && decItem.NativeQuestion.NextTurn && strings.HasPrefix(option, "answer_") {
		for _, opt := range decItem.Options {
			if opt.OptionID == option && strings.TrimSpace(opt.Label) != "" {
				replyNote = s.redactObservabilityText(strings.TrimSpace(opt.Label))
				break
			}
		}
	}
	executionAction := ""
	if decItem.Kind == caseflow.KindAgentClarify && strings.HasPrefix(option, "answer_") {
		executionAction = answerAction(replyNote)
		for _, o := range decItem.Options {
			if o.OptionID == option && option != "answer_text" {
				executionAction = o.ExecutionAction
				if executionAction != "hold" && executionAction != "continue" {
					executionAction = answerAction(o.Label)
				}
				break
			}
		}

	}
	resData, _ := json.Marshal(decisionResolvedPayload{ExecutionAction: executionAction, CorrectionNote: replyNote,
		DecisionID:           decisionID,
		Action:               option,
		ExtendMinutes:        extendMinutes,
		SourceZone:           c.Zone,
		EvidenceVerification: evVerification,
		EvidenceTokenSHA256:  tokenSHA,
		ProposalOverride:     appliedOverride,
	})
	evs := []ledger.Event{{
		Type: ledger.DecisionResolved, CaseID: caseID, Zone: c.Zone,
		Actor: ledger.Actor{Kind: "manager", ID: "local"}, Data: resData,
	}}
	if answeredLive && c.State == caseflow.Coordinating {
		c.State = caseflow.CellRunning
	}
	if c.State != prev {
		var moveSeat, moveSess string
		var audit *caseflow.SeatRecommendation
		if postAppendProposalAdmit && option == "admit_case" {
			eligibleSeats, seatsErr := s.caseSeats(ctx, c)
			if seatsErr != nil {
				return seatsErr
			}
			moveSeat = strings.TrimSpace(c.AssignedSeat)
			if moveSeat == "" && decItem.CaseProposal != nil {
				moveSeat = strings.TrimSpace(decItem.CaseProposal.SuggestedSeat)
			}
			explicit := appliedOverride != nil && appliedOverride.AssignedSeat != ""
			edited := appliedOverride != nil && (appliedOverride.Goal != "" || appliedOverride.Details != "" || appliedOverride.WorkspaceID != "")
			st, ok := eligibleSeats[moveSeat]
			required := caseRequirement(c)
			if appliedOverride != nil && (appliedOverride.Goal != "" || appliedOverride.Details != "") {
				required = ""
			}
			if !explicit && (edited || !ok || st.Zone != c.Zone || s.IsSeatProvisionIncomplete(ctx, c.Zone, moveSeat) || (required != "" && s.seatExclusion(st, required) != "")) {
				var err error
				audit, err = s.recommendCase(ctx, c, required)
				if err != nil {
					return err
				}
				moveSeat = audit.Selected
				c.AssignedSession = ""
			}
			if moveSeat != "" {
				c.AssignedSeat = moveSeat
				if c.AssignedSession == "" {
					if st, ok := eligibleSeats[moveSeat]; ok {
						c.AssignedSession = s.preferredCaseSession(ctx, c, st)
					} else {
						seats, e := s.ListSeats(ctx, c.Zone)
						if e != nil {
							return e
						}
						c.AssignedSession = s.preferredCaseSession(ctx, c, seats[moveSeat])
					}
				}
				moveSess = c.AssignedSession
			}
		}
		mvData, _ := json.Marshal(hillMovedPayload{
			SeatRecommendation: audit,
			From:               prev,
			To:                 c.State,
			AssignedSeat:       moveSeat,
			AssignedSession:    moveSess,
			Reason:             "decision resolved",
		})
		evs = append(evs, ledger.Event{
			Type: ledger.HillMoved, CaseID: caseID, Zone: c.Zone,
			Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: mvData,
		})
	}
	if decItem.IsDefectRecheck(option) && (c.State == caseflow.Coordinating || c.State == caseflow.Investigating) {
		// Persist the intent in the resolution batch. Queue placement does not consume it.
		evs = append(evs, dispatchEvent(c, CaseDispatch{Source: "dependencies", Request: decisionID, Phase: "dependency_wait", Seat: c.AssignedSeat}))
	}
	if receipt != nil {
		receipt.finish(c)
		var p decisionResolvedPayload
		if err := json.Unmarshal(evs[0].Data, &p); err != nil {
			return err
		}
		p.ProposalAudit = receipt
		evs[0].Data, _ = json.Marshal(p)
		if err := s.appendCaseIfSeq(ctx, caseID, proposalEvents[len(proposalEvents)-1].Seq, evs...); err != nil {
			if errors.Is(err, port.ErrLedgerSeqConflict) {
				latest, history, readErr := s.LoadCaseWithEvents(ctx, caseID)
				if readErr != nil || latest.Zone != c.Zone || latest.WorkspaceID != receipt.Original.WorkspaceID {
					return forbiddenProposal()
				}
				if latest.Decisions[decisionID].Resolved {
					return proposalRetry(history, decisionID, option, override)
				}
				snapshot := ""
				if override != nil {
					snapshot = override.ExpectedSnapshot
				}
				return proposalChanged(latest, history, snapshot)
			}
			return err
		}
	} else if _, err := s.store.AppendCase(ctx, caseID, evs...); err != nil {
		return err
	}
	if c.Aborted || c.State == caseflow.Closed {
		s.syncPeerArchives(ctx, c.ID)
	}
	if postAppendProposalAdmit {
		if strings.TrimSpace(c.TargetReleaseID) != "" {
			if err := s.ensureCaseIncludedInRelease(ctx, c.TargetReleaseID, caseID); err != nil {
				return err
			}
		}
		return s.applyCaseProposalResolution(ctx, c, decItem, option)
	}
	return nil
}

// LoadCase reconstructs a Case deterministically by replaying its JSONL event stream.

const MaxInquiriesPerDecision = 10

// DecisionInquiry records one pre-decision manager question and the responsible Seat's or coordinator's response.
type DecisionInquiry struct {
	InquiryID  string `json:"inquiry_id"`
	CaseID     string `json:"case_id"`
	DecisionID string `json:"decision_id"`
	TargetSeat string `json:"target_seat"`
	SessionID  string `json:"session_id,omitempty"`
	Delegate   string `json:"delegate,omitempty"`
	Question   string `json:"question"`
	Answer     string `json:"answer"`
	Source     string `json:"source"` // "delegate_consult" | "context_brief" | "security_alert"
	Error      string `json:"error,omitempty"`
	AskedAt    string `json:"asked_at"`
}

// DecisionAssignees returns ordered responsible Seat IDs that can answer pre-decision inquiries for dec.
func (s *Service) DecisionAssignees(ctx context.Context, caseID string, dec caseflow.DecisionItem) []string {
	seats, _ := s.ListSeats(ctx, zone.Secure)
	evs, _ := s.store.ReadCase(ctx, caseID, 0)
	return ResolveDecisionAssignees(dec, seats, evs)
}

// ResolveDecisionAssignees resolves ordered assignee Seat IDs from pre-loaded seats and case events
// so callers (such as GET /api/inbox) avoid redundant per-card ledger scans.
func ResolveDecisionAssignees(dec caseflow.DecisionItem, seats map[string]archetype.Seat, caseEvents []ledger.Event) []string {
	var order []string
	seen := make(map[string]bool)
	push := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		order = append(order, id)
	}
	if dec.Declassify != nil {
		push(dec.Declassify.ProducerSeat)
	}
	if dec.CaseProposal != nil {
		push(dec.CaseProposal.SuggestedSeat)
	}
	if dec.RefID != "" {
		if _, ok := seats[dec.RefID]; ok {
			push(dec.RefID)
		}
	}
	var latestPact *pact.Pact
	for _, ev := range caseEvents {
		if ev.Type == ledger.PactDrafted || ev.Type == ledger.PactRevised {
			var pw struct {
				Pact *pact.Pact `json:"pact"`
			}
			if json.Unmarshal(ev.Data, &pw) == nil && pw.Pact != nil {
				latestPact = pw.Pact
			}
		}
	}
	if latestPact != nil {
		for _, t := range latestPact.Tasks {
			push(t.Seat)
		}
	}
	seatIDs := make([]string, 0, len(seats))
	for id := range seats {
		seatIDs = append(seatIDs, id)
	}
	slices.Sort(seatIDs)
	for _, id := range seatIDs {
		push(id)
	}
	if len(order) == 0 {
		push("coordinator")
	}
	return order
}

// ListDecisionInquiries returns all recorded pre-decision Q&A turns for caseID in chronological order.
func (s *Service) ListDecisionInquiries(ctx context.Context, caseID string) ([]DecisionInquiry, error) {
	evs, err := s.store.ReadCase(ctx, caseID, 0)
	if err != nil {
		return nil, err
	}
	return ExtractDecisionInquiries(evs), nil
}

// ExtractDecisionInquiries filters DecisionInquired events from an already-loaded Case event slice.
func ExtractDecisionInquiries(evs []ledger.Event) []DecisionInquiry {
	var out []DecisionInquiry
	for _, ev := range evs {
		if ev.Type != ledger.DecisionInquired {
			continue
		}
		var inq DecisionInquiry
		if json.Unmarshal(ev.Data, &inq) == nil && inq.DecisionID != "" {
			out = append(out, inq)
		}
	}
	return out
}

// AskDecisionOwner continues the decision owner’s existing conversation.
func (s *Service) AskDecisionOwner(ctx context.Context, caseID, decisionID, targetSeat, question string) (DecisionInquiry, error) {
	return s.AskDecisionOwnerInSession(ctx, caseID, decisionID, targetSeat, "", question)
}

// AskDecisionOwnerInSession runs a pre-decision inquiry inside an isolated disposable scratch directory (NEVER "." or RepoRoot!),
// inherits prior conversation turns for `sessionID`, records all Delegate
// errors (escalating ErrConsultMutatedTree), and separates unverified `delegate_consult` opinions from `context_brief` summaries.
func (s *Service) AskDecisionOwnerInSession(ctx context.Context, caseID, decisionID, targetSeat, sessionID, question string) (DecisionInquiry, error) {
	q := strings.TrimSpace(question)
	if q == "" {
		return DecisionInquiry{}, fmt.Errorf("질문 내용을 입력하세요")
	}
	explicitSessProvided := strings.TrimSpace(sessionID) != ""
	sessID, err := normalizeSeatSessionID(sessionID)
	if err != nil {
		return DecisionInquiry{}, err
	}
	c, err := s.LoadCase(ctx, caseID)
	if err != nil {
		return DecisionInquiry{}, err
	}
	if err := s.checkZoneAllowedByTier(c.Zone); err != nil {
		return DecisionInquiry{}, err
	}
	dec, ok := c.Decisions[decisionID]
	if !ok {
		return DecisionInquiry{}, fmt.Errorf("decision %q not found in case %q", decisionID, caseID)
	}
	if dec.Resolved {
		return DecisionInquiry{}, fmt.Errorf("이미 처리된 결정입니다")
	}

	inqKey := caseID + "/" + decisionID
	s.inquiryMu.Lock()
	caseEvs, _ := s.store.ReadCase(ctx, caseID, 0)
	existing := ExtractDecisionInquiries(caseEvs)
	decCount := 0
	for _, prev := range existing {
		if prev.DecisionID == decisionID {
			decCount++
		}
	}
	if decCount+s.inflightInquiries[inqKey] >= MaxInquiriesPerDecision {
		s.inquiryMu.Unlock()
		return DecisionInquiry{}, fmt.Errorf("결정당 최대 질의 횟수(%d회)를 초과했습니다", MaxInquiriesPerDecision)
	}
	s.inflightInquiries[inqKey]++
	s.inquiryMu.Unlock()
	inflightReleased := false
	releaseInflightLocked := func() {
		if inflightReleased {
			return
		}
		inflightReleased = true
		s.inflightInquiries[inqKey]--
		if s.inflightInquiries[inqKey] <= 0 {
			delete(s.inflightInquiries, inqKey)
		}
	}
	defer func() {
		s.inquiryMu.Lock()
		releaseInflightLocked()
		s.inquiryMu.Unlock()
	}()

	seats, _ := s.ListSeats(ctx, c.Zone)
	assignees := ResolveDecisionAssignees(dec, seats, caseEvs)
	seatID := strings.TrimSpace(targetSeat)
	if seatID == "" && len(assignees) > 0 {
		seatID = assignees[0]
	}
	st, seatExists := seats[seatID]
	if !explicitSessProvided {
		inherited := ""
		for i := len(existing) - 1; i >= 0; i-- {
			prev := existing[i]
			if prev.DecisionID == decisionID && prev.TargetSeat == seatID && strings.TrimSpace(prev.SessionID) != "" {
				inherited = strings.TrimSpace(prev.SessionID)
				break
			}
		}
		if inherited == "" && strings.TrimSpace(c.AssignedSession) != "" && (c.AssignedSeat == "" || c.AssignedSeat == seatID) {
			inherited = strings.TrimSpace(c.AssignedSession)
		}
		if inherited == "" && seatExists && st.Zone == c.Zone {
			inherited = s.preferredCaseSession(ctx, c, st)
		}
		if inherited != "" {
			if norm, nErr := normalizeSeatSessionID(inherited); nErr == nil {
				sessID = norm
			}
		}
	}

	// Build strictly zone-safe context lines.
	var contextLines []string
	if seatExists && st.Zone == c.Zone && strings.TrimSpace(st.Instructions) != "" {
		contextLines = append(contextLines, strings.TrimSpace(st.Instructions))
	}
	contextLines = append(contextLines, fmt.Sprintf("케이스 목표: %s (단계: %s)", c.Goal, c.State))
	if !(c.Zone == zone.Open && dec.Kind == caseflow.KindDeclassify) {
		contextLines = append(contextLines, fmt.Sprintf("안건 요약: %s", dec.Headline))
		if dec.BlockingImpact != "" {
			contextLines = append(contextLines, fmt.Sprintf("보류 시 영향: %s", dec.BlockingImpact))
		}
		for _, evLine := range dec.TriedAndEvidence {
			contextLines = append(contextLines, "확인된 근거: "+evLine)
		}
		for _, opt := range dec.Options {
			contextLines = append(contextLines, fmt.Sprintf("선택지 [%s]: %s → 예상 결과: %s / 위험: %s",
				opt.OptionID, opt.Label, opt.ExpectedOutcome, opt.Risk))
		}
	}
	if seatExists && st.Zone == c.Zone {
		if sessCtx := strings.TrimSpace(s.BuildSeatSessionContext(st.Zone, st.SeatID, sessID)); sessCtx != "" {
			contextLines = append(contextLines, sessCtx)
		}
	}
	var priorDecTurns []string
	for _, prev := range existing {
		prevSess := strings.TrimSpace(prev.SessionID)
		if prevSess == "" {
			prevSess = "default"
		}
		if prev.DecisionID == decisionID && prev.TargetSeat == seatID && prevSess == sessID && prev.Source != "security_alert" {
			priorDecTurns = append(priorDecTurns, fmt.Sprintf("이전 질문: %s\n이전 답변: %s", prev.Question, prev.Answer))
		}
	}
	if len(priorDecTurns) > 0 {
		if len(priorDecTurns) > 5 {
			priorDecTurns = priorDecTurns[len(priorDecTurns)-5:]
		}
		contextLines = append(contextLines, strings.Join(priorDecTurns, "\n\n"))
	}

	inqID := newRandomInquiryID(decisionID)
	var answer, consultErrStr string
	source := "context_brief"
	recordedDelegate := "coordinator"

	// SECURITY INVARIANT:
	//   1. Only invoke a live DelegateAdapter when Seat Zone == Case Zone (never sending secure context to open models).
	//   2. Secure seats execute inside an isolated disposable read-only Git worktree of their assigned repository (`st.RepoID`),
	//      while open seats execute inside an empty non-repository scratch directory under nerv-runtime-<uid>.
	if seatExists && st.Zone == c.Zone && len(s.delegates) > 0 {
		if del, hasDel := s.delegates[st.Delegate]; hasDel {
			if err := s.adoptLegacySessionHome(st, sessID); err != nil {
				return DecisionInquiry{}, err
			}
			inqCellDir, repoLabel, cleanupCell, cellErr := s.preparePersistentSeatSessionWorkspace(ctx, st, sessID, inqID)
			if cellErr == nil {
				defer cleanupCell()
				stagedHostSess, syncBackHostSess := s.StageExistingHarnessSession(ctx, st, sessID, inqCellDir)
				appendingExistingSession := stagedHostSess || s.hasPersistedNativeConsultSession(st, sessID)
				briefText := strings.Join(contextLines, "\n")
				if repoLabel == "" {
					_ = os.WriteFile(filepath.Join(inqCellDir, "brief.txt"), []byte(briefText), 0o600)
				}
				prompt := q
				if appendingExistingSession {
					if !(c.Zone == zone.Open && dec.Kind == caseflow.KindDeclassify) && strings.TrimSpace(dec.Headline) != "" {
						prompt = fmt.Sprintf("[안건: %s]\n%s", dec.Headline, q)
					}
				} else if strings.TrimSpace(briefText) != "" {
					prompt = briefText + "\n\n" + q
				}
				onboardingForTurn, markOnboardingDelivered := s.nervOnboardingForTurn(st, sessID, false)
				if onboardingForTurn != "" {
					prompt = onboardingForTurn + "\n\n" + prompt
				}
				seatEP, epErr := s.resolveSeatEndpoint(st.Zone, st.EndpointProfile)
				var out port.RunOutput
				var cErr error
				if epErr != nil {
					cErr = epErr
				} else {
					out, cErr = del.Consult(ctx, port.ConsultRequest{
						StartDir:                    st.StartDir,
						RunID:                       inqID,
						SeatID:                      st.SeatID,
						SessionID:                   sessID,
						Workdir:                     inqCellDir,
						Zone:                        st.Zone,
						Prompt:                      prompt,
						Endpoint:                    seatEP,
						Model:                       st.Model,
						SkipTreeHashWhenOSSandboxed: repoLabel != "",
					})
				}
				if cErr != nil {
					consultErrStr = cErr.Error()
					if errors.Is(cErr, port.ErrConsultMutatedTree) {
						alertInq := DecisionInquiry{
							InquiryID:  inqID,
							CaseID:     caseID,
							DecisionID: decisionID,
							TargetSeat: seatID,
							SessionID:  sessID,
							Delegate:   st.Delegate,
							Question:   q,
							Answer:     "보안 경보: 읽기 전용 질의 중 작업 디렉터리 변조가 감지되어 응답을 폐기했습니다.",
							Source:     "security_alert",
							Error:      consultErrStr,
							AskedAt:    time.Now().Format(time.RFC3339),
						}
						if alertBytes, mErr := json.Marshal(alertInq); mErr == nil {
							s.inquiryMu.Lock()
							_, _ = s.store.AppendCase(ctx, caseID, ledger.Event{
								Type: ledger.DecisionInquired, CaseID: caseID, Zone: c.Zone,
								Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: alertBytes,
							})
							releaseInflightLocked()
							s.inquiryMu.Unlock()
						}
						return DecisionInquiry{}, fmt.Errorf("%w: %v", port.ErrConsultMutatedTree, cErr)
					}
				} else if strings.TrimSpace(out.Text) != "" {
					if syncBackHostSess != nil {
						syncBackHostSess()
					}
					markOnboardingDelivered()
					answer = strings.TrimSpace(out.Text)
					source = "delegate_consult"
					recordedDelegate = st.Delegate
				}
			}
		}
	}

	if answer == "" {
		var b strings.Builder
		if consultErrStr != "" {
			fmt.Fprintf(&b, "[코디네이터 원장 요약 - 에이전트 런타임 호출 실패] 담당 에이전트(%s) 관련 원장 기록 요약입니다.\n", seatID)
		} else {
			fmt.Fprintf(&b, "[코디네이터 원장 요약 - 에이전트 런타임 미호출] 담당 에이전트(%s) 관련 원장 기록 요약입니다.\n", seatID)
		}
		fmt.Fprintf(&b, "• 안건 및 영향: %s (%s)\n", dec.Headline, dec.BlockingImpact)
		if len(dec.TriedAndEvidence) > 0 {
			fmt.Fprintf(&b, "• 원장 검증 근거: %s\n", strings.Join(dec.TriedAndEvidence, " / "))
		}
		for _, opt := range dec.Options {
			if opt.OptionID == dec.Recommendation {
				fmt.Fprintf(&b, "• 등록된 권장 선택지(%s): 예상 결과 '%s', 잔여 위험 '%s'",
					opt.Label, opt.ExpectedOutcome, opt.Risk)
				break
			}
		}
		answer = b.String()
		source = "context_brief"
		recordedDelegate = "coordinator"
	}

	inq := DecisionInquiry{
		InquiryID:  inqID,
		CaseID:     caseID,
		DecisionID: decisionID,
		TargetSeat: seatID,
		SessionID:  sessID,
		Delegate:   recordedDelegate,
		Question:   q,
		Answer:     answer,
		Source:     source,
		Error:      consultErrStr,
		AskedAt:    time.Now().Format(time.RFC3339),
	}
	payload, err := json.Marshal(inq)
	if err != nil {
		return DecisionInquiry{}, err
	}
	s.inquiryMu.Lock()
	_, appendErr := s.store.AppendCase(ctx, caseID, ledger.Event{
		Type:   ledger.DecisionInquired,
		CaseID: caseID,
		Zone:   c.Zone,
		Actor:  ledger.Actor{Kind: "manager", ID: "web"},
		Data:   payload,
	})
	releaseInflightLocked()
	s.inquiryMu.Unlock()
	if appendErr != nil {
		return DecisionInquiry{}, appendErr
	}
	if seatExists && st.Zone == c.Zone {
		_ = s.appendSeatInquiryRecord(SeatInquiry{
			InquiryID: inq.InquiryID,
			SeatID:    st.SeatID,
			SessionID: sessID,
			Zone:      st.Zone,
			Delegate:  recordedDelegate,
			Question:  q,
			Answer:    answer,
			Source:    source,
			Error:     consultErrStr,
			AskedAt:   inq.AskedAt,
		})
	}
	return inq, nil
}

func newRandomInquiryID(decisionID string) string {
	var buf [4]byte
	if _, err := rand.Read(buf[:]); err == nil {
		return fmt.Sprintf("inq_%s_%s", decisionID, hex.EncodeToString(buf[:]))
	}
	return fmt.Sprintf("inq_%s_%x", decisionID, time.Now().UnixNano())
}
