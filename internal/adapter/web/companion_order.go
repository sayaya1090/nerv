package web

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

const companionOrderPath = "/api/me/companion-order"

type companionOrder struct {
	SeatIDs     []string `json:"seat_ids"`
	Revision    string   `json:"revision"`
	Initialized bool     `json:"initialized"`
}

type orderUpdate struct {
	SeatIDs  []string `json:"seat_ids"`
	Revision string   `json:"revision"`
}

// Resolve the explicit selector before normal workspace authorization. Members
// must never fall back to their first workspace for a node-wide request.
func companionOrderRequest(w http.ResponseWriter, r *http.Request, session *loginSession) (*http.Request, bool) {
	if session == nil {
		writeNoStoreJSON(w, 403, map[string]string{"error": "personal session required", "code": "personal_scope_unavailable"})
		return nil, false
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	id := q.Get("workspace_id")
	headers := r.Header.Values("X-Nerv-Workspace")
	if err != nil || len(q["zone"]) > 1 || len(q["workspace_id"]) > 1 ||
		(id == "" && (q.Has("workspace_id") || session.grant.Role == zone.RoleMember)) ||
		len(headers) > 1 || (len(headers) == 1 && headers[0] != "" && headers[0] != id) {
		writeJSONError(w, 403, "invalid companion order scope")
		return nil, false
	}
	if id != "" {
		r = r.Clone(r.Context())
		r.Header.Set("X-Nerv-Workspace", id)
	}
	return r, true
}

func (s *Server) handleWorkspaceCompanionOrder(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	s.serveCompanionOrder(w, r, wc.zone, wc.current.ID)
}

func (s *Server) handleCompanionOrder(w http.ResponseWriter, r *http.Request) {
	if z, ok := s.authorizeZoneParam(w, r); ok {
		s.serveCompanionOrder(w, r, z, "")
	}
}

func decodeOrder(w http.ResponseWriter, r *http.Request) (orderUpdate, bool) {
	var in orderUpdate
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF || in.SeatIDs == nil || strings.TrimSpace(in.Revision) == "" {
		return in, false
	}
	seen := make(map[string]bool, len(in.SeatIDs))
	for _, id := range in.SeatIDs {
		if id == "" || strings.TrimSpace(id) != id || seen[id] {
			return in, false
		}
		seen[id] = true
	}
	return in, true
}

// Empty priority lists explicitly retain the default order, including after reset.
func projectOrder(ids []string, visible map[string]bool) []string {
	out := []string{}
	if len(ids) == 0 {
		return out
	}
	for _, id := range ids {
		if visible[id] {
			out = append(out, id)
			delete(visible, id)
		}
	}
	tail := len(out)
	for id := range visible {
		out = append(out, id)
	}
	slices.Sort(out[tail:])
	return out
}

func (s *Server) serveCompanionOrder(w http.ResponseWriter, r *http.Request, z zone.Zone, workspaceID string) {
	var in orderUpdate
	if r.Method == http.MethodPut {
		var ok bool
		if in, ok = decodeOrder(w, r); !ok {
			writeJSONError(w, 400, "invalid companion order")
			return
		}
	}
	all, err := s.svc.ListSeats(r.Context(), z)
	if err != nil {
		writeJSONError(w, 500, "cannot read seats")
		return
	}
	var allowed []string
	if workspaceID != "" {
		ws, ok := s.svc.Workspace(workspaceID)
		if !ok {
			writeJSONError(w, 403, "no access to workspace")
			return
		}
		allowed = append([]string{}, ws.Seats...)
	}
	visible := map[string]bool{}
	for id, st := range all {
		if seatVisibleInScope(id, st, z, allowed) {
			visible[id] = true
		}
	}
	for _, id := range in.SeatIDs {
		if !visible[id] {
			writeJSONError(w, 403, "seat outside visible scope")
			return
		}
	}
	session := requestSession(r)
	node := ""
	if s.nodeCatalog != nil {
		node = s.nodeCatalog.LocalID()
	}
	path := s.users.orderPath(node, session.grant, z, workspaceID)
	order, status := s.users.compareOrder(session, path, in)
	switch status {
	case 200:
		order.SeatIDs = projectOrder(order.SeatIDs, visible)
		writeNoStoreJSON(w, 200, order)
	case 409:
		writeJSONError(w, 409, "companion order revision conflict")
	case 403:
		writeJSONError(w, 403, "session expired")
	default:
		writeJSONError(w, 500, "cannot access companion order")
	}
}

func (u *nodeUsers) orderPath(node string, g userGrant, z zone.Zone, workspaceID string) string {
	key, _ := json.Marshal([]string{node, g.Issuer, g.Subject, string(z), workspaceID})
	return fmt.Sprintf("%s.order-%x", u.path, sha256.Sum256(key))
}

// Serialize compare-and-replace with other devices and grant revocation on
// this node. No request body, seat projection or response I/O under the lock.
func (u *nodeUsers) compareOrder(session *loginSession, path string, in orderUpdate) (companionOrder, int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	var current companionOrder
	if session.life.Err() != nil {
		return current, 403
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		current = companionOrder{SeatIDs: []string{}, Revision: "initial"}
	} else if err != nil || json.Unmarshal(data, &current) != nil || current.Revision == "" || !current.Initialized || current.SeatIDs == nil {
		return current, 500
	}
	if in.SeatIDs == nil {
		return current, 200
	}
	if current.Revision != in.Revision {
		return current, 409
	}
	revision, err := randomHexToken()
	if err != nil {
		return current, 500
	}
	next := companionOrder{SeatIDs: in.SeatIDs, Revision: revision, Initialized: true}
	if writeUserJSON(path, next) != nil {
		return current, 500
	}
	return next, 200
}
