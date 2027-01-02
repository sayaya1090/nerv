package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sayaya1090/nerv/internal/core/a2a"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// PeerObservedEvidence carries an objective, bounded, secret-redacted execution summary
// observed directly by NERV while the peer agent executed a handoff.
type PeerObservedEvidence struct {
	ChildCase    string   `json:"child_case,omitempty"`
	BaseRevision string   `json:"base_revision,omitempty"`
	CommitSHA    string   `json:"commit_sha,omitempty"`
	DiffStat     string   `json:"diff_stat,omitempty"`
	ToolCalls    []string `json:"tool_calls,omitempty"`
	OutputSample string   `json:"output_sample,omitempty"`
	Truncated    bool     `json:"truncated,omitempty"`
}

// PeerWork is the case ledger's handoff record. All projections share the same ID.
type PeerWork struct {
	Publication       *PeerPublication      `json:"publication,omitempty"`
	RemoteFingerprint string                `json:"remote_fingerprint,omitempty"`
	Node              string                `json:"node,omitempty"`
	Expires           string                `json:"expires,omitempty"`
	ChildCase         string                `json:"child_case,omitempty"`
	ID                string                `json:"id"`
	UpdatedAt         string                `json:"updated_at"`
	TodoID            string                `json:"todo_id,omitempty"`
	Step              string                `json:"step"`
	From              string                `json:"from"`
	FromSession       string                `json:"from_session"`
	To                string                `json:"to"`
	ToSession         string                `json:"to_session"`
	Kind              string                `json:"kind,omitempty"`
	EvidenceRequired  bool                  `json:"evidence_required,omitempty"`
	Request           string                `json:"request"`
	Expected          string                `json:"expected"`
	Status            string                `json:"status"`
	ResumePending     bool                  `json:"resume_pending,omitempty"`
	Protocol          string                `json:"protocol,omitempty"`
	A2AState          a2a.TaskState         `json:"a2a_state,omitempty"`
	Result            string                `json:"result,omitempty"`
	Failed            bool                  `json:"failed,omitempty"`
	EvidenceMissing   bool                  `json:"evidence_missing,omitempty"`
	EvidenceWarning   string                `json:"evidence_warning,omitempty"`
	Observed          *PeerObservedEvidence `json:"observed,omitempty"`
	CandidateSHA      string                `json:"candidate_sha,omitempty"`
	Revision          string                `json:"revision,omitempty"`
	SHA               string                `json:"commit,omitempty"`
	Repo              string                `json:"repo,omitempty"`
}

func CasePeerWork(events []ledger.Event) []PeerWork {
	var out []PeerWork
	index := map[string]int{}
	for _, e := range events {
		if e.Type != ledger.PeerWorkUpdated {
			continue
		}
		var p PeerWork
		if json.Unmarshal(e.Data, &p) != nil || p.ID == "" {
			continue
		}
		if p.Protocol == "" {
			p.Protocol = "a2a"
		}
		if p.A2AState == "" {
			p.A2AState = peerWorkA2AState(p.Status, p.Failed)
		}
		if i, ok := index[p.ID]; ok {
			out[i] = p
		} else {
			index[p.ID] = len(out)
			out = append(out, p)
		}
	}
	return out
}

func peerWorkA2AState(status string, failed bool) a2a.TaskState {
	if failed {
		return a2a.StateFailed
	}
	switch status {
	case "running":
		return a2a.StateWorking
	case "delivered", "completed", "done":
		return a2a.StateCompleted
	case "canceled":
		return a2a.StateCanceled
	default:
		return a2a.StateSubmitted
	}
}

type peerResult struct {
	work PeerWork
	err  error
}
type peerGroup struct {
	stepGeneration       uint64
	boundStep            bool
	svc                  *Service
	c                    *caseflow.Case
	owner                archetype.Seat
	step, session, runID string
	request              string
	cell                 port.Cell
	ctx                  context.Context
	mu                   sync.Mutex
	closed               bool
	pending              int
	remotePending        int
	wg                   sync.WaitGroup
	results              chan peerResult
}

func (g *peerGroup) checkParent(ctx context.Context) error {
	parent, err := g.svc.LoadCase(ctx, g.c.ID)
	if err != nil {
		return err
	}
	if parent.Aborted || parent.State == caseflow.Closed || g.svc.GetCaseArchive(parent.ID, parent.Zone, parent.Zone).Archived {
		return errors.New("handoff parent is closed or archived")
	}
	return g.svc.checkConsultationTarget(ctx, parent, false)
}

