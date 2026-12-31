package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/soak"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// Unified realtime event stream (docs/WEB_UI.md §3.3).
//
//   - POST /api/stream/ticket issues a short-lived one-time ticket bound to the caller's privilege and zone
//     (browser WebSocket cannot attach the X-Nerv-Token header, and session tokens never go into URLs).
//   - GET  /api/stream?ticket=… upgrades to a WebSocket after a mandatory same-origin Origin check and ticket
//     consumption, then pushes zone-projected envelopes for BOTH global and case ledgers.
//
// State changes stay on REST. The only client frame the
// server accepts after resume is an ephemeral acknowledgement for a command sent on this socket.

const (
	streamDefaultTicketTTL = 30 * time.Second
	streamMaxClientFrame   = 4096
	streamPingPeriod       = 25 * time.Second
	streamPongWait         = 60 * time.Second
	streamHelloWait        = 5 * time.Second
	streamReplayLimit      = 500 // events per stream replayed on resume before falling back to stream.resync
)

// StreamEnvelope is the unified event frame. Type is the ledger event name unchanged (CONTRACTS.md §1);
// Data carries only whitelisted scalar keys so clients can re-fetch the touched item over REST.
type StreamEnvelope struct {
	Stream string         `json:"stream"`
	Seq    int64          `json:"seq"`
	Type   string         `json:"type"`
	Zone   zone.Zone      `json:"zone,omitempty"`
	CaseID string         `json:"case_id,omitempty"`
	TS     string         `json:"ts,omitempty"`
	Data   map[string]any `json:"data,omitempty"`
}

type streamTicket struct {
	workspace   string
	dockSession string
	life        context.Context
	priv        authPrivilege
	zone        zone.Zone
	expires     time.Time
}

type streamHub struct {
	feeds   map[zone.Zone]*zoneFeed // guarded by Server.subMu
	ttl     time.Duration
	mu      sync.Mutex
	tickets map[string]streamTicket
	active  atomic.Int32

	caseZoneMu sync.Mutex
	caseZones  map[string]zone.Zone
}

func newStreamHub(ttl time.Duration) *streamHub {
	if ttl <= 0 {
		ttl = streamDefaultTicketTTL
	}
	return &streamHub{feeds: make(map[zone.Zone]*zoneFeed), ttl: ttl, tickets: make(map[string]streamTicket), caseZones: make(map[string]zone.Zone)}
}

func (h *streamHub) issue(priv authPrivilege, z zone.Zone, lifetime ...context.Context) (string, time.Time, error) {
	return h.issueScoped("", "", priv, z, lifetime...)
}
func (h *streamHub) issueScoped(workspace, dockSession string, priv authPrivilege, z zone.Zone, lifetime ...context.Context) (string, time.Time, error) {
	tok, err := randomHexToken()
	if err != nil {
		return "", time.Time{}, err
	}
	now := time.Now()
	exp := now.Add(h.ttl)
	h.mu.Lock()
	defer h.mu.Unlock()
	for k, t := range h.tickets {
		if now.After(t.expires) {
			delete(h.tickets, k)
		}
	}
	var life context.Context
	if len(lifetime) > 0 {
		life = lifetime[0]
	}
	h.tickets[tok] = streamTicket{workspace: workspace, dockSession: dockSession, life: life, priv: priv, zone: z, expires: exp}
	return tok, exp, nil
}

// consume removes the ticket unconditionally (single use) and reports whether it was valid and unexpired.
func (h *streamHub) consume(tok string) (streamTicket, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	t, ok := h.tickets[tok]
	delete(h.tickets, tok)
	if !ok || (t.life != nil && t.life.Err() != nil) || time.Now().After(t.expires) {
		return streamTicket{}, false
	}
	return t, true
}

func (s *Server) handleStreamTicket(w http.ResponseWriter, r *http.Request) {
	s.issueStreamTicket(w, r, "")
}
func (s *Server) issueStreamTicket(w http.ResponseWriter, r *http.Request, workspace string) {
	priv := s.authenticate(r)
	if priv == privUnauthenticated {
		writeJSONError(w, http.StatusUnauthorized, "missing or invalid session token")
		return
	}
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	var life context.Context
	if session := requestSession(r); session != nil {
		life = session.life
	}
	tok, exp, err := s.stream.issueScoped(workspace, userDockSessionID(r, workspace), priv, z, life)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "ticket generation failed")
		return
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"ticket": tok, "zone": z, "expires_at": exp.UTC().Format(time.RFC3339)})
}

