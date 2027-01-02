package app

import (
	"context"
	"crypto/rand"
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
)

var ErrSplitChanged = errors.New("case split criteria changed; reject and review a fresh proposal")

func (s *Service) withSplitLock(fn func() error) error {
	s.splitMu.Lock()
	defer s.splitMu.Unlock()
	if s.stateRoot == "" {
		return fn()
	}
	return withExclusiveFileLock(filepath.Join(s.stateRoot, "splits.lock"), fn)
}

func splitHash(v any) string { b, _ := json.Marshal(v); return sha256Hex(b) }

// The first issue record is immutable. Later tracker edits can invalidate a
// review but cannot discard a requirement from its original inventory.
func (s *Service) splitBaseline(ctx context.Context, c *caseflow.Case) (*caseflow.CaseSplit, error) {
	if c.Split != nil || c.Aborted || c.State == caseflow.Closed || c.State == caseflow.Verified || c.VerificationTarget != nil || c.ParentCase != "" || c.RemoteHandoff != nil || c.BackMerge != nil || s.GetCaseArchive(c.ID, c.Zone, c.Zone).Archived {
		return nil, errors.New("case unavailable for split")
	}
	r, err := s.caseRelease(ctx, c)
	if err != nil {
		return nil, err
	}
	if r.ReleaseID != c.TargetReleaseID || r.ReleaseID != "" && !slices.Contains(r.IncludedCases, c.ID) {
		return nil, errors.New("release membership mismatch")
	}
	x := &caseflow.CaseSplit{Checks: map[string]caseflow.SplitCheck{}}
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v != "" && !slices.Contains(x.Original, v) {
			x.Original = append(x.Original, v)
		}
	}
	addText := func(text string) {
		var tasks, prose []string
		for _, line := range strings.Split(text, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			prose = append(prose, line)
			if m := mdChecklistLineRe.FindStringSubmatch(line); m != nil {
				tasks = append(tasks, m[2])
			}
		}
		if len(tasks) > 0 {
			prose = tasks
		}
		for _, v := range prose {
			add(v)
		}
	}
	issues, err := s.ListIssues(ctx, c.Zone)
	if err != nil {
		return nil, err
	}
	src, err := splitOrigin(issues, c)
	if err != nil {
		return nil, err
	}
	x.SourceRef, x.Connector, x.Workspace, x.Project = src.ExternalRef, src.SourceConnector, c.WorkspaceID, c.ProjectID
	active := map[string]string{}
	var ids []string
	for id, i := range issues {
		if i.ActiveCaseID != c.ID {
			continue
		}
		if i.Zone != c.Zone || i.WorkspaceID != "" && i.WorkspaceID != c.WorkspaceID {
			return nil, ErrDependencyScope
		}
		active[id] = splitHash([]string{i.Title, i.Body, i.ExternalRef, i.SourceConnector})
		ids = append(ids, id)
	}
	slices.Sort(ids)
	addText(c.Details)
	for _, id := range ids {
		i := issues[id]
		addText(i.OriginalBody)
		addText(i.Body)
	}
	steps, err := s.completionPlan(c)
	if err != nil {
		return nil, err
	}
	for _, st := range steps {
		if st.RemovedAt == "" && st.Phase != "post_merge" {
			add(st.Title)
			check := caseflow.SplitCheck{Completion: st.Completion, Phase: st.Phase, VerificationKind: st.VerificationKind}
			if old, ok := x.Checks[st.Title]; ok && old != check {
				return nil, errors.New("ambiguous checks for " + st.Title)
			}
			x.Checks[st.Title] = check
		}
	}
	if len(x.Original) == 0 {
		add(c.Goal)
	}
	x.PlanVersion = criterionHash(steps, "case_solve", "")
	x.Version = splitHash([]any{c.ID, c.Goal, c.Details, c.AssignedSeat, c.WorkspaceID, c.ProjectID, c.TargetReleaseID, c.TargetBranch, c.AutoMergeOnVerify, c.Split, x.Original, active, x.PlanVersion})
	return x, nil
}

