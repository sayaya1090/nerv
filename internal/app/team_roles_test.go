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
	t.Parallel()
	root := t.TempDir()
	st := archetype.Seat{SeatID: "lead", Zone: zone.Secure}
	service := func() *Service {
		s := NewService(nil, nil).WithHomeDir(t.TempDir())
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
	const handoffHint = "\n협업 핸드오프: 다른 에이전트 담당 업무나 교차 검증이 필요하면 nerv MCP의 list_peers로 대상을 확인한 뒤 request_work 도구로 작업을 핸드오프(위임)하세요."
	set(1, "lead | release review")
	// Any new session immediately reads the latest team R&R on its first turn.
	send("alternate", "[팀 업무 분장 R&R - rev 1]\n당신의 에이전트 ID: lead\n- lead (본인) | release review"+handoffHint+"\n\ntask", false)
	send("alternate", "task", false)
	// Failed turn does not mark receipt; next attempt still delivers R&R.
	send("main", "[팀 업무 분장 R&R - rev 1]\n당신의 에이전트 ID: lead\n- lead (본인) | release review"+handoffHint+"\n\ntask", true)
	send("main", "[팀 업무 분장 R&R - rev 1]\n당신의 에이전트 ID: lead\n- lead (본인) | release review"+handoffHint+"\n\ntask", false)
	// Across restart, unchanged revision is not re-injected.
	s = service()
	send("main", "task", false)
	// When any other agent's role changes, all agents' sessions receive the updated R&R.
	set(2, "lead | release review\npeer | support")
	send("main", "[팀 업무 분장 R&R - rev 2]\n당신의 에이전트 ID: lead\n- lead (본인) | release review\n- peer | support"+handoffHint+"\n\ntask", false)
	send("main", "task", false)
	set(3, "peer | release review")
	send("main", "[팀 업무 분장 R&R - rev 3]\n당신의 에이전트 ID: lead (직접 배정된 고정 업무 없음)\n- peer | release review"+handoffHint+"\n\ntask", false)
}
