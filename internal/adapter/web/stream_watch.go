package web

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// A feed owns one set of ledger cursors per visible zone. Individual clients replay
// their resume cursors before draining live frames queued during the handshake.
type zoneFeed struct {
	wake      chan struct{}
	runtime   chan struct{}
	catalog   chan struct{}
	cancel    context.CancelFunc
	listeners map[chan any]struct{}
}

func (s *Server) wakeFeed(z zone.Zone, runtimeOnly bool) {
	if s == nil || s.stream == nil {
		return
	}
	s.subMu.Lock()
	defer s.subMu.Unlock()
	if feed := s.stream.feeds[z]; feed != nil {
		wake := feed.wake
		if runtimeOnly {
			wake = feed.runtime
		}
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

func (s *Server) NotifyNodeCatalog(z zone.Zone) {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	if feed := s.stream.feeds[z]; feed != nil {
		select {
		case feed.catalog <- struct{}{}:
		default:
		}
	}
}

// notifyReleaseCI pushes a synthetic release.ci.changed frame directly to
// active zone stream listeners so /releases refreshes immediately when remote
// CI status transitions without a ledger append.
func (s *Server) notifyReleaseCI(z zone.Zone) {
	if s == nil || s.stream == nil {
		return
	}
	s.subMu.Lock()
	defer s.subMu.Unlock()
	feed := s.stream.feeds[z]
	if feed == nil {
		return
	}
	frame := map[string]any{"type": "release.ci.changed", "zone": z}
	for ch := range feed.listeners {
		select {
		case ch <- frame:
		default:
		}
	}
}

// notifyOperationProgress pushes a transient operation.progress frame to active
// stream listeners so long-running confirmation dialogs can render determinate
// progress bars (current/total + stage label) without writing ledger noise.
func (s *Server) notifyOperationProgress(z zone.Zone, workspaceID, kind, targetID string, current, total int, label string) {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	feed := s.stream.feeds[z]
	if feed == nil {
		return
	}
	frame := map[string]any{
		"type":         "operation.progress",
		"zone":         z,
		"workspace_id": workspaceID,
		"kind":         kind,
		"target_id":    targetID,
		"current":      current,
		"total":        total,
		"label":        label,
	}
	for ch := range feed.listeners {
		select {
		case ch <- frame:
		default:
		}
	}
}

// notifyDockUIGuide pushes a transient dock.ui_guide frame immediately when an agent
// calls nerv_ui_guide so the browser can navigate/fill/highlight without waiting for turn end.
func (s *Server) notifyDockUIGuide(ev app.UIGuideEvent) {
	if len(ev.Commands) == 0 {
		return
	}
	s.subMu.Lock()
	defer s.subMu.Unlock()
	feed := s.stream.feeds[ev.Zone]
	if feed == nil {
		return
	}
	frame := map[string]any{
		"type":         "dock.ui_guide",
		"zone":         ev.Zone,
		"workspace_id": ev.WorkspaceID,
		"seat_id":      ev.SeatID,
		"session_id":   ev.SessionID,
		"inquiry_id":   ev.InquiryID,
		"request_id":   ev.RequestID,
		"guide_seq":    ev.GuideSeq,
		"commands":     ev.Commands,
	}
	for ch := range feed.listeners {
		select {
		case ch <- frame:
		default:
		}
	}
}

func (s *Server) subscribeStream(z zone.Zone) (<-chan any, func(), error) {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	feed := s.stream.feeds[z]
	if feed == nil {
		var watcher *fsnotify.Watcher
		var root string
		if disk, ok := s.store.(interface{ Root() string }); ok {
			var err error
			root, err = filepath.Abs(disk.Root())
			if err != nil {
				return nil, nil, err
			}
			watcher, err = fsnotify.NewWatcher()
			if err != nil {
				return nil, nil, err
			}
			if err = watchStateTree(watcher, root, root, z); err != nil {
				watcher.Close()
				return nil, nil, err
			}
		}
		ctx, cancel := context.WithCancel(s.bgCtx)
		feed = &zoneFeed{wake: make(chan struct{}, 1), runtime: make(chan struct{}, 1), catalog: make(chan struct{}, 1), cancel: cancel, listeners: make(map[chan any]struct{})}
		cursors := make(map[string]int64)
		s.streamInit(ctx, z, nil, cursors, func(any) error { return nil })
		var runs []app.ActiveRunInfo
		var history string
		var residentRevision uint64
		if s.svc != nil {
			runs = s.svc.ListActiveRuns(z)
			residentRevision = s.svc.ResidentSessionRevision(z)
			history = s.svc.RuntimeHistoryFingerprint(ctx, z)
		}
		s.stream.feeds[z] = feed
		go s.runZoneFeed(ctx, z, feed, watcher, root, cursors, runs, history, residentRevision)
	}
	ch := make(chan any, 128)
	feed.listeners[ch] = struct{}{}
	return ch, func() {
		s.subMu.Lock()
		defer s.subMu.Unlock()
		delete(feed.listeners, ch)
		if len(feed.listeners) == 0 {
			s.stopZoneFeed(z, feed)
		}
	}, nil
}

// Caller holds subMu. Closing a lagging connection lets its own cursor drive replay.
func (s *Server) stopZoneFeed(z zone.Zone, feed *zoneFeed) {
	if s.stream.feeds[z] != feed {
		return
	}
	delete(s.stream.feeds, z)
	feed.cancel()
	for ch := range feed.listeners {
		delete(feed.listeners, ch)
		close(ch)
	}
}

func (s *Server) runZoneFeed(ctx context.Context, z zone.Zone, feed *zoneFeed, watcher *fsnotify.Watcher, root string, cursors map[string]int64, runs []app.ActiveRunInfo, history string, residentRevision uint64) {
	defer func() {
		if watcher != nil {
			watcher.Close()
		}
		s.subMu.Lock()
		defer s.subMu.Unlock()
		s.stopZoneFeed(z, feed)
	}()
	var events <-chan fsnotify.Event
	var errs <-chan error
	if watcher != nil {
		events, errs = watcher.Events, watcher.Errors
	}
	send := func(frame any) error {
		s.subMu.Lock()
		defer s.subMu.Unlock()
		for ch := range feed.listeners {
			select {
			case ch <- frame:
			default:
				delete(feed.listeners, ch)
				close(ch)
			}
		}
		if len(feed.listeners) == 0 {
			s.stopZoneFeed(z, feed)
		}
		return ctx.Err()
	}
	var ledgerDirty, runtimeDirty bool
	var timer *time.Timer
	var pending <-chan time.Time
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-errs:
			return // reconnect installs fresh watches and replays from client cursors
		case ev, ok := <-events:
			if !ok {
				return
			}
			if ev.Name == root && (ev.Has(fsnotify.Rename) || ev.Has(fsnotify.Remove)) {
				return
			}
			if ev.Has(fsnotify.Create) && watchedDirectory(root, ev.Name, z) {
				if err := watchStateTree(watcher, root, ev.Name, z); err != nil {
					return
				}
			} else if !watchedFile(root, ev.Name, z) || ev.Op == fsnotify.Chmod {
				continue
			}
			rel, _ := filepath.Rel(root, ev.Name)
			tree, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
			if tree == "cases" || tree == "ledger" {
				ledgerDirty = true
			} else {
				runtimeDirty = true
			}
		case <-feed.catalog:
			if err := send(map[string]any{"type": "node.catalog.changed", "zone": z}); err != nil {
				return
			}
			continue
		case <-feed.runtime:
			runtimeDirty = true
		case <-feed.wake:
			ledgerDirty, runtimeDirty = true, true
		case <-pending:
			pending = nil
			if ledgerDirty {
				if err := s.streamPoll(ctx, z, cursors, send); err != nil {
					return
				}
				ledgerDirty = false
			}
			if runtimeDirty && s.svc != nil {
				runtimeDirty = false
				if next := s.svc.ResidentSessionRevision(z); next != residentRevision {
					residentRevision = next
					if err := send(map[string]any{"type": "seat.sessions.changed", "zone": z}); err != nil {
						return
					}
				}
				next := s.svc.ListActiveRuns(z)
				nextHistory := s.svc.RuntimeHistoryFingerprint(ctx, z)
				frame := runtimeFrame(z, runs, next, nextHistory != history)
				runs, history = next, nextHistory
				if frame != nil {
					if err := send(frame); err != nil {
						return
					}
				}
			}
			continue
		}
		// A one-shot batch window is armed only by activity. Idle feeds do no reads.
		if pending == nil {
			if timer == nil {
				timer = time.NewTimer(40 * time.Millisecond)
			} else {
				timer.Reset(40 * time.Millisecond)
			}
			pending = timer.C
		}
	}
}