func (g *peerGroup) record(ctx context.Context, p PeerWork, prior string) (PeerWork, bool, error) {
	for {
		events, err := g.svc.store.ReadCase(ctx, g.c.ID, 0)
		if err != nil {
			return p, false, err
		}
		state := ""
		for _, old := range CasePeerWork(events) {
			if old.ID == p.ID {
				if old.Status != prior {
					return old, false, nil
				}
				state = old.Status
				break
			}
		}
		if state != prior {
			return p, false, errors.New("handoff state changed")
		}
		if p.Node == "" && p.ChildCase != "" && (p.Status == "queued" || p.Status == "running" || p.Status == "delivering") {
			if err := g.checkParent(ctx); err != nil {
				return p, false, err
			}
		}
		if p.Node == "" && g.c.VerificationTarget != nil {
			p.A2AState = peerWorkA2AState(p.Status, p.Failed)
		}
		p.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		raw, err := json.Marshal(p)
		if err != nil {
			return p, false, err
		}
		var seq int64
		if len(events) > 0 {
			seq = events[len(events)-1].Seq
		}
		err = g.svc.appendCaseIfSeq(ctx, g.c.ID, seq, ledger.Event{CaseID: g.c.ID, Type: ledger.PeerWorkUpdated, Zone: g.c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: raw})
		if errors.Is(err, port.ErrLedgerSeqConflict) && ctx.Err() == nil {
			continue
		}
		if err == nil {
			g.svc.notifyRuntimeChange(g.c.Zone)
		}
		return p, err == nil, err
	}
}
func (g *peerGroup) tool(ctx context.Context, method string, args json.RawMessage) (any, error) {
	g.mu.Lock()
	if g.closed || ctx.Err() != nil {
		g.mu.Unlock()
		return nil, errors.New("assignment ended")
	}
	if method == "ask_operator" {
		g.mu.Unlock()
		return g.askOperator(ctx, args)
	}
	if method == "reply_operator" {
		g.mu.Unlock()
		return g.replyOperator(ctx, args)
	}
	if method == "request_protected_paths" {
		g.mu.Unlock()
		return g.requestProtectedPaths(ctx, args)
	}
	defer g.mu.Unlock()
	switch method {
	case "case_project_settings":
		return g.caseProjectSettings(ctx, args)
	case "get_assignment":
		return g.assignment(ctx)
	case "list_handoffs":
		events, err := g.svc.store.ReadCase(ctx, g.c.ID, 0)
		if err != nil {
			return nil, err
		}
		return CasePeerWork(events), nil
	case "report_defect":
		return g.reportDefect(ctx, args)
	case "submit_result":
		return g.submitResult(ctx, args)
	}
	if method == "list_todos" || method == "update_todos" {
		return g.manageTodos(method, args)
	}
	systemCtx := ctx
	if g.c.WorkspaceID != "" || g.c.VerificationTarget != nil {
		systemCtx = WithMCPCallerScope(ctx, MCPCallerScope{WorkspaceID: g.c.WorkspaceID, Role: "operator", CaseID: g.c.ID, VerificationTarget: g.c.VerificationTarget})
	}
	if res, handled, err := g.svc.handleSystemMCP(systemCtx, g.owner, method, args); handled {
		return res, err
	}
	seats, err := g.svc.caseSeats(ctx, g.c)
	if err != nil {
		return nil, err
	}
	eligible := func(st archetype.Seat) bool {
		return st.Zone == g.c.Zone && st.SeatID != g.owner.SeatID && g.svc.delegates[st.Delegate] != nil
	}
	switch method {
	case "case_history":
		return g.svc.workspaceCaseHistory(ctx, g.owner, args, g.c.WorkspaceID)
	case "seat_instructions":
		return g.svc.seatInstructions(ctx, g.owner)
	case "team_roles":
		return g.svc.TeamRoles(g.owner.Zone)
	case "list_peers":
		roster, e := g.svc.TeamRoles(g.owner.Zone)
		if e != nil {
			return nil, e
		}
		busy := map[string]bool{}
		for _, r := range g.svc.ListActiveRuns(g.c.Zone) {
			busy[r.SeatID] = true
		}
		peers := []map[string]any{}
		for _, id := range slices.Sorted(maps.Keys(seats)) {
			st := seats[id]
			if eligible(st) && !g.svc.IsSeatProvisionIncomplete(ctx, st.Zone, id) {
				peers = append(peers, map[string]any{
					"type":             "local",
					"seat":             id,
					"repo":             st.RepoID,
					"responsibilities": roster.duties(id),
					"scope":            st.AllowedNamespaces,
					"instructions":     st.Instructions,
					"capabilities":     st.EffectiveRequiredCapabilities(),
					"tools":            st.ToolPresets,
					"running":          busy[id],
					"call_example": map[string]any{
						"key":      normalizePeerWorkKey("peer-"+id, "", id, ""),
						"seat":     id,
						"request":  "<구체적 작업 요청>",
						"expected": "<기대 결과>",
					},
				})
			}
		}
		for _, cand := range g.collectRemoteCandidates() {
			peers = append(peers, map[string]any{
				"type":              "remote",
				"node":              cand.Node,
				"seat":              cand.Seat,
				"responsibilities":  cand.Role,
				"environment":       cand.Environment,
				"scope":             cand.Scope,
				"approval_required": true,
				"call_example": map[string]any{
					"key":      normalizePeerWorkKey("remote-"+cand.Seat, cand.Node, cand.Seat, ""),
					"node":     cand.Node,
					"seat":     cand.Seat,
					"request":  "<구체적 작업/검증 요청>",
					"expected": "<기대 결과 및 검증 근거>",
				},
			})
		}
		return peers, nil
	case "request_work":
		if err := g.svc.checkConsultationTarget(ctx, g.c, false); err != nil {
			return nil, err
		}
		var a struct {
			Key, Node, Seat, Request, Expected, Kind string
			TodoID                                   string `json:"todo_id"`
			EvidenceRequired                         bool   `json:"evidence_required"`
		}
		if json.Unmarshal(args, &a) != nil {
			return nil, errors.New("invalid JSON arguments for request_work; supply seat and request (and node for remote peers)")
		}
		a.Node = strings.TrimSpace(a.Node)
		a.Seat = strings.TrimSpace(a.Seat)
		a.Request = strings.TrimSpace(a.Request)
		a.Expected = strings.TrimSpace(a.Expected)
		a.Kind = strings.ToLower(strings.TrimSpace(a.Kind))
		if a.Kind != "" && a.Kind != "verify" && a.Kind != "implement" && a.Kind != "consult" {
			return nil, fmt.Errorf("invalid kind %q for request_work (allowed: verify, implement, consult)", a.Kind)
		}
		if a.Expected == "" {
			a.Expected = "작업 완료 결과 및 검증 근거 요약"
		}
		if a.Request == "" {
			return nil, errors.New("request 필드가 비어 있습니다. 대상 에이전트가 수행할 구체적 작업 내용을 입력하세요.")
		}
		if len(a.Request)+len(a.Expected) > 32768 {
			return nil, errors.New("request and expected exceed maximum length (32768 bytes)")
		}

		remoteCandidates := g.collectRemoteCandidates()
		localEligible := []string{}
		for _, sid := range slices.Sorted(maps.Keys(seats)) {
			if eligible(seats[sid]) && !g.svc.IsSeatProvisionIncomplete(ctx, seats[sid].Zone, sid) {
				localEligible = append(localEligible, sid)
			}
		}
		if a.Seat == "" {
			return nil, fmt.Errorf("seat 필드가 비어 있습니다. %s", formatPeerCandidatesHint(localEligible, remoteCandidates))
		}

		var (
			st            archetype.Seat
			ok            bool
			remoteMatched remoteSeatCandidate
			resolvedFrom  string
		)
		if a.Node == "" {
			st, ok = seats[a.Seat]
			if ok && g.svc.IsSeatProvisionIncomplete(ctx, st.Zone, a.Seat) {
				return nil, fmt.Errorf("%w: %s", ErrSeatProvisionIncomplete, a.Seat)
			}
			if !ok || !eligible(st) {
				if matched, resFrom, cands := resolveRemotePeerCandidate(remoteCandidates, "", a.Seat); matched.Node != "" {
					a.Node = matched.Node
					a.Seat = matched.Seat
					remoteMatched = matched
					resolvedFrom = resFrom
				} else if len(cands) > 0 {
					return nil, fmt.Errorf("요청한 대상(%q)과 정확히 일치하는 단일 에이전트를 특정할 수 없습니다. %s", a.Seat, formatPeerCandidatesHint(localEligible, cands))
				} else {
					return nil, fmt.Errorf("peer %q is unavailable for this case. %s", a.Seat, formatPeerCandidatesHint(localEligible, remoteCandidates))
				}
			}
		} else {
			scopeKeys := g.remoteScopeKeys()
			if len(scopeKeys) == 0 {
				return nil, errors.New("remote repository outside workspace")
			}
			matched, resFrom, cands := resolveRemotePeerCandidate(remoteCandidates, a.Node, a.Seat)
			if matched.Node == "" {
				if len(cands) > 0 {
					return nil, fmt.Errorf("원격 노드(%s)에서 대상(%q)을 특정할 수 없습니다. %s", a.Node, a.Seat, formatPeerCandidatesHint(nil, cands))
				}
				return nil, fmt.Errorf("remote seat %q on node %q is not available in this project and zone. %s", a.Seat, a.Node, formatPeerCandidatesHint(nil, remoteCandidates))
			}
			a.Node = matched.Node
			a.Seat = matched.Seat
			remoteMatched = matched
			resolvedFrom = resFrom
		}

		if g.c.Zone == zone.Open && g.svc.declass != nil && !g.svc.declass.Scan(a.Request+"\n"+a.Expected).Passed {
			return nil, zone.ErrZoneWriteDownDenied
		}
		a.Key = normalizePeerWorkKey(a.Key, a.Node, a.Seat, a.Request)
		baseID := fmt.Sprintf("peer-%x", sha256.Sum256([]byte(strings.Join([]string{g.c.ID, g.step, g.owner.SeatID, g.session, a.Key}, "\x00"))))[:37]
		p := PeerWork{ChildCase: "CASE-" + baseID, ID: baseID, Step: g.step, From: g.owner.SeatID, FromSession: g.session, To: st.SeatID, Repo: st.RepoID, Kind: a.Kind, EvidenceRequired: a.EvidenceRequired, Request: g.svc.redactObservabilityText(a.Request), Expected: g.svc.redactObservabilityText(a.Expected), Status: "queued"}
		if target := g.c.VerificationTarget; target != nil {
			p.CandidateSHA = target.CandidateSHA
		}
		if a.Node != "" {
			var deadline time.Time
			if g.usesAsyncRemote() {
				// Leave a 1h buffer below the receiver's 24h TTL cap so minor cross-host
				// clock skew never triggers an "expires exceeds 24h limit" rejection.
				deadline = time.Now().Add(23 * time.Hour)
			} else {
				deadline, _ = g.ctx.Deadline()
				limit := time.Now().Add(23 * time.Hour)
				if deadline.IsZero() || deadline.After(limit) {
					deadline = limit
				}
			}
			p.RemoteFingerprint = remoteMatched.Fingerprint
			p.Node = a.Node
			p.To = a.Seat
			p.Repo = remoteMatched.Scope
			p.Status = "remote_pending"
			p.ChildCase = ""
			p.Expires = deadline.UTC().Format(time.RFC3339Nano)
		} else {
			p.ToSession = g.svc.preferredCaseSession(ctx, g.c, st)
		}

		if a.TodoID != "" {
			for _, step := range g.svc.ListCaseSteps(g.c.ID, g.c.Zone, g.c.Zone) {
				if step.StepID == g.step && (step.AssignedSeat == "" || step.AssignedSeat == g.owner.SeatID) {
					for _, sub := range step.Todos {
						if sub.StepID == a.TodoID {
							p.TodoID = a.TodoID
							break
						}
					}
				}
				if step.StepID == a.TodoID && (step.AssignedSeat == "" || step.AssignedSeat == g.owner.SeatID) {
					p.TodoID = a.TodoID
					break
				}
			}
			if p.TodoID == "" {
				return nil, errors.New("todo_id is not an existing task of this owner")
			}
		}
		events, err := g.svc.store.ReadCase(ctx, g.c.ID, 0)
		if err != nil {
			return nil, err
		}
		var latestAttempt *PeerWork
		attemptCount := 0
		for _, old := range CasePeerWork(events) {
			if old.ID == baseID || strings.HasPrefix(old.ID, baseID+"-r") {
				attemptCount++
				cp := old
				latestAttempt = &cp
			}
		}
		if latestAttempt != nil {
			if g.c.VerificationTarget != nil && latestAttempt.Status == "uncertain" {
				return nil, fmt.Errorf("동료 작업 %s의 중단 전 이슈·문서·PR을 확인하세요. 같은 키로 재실행할 수 없습니다", latestAttempt.ID)
			}
			if !latestAttempt.Failed && latestAttempt.Status != "uncertain" {
				existing, err := existingPeerRequest(*latestAttempt, p)
				if err != nil {
					return nil, err
				}
				if existing.Node != "" {
					return buildRemotePeerWorkResponse(existing, "pending", resolvedFrom), nil
				}
				return existing, nil
			}
			if latestAttempt.Publication != nil && latestAttempt.SHA != "" {
				// Never replay a code-writing turn after a durable commit, even if the reply was lost.
				if _, err := existingPeerRequest(*latestAttempt, p); err != nil {
					return nil, err
				}
				return nil, fmt.Errorf("기존 수정 %s 보존 중입니다. 부모 %s의 PR·체크포인트를 확인한 뒤 동일 케이스에서 이관하세요", latestAttempt.SHA, g.c.ID)
			}
			// Previous attempt failed or became uncertain: allow clean retry with a fresh attempt ID.
			p.ID = fmt.Sprintf("%s-r%d", baseID, attemptCount+1)
			if p.ChildCase != "" {
				p.ChildCase = "CASE-" + p.ID
			}
		}
		if p.Node != "" {
			remoteStatus := "pending"
			if submitter, ok := g.svc.remotePeers.(port.RemoteSubmitter); ok {
				deadline, _ := time.Parse(time.RFC3339Nano, p.Expires)
				task := port.RemoteRequest{
					Fingerprint: p.RemoteFingerprint,
					ID:          p.ID,
					Parent:      g.c.ID,
					Seat:        p.To,
					Zone:        g.c.Zone,
					Project:     p.Repo,
					Request:     p.Request,
					Expected:    p.Expected,
					Expires:     deadline,
				}
				subRes, subErr := submitter.Submit(ctx, p.Node, task)
				if subErr != nil {
					g.recordRemoteObservability(p, "failed", fmt.Sprintf("원격 핸드오프 접수 실패 (%s/%s): %v", p.Node, p.To, subErr))
					return nil, fmt.Errorf("원격 핸드오프 접수 실패 (%s/%s): %w — 원격 노드 연결·페어링(send_handoffs)·워크스페이스 스코프를 확인하세요", p.Node, p.To, subErr)
				}
				if strings.TrimSpace(subRes.Status) != "" {
					remoteStatus = subRes.Status
				}
				if subRes.Status == "returned" {
					p.Status = "returned"
					p.Result = g.svc.redactObservabilityText(subRes.Result)
					p.Failed = subRes.Failed
					saved, created, err := g.record(ctx, p, "")
					if err != nil {
						return nil, err
					}
					if created {
						g.recordRemoteObservability(saved, "completed", fmt.Sprintf("원격 핸드오프 즉시 완료 (%s/%s): %s", saved.Node, saved.To, saved.Result))
						g.pending++
						g.wg.Add(1)
						go func(pw PeerWork) {
							defer g.wg.Done()
							select {
							case g.results <- peerResult{pw, nil}:
							case <-g.ctx.Done():
							}
						}(saved)
					}
					return buildRemotePeerWorkResponse(saved, remoteStatus, resolvedFrom), nil
				}
			}
			saved, created, err := g.record(ctx, p, "")
			if err != nil {
				return nil, err
			}
			if created {
				g.recordRemoteObservability(saved, "accepted", fmt.Sprintf("원격 핸드오프 접수 확인 (%s/%s, status=%s, scope=%s) — 원격 수신함 승인 및 회신 대기 중", saved.Node, saved.To, remoteStatus, saved.Repo))
				if g.usesAsyncRemote() {
					g.remotePending++
				} else {
					g.launchRemote(p)
				}
			}
			existing, err := existingPeerRequest(saved, p)
			if err != nil {
				return nil, err
			}
			return buildRemotePeerWorkResponse(existing, remoteStatus, resolvedFrom), nil
		}
		// A reply is the child turn's final output. Never open a new case back
		// to a waiting ancestor, including after restarting the coordinator.
		seen := map[string]bool{g.c.ID: true}
		for child := g.c; child.ParentCase != ""; {
			if seen[child.ParentCase] {
				return nil, errors.New("cyclic case ancestry")
			}
			seen[child.ParentCase] = true
			parent, events, err := g.svc.LoadCaseWithEvents(ctx, child.ParentCase)
			if err != nil {
				return nil, err
			}
			for _, work := range CasePeerWork(events) {
				if work.ChildCase == child.ID && work.From == st.SeatID {
					return nil, errors.New("the requester is waiting for this handoff; return the result in your final answer")
				}
			}
			child = parent
		}
		release, err := g.reserve(p)
		if err != nil {
			return nil, err
		}
		saved, created, err := g.record(ctx, p, "")
		if err != nil || !created {
			release()
			if err != nil {
				return nil, err
			}
			return existingPeerRequest(saved, p)
		}
		if latestAttempt != nil {
			g.svc.syncPeerArchives(ctx, g.c.ID)
		}
		g.launch(st, p, release, nil)
		return saved, nil
	default:
		return nil, errors.New("unknown peer tool")
	}
}