// isStreamOriginAllowed requires a present Origin whose host equals the request Host or an explicitly
// allowlisted HTTPS proxy hostname (`-allow-hosts`) (cross-site WebSocket hijacking guard).
func (s *Server) isStreamOriginAllowed(r *http.Request) bool {
	orig := strings.TrimSpace(r.Header.Get("Origin"))
	if orig == "" {
		return false
	}
	u, err := url.Parse(orig)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	return s.matchesOriginHost(r, u)
}

func normalSocketClose(err error) bool {
	return websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway, websocket.CloseNoStatusReceived)
}

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	if !s.isStreamOriginAllowed(r) {
		writeJSONError(w, http.StatusForbidden, "stream requires a same-origin Origin header")
		return
	}
	ticket, ok := s.stream.consume(strings.TrimSpace(r.URL.Query().Get("ticket")))
	if !ok {
		writeJSONError(w, http.StatusUnauthorized, "missing, reused, or expired stream ticket")
		return
	}
	if s.stream.active.Add(1) > s.maxSSEClients {
		s.stream.active.Add(-1)
		writeJSONError(w, http.StatusTooManyRequests, "maximum concurrent stream connections exceeded")
		return
	}
	defer s.stream.active.Add(-1)

	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }} // already verified above
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	observation := soak.Process.WebSocket()
	defer observation.Close()
	readFailure := func(err error) {
		if s.bgCtx.Err() == nil && (ticket.life == nil || ticket.life.Err() == nil) && !normalSocketClose(err) {
			observation.Abnormal()
		}
	}
	if ticket.life != nil {
		stop := context.AfterFunc(ticket.life, func() { _ = conn.Close() })
		defer stop()
	}
	conn.SetReadLimit(streamMaxClientFrame)

	z := ticket.zone
	ctx, cancel := context.WithCancel(s.bgCtx)
	defer cancel()

	// Initial resume frame (optional; absent within streamHelloWait means "start from now").
	// Also accepts an optional `?seq=<n>` query parameter as a fallback cursor for this zone's global stream.
	globalKey := "global:" + string(z)
	after := map[string]int64{}
	if rawSeq := strings.TrimSpace(r.URL.Query().Get("seq")); rawSeq != "" {
		if parsedSeq, pErr := strconv.ParseInt(rawSeq, 10, 64); pErr == nil && parsedSeq > 0 {
			after[globalKey] = parsedSeq
		}
	}
	_ = conn.SetReadDeadline(time.Now().Add(streamHelloWait))
	if mt, msg, rErr := conn.ReadMessage(); rErr == nil && mt == websocket.TextMessage {
		var hello struct {
			Op    string           `json:"op"`
			After map[string]int64 `json:"after"`
		}
		if json.Unmarshal(msg, &hello) == nil && hello.Op == "resume" && hello.After != nil {
			for k, v := range hello.After {
				after[k] = v
			}
		}
	} else if rErr != nil {
		if ne, isTimeout := rErr.(interface{ Timeout() bool }); !isTimeout || !ne.Timeout() {
			readFailure(rErr)
			return
		}
	}

	var sentMu sync.Mutex
	sent := map[string]time.Time{}
	// Reader goroutine: services pong/close control frames and ends the session on disconnect.
	_ = conn.SetReadDeadline(time.Now().Add(streamPongWait))
	conn.SetPongHandler(func(string) error { return conn.SetReadDeadline(time.Now().Add(streamPongWait)) })
	go func() {
		defer cancel()
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				readFailure(err)
				return
			}
			var ack struct {
				Op string `json:"op"`
				app.GuideResult
			}
			if json.Unmarshal(data, &ack) != nil || ack.Op != "guide_result" {
				continue
			}
			sentMu.Lock()
			deadline := sent[ack.CommandID]
			delete(sent, ack.CommandID)
			sentMu.Unlock()
			if time.Now().Before(deadline) {
				s.svc.AcknowledgeGuide(ack.GuideResult)
			}
		}
	}()

	frames, unsubscribe, err := s.subscribeStream(z)
	if err != nil {
		observation.Abnormal()
		return
	}
	defer unsubscribe()

	cursors := map[string]int64{}
	send := func(v any) error {
		if frame, ok := v.(map[string]any); ok && frame["type"] == "dock.ui_guide" {
			cmds, _ := frame["commands"].([]app.UICommand)
			sentMu.Lock()
			now := time.Now()
			for id, deadline := range sent {
				if now.After(deadline) {
					delete(sent, id)
				}
			}
			for _, cmd := range cmds {
				if cmd.CommandID != "" && len(sent) < 256 {
					sent[cmd.CommandID] = now.Add(30 * time.Second)
				}
			}
			sentMu.Unlock()
		}
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		err := conn.WriteJSON(v)
		if err != nil {
			observation.WriteError()
		}
		return err
	}
	if ticket.workspace == "" {
		if ticket.priv != privSecureManager && s.svc.HasWorkspaces() {
			return
		}
		if err := s.streamInit(ctx, z, after, cursors, send); err != nil {
			if ctx.Err() == nil {
				observation.Abnormal()
			}
			return
		}
	}
	if err := send(map[string]any{"type": "stream.ready", "zone": z, "seq": cursors[globalKey], "cursors": cursors}); err != nil {
		return
	}
	// On reconnect (after cursors provided), immediately push current active run tails so
	// #agent-dock and /cases/{id} resume live output without waiting for the next output delta.
	if len(after) > 0 && s.svc != nil {
		if tails := s.activeOutputTails(z); len(tails) > 0 {
			outFrame := map[string]any{"type": "stream.output", "zone": z, "tails": tails}
			if ticket.workspace != "" {
				if projected := s.workspaceStreamFrame(ctx, ticket, outFrame); projected != nil {
					if send(projected) != nil {
						return
					}
				}
			} else {
				if send(outFrame) != nil {
					return
				}
			}
		}
	}

	ping := time.NewTicker(streamPingPeriod)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ping.C:
			if err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(10*time.Second)); err != nil {
				observation.WriteError()
				return
			}
		case frame, ok := <-frames:
			if !ok {
				if s.bgCtx.Err() == nil {
					observation.Abnormal()
				}
				return
			}
			if ticket.workspace != "" {
				projected := s.workspaceStreamFrame(ctx, ticket, frame)
				if projected == nil {
					continue
				}
				if err := send(projected); err != nil {
					return
				}
				continue
			}
			if hint, ok := frame.(CapabilityUpdated); ok && (hint.WorkspaceID != "" || ticket.priv != privSecureManager || ticket.zone != zone.Secure || hint.Zone != "secure") {
				continue
			}
			if ticket.priv != privSecureManager && s.svc.HasWorkspaces() {
				return
			}
			if event, ok := frame.(map[string]any); ok && event["type"] == "dock.ui_guide" {
				wsID, _ := event["workspace_id"].(string)
				sessionID, _ := event["session_id"].(string)
				if wsID != "" {
					continue
				}
				if strings.HasPrefix(sessionID, "dock-u-") && sessionID != ticket.dockSession {
					continue
				}
			}
			if env, ok := frame.(StreamEnvelope); ok {
				if env.Seq <= cursors[env.Stream] {
					continue
				}
				cursors[env.Stream] = env.Seq
			}
			if err := send(frame); err != nil {
				return
			}
		}
	}
}