func validatePartition(x *caseflow.CaseSplit) error {
	if strings.TrimSpace(x.Reason) == "" || len(x.Parts) < 2 || len(x.Parts) > 32 {
		return errors.New("reason and 2 to 32 parts required")
	}
	left := map[string]bool{}
	for _, v := range x.Original {
		left[v] = true
	}
	for _, p := range x.Parts {
		if len(p.Criteria) == 0 || strings.TrimSpace(p.Goal) == "" || strings.TrimSpace(p.Reuse) == "" || p.Seat == "" {
			return fmt.Errorf("%s: goal, criteria, seat and reuse required", p.CaseID)
		}
		for _, v := range p.Criteria {
			if !left[v] {
				return fmt.Errorf("duplicate or unknown criterion: %s", v)
			}
			delete(left, v)
		}
	}
	for _, v := range x.Original {
		if left[v] {
			return fmt.Errorf("unassigned criterion: %s", v)
		}
	}
	return nil
}

func (s *Service) validateSplit(ctx context.Context, c *caseflow.Case, x *caseflow.CaseSplit) error {
	if err := validatePartition(x); err != nil {
		return err
	}
	if x.Parts[0].CaseID != c.ID || x.Parts[0].Seat != c.AssignedSeat || x.Parts[0].ReleaseID != c.TargetReleaseID {
		return errors.New("source assignment must be preserved")
	}
	ws, ok := s.Workspace(c.WorkspaceID)
	if !ok {
		return ErrDependencyScope
	}
	seats, err := s.ListSeats(ctx, c.Zone)
	if err != nil {
		return err
	}
	l, err := s.dependencyLog(ctx, c.Zone)
	if err != nil {
		return err
	}
	manual, _ := l.scope(c.WorkspaceID)
	edges := s.projectDependencies(ctx, l, c.Zone, c.WorkspaceID, manual).all
	if x.SourceRef != "" {
		if x.Connector == "" || c.Zone != zone.Secure || !slices.Contains(ws.Connectors, x.Connector) {
			return ErrDependencyScope
		}
		items, e := s.ListIssues(ctx, c.Zone)
		if e != nil {
			return e
		}
		repo, _, _ := strings.Cut(x.SourceRef, "#")
		used := map[string]bool{}
		for _, part := range x.Parts[1:] {
			if part.IssueURL == "" {
				continue
			}
			if used[part.IssueURL] {
				return errors.New("duplicate issue URL")
			}
			used[part.IssueURL] = true
			matches := 0
			for _, iss := range items {
				if iss.ExternalURL != part.IssueURL || iss.SourceConnector != x.Connector || iss.Zone != c.Zone || !strings.HasPrefix(iss.ExternalRef, repo+"#") {
					continue
				}
				if iss.ExternalRef == x.SourceRef || iss.WorkspaceID != "" && iss.WorkspaceID != c.WorkspaceID || iss.ActiveCaseID != "" && iss.ActiveCaseID != part.CaseID {
					return ErrDependencyScope
				}
				matches++
			}
			if matches != 1 {
				return errors.New("follow-up issue must be synchronized first")
			}
		}
	}
	ids := map[string]bool{}
	for i, p := range x.Parts {
		if ids[p.CaseID] || p.CaseID == "" {
			return errors.New("duplicate or empty case ID")
		}
		ids[p.CaseID] = true
		if p.IssueURL != "" && (x.SourceRef == "" || i == 0 || delivery.SanitizeExternalHTTPURL(p.IssueURL) != p.IssueURL) {
			return errors.New("invalid follow-up issue URL")
		}
		if seat, ok := seats[p.Seat]; !ok || seat.Zone != c.Zone || !slices.Contains(ws.Seats, p.Seat) {
			return fmt.Errorf("seat outside workspace: %s", p.Seat)
		}
		if i > 0 {
			if p.Create {
				if p.ReleaseID != "" {
					rels, e := s.ListReleases(ctx, c.Zone)
					if e != nil {
						return e
					}
					if rel := rels[p.ReleaseID]; rel.Zone != c.Zone || rel.WorkspaceID != c.WorkspaceID {
						return ErrDependencyScope
					}
					if err = s.validateTargetReleaseForCase(ctx, p.ReleaseID, c.WorkspaceID); err != nil {
						return err
					}
				}
			} else {
				t := s.scopedDependency(ctx, c.Zone, c.WorkspaceID, p.CaseID)
				if t == nil || t.BackMerge != nil || hasUnresolvedBlockingDecision(t) || t.Aborted || t.State == caseflow.Closed || t.State == caseflow.Verified || t.VerificationTarget != nil || t.Split != nil || t.ProjectID != c.ProjectID || t.AssignedSeat != p.Seat || t.TargetReleaseID != p.ReleaseID {
					return fmt.Errorf("%s: unavailable or mismatched assignment", p.CaseID)
				}
			}
		}
	}
	for _, p := range x.Parts {
		for _, id := range p.DependsOn {
			if !ids[id] && s.scopedDependency(ctx, c.Zone, c.WorkspaceID, id) == nil {
				return ErrDependencyScope
			}
			if !slices.Contains(edges[p.CaseID], id) {
				edges[p.CaseID] = append(edges[p.CaseID], id)
			}
		}
	}
	for id := range ids {
		if _, ok := edges.walk(edges[id])[id]; ok {
			return fmt.Errorf("cyclic dependency: %s", id)
		}
	}
	return nil
}

