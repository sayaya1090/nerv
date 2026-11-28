package jsonl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/sayaya1090/nerv/internal/core/dossier"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// The snapshot and its pending receipts commit in one rename. A case key with
// an empty receipt list means that learning and publication both completed.
type dossierSnapshot struct {
	*dossier.RoleDossier
	Learning map[string][]ledger.Event `json:"case_learning,omitempty"`
}

func readSnapshot(path string) (dossierSnapshot, error) {
	var snap dossierSnapshot
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return snap, nil
	}
	if err != nil {
		return snap, err
	}
	err = json.Unmarshal(b, &snap)
	return snap, err
}

func writeSnapshot(path string, snap dossierSnapshot) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".dossier-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(snap)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

func (s *Store) LoadDossier(_ context.Context, seatID string, z zone.Zone) (*dossier.RoleDossier, error) {
	path, err := s.dossierPath(seatID, z)
	if err != nil {
		return nil, err
	}
	snap, err := readSnapshot(path)
	return snap.RoleDossier, err
}

func (s *Store) SaveDossier(_ context.Context, d *dossier.RoleDossier) error {
	if d == nil {
		return errors.New("nil dossier")
	}
	path, err := s.dossierPath(d.SeatID, d.Zone)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return withExclusiveFileLock(path+".lock", func() error {
		snap, err := readSnapshot(path)
		if err != nil {
			return err
		}
		if snap.RoleDossier != nil && d.Revision != snap.Revision {
			return dossier.ErrConcurrentModification
		}
		updated := *d
		updated.Revision++
		snap.RoleDossier = &updated
		if err := writeSnapshot(path, snap); err != nil {
			return err
		}
		d.Revision = updated.Revision
		return nil
	})
}

func (s *Store) ApplyCaseLearning(ctx context.Context, seatID string, z zone.Zone, caseID string, apply func(*dossier.RoleDossier) ([]ledger.Event, error)) error {
	path, err := s.dossierPath(seatID, z)
	if err != nil {
		return err
	}
	return withExclusiveFileLock(path+".lock", func() error {
		snap, err := readSnapshot(path)
		if err != nil {
			return err
		}
		if snap.RoleDossier == nil {
			return fmt.Errorf("missing dossier for %s", seatID)
		}
		pending, applied := snap.Learning[caseID]
		if !applied {
			pending, err = apply(snap.RoleDossier)
			if err != nil {
				return err
			}
			if snap.Learning == nil {
				snap.Learning = make(map[string][]ledger.Event)
			}
			for i := range pending {
				pending[i].CaseID = caseID
				pending[i].Zone = z
			}
			snap.Learning[caseID] = pending
			snap.Revision++
			if err = writeSnapshot(path, snap); err != nil {
				return err
			}
		}
		if len(pending) == 0 {
			return nil
		}
		// A crash after append but before clearing pending leaves existing receipts.
		// Match by canonical (Type, normalized Data) multiset counts (plus explicit learning_event_id
		// when supplied) so multiple events of the same ledger.Type for one Seat are neither dropped nor duplicated!
		if applied {
			history, err := s.ReadGlobal(ctx, z, z, 0)
			if err != nil {
				return err
			}
			recordedCounts := make(map[string]int)
			for _, ev := range history {
				if ev.CaseID != caseID {
					continue
				}
				var target struct {
					SeatID string `json:"seat_id"`
				}
				if json.Unmarshal(ev.Data, &target) == nil && target.SeatID == seatID {
					recordedCounts[learningDedupKey(ev.Type, ev.Data)]++
				}
			}
			seenPending := make(map[string]int)
			var missing []ledger.Event
			for _, ev := range pending {
				key := learningDedupKey(ev.Type, ev.Data)
				seenPending[key]++
				if seenPending[key] <= recordedCounts[key] {
					continue
				}
				missing = append(missing, ev)
			}
			pending = missing
		}
		if len(pending) > 0 {
			if _, err := s.AppendGlobal(ctx, z, pending...); err != nil {
				return err
			}
		}
		snap.Learning[caseID] = nil
		return writeSnapshot(path, snap)
	})
}

func learningDedupKey(t ledger.Type, raw json.RawMessage) string {
	var v any
	if len(raw) > 0 && json.Unmarshal(raw, &v) == nil {
		if norm, err := json.Marshal(v); err == nil {
			return string(t) + "|" + string(norm)
		}
	}
	return string(t) + "|" + string(raw)
}
