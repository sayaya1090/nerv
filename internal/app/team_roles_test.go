package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestRoleDeltaFollowsInstanceAcrossRestart(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	st := archetype.Seat{SeatID: "lead", Zone: zone.Secure}
	service := func() *Service {
		s := NewService(nil, nil)
		s.stateRoot = root
		s.SetResidentSession(st.Zone, st.SeatID, "main", true)
		return s
	}
	s := service()
	path := s.rolePath(st.Zone)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	set := func(rev int64, text string) {
		t.Helper()
		if err := writeRoleFile(path, TeamRoles{Revision: rev, Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	send := func(session, want string, fail bool) {
		t.Helper()
		_, err := s.roleTurn(t.Context(), st, session, "task", func(_ context.Context, msg string) (port.RunOutput, error) {
			if msg != want {
				t.Fatalf("prompt %q, want %q", msg, want)
			}
			if fail {
				return port.RunOutput{}, errors.New("unavailable")
			}
			return port.RunOutput{}, nil
		})
		if (err != nil) != fail {
			t.Fatal(err)
		}
	}
	set(1, "lead | release review")
	send("alternate", "task", false)
	send("main", "R&R (lead)\n+ release review\n\ntask", true)
	send("main", "R&R (lead)\n+ release review\n\ntask", false)
	s = service()
	send("main", "task", false)
	set(2, "lead | release review\npeer | support")
	send("main", "task", false)
	set(3, "peer | release review")
	send("main", "R&R (lead)\n− release review\n\ntask", false)
}