func (g *peerGroup) proposeSplit(ctx context.Context, args json.RawMessage) (any, error) {
	s := g.svc
	var req caseflow.CaseSplit
	if len(args) > 65536 {
		return nil, errors.New("split too large")
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &req); err != nil {
			return nil, err
		}
	}
	var out any
	err := s.withSplitLock(func() error {
		c, evs, e := s.LoadCaseWithEvents(ctx, g.c.ID)
		if e != nil {
			return e
		}
		if c.AssignedSeat != g.owner.SeatID || c.Zone != g.owner.Zone || c.WorkspaceID != g.c.WorkspaceID {
			return ErrDependencyScope
		}
		x, e := s.splitBaseline(ctx, c)
		if e != nil {
			return e
		}
		if req.Version == "" && len(req.Parts) == 0 {
			out = x
			return nil
		}
		if _, busy := s.casePRPublishing.Load(c.ID); busy {
			return errors.New("PR publication in progress")
		}
		if req.Version != x.Version {
			return ErrSplitChanged
		}
		for _, d := range c.Decisions {
			if d.Split != nil && !d.Resolved {
				return errors.New("split already pending: " + d.DecisionID)
			}
		}
		x.Reason = req.Reason
		x.Parts = req.Parts
		for i := range x.Parts {
			p := &x.Parts[i]
			p.Attempted = false
			p.Create = false
			p.PRURLs = nil
			p.Completed = false
			if i > 0 && p.CaseID == "" {
				p.Create = true
				p.CaseID = "CASE-SPLIT-" + rand.Text()
				if p.ReleaseID == "" {
					p.ReleaseID = c.TargetReleaseID
				}
			}
		}
		if e = s.validateSplit(ctx, c, x); e != nil {
			return e
		}
		b, _ := json.Marshal(x)
		if c.Zone == zone.Open && s.declass != nil && !s.declass.Scan(string(b)).Passed {
			return zone.ErrZoneWriteDownDenied
		}
		card := caseflow.DecisionItem{DecisionID: "dec_split_" + rand.Text(), CaseID: c.ID, Zone: c.Zone, Kind: caseflow.KindCaseSplit, RefID: c.AssignedSeat, BlockingCase: true, RiskTier: caseflow.RiskMedium, Headline: "케이스 분할 · " + c.ID, Split: x, TriedAndEvidence: []string{x.Reason, "기준 " + x.Version, "검증 면제·보호 경로·배포 권한은 부여하지 않습니다."}, ApproveOptions: []string{"approve_split"}, Options: []caseflow.DecisionOption{{OptionID: "approve_split", Label: "분할 승인", ExpectedOutcome: "요구사항 이관 및 후속 연결"}, {OptionID: "reject_split", Label: "반려", ExpectedOutcome: "기존 기준 유지"}}}
		if e = caseflow.ValidateDecision(card); e != nil {
			return e
		}
		raw, _ := json.Marshal(card)
		out = card
		return s.appendCaseIfSeq(ctx, c.ID, evs[len(evs)-1].Seq, ledger.Event{CaseID: c.ID, Type: ledger.DecisionRequested, Zone: c.Zone, Actor: ledger.Actor{Kind: "seat", ID: c.AssignedSeat}, Data: raw})
	})
	if err == nil && len(req.Parts) > 0 {
		s.notifyRuntimeChange(g.c.Zone)
	}
	return out, err
}

