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
	Defaulted  bool   `json:"defaulted,omitempty"`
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
	if fi, err := os.Stat(root); root == "" || err != nil || !fi.IsDir() {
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
	var m SeatMemory
	info, err := os.Lstat(file)
	missing := errors.Is(err, os.ErrNotExist)
	switch {
	case missing:
		m = SeatMemory{Defaulted: true, Enabled: true, Native: st.Delegate == "codex"}
	case err != nil || !info.Mode().IsRegular():
		return SeatMemory{Status: "restricted"}
	default:
		raw, err := os.ReadFile(file)
		var stored struct {
			Enabled    *bool  `json:"enabled"`
			Native     bool   `json:"native"`
			Preference string `json:"preference"`
			Defaulted  bool   `json:"defaulted"`
		}
		if err != nil || json.Unmarshal(raw, &stored) != nil || stored.Enabled == nil || stored.Preference != "" && preferenceRules[stored.Preference] == "" {
			return SeatMemory{Status: "restricted"}
		}
		m = SeatMemory{Defaulted: stored.Defaulted, Enabled: *stored.Enabled, Native: *stored.Enabled && stored.Native && st.Delegate == "codex", Preference: stored.Preference}
	}
	m.Status = "disabled"
	if m.Enabled {
		if _, err := os.Lstat(file + ".failed"); !errors.Is(err, os.ErrNotExist) {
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
		if m.Native {
			m.Runtime = "pending"
			// Do not attribute a stale probe to a missing policy.
			if missing {
				return m
			}
			if info, err := os.Lstat(file + ".probe"); !errors.Is(err, os.ErrNotExist) {
				m.Runtime = "restricted"
				if err != nil || !info.Mode().IsRegular() {
					return m
				}
				b, e := os.ReadFile(file + ".probe")
				if e != nil {
					return m
				}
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

func saveMemoryFile(path string, data []byte) error { return writeMemoryFile(path, data, false) }

func writeMemoryFile(path string, data []byte, createOnly bool) error {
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
	if createOnly {
		// Do not overwrite a concurrent administrator opt-out.
		return os.Link(f.Name(), path)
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
	// A disabled record distinguishes deletion from a never-configured seat.
	b, _ := json.Marshal(SeatMemory{Enabled: m.Enabled, Preference: m.Preference, Native: m.Native})
	if err := saveMemoryFile(file, b); err != nil {
		return err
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

// Session homes are keyed by provider and seat, not by workspace. A seat
// transfer must not authorize the old home's native store under a new key.
func bindMemoryHome(grant, key string) bool {
	owner := grant + ".owner"
	if err := writeMemoryFile(owner, []byte(key), true); err == nil {
		return true
	} else if !errors.Is(err, os.ErrExist) {
		return false
	}
	info, err := os.Lstat(owner)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	raw, err := os.ReadFile(owner)
	return err == nil && string(raw) == key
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
		// Only the launch path may materialize defaults. The delegate independently
		// reads the policy before accepting a per-home grant.
		if m.Defaulted {
			if _, err := os.Lstat(file); errors.Is(err, os.ErrNotExist) {
				data, _ := json.Marshal(SeatMemory{Defaulted: true, Enabled: true, Native: m.Native})
				if err := writeMemoryFile(file, data, true); err != nil {
					if !errors.Is(err, os.ErrExist) {
						_ = saveMemoryFile(file+".failed", []byte("restricted"))
					}
					return s.seatInstructionsForTurn(st, session, fresh)
				}
			} else if err != nil {
				return s.seatInstructionsForTurn(st, session, fresh)
			}
		}
		copySeat := st
		copySeat.Instructions = memoryHeader + filepath.Base(file) + " -->\n" + strings.TrimSpace(st.Instructions) + "\n" + preferenceRules[m.Preference]
		if m.Native {
			copySeat.Instructions += "\nUse provider-managed memories only when relevant to this task. Current instructions, corrections and permissions take precedence. Do not retain credentials, sensitive data or other agents’ conversations. Consolidate repeated facts and discard superseded information."
		}
		if _, ok := s.stageSeatSessionHomeInstructions(copySeat, session); ok {
			_ = os.Remove(file + ".failed")
			if m.Native && grant != "" {
				key := filepath.Base(file)
				if !bindMemoryHome(grant, key) || saveMemoryFile(grant, []byte(key)) != nil {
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
