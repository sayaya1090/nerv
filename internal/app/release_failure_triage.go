package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// ReleaseFailureTriageActionResult captures the follow-up effect executed when an operator
// resolves a release_failure_triage decision card from /inbox.
type ReleaseFailureTriageActionResult struct {
	Action             string `json:"action"`
	ReleaseID          string `json:"release_id"`
	MilestoneID        string `json:"milestone_id"`
	CreatedCaseID      string `json:"created_case_id,omitempty"`
	ExternalRef        string `json:"external_ref,omitempty"`
	VerificationCaseID string `json:"verification_case_id,omitempty"`
	RerunDispatched    bool   `json:"rerun_dispatched,omitempty"`
	Deduplicated       bool   `json:"deduplicated,omitempty"`
}

// ParseReleaseFailureExternalRef parses "release-failure:<releaseID>:<milestoneID>:<shortBinding>".
func ParseReleaseFailureExternalRef(extRef string) (releaseID, milestoneID, shortBinding string, ok bool) {
	rest, matched := strings.CutPrefix(strings.TrimSpace(extRef), "release-failure:")
	if !matched || rest == "" {
		return "", "", "", false
	}
	parts := strings.Split(rest, ":")
	if len(parts) < 3 {
		return "", "", "", false
	}
	shortBinding = strings.TrimSpace(parts[len(parts)-1])
	milestoneID = strings.TrimSpace(parts[len(parts)-2])
	releaseID = strings.TrimSpace(strings.Join(parts[:len(parts)-2], ":"))
	if releaseID == "" || milestoneID == "" || shortBinding == "" {
		return "", "", "", false
	}
	return releaseID, milestoneID, shortBinding, true
}

func shortReleaseBinding(binding string) string {
	b := strings.TrimSpace(binding)
	if len(b) > 12 {
		return b[:12]
	}
	return b
}

// NormalizeReleaseFailureSignature extracts a canonical, job-agnostic failure signature
// from a CI/script failure summary (e.g., "console-smoke (Smoke test demo in Chromium)" and
// "build (Smoke test demo in Chromium)" both normalize to "smoke test demo in chromium").
func NormalizeReleaseFailureSignature(summary string) string {
	var firstLine string
	for _, raw := range strings.Split(summary, "\n") {
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			firstLine = trimmed
			break
		}
	}
	if firstLine == "" {
		return ""
	}
	candidate := firstLine
	if openIdx := strings.LastIndexByte(firstLine, '('); openIdx >= 0 {
		if closeIdx := strings.LastIndexByte(firstLine, ')'); closeIdx > openIdx+1 {
			inner := strings.TrimSpace(firstLine[openIdx+1 : closeIdx])
			// Ignore trivial parentheticals such as timings "(0.01s)" or empty parens "()".
			if len(inner) >= 4 && !strings.HasSuffix(inner, "s") || len(strings.Fields(inner)) >= 2 {
				candidate = inner
			}
		}
	}
	return strings.ToLower(strings.Join(strings.Fields(candidate), " "))
}

func extractCaseFailureSignature(c *caseflow.Case) string {
	if c == nil {
		return ""
	}
	if idx := strings.Index(c.Details, "## 실패 요약\n"); idx >= 0 {
		rest := c.Details[idx+len("## 실패 요약\n"):]
		if end := strings.Index(rest, "\n## "); end >= 0 {
			rest = rest[:end]
		}
		if sig := NormalizeReleaseFailureSignature(rest); sig != "" {
			return sig
		}
	}
	if _, after, ok := strings.Cut(c.Goal, " — "); ok {
		return NormalizeReleaseFailureSignature(after)
	}
	return ""
}

// ParseReleaseFailureTriageRef splits a "<releaseID>:<milestoneID>" RefID into its components.
func ParseReleaseFailureTriageRef(refID string) (releaseID, milestoneID string, ok bool) {
	refID = strings.TrimSpace(refID)
	idx := strings.IndexByte(refID, ':')
	if idx <= 0 || idx >= len(refID)-1 {
		return "", "", false
	}
	releaseID = strings.TrimSpace(refID[:idx])
	milestoneID = strings.TrimSpace(refID[idx+1:])
	if releaseID == "" || milestoneID == "" {
		return "", "", false
	}
	return releaseID, milestoneID, true
}