func (s *Service) resolveSplit(ctx context.Context, source *caseflow.Case, id, option, actor string, override *CaseProposalOverride) error {
	if strings.TrimSpace(actor) == "" || (option != "approve_split" && option != "reject_split") {
		return errors.New("manager and split option required")
	}
	err := s.withSplitLock(func() error {
		c, events, e := s.LoadCaseWithEvents(ctx, source.ID)
		if e != nil {
			return e
		}
		card := c.Decisions[id]
		if card.Split == nil || card.Zone != c.Zone || c.WorkspaceID != source.WorkspaceID {
			return ErrDependencyScope
		}
		x := card.Split.Clone()
		if override != nil && override.Split != nil {
			v := override.Split
			if option != "approve_split" || v.Version != x.Version || !slices.Equal(v.Original, x.Original) || len(v.Parts) != len(x.Parts) {
				return ErrSplitChanged
			}
			x.Reason = v.Reason
			for i, p := range v.Parts {
				if p.CaseID != x.Parts[i].CaseID {
					return ErrSplitChanged
				}
				p.Attempted = false
				p.Create = x.Parts[i].Create
				p.Completed = false
				p.PRURLs = nil
				x.Parts[i] = p
			}
		}
		digest := splitHash(x)
		if card.Resolved {
			if card.SelectedOption != option {
				return ErrSplitChanged
			}
			if option == "reject_split" {
				return nil
			}
			// A retry from the resolved inbox card has no editable payload.
			// Continue the durable approved version, including manager edits.
			if option == "approve_split" && override == nil && c.Split != nil && c.Split.DecisionID == id && c.Split.SyncPending != "" {
				return s.applyApprovedSplit(ctx, c)
			}
			if c.Split == nil || c.Split.DecisionID != id || c.Split.ApprovedVersion != digest {
				return ErrSplitChanged
			}
			return s.applyApprovedSplit(ctx, c)
		}
		resolution := decisionResolvedPayload{DecisionID: id, Action: option, SourceZone: c.Zone, EvidenceVerification: "not_required"}
		if option == "approve_split" {
			current, e := s.splitBaseline(ctx, c)
			if e != nil {
				return e
			}
			if current.SourceRef != x.SourceRef || current.Connector != x.Connector || current.Project != x.Project || current.Workspace != x.Workspace || current.Version != x.Version || !slices.Equal(current.Original, x.Original) || card.RefID != c.AssignedSeat {
				return ErrSplitChanged
			}
			if _, busy := s.casePRPublishing.Load(c.ID); busy {
				return errors.New("PR publication in progress")
			}
			if e = s.validateSplit(ctx, c, x); e != nil {
				return e
			}
			raw, _ := json.Marshal(x)
			if c.Zone == zone.Open && s.declass != nil && !s.declass.Scan(string(raw)).Passed {
				return zone.ErrZoneWriteDownDenied
			}
			x.ApprovedVersion = digest
			x.DecisionID = id
			x.Approver = actor
			x.ApprovedAt = time.Now().UTC().Format(time.RFC3339Nano)
			x.SyncPending = "후속 케이스 및 이슈 연결 대기"
			for _, p := range x.Parts[1:] {
				x.Recheck = append(x.Recheck, p.CaseID+" · 이관 기준 및 검증 대상 변경")
			}
			resolution.Split = x
		}
		if e = c.ResolveDecision(id, option, 0, 0); e != nil {
			return e
		}
		b, _ := json.Marshal(resolution)
		commit := func() error {
			return s.appendCaseIfSeq(ctx, c.ID, events[len(events)-1].Seq, ledger.Event{Type: ledger.DecisionResolved, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "manager", ID: actor}, Data: b})
		}
		if resolution.Split == nil {
			return commit()
		}
		if e = s.commitSplitPlan(c, x.PlanVersion, commit); e != nil {
			return e
		}
		s.splitPending.Store(c.ID, true)
		c, e = s.LoadCase(ctx, c.ID)
		if e != nil {
			return e
		}
		return s.applyApprovedSplit(ctx, c)
	})
	s.notifyRuntimeChange(source.Zone)
	return err
}

