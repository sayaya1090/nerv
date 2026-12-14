package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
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

// PeerWork is the case ledger's handoff record. All projections share the same ID.
type PeerWork struct {
	RemoteFingerprint string `json:"remote_fingerprint,omitempty"`
	Node              string `json:"node,omitempty"`
	Expires           string `json:"expires,omitempty"`
	ChildCase         string `json:"child_case,omitempty"`
	ID                string `json:"id"`
	UpdatedAt         string `json:"updated_at"`
	TodoID            string `json:"todo_id,omitempty"`
	Step              string `json:"step"`
	From              string `json:"from"`
	FromSession       string `json:"from_session"`
	To                string `json:"to"`
	ToSession         string `json:"to_session"`
	Request           string `json:"request"`
	Expected          string `json:"expected"`
	Status            string        `json:"status"`
	Protocol          string        `json:"protocol,omitempty"`
	A2AState          a2a.TaskState `json:"a2a_state,omitempty"`
	Result            string        `json:"result,omitempty"`
	Failed            bool   `json:"failed,omitempty"`
	Revision          string `json:"revision,omitempty"`
	SHA               string `json:"commit,omitempty"`
	Repo              string `json:"repo,omitempty"`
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
	closedTreeHash       string
	ctx                  context.Context
	mu                   sync.Mutex
	closed               bool
	pending              int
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
	case "open_worktree", "close_worktree":
		return g.worktreeTool(ctx, method)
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
				peers = append(peers, map[string]any{"seat": id, "repo": st.RepoID, "responsibilities": roster.duties(id), "scope": st.AllowedNamespaces, "instructions": st.Instructions, "capabilities": st.EffectiveRequiredCapabilities(), "tools": st.ToolPresets, "running": busy[id]})
			}
		}
		if remote := g.svc.remotePeers; remote != nil {
			seenRemote := map[string]bool{}
			for _, scopeKey := range g.remoteScopeKeys() {
				for _, st := range remote.RemoteSeats(g.c.Zone, scopeKey) {
					key := st.Node + "\x00" + st.Seat
					if seenRemote[key] {
						continue
					}
					seenRemote[key] = true
					peers = append(peers, map[string]any{"node": st.Node, "seat": st.Seat, "responsibilities": st.Role, "environment": st.Environment, "scope": scopeKey, "approval_required": true})
				}
			}
		}
		return peers, nil
	case "request_work":
		var a struct {
			Key, Node, Seat, Request, Expected string
			TodoID                             string `json:"todo_id"`
		}
		if json.Unmarshal(args, &a) != nil || !validSessionIDPattern.MatchString(a.Key) || strings.TrimSpace(a.Request) == "" || strings.TrimSpace(a.Expected) == "" || len(a.Request)+len(a.Expected) > 32768 {
			return nil, errors.New("supply a stable key, seat, request and expected result")
		}
		st, ok := seats[a.Seat]
		if ok && g.svc.IsSeatProvisionIncomplete(ctx, st.Zone, a.Seat) {
			return nil, fmt.Errorf("%w: %s", ErrSeatProvisionIncomplete, a.Seat)
		}
		if a.Node == "" && (!ok || !eligible(st)) {
			return nil, errors.New("peer is unavailable for this case")
		}
		if g.c.Zone == zone.Open && g.svc.declass != nil && !g.svc.declass.Scan(a.Request+"\n"+a.Expected).Passed {
			return nil, zone.ErrZoneWriteDownDenied
		}
		id := fmt.Sprintf("peer-%x", sha256.Sum256([]byte(strings.Join([]string{g.c.ID, g.step, g.owner.SeatID, g.session, a.Key}, "\x00"))))[:37]
		p := PeerWork{ChildCase: "CASE-" + id, ID: id, Step: g.step, From: g.owner.SeatID, FromSession: g.session, To: st.SeatID, Repo: st.RepoID, Request: g.svc.redactObservabilityText(a.Request), Expected: g.svc.redactObservabilityText(a.Expected), Status: "queued"}
		if a.Node != "" {
			scopeKeys := g.remoteScopeKeys()
			if len(scopeKeys) == 0 {
				return nil, errors.New("remote repository outside workspace")
			}
			matchedScope := ""
			if g.svc.remotePeers != nil {
				for _, scopeKey := range scopeKeys {
					for _, candidate := range g.svc.remotePeers.RemoteSeats(g.c.Zone, scopeKey) {
						if candidate.Node == a.Node && candidate.Seat == a.Seat {
							p.RemoteFingerprint = candidate.Fingerprint
							matchedScope = scopeKey
							break
						}
					}
					if p.RemoteFingerprint != "" {
						break
					}
				}
			}
			if p.RemoteFingerprint == "" {
				return nil, errors.New("remote seat is not available in this project and zone")
			}
			deadline, _ := g.ctx.Deadline()
			limit := time.Now().Add(23 * time.Hour)
			if deadline.IsZero() || deadline.After(limit) {
				deadline = limit
			}
			p.Node = a.Node
			p.To = a.Seat
			p.Repo = matchedScope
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
		for _, old := range CasePeerWork(events) {
			if old.ID == p.ID {
				return existingPeerRequest(old, p)
			}
		}
		if p.Node != "" {
			saved, created, err := g.record(ctx, p, "")
			if err != nil {
				return nil, err
			}
			if created {
				g.launchRemote(p)
			}
			return existingPeerRequest(saved, p)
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
		basePrompt := fmt.Sprintf("케이스 %s - %s의 협업 요청 (원래 케이스 %s)\n%s\n\n기대 결과\n%s\n\n최종 답변에 결과를 작성하세요. NERV가 요청자의 원래 세션에 전달합니다.", c.ID, p.From, g.c.ID, p.Request, p.Expected)
		_, syncBack := s.StageExistingHarnessSession(ctx, st, p.ToSession, wc.Path)
		var todoMu sync.Mutex
		var lines todoLineBuffer
		var todos []CaseStep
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
			runCtx, finish := s.registerActiveRun(ctx, ActiveRunInfo{RunID: turnRunID, CaseID: c.ID, TaskID: p.ID, SeatID: st.SeatID, SessionID: p.ToSession, Delegate: st.Delegate, Zone: c.Zone, Mode: "peer", RequestSummary: p.Request, RequestPrompt: turnPrompt})
			outFn := func(chunk string) {
				s.UpdateActiveRunOutput(turnRunID, chunk)
				todoMu.Lock()
				defer todoMu.Unlock()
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
			if turnOut.TokensUsed > 0 || turnOut.DurationMS > 0 || turnOut.CacheUsage != nil || strings.TrimSpace(turnOut.Text) != "" {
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
					Excerpt:        strings.TrimSpace(turnOut.Text),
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
		return nil
	}
	if err := run(); err != nil {
		p.Result = err.Error()
		p.Failed = true
	}
	p.Status = "returned"
	p.Result = g.svc.redactObservabilityText(p.Result)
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
			g.launchRemote(p)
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
		g.mu.Lock()
		sealed := g.closedTreeHash
		g.mu.Unlock()
		if err == nil && sealed != "" {
			hash, e := s.worktreeSealHash(ctx, cell.Path)
			if e != nil {
				return out, e
			}
			if hash != sealed {
				return out, errors.New("worktree changed after close_worktree")
			}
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
		g.mu.Unlock()
		if pending == 0 && len(recovered) == 0 || out.NeedsUserInput {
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
		saved, _, err := g.record(g.ctx, p, "remote_pending")
		select {
		case g.results <- peerResult{saved, err}:
		case <-g.ctx.Done():
		}
	}()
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