func releaseCandidateBinding(rel delivery.Release) string {
	b := strings.TrimSpace(rel.Deployment.CandidateBindingHash())
	if b == "" {
		b = strings.TrimSpace(rel.Deployment.CandidateSHA)
	}
	return b
}

// Match the actual diagnostic, not the shell command echoed by Actions.
var tagConflictLine = regexp.MustCompile(`(?m)^Tag (\S+) already exists at ([0-9a-fA-F]{40}) \(expected ([0-9a-fA-F]{40})\)\r?$`)

const tagConflictHint = "이미 사용된 릴리즈 태그입니다. 원격 태그와 후보를 대조하고 기존 태그를 보존한 채 새 버전을 계획하세요."

// ClassifyReleaseFailureHint performs a lightweight pattern check on failure summary/log
// to help operators distinguish likely runner/infrastructure flakes from code/test regressions.
func ClassifyReleaseFailureHint(summary, failureLog string) (hint string, likelyFlake bool) {
	if match := tagConflictLine.FindStringSubmatch(failureLog); match != nil && !strings.EqualFold(match[2], match[3]) {
		return tagConflictHint, false
	}
	hay := strings.ToLower(summary + "\n" + failureLog)
	flakeTokens := []string{
		"signal: segmentation fault",
		"threadsanitizer: check failed",
		"tsan_rtl.cpp",
		"econnreset",
		"etimedout",
		"connection reset by peer",
		"502 bad gateway",
		"503 service unavailable",
		"rate limit exceeded",
		"runner has received a shutdown signal",
		"lost communication with the server",
		"tls handshake timeout",
	}
	for _, tok := range flakeTokens {
		if strings.Contains(hay, tok) {
			return "플레이크/인프라 일시 오류 의심 (재실행 권장)", true
		}
	}
	return "코드·테스트 실패 의심 (수정 케이스 생성 권장)", false
}

