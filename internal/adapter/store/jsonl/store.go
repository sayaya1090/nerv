package jsonl

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var (
	_ port.LedgerStore            = (*Store)(nil)
	_ port.ConditionalLedgerStore = (*Store)(nil)
)

var ErrLedgerZoneDenied = errors.New("reader zone is not permitted to read target global ledger")

const indexCheckpointStride = 100

type offsetCheckpoint struct {
	Seq    int64 `json:"seq"`
	Offset int64 `json:"offset"`
}

type streamCache struct {
	info       os.FileInfo
	generation uint64
	prefix     hash.Hash
	checked    int

	mu     sync.RWMutex
	warm   bool
	size   int64
	events []ledger.Event
}

// Store implements port.LedgerStore over physically separated append-only JSONL files:
//   - <root>/ledger/secure/global.jsonl
//   - <root>/ledger/open/global.jsonl
//   - <root>/cases/<caseId>/events.jsonl
//
// Cross-process safety is enforced via OS-level exclusive flock (<path>.lock), and read scalability
// is maintained via per-stream RWMutex locking, incremental byte-offset delta tailing, and sparse
// checkpoint indexes (<path>.idx.json).
type Store struct {
	root    string
	mu      sync.RWMutex
	streams map[string]*streamCache
}

func (s *Store) getStream(path string) *streamCache {
	s.mu.RLock()
	sc := s.streams[path]
	s.mu.RUnlock()
	if sc != nil {
		return sc
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.streams == nil {
		s.streams = make(map[string]*streamCache)
	}
	sc = s.streams[path]
	if sc == nil {
		sc = &streamCache{}
		s.streams[path] = sc
	}
	return sc
}

// New opens or initializes a 2-tier zone-separated JSONL store at root.
func New(root string) (*Store, error) {
	for _, sub := range []string{
		filepath.Join(root, "ledger", "secure"),
		filepath.Join(root, "ledger", "open"),
		filepath.Join(root, "cases"),
		filepath.Join(root, "active-runs"),
		filepath.Join(root, "case-outputs", "secure"),
		filepath.Join(root, "case-outputs", "open"),
		filepath.Join(root, "case-steering", "secure"),
		filepath.Join(root, "case-steering", "open"),
		filepath.Join(root, "seat-inquiries", "secure"),
		filepath.Join(root, "seat-inquiries", "open"),
	} {
		if err := os.MkdirAll(sub, 0o700); err != nil {
			return nil, err
		}
	}
	return &Store{root: root, streams: make(map[string]*streamCache)}, nil
}

// OpenExisting opens a coordinator store without initializing missing directories.
func OpenExisting(root string) (*Store, error) {
	if root == "" {
		return nil, errors.New("state directory required")
	}
	for _, sub := range []string{"cases", "ledger/secure", "active-runs"} {
		info, err := os.Lstat(filepath.Join(root, sub))
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("invalid state directory: %s", sub)
		}
	}
	return &Store{root: root, streams: make(map[string]*streamCache)}, nil
}

// Root returns the base state directory path of this Store.
func (s *Store) Root() string {
	return s.root
}

func (s *Store) globalPath(z zone.Zone) (string, error) {
	if !z.Valid() {
		return "", zone.ErrInvalidZone
	}
	return filepath.Join(s.root, "ledger", string(z), "global.jsonl"), nil
}

func (s *Store) casePath(caseID string) (string, error) {
	clean := filepath.Base(strings.TrimSpace(caseID))
	if clean == "" || clean == "." || clean == ".." || clean != caseID {
		return "", fmt.Errorf("invalid case_id %q", caseID)
	}
	return filepath.Join(s.root, "cases", clean, "events.jsonl"), nil
}

func (s *Store) AppendGlobal(_ context.Context, targetZone zone.Zone, evs ...ledger.Event) ([]int64, error) {
	path, err := s.globalPath(targetZone)
	if err != nil {
		return nil, err
	}
	stream := "global:" + string(targetZone)
	return s.appendFile(path, stream, targetZone, nil, evs...)
}

// AppendGlobalIfSeq atomically verifies under the exclusive `.lock` flock that the latest committed sequence
// in targetZone equals expectedLastSeq before appending evs, returning port.ErrLedgerSeqConflict otherwise.
func (s *Store) AppendGlobalIfSeq(_ context.Context, targetZone zone.Zone, expectedLastSeq int64, evs ...ledger.Event) ([]int64, error) {
	path, err := s.globalPath(targetZone)
	if err != nil {
		return nil, err
	}
	stream := "global:" + string(targetZone)
	return s.appendFile(path, stream, targetZone, &expectedLastSeq, evs...)
}