// Step edits use a separate file from the case ledger. Hold their normal
// lock across the final comparison and decision CAS, never across GitHub I/O.
func (s *Service) commitSplitPlan(c *caseflow.Case, version string, commit func() error) error {
	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()
	verify := func() error {
		rows, err := s.readStepRows(c.ID, c.Zone)
		if err != nil {
			return err
		}
		active, _ := splitStepRows(rows)
		if criterionHash(active, "case_solve", "") != version {
			return ErrSplitChanged
		}
		return commit()
	}
	if s.stateRoot == "" {
		return verify()
	}
	path := s.caseStepsFilePath(c.Zone, c.ID)
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return e
	}
	return withExclusiveFileLock(path+".lock", verify)
}

func (s *Service) writeSplit(ctx context.Context, c *caseflow.Case, x *caseflow.CaseSplit) error {
	current, events, e := s.LoadCaseWithEvents(ctx, c.ID)
	if e != nil {
		return e
	}
	if current.Zone != c.Zone || current.WorkspaceID != c.WorkspaceID || current.Aborted || current.Split != nil && current.Split.DecisionID != x.DecisionID {
		return ErrSplitChanged
	}
	if splitHash(current.Split) == splitHash(x) {
		return nil
	}
	b, _ := json.Marshal(x)
	return s.appendCaseIfSeq(ctx, c.ID, events[len(events)-1].Seq, ledger.Event{Type: ledger.CaseSplitLinked, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "manager", ID: x.Approver}, Data: b})
}

