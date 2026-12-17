package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"os/exec"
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
	case "get_assignment":
		return g.assignment(ctx)
	case "list_handoffs":
		events, err := g.svc.store.ReadCase(ctx, g.c.ID, 0)
		if err != nil {
			return nil, err
		}
		return CasePeerWork(events), nil
	case "submit_result":
		return g.submitResult(ctx, args)
	}
	if method == "list_todos" || method == "update_todos" {
		return g.manageTodos(method, args)
	}
	systemCtx := ctx
	if g.c.WorkspaceID != "" {
		systemCtx = WithMCPCallerScope(ctx, MCPCallerScope{WorkspaceID: g.c.WorkspaceID, Role: "operator"})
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
	run := func() error {
		writable := s.CanSeatExecuteCaseAutonomously(st)
		var wc port.Cell
		var release func()
		var err error
		if writable {
			st, err = s.caseWorktreeSeat(ctx, st)
			if err != nil {
				return err
			}
		}
		branch := s.ResolveDefaultBranchForRepo(st.RepoID)
		if writable {
			for {
				wc, release, _, err = s.acquireCaseWorkspace(ctx, c, st, p.ToSession, p.ID, branch)
				if !errors.Is(err, syscall.EWOULDBLOCK) {
					break
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(150 * time.Millisecond):
				}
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
		p.Revision = wc.HeadSHA
		if p.Revision == "" && st.Zone == zone.Secure {
			if raw, e := exec.CommandContext(ctx, "git", "-C", wc.Path, "rev-parse", "--verify", "HEAD").Output(); e == nil {
				p.Revision = strings.TrimSpace(string(raw))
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
		_, syncBack := s.StageExistingHarnessSession(ctx, st, p.ToSession, wc.Path)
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
			runCtx, finish := s.registerActiveRun(ctx, ActiveRunInfo{WorkspaceID: firstNonEmptyStr(c.WorkspaceID, g.c.WorkspaceID), RunID: turnRunID, CaseID: c.ID, TaskID: p.ID, SeatID: st.SeatID, SessionID: p.ToSession, Delegate: st.Delegate, Zone: c.Zone, Mode: "peer", RequestSummary: p.Request, RequestPrompt: turnPrompt})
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
			if writable && len(diffProtectedCellPaths(wc.Path, before)) > 0 {
				finish()
				return errors.New("peer modified a protected path")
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
				peerStatus := "completed"
				if err != nil {
					peerStatus = "failed"
				} else if turnOut.NeedsUserInput {
					peerStatus = "awaiting_input"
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
			cleanEphemeralHarnessBookkeeping(wc.Path)
			committed, changed, e := s.cells.CommitWorkCell(ctx, wc, "nerv: "+p.ID)
			if e != nil {
				return e
			}
			if changed {
				p.SHA = committed.HeadSHA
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
		if p.Result == "" && p.SHA == "" {
			return errors.New("peer returned no result")
		}
		var diffStat string
		if p.Revision != "" && p.SHA != "" && p.Revision != p.SHA && wc.RepoBacked && wc.Path != "" {
			if rawDiff, dErr := exec.CommandContext(ctx, "git", "-C", wc.Path, "diff", "--stat", p.Revision+".."+p.SHA).Output(); dErr == nil {
				diffStat = strings.TrimSpace(string(rawDiff))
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
		p.Result = err.Error()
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
		return call(ctx, prompt)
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
			recovered = append(recovered, p)
		case "running", "delivering":
			// A process can die after submitting a native turn but before recording its
			// outcome. Report the uncertainty instead of replaying a side-effecting turn.
			prior := p.Status
			for _, active := range s.ListActiveRuns(c.Zone) {
				if active.RunID == p.ID {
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
		p.Status = "delivering"
		_, ok, err := g.record(life, *p, "returned")
		if err != nil {
			return "", err
		}
		if !ok {
			return "", errors.New("cannot claim peer result for delivery")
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
		turnPrompt := prompt
		markOnboardingDelivered := func() {}
		if !onboardingDoneInLoop {
			var onboardingForTurn string
			onboardingForTurn, markOnboardingDelivered = s.nervOnboardingForTurn(seat, session, false)
			if onboardingForTurn != "" {
				turnPrompt = onboardingForTurn + "\n\n" + turnPrompt
			}
		}
		out, err := s.roleTurn(turnCtx, seat, session, turnPrompt, call)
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

// ConfigureRemotePeers is called at server startup before accepting assignments.
func (s *Service) ConfigureRemotePeers(peers port.RemotePeers) { s.remotePeers = peers }

// SetRemoteResumeCallback overrides how a case is resumed after an asynchronous
// remote handoff reply arrives (defaults to launching SolveCaseAutonomously).
func (s *Service) SetRemoteResumeCallback(fn func(caseID, seatID, sessionID string)) {
	s.peerMu.Lock()
	s.remoteResumeFn = fn
	s.peerMu.Unlock()
}

func (g *peerGroup) usesAsyncRemote() bool {
	if g == nil || g.svc == nil || g.svc.remotePeers == nil {
		return false
	}
	_, hasSubmit := g.svc.remotePeers.(port.RemoteSubmitter)
	_, hasPoll := g.svc.remotePeers.(port.RemotePoller)
	return hasSubmit && hasPoll
}

// HandleRemoteHandoffReply ingests an asynchronous remote handoff reply (either from
// B->A mTLS callback push or from the non-blocking Poll fallback), updates the case
// ledger idempotently via CAS, and automatically resumes the waiting case.
func (s *Service) HandleRemoteHandoffReply(ctx context.Context, reply port.RemoteReply) (bool, error) {
	caseID := strings.TrimSpace(reply.Parent)
	if caseID == "" || strings.TrimSpace(reply.ID) == "" || strings.TrimSpace(reply.Node) == "" {
		return false, errors.New("incomplete remote reply identity")
	}
	c, err := s.LoadCase(ctx, caseID)
	if err != nil || c == nil {
		return false, fmt.Errorf("load case %s for remote reply: %w", caseID, err)
	}
	if reply.Zone != "" && c.Zone != reply.Zone {
		return false, errors.New("remote reply zone mismatch")
	}
	var updated PeerWork
	changed := false
	for {
		events, err := s.store.ReadCase(ctx, c.ID, 0)
		if err != nil {
			return false, err
		}
		var current *PeerWork
		for _, pw := range CasePeerWork(events) {
			if pw.ID == reply.ID && pw.Node == reply.Node {
				cp := pw
				current = &cp
				break
			}
		}
		if current == nil || current.Status != "remote_pending" {
			return false, nil
		}
		next := *current
		next.Status = "returned"
		next.ResumePending = !c.Aborted && c.State != caseflow.Closed && c.State != caseflow.Verified
		next.Failed = reply.Failed || reply.Status != "returned"
		resText := strings.TrimSpace(reply.Result)
		if resText == "" && next.Failed {
			resText = "Remote handoff: " + reply.Status
		}
		next.Result = s.redactObservabilityText(resText)
		if !next.Failed {
			EvaluatePeerEvidence(&next)
		}
		next.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		raw, err := json.Marshal(next)
		if err != nil {
			return false, err
		}
		var lastSeq int64
		if len(events) > 0 {
			lastSeq = events[len(events)-1].Seq
		}
		ev := ledger.Event{
			Type:   ledger.PeerWorkUpdated,
			CaseID: c.ID,
			Zone:   c.Zone,
			Actor:  ledger.Actor{Kind: "peer", ID: reply.Node},
			Data:   raw,
		}
		if err := s.appendCaseIfSeq(ctx, c.ID, lastSeq, ev); err != nil {
			if errors.Is(err, port.ErrLedgerSeqConflict) && ctx.Err() == nil {
				continue
			}
			return false, err
		}
		updated = next
		changed = true
		break
	}
	if !changed {
		return false, nil
	}
	obsStatus := "completed"
	excerpt := fmt.Sprintf("원격 핸드오프 회신 수신 (%s/%s): %s", updated.Node, updated.To, updated.Result)
	if updated.Failed {
		obsStatus = "failed"
		excerpt = fmt.Sprintf("원격 핸드오프 실패/거절 수신 (%s/%s): %s", updated.Node, updated.To, updated.Result)
	}
	_ = s.RecordCaseAgentOutput(c.Zone, CaseAgentOutputEntry{
		RunID:          updated.ID,
		CaseID:         c.ID,
		TaskID:         updated.Step,
		SeatID:         updated.From,
		SessionID:      updated.FromSession,
		Zone:           c.Zone,
		Mode:           "remote_handoff",
		Status:         obsStatus,
		RequestSummary: fmt.Sprintf("%s/%s: %s", updated.Node, updated.To, updated.Request),
		Excerpt:        excerpt,
	})
	s.notifyRuntimeChange(c.Zone)
	s.resumeCaseAfterRemoteReply(c, updated)
	return true, nil
}

const (
	remoteResumeInitialBackoff = 10 * time.Second
	remoteResumeMaxBackoff     = 5 * time.Minute
	remoteResumeMaxAttempts    = 5
)

type pendingRemoteResume struct {
	caseID      string
	seatID      string
	sessionID   string
	lastErr     string
	failedAt    time.Time
	nextRetryAt time.Time
	attempts    int
	inFlight    bool
}

func (s *Service) remoteResumeNowLocked() time.Time {
	if s.remoteResumeNowFn != nil {
		return s.remoteResumeNowFn()
	}
	return time.Now()
}

func remoteResumeBackoff(attempts int) time.Duration {
	if attempts <= 1 {
		return remoteResumeInitialBackoff
	}
	d := remoteResumeInitialBackoff
	for i := 1; i < attempts; i++ {
		if d >= remoteResumeMaxBackoff/2 {
			return remoteResumeMaxBackoff
		}
		d *= 2
	}
	if d > remoteResumeMaxBackoff {
		return remoteResumeMaxBackoff
	}
	return d
}

func isPermanentRemoteResumeError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrCaseFinalized) ||
		errors.Is(err, zone.ErrInvalidZone) ||
		errors.Is(err, zone.ErrZoneWriteDownDenied) ||
		errors.Is(err, os.ErrNotExist) ||
		errors.Is(err, os.ErrPermission) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"unknown seat",
		"not registered",
		"delegate not configured",
		"no delegate",
		"invalid seat",
		"already verified",
		"already closed",
		"case aborted",
		"zone mismatch",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

func (s *Service) escalateRemoteResumeFailure(ctx context.Context, caseID, seatID, sessID string, attempts int, cause error, permanent bool) {
	if s.store == nil || strings.TrimSpace(caseID) == "" {
		return
	}
	c, err := s.LoadCase(ctx, caseID)
	if err != nil || c == nil || c.Aborted || c.State == caseflow.Closed || c.State == caseflow.Verified || hasUnresolvedBlockingDecision(c) {
		return
	}
	var reason string
	if permanent {
		reason = fmt.Sprintf("원격 핸드오프 회신 후 자동 재개가 영구 오류로 중단되었습니다 (시도 %d회): %v", attempts, cause)
	} else {
		reason = fmt.Sprintf("원격 핸드오프 회신 후 자동 재개가 최대 재시도 한도(%d회)에 도달해 중단되었습니다: %v", attempts, cause)
	}
	_, _ = s.escalateAutonomousSolveFailure(ctx, c, archetype.Seat{SeatID: seatID}, sessID, 0, reason)
	s.notifyRuntimeChange(c.Zone)
}

func (s *Service) recordFailedRemoteResume(caseID, seatID, sessID string, err error) {
	if err == nil {
		return
	}
	permanent := isPermanentRemoteResumeError(err)

	s.peerMu.Lock()
	if s.pendingRemoteResumes == nil {
		s.pendingRemoteResumes = make(map[string]pendingRemoteResume)
	}
	prev := s.pendingRemoteResumes[caseID]
	attempts := prev.attempts + 1
	if permanent || attempts >= remoteResumeMaxAttempts {
		delete(s.pendingRemoteResumes, caseID)
		s.peerMu.Unlock()
		_ = s.clearRemoteResumePendingInLedger(context.Background(), caseID)
		s.escalateRemoteResumeFailure(context.Background(), caseID, seatID, sessID, attempts, err, permanent)
		return
	}
	now := s.remoteResumeNowLocked()
	backoff := remoteResumeBackoff(attempts)
	s.pendingRemoteResumes[caseID] = pendingRemoteResume{
		caseID:      caseID,
		seatID:      seatID,
		sessionID:   sessID,
		lastErr:     err.Error(),
		failedAt:    now,
		nextRetryAt: now.Add(backoff),
		attempts:    attempts,
		inFlight:    false,
	}
	s.peerMu.Unlock()
}

func (s *Service) clearPendingRemoteResume(caseID string) {
	s.peerMu.Lock()
	defer s.peerMu.Unlock()
	delete(s.pendingRemoteResumes, caseID)
}

func (s *Service) clearRemoteResumePendingInLedger(ctx context.Context, caseID string) error {
	if s.store == nil || strings.TrimSpace(caseID) == "" {
		return nil
	}
	for {
		events, err := s.store.ReadCase(ctx, caseID, 0)
		if err != nil {
			return err
		}
		var pending []PeerWork
		for _, pw := range CasePeerWork(events) {
			if pw.Node != "" && pw.Status == "returned" && pw.ResumePending {
				pending = append(pending, pw)
			}
		}
		if len(pending) == 0 {
			return nil
		}
		var lastSeq int64
		var caseZone zone.Zone
		if len(events) > 0 {
			lastSeq = events[len(events)-1].Seq
			caseZone = events[0].Zone
		}
		pw := pending[0]
		pw.ResumePending = false
		pw.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		raw, err := json.Marshal(pw)
		if err != nil {
			return err
		}
		ev := ledger.Event{
			Type:   ledger.PeerWorkUpdated,
			CaseID: caseID,
			Zone:   caseZone,
			Actor:  ledger.Actor{Kind: "coordinator", ID: "nerv"},
			Data:   raw,
		}
		if err := s.appendCaseIfSeq(ctx, caseID, lastSeq, ev); err != nil {
			if errors.Is(err, port.ErrLedgerSeqConflict) && ctx.Err() == nil {
				continue
			}
			return err
		}
		if len(pending) == 1 {
			return nil
		}
	}
}

func (s *Service) retryPendingRemoteResumes(ctx context.Context) int {
	if s.store == nil {
		return 0
	}
	candidates := make(map[string]pendingRemoteResume)
	skippedInMem := make(map[string]bool)
	var order []string

	s.peerMu.Lock()
	now := s.remoteResumeNowLocked()
	for cid, ent := range s.pendingRemoteResumes {
		skippedInMem[cid] = true
		if s.remoteResumeInFlight[cid] {
			continue
		}
		if !ent.nextRetryAt.IsZero() && now.Before(ent.nextRetryAt) {
			continue
		}
		candidates[cid] = ent
		order = append(order, cid)
	}
	s.peerMu.Unlock()

	// Recover durable resume_pending handoffs from the case ledger so server restarts
	// never lose post-reply auto-resume retries.
	if caseIDs, err := s.store.ListCases(ctx); err == nil {
		for _, cid := range caseIDs {
			if ctx.Err() != nil {
				break
			}
			if skippedInMem[cid] {
				continue
			}
			s.peerMu.Lock()
			inFlight := s.remoteResumeInFlight[cid]
			s.peerMu.Unlock()
			if inFlight {
				continue
			}
			events, err := s.store.ReadCase(ctx, cid, 0)
			if err != nil {
				continue
			}
			var pendingPW *PeerWork
			for _, pw := range CasePeerWork(events) {
				if pw.Node != "" && pw.Status == "returned" && pw.ResumePending {
					cp := pw
					pendingPW = &cp
				}
			}
			if pendingPW != nil {
				candidates[cid] = pendingRemoteResume{
					caseID:    cid,
					seatID:    pendingPW.From,
					sessionID: pendingPW.FromSession,
				}
				order = append(order, cid)
			}
		}
	}

	retried := 0
	for _, cid := range order {
		if ctx.Err() != nil {
			break
		}
		ent := candidates[cid]
		c, err := s.LoadCase(ctx, ent.caseID)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				s.clearPendingRemoteResume(ent.caseID)
			}
			// Transient lookup errors preserve pendingRemoteResumes and ledger resume_pending for the next poll.
			continue
		}
		if c == nil {
			continue
		}
		if c.Aborted || c.State == caseflow.Closed || c.State == caseflow.Verified || hasUnresolvedBlockingDecision(c) {
			s.clearPendingRemoteResume(ent.caseID)
			_ = s.clearRemoteResumePendingInLedger(ctx, ent.caseID)
			continue
		}
		if s.resumeCaseAfterRemoteReply(c, PeerWork{From: ent.seatID, FromSession: ent.sessionID}) {
			retried++
		}
	}
	return retried
}

func (s *Service) resumeCaseAfterRemoteReply(c *caseflow.Case, pw PeerWork) bool {
	if c == nil {
		return false
	}
	if c.Aborted || c.State == caseflow.Closed || c.State == caseflow.Verified {
		s.clearPendingRemoteResume(c.ID)
		_ = s.clearRemoteResumePendingInLedger(context.Background(), c.ID)
		return false
	}
	seatID := strings.TrimSpace(pw.From)
	if seatID == "" {
		seatID = strings.TrimSpace(c.AssignedSeat)
	}
	sessID := strings.TrimSpace(pw.FromSession)
	if sessID == "" {
		sessID = strings.TrimSpace(c.AssignedSession)
	}
	caseID := c.ID
	caseZone := c.Zone

	s.peerMu.Lock()
	if s.remoteResumeInFlight[caseID] {
		s.peerMu.Unlock()
		return false
	}
	cb := s.remoteResumeFn
	if cb == nil && (seatID == "" || len(s.delegates) == 0) {
		s.peerMu.Unlock()
		return false
	}
	if s.remoteResumeInFlight == nil {
		s.remoteResumeInFlight = make(map[string]bool)
	}
	// Keep pendingRemoteResumes[caseID] intact while in-flight so retry failures preserve prev.attempts.
	s.remoteResumeInFlight[caseID] = true
	prevAttempts := s.pendingRemoteResumes[caseID].attempts
	s.peerMu.Unlock()

	if cb != nil {
		defer func() {
			s.peerMu.Lock()
			delete(s.remoteResumeInFlight, caseID)
			s.peerMu.Unlock()
		}()
		cb(caseID, seatID, sessID)
		s.peerMu.Lock()
		cur, stillPending := s.pendingRemoteResumes[caseID]
		failedDuringCallback := stillPending && cur.attempts > prevAttempts
		if !failedDuringCallback {
			delete(s.pendingRemoteResumes, caseID)
		}
		s.peerMu.Unlock()
		if !failedDuringCallback {
			_ = s.clearRemoteResumePendingInLedger(context.Background(), caseID)
		}
		return true
	}

	go func() {
		defer func() {
			s.peerMu.Lock()
			delete(s.remoteResumeInFlight, caseID)
			s.peerMu.Unlock()
		}()
		runCtx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		if _, err := s.SolveCaseAutonomously(runCtx, AutonomousSolveRequest{
			CaseID:    caseID,
			SeatID:    seatID,
			SessionID: sessID,
		}); err != nil {
			log.Printf("warn: auto-resume case %s after remote handoff reply failed: %v", caseID, err)
			s.recordFailedRemoteResume(caseID, seatID, sessID, err)
			_ = s.RecordCaseAgentOutput(caseZone, CaseAgentOutputEntry{
				CaseID:         caseID,
				TaskID:         "remote_handoff_resume",
				SeatID:         seatID,
				SessionID:      sessID,
				Zone:           caseZone,
				Mode:           "remote_handoff",
				Status:         "failed",
				RuntimeError:   err.Error(),
				RequestSummary: "원격 핸드오프 회신 후 자동 재개 실패 (백오프 후 재시도 또는 수신함 전환)",
				Excerpt:        err.Error(),
			})
			s.notifyRuntimeChange(caseZone)
			return
		}
		s.clearPendingRemoteResume(caseID)
		_ = s.clearRemoteResumePendingInLedger(context.Background(), caseID)
	}()
	return true
}

// PollPendingRemoteHandoffs performs a lightweight, lock-free scan of cases with
// remote_pending handoffs and checks their status via RemotePoller.Poll as a
// fallback when inbound mTLS callback Push cannot reach this node (e.g. behind NAT).
// It also retries any parent cases whose previous post-reply auto-resume failed.
func (s *Service) PollPendingRemoteHandoffs(ctx context.Context) int {
	resumed := s.retryPendingRemoteResumes(ctx)
	poller, ok := s.remotePeers.(port.RemotePoller)
	if !ok || s.store == nil {
		return resumed
	}
	caseIDs, err := s.store.ListCases(ctx)
	if err != nil {
		return resumed
	}
	now := time.Now()
	for _, cid := range caseIDs {
		if ctx.Err() != nil {
			break
		}
		events, err := s.store.ReadCase(ctx, cid, 0)
		if err != nil {
			continue
		}
		var pendingRemotes []PeerWork
		for _, pw := range CasePeerWork(events) {
			if pw.Status == "remote_pending" && pw.Node != "" {
				pendingRemotes = append(pendingRemotes, pw)
			}
		}
		if len(pendingRemotes) == 0 {
			continue
		}
		c, err := s.LoadCase(ctx, cid)
		if err != nil || c == nil || c.Aborted || c.State == caseflow.Closed || c.State == caseflow.Verified {
			continue
		}
		for _, pw := range pendingRemotes {
			deadline, _ := time.Parse(time.RFC3339Nano, pw.Expires)
			if !deadline.IsZero() && now.After(deadline) {
				if applied, _ := s.HandleRemoteHandoffReply(ctx, port.RemoteReply{
					Node:    pw.Node,
					ID:      pw.ID,
					Parent:  c.ID,
					Seat:    pw.To,
					Project: pw.Repo,
					Zone:    c.Zone,
					Status:  "expired",
					Result:  "Remote handoff: expired",
					Failed:  true,
				}); applied {
					resumed++
				}
				continue
			}
			task := port.RemoteRequest{
				Fingerprint: pw.RemoteFingerprint,
				ID:          pw.ID,
				Parent:      c.ID,
				Seat:        pw.To,
				Zone:        c.Zone,
				Project:     pw.Repo,
				Request:     pw.Request,
				Expected:    pw.Expected,
				Expires:     deadline,
			}
			reply, done, pErr := poller.Poll(ctx, pw.Node, task)
			if pErr == nil && done {
				if applied, _ := s.HandleRemoteHandoffReply(ctx, reply); applied {
					resumed++
				}
			}
		}
	}
	return resumed
}

func (g *peerGroup) launchRemote(p PeerWork) {
	g.pending++
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		deadline, err := time.Parse(time.RFC3339Nano, p.Expires)
		if err == nil && g.svc.remotePeers != nil && slices.Contains(g.remoteScopeKeys(), p.Repo) {
			task := port.RemoteRequest{Fingerprint: p.RemoteFingerprint, ID: p.ID, Parent: g.c.ID, Seat: p.To, Zone: g.c.Zone, Project: p.Repo, Request: p.Request, Expected: p.Expected, Expires: deadline}
			p.Result, p.Failed, err = g.svc.remotePeers.Collect(g.ctx, p.Node, task)
		} else {
			err = errors.New("remote route unavailable")
		}
		if g.ctx.Err() != nil {
			return
		}
		if err != nil {
			p.Result = err.Error()
			p.Failed = true
		}
		p.Status = "returned"
		p.Result = g.svc.redactObservabilityText(p.Result)
		if !p.Failed {
			EvaluatePeerEvidence(&p)
		}
		if p.Failed {
			g.recordRemoteObservability(p, "failed", fmt.Sprintf("원격 핸드오프 실패 (%s/%s): %s", p.Node, p.To, p.Result))
		} else {
			g.recordRemoteObservability(p, "completed", fmt.Sprintf("원격 핸드오프 결과 수신 (%s/%s): %s", p.Node, p.To, p.Result))
		}
		saved, _, err := g.record(g.ctx, p, "remote_pending")
		select {
		case g.results <- peerResult{saved, err}:
		case <-g.ctx.Done():
		}
	}()
}

type remotePeerWorkResponse struct {
	PeerWork
	Accepted         bool   `json:"accepted"`
	RemoteStatus     string `json:"remote_status"`
	ApprovalRequired bool   `json:"approval_required"`
	Project          string `json:"project,omitempty"`
	ResolvedFrom     string `json:"resolved_from,omitempty"`
	NextAction       string `json:"next_action"`
}

func buildRemotePeerWorkResponse(p PeerWork, remoteStatus, resolvedFrom string) remotePeerWorkResponse {
	if strings.TrimSpace(remoteStatus) == "" {
		remoteStatus = "pending"
	}
	nextAction := "원격 노드에 정상 접수되었습니다(원격 수신함 승인 대기). 이 케이스에서 지금 독립적으로 처리할 수 있는 남은 작업이 있다면 먼저 마저 수행한 뒤 턴을 종료하세요. 턴이 끝나면 케이스가 대기 상태로 전환되고 좌석 락이 반납되며, 원격 회신이 도착하면 자동으로 재개됩니다."
	if p.Status == "returned" {
		if p.Failed {
			nextAction = "원격 요청이 실패했습니다. 실패 원인을 확인하고 필요 시 같은 key로 재시도하세요."
		} else {
			nextAction = "원격 노드가 즉시 결과를 반환했습니다. 결과 내용을 반영해 작업을 마무리하세요."
		}
	}
	return remotePeerWorkResponse{
		PeerWork:         p,
		Accepted:         !p.Failed,
		RemoteStatus:     remoteStatus,
		ApprovalRequired: true,
		Project:          p.Repo,
		ResolvedFrom:     resolvedFrom,
		NextAction:       nextAction,
	}
}

func (g *peerGroup) recordRemoteObservability(p PeerWork, status, excerpt string) {
	if g == nil || g.svc == nil || g.c == nil {
		return
	}
	_ = g.svc.RecordCaseAgentOutput(g.c.Zone, CaseAgentOutputEntry{
		RunID:          p.ID,
		CaseID:         g.c.ID,
		TaskID:         p.Step,
		SeatID:         g.owner.SeatID,
		SessionID:      g.session,
		Zone:           g.c.Zone,
		Mode:           "remote_handoff",
		Status:         status,
		RequestSummary: fmt.Sprintf("%s/%s: %s", p.Node, p.To, p.Request),
		Excerpt:        g.svc.redactObservabilityText(excerpt),
	})
}

type remoteSeatCandidate struct {
	port.RemoteSeat
	Scope string
}

func (g *peerGroup) collectRemoteCandidates() []remoteSeatCandidate {
	remote := g.svc.remotePeers
	if remote == nil {
		return nil
	}
	var out []remoteSeatCandidate
	seen := map[string]bool{}
	for _, scopeKey := range g.remoteScopeKeys() {
		for _, st := range remote.RemoteSeats(g.c.Zone, scopeKey) {
			k := st.Node + "\x00" + st.Seat
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, remoteSeatCandidate{RemoteSeat: st, Scope: scopeKey})
		}
	}
	return out
}

func normalizePeerWorkKey(rawKey, node, seat, req string) string {
	clean := strings.TrimSpace(rawKey)
	if clean != "" && validSessionIDPattern.MatchString(clean) {
		return clean
	}
	var b strings.Builder
	lastDash := false
	stripped := false
	for _, r := range clean {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-':
			b.WriteRune(r)
			lastDash = false
		default:
			stripped = true
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	slug := strings.Trim(b.String(), "-._")
	seed := clean
	if seed == "" {
		seed = strings.Join([]string{node, seat, req}, "\x00")
	}
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte(seed)))
	if slug == "" {
		return "req-" + sum[:8]
	}
	if len(slug) > 40 {
		slug = strings.TrimRight(slug[:40], "-._")
	}
	if stripped {
		slug = slug + "-" + sum[:6]
	}
	if !validSessionIDPattern.MatchString(slug) {
		return "req-" + sum[:8]
	}
	return slug
}

var peerQueryAliases = map[string][]string{
	"스테이징": {"staging", "stage"},
	"staging": {"스테이징", "stage"},
	"stage": {"staging", "스테이징"},
	"검증": {"verify", "verification", "qa", "test"},
	"verify": {"검증", "verification", "qa"},
	"qa": {"검증", "verify", "test", "quality"},
	"운영": {"prod", "production"},
	"프로덕션": {"prod", "production"},
	"prod": {"production", "운영", "프로덕션"},
	"production": {"prod", "운영", "프로덕션"},
	"배포": {"deploy", "deployment", "release"},
	"deploy": {"배포", "deployment", "release"},
	"보안": {"security", "sec"},
	"security": {"보안", "sec"},
}

var peerQueryStopWords = map[string]bool{
	"agent": true, "에이전트": true, "seat": true, "좌석": true,
	"담당": true, "원격": true, "remote": true, "node": true, "노드": true, "peer": true,
}

func tokenizePeerQuery(q string) []string {
	raw := strings.FieldsFunc(strings.ToLower(strings.TrimSpace(q)), func(r rune) bool {
		switch r {
		case ' ', '\t', '\n', '\r', '-', '_', '/', ',', ':', '(', ')', '[', ']', '.', '·':
			return true
		default:
			return false
		}
	})
	var meaningful []string
	for _, tok := range raw {
		if tok == "" {
			continue
		}
		if !peerQueryStopWords[tok] {
			meaningful = append(meaningful, tok)
		}
	}
	if len(meaningful) > 0 {
		return meaningful
	}
	return raw
}

func scoreRemotePeerCandidate(c remoteSeatCandidate, query string) int {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return 0
	}
	seatL := strings.ToLower(c.Seat)
	envL := strings.ToLower(c.Environment)
	roleL := strings.ToLower(c.Role)
	nodeL := strings.ToLower(c.Node)

	score := 0
	if seatL == q {
		score += 30
	}
	if envL != "" && envL == q {
		score += 12
	}
	if strings.Contains(seatL, q) {
		score += 8
	}
	if envL != "" && strings.Contains(envL, q) {
		score += 7
	}
	if roleL != "" && strings.Contains(roleL, q) {
		score += 6
	}
	if strings.Contains(nodeL, q) {
		score += 4
	}
	for _, tok := range tokenizePeerQuery(q) {
		variants := append([]string{tok}, peerQueryAliases[tok]...)
		matchedTok := false
		for _, v := range variants {
			switch {
			case envL != "" && (envL == v || strings.Contains(envL, v)):
				score += 5
				matchedTok = true
			case strings.Contains(seatL, v):
				score += 5
				matchedTok = true
			case roleL != "" && strings.Contains(roleL, v):
				score += 4
				matchedTok = true
			case strings.Contains(nodeL, v):
				score += 3
				matchedTok = true
			}
			if matchedTok {
				break
			}
		}
	}
	return score
}

func resolveRemotePeerCandidate(candidates []remoteSeatCandidate, nodeHint, seatQuery string) (remoteSeatCandidate, string, []remoteSeatCandidate) {
	filtered := candidates
	if nodeHint != "" {
		filtered = nil
		for _, c := range candidates {
			if strings.EqualFold(c.Node, nodeHint) {
				filtered = append(filtered, c)
			}
		}
	}
	if len(filtered) == 0 {
		return remoteSeatCandidate{}, "", nil
	}
	// 1. Exact seat match (case-sensitive first, then case-insensitive).
	var exact []remoteSeatCandidate
	for _, c := range filtered {
		if c.Seat == seatQuery {
			exact = append(exact, c)
		}
	}
	if len(exact) == 0 {
		for _, c := range filtered {
			if strings.EqualFold(c.Seat, seatQuery) {
				exact = append(exact, c)
			}
		}
	}
	if len(exact) == 1 {
		resFrom := ""
		if nodeHint == "" {
			resFrom = "auto_node:" + exact[0].Node
		} else if exact[0].Seat != seatQuery {
			resFrom = fmt.Sprintf("case_match(%q->%s)", seatQuery, exact[0].Seat)
		}
		return exact[0], resFrom, nil
	}
	if len(exact) > 1 {
		return remoteSeatCandidate{}, "", exact
	}
	// 2. Fuzzy R&R / environment / seat / node token match.
	bestScore := 0
	var best []remoteSeatCandidate
	for _, c := range filtered {
		sc := scoreRemotePeerCandidate(c, seatQuery)
		if sc <= 0 {
			continue
		}
		if sc > bestScore {
			bestScore = sc
			best = []remoteSeatCandidate{c}
		} else if sc == bestScore {
			best = append(best, c)
		}
	}
	if len(best) == 1 {
		return best[0], fmt.Sprintf("rr_match(%q->%s/%s)", seatQuery, best[0].Node, best[0].Seat), nil
	}
	if len(best) > 1 {
		return remoteSeatCandidate{}, "", best
	}
	return remoteSeatCandidate{}, "", filtered
}

func formatPeerCandidatesHint(localPeers []string, remotes []remoteSeatCandidate) string {
	var parts []string
	if len(localPeers) > 0 {
		parts = append(parts, "로컬 에이전트: ["+strings.Join(localPeers, ", ")+"]")
	}
	if len(remotes) > 0 {
		var rList []string
		for _, r := range remotes {
			meta := fmt.Sprintf("node=%s, seat=%s", r.Node, r.Seat)
			if r.Environment != "" {
				meta += ", env=" + r.Environment
			}
			if r.Role != "" {
				meta += ", R&R=" + r.Role
			}
			rList = append(rList, "{"+meta+"}")
		}
		parts = append(parts, "원격 에이전트: ["+strings.Join(rList, "; ")+"]")
	}
	if len(parts) == 0 {
		return "현재 스코프에서 호출 가능한 동료/원격 에이전트가 없습니다. list_peers로 상태를 확인하세요."
	}
	return "가용 후보 — " + strings.Join(parts, " | ")
}

func (g *peerGroup) remoteScopeKeys() []string {
	var keys []string
	addKey := func(k string) {
		clean := strings.TrimSpace(k)
		if clean != "" && !slices.Contains(keys, clean) {
			keys = append(keys, clean)
		}
	}
	if wsID := strings.TrimSpace(g.c.WorkspaceID); wsID != "" {
		ws, ok := g.svc.Workspace(wsID)
		if !ok {
			return nil
		}
		repoAllowed := g.owner.RepoID != "" && slices.Contains(ws.Repositories, g.owner.RepoID)
		seatAllowed := slices.Contains(ws.Seats, g.owner.SeatID)
		if repoAllowed {
			addKey(g.owner.RepoID)
		}
		if seatAllowed || repoAllowed {
			addKey(ws.ID)
		}
		return keys
	}
	if g.owner.RepoID != "" {
		addKey(g.owner.RepoID)
	}
	for _, ws := range g.svc.Workspaces() {
		if slices.Contains(ws.Seats, g.owner.SeatID) {
			addKey(ws.ID)
		}
	}
	return keys
}

func (g *peerGroup) remoteRepositoryAllowed() bool {
	return len(g.remoteScopeKeys()) > 0
}

const (
	maxPeerObservedEvidenceBytes = 3584
	maxPeerObservedToolCalls     = 20
	maxPeerObservedToolLineBytes = 180
	maxPeerObservedDiffStatBytes = 1200
)

const standardPeerReplyTemplate = `[표준 회신 형식]
최종 답변은 아래 4개 섹션으로 작성하세요(해당 없는 항목은 '해당 없음'으로 간략 표기):
### 결론 (Conclusion)
- 최종 상태 (완료 / 부분 완료 / 차단) 및 핵심 요약
### 변경·산출물 (Changes)
- 수정 파일·커밋·산출물 경로
### 검증 증빙 (Evidence)
- 실행한 명령어 및 핵심 출력 원문 발췌 (요약이 아닌 실제 PASS/FAIL·수치·오류 줄)
### 제약·미검증 사항 (Limitations)
- 미실행 검증이나 환경 제약`

// BuildPeerHandoffPrompt constructs the delegation prompt for the receiving peer agent.
// Consult-only requests remain lightweight; all other requests include the 4-section evidence template.
func BuildPeerHandoffPrompt(childCaseID, parentCaseID string, p PeerWork) string {
	header := fmt.Sprintf("케이스 %s - %s의 협업 요청 (원래 케이스 %s)\n%s\n\n기대 결과\n%s",
		childCaseID, p.From, parentCaseID, p.Request, p.Expected)
	if strings.EqualFold(strings.TrimSpace(p.Kind), "consult") && !p.EvidenceRequired {
		return header + "\n\n최종 답변에 결과를 작성하세요. NERV가 요청자의 원래 세션에 전달합니다."
	}
	return header + "\n\n" + standardPeerReplyTemplate + "\n\n최종 답변에 결과를 작성하세요. NERV가 요청자의 원래 세션에 전달합니다."
}

// BuildPeerObservedEvidence extracts a bounded, secret-redacted objective execution summary
// (tool calls, diff stat, key output lines, and child case reference) from a peer run.
func BuildPeerObservedEvidence(childCase, baseRev, commitSHA, diffStat, rawStream string, redact func(string) string) *PeerObservedEvidence {
	if redact == nil {
		redact = func(s string) string { return s }
	}
	obs := &PeerObservedEvidence{
		ChildCase:    strings.TrimSpace(childCase),
		BaseRevision: strings.TrimSpace(baseRev),
		CommitSHA:    strings.TrimSpace(commitSHA),
	}
	if ds := strings.TrimSpace(redact(diffStat)); ds != "" {
		if len(ds) > maxPeerObservedDiffStatBytes {
			ds = trimUTF8Head(ds, maxPeerObservedDiffStatBytes) + "\n...(truncated)"
			obs.Truncated = true
		}
		obs.DiffStat = ds
	}

	var toolCalls []string
	var keyLines []string
	var tailLines []string
	seenTools := make(map[string]bool)
	for _, rawLine := range strings.Split(strings.ReplaceAll(rawStream, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(redact(rawLine))
		if line == "" {
			continue
		}
		// Skip internal todo JSON snapshots from output evidence.
		if strings.HasPrefix(line, `{"todos":`) || strings.HasPrefix(line, `{"plan":`) {
			continue
		}
		if strings.HasPrefix(line, "[tool] ") || strings.HasPrefix(line, "[subagent:") {
			entry := trimUTF8Head(line, maxPeerObservedToolLineBytes)
			if len(entry) < len(line) {
				obs.Truncated = true
			}
			if !seenTools[entry] {
				if len(toolCalls) < maxPeerObservedToolCalls {
					seenTools[entry] = true
					toolCalls = append(toolCalls, entry)
				} else {
					obs.Truncated = true
				}
			}
			continue
		}
		if strings.HasPrefix(line, "[thinking] ") {
			continue
		}
		low := strings.ToLower(line)
		if strings.Contains(low, "pass") || strings.Contains(low, "fail") ||
			strings.HasPrefix(low, "ok ") || strings.HasPrefix(low, "ok\t") ||
			strings.Contains(low, "error") || strings.Contains(low, "exit ") ||
			strings.Contains(low, "assert") {
			keyLines = append(keyLines, trimUTF8Head(line, 240))
		}
		tailLines = append(tailLines, trimUTF8Head(line, 240))
		if len(tailLines) > 12 {
			tailLines = tailLines[len(tailLines)-12:]
		}
	}
	obs.ToolCalls = toolCalls

	var sampleLines []string
	if len(keyLines) > 0 {
		if len(keyLines) > 12 {
			keyLines = keyLines[len(keyLines)-12:]
			obs.Truncated = true
		}
		sampleLines = keyLines
	} else if len(tailLines) > 0 {
		sampleLines = tailLines
	}
	if len(sampleLines) > 0 {
		obs.OutputSample = strings.Join(sampleLines, "\n")
	}

	// Enforce overall serialized JSON size cap (<= maxPeerObservedEvidenceBytes).
	for {
		encoded, err := json.Marshal(obs)
		if err != nil || len(encoded) <= maxPeerObservedEvidenceBytes {
			break
		}
		obs.Truncated = true
		if len(obs.OutputSample) > 256 {
			obs.OutputSample = trimUTF8Head(obs.OutputSample, len(obs.OutputSample)/2) + "\n...(truncated)"
			continue
		}
		if obs.OutputSample != "" {
			obs.OutputSample = ""
			continue
		}
		if len(obs.DiffStat) > 256 {
			obs.DiffStat = trimUTF8Head(obs.DiffStat, len(obs.DiffStat)/2) + "\n...(truncated)"
			continue
		}
		if len(obs.ToolCalls) > 4 {
			obs.ToolCalls = obs.ToolCalls[:len(obs.ToolCalls)/2]
			continue
		}
		break
	}

	if obs.ChildCase == "" && obs.BaseRevision == "" && obs.CommitSHA == "" &&
		obs.DiffStat == "" && len(obs.ToolCalls) == 0 && obs.OutputSample == "" {
		return nil
	}
	return obs
}

func peerRequiresEvidence(p PeerWork) bool {
	if p.EvidenceRequired {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(p.Kind)) {
	case "verify", "implement":
		return true
	default:
		return false
	}
}

func hasPeerEvidenceSection(result string) bool {
	trimmed := strings.TrimSpace(result)
	if trimmed == "" {
		return false
	}
	lines := strings.Split(strings.ReplaceAll(trimmed, "\r\n", "\n"), "\n")
	inEvidence := false
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		low := strings.ToLower(line)
		if strings.HasPrefix(line, "#") || strings.HasPrefix(line, "**") {
			if strings.Contains(line, "검증 증빙") || strings.Contains(low, "evidence") {
				inEvidence = true
				continue
			}
			if inEvidence {
				break
			}
		}
		if inEvidence && line != "" {
			clean := strings.Trim(strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(line, "-"), "*")), "` ")
			cleanLow := strings.ToLower(clean)
			if clean != "" && clean != "해당 없음" && clean != "없음" && cleanLow != "n/a" && cleanLow != "none" {
				return true
			}
		}
	}
	return false
}

func hasObservedExecutionEvidence(obs *PeerObservedEvidence) bool {
	if obs == nil {
		return false
	}
	return len(obs.ToolCalls) > 0 ||
		strings.TrimSpace(obs.DiffStat) != "" ||
		strings.TrimSpace(obs.CommitSHA) != "" ||
		strings.TrimSpace(obs.OutputSample) != ""
}

// EvaluatePeerEvidence checks whether a completed handoff that requires verification evidence
// includes either a substantive Evidence section or NERV-observed execution artifacts.
func EvaluatePeerEvidence(p *PeerWork) {
	if p == nil || p.Failed || !peerRequiresEvidence(*p) {
		if p != nil {
			p.EvidenceMissing = false
			p.EvidenceWarning = ""
		}
		return
	}
	if hasPeerEvidenceSection(p.Result) || hasObservedExecutionEvidence(p.Observed) {
		p.EvidenceMissing = false
		p.EvidenceWarning = ""
		return
	}
	p.EvidenceMissing = true
	reasonKind := firstNonEmptyStr(strings.TrimSpace(p.Kind), "evidence_required")
	p.EvidenceWarning = fmt.Sprintf("요청 유형(%s)에 대한 검증 증빙 섹션 및 NERV 관측 실행이력이 비어 있습니다. 필요 시 구체적 실행 증빙을 보완 요청하세요.", reasonKind)
}