func existingPeerRequest(saved, requested PeerWork) (PeerWork, error) {
	if saved.Node != requested.Node || saved.TodoID != requested.TodoID || saved.To != requested.To || saved.Request != requested.Request || saved.Expected != requested.Expected {
		return PeerWork{}, errors.New("key is already bound to another request")
	}
	return saved, nil
}

func (g *peerGroup) reserve(p PeerWork) (func(), error) {
	prefix := string(g.c.Zone) + "\x00"
	return g.svc.reservePeer(prefix+p.From, prefix+p.To)
}

// Reserve the wait edge before scheduling: simultaneous cross-case A→B and B→A
// must not hold both session workspaces waiting for each other.
func (s *Service) reservePeer(from, to string) (func(), error) {
	s.peerMu.Lock()
	defer s.peerMu.Unlock()
	seen := map[string]bool{}
	queue := []string{to}
	for len(queue) > 0 {
		node := queue[0]
		queue = queue[1:]
		if node == from {
			return nil, errors.New("peer assignment would create a session dependency cycle")
		}
		if seen[node] {
			continue
		}
		seen[node] = true
		for next := range s.peerDependencies[node] {
			queue = append(queue, next)
		}
	}
	if s.peerDependencies == nil {
		s.peerDependencies = make(map[string]map[string]int)
	}
	if s.peerDependencies[from] == nil {
		s.peerDependencies[from] = map[string]int{}
	}
	s.peerDependencies[from][to]++
	return func() {
		s.peerMu.Lock()
		defer s.peerMu.Unlock()
		m := s.peerDependencies[from]
		m[to]--
		if m[to] == 0 {
			delete(m, to)
		}
		if len(m) == 0 {
			delete(s.peerDependencies, from)
		}
	}, nil
}