// Project only output for assigned seats and the ticket's case or private conversation.
func (s *Server) workspaceStreamFrame(ctx context.Context, ticket streamTicket, frame any) any {
	if hint, ok := frame.(CapabilityUpdated); ok {
		if ticket.workspace == "" || (ticket.workspace != hint.WorkspaceID && hint.WorkspaceID != "") || ticket.zone != zone.Secure || hint.Zone != string(ticket.zone) || ticket.life != nil && ticket.life.Err() != nil {
			return nil
		}
		return hint
	}
	if event, ok := frame.(map[string]any); ok && (event["type"] == "operation.progress" || event["type"] == "release.pr.changed") {
		if event["type"] == "release.pr.changed" && (event["zone"] != ticket.zone || ticket.life != nil && ticket.life.Err() != nil) {
			return nil
		}
		wsID, _ := event["workspace_id"].(string)
		if wsID == "" || wsID != ticket.workspace {
			return nil
		}
		return event
	}
	if event, ok := frame.(map[string]any); ok && event["type"] == "dock.ui_guide" {
		ws, exists := s.svc.Workspace(ticket.workspace)
		if !exists {
			return nil
		}
		wsID, _ := event["workspace_id"].(string)
		seatID, _ := event["seat_id"].(string)
		sessionID, _ := event["session_id"].(string)
		if wsID == "" || wsID != ticket.workspace || !slices.Contains(ws.Seats, seatID) {
			return nil
		}
		if !workspaceRunVisible(ws.ID, ticket.dockSession, wsID, sessionID, seatID, "") {
			return nil
		}
		return event
	}
	if event, ok := frame.(map[string]any); ok && event["type"] == "stream.output" {
		tails, partial := event["tails"].([]outputTail)
		if !partial {
			return map[string]any{"type": "stream.output", "zone": ticket.zone}
		}
		ws, exists := s.svc.Workspace(ticket.workspace)
		if !exists {
			return nil
		}
		var visible []outputTail
		for _, tail := range tails {
			if slices.Contains(ws.Seats, tail.seatID) && workspaceRunVisible(ws.ID, ticket.dockSession, tail.workspaceID, tail.sessionID, tail.seatID, tail.CaseID) {
				visible = append(visible, tail)
			}
		}
		if len(visible) == 0 {
			return nil
		}
		return map[string]any{"type": "stream.output", "zone": ticket.zone, "tails": visible}
	}
	if env, ok := frame.(StreamEnvelope); ok && env.CaseID != "" {
		c, err := s.svc.LoadCase(ctx, env.CaseID)
		if err != nil || c == nil || c.WorkspaceID != ticket.workspace {
			return nil
		}
	}
	return map[string]string{"type": "stream.resync"}
}

