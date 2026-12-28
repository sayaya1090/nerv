package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type identityDelegate struct {
	blockingCancelTestDelegate
	last port.ConsultRequest
}

func (d *identityDelegate) Consult(_ context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	d.last = req
	return port.RunOutput{Text: "reply-" + req.SessionID}, nil
}

func TestSeatIdentityRestart(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	d := &identityDelegate{}
	restart := func() *Service {
		store, err := jsonl.New(root)
		if err != nil {
			t.Fatal(err)
		}
		return NewService(store, nil).WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"claude": d})
	}
	s := restart()
	st := archetype.Seat{SeatID: "seat-001", DisplayName: "UI/UX", ArchetypeID: archetype.BackendDev, Zone: zone.Secure, Delegate: "claude", AllowedNamespaces: []string{"services/**"}}
	if err := s.ProvisionSeat(ctx, st, zone.EndpointProfile{}); err != nil {
		t.Fatal(err)
	}
	ask := func(session, q string) {
		t.Helper()
		turn, err := s.AskSeatDirectly(ctx, st.Zone, st.SeatID, session, q)
		if err != nil || turn.Answer != "reply-"+session || d.last.SeatID != st.SeatID || d.last.SessionID != session {
			t.Fatalf("turn=%+v err=%v", turn, err)
		}
	}
	one, two := workspace.SeatSessionID("nerv", st.SeatID), "second"
	ask(one, "first question")
	ask(two, "another session")
	home := s.resolveSeatSessionHome(st, two)
	if !writeSessionHomeBinding(home, "claude", "native-2", root) {
		t.Fatal("binding")
	}
	for _, name := range []string{"Design team", "디자인"} {
		if err := s.SwitchSeatRouting(ctx, st.SeatID, st.Zone, SeatRoutingUpdate{NewDisplayName: name}); err != nil {
			t.Fatal(err)
		}
		s = restart()
		seats, err := s.ListSeats(ctx, st.Zone)
		if err != nil || seats[st.SeatID].DisplayName != name || len(seats) != 1 {
			t.Fatal(seats, err)
		}
		current := seats[st.SeatID]
		if home != s.resolveSeatSessionHome(current, two) || !s.hasPersistedNativeConsultSession(current, two) {
			t.Fatal("lost native binding")
		}
		sessions, _ := s.BuildSeatSessionsAndMeta(ctx, st.Zone, seats, nil, nil, nil, nil)
		for _, id := range []string{one, two} {
			turns, err := s.LoadSeatSessionTranscript(ctx, st.Zone, st.SeatID, id)
			if err != nil || len(turns) != 1 || turns[0].Answer != "reply-"+id || !slices.Contains(sessions[st.SeatID], id) {
				t.Fatal(sessions, turns, err)
			}
		}
	}
	other := st
	other.SeatID = "seat-002"
	if err := s.ProvisionSeat(ctx, other, zone.EndpointProfile{}); err != nil {
		t.Fatal(err)
	}
	ask(one, "follow up")
	if !strings.Contains(d.last.Prompt, "first question") || strings.Contains(d.last.Prompt, "another session") {
		t.Fatal("incorrect conversation context")
	}
	turns, err := s.LoadSeatSessionTranscript(ctx, st.Zone, st.SeatID, one)
	if err != nil || len(turns) != 2 {
		t.Fatal(turns, err)
	}
	if leaked, err := s.LoadSeatSessionTranscript(ctx, st.Zone, other.SeatID, one); err != nil || len(leaked) != 0 || s.hasPersistedNativeConsultSession(other, two) {
		t.Fatal("name reuse exposed another seat", err)
	}
}