// The parent records dispatch and delivery. The child owns the execution state.
func (g *peerGroup) ensureChild(ctx context.Context, p PeerWork) (*caseflow.Case, error) {
	if p.ChildCase == "" {
		return g.c, nil
	} // Existing handoffs retain their original case.
	opened, _ := json.Marshal(caseOpenedPayload{WorkspaceID: g.c.WorkspaceID, ProjectID: g.c.ProjectID, ParentCase: g.c.ID, Goal: DeriveCaseGoalFromDetails(p.Request, ""), Details: p.Request + "\n\n" + p.Expected, Zone: g.c.Zone, AssignedSeat: p.To, AssignedSession: p.ToSession, MaxMinutes: g.c.Appetite.MaxMinutes, MaxCostUSD: g.c.Appetite.MaxCostUSD})
	err := g.svc.appendCaseIfSeq(ctx, p.ChildCase, 0, ledger.Event{CaseID: p.ChildCase, Zone: g.c.Zone, Type: ledger.CaseOpened, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: opened})
	if err != nil && !errors.Is(err, port.ErrLedgerSeqConflict) {
		return nil, err
	}
	child, err := g.svc.LoadCase(ctx, p.ChildCase)
	if err == nil && (child.ParentCase != g.c.ID || child.Zone != g.c.Zone) {
		return nil, errors.New("handoff case identity conflict")
	}
	return child, err
}

func (g *peerGroup) moveChild(ctx context.Context, p PeerWork, state caseflow.HillState) error {
	if p.ChildCase == "" {
		return nil
	}
	for {
		c, events, err := g.svc.LoadCaseWithEvents(ctx, p.ChildCase)
		if err != nil {
			return err
		}
		if c.ParentCase != g.c.ID || c.Zone != g.c.Zone {
			return errors.New("handoff case identity conflict")
		}
		if c.Aborted || c.State == caseflow.Closed {
			return errors.New("handoff case is closed")
		}
		if c.HandoffResult != nil || (c.State == state && p.Status != "returned") {
			return nil
		}
		move := hillMovedPayload{From: c.State, To: state}
		if p.Status == "returned" {
			move.HandoffResult = &caseflow.HandoffResult{Text: p.Result, Commit: p.SHA, Failed: p.Failed}
		}
		raw, err := json.Marshal(move)
		if err != nil {
			return err
		}
		err = g.svc.appendCaseIfSeq(ctx, c.ID, events[len(events)-1].Seq, ledger.Event{CaseID: c.ID, Zone: c.Zone, Type: ledger.HillMoved, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: raw})
		if !errors.Is(err, port.ErrLedgerSeqConflict) || ctx.Err() != nil {
			return err
		}
	}
}

func (g *peerGroup) launch(st archetype.Seat, p PeerWork, release func(), reserveErr error) {
	g.pending++
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()

		var res peerResult
		if reserveErr == nil {
			res = g.runPeer(st, p)
			release()
		} else {
			p.Status = "returned"
			p.Failed = true
			p.Result = reserveErr.Error()
			if res.err = g.moveChild(g.ctx, p, caseflow.AtRisk); res.err == nil {
				_, _, res.err = g.record(g.ctx, p, "queued")
			}
			res.work = p
		}
		g.svc.syncPeerArchives(context.WithoutCancel(g.ctx), g.c.ID)
		select {
		case g.results <- res:
		case <-g.ctx.Done():
		}
	}()
}

