package app

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
)

const (
	separateDefect  = "separate_defect"
	priorityDefect  = "prioritize_defect"
	structureReview = "담당 컴패니언은 원인과 영향 범위, 단기 대처와 구조적 해법의 비용·위험·재발 가능성 및 검증 방법을 비교해 제안하세요. 원인 미확정 시 확인 계획을 먼저 기록하세요."
)

var defectSHA = regexp.MustCompile(`(?i)\b[0-9a-f]{7,40}\b`)

// Normalize only evidence labels. Never use this for path authorization.
var referenceCopy = regexp.MustCompile(`(^|[[:space:],])(?:\./)?dist/[A-Za-z0-9_-]+/(base|ref)/\.github\b`)
var defectNoise = regexp.MustCompile(`\bCASE-[A-Za-z0-9-]+\b|:[0-9]+(:[0-9]+)?:`)

func symptom(v string) string {
	v = referenceCopy.ReplaceAllString(v, "${1}dist/<reference>/.github")
	return strings.Join(strings.Fields(defectSHA.ReplaceAllString(defectNoise.ReplaceAllString(v, " "), "@sha")), " ")
}
func pathSet(v string) string {
	v = referenceCopy.ReplaceAllString(v, "${1}dist/<reference>/.github")
	paths := strings.FieldsFunc(v, func(r rune) bool { return r == ' ' || r == ',' || r == ';' })
	for i, p := range paths {
		paths[i] = strings.TrimPrefix(p, "./")
	}
	slices.Sort(paths)
	return strings.Join(slices.Compact(paths), " ")
}
func commonCandidate(a, b string) bool {
	for _, x := range defectSHA.FindAllString(strings.ToLower(a), -1) {
		for _, y := range defectSHA.FindAllString(strings.ToLower(b), -1) {
			if strings.HasPrefix(x, y) || strings.HasPrefix(y, x) {
				return true
			}
		}
	}
	return false
}
func approvedFinding(d caseflow.DecisionItem) bool {
	return d.Resolved && (d.SelectedOption == acceptDefect || d.SelectedOption == priorityDefect || d.SelectedOption == separateDefect)
}
func (d defectExpansion) observations() string {
	r := d.Request
	if r.Reproduction == "" {
		return ""
	}
	return fmt.Sprintf("\n재현 %s\n기대 %s\n실제 %s\n후보 대조 %s\n선택 근거 %s\n영향 %s\n%s\n%s", r.Reproduction, r.Expected, r.Actual, r.Comparison, r.Reason, r.Impact, r.Group, structureReview)
}

// Only recommend a single, corroborated fix. A shared name or symptom
// without a common candidate is a review hint, never an assignment.
func (s *Service) groupFinding(rows []DashboardRow, c *caseflow.Case, d *caseflow.DefectRequest, blocking bool) string {
	byID := map[string]*caseflow.Case{}
	for _, row := range rows {
		if row.Case.Zone == c.Zone && row.Case.WorkspaceID == c.WorkspaceID {
			byID[row.Case.ID] = row.Case
		}
	}
	candidates := map[string]caseflow.DecisionItem{}
	var affected, review []string
	blocked := 0
	for _, o := range byID {
		hit, block := false, false
		for _, old := range o.Decisions {
			v := old.Defect
			if v == nil || v.Class != "existing" || v.Workspace != c.WorkspaceID || old.Zone != c.Zone || old.Resolved && !approvedFinding(old) || v.Target == c.ID {
				continue
			}
			if pathSet(v.Paths) != pathSet(d.Paths) || symptom(v.Actual) != symptom(d.Actual) {
				continue
			}
			if symptom(v.Checks) != symptom(d.Checks) || symptom(v.Expected) != symptom(d.Expected) || symptom(v.Reproduction) != symptom(d.Reproduction) || !commonCandidate(v.Comparison, d.Comparison) {
				review = append(review, o.ID)
				continue
			}
			hit = true
			target := byID[v.Target]
			if target != nil && (target.State == caseflow.Verified || target.State == caseflow.Closed) {
				continue
			}
			block = block || old.BlockingCase
			if o.ID == c.ID || v.Target == o.ID || !v.Create && !approvedFinding(old) || o.Aborted || s.GetCaseArchive(o.ID, o.Zone, o.Zone).Archived {
				continue
			}
			if target != nil && !s.defectEligible(target, c) || target == nil && old.Resolved {
				continue
			}
			if prev, ok := candidates[v.Target]; !ok || old.DecisionID < prev.DecisionID {
				candidates[v.Target] = old
			}
		}
		if hit {
			affected = append(affected, o.ID)
			if block && o.ID != c.ID {
				blocked++
			}
		}
	}
	if blocking {
		blocked++
	}
	if len(affected) == 0 && len(review) == 0 {
		return ""
	}
	slices.Sort(affected)
	slices.Sort(review)
	d.Group = fmt.Sprintf("공통 장애 검토 · 차단 %d건 · 관련 %s · 불확실 일치(별도 검토) %s", blocked, strings.Join(affected, ", "), strings.Join(slices.Compact(review), ", "))
	if !d.Create || len(candidates) != 1 {
		return ""
	}
	for id, origin := range candidates {
		d.SeparateID, d.SeparateBudget = d.Target, d.Snapshot
		d.RelatedSource, d.RelatedDecision = origin.CaseID, origin.DecisionID
		d.Target, d.Create, d.Snapshot = id, false, ""
		if t := byID[id]; t != nil {
			d.Snapshot = defectSnapshot(t)
		}
	}
	if d.Snapshot != "" {
		return "기존 공통 장애 수정 건 재사용"
	}
	return "공통 장애 수정 재사용 (최초 생성 승인 후 연결)"
}
