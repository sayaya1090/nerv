package app

import (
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
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// Only operator-selected, finite rules can cross a session boundary. No prompt,
// native DB, model output or credential is a source for this store.
var preferenceRules = map[string]string{
	"brief":  "Give the conclusion first and keep the answer concise.",
	"tests":  "Summarize test results and explicitly list any unverified checks.",
	"marker": "When asked for the memory test marker, reply with ORCHID-482.",
}

type SeatMemory struct {
	Provider   string `json:"provider,omitempty"`
	Status     string `json:"status"`
	Enabled    bool   `json:"enabled"`
	Preference string `json:"preference"`
	Native     bool   `json:"native"`
	Runtime    string `json:"runtime"`
	Summary    string `json:"summary,omitempty"`
	CheckedAt  string `json:"checked_at,omitempty"`
}

func safeMemoryDir(root string) bool {
	if root == "" {
		return false
	}
	info, err := os.Lstat(filepath.Join(root, "seat-memory"))
	return os.IsNotExist(err) || err == nil && info.IsDir()
}

func (s *Service) memoryFile(st archetype.Seat, ws string) string {
	if ws == "" || !safeMemoryDir(s.stateRoot) || st.Zone != zone.Secure || st.SessionHomeConflict || st.SeatID == "" {
		return ""
	}
	found := false
	for _, w := range s.Workspaces() {
		if slices.Contains(w.Seats, st.SeatID) {
			if w.ID != ws {
				return ""
			}
			found = true
		}
	}
	if !found {
		return ""
	}
	key := strings.Join([]string{ws, string(st.Zone), st.SeatID, st.Delegate, st.SessionStart.UTC().Format(time.RFC3339Nano)}, "\x00")
	return filepath.Join(s.stateRoot, "seat-memory", fmt.Sprintf("%x", sha256.Sum256([]byte(key))))
}

func (s *Service) SeatMemory(st archetype.Seat, ws string) SeatMemory {
	if st.Delegate != "codex" && st.Delegate != "agy" {
		return SeatMemory{Status: "unsupported"}
	}
	file := s.memoryFile(st, ws)
	if file == "" {
		return SeatMemory{Status: "restricted"}
	}
	raw, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return SeatMemory{Status: "disabled"}
	}
	var m SeatMemory
	if err != nil || json.Unmarshal(raw, &m) != nil || m.Preference != "" && preferenceRules[m.Preference] == "" {
		return SeatMemory{Status: "restricted"}
	}
	m.Status = "disabled"
	m.Runtime, m.Summary, m.CheckedAt = "", "", ""
	if m.Enabled {
		if _, err := os.Stat(file + ".failed"); err == nil {
			m.Status = "stage_failed"
			if m.Native {
				m.Runtime = "restricted"
			}
			return m
		}
		m.Status = "empty"
		if m.Preference != "" {
			m.Status = "configured"
		}
		if m.Native && st.Delegate == "codex" {
			m.Runtime = "pending"
			if b, e := os.ReadFile(file + ".probe"); e == nil {
				var probe SeatMemory
				if json.Unmarshal(b, &probe) != nil {
					probe.Runtime = string(b)
				} // legacy status
				switch probe.Runtime {
				case "enabled", "unsupported", "restricted":
					m.Runtime = probe.Runtime
					if at, err := time.Parse(time.RFC3339, probe.CheckedAt); err == nil {
						m.CheckedAt = at.UTC().Format(time.RFC3339)
						if m.Runtime == "enabled" {
							switch probe.Summary {
							case "absent", "present", "restricted":
								m.Summary = probe.Summary
							}
						}
					}
				}
			}
		}
	}
	return m
}

func saveMemoryFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".preference-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if e := f.Close(); err != nil || e != nil {
		return errors.Join(err, e)
	}
	return os.Rename(f.Name(), path)
}