func (g *peerGroup) runPeer(st archetype.Seat, p PeerWork) peerResult {
	s, ctx := g.svc, g.ctx
	c, childErr := g.ensureChild(ctx, p)
	if childErr != nil {
		return peerResult{p, childErr}
	}
	prior := "queued"
	attempt, _ := ctx.Value(verificationAttemptKey{}).(*verificationAttempt)
	recovering := attempt != nil && attempt.Retry > 0 && g.c.VerificationTarget != nil
	run := func() error {
		writable := p.Kind != "verify" && p.Kind != "consult" && s.CanSeatExecuteCaseAutonomously(st)
		var wc port.Cell
		var release func()
		var err error
		if writable {
			st, err = s.caseWorktreeSeat(ctx, st)
			if err != nil {
				return err
			}
		}
		var branch, reviewRelease string
		var checkpoint caseCheckpoint
		if writable {
			branch, err = s.caseBranch(ctx, c, st.RepoID, "")
			if err != nil {
				return err
			}
			for {
				wc, release, checkpoint, err = s.acquireCaseWorkspace(ctx, c, st, p.ToSession, p.ID, branch)
				if !errors.Is(err, syscall.EWOULDBLOCK) {
					break
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(150 * time.Millisecond):
				}
			}
		} else if st.Zone == zone.Secure && (p.Kind == "verify" || p.Kind == "consult" && g.c.VerificationTarget != nil && st.RepoID != "") {
			// A shared checkout can move while another case is running. Keep the
			// read-only hash guard, but run release reviews on a detached snapshot.
			scope, e := s.worktreeRelease(ctx, c, st.RepoID)
			if e != nil {
				return e
			}
			if scope.EffectiveReleaseBranch() != "" || g.c.VerificationTarget != nil && st.RepoID != "" {
				branch = scope.EffectiveReleaseBranch()
				reviewRelease = scope.ReleaseID
				sha := scope.Deployment.CandidateSHA
				if s.cells == nil || !isHexCommitSHA(sha) || st.RepoID == "" || st.Folder != "" || st.RepoID != p.Repo {
					return errors.New("읽기 전용 피어의 관리 저장소와 릴리즈 후보 SHA를 확인하세요")
				}
				wc, err = s.cells.CreateVerifyCell(ctx, port.Cell{ID: p.ID, Zone: st.Zone, RepoID: st.RepoID, RepoBacked: true, BaseSHA: sha, HeadSHA: sha})
				release = func() { _ = s.cells.Cleanup(context.WithoutCancel(ctx), wc) }
				if err == nil {
					if e = s.checkPeerCheckout(ctx, wc, scope, sha, sha); e != nil {
						release()
						return e
					}
				}
			} else {
				wc.Path, _, release, err = s.preparePersistentSeatSessionWorkspace(ctx, st, p.ToSession, p.ID)
			}
		} else {
			wc.Path, _, release, err = s.preparePersistentSeatSessionWorkspace(ctx, st, p.ToSession, p.ID)
		}
		if err != nil {
			return err
		}
		defer release()
		if err := s.checkZoneAllowedByTier(st.Zone); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		ep, err := s.resolveSeatEndpoint(st.Zone, st.EndpointProfile)
		if err != nil {
			return err
		}
		if err := s.adoptLegacySessionHome(st, p.ToSession); err != nil {
			return err
		}
		previousRevision := p.Revision
		p.Revision = wc.HeadSHA
		if p.Revision == "" && st.Zone == zone.Secure && s.repository.Read != nil {
			if raw, e := s.repository.Read.Head(ctx, wc.Path); e == nil {
				p.Revision = raw
			}
		}
		if target := g.c.VerificationTarget; target != nil {
			if p.verificationInputMismatch(target.CandidateSHA) {
				return errors.New("동료 검증 입력과 릴리즈 후보 SHA 불일치")
			}
			p.CandidateSHA = target.CandidateSHA
		}
		if recovering {
			if previousRevision != "" && previousRevision != p.Revision {
				return errors.New("재개 전 동료 검증 기준 변경")
			}
			if err := s.checkVerificationPeerDispatch(ctx, g.c, c, p, *attempt); err != nil {
				return err
			}
		}
		if writable && wc.RepoBacked {
			scope, err := s.worktreeRelease(ctx, c, st.RepoID)
			if err != nil {
				return err
			}
			if scope.EffectiveReleaseBranch() != "" {
				conn, _, ok := s.findPRConnectorForRepo(ctx, c.WorkspaceID, st.RepoID)
				if !ok {
					return fmt.Errorf("피어 PR 커넥터 확인 필요")
				}
				p.Repo = st.RepoID
				p.Publication = &PeerPublication{Connector: conn.Name(), Repository: conn.Target(), Release: scope.ReleaseID, Branch: branch, Candidate: scope.Deployment.CandidateSHA}
			}
		}
		p.Status = "running"
		if _, ok, e := g.record(ctx, p, prior); e != nil || !ok {
			return errors.New("unable to claim peer work")
		}
		prior = "running"
		if err := g.moveChild(ctx, p, caseflow.CellRunning); err != nil {
			return err
		}
		basePrompt := BuildPeerHandoffPrompt(c.ID, g.c.ID, p)
		if p.CandidateSHA != "" {
			basePrompt += fmt.Sprintf("\n검증 후보 SHA %s · 실제 입력 HEAD %s", p.CandidateSHA, firstNonEmptyStr(p.Revision, "확인되지 않음"))
		}
		if recovering {
			basePrompt += "\n후보 " + g.c.VerificationTarget.CandidateSHA + "의 읽기 전용 검증입니다. 기존 세션의 근거와 완료 항목을 보존하고 미완료 항목만 확인하세요."
		}
		if wc.RepoBacked && (writable || p.Kind == "verify" || reviewRelease != "") {
			basePrompt += fmt.Sprintf("\n\nNERV 관리 작업트리 기준: %s @ %s. Git 메타데이터는 하네스가 관리합니다. 직접 checkout, merge, reset하지 말고 기준이 다르면 경로와 SHA를 보고하세요.", branch, p.Revision)
		}
		_, syncBack := s.StageExistingHarnessSession(ctx, st, p.ToSession, wc.Path)
		if st.Delegate == "codex" || st.Delegate == "agy" {
			// Peer work bypasses the normal consult/solve prompt builders.
			// Refresh the scoped file and revoke any stale native grant here too.
			if inst, _ := s.scopedInstructions(st, p.ToSession, c.WorkspaceID, false); inst != "" {
				basePrompt += "\n\n" + inst
			}
		}
		var todoMu sync.Mutex
		var lines todoLineBuffer
		var todos []CaseStep
		var observedChunks strings.Builder
		observe := func(text string) {
			update, snapshot := extractTodoUpdate(text)
			if snapshot || len(update) > 0 {
				if p.ChildCase != "" {
					todos, _ = s.editCaseSteps(c.ID, c.Zone, func(current []CaseStep) []CaseStep {
						if s.runHasExplicitTodos(p.ID) {
							return current
						}
						return mergeTodoUpdate(current, update, snapshot)
					})
				} else {
					todos = mergeTodoUpdate(todos, update, snapshot)
				}
			}
		}
		secrets := s.collectRuntimeSecretLiterals()
		d := s.delegates[st.Delegate]
		var out port.RunOutput
		var before map[string]string
		if writable {
			before = snapshotProtectedCellPaths(wc.Path)
			if err := peerProtectedReadError(before); err != nil {
				return err
			}
		}
		ownedRunIDs := make(map[string]struct{})
		defer s.releaseSteeringLoopRuns(ownedRunIDs)
		for peerTurn := 0; ; peerTurn++ {
			turnRunID := p.ID
			if peerTurn > 0 {
				turnRunID = fmt.Sprintf("%s-n%d", p.ID, peerTurn)
			}
			ownedRunIDs[turnRunID] = struct{}{}
			s.registerSteeringLoopRun(turnRunID)
			claimedSteer, _ := s.claimPendingPeerSteering(c.ID, g.c.ID, st.Zone, st.SeatID, p.ToSession, turnRunID, ownedRunIDs)
			turnPrompt := basePrompt
			if claimedSteer != "" {
				turnPrompt += "\n\n" + claimedSteer
			}
			runCtx, finish := s.registerActiveRun(ctx, ActiveRunInfo{Model: st.Model, WorkspaceID: firstNonEmptyStr(c.WorkspaceID, g.c.WorkspaceID), RunID: turnRunID, CaseID: c.ID, TaskID: p.ID, SeatID: st.SeatID, SessionID: p.ToSession, Delegate: st.Delegate, Zone: c.Zone, Mode: "peer", RequestSummary: p.Request, RequestPrompt: turnPrompt})
			// Recheck after registration so a concurrent close either cancels this
			// run or is observed before the delegate starts.
			if err := g.checkParent(runCtx); err != nil {
				finish()
				return err
			}
			outFn := func(chunk string) {
				s.UpdateActiveRunOutput(turnRunID, chunk)
				todoMu.Lock()
				defer todoMu.Unlock()
				if observedChunks.Len() < maxLiveRunOutputBytes {
					rem := maxLiveRunOutputBytes - observedChunks.Len()
					if len(chunk) > rem {
						observedChunks.WriteString(chunk[:rem])
					} else {
						observedChunks.WriteString(chunk)
					}
				}
				for _, record := range lines.feed(chunk) {
					observe(zone.RedactSecrets(record, secrets...))
				}
			}
			var turnOut port.RunOutput
			turnOut, err = s.withCasePeers(runCtx, c, st, p.ToSession, p.ID, turnRunID, wc, turnPrompt, func(turnCtx context.Context, message string) (port.RunOutput, error) {
				onQ := s.nativeCaseQuestion(c, st.SeatID, p.ToSession, p.ID, turnRunID)
				if writable {
					return d.Execute(turnCtx, port.ExecuteRequest{StartDir: st.StartDir, ResidentSession: s.writableSessionProvider(st) != nil, RunID: turnRunID, CellPath: wc.Path, Zone: st.Zone, DirectPrompt: message, Task: pact.Task{Seat: st.SeatID, TaskID: p.ID, SessionID: p.ToSession, Zone: st.Zone}, MaxCostUSD: c.Appetite.MaxCostUSD, Endpoint: ep, Model: st.Model, OnOutput: outFn, OnQuestion: onQ})
				} else {
					return d.Consult(turnCtx, port.ConsultRequest{StartDir: st.StartDir, RunID: turnRunID, SeatID: st.SeatID, SessionID: p.ToSession, Workdir: wc.Path, Zone: st.Zone, Prompt: message, Endpoint: ep, Model: st.Model, OnOutput: outFn, OnQuestion: onQ})
				}
			})
			if writable {
				after := snapshotProtectedCellPaths(wc.Path)
				if inspectErr := peerProtectedReadError(after); inspectErr != nil {
					finish()
					return inspectErr
				}
				if changed := compareProtectedCellPaths(wc.Path, before, after); len(changed) > 0 {
					finish()
					return fmt.Errorf("peer modified a protected path: %q. 보호 경로를 제외하고 재할당하거나 관리자에게 변경 승인을 요청하세요", changed)
				}
			}
			liveTail := strings.TrimSpace(s.ActiveRunOutputSnapshot(turnRunID))
			excerpt := strings.TrimSpace(turnOut.Text)
			if excerpt == "" {
				excerpt = liveTail
			}
			if excerpt == "" && err != nil {
				excerpt = err.Error()
			}
			if turnOut.TokensUsed > 0 || turnOut.DurationMS > 0 || turnOut.CacheUsage != nil || excerpt != "" || err != nil {
				peerStatus := OutputStatusCompleted
				if err != nil {
					peerStatus = OutputStatusFailed
				} else if turnOut.NeedsUserInput {
					peerStatus = OutputStatusAwaitingInput
				}
				_ = s.RecordCaseAgentOutput(c.Zone, CaseAgentOutputEntry{
					RunID:          turnRunID,
					CaseID:         c.ID,
					TaskID:         p.ID,
					SeatID:         st.SeatID,
					SessionID:      p.ToSession,
					Delegate:       st.Delegate,
					Zone:           st.Zone,
					Mode:           "peer",
					Status:         peerStatus,
					RuntimeError:   errorMessage(err),
					RequestSummary: p.Request,
					RequestPrompt:  turnPrompt,
					Excerpt:        excerpt,
					TokensUsed:     turnOut.TokensUsed,
					CacheUsage:     turnOut.CacheUsage,
					DurationMS:     turnOut.DurationMS,
				})
			}
			if err == nil {
				s.markCaseSteeringApplied(c.ID, st.Zone, turnRunID)
				if g.c.ID != c.ID {
					s.markCaseSteeringApplied(g.c.ID, st.Zone, turnRunID)
				}
			}
			finish()

			out.Text = turnOut.Text
			out.ModelFamily = turnOut.ModelFamily
			out.NeedsUserInput = turnOut.NeedsUserInput
			out.QuestionText = turnOut.QuestionText
			out.TokensUsed += turnOut.TokensUsed
			out.DurationMS += turnOut.DurationMS
			if turnOut.CacheUsage != nil {
				out.CacheUsage = turnOut.CacheUsage
			}
			if err != nil {
				return err
			}
			if !out.NeedsUserInput && peerTurn < maxFollowUpNudgeTurns && s.hasPendingPeerSteering(c.ID, g.c.ID, st.Zone, st.SeatID, p.ToSession, ownedRunIDs) {
				continue
			}
			break
		}
		s.releaseSteeringLoopRuns(ownedRunIDs)
		if syncBack != nil {
			syncBack()
		}
		p.Result = strings.TrimSpace(out.Text)
		if reviewRelease != "" && wc.RepoBacked {
			current, e := s.worktreeRelease(ctx, c, st.RepoID)
			if e != nil || current.ReleaseID != reviewRelease || current.EffectiveReleaseBranch() != branch || current.Deployment.CandidateSHA != p.Revision {
				return errors.New("읽기 전용 검증 중 릴리즈 대상 또는 후보 변경")
			}
			if err := s.checkPeerCheckout(ctx, wc, current, p.Revision, p.Revision); err != nil {
				return err
			}
		}
		if out.NeedsUserInput {
			return fmt.Errorf("동료에게 추가 입력이 필요합니다. %s %s", out.QuestionText, p.Result)
		}
		todoMu.Lock()
		observe(zone.RedactSecrets(string(lines.pending), secrets...))
		observe(zone.RedactSecrets(p.Result, secrets...))
		if p.ChildCase != "" {
			todos = s.ListCaseSteps(c.ID, c.Zone, c.Zone)
		}
		reason := unfinishedTodoReason(todos)
		todoMu.Unlock()
		if reason != "" {
			return errors.New(reason)
		}
		fresh, e := s.LoadCase(ctx, c.ID)
		if e != nil {
			return e
		}
		if fresh.Aborted || fresh.State == caseflow.Closed {
			return errors.New("handoff case is closed")
		}
		if writable && wc.RepoBacked {
			if err := g.checkParent(ctx); err != nil {
				return err
			}
			s.cleanEphemeralHarnessBookkeeping(ctx, wc.Path)
			if p.Publication == nil {
				if scope, e := s.worktreeRelease(ctx, fresh, st.RepoID); e != nil || scope.EffectiveReleaseBranch() != "" {
					return errors.New("피어 실행 중 릴리즈 범위 변경")
				}
				if err := s.recheckPeerRelease(ctx, fresh, st.RepoID, branch, wc); err != nil {
					return err
				}
			}
			committed, changed, e := s.cells.CommitWorkCell(ctx, wc, "nerv: "+p.ID)
			if e != nil {
				return e
			}
			if changed {
				p.SHA = committed.HeadSHA
				if p.Publication != nil {
					if e := checkpoint.record(context.WithoutCancel(ctx), s, g.c, committed); e != nil {
						return e
					}
					p.Result = s.redactObservabilityText(p.Result)
					if _, ok, e := g.record(ctx, p, "running"); e != nil || !ok {
						return fmt.Errorf("피어 커밋 인계 기록 확인 필요: %s", p.SHA)
					}
					if e := g.publishPeer(ctx, fresh, st, &p); e != nil {
						return fmt.Errorf("수정 %s 보존 · 저장소 관리자에게 분기·중복과 부모 PR 대조 요청 후 기존 케이스에서 재개: %w", p.SHA, e)
					}
					if _, ok, e := g.record(context.WithoutCancel(ctx), p, "running"); e != nil || !ok {
						return errors.New("부모 PR 인계 기록 실패")
					}
					if e := checkpoint.record(ctx, s, g.c, port.Cell{}); e != nil {
						return e
					}
				} else {
					mergeLock := s.consultSessionLock("peer-merge\x00" + st.RepoID + "\x00" + branch)
					mergeLock.Lock()
					defer mergeLock.Unlock()
					integration, e := s.createRepoIntegrationCell(ctx, st.RepoID, p.ID, branch)
					if e != nil {
						return e
					}
					defer s.cells.Cleanup(context.WithoutCancel(ctx), integration)
					merged, e := s.cells.MergeIntoIntegration(ctx, integration, p.SHA, "nerv: integrate "+p.ID)
					if e != nil {
						return e
					}
					if e = s.advanceRepoBranch(ctx, st.RepoID, branch, merged); e != nil {
						return e
					}
					p.SHA = merged
				}
			}
		}
		if p.Result == "" && p.SHA == "" {
			return errors.New("peer returned no result")
		}
		var diffStat string
		if p.Revision != "" && p.SHA != "" && p.Revision != p.SHA && s.repository.Read != nil && wc.RepoBacked && wc.Path != "" {
			if rawDiff, dErr := s.repository.Read.DiffStat(ctx, wc.Path, p.Revision, p.SHA); dErr == nil {
				diffStat = rawDiff
			}
		}
		todoMu.Lock()
		streamSnapshot := observedChunks.String()
		todoMu.Unlock()
		p.Observed = BuildPeerObservedEvidence(p.ChildCase, p.Revision, p.SHA, diffStat, streamSnapshot, func(raw string) string {
			return s.redactObservabilityText(zone.RedactSecrets(raw, secrets...))
		})
		return nil
	}
	if err := run(); err != nil {
		// A failed recheck (including an unreadable run file) is not a
		// completed worker. Leave the unclaimed request for reconciliation.
		if recovering && prior == "queued" {
			return peerResult{p, err}
		}
		// Keep the worker's answer when integration or delivery fails afterwards.
		if p.Result != "" && !strings.Contains(err.Error(), p.Result) {
			p.Result = err.Error() + "\n" + p.Result
		} else {
			p.Result = err.Error()
		}
		p.Failed = true
	}
	p.Status = "returned"
	p.Result = g.svc.redactObservabilityText(p.Result)
	EvaluatePeerEvidence(&p)
	ctx = context.WithoutCancel(ctx)
	state := caseflow.Verified
	if p.Failed {
		state = caseflow.AtRisk
	}
	if prior == "queued" { // Only the worker that owns the claim may finish this request.
		saved, claimed, e := g.record(ctx, p, prior)
		if e != nil || !claimed {
			return peerResult{saved, errors.New("peer work claim changed")}
		}
		return peerResult{p, g.moveChild(ctx, p, state)}
	}
	if err := g.moveChild(ctx, p, state); err != nil {
		return peerResult{p, err}
	}
	_, ok, err := g.record(ctx, p, prior)
	if err == nil && !ok {
		err = errors.New("peer work claim changed")
	}
	return peerResult{p, err}
}

