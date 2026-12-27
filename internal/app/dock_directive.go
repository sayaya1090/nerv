package app

import (
	"github.com/sayaya1090/nerv/internal/core/zone"
	"time"
)

// Consult steering is local to the owning process and the next authenticated
// dock request in the same conversation. Never start a tool turn by itself.
type dockDirectiveKey struct{ workspace, seat, session string }
type dockDirective struct {
	runID, text string
	expires     time.Time
}

func (s *Service) QueueDockDirective(run ActiveRunInfo, directive string) bool {
	s.activeRunsMu.Lock()
	defer s.activeRunsMu.Unlock()
	active, ok := s.activeRuns[run.RunID]
	if !ok || active.userCancelled || active.info.Zone != zone.Secure || active.info.CaseID != "" ||
		active.info.Mode != "consult" || active.info.RequestID == "" || active.info.WorkspaceID != run.WorkspaceID ||
		active.info.SeatID != run.SeatID || active.info.SessionID != run.SessionID ||
		run.SessionID == "" || directive == "" {
		return false
	}
	key := dockDirectiveKey{run.WorkspaceID, run.SeatID, run.SessionID}
	if s.dockDirectives == nil {
		s.dockDirectives = make(map[dockDirectiveKey]dockDirective)
	}
	now := time.Now()
	for k, item := range s.dockDirectives {
		if !now.Before(item.expires) {
			delete(s.dockDirectives, k)
		}
	}
	if prev, found := s.dockDirectives[key]; found {
		if prev.runID != run.RunID {
			return false
		}
		directive = prev.text + "\n" + directive
	}
	if len(directive) > 16384 {
		return false
	}
	s.dockDirectives[key] = dockDirective{run.RunID, directive, now.Add(10 * time.Minute)}
	return true
}

func (s *Service) takeDockDirective(ws, seat, session string) string {
	s.activeRunsMu.Lock()
	defer s.activeRunsMu.Unlock()
	key := dockDirectiveKey{ws, seat, session}
	item := s.dockDirectives[key]
	delete(s.dockDirectives, key)
	if time.Now().Before(item.expires) {
		return item.text
	}
	return ""
}