// Commit the manager decision before any external work. A pending link
// prevents a partial application from reaching the completion gate.
func (s *Service) finishSplit(ctx context.Context, c *caseflow.Case) error {
	x := c.Split.Clone()
	if x == nil || x.SyncPending == "" {
		return nil
	}
	if len(x.Parts) == 0 || x.Parts[0].CaseID != c.ID || c.Aborted || x.Workspace != c.WorkspaceID || x.Project != c.ProjectID || x.Parts[0].Seat != c.AssignedSeat || x.Parts[0].ReleaseID != c.TargetReleaseID {
		return ErrSplitChanged
	}
	children := []*caseflow.Case{}
	for _, p := range x.Parts[1:] {
		t := s.scopedDependency(ctx, c.Zone, c.WorkspaceID, p.CaseID)
		details := "분할 " + x.DecisionID + " · " + c.ID + "\n" + strings.Join(p.Criteria, "\n")
		if t == nil && p.Create {
			var e error
			t, e = s.OpenCaseWithOptions(ctx, OpenCaseOptions{ID: p.CaseID, Zone: c.Zone, WorkspaceID: c.WorkspaceID, ProjectID: c.ProjectID, AssignedSeat: p.Seat, AssignedSession: defaultCaseSessionID(p.CaseID), TargetReleaseID: p.ReleaseID, AutoMergeOnVerify: c.AutoMergeOnVerify, Goal: p.Goal, Details: details, MaxMinutes: c.Appetite.MaxMinutes, MaxCostUSD: c.Appetite.MaxCostUSD})
			if e != nil {
				return e
			}
		}
		if t == nil || t.Aborted || t.State == caseflow.Verified || t.State == caseflow.Closed || t.VerificationTarget != nil || t.ProjectID != c.ProjectID || t.AssignedSeat != p.Seat || t.TargetReleaseID != p.ReleaseID || p.Create && t.Details != details {
			return ErrSplitChanged
		}
		if t.Split != nil && t.Split.DecisionID != x.DecisionID {
			return ErrSplitChanged
		}
		if p.ReleaseID != "" {
			if e := s.ensureCaseIncludedInRelease(ctx, p.ReleaseID, t.ID); e != nil {
				return e
			}
		}
		children = append(children, t)
	}
	for _, t := range children {
		if t.Split == nil {
			if e := s.writeSplit(ctx, t, x); e != nil {
				return e
			}
		}
	}
	for _, p := range x.Parts {
		if len(p.DependsOn) > 0 {
			l, e := s.dependencyLog(ctx, c.Zone)
			if e != nil {
				return e
			}
			d, rev := l.scope(c.WorkspaceID)
			parents := slices.Clone(d[p.CaseID])
			for _, id := range p.DependsOn {
				if !slices.Contains(parents, id) {
					parents = append(parents, id)
				}
			}
			if !slices.Equal(parents, d[p.CaseID]) {
				if _, e = s.caseDependencies(ctx, true, c.Zone, c.WorkspaceID, p.CaseID, nil, &DependencyEdit{Prerequisites: parents, Revision: rev}); e != nil {
					return e
				}
			}
		}
	}
	if e := s.syncSplitIssues(ctx, c, x); e != nil {
		return e
	}
	for _, p := range x.Parts {
		_, e := s.editCaseSteps(p.CaseID, c.Zone, func(rows []CaseStep) []CaseStep {
			var next []CaseStep
			for _, row := range rows {
				if p.CaseID == c.ID && slices.Contains(x.Original, row.Title) && !slices.Contains(p.Criteria, row.Title) && row.Phase != "post_merge" {
					continue
				}
				next = append(next, row)
			}
			for i, v := range p.Criteria {
				check, hasCheck := x.Checks[v]
				if !slices.ContainsFunc(next, func(st CaseStep) bool {
					return st.RemovedAt == "" && st.Phase != "post_merge" && st.Title == v && (!hasCheck || matchesSplitCheck(st, check))
				}) {
					next = append(next, CaseStep{StepID: fmt.Sprintf("todo_%s_%d", x.DecisionID, i), Title: v, Status: CaseStepPending, Completion: check.Completion, VerificationKind: check.VerificationKind, Phase: check.Phase})
				}
			}
			return next
		})
		if e != nil {
			return e
		}
	}
	x.SyncPending = ""
	for _, t := range children {
		if e := s.writeSplit(ctx, t, x); e != nil {
			return e
		}
	}
	if e := s.writeSplit(ctx, c, x); e != nil {
		return e
	}
	for i, t := range children {
		if part := x.Parts[i+1]; part.Create && len(part.DependsOn) > 0 {
			if fresh, e := s.LoadCase(ctx, t.ID); e == nil {
				_ = s.WaitForDependencies(ctx, fresh)
			}
		}
	}
	return nil
}

// A committed decision must never be presented as an unsuccessful approval.
var ErrSplitSyncPending = errors.New("분할 승인 기록 완료 · 후속 케이스 또는 이슈 동기화 대기")

func (s *Service) applyApprovedSplit(ctx context.Context, c *caseflow.Case) error {
	if err := s.finishSplit(ctx, c); err != nil {
		s.splitPending.Store(c.ID, true)
		return fmt.Errorf("%w: %w", ErrSplitSyncPending, err)
	}
	s.splitPending.Delete(c.ID)
	return nil
}