// The owner can continue working after request_work returns. Deliver results as
// they arrive, but only between native turns on the owner's original session.
func (s *Service) withCasePeers(ctx context.Context, c *caseflow.Case, seat archetype.Seat, session, step, runID string, cell port.Cell, prompt string, call func(context.Context, string) (port.RunOutput, error)) (result port.RunOutput, turnErr error) {
	if seat.Zone != c.Zone {
		out, err := executeWorkAttempt(ctx, func(c context.Context) (port.RunOutput, error) { return call(c, prompt) })
		return out, s.caseTurnError(ctx, runID, out, err)
	}
	remaining := c.Appetite.MaxMinutes - c.Appetite.SpentMinutes
	if remaining <= 0 {
		return port.RunOutput{}, errCaseTimeExhausted
	}
	life, cancel := context.WithTimeoutCause(ctx, time.Duration(remaining)*time.Minute, errCaseTimeExhausted)
	defer func() {
		if turnErr != nil && errors.Is(context.Cause(life), errCaseTimeExhausted) {
			turnErr = errCaseTimeExhausted
		}
	}()
	g := &peerGroup{svc: s, c: c, owner: seat, session: session, step: step, runID: runID, cell: cell, request: prompt, ctx: life, results: make(chan peerResult)}
	for _, st := range s.ListCaseSteps(c.ID, c.Zone, c.Zone) {
		if st.StepID == step {
			g.stepGeneration, g.boundStep = st.OwnerGeneration, true
			break
		}
	}
	defer func() { g.mu.Lock(); g.closed = true; g.mu.Unlock(); cancel(); g.wg.Wait() }()
	events, err := s.store.ReadCase(life, c.ID, 0)
	if err != nil {
		return port.RunOutput{}, err
	}
	var recovered []PeerWork
	for _, p := range CasePeerWork(events) {
		if p.Step != step || p.From != seat.SeatID || p.FromSession != session {
			continue
		}
		if resume, _ := ctx.Value(peerResumeKey{}).(string); resume == c.ID && p.Publication != nil && p.SHA != "" && (p.Status == "delivered" || p.Status == "uncertain") && s.peerNeedsReview(life, c, p) {
			if err := g.resumePeerPublication(life, &p); err != nil {
				return port.RunOutput{}, err
			}
			raw, _ := json.Marshal(p)
			prompt += "\n기존 피어 수정의 재개 결과입니다. 기존 실패 이력과 구분하여 검토하세요.\n" + string(raw)
		}
		switch p.Status {
		case "remote_pending":
			if g.usesAsyncRemote() {
				g.mu.Lock()
				g.remotePending++
				g.mu.Unlock()
			} else {
				g.launchRemote(p)
			}
		case "queued":
			seats, e := s.ListSeats(life, c.Zone)
			if e != nil {
				return port.RunOutput{}, e
			}
			st, ok := seats[p.To]
			if !ok || st.Zone != c.Zone || st.RepoID != p.Repo || s.delegates[st.Delegate] == nil {
				return port.RunOutput{}, errors.New("queued peer assignment is no longer available")
			}
			if _, err := g.ensureChild(life, p); err != nil {
				return port.RunOutput{}, err
			}
			release, reserveErr := g.reserve(p)
			g.launch(st, p, release, reserveErr)
		case "returned":
			// A crash may leave only the parent copy of the result. Repair the
			// local child before delivery, without overwriting a durable result.
			if a, _ := ctx.Value(verificationAttemptKey{}).(*verificationAttempt); a != nil && a.Retry > 0 && c.VerificationTarget != nil && p.Node == "" {
				state := caseflow.Verified
				if p.Failed {
					state = caseflow.AtRisk
				}
				if err := g.moveChild(life, p, state); err != nil {
					return port.RunOutput{}, err
				}
			}
			recovered = append(recovered, p)
		case "running", "delivering":
			// A process can die after submitting a native turn but before recording its
			// outcome. Report the uncertainty instead of replaying a side-effecting turn.
			prior := p.Status
			for _, active := range s.ListActiveRuns(c.Zone) {
				if active.RunID == p.ID || (p.ChildCase != "" && active.CaseID == p.ChildCase && active.TaskID == p.ID) {
					return port.RunOutput{}, fmt.Errorf("동료 작업 %s이 이미 실행 중입니다", p.ID)
				}
			}
			if prior == "running" && p.ChildCase != "" {
				child, e := s.LoadCase(life, p.ChildCase)
				if e != nil {
					return port.RunOutput{}, e
				}
				if result := child.HandoffResult; result != nil {
					p.Status = "returned"
					p.Result = result.Text
					p.SHA = result.Commit
					p.Failed = result.Failed
					saved, ok, e := g.record(life, p, prior)
					if e != nil {
						return port.RunOutput{}, e
					}
					if ok {
						recovered = append(recovered, saved)
					}
					continue
				}
				if e := g.moveChild(life, p, caseflow.AtRisk); e != nil {
					return port.RunOutput{}, e
				}
			}
			p.Status = "uncertain"
			p.Failed = true
			saved, updated, e := g.record(life, p, prior)
			if e != nil {
				return port.RunOutput{}, e
			}
			if updated {
				prompt += fmt.Sprintf("\n동료 작업 %s의 이전 %s 상태에서 실행이 중단되어 완료 여부가 확인되지 않았습니다. 기존 세션 이력을 확인해 주세요.", saved.ID, prior)
			}

		}
	}
	var delivery *PeerWork
	claimDelivery := func(p *PeerWork) (string, error) {
		if target := c.VerificationTarget; target != nil {
			if err := s.checkConsultationTarget(life, c, false); err != nil {
				return "", err
			}
			if !p.Failed && p.verificationInputMismatch(target.CandidateSHA) {
				return "", errors.New("동료 검증 입력과 릴리즈 후보 SHA 불일치")
			}
		}
		p.Status = "delivering"
		_, ok, err := g.record(life, *p, "returned")
		if err != nil {
			return "", err
		}
		if !ok {
			return "", errors.New("cannot claim peer result for delivery")
		}
		if p.Publication != nil && p.Publication.PR > 0 {
			g.verifyPeerPublication(life, p)
			if _, ok, e := g.record(life, *p, "delivering"); e != nil || !ok {
				return "", errors.New("피어 검증 결과 저장 실패")
			}
		}
		raw, err := json.Marshal(p)
		return fmt.Sprintf("케이스 %s의 동료 작업 결과입니다. 결과를 반영하고 남은 작업을 계속하세요.\n%s", c.ID, raw), err
	}
	if len(recovered) > 0 {
		delivery = &recovered[0]
		recovered = recovered[1:]
		message, e := claimDelivery(delivery)
		if e != nil {
			return port.RunOutput{}, e
		}
		prompt += "\n\n" + message
	}
	var tokens int
	var duration int64
	var cache port.CacheUsage
	measuredCache := false
	setWaiting := func(waiting bool) {
		s.activeRunsMu.Lock()
		ent, ok := s.activeRuns[runID]
		if ok {
			ent.info.WaitingForPeers = waiting
			s.activeRuns[runID] = ent
		}
		s.activeRunsMu.Unlock()
		if ok {
			s.persistActiveRunIfLive(runID, ent.runFile)
			s.notifyRuntimeChange(c.Zone)
		}
	}

	onboardingDoneInLoop := strings.Contains(prompt, "[NERV 시스템 작업 프로토콜 온보딩 - rev ")
	for {
		turnCtx, end := context.WithCancel(port.WithPeerTools(life, g.tool))
		history, readErr := s.store.ReadCase(life, c.ID, 0)
		if readErr != nil {
			end()
			return port.RunOutput{}, readErr
		}
		turnPrompt := prompt + s.completionHistory(life, c, completionTurn{seat.SeatID, session, step, cell}, history).prompt()
		markOnboardingDelivered := func() {}
		if !onboardingDoneInLoop {
			var onboardingForTurn string
			onboardingForTurn, markOnboardingDelivered = s.nervOnboardingForTurn(seat, session, false)
			if onboardingForTurn != "" {
				turnPrompt = onboardingForTurn + "\n\n" + turnPrompt
			}
		}
		out, err := executeWorkAttempt(turnCtx, func(ctx context.Context) (port.RunOutput, error) {
			return s.roleTurn(ctx, seat, session, turnPrompt, call)
		})
		err = s.caseTurnError(turnCtx, runID, out, err)
		end()
		if err == nil {
			markOnboardingDelivered()
			onboardingDoneInLoop = true
		}
		duration += out.DurationMS
		out.DurationMS = duration
		if out.CacheUsage != nil {
			measuredCache = true
			cache.InputTokens += out.CacheUsage.InputTokens
			cache.ReadTokens += out.CacheUsage.ReadTokens
			cache.OutputTokens += out.CacheUsage.OutputTokens
			if out.CacheUsage.LastInputTokens > 0 {
				cache.LastInputTokens = out.CacheUsage.LastInputTokens
			}
		}
		if measuredCache {
			value := cache
			out.CacheUsage = &value
		}
		tokens += out.TokensUsed
		out.TokensUsed = tokens
		if err != nil {
			return out, err
		}
		if delivery != nil {
			delivery.Status = "delivered"
			if _, _, err = g.record(life, *delivery, "delivering"); err != nil {
				return out, err
			}
			s.syncPeerArchives(life, c.ID)
			delivery = nil
		}
		g.mu.Lock()
		pending := g.pending
		remotePending := g.remotePending
		g.mu.Unlock()
		if pending == 0 && len(recovered) == 0 || out.NeedsUserInput {
			if pending == 0 && len(recovered) == 0 && remotePending > 0 && !out.NeedsUserInput {
				out.AwaitingRemotePeer = true
			}
			return out, nil
		}
		setWaiting(true)
		if len(recovered) > 0 {
			delivery = &recovered[0]
			recovered = recovered[1:]
		} else {
			select {
			case <-life.Done():
				return out, life.Err()
			case result := <-g.results:
				if result.err != nil {
					return out, result.err
				}
				g.mu.Lock()
				g.pending--
				g.mu.Unlock()
				delivery = &result.work
			}
		}

		setWaiting(false)
		prompt, err = claimDelivery(delivery)
		if err != nil {
			return out, err
		}
	}
}