type outputTail struct {
	workspaceID, sessionID, seatID string
	CaseID                         string           `json:"case_id,omitempty"`
	CacheUsage                     *port.CacheUsage `json:"cache_usage,omitempty"`
	TokensUsed                     int              `json:"tokens_used,omitempty"`
	RunID                          string           `json:"run_id"`
	ArchiveBytes                   int64            `json:"archive_bytes,omitempty"`
	LatestOutput                   string           `json:"latest_output"`
	OutputHeadline                 string           `json:"output_headline"`
	Compacting                     bool             `json:"compacting,omitempty"`
	CompactionNote                 string           `json:"compaction_note,omitempty"`
	UpdatedAt                      string           `json:"updated_at"`
}

func runtimeFrame(z zone.Zone, old, next []app.ActiveRunInfo, historyChanged bool) map[string]any {
	frame := map[string]any{"type": "stream.output", "zone": z}
	if historyChanged || len(old) != len(next) {
		return frame
	}
	var tails []outputTail
	for i, run := range next {
		prev := old[i]
		prev.ArchiveBytes = run.ArchiveBytes
		prev.LatestOutput, prev.OutputHeadline, prev.UpdatedAt = run.LatestOutput, run.OutputHeadline, run.UpdatedAt
		prev.Compacting, prev.CompactionNote = run.Compacting, run.CompactionNote
		prev.TokensUsed, prev.CacheUsage = run.TokensUsed, run.CacheUsage
		if prev != run {
			return frame
		}
		before := old[i]
		sameUsage := before.CacheUsage == run.CacheUsage || (before.CacheUsage != nil && run.CacheUsage != nil && *before.CacheUsage == *run.CacheUsage)
		if before.ArchiveBytes == run.ArchiveBytes && sameUsage && before.TokensUsed == run.TokensUsed && before.LatestOutput == run.LatestOutput && before.OutputHeadline == run.OutputHeadline && before.Compacting == run.Compacting && before.CompactionNote == run.CompactionNote && before.UpdatedAt == run.UpdatedAt {
			continue
		}
		tails = append(tails, outputTail{ArchiveBytes: run.ArchiveBytes, RunID: run.RunID, CaseID: run.CaseID, LatestOutput: run.LatestOutput, OutputHeadline: run.OutputHeadline, Compacting: run.Compacting, CompactionNote: run.CompactionNote, UpdatedAt: run.UpdatedAt, workspaceID: run.WorkspaceID, seatID: run.SeatID, sessionID: run.SessionID, CacheUsage: run.CacheUsage, TokensUsed: run.TokensUsed})
	}
	if len(tails) == 0 {
		return nil
	}
	frame["tails"] = tails
	return frame
}

