package jsonl

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"

	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func (sc *streamCache) matches(info os.FileInfo) bool {
	return sc.info != nil && info.Size() == sc.size && os.SameFile(sc.info, info) && sc.info.ModTime().Equal(info.ModTime()) && sameChangeTime(sc.info, info)
}

// Only needed on external growth. In-process appends extend the digest
// directly while holding the stream lock.
func (sc *streamCache) prefixMatches(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	_, err = io.CopyN(h, f, sc.size)
	return err == nil && bytes.Equal(h.Sum(nil), sc.prefix.Sum(nil))
}

func (s *Store) ReadCaseDelta(ctx context.Context, id string, prev port.LedgerCursor) ([]ledger.Event, port.LedgerCursor, error) {
	path, err := s.casePath(id)
	if err != nil {
		return nil, prev, err
	}
	return s.readDelta(ctx, path, prev)
}

func (s *Store) ReadGlobalDelta(ctx context.Context, reader, target zone.Zone, prev port.LedgerCursor) ([]ledger.Event, port.LedgerCursor, error) {
	if !zone.CanReadLedger(reader, target) {
		return nil, prev, ErrLedgerZoneDenied
	}
	path, err := s.globalPath(target)
	if err != nil {
		return nil, prev, err
	}
	return s.readDelta(ctx, path, prev)
}

func (s *Store) readDelta(ctx context.Context, path string, prev port.LedgerCursor) ([]ledger.Event, port.LedgerCursor, error) {
	if err := ctx.Err(); err != nil {
		return nil, prev, err
	}
	sc := s.getStream(path)
	sc.mu.Lock()
	defer sc.mu.Unlock()
	// Retry once from disk if a cached suffix cannot establish continuity.
	for attempt := 0; ; attempt++ {
		if err := s.syncStreamLocked(sc, path); err != nil {
			return nil, prev, err
		}
		if sc.info != nil && sc.size != sc.info.Size() {
			sc.warm = false
			if attempt == 0 {
				continue
			}
			return nil, prev, io.ErrUnexpectedEOF
		}
		for sc.checked < len(sc.events) && sc.events[sc.checked].Seq == int64(sc.checked+1) {
			sc.checked++
		}
		if sc.checked == len(sc.events) {
			break
		}
		sc.warm = false
		if attempt > 0 {
			return nil, prev, fmt.Errorf("non-contiguous ledger sequence at %d", sc.checked+1)
		}
	}
	next := port.LedgerCursor{Generation: sc.generation, Seq: int64(len(sc.events))}
	if prev.Generation != next.Generation || prev.Seq > next.Seq || prev.Seq < 0 {
		prev.Seq = 0
	}
	return sliceEventsAfter(sc.events, prev.Seq), next, nil
}