func tailRunes(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if maxRunes <= 0 || len(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	// Preserve the Go test name and assertion through both card and case truncation.
	if i := strings.Index(s, "--- FAIL:"); i >= 0 {
		failure := []rune(s[i:])
		if len(failure) <= maxRunes {
			return string(failure)
		}
		return string(failure[:maxRunes/2]) + "\n…(생략)…\n" + string(r[len(r)-maxRunes/2:])
	}
	return "…(생략)…\n" + strings.TrimSpace(string(r[len(r)-maxRunes:]))
}

// AutoRequestReleaseFailureTriage inspects releaseID for failed CI/script milestones and
// idempotently queues a release_failure_triage card on the secure global ledger for each
// (release_id, milestone_id, candidate_binding) tuple that has not been triaged yet.
func (s *Service) AutoRequestReleaseFailureTriage(ctx context.Context, releaseID string, ciReport *delivery.ReleaseCIReport) (int, error) {
	s.triageMu.Lock()
	defer s.triageMu.Unlock()
	for attempt := 0; ; attempt++ {
		n, err := s.requestFailureTriage(ctx, releaseID, ciReport)
		if attempt >= 2 || !errors.Is(err, port.ErrLedgerSeqConflict) {
			return n, err
		}
	}
}

func (s *Service) requestFailureTriage(ctx context.Context, releaseID string, ciReport *delivery.ReleaseCIReport) (int, error) {
	cleanID := strings.TrimSpace(releaseID)
	if cleanID == "" {
		return 0, nil
	}
	snap, err := s.loadReleaseGlobalSnapshot(ctx)
	if err != nil {
		return 0, err
	}
	rel, ok := snap.releases[cleanID]
	if !ok || !rel.State.CanUpdateMilestones() || rel.Zone != zone.Secure || s.GetReleaseArchive(rel.ReleaseID, zone.Secure, rel.Zone).Archived {
		return 0, nil
	}
	candBinding := releaseCandidateBinding(rel)
	if candBinding == "" {
		return 0, nil
	}
	checkRel := rel
	if ciReport != nil {
		checkRel.TestSchedule = slices.Clone(rel.TestSchedule)
		checkRel.ProjectCIMilestones(ciReport)
	}

	globalDecs, resolved := snap.globalDecs, snap.resolved
	var batch []ledger.Event
	for i, m := range checkRel.TestSchedule {
		// Interrupted verification already has a case and a recovery decision.
		// A missing run owner is not evidence of a candidate defect.
		if m.Status != delivery.MilestoneFailed || m.VerificationRecovery != "" || m.IndependentDeployment() && m.DefectRef == "" {
			continue
		}
		msID := strings.TrimSpace(m.MilestoneID)
		if msID == "" {
			continue
		}
		refID := rel.ReleaseID + ":" + msID
		scope := verificationScope(rel, rel.TestSchedule[i])
		agent := slices.Contains(milestoneModes(m), delivery.MilestoneModeAgentAuto)
		canRerun := agent || strings.TrimSpace(m.Script) != "" || m.Workflow != "" && m.Trigger == delivery.TriggerDispatch
		alreadyIssued := false
		for _, d := range globalDecs {
			if d.Kind == caseflow.KindReleaseFailureTriage && d.RefID == refID && strings.TrimSpace(d.TargetSHA256) == candBinding {
				priorScope := extractEvidenceField(d.TriedAndEvidence, "rerun_scope:")
				legacy := !d.Resolved && hasDecisionOption(d, "rerun_milestone") && priorScope == ""
				if legacy || agent && (!d.Resolved || d.SelectedOption == "rerun_milestone") && priorScope != scope {
					continue
				}
				alreadyIssued = true
				break
			}
		}
		if !alreadyIssued && !agent {
			for _, vd := range resolved {
				if vd.Kind == string(caseflow.KindReleaseFailureTriage) && vd.RefID == refID && strings.TrimSpace(vd.TargetSHA) == candBinding {
					alreadyIssued = true
					break
				}
			}
		}
		if alreadyIssued {
			continue
		}

		decID := fmt.Sprintf("dec_relfail_%s_%s", rel.ReleaseID, msID)
		_, usedGlobal := globalDecs[decID]
		_, usedResolved := resolved[decID]
		if usedGlobal || usedResolved {
			decID += "_" + scope[:24]
		}

		hint, likelyFlake := ClassifyReleaseFailureHint(m.FailureSummary, m.FailureLog)
		evLines := []string{
			fmt.Sprintf("target_release: %s", rel.ReleaseID),
			"rerun_scope: " + scope,
			fmt.Sprintf("milestone_id: %s", msID),
		}
		if m.DefectRef != "" {
			evLines = append(evLines, "defect_ref: "+m.DefectRef)
		}
		if strings.TrimSpace(m.StageID) != "" {
			evLines = append(evLines, fmt.Sprintf("stage_id: %s", strings.TrimSpace(m.StageID)))
		}
		if sha := strings.TrimSpace(rel.Deployment.CandidateSHA); sha != "" {
			evLines = append(evLines, "candidate_sha: "+sha)
		}
		if strings.HasPrefix(candBinding, "cand:") {
			evLines = append(evLines, "candidate_binding: "+candBinding)
		}
		if wf := strings.TrimSpace(m.Workflow); wf != "" {
			evLines = append(evLines, "workflow: "+wf)
		}
		if sc := strings.TrimSpace(m.Script); sc != "" {
			evLines = append(evLines, "script: "+sc)
		}
		if uri := strings.TrimSpace(m.ArtifactURI); uri != "" {
			evLines = append(evLines, "artifact_uri: "+uri)
		}
		evLines = append(evLines, "failure_hint: "+hint)
		if sum := strings.TrimSpace(m.FailureSummary); sum != "" {
			evLines = append(evLines, "failure_summary: "+sum)
		}
		if logTail := tailRunes(m.FailureLog, 2400); logTail != "" {
			evLines = append(evLines, "failure_log:\n"+logTail)
		}

		rec := "create_fix_case"
		fixLabel := "(권장) 수정 케이스 자동 생성 및 에이전트 실행"
		rerunLabel := "실패 마일스톤(CI/스크립트) 재실행"
		if agent {
			rerunLabel = "실패한 에이전트 검증 재실행"
		}
		if likelyFlake && canRerun {
			rec = "rerun_milestone"
			fixLabel = "수정 케이스 자동 생성 및 에이전트 실행"
			rerunLabel = "(권장) " + rerunLabel
		}

		verLabel := strings.TrimSpace(rel.Version)
		if verLabel == "" {
			verLabel = rel.ReleaseID
		}
		dec := caseflow.DecisionItem{
			DecisionID:       decID,
			Zone:             zone.Secure,
			RefID:            refID,
			TargetSHA256:     candBinding,
			CaseID:           "",
			Kind:             caseflow.KindReleaseFailureTriage,
			RiskTier:         caseflow.DefaultRiskTier(caseflow.KindReleaseFailureTriage),
			BlockingCase:     false,
			Headline:         fmt.Sprintf("릴리즈 %s (%s) 마일스톤 %s 실패 대응", verLabel, rel.ReleaseID, msID),
			BlockingImpact:   fmt.Sprintf("마일스톤 %s 실패로 릴리즈 승격이 중단됨 (%s)", msID, hint),
			TriedAndEvidence: evLines,
			Options: []caseflow.DecisionOption{
				{
					OptionID:        "create_fix_case",
					Label:           fixLabel,
					ExpectedOutcome: "실패 로그·릴리즈 컨텍스트를 담은 수정 케이스를 자동 생성하고 에이전트 해결을 시작합니다.",
					Risk:            "수정 PR 생성 및 새 후보 SHA 재검증 필요",
				},
				{
					OptionID:        "rerun_milestone",
					Label:           rerunLabel,
					ExpectedOutcome: "해당 CI 워크플로 또는 테스트 스크립트를 강제 재실행하고 상태를 재추적합니다.",
					Risk:            "코드 결함인 경우 동일하게 다시 실패할 수 있음",
				},
				{
					OptionID:        "dismiss",
					Label:           "직접 확인 / 무시",
					ExpectedOutcome: "별도 자동 조치 없이 대응 카드를 종료합니다.",
					Risk:            "수동 조치 또는 마일스톤 면제 전까지 릴리즈 차단 유지",
				},
			},
			ApproveOptions: []string{"create_fix_case", "rerun_milestone"},
			SystemActions:  []string{"defer"},
			Recommendation: rec,
		}
		if hint == tagConflictHint {
			dec.Recommendation = "dismiss"
			dec.ApproveOptions = nil
			dec.Options[2].Label = "태그 충돌 직접 확인"
			dec.Options[2].ExpectedOutcome = "태그와 실패 상태를 유지하고 대응 카드만 종료합니다."
			dec.Options[2].Risk = "동일 버전의 태그 충돌이 해소되기 전까지 승격이 차단됩니다."
			dec.Options = dec.Options[2:]
		} else if !canRerun {
			dec.Options = slices.Delete(dec.Options, 1, 2)
			dec.ApproveOptions = dec.ApproveOptions[:1]
		} else if agent {
			dec.Options[1].ExpectedOutcome = "현재 후보와 담당 권한을 확인한 뒤 이 항목만 새 검증 케이스로 요청합니다. 실제 시작 여부는 검증 실행 기록에서 확인합니다."
		}
		raw, mErr := json.Marshal(dec)
		if mErr != nil {
			return 0, mErr
		}
		batch = append(batch, ledger.Event{
			Type:  ledger.DecisionRequested,
			Zone:  zone.Secure,
			Actor: ledger.Actor{Kind: "system", ID: "release_ci"},
			Data:  raw,
		})
		globalDecs[decID] = dec
	}
	if len(batch) > 0 {
		if err := s.appendGlobalIfSeq(ctx, zone.Secure, snap.seqByZone[zone.Secure], batch...); err != nil {
			return 0, err
		}
		s.notifyRuntimeChange(zone.Secure)
	}
	return len(batch), nil
}

// IsReleaseFailureTriageStale reports whether a pending release_failure_triage card is
// obsolete because the release is missing/archived/finalized, its candidate changed, or
// the referenced milestone has already recovered (passed/waived).
func (s *Service) IsReleaseFailureTriageStale(card caseflow.DecisionItem, rels map[string]delivery.Release, ciReport *delivery.ReleaseCIReport) bool {
	if card.Kind != caseflow.KindReleaseFailureTriage {
		return false
	}
	releaseID, milestoneID, ok := ParseReleaseFailureTriageRef(card.RefID)
	if !ok {
		return true
	}
	rel, exists := rels[releaseID]
	if !exists || !rel.State.CanUpdateMilestones() || s.GetReleaseArchive(rel.ReleaseID, zone.Secure, rel.Zone).Archived {
		return true
	}
	candBinding := releaseCandidateBinding(rel)
	if candBinding != "" && strings.TrimSpace(card.TargetSHA256) != "" && candBinding != strings.TrimSpace(card.TargetSHA256) {
		return true
	}
	checkRel := rel
	if ciReport != nil {
		checkRel.TestSchedule = slices.Clone(rel.TestSchedule)
		checkRel.ProjectCIMilestones(ciReport)
	}
	for i, m := range checkRel.TestSchedule {
		if m.MilestoneID == milestoneID {
			// Replace legacy cards without a target binding. Changes to the
			// included fix cases do not dismiss a CI or script failure.
			scope := extractEvidenceField(card.TriedAndEvidence, "rerun_scope:")
			if hasDecisionOption(card, "rerun_milestone") && scope == "" {
				return true
			}
			if slices.Contains(milestoneModes(m), delivery.MilestoneModeAgentAuto) && (m.Status != delivery.MilestoneFailed || scope != verificationScope(rel, rel.TestSchedule[i])) {
				return true
			}
			return m.VerificationRecovery != "" || m.Status == delivery.MilestoneBlocked || m.IndependentDeployment() && m.DefectRef == "" || m.Status == delivery.MilestonePassed || m.Status == delivery.MilestoneWaived
		}
	}
	return true
}

func extractEvidenceField(lines []string, prefix string) string {
	for _, line := range lines {
		if rest, ok := strings.CutPrefix(line, prefix); ok {
			return strings.TrimSpace(rest)
		}
	}
	return ""
}

// ExecuteReleaseFailureTriageAction performs the concrete follow-up action selected by
// an operator on a release_failure_triage card (creating a fix case, rerunning the failed
// milestone, or dismissing).
func (s *Service) ExecuteReleaseFailureTriageAction(ctx context.Context, card caseflow.DecisionItem, option string) (ReleaseFailureTriageActionResult, error) {
	releaseID, milestoneID, ok := ParseReleaseFailureTriageRef(card.RefID)
	if !ok {
		return ReleaseFailureTriageActionResult{}, fmt.Errorf("invalid release_failure_triage ref_id %q", card.RefID)
	}
	res := ReleaseFailureTriageActionResult{
		Action:      strings.TrimSpace(option),
		ReleaseID:   releaseID,
		MilestoneID: milestoneID,
	}
	if res.Action == "dismiss" || res.Action == "defer" {
		return res, nil
	}

	if res.Action == "create_fix_case" {
		s.triageMu.Lock()
		defer s.triageMu.Unlock()
	}
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return res, err
	}
	rel, exists := rels[releaseID]
	if !exists {
		return res, fmt.Errorf("release %q not found", releaseID)
	}

	switch res.Action {
	case "create_fix_case":
		for _, m := range rel.TestSchedule {
			if m.MilestoneID == milestoneID && (m.VerificationRecovery != "" || m.Status == delivery.MilestoneBlocked || m.Mode == delivery.MilestoneModeAgentAuto && (m.Status != delivery.MilestoneFailed || m.IndependentDeployment() && m.DefectRef == "")) {
				return res, fmt.Errorf("%w: %s 검증 재개 결정을 확인하세요", ErrInvalidReleaseState, m.VerificationCaseID)
			}
		}
		binding := strings.TrimSpace(card.TargetSHA256)
		if binding != "" && binding != releaseCandidateBinding(rel) {
			return res, ErrInvalidReleaseState
		}
		if binding == "" {
			binding = releaseCandidateBinding(rel)
		}
		shortBinding := shortReleaseBinding(binding)
		extRef := fmt.Sprintf("release-failure:%s:%s:%s", releaseID, milestoneID, shortBinding)
		res.ExternalRef = extRef

		var ms delivery.TestMilestone
		for _, m := range rel.TestSchedule {
			if m.MilestoneID == milestoneID {
				ms = m
				break
			}
		}
		if ms.MilestoneID == "" {
			return res, ErrInvalidReleaseState
		}
		summary := strings.TrimSpace(ms.FailureSummary)
		if summary == "" {
			summary = ms.DefectRef
		}
		if summary == "" {
			summary = extractEvidenceField(card.TriedAndEvidence, "failure_summary:")
		}
		failureLog := strings.TrimSpace(ms.FailureLog)
		if failureLog == "" {
			failureLog = extractEvidenceField(card.TriedAndEvidence, "failure_log:")
		}
		artifactURI := strings.TrimSpace(ms.ArtifactURI)
		if artifactURI == "" {
			artifactURI = extractEvidenceField(card.TriedAndEvidence, "artifact_uri:")
		}
		if hint, _ := ClassifyReleaseFailureHint(summary, failureLog); hint == tagConflictHint {
			return res, ErrPublishedRelease
		}
		if err := s.requireUnusedVersion(ctx, rel); err != nil {
			return res, err
		}
		failSig := NormalizeReleaseFailureSignature(summary)

		// A candidate identifies an observation, not the underlying defect.
		ids, err := s.store.ListCases(ctx)
		if err != nil {
			return res, err
		}
		var match *caseflow.Case
		for _, cid := range ids {
			c, err := s.LoadCase(ctx, cid)
			if err != nil {
				return res, err
			}
			if !releaseFixFor(c, rel) || c.State == caseflow.Closed || c.Aborted || s.GetCaseArchive(cid, zone.Secure, c.Zone).Archived {
				continue
			}
			_, oldMS, _, _ := ParseReleaseFailureExternalRef(c.ExternalRef)
			exact := c.ExternalRef == extRef
			if !exact && (c.State == caseflow.Verified || failSig == "" || (oldMS == milestoneID && failureLog == "" && ms.DefectRef == "")) {
				continue
			}
			if extractCaseFailureSignature(c) != failSig || !sameFailureLog(c.Details, failureLog) {
				continue
			}
			if exact && (artifactURI == "" || strings.Contains(c.Details, "- **Artifact / Run URL**: "+artifactURI+"\n")) {
				res.CreatedCaseID = cid
				return res, nil
			}
			if !exact && oldMS == milestoneID && ms.StageID != "" && !strings.Contains(c.Details, "- **Stage**: `"+ms.StageID+"`") {
				continue
			}
			if match == nil || exact || oldMS == milestoneID {
				match = c
			}
			if exact {
				break
			}
		}
		if match != nil {
			if err := s.linkDuplicateReleaseFailureToCase(ctx, match, releaseID, milestoneID, ms.StageID, ms.Workflow, artifactURI, rel.Deployment.CandidateSHA, failSig, summary); err != nil {
				return res, err
			}
			res.CreatedCaseID, res.Deduplicated = match.ID, true
			return res, nil
		}
		verLabel := strings.TrimSpace(rel.Version)
		if verLabel == "" {
			verLabel = releaseID
		}
		goal := fmt.Sprintf("[릴리즈 %s] 마일스톤 %s 실패 수정", verLabel, milestoneID)
		if summary != "" {
			firstLine := strings.TrimSpace(strings.Split(summary, "\n")[0])
			if firstLine != "" {
				goal = compactOneLineTitle(fmt.Sprintf("%s — %s", goal, firstLine), 120)
			}
		}

		var details strings.Builder
		fmt.Fprintf(&details, "## 릴리즈 실패 정보\n")
		fmt.Fprintf(&details, "- **Release ID**: `%s`\n", releaseID)
		if ver := strings.TrimSpace(rel.Version); ver != "" {
			fmt.Fprintf(&details, "- **Version**: `%s`\n", ver)
		}
		if st := strings.TrimSpace(ms.StageID); st != "" {
			fmt.Fprintf(&details, "- **Stage**: `%s`\n", st)
		}
		fmt.Fprintf(&details, "- **Milestone**: `%s`\n", milestoneID)
		if sha := strings.TrimSpace(rel.Deployment.CandidateSHA); sha != "" {
			fmt.Fprintf(&details, "- **Candidate SHA**: `%s`\n", sha)
		}
		if wf := strings.TrimSpace(ms.Workflow); wf != "" {
			fmt.Fprintf(&details, "- **Workflow**: `%s`\n", wf)
		}
		if sc := strings.TrimSpace(ms.Script); sc != "" {
			fmt.Fprintf(&details, "- **Script**: `%s`\n", sc)
		}
		if artifactURI != "" {
			fmt.Fprintf(&details, "- **Artifact / Run URL**: %s\n", artifactURI)
		}
		if summary != "" {
			fmt.Fprintf(&details, "\n## 실패 요약\n%s\n", summary)
		}
		if failureLog != "" {
			fmt.Fprintf(&details, "\n## 실패 로그 발췌\n```text\n%s\n```\n", tailRunes(failureLog, 4000))
		}
		fmt.Fprintf(&details, "\n## 요청 사항\n위 릴리즈 마일스톤 실패 원인을 분석하고 수정한 뒤 관련 테스트를 검증해 PR을 준비하세요.\n")

		targetZone := rel.Zone
		if targetZone == "" {
			targetZone = zone.Secure
		}
		opts := OpenCaseOptions{
			AutoGenerateID:    true,
			WorkspaceID:       rel.WorkspaceID,
			Zone:              targetZone,
			Goal:              goal,
			Details:           details.String(),
			ExternalRef:       extRef,
			TargetReleaseID:   releaseID,
			AutoMergeOnVerify: true,
			MaxMinutes:        60,
			MaxCostUSD:        5.0,
		}
		if rel.WorkspaceID != "" && rel.ProjectID != "" && targetZone == zone.Secure {
			if ws, ok := s.Workspace(rel.WorkspaceID); ok && ws.Projects[rel.ProjectID].ID != "" {
				opts.ProjectID = rel.ProjectID
			}
		}
		opened, oErr := s.OpenCaseWithOptions(ctx, opts)
		// The case stream can be committed before the plan append fails.
		if opened != nil {
			res.CreatedCaseID = opened.ID
		}
		return res, oErr

	case "rerun_milestone":
		return s.rerunFailedMilestone(ctx, card, res)

	default:
		return res, fmt.Errorf("unsupported release_failure_triage option %q", option)
	}
}