func (s *Store) ReadGlobal(_ context.Context, readerZone, targetZone zone.Zone, fromSeq int64) ([]ledger.Event, error) {
	if !zone.CanReadLedger(readerZone, targetZone) {
		return nil, fmt.Errorf("%w: reader=%s target=%s", ErrLedgerZoneDenied, readerZone, targetZone)
	}
	path, err := s.globalPath(targetZone)
	if err != nil {
		return nil, err
	}
	return s.readStreamFrom(path, fromSeq)
}

func (s *Store) AppendCase(_ context.Context, caseID string, evs ...ledger.Event) ([]int64, error) {
	path, err := s.casePath(caseID)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return s.appendFile(path, "case:"+caseID, "", nil, evs...)
}

// WithCaseSeq holds the same process and file locks as AppendCase while
// committing a dependent operation (e.g. a release scope change). The callback
// must not access a case stream. Lock order is case before global.
func (s *Store) WithCaseSeq(ctx context.Context, caseID string, seq int64, commit func() error) error {
	path, err := s.casePath(caseID)
	if err != nil {
		return err
	}
	sc := s.getStream(path)
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return withExclusiveFileLock(path+".lock", func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.syncStreamLocked(sc, path); err != nil {
			return err
		}
		if len(sc.events) == 0 || sc.events[len(sc.events)-1].Seq != seq {
			return port.ErrLedgerSeqConflict
		}
		return commit()
	})
}

// AppendCaseIfSeq atomically verifies under the exclusive per-case `.lock` flock that the latest committed
// sequence in caseID equals expectedLastSeq before appending evs, returning port.ErrLedgerSeqConflict otherwise.
func (s *Store) AppendCaseIfSeq(_ context.Context, caseID string, expectedLastSeq int64, evs ...ledger.Event) ([]int64, error) {
	path, err := s.casePath(caseID)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return s.appendFile(path, "case:"+caseID, "", &expectedLastSeq, evs...)
}

func (s *Store) ReadCase(_ context.Context, caseID string, fromSeq int64) ([]ledger.Event, error) {
	path, err := s.casePath(caseID)
	if err != nil {
		return nil, err
	}
	return s.readStreamFrom(path, fromSeq)
}

func (s *Store) ListCases(_ context.Context) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(s.root, "cases"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var ids []string
	for _, e := range entries {
		if e.IsDir() {
			ids = append(ids, e.Name())
		}
	}
	slices.Sort(ids)
	return ids, nil
}

func (s *Store) appendFile(path, stream string, forceZone zone.Zone, expectedLastSeq *int64, evs ...ledger.Event) ([]int64, error) {
	return s.appendGuarded(path, stream, forceZone, expectedLastSeq, nil, evs...)
}

// AppendPeerVerification checks both streams under the case-before-global
// lock order used by WithCaseSeq. A stale verdict must never be retried.
func (s *Store) AppendPeerVerification(ctx context.Context, caseSeq, globalSeq int64, ev ledger.Event) error {
	if ev.Type != ledger.PeerWorkUpdated || ev.Zone != zone.Secure {
		return fmt.Errorf("invalid verification event")
	}
	path, err := s.casePath(ev.CaseID)
	if err != nil {
		return err
	}
	global, err := s.globalPath(ev.Zone)
	if err != nil {
		return err
	}
	guard := func(write func() error) error {
		sc := s.getStream(global)
		sc.mu.Lock()
		defer sc.mu.Unlock()
		return withExclusiveFileLock(global+".lock", func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := s.syncStreamLocked(sc, global); err != nil {
				return err
			}
			if len(sc.events) == 0 || sc.events[len(sc.events)-1].Seq != globalSeq {
				return port.ErrLedgerSeqConflict
			}
			return write()
		})
	}
	_, err = s.appendGuarded(path, "case:"+ev.CaseID, "", &caseSeq, guard, ev)
	return err
}

