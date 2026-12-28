package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// Only the old atomic switch/provision/retire batch establishes ownership.
// Never infer it from a display name, a retire reason alone or a filesystem path.
func legacySeatOwners(events []ledger.Event) (map[string][]string, map[string]time.Time, map[string]bool) {
	starts := map[string]time.Time{}
	history := map[string][]string{}
	first := map[string]int{}
	retired := map[string]bool{}
	reused := map[string]bool{}
	paths := map[string]string{}
	for i, ev := range events {
		if ev.Type != ledger.SeatProvisioned && ev.Type != ledger.SeatRetired {
			continue
		}
		var row struct {
			ID     string `json:"seat_id"`
			Reason string `json:"reason"`
		}
		if json.Unmarshal(ev.Data, &row) != nil || row.ID == "" {
			continue
		}
		id := row.ID
		if ev.Type == ledger.SeatProvisioned {
			if retired[id] {
				starts[id] = ev.TS
				if ev.TS.IsZero() {
					starts[id] = time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)
				}
				delete(retired, id)
				reused[id] = true
				delete(history, id)
			}
			key := strings.ToLower(safeSessionHomeSegment(id))
			if prior := paths[key]; prior != "" && prior != id {
				reused[id] = true
				reused[prior] = true
			}
			paths[key] = id
			if _, known := first[id]; !known {
				first[id] = i
			}
			continue
		}
		_, known := first[id]
		wasActive := known && !retired[id]
		retired[id] = true
		if !wasActive || i < 2 || events[i-2].Type != ledger.SeatDelegateSwitched || events[i-1].Type != ledger.SeatProvisioned {
			continue
		}
		var sw struct {
			Old string `json:"prev_seat_id"`
			New string `json:"new_seat_id"`
			ID  string `json:"seat_id"`
		}
		var next struct {
			ID string `json:"seat_id"`
		}
		if json.Unmarshal(events[i-2].Data, &sw) != nil || json.Unmarshal(events[i-1].Data, &next) != nil {
			continue
		}
		if sw.Old != id || sw.New == "" || sw.New == id || sw.ID != sw.New || next.ID != sw.New || row.Reason != "renamed to "+sw.New {
			continue
		}
		if first[sw.New] != i-1 || reused[id] || reused[sw.New] || events[i-2].Zone != ev.Zone || events[i-1].Zone != ev.Zone {
			continue
		}
		history[sw.New] = append(slices.Clone(history[id]), id)
		delete(history, id)
	}
	for id, ids := range history {
		if reused[id] {
			delete(history, id)
			continue
		}
		history[id] = slices.DeleteFunc(ids, func(old string) bool { return reused[old] })
	}
	return history, starts, reused
}

// Re-provisioned IDs from before immutable IDs were introduced may have
// records from different owners in one file. Fail closed on missing times.
func sessionRecordVisible(st archetype.Seat, raw string) bool {
	if st.SessionStart.IsZero() {
		return true
	}
	at, err := time.Parse(time.RFC3339Nano, raw)
	return err == nil && !at.Before(st.SessionStart)
}

// CheckSeatCreation rejects a duplicate active ID or display name.
func (s *Service) CheckSeatCreation(ctx context.Context, id, name string) error {
	seats, err := s.ListSeats(ctx, zone.Secure)
	if err != nil {
		return err
	}
	for _, st := range seats {
		if st.DisplayName == name || st.SeatID == id {
			return fmt.Errorf("이미 등록된 에이전트 이름입니다 (%s)", name)
		}
	}
	return nil
}

func (s *Service) checkRetiredSeatID(ctx context.Context, z zone.Zone, id string) error {
	evs, err := s.store.ReadGlobal(ctx, z, z, 0)
	if err != nil {
		return err
	}
	for _, ev := range evs {
		if ev.Type != ledger.SeatRetired && ev.Type != ledger.SeatProvisioned {
			continue
		}
		var row struct {
			ID string `json:"seat_id"`
		}
		if json.Unmarshal(ev.Data, &row) == nil && (ev.Type == ledger.SeatRetired || row.ID != id) && strings.EqualFold(safeSessionHomeSegment(row.ID), safeSessionHomeSegment(id)) {
			return errors.New("seat_id is reserved by an existing or retired session home")
		}
	}
	return nil
}