func formatLinkedReleaseFailureLine(milestoneID, workflow, artifactURI, sha string) string {
	var parts []string
	if sha != "" {
		parts = append(parts, "`"+sha+"`")
	}
	if wf := strings.TrimSpace(workflow); wf != "" {
		parts = append(parts, "`"+wf+"`")
	}
	if uri := strings.TrimSpace(artifactURI); uri != "" {
		parts = append(parts, uri)
	}
	if len(parts) == 0 {
		return fmt.Sprintf("- `%s`", strings.TrimSpace(milestoneID))
	}
	return fmt.Sprintf("- `%s` (%s)", strings.TrimSpace(milestoneID), strings.Join(parts, " · "))
}

func (s *Service) linkDuplicateReleaseFailureToCase(ctx context.Context, existing *caseflow.Case, releaseID, milestoneID, stageID, workflow, artifactURI, binding, failureSig, summary string) error {
	if existing == nil || strings.TrimSpace(existing.ID) == "" {
		return nil
	}
	current, events, err := s.LoadCaseWithEvents(ctx, existing.ID)
	if err != nil {
		return err
	}
	if current == nil || len(events) == 0 || current.State == caseflow.Closed || current.Aborted || s.GetCaseArchive(current.ID, zone.Secure, current.Zone).Archived {
		return ErrInvalidReleaseState
	}
	line := formatLinkedReleaseFailureLine(milestoneID, workflow, artifactURI, binding)
	if strings.Contains(current.Details, line) {
		return nil
	}
	raw, err := json.Marshal(map[string]any{
		"kind":              "release_failure_linked",
		"release_id":        strings.TrimSpace(releaseID),
		"milestone_id":      strings.TrimSpace(milestoneID),
		"stage_id":          strings.TrimSpace(stageID),
		"workflow":          strings.TrimSpace(workflow),
		"artifact_uri":      strings.TrimSpace(artifactURI),
		"candidate_sha":     strings.TrimSpace(binding),
		"failure_signature": strings.TrimSpace(failureSig),
		"summary":           strings.TrimSpace(summary),
	})
	if err != nil {
		return err
	}
	err = s.appendCaseIfSeq(ctx, existing.ID, events[len(events)-1].Seq, ledger.Event{
		Type:   ledger.EvidenceRecorded,
		Zone:   existing.Zone,
		CaseID: existing.ID,
		Actor:  ledger.Actor{Kind: "system", ID: "release_ci"},
		Data:   raw,
	})
	if err == nil {
		s.notifyRuntimeChange(existing.Zone)
	}
	return err
}

// Compare the recorded diagnostic as well as the job name. Ignore Go test
// durations and unrelated passing packages when a failure is identifiable.
func sameFailureLog(details, current string) bool {
	_, old, _ := strings.Cut(details, "## 실패 로그 발췌\n```text\n")
	old, _, _ = strings.Cut(old, "\n```")
	key := func(log string) string {
		var failures []string
		lines := strings.Split(strings.TrimSpace(log), "\n")
		for i, line := range lines {
			if name, ok := strings.CutPrefix(strings.TrimSpace(line), "--- FAIL: "); ok {
				test, _, _ := strings.Cut(name, " (")
				if i+1 < len(lines) {
					test += " " + strings.TrimSpace(lines[i+1])
				}
				failures = append(failures, test)
			}
		}
		if len(failures) > 0 {
			return strings.Join(failures, "\n")
		}
		return strings.TrimSpace(log)
	}
	return key(old) == key(tailRunes(current, 4000))
}