// AppendCaseAtReleaseSeq locks case before global, just like WithCaseSeq.
// A plan edit in another process cannot slip between checking the membership
// snapshot and writing the case event.
func (s *Store) AppendCaseAtReleaseSeq(ctx context.Context, id string, caseSeq, globalSeq int64, ev ledger.Event) error {
	if ev.CaseID != id || (ev.Type != ledger.CaseReleaseOptionsUpdated && ev.Type != ledger.CasePRLinked && !(ev.Type == ledger.CaseScopeExpanded && ev.Actor.Kind == "manager")) {
		return errors.New("invalid assignment event")
	}
	path, err := s.casePath(id)
	if err != nil {
		return err
	}
	global, err := s.globalPath(ev.Zone)
	if err != nil {
		return err
	}
	guard := func(commit func() error) error {
		sc := s.getStream(global)
		sc.mu.Lock()
		defer sc.mu.Unlock()
		return withExclusiveFileLock(global+".lock", func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := s.syncStreamLocked(sc, global); err != nil {
				return err
			}
			var seq int64
			if n := len(sc.events); n > 0 {
				seq = sc.events[n-1].Seq
			}
			if seq != globalSeq {
				return port.ErrLedgerSeqConflict
			}
			return commit()
		})
	}
	_, err = s.appendGuarded(path, "case:"+id, "", &caseSeq, guard, ev)
	return err
}

func (s *Store) appendGuarded(path, stream string, forceZone zone.Zone, expectedLastSeq *int64, guard func(func() error) error, evs ...ledger.Event) ([]int64, error) {
	if len(evs) == 0 {
		return nil, nil
	}
	sc := s.getStream(path)
	sc.mu.Lock()
	defer sc.mu.Unlock()

	var assigned []int64
	write := func() error {
		if err := s.syncStreamLocked(sc, path); err != nil {
			return err
		}
		var lastSeq int64
		if len(sc.events) > 0 {
			lastSeq = sc.events[len(sc.events)-1].Seq
		}
		if expectedLastSeq != nil && lastSeq != *expectedLastSeq {
			return fmt.Errorf("%w: stream %s got seq %d, expected %d", port.ErrLedgerSeqConflict, stream, lastSeq, *expectedLastSeq)
		}

		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return err
		}
		defer f.Close()

		// Cached prefix must not survive a partial or failed append.
		committed := false
		defer func() {
			if !committed {
				sc.warm = false
			}
		}()
		currOffset := sc.size
		var newCheckpoints []offsetCheckpoint
		assigned = make([]int64, 0, len(evs))
		appendedEvents := make([]ledger.Event, 0, len(evs))
		now := time.Now()

		for _, ev := range evs {
			lastSeq++
			if ev.SchemaVersion == 0 {
				ev.SchemaVersion = ledger.CurrentSchemaVersion
			}
			ev.Seq = lastSeq
			ev.Stream = stream
			if forceZone != "" {
				ev.Zone = forceZone
			}
			if ev.TS.IsZero() {
				ev.TS = now
			}
			if len(ev.Data) == 0 {
				ev.Data = json.RawMessage("{}")
			}
			b, err := json.Marshal(ev)
			if err != nil {
				return err
			}
			line := append(b, '\n')
			eventStartOffset := currOffset
			n, err := f.Write(line)
			if err != nil {
				return err
			}
			sc.prefix.Write(line)
			currOffset += int64(n)
			if lastSeq%indexCheckpointStride == 0 {
				newCheckpoints = append(newCheckpoints, offsetCheckpoint{Seq: lastSeq, Offset: eventStartOffset})
			}
			assigned = append(assigned, lastSeq)
			appendedEvents = append(appendedEvents, ev)
		}
		if err := f.Sync(); err != nil {
			return err
		}
		sc.info, err = f.Stat()
		if err != nil {
			return err
		}
		committed = true
		sc.size = currOffset
		sc.events = append(sc.events, appendedEvents...)
		sc.warm = true
		if len(newCheckpoints) > 0 {
			_ = appendIndexCheckpoints(path+".idx.json", newCheckpoints)
		}
		return nil
	}
	lockErr := withExclusiveFileLock(path+".lock", func() error {
		if guard != nil {
			return guard(write)
		}
		return write()
	})
	if lockErr != nil {
		return nil, lockErr
	}
	return assigned, nil
}

func (s *Store) readStreamFrom(path string, fromSeq int64) ([]ledger.Event, error) {
	sc := s.getStream(path)

	// Fast concurrent read path: when the stream cache is warm and file identity and metadata
	// are unchanged, serve directly under per-stream RLock without blocking other readers
	// or touching any other stream.
	sc.mu.RLock()
	if sc.warm {
		info, statErr := os.Stat(path)
		if statErr == nil && sc.matches(info) {
			out := sliceEventsAfter(sc.events, fromSeq)
			sc.mu.RUnlock()
			return out, nil
		}
		if errors.Is(statErr, os.ErrNotExist) && sc.size == 0 && len(sc.events) == 0 {
			sc.mu.RUnlock()
			return nil, nil
		}
	}
	sc.mu.RUnlock()

	// Slow path: cold start or on-disk version changed (external append / truncation).
	sc.mu.Lock()
	defer sc.mu.Unlock()

	// Fast cold-start path when caller requests only tail events (fromSeq > 0) and cache is cold:
	// jump directly to the nearest sparse byte-offset checkpoint instead of scanning from byte 0.
	if !sc.warm && fromSeq > 0 {
		if startOffset, ok := lookupIndexOffset(path+".idx.json", fromSeq); ok && startOffset > 0 {
			evs, _, err := readDeltaFromOffset(path, startOffset, io.Discard)
			if err != nil {
				return nil, err
			}
			var filtered []ledger.Event
			for _, ev := range evs {
				if ev.Seq > fromSeq {
					filtered = append(filtered, ev)
				}
			}
			return filtered, nil
		}
	}

	if err := s.syncStreamLocked(sc, path); err != nil {
		return nil, err
	}
	return sliceEventsAfter(sc.events, fromSeq), nil
}

