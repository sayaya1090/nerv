package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestRoleDeltaFollowsInstanceAcrossRestart(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	st := archetype.Seat{SeatID: "lead", Zone: zone.Secure}
	service := func() *Service {
		store, err := jsonl.New(root)
		if err != nil {
			t.Fatal(err)
		}
		s := NewService(store, nil).WithHomeDir(t.TempDir())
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

func TestTeamRolesDisplayRename(t *testing.T) {
	ctx := t.Context()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	svc := NewService(store, nil).WithEndpoints([]zone.EndpointProfile{ep})
	st := archetype.Seat{SeatID: "seat-original", DisplayName: "조직 분석", Zone: zone.Secure, ArchetypeID: archetype.BackendDev, EndpointProfile: ep.Name, Delegate: "codex", AllowedNamespaces: []string{"services/**"}, Responsibility: "검토"}
	if err := svc.ProvisionSeat(ctx, st, ep); err != nil {
		t.Fatal(err)
	}
	initial, _, err := svc.SyncTeamRolesFromSeats(ctx, st.Zone)
	if err != nil || initial.Text != "seat-original | 검토" {
		t.Fatal(initial, err)
	}
	send := func(want string) {
		t.Helper()
		_, err := svc.roleTurn(ctx, st, "same", "task", func(_ context.Context, msg string) (port.RunOutput, error) {
			if want == "" && msg != "task" || want != "" && (!strings.Contains(msg, "당신의 에이전트 ID: seat-original") || !strings.Contains(msg, "- "+want+" (본인) | 검토")) {
				t.Fatalf("notice %q", msg)
			}
			return port.RunOutput{}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	send("조직 분석")
	send("")
	if err := svc.SwitchSeatRouting(ctx, st.SeatID, st.Zone, SeatRoutingUpdate{NewDisplayName: "조직 진단"}); err != nil {
		t.Fatal(err)
	}
	current, changed, err := svc.SyncTeamRolesFromSeats(ctx, st.Zone)
	if err != nil || changed || current != initial {
		t.Fatal(current, changed, err)
	}
	send("조직 진단")
	send("")
}

func TestTeamRolesLegacyLabels(t *testing.T) {
	roster := TeamRoles{Text: "seat-old | legacy\nlead | work\nseat-missing | review"}
	seats := map[string]archetype.Seat{"seat-old": {Zone: zone.Secure}, "lead": {Zone: zone.Secure, DisplayName: "seat-old"}, "seat-missing": {Zone: zone.Open, DisplayName: "hidden"}}
	view, own := roster.forDisplay(zone.Secure, seats, "seat-old")
	if !own || view.Text != "seat-old (본인) | legacy\nseat-old | work\nseat-missing | review" {
		t.Fatal(view)
	}
}
