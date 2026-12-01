package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// TeamRoles is one editable roster per deployment and security zone.
// Each line assigns one responsibility to a seat ("seat | responsibility").
type TeamRoles struct {
	Revision int64  `json:"revision"`
	Text     string `json:"text"`
}

func (s *Service) rolePath(z zone.Zone) string {
	return filepath.Join(s.stateRoot, "team-roles", string(z), "roster.json")
}
func readRoleFile(path string, dst any) error {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, dst)
}
func writeRoleFile(path string, v any) error {
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	if e = os.WriteFile(path+".tmp", b, 0600); e != nil {
		return e
	}
	return os.Rename(path+".tmp", path)
}
func (s *Service) TeamRoles(z zone.Zone) (out TeamRoles, err error) {
	if !z.Valid() {
		return out, zone.ErrInvalidZone
	}
	if s.stateRoot != "" {
		err = readRoleFile(s.rolePath(z), &out)
	}
	return
}
func (r TeamRoles) duties(id string) []string {
	var lines []string
	for _, line := range strings.Split(r.Text, "\n") {
		seat, role, ok := strings.Cut(line, "|")
		if ok && strings.TrimSpace(seat) == id {
			lines = append(lines, strings.TrimSpace(role))
		}
	}
	slices.Sort(lines)
	return lines
}

var ErrRoleConflict = errors.New("role roster changed; reload before saving")

func (s *Service) SaveTeamRoles(ctx context.Context, z zone.Zone, r TeamRoles) error {
	if !z.Valid() || s.stateRoot == "" || len(r.Text) > 65536 {
		return errors.New("invalid role roster")
	}
	if err := s.checkZoneAllowedByTier(z); err != nil {
		return err
	}
	if z == zone.Open && s.declass != nil && !s.declass.Scan(r.Text).Passed {
		return zone.ErrZoneWriteDownDenied
	}
	seats, e := s.ListSeats(ctx, z)
	if e != nil {
		return e
	}
	seen := map[string]bool{}
	var lines []string
	for _, line := range strings.Split(r.Text, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		id, duty, ok := strings.Cut(line, "|")
		id = strings.TrimSpace(id)
		duty = strings.TrimSpace(duty)
		if !ok || duty == "" || seats[id].Zone != z {
			return fmt.Errorf("expected a seat in %s and a responsibility: %q", z, line)
		}
		line = id + " | " + duty
		if seen[line] {
			continue
		}
		seen[line] = true
		lines = append(lines, line)
	}
	r.Text = strings.Join(lines, "\n")
	path := s.rolePath(z)
	if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return e
	}
	e = withExclusiveFileLock(path+".lock", func() error {
		old, e := s.TeamRoles(z)
		if e != nil {
			return e
		}
		if old.Revision != r.Revision {
			return ErrRoleConflict
		}
		if old.Text == r.Text {
			return nil
		}
		r.Revision++
		return writeRoleFile(path, r)
	})
	if e == nil {
		s.notifyRuntimeChange(z)
	}
	return e
}
func (s *Service) roleTurn(ctx context.Context, seat archetype.Seat, session, prompt string, call func(context.Context, string) (port.RunOutput, error)) (port.RunOutput, error) {
	roster, err := s.TeamRoles(seat.Zone)
	if err != nil {
		return port.RunOutput{}, err
	}
	if roster.Revision == 0 {
		return call(ctx, prompt)
	}
	path := filepath.Join(filepath.Dir(s.rolePath(seat.Zone)), "received-"+sanitizeSeatFilename(seat.SeatID)+".json")
	var last []string
	if e := readRoleFile(path, &last); e != nil {
		return port.RunOutput{}, e
	}
	duties := roster.duties(seat.SeatID)
	if slices.Equal(last, duties) || session != s.PreferredSeatSessionForSeat(ctx, seat) {
		return call(ctx, prompt)
	}
	var updates []string
	for _, role := range last {
		if !slices.Contains(duties, role) {
			updates = append(updates, "− "+role)
		}
	}
	for _, role := range duties {
		if !slices.Contains(last, role) {
			updates = append(updates, "+ "+role)
		}
	}
	// Callers hold the seat/session workspace for the entire native turn.
	out, err := call(ctx, "R&R ("+seat.SeatID+")\n"+strings.Join(updates, "\n")+"\n\n"+prompt)
	if err == nil {
		err = writeRoleFile(path, duties)
	}
	return out, err
}