func (s *Server) activeOutputTails(z zone.Zone) []outputTail {
	if s.svc == nil {
		return nil
	}
	runs := s.svc.ListActiveRuns(z)
	if len(runs) == 0 {
		return nil
	}
	tails := make([]outputTail, 0, len(runs))
	for _, run := range runs {
		tails = append(tails, outputTail{
			RunID:        run.RunID,
			CaseID:       run.CaseID,
			ArchiveBytes: run.ArchiveBytes, LatestOutput: run.LatestOutput,
			OutputHeadline: run.OutputHeadline,
			Compacting:     run.Compacting,
			CompactionNote: run.CompactionNote,
			UpdatedAt:      run.UpdatedAt,
			workspaceID:    run.WorkspaceID,
			seatID:         run.SeatID,
			sessionID:      run.SessionID,
			CacheUsage:     run.CacheUsage,
			TokensUsed:     run.TokensUsed,
		})
	}
	return tails
}

func watchedDirectory(root, name string, z zone.Zone) bool {
	rel, err := filepath.Rel(root, name)
	if err != nil {
		return false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	switch parts[0] {
	case ".", "active-runs":
		return len(parts) == 1
	case "cases":
		return len(parts) <= 2
	case "ledger", "case-steps", "case-outputs", "case-steering", "seat-inquiries":
		return len(parts) == 1 || len(parts) == 2 && (parts[1] == "open" || z == zone.Secure && parts[1] == "secure")
	}
	return false
}

func watchedFile(root, name string, z zone.Zone) bool {
	dir, base := filepath.Dir(name), filepath.Base(name)
	if !watchedDirectory(root, dir, z) {
		return false
	}
	switch filepath.Base(filepath.Dir(dir)) {
	case "cases":
		return base == "events.jsonl"
	case "ledger":
		return base == "global.jsonl"
	case "case-outputs", "case-steering", "seat-inquiries":
		return strings.HasSuffix(base, ".jsonl")
	case "case-steps":
		return strings.HasSuffix(base, ".json")
	}
	return dir == filepath.Join(root, "active-runs") && strings.HasSuffix(base, ".json")
}

func watchStateTree(w *fsnotify.Watcher, root, start string, z zone.Zone) error {
	return filepath.WalkDir(start, func(path string, d fs.DirEntry, err error) error {
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		if !watchedDirectory(root, path, z) {
			return filepath.SkipDir
		}
		if err := w.Add(path); !os.IsNotExist(err) {
			return err
		}
		return filepath.SkipDir
	})
}