// Adopt a prior native binding once, before staging a fresh home. Preserve
// the entire provider directory and never replace an existing continuation.
func (s *Service) adoptLegacySessionHome(st archetype.Seat, session string) error {
	if s.stateRoot == "" || (len(st.PreviousSeatIDs) == 0 && !st.SessionHomeConflict && st.SessionStart.IsZero()) {
		return nil
	}
	session = strings.TrimSpace(session)
	if session == "" {
		return nil
	}
	dst := s.resolveSeatSessionHome(st, session)
	if dst == "" {
		return nil
	}
	lock := s.consultSessionLock("adopt:" + dst)
	lock.Lock()
	defer lock.Unlock()
	if st.SessionHomeConflict || !st.SessionStart.IsZero() {
		return s.claimFreshSessionHome(st, dst)
	}
	if info, err := os.Lstat(dst); !os.IsNotExist(err) {
		if err == nil && (!info.IsDir() || canonicalRepoPath(dst) != dst) {
			return errors.New("invalid session home")
		}
		return err
	}
	for i := len(st.PreviousSeatIDs) - 1; i >= 0; i-- {
		old := st
		old.SeatID = st.PreviousSeatIDs[i]
		src := s.resolveSeatSessionHome(old, session)
		if src == dst {
			continue
		}
		info, err := os.Lstat(src)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() || canonicalRepoPath(src) != src {
			return errors.New("invalid legacy session home")
		}
		binding, err := os.Lstat(filepath.Join(src, ".nerv-session-binding.json"))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !binding.Mode().IsRegular() {
			return errors.New("invalid legacy session binding")
		}
		if !s.hasPersistedNativeConsultSession(old, session) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
			return err
		}
		if canonicalRepoPath(filepath.Dir(dst)) != filepath.Dir(dst) {
			return errors.New("invalid session home")
		}
		return os.Rename(src, dst)
	}
	return nil
}

// For legacy IDs reused after retirement or colliding after path normalization,
// only trust homes created here. Store the generation outside the worker home.
// A crash between mkdir and writing the owner record leaves the home unclaimed.
func (s *Service) claimFreshSessionHome(st archetype.Seat, dst string) error {
	parent := filepath.Dir(dst)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	if canonicalRepoPath(parent) != parent {
		return errors.New("invalid session parent")
	}
	dir := filepath.Join(canonicalRepoPath(s.stateRoot), "session-owners", string(st.Zone))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if canonicalRepoPath(dir) != dir {
		return errors.New("invalid session owner directory")
	}
	key := sha256.Sum256([]byte(filepath.Base(parent) + "/" + filepath.Base(dst)))
	marker := filepath.Join(dir, fmt.Sprintf("%x", key))
	owner := fmt.Sprintf("%x", sha256.Sum256([]byte(st.SeatID+"\x00"+st.SessionStart.UTC().Format(time.RFC3339Nano))))
	if err := os.Mkdir(dst, 0700); err == nil {
		file, err := os.CreateTemp(dir, "owner-")
		if err != nil {
			return err
		}
		defer os.Remove(file.Name())
		_, writeErr := file.WriteString(owner)
		closeErr := file.Close()
		if writeErr != nil || closeErr != nil {
			return errors.Join(writeErr, closeErr)
		}
		return os.Rename(file.Name(), marker)
	} else if !os.IsExist(err) {
		return err
	}
	home, err := os.Lstat(dst)
	if err == nil && home.IsDir() {
		if info, err := os.Lstat(marker); err == nil && info.Mode().IsRegular() {
			if raw, err := os.ReadFile(marker); err == nil && string(raw) == owner {
				return nil
			}
		}
	}
	return errors.New("ambiguous session ownership after seat ID reuse or path collision: start a new session")
}