func sliceEventsAfter(events []ledger.Event, fromSeq int64) []ledger.Event {
	n := len(events)
	if n == 0 {
		return nil
	}
	if fromSeq > 0 && events[n-1].Seq <= fromSeq {
		return nil
	}
	idx := 0
	if fromSeq > 0 {
		idx = sort.Search(n, func(i int) bool {
			return events[i].Seq > fromSeq
		})
		if idx >= n {
			return nil
		}
	}
	out := make([]ledger.Event, n-idx)
	copy(out, events[idx:])
	return out
}

// syncStreamLocked reuses an append offset only for a proven prefix. A
// different process may truncate and regrow the same inode between reads.
func (s *Store) syncStreamLocked(sc *streamCache, path string) error {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		if !sc.warm || sc.info != nil {
			sc.resetStream()
		}
		return nil
	}
	if err != nil {
		return err
	}
	if sc.warm && sc.matches(info) {
		return nil
	}
	if !sc.warm || sc.info == nil || !os.SameFile(sc.info, info) || info.Size() < sc.size || !sc.prefixMatches(path) {
		sc.resetStream()
	}
	delta, end, err := readDeltaFromOffset(path, sc.size, sc.prefix)
	if err != nil {
		sc.warm = false
		return err
	}
	sc.events = append(sc.events, delta...)
	sc.size = end
	sc.info = info
	return nil
}

func (sc *streamCache) resetStream() {
	sc.generation++
	sc.prefix = sha256.New()
	sc.checked = 0
	sc.events = nil
	sc.size = 0
	sc.info = nil
	sc.warm = true
}

func readDeltaFromOffset(path string, offset int64, prefix io.Writer) ([]ledger.Event, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, 0, nil
		}
		return nil, offset, err
	}
	defer f.Close()

	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return nil, offset, err
		}
	}
	var out []ledger.Event
	reader := bufio.NewReaderSize(f, 64*1024)
	curr := offset
	for {
		lineBytes, rErr := reader.ReadBytes('\n')
		if len(lineBytes) > 0 {
			// Only consume complete newline-terminated JSONL records so partial concurrent writes are never misread.
			if lineBytes[len(lineBytes)-1] != '\n' && errors.Is(rErr, io.EOF) {
				break
			}
			prefix.Write(lineBytes)
			curr += int64(len(lineBytes))
			trimmed := strings.TrimSpace(string(lineBytes))
			if trimmed != "" {
				var ev ledger.Event
				if err := json.Unmarshal([]byte(trimmed), &ev); err != nil {
					return nil, offset, err
				}
				out = append(out, ev)
			}
		}
		if rErr != nil {
			if errors.Is(rErr, io.EOF) {
				break
			}
			return nil, offset, rErr
		}
	}
	return out, curr, nil
}

func appendIndexCheckpoints(idxPath string, added []offsetCheckpoint) error {
	var existing []offsetCheckpoint
	if b, err := os.ReadFile(idxPath); err == nil && len(b) > 0 {
		_ = json.Unmarshal(b, &existing)
	}
	existing = append(existing, added...)
	b, err := json.Marshal(existing)
	if err != nil {
		return err
	}
	tmp := idxPath + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, idxPath)
}

func lookupIndexOffset(idxPath string, fromSeq int64) (int64, bool) {
	b, err := os.ReadFile(idxPath)
	if err != nil || len(b) == 0 {
		return 0, false
	}
	var ckpts []offsetCheckpoint
	if err := json.Unmarshal(b, &ckpts); err != nil || len(ckpts) == 0 {
		return 0, false
	}
	var best int64
	found := false
	for _, c := range ckpts {
		if c.Seq <= fromSeq {
			best = c.Offset
			found = true
		} else {
			break
		}
	}
	return best, found
}
