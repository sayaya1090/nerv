package web

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// A question and its eventual answer are separate messages. Stable keys are
// positions, not credentials: each request repeats the seat and session checks.
type dockEntry struct {
	Key     string `json:"k"`
	Version string `json:"v"`
	Request string `json:"r,omitempty"`
	turn    *app.SeatInquiry
}

func dockDigest(parts ...string) string {
	h := sha256.New()
	for _, part := range parts {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil)[:12])
}

func (e dockEntry) inquiry() app.SeatInquiry {
	t := *e.turn
	if e.Key[0] == 'q' {
		return app.SeatInquiry{
			InquiryID: t.InquiryID, RequestID: t.RequestID, SeatID: t.SeatID, SessionID: t.SessionID,
			RunID: t.RunID, CaseID: t.CaseID, Question: t.Question, AskedAt: t.AskedAt,
			SteeringStatus: t.SteeringStatus, Source: t.Source, WorkspaceID: t.WorkspaceID, Zone: t.Zone,
		}
	}
	t.Question = ""
	return t
}

// Include render metadata (including UI commands) even when the text is unchanged.
// Hash large text fields directly to avoid JSON escaping the whole transcript.
func (e dockEntry) version() string {
	t := e.inquiry()
	question, answer, thinking := t.Question, t.Answer, t.Thinking
	t.Question, t.Answer, t.Thinking = "", "", ""
	meta, _ := json.Marshal(&t)
	return dockDigest(question, answer, thinking, string(meta))
}

func dockEntries(turns []app.SeatInquiry, z zone.Zone, ws, private, seat, session string) []dockEntry {
	entries := []dockEntry{}
	positions := map[string]int{}
	add := func(e dockEntry) {
		e.Version = e.version()
		if i, ok := positions[e.Key]; ok {
			entries[i] = e
			return
		}
		positions[e.Key] = len(entries)
		entries = append(entries, e)
	}
	for i := range turns {
		t := &turns[i]
		if t.InquiryID == "" || t.SeatID != seat || t.Zone != z || t.WorkspaceID != ws {
			continue
		}
		if strings.HasPrefix(t.SessionID, "dock-u-") && t.SessionID != private {
			continue
		}
		if t.CaseID == "" && t.SessionID != session && t.SessionID != private && !(t.RequestID != "" && strings.HasPrefix(t.SessionID, session+"-")) {
			continue
		}
		key := dockDigest(string(z), ws, private, seat, session, t.SessionID, t.InquiryID)
		if t.Question != "" {
			add(dockEntry{Key: "q" + key, turn: t})
		}
		if t.Status != "running" && (t.Answer != "" || t.Error != "") {
			add(dockEntry{Key: "a" + key, Request: t.RequestID, turn: t})
		}
	}
	return entries
}

func serveDockHistory(w http.ResponseWriter, r *http.Request, z zone.Zone, ws string, seats map[string]archetype.Seat, preferred map[string]string, history map[string][]app.SeatInquiry, runs []app.ActiveRunInfo, other any) {
	q := r.URL.Query()
	private := userDockSessionID(r, ws)
	if q.Get("dock") == "summary" {
		sessions := make(map[string]string, len(seats))
		index := map[string][]dockEntry{}
		for id := range seats {
			session := preferred[id]
			if session == "" || strings.HasPrefix(session, "dock-u-") {
				session = "default"
			}
			sessions[id] = session
			index[id] = dockEntries(history[id], z, ws, private, id, session)
		}
		visible := make([]app.ActiveRunInfo, 0, len(runs))
		for _, run := range runs {
			if _, ok := seats[run.SeatID]; !ok || run.Zone != z || run.WorkspaceID != ws || strings.HasPrefix(run.SessionID, "dock-u-") && run.SessionID != private {
				continue
			}
			session := sessions[run.SeatID]
			if run.CaseID == "" && run.SessionID != private && run.SessionID != session && !strings.HasPrefix(run.SessionID, session+"-") {
				continue
			}
			visible = append(visible, run)
		}
		writeNoStoreJSON(w, 200, map[string]any{"zone": z, "workspace_id": ws, "private_session": private, "preferred_sessions": sessions, "seats": seats, "dock_index": index, "active_runs": visible, "other_workspace_runs": other})
		return
	}
	id := q.Get("seat_id")
	session := q.Get("session_id")
	if !q.Has("session_id") {
		session = preferred[id]
	}
	if session == "" || session != preferred[id] || strings.HasPrefix(session, "dock-u-") {
		writeJSONError(w, 404, "conversation unavailable")
		return
	}
	if _, ok := seats[id]; !ok {
		writeJSONError(w, 404, "conversation unavailable")
		return
	}
	entries := dockEntries(history[id], z, ws, private, id, session)
	nextBefore := ""
	before, keys := q.Get("before"), q.Get("keys")
	if keys != "" {
		wanted := strings.Split(keys, ",")
		if before != "" || len(wanted) > 20 {
			writeJSONError(w, 400, "invalid message selection")
			return
		}
		entries = slices.DeleteFunc(entries, func(e dockEntry) bool { return !slices.Contains(wanted, e.Key) })
	} else {
		limit := 10
		if before != "" {
			end := slices.IndexFunc(entries, func(e dockEntry) bool { return e.Key == before })
			if end < 0 {
				writeJSONError(w, 409, "stale history cursor")
				return
			}
			entries = entries[:end]
			limit = 20
		}
		if len(entries) > limit {
			entries = entries[len(entries)-limit:]
			nextBefore = entries[0].Key
		}
	}
	type message struct {
		dockEntry
		Role    string          `json:"role"`
		Inquiry app.SeatInquiry `json:"inquiry"`
	}
	rows := make([]message, 0, len(entries))
	for _, e := range entries {
		role := "assistant"
		if e.Key[0] == 'q' {
			role = "user"
		}
		rows = append(rows, message{e, role, e.inquiry()})
	}
	writeNoStoreJSON(w, 200, map[string]any{"messages": rows, "next_before": nextBefore, "has_more": nextBefore != "", "seat_id": id, "session_id": session, "private_session": private, "workspace_id": ws, "zone": z})
}