// Discover pending approvals on startup. The queue watchdog subsequently
// visits only pending sources, without replaying the entire ledger each tick.
func (s *Service) ResumeCaseSplits(ctx context.Context) {
	s.splitResume.Do(func() {
		ids, err := s.store.ListCases(ctx)
		if err != nil {
			return
		}
		for _, id := range ids {
			c, e := s.LoadCase(ctx, id)
			if e == nil && c.Split != nil && c.Split.SyncPending != "" && len(c.Split.Parts) > 0 && c.Split.Parts[0].CaseID == id {
				s.splitPending.Store(id, true)
			}
		}
	})
	s.splitPending.Range(func(k, _ any) bool {
		if ctx.Err() != nil {
			return false
		}
		check, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		_ = s.withSplitLock(func() error {
			c, e := s.LoadCase(check, k.(string))
			if e != nil {
				return e
			}
			if e = s.applyApprovedSplit(check, c); e == nil {
				s.notifyRuntimeChange(c.Zone)
			}
			return e
		})
		return true
	})
}

func (s *Service) SplitProgress(ctx context.Context, c *caseflow.Case) *caseflow.CaseSplit {
	x := c.Split.Clone()
	if x == nil {
		return nil
	}
	for i, p := range x.Parts {
		t := s.scopedDependency(ctx, c.Zone, c.WorkspaceID, p.CaseID)
		if t != nil {
			x.Parts[i].Completed = !t.Aborted && (t.State == caseflow.Verified || t.State == caseflow.Closed)
			for _, pr := range t.PullRequests {
				if pr.URL != "" {
					x.Parts[i].PRURLs = append(x.Parts[i].PRURLs, pr.URL)
				}
			}
		}
		if !x.Parts[i].Completed {
			x.Remaining = append(x.Remaining, p.Criteria...)
		}
	}
	return x
}

func splitInstructions(c *caseflow.Case) string {
	p := c.SplitPart()
	if p == nil {
		return ""
	}
	return fmt.Sprintf("관리자 승인 %s · 기준 버전 %s · %s의 완료 기준\n- %s\n다른 케이스로 이관된 항목은 이 케이스의 완료 조건에서 제외합니다. 기존 안전·권한·검증 게이트는 유지합니다.", c.Split.DecisionID, c.Split.ApprovedVersion, c.ID+" ("+p.Goal+")", strings.Join(p.Criteria, "\n- "))
}

func matchesSplitCheck(st CaseStep, check caseflow.SplitCheck) bool {
	return st.Phase == check.Phase && st.Completion == check.Completion && st.VerificationKind == check.VerificationKind
}

func (s *Service) checkSplitCompletion(ctx context.Context, c *caseflow.Case) error {
	p := c.SplitPart()
	if p == nil || c.Split.SyncPending != "" {
		return errors.New("분할 동기화 미완료")
	}
	if s.DependencyRemaining(ctx, c) > 0 {
		return ErrDependenciesPending
	}
	steps, e := s.completionPlan(c)
	if e != nil {
		return e
	}
	for _, criterion := range p.Criteria {
		check, bound := c.Split.Checks[criterion]
		if !slices.ContainsFunc(steps, func(st CaseStep) bool {
			return st.RemovedAt == "" && st.Phase != "post_merge" && st.Title == criterion && st.Status == CaseStepDone && (!bound || matchesSplitCheck(st, check))
		}) {
			return fmt.Errorf("승인 기준 미검증 · %s", criterion)
		}
	}
	return nil
}

// Peer publication can bypass the autonomous target preflight. Recheck both
// entry points against the latest durable approval before pushing any branch.
func (s *Service) checkSplitPublication(ctx context.Context, bound, current *caseflow.Case) error {
	for _, d := range current.Decisions {
		if d.Kind == caseflow.KindCaseSplit && !d.Resolved {
			return ErrSplitChanged
		}
	}
	if bound.Split == nil && current.Split == nil {
		return nil
	}
	if bound.Split == nil || current.Split == nil || current.Split.ApprovedVersion != bound.Split.ApprovedVersion {
		return ErrSplitChanged
	}
	return s.checkSplitCompletion(ctx, current)
}
