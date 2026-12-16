package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestCaseHistoryRespectsCallerZone(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(store, nil)
	for id, z := range map[string]zone.Zone{"SEC": zone.Secure, "PUB": zone.Open} {
		if _, err := s.OpenCase(ctx, id, "record "+id, z, 3, 1); err != nil {
			t.Fatal(err)
		}
	}
	seat := archetype.Seat{Zone: zone.Open}
	for _, args := range []string{`{"query":"record"}`, `{"case_id":"PUB"}`} {
		got, err := s.caseHistory(ctx, seat, json.RawMessage(args))
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(got)
		if strings.Contains(string(raw), "SEC") || !strings.Contains(string(raw), "record PUB") {
			t.Fatalf("%s: %s", args, raw)
		}
	}
	for _, id := range []string{"SEC", "../SEC", "MISSING"} {
		_, err := s.caseHistory(ctx, seat, json.RawMessage(`{"case_id":"`+id+`"}`))
		if err == nil {
			t.Fatalf("accepted %s", id)
		}
	}
}
