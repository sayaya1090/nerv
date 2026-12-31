package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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

// Duties returns the sorted responsibilities assigned to seat id in this roster.
func (r TeamRoles) Duties(id string) []string {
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

func (r TeamRoles) duties(id string) []string {
	return r.Duties(id)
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

// SyncTeamRolesFromSeats rebuilds the zone's R&R roster from each seat's Responsibility field
// and increments the roster revision when the effective roster text changes.
func (s *Service) SyncTeamRolesFromSeats(ctx context.Context, z zone.Zone) (TeamRoles, bool, error) {
	var out TeamRoles
	if !z.Valid() || s.stateRoot == "" {
		return out, false, nil
	}
	seats, err := s.ListSeats(ctx, z)
	if err != nil {
		return out, false, err
	}
	ids := make([]string, 0, len(seats))
	for id, st := range seats {
		if st.Zone == z {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	var lines []string
	for _, id := range ids {
		rawResp := strings.ReplaceAll(seats[id].Responsibility, "\r\n", "\n")
		for _, part := range strings.Split(rawResp, "\n") {
			clean := strings.TrimSpace(strings.ReplaceAll(part, "|", " "))
			if clean == "" {
				continue
			}
			lines = append(lines, id+" | "+clean)
		}
	}
	newText := strings.Join(lines, "\n")
	path := s.rolePath(z)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return out, false, err
	}
	changed := false
	err = withExclusiveFileLock(path+".lock", func() error {
		old, e := s.TeamRoles(z)
		if e != nil {
			return e
		}
		if old.Text == newText {
			out = old
			return nil
		}
		out = TeamRoles{Revision: old.Revision + 1, Text: newText}
		changed = true
		return writeRoleFile(path, out)
	})
	if err == nil && changed {
		s.notifyRuntimeChange(z)
	}
	return out, changed, err
}

func (s *Service) roleSessionReceiptPath(z zone.Zone, seatID, session string) string {
	cleanSess := strings.TrimSpace(session)
	if cleanSess == "" {
		cleanSess = "default"
	}
	sum := sha256.Sum256([]byte(cleanSess))
	return filepath.Join(filepath.Dir(s.rolePath(z)), "received-"+sanitizeSeatFilename(seatID)+"-"+hex.EncodeToString(sum[:6])+".json")
}

var rosterLabel = strings.NewReplacer("\r", " ", "\n", " ", "|", "｜")

// Render only for readers. Duties, edits and routing always use the stored IDs.
func (r TeamRoles) forDisplay(z zone.Zone, seats map[string]archetype.Seat, self string) (TeamRoles, bool) {
	lines := strings.Split(r.Text, "\n")
	own := false
	for i, line := range lines {
		id, duty, ok := strings.Cut(line, "|")
		if !ok {
			continue
		}
		id = strings.TrimSpace(id)
		label := id
		if st, ok := seats[id]; ok && st.Zone == z {
			// A label must not introduce another roster row or column.
			name := strings.TrimSpace(rosterLabel.Replace(st.DisplayName))
			if name != "" {
				label = name
			}
		}
		if self != "" && id == self {
			own = true
			label += " (본인)"
		}
		lines[i] = label + " | " + strings.TrimSpace(duty)
	}
	r.Text = strings.Join(lines, "\n")
	return r, own
}

func (s *Service) displayTeamRoles(z zone.Zone, seats map[string]archetype.Seat) (TeamRoles, error) {
	r, err := s.TeamRoles(z)
	if err != nil {
		return TeamRoles{}, err
	}
	view, _ := r.forDisplay(z, seats, "")
	return view, nil
}

const teamRolesNoticeVersion = 5

type roleReceipt struct {
	Revision      int64  `json:"revision"`
	FormatVersion int    `json:"format_version,omitempty"`
	Text          string `json:"text,omitempty"`
}

func formatTeamRolesNotice(seat archetype.Seat, roster TeamRoles, seats map[string]archetype.Seat) string {
	id := strings.TrimSpace(seat.SeatID)
	view, hasOwn := roster.forDisplay(seat.Zone, seats, id)
	body := strings.TrimSpace(view.Text)
	if body == "" {
		return fmt.Sprintf("[팀 업무 분장 R&R - rev %d]\n당신의 에이전트 ID: %s\n(업무 분장이 초기화되었습니다)", roster.Revision, id)
	}
	lines := strings.Split(body, "\n")
	for i := range lines {
		lines[i] = "- " + lines[i]
	}
	identity := fmt.Sprintf("당신의 에이전트 ID: %s", id)
	if !hasOwn {
		identity += " (직접 배정된 고정 업무 없음)"
	}
	return fmt.Sprintf(
		"[팀 업무 분장 R&R - rev %d]\n%s\n%s\n협업 핸드오프: 다른 에이전트 담당 업무나 교차 검증이 필요하면 nerv MCP의 list_peers로 대상을 확인한 뒤 request_work 도구로 작업을 핸드오프(위임)하세요.",
		roster.Revision, identity, strings.Join(lines, "\n"),
	)
}

func (s *Service) roleTurn(ctx context.Context, seat archetype.Seat, session, prompt string, call func(context.Context, string) (port.RunOutput, error)) (port.RunOutput, error) {
	roster, err := s.TeamRoles(seat.Zone)
	if err != nil {
		return port.RunOutput{}, err
	}
	if roster.Revision == 0 {
		return call(ctx, prompt)
	}
	path := s.roleSessionReceiptPath(seat.Zone, seat.SeatID, session)
	var last roleReceipt
	if e := readRoleFile(path, &last); e != nil {
		return port.RunOutput{}, e
	}
	seats, err := s.ListSeats(ctx, seat.Zone)
	if err != nil {
		return port.RunOutput{}, err
	}
	notice := formatTeamRolesNotice(seat, roster, seats)
	if last.Revision == roster.Revision && last.FormatVersion == teamRolesNoticeVersion && last.Text == notice {
		return call(ctx, prompt)
	}
	// Every new session or any session behind the latest revision/format receives the full team R&R with self-identity.
	out, err := call(ctx, notice+"\n\n"+prompt)
	if err == nil {
		_ = os.MkdirAll(filepath.Dir(path), 0700)
		err = writeRoleFile(path, roleReceipt{
			Revision:      roster.Revision,
			FormatVersion: teamRolesNoticeVersion,
			Text:          notice,
		})
	}
	return out, err
}