// visibleStreams lists every ledger stream the subscriber zone may observe, with each stream's zone.
func (s *Server) visibleStreams(ctx context.Context, z zone.Zone) map[string]zone.Zone {
	out := map[string]zone.Zone{"global:open": zone.Open}
	if z == zone.Secure {
		out["global:secure"] = zone.Secure
	}
	ids, err := s.store.ListCases(ctx)
	if err != nil {
		return out
	}
	for _, id := range ids {
		cz := s.caseZone(ctx, id)
		if cz == "" || (z == zone.Open && cz != zone.Open) {
			continue
		}
		out["case:"+id] = cz
	}
	return out
}

// caseZone returns the zone recorded on a case's case.opened event (cached; a case never changes zone).
func (s *Server) caseZone(ctx context.Context, caseID string) zone.Zone {
	s.stream.caseZoneMu.Lock()
	cz, ok := s.stream.caseZones[caseID]
	s.stream.caseZoneMu.Unlock()
	if ok {
		return cz
	}
	evs, err := s.store.ReadCase(ctx, caseID, 0)
	if err != nil || len(evs) == 0 {
		return ""
	}
	cz = evs[0].Zone
	for _, ev := range evs {
		if ev.Type == ledger.CaseOpened && ev.Zone.Valid() {
			cz = ev.Zone
			break
		}
	}
	if !cz.Valid() {
		return ""
	}
	s.stream.caseZoneMu.Lock()
	s.stream.caseZones[caseID] = cz
	s.stream.caseZoneMu.Unlock()
	return cz
}

func (s *Server) readStream(ctx context.Context, subscriber zone.Zone, stream string, from int64) ([]ledger.Event, error) {
	switch stream {
	case "global:secure":
		return s.store.ReadGlobal(ctx, subscriber, zone.Secure, from)
	case "global:open":
		return s.store.ReadGlobal(ctx, subscriber, zone.Open, from)
	default:
		return s.store.ReadCase(ctx, strings.TrimPrefix(stream, "case:"), from)
	}
}