func TestSeatIdentityLegacyRename(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	store, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(store, nil)
	st := archetype.Seat{SeatID: "UI/UX", Zone: zone.Secure, Delegate: "claude", ArchetypeID: archetype.BackendDev, AllowedNamespaces: []string{"services/**"}}
	event := func(kind ledger.Type, data any) ledger.Event {
		raw, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		return ledger.Event{Type: kind, Data: raw, Zone: st.Zone, Actor: ledger.Actor{Kind: "manager", ID: "local"}}
	}
	// Legacy switches could issue slash-containing IDs without provisioning a dossier.
	if _, err := store.AppendGlobal(ctx, st.Zone, event(ledger.SeatProvisioned, st)); err != nil {
		t.Fatal(err)
	}
	original := st
	sid := workspace.SeatSessionID("nerv", st.SeatID)
	if !writeSessionHomeBinding(s.resolveSeatSessionHome(st, sid), "claude", "native-old", root) {
		t.Fatal("binding")
	}
	for _, next := range []string{"Second name", "Third"} {
		old := st.SeatID
		if err := s.appendSeatInquiryRecord(SeatInquiry{SeatID: old, Zone: st.Zone, SessionID: sid, WorkspaceID: "nerv", Question: "historical", Answer: old}); err != nil {
			t.Fatal(err)
		}
		st.SeatID = next
		_, err = store.AppendGlobal(ctx, st.Zone, event(ledger.SeatDelegateSwitched, map[string]string{"prev_seat_id": old, "new_seat_id": next, "seat_id": next}), event(ledger.SeatProvisioned, st), event(ledger.SeatRetired, map[string]string{"seat_id": old, "reason": "renamed to " + next}))
		if err != nil {
			t.Fatal(err)
		}
	}
	// Same basename as UI/UX. A JSONL file hit alone must not grant ownership.
	if err := s.appendSeatInquiryRecord(SeatInquiry{SeatID: "UX", Zone: st.Zone, SessionID: sid, Answer: "unrelated"}); err != nil {
		t.Fatal(err)
	}
	s = NewService(store, nil)
	seats, err := s.ListSeats(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	current := seats[st.SeatID]
	if !slices.Equal(current.PreviousSeatIDs, []string{"UI/UX", "Second name"}) {
		t.Fatal(current)
	}
	if err := s.ProvisionSeat(ctx, original, zone.EndpointProfile{}); err == nil {
		t.Fatal("reclaimed old identity")
	}
	if got, err := s.LoadSeatSessionTranscript(ctx, zone.Secure, st.SeatID, sid); err != nil || len(got) != 2 || got[0].SeatID != st.SeatID || got[0].Answer != "UI/UX" {
		t.Fatal(got, err)
	}
	if got, err := s.SearchSeatSessions(ctx, st.Zone, st.SeatID, "historical"); err != nil || len(got) != 1 || got[0].SessionID != sid {
		t.Fatal(got, err)
	}
	if s.BuildSeatSessionContext(original.Zone, original.SeatID, sid) != "" {
		t.Fatal("retired seat still has context")
	}
	if err := s.adoptLegacySessionHome(current, sid); err != nil {
		t.Fatal(err)
	}
	if err := s.adoptLegacySessionHome(current, sid); err != nil {
		t.Fatal(err)
	}
	binding, err := os.ReadFile(filepath.Join(s.resolveSeatSessionHome(st, sid), ".nerv-session-binding.json"))
	if err != nil || !strings.Contains(string(binding), "native-old") {
		t.Fatal("lost native continuation", err)
	}
	if _, err := s.LoadSeatSessionTranscript(ctx, zone.Open, st.SeatID, sid); err == nil {
		t.Fatal("cross-zone access")
	}
	orphan := s.resolveSeatSessionHome(original, "orphan")
	if !writeSessionHomeBinding(orphan, "claude", "prior-owner", root) {
		t.Fatal("binding")
	}
	// Simulate an old installation that provisioned a different agent under
	// the retired ID. Neither the new owner nor the renamed seat may see a
	// record with ambiguous ownership.
	if _, err := store.AppendGlobal(ctx, st.Zone, event(ledger.SeatProvisioned, original)); err != nil {
		t.Fatal(err)
	}
	seats, err = s.ListSeats(ctx, st.Zone)
	if err != nil || slices.Contains(seats[st.SeatID].PreviousSeatIDs, original.SeatID) {
		t.Fatal("ambiguous alias", err)
	}
	if got, err := s.LoadSeatSessionTranscript(ctx, st.Zone, original.SeatID, sid); err != nil || len(got) != 0 {
		t.Fatal("retired history exposed", err)
	}
	if got, err := s.LoadSeatSessionTranscript(ctx, st.Zone, st.SeatID, sid); err != nil || len(got) != 1 || got[0].Answer != "Second name" {
		t.Fatal("unrelated history merged", err)
	}
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(orphan, future, future); err != nil {
		t.Fatal(err)
	}
	d := &identityDelegate{}
	s.WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"claude": d})
	if _, err := s.AskSeatDirectly(ctx, original.Zone, original.SeatID, "orphan", "hello"); err == nil || !strings.Contains(err.Error(), "ambiguous session ownership") || d.last.SessionID != "" {
		t.Fatal("unverified native binding resumed", err)
	}
	reused := seats[original.SeatID]
	if err := s.adoptLegacySessionHome(reused, "fresh"); err != nil {
		t.Fatal(err)
	}
	if err := NewService(store, nil).adoptLegacySessionHome(reused, "fresh"); err != nil {
		t.Fatal(err)
	}
	collision := reused
	collision.SeatID = "UI_UX"
	if err := s.adoptLegacySessionHome(collision, "fresh"); err == nil {
		t.Fatal("path collision accepted")
	}
	reused.SessionStart = reused.SessionStart.Add(time.Second)
	if err := s.adoptLegacySessionHome(reused, "fresh"); err == nil {
		t.Fatal("subsequent registration accepted previous generation")
	}

}
