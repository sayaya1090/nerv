package jsonl

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var _ port.LedgerStore = (*Store)(nil)

var ErrLedgerZoneDenied = errors.New("reader zone is not permitted to read target global ledger")

// Store implements port.LedgerStore over physically separated append-only JSONL files:
//   - <root>/ledger/secure/global.jsonl
//   - <root>/ledger/open/global.jsonl
//   - <root>/cases/<caseId>/events.jsonl
type Store struct {
	root string
	mu   sync.Mutex
	seqs map[string]int64
}

// New opens or initializes a 2-tier zone-separated JSONL store at root.
func New(root string) (*Store, error) {
	for _, sub := range []string{
		filepath.Join(root, "ledger", "secure"),
		filepath.Join(root, "ledger", "open"),
		filepath.Join(root, "cases"),
	} {
		if err := os.MkdirAll(sub, 0o700); err != nil {
			return nil, err
		}
	}
	return &Store{root: root, seqs: make(map[string]int64)}, nil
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
	return s.appendFile(path, stream, targetZone, evs...)
}

func (s *Store) ReadGlobal(_ context.Context, readerZone, targetZone zone.Zone, fromSeq int64) ([]ledger.Event, error) {
	if !zone.CanReadLedger(readerZone, targetZone) {
		return nil, fmt.Errorf("%w: reader=%s target=%s", ErrLedgerZoneDenied, readerZone, targetZone)
	}
	path, err := s.globalPath(targetZone)
	if err != nil {
		return nil, err
	}
	return readFileFrom(path, fromSeq)
}

func (s *Store) AppendCase(_ context.Context, caseID string, evs ...ledger.Event) ([]int64, error) {
	path, err := s.casePath(caseID)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return s.appendFile(path, "case:"+caseID, "", evs...)
}

func (s *Store) ReadCase(_ context.Context, caseID string, fromSeq int64) ([]ledger.Event, error) {
	path, err := s.casePath(caseID)
	if err != nil {
		return nil, err
	}
	return readFileFrom(path, fromSeq)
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

func (s *Store) appendFile(path, stream string, forceZone zone.Zone, evs ...ledger.Event) ([]int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	lastSeq, ok := s.seqs[path]
	if !ok {
		existing, err := readFileFrom(path, 0)
		if err != nil {
			return nil, err
		}
		if len(existing) > 0 {
			lastSeq = existing[len(existing)-1].Seq
		}
		s.seqs[path] = lastSeq
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	assigned := make([]int64, 0, len(evs))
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
			return nil, err
		}
		if _, err := f.Write(append(b, '\n')); err != nil {
			return nil, err
		}
		assigned = append(assigned, lastSeq)
	}
	if err := f.Sync(); err != nil {
		return nil, err
	}
	s.seqs[path] = lastSeq
	return assigned, nil
}

func readFileFrom(path string, fromSeq int64) ([]ledger.Event, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()

	var out []ledger.Event
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var ev ledger.Event
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			return nil, err
		}
		if ev.Seq > fromSeq {
			out = append(out, ev)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