func (s *Service) ChangeSeatMemory(st archetype.Seat, ws, op string) error {
	changed := false
	defer func() {
		if changed {
			s.notifyRuntimeChange(st.Zone)
		}
	}()
	s.seatMemoryMu.Lock()
	defer s.seatMemoryMu.Unlock()
	m := s.SeatMemory(st, ws)
	file := s.memoryFile(st, ws)
	if file == "" || m.Status == "unsupported" || m.Status == "restricted" {
		return errors.New("memory unavailable")
	}
	switch op {
	case "enable":
		m.Enabled = true
	case "disable":
		m.Enabled = false
		m.Native = false
	case "delete":
		m = SeatMemory{}
	case "native_on", "native_off":
		if st.Delegate != "codex" || !m.Enabled {
			return errors.New("native memory unavailable")
		}
		m.Native = op == "native_on"
	default:
		if preferenceRules[op] == "" || !m.Enabled {
			return errors.New("unknown preference or disabled")
		}
		m.Preference = op
	}
	if err := os.Remove(file + ".failed"); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.Remove(file + ".probe"); err != nil && !os.IsNotExist(err) {
		return err
	}
	if op == "delete" {
		if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
			return err
		}
	} else {
		b, _ := json.Marshal(SeatMemory{Enabled: m.Enabled, Preference: m.Preference, Native: m.Native})
		if err := saveMemoryFile(file, b); err != nil {
			return err
		}
	}
	// Remove only materialized NERV rules, never native transcripts or auth.
	changed = true
	root := s.resolveSeatSessionHomeDir(st)
	if root == "" {
		return errors.New("session path unavailable")
	}
	dirs, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, d := range dirs {
		if !d.IsDir() || safeSessionHomeSegment(d.Name()) != d.Name() {
			continue
		}
		home := filepath.Join(root, d.Name())
		if st.Delegate == "codex" {
			grant := memoryGrant(s.stateRoot, home)
			if err := os.Remove(grant); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
		path, _ := sessionHomeInstructionsPath(home, st.Delegate)
		if canonicalRepoPath(filepath.Dir(path)) != filepath.Dir(path) {
			continue
		}
		if fi, e := os.Lstat(path); e != nil || !fi.Mode().IsRegular() {
			continue
		}
		old, e := os.ReadFile(path)
		if e != nil && !os.IsNotExist(e) {
			return e
		}
		if strings.HasPrefix(string(old), nervManagedInstructionsHeader+memoryHeader+filepath.Base(file)+" -->\n") {
			if _, ok := s.stageSeatSessionHomeInstructions(st, d.Name()); !ok {
				return errors.New("memory cleanup failed")
			}
		}
	}
	return nil
}

func memoryGrant(root, home string) string {
	return filepath.Join(root, "seat-memory", fmt.Sprintf("grant-%x", sha256.Sum256([]byte(home))))
}

const memoryHeader = "<!-- nerv-preference:"

func (s *Service) scopedInstructions(st archetype.Seat, session, ws string, fresh bool) (string, func()) {
	s.seatMemoryMu.Lock()
	defer s.seatMemoryMu.Unlock()
	home := s.resolveSeatSessionHome(st, session)
	grant := ""
	if st.Delegate == "codex" && home != "" && safeMemoryDir(s.stateRoot) {
		grant = memoryGrant(s.stateRoot, home)
		_ = os.Remove(grant)
	}
	m := s.SeatMemory(st, ws)
	if m.Enabled && (m.Native || m.Preference != "") {
		file := s.memoryFile(st, ws)
		if file == "" {
			return s.seatInstructionsForTurn(st, session, fresh)
		}
		copySeat := st
		copySeat.Instructions = memoryHeader + filepath.Base(file) + " -->\n" + strings.TrimSpace(st.Instructions) + "\n" + preferenceRules[m.Preference]
		if _, ok := s.stageSeatSessionHomeInstructions(copySeat, session); ok {
			_ = os.Remove(file + ".failed")
			if m.Native && grant != "" {
				key := filepath.Base(file)
				if err := saveMemoryFile(grant, []byte(key)); err != nil {
					_ = saveMemoryFile(file+".probe", []byte("restricted"))
				}
			}
			return "", func() {}
		}
		_ = saveMemoryFile(file+".failed", []byte("restricted"))
	}
	// Never fall back to placing a stored rule in user text.
	return s.seatInstructionsForTurn(st, session, fresh)
}