// streamInit positions every visible stream's cursor: resumed streams replay after the client's seq (or emit
// stream.resync beyond streamReplayLimit); all others start at the current tail (clients hold REST snapshots).
func (s *Server) streamInit(ctx context.Context, z zone.Zone, after, cursors map[string]int64, send func(any) error) error {
	for stream, sz := range s.visibleStreams(ctx, z) {
		if from, resumed := after[stream]; resumed && from >= 0 {
			evs, err := s.readStream(ctx, z, stream, from)
			if err != nil {
				continue
			}
			if len(evs) > streamReplayLimit {
				cursors[stream] = evs[len(evs)-1].Seq
				if err := send(map[string]any{"type": "stream.resync", "stream": stream}); err != nil {
					return err
				}
				continue
			}
			cursors[stream] = from
			if err := s.emit(ctx, z, stream, sz, evs, cursors, send); err != nil {
				return err
			}
			continue
		}
		evs, err := s.readStream(ctx, z, stream, 0)
		if err != nil {
			continue
		}
		if len(evs) > 0 {
			cursors[stream] = evs[len(evs)-1].Seq
		} else {
			cursors[stream] = 0
		}
	}
	// A resumed stream that is no longer visible (e.g. zone change) must be re-snapshotted by the client.
	for stream := range after {
		if _, ok := cursors[stream]; !ok {
			if err := send(map[string]any{"type": "stream.resync", "stream": stream}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Server) streamPoll(ctx context.Context, z zone.Zone, cursors map[string]int64, send func(any) error) error {
	for stream, sz := range s.visibleStreams(ctx, z) {
		from := cursors[stream] // new cases start at 0 so their case.opened is delivered
		evs, err := s.readStream(ctx, z, stream, from)
		if err != nil || len(evs) == 0 {
			if _, known := cursors[stream]; !known {
				cursors[stream] = 0
			}
			continue
		}
		// A creation webhook may precede the local case link. Only consume
		// new host ledger entries here, never replay requests from a client.
		for _, ev := range evs {
			if ev.Type != ledger.CasePRLinked || ev.Seq <= cursors[stream] || ev.Zone != sz {
				continue
			}
			var link caseflow.CasePullRequest
			if json.Unmarshal(ev.Data, &link) == nil && link.Connector != "" && link.Number > 0 {
				s.enqueuePRChanges(app.SyncSummary{Connector: link.Connector, Zone: sz, Revision: s.svc.ConnectorRevision(), Changes: []port.PullRequestChange{{Number: link.Number}}}, time.Now().UTC())
			}
		}
		if err := s.emit(ctx, z, stream, sz, evs, cursors, send); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) emit(ctx context.Context, z zone.Zone, stream string, streamZone zone.Zone, evs []ledger.Event, cursors map[string]int64, send func(any) error) error {
	// Open subscribers on a case stream get the same task visibility as GET /api/cases (latest Pact, open projection).
	var taskVisible func(string) bool
	if z == zone.Open && strings.HasPrefix(stream, "case:") {
		caseID := strings.TrimPrefix(stream, "case:")
		var vis map[string]bool
		taskVisible = func(taskID string) bool {
			if vis == nil {
				vis = s.openCaseTaskSet(ctx, caseID)
			}
			return vis[taskID]
		}
	}
	for _, ev := range evs {
		if ev.Seq <= cursors[stream] {
			continue
		}
		cursors[stream] = ev.Seq
		env, ok := projectStreamEvent(z, stream, streamZone, ev, taskVisible)
		if !ok {
			continue
		}
		if ev.Type == ledger.IssueUpdated || ev.Type == ledger.IssueOpened {
			var binding struct {
				Ref  string `json:"external_ref"`
				Case string `json:"active_case_id"`
			}
			if json.Unmarshal(ev.Data, &binding) == nil && binding.Case != "" && strings.HasPrefix(binding.Ref, "github:") {
				// Send a cursor-free invalidation before advancing the issue cursor.
				// Both the socket and the shell discard repeated stream/seq pairs.
				if err := send(map[string]string{"type": string(ledger.CaseDependenciesUpdated)}); err != nil {
					return err
				}
			}
		}
		if err := send(env); err != nil {
			return err
		}
	}
	return nil
}

// streamDataKeys whitelists scalar keys copied into envelope data. Free text (headlines, answers, Pact bodies,
// lessons, payloads) is never streamed; clients re-fetch the touched item over zone-projected REST.
var streamDataKeys = map[string]bool{
	"from": true, "to": true, "resume_target": true, "resolution": true, "state": true,
	"task_id": true, "scope": true, "passed": true, "receipt_id": true,
	"decision_id": true, "kind": true, "risk_tier": true, "selected_option": true, "inquiry_id": true, "source": true,
	"pact_id": true, "revision": true,
	"artifact_uri": true, "version": true, "origin_zone": true,
	"seat_id": true, "delegate": true, "release_id": true, "issue_id": true,
	"ref_id": true, "provider": true, "vault": true,
}

// openCaseTaskSet returns the open-visible task IDs of a case's latest Pact (empty when unreadable: fail closed).
func (s *Server) openCaseTaskSet(ctx context.Context, caseID string) map[string]bool {
	evs, err := s.store.ReadCase(ctx, caseID, 0)
	if err != nil {
		return map[string]bool{}
	}
	var raw *pact.Pact
	for _, ev := range evs {
		if ev.Type == ledger.PactDrafted || ev.Type == ledger.PactRevised {
			if _, p := pactFromLedgerEvent(ev); p != nil {
				raw = p
			}
		}
	}
	return openVisibleTaskIDs(raw)
}

// projectStreamEvent applies the zone rule for open subscribers:
//   - only open streams, and never decision.* or pact.* events;
//   - an event naming a task_id passes only if that task is open-visible (taskVisible, same rule as REST);
//   - task-bound events (cell.*, gate.*, evidence.*) without a task_id fail closed, except integration gates;
//   - receipt IDs are dropped (REST does not expose them to open viewers either).
func projectStreamEvent(subscriber zone.Zone, stream string, streamZone zone.Zone, ev ledger.Event, taskVisible func(string) bool) (StreamEnvelope, bool) {
	t := string(ev.Type)
	var raw map[string]any
	if len(ev.Data) > 0 {
		_ = json.Unmarshal(ev.Data, &raw)
	}
	if subscriber == zone.Open {
		if streamZone != zone.Open || ev.Zone == zone.Secure {
			return StreamEnvelope{}, false
		}
		if strings.HasPrefix(t, "decision.") || strings.HasPrefix(t, "pact.") {
			return StreamEnvelope{}, false
		}
		if oz, _ := raw["origin_zone"].(string); oz == string(zone.Secure) {
			return StreamEnvelope{}, false
		}
		if decID, _ := raw["decision_id"].(string); decID != "" && strings.HasPrefix(t, "doc.") {
			return StreamEnvelope{}, false
		}
		rawTask, hasTask := raw["task_id"]
		taskID, _ := rawTask.(string)
		taskBound := strings.HasPrefix(t, "cell.") || strings.HasPrefix(t, "gate.") || strings.HasPrefix(t, "evidence.")
		if taskID != "" {
			if taskVisible == nil || !taskVisible(taskID) {
				return StreamEnvelope{}, false
			}
		} else if hasTask {
			return StreamEnvelope{}, false // empty or non-string task_id cannot be checked
		} else if taskBound {
			if scope, _ := raw["scope"].(string); !(ev.Type == ledger.GateEvaluated && scope == "integration") {
				return StreamEnvelope{}, false
			}
		}
	}
	env := StreamEnvelope{Stream: stream, Seq: ev.Seq, Type: t, Zone: streamZone, CaseID: ev.CaseID}
	if ev.Type == ledger.IssueDependenciesUpdated {
		// Re-fetch through scoped REST. Never stream provider metadata.
		env.Type = string(ledger.CaseDependenciesUpdated)
		return env, true
	}
	if strings.HasPrefix(stream, "case:") && env.CaseID == "" {
		env.CaseID = strings.TrimPrefix(stream, "case:")
	}
	if !ev.TS.IsZero() {
		env.TS = ev.TS.Format(time.RFC3339)
	}
	for k, v := range raw {
		if !streamDataKeys[k] || (subscriber == zone.Open && k == "receipt_id") {
			continue
		}
		switch v.(type) {
		case string, float64, bool:
			if env.Data == nil {
				env.Data = map[string]any{}
			}
			env.Data[k] = v
		}
	}
	return env, true
}

func (s *Server) notifyCapabilityUpdated(event CapabilityUpdated) {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	if s.stream == nil {
		return
	}
	if feed := s.stream.feeds[zone.Secure]; feed != nil {
		for ch := range feed.listeners {
			select {
			case ch <- event:
			default:
			}
		}
	}
}
