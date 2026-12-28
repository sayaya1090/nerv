package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestCleanup(t *testing.T) {
	root := t.TempDir()
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	emit := func(id string, kind ledger.Type, data any) {
		raw, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = st.AppendCase(t.Context(), id, ledger.Event{Type: kind, CaseID: id, Zone: zone.Secure, Data: raw}); err != nil {
			t.Fatal(err)
		}
	}
	open := func(id, parent, state string) {
		emit(id, ledger.CaseOpened, map[string]any{"workspace_id": "nerv", "parent_case": parent, "goal": "verify", "zone": "secure", "max_minutes": 10, "max_cost_usd": 1})
		emit(id, ledger.HillMoved, map[string]string{"to": state})
	}
	archive := filepath.Join(root, "case-archives", "secure")
	if err := os.MkdirAll(archive, 0700); err != nil {
		t.Fatal(err)
	}
	parents := map[string]bool{}
	var ids []string
	for id := range targets {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	add := func(id, parent, status string) {
		if !parents[parent] {
			open(parent, "", "verified")
			raw, _ := json.Marshal(map[string]any{"case_id": parent, "archived": true})
			if err := os.WriteFile(filepath.Join(archive, parent+".json"), raw, 0600); err != nil {
				t.Fatal(err)
			}
			parents[parent] = true
		}
		open(id, parent, "at_risk")
		emit(parent, ledger.PeerWorkUpdated, map[string]any{"id": strings.TrimPrefix(id, "CASE-"), "child_case": id, "status": status, "failed": true, "result": "retained report"})
	}
	for _, id := range ids {
		add(id, targets[id], "delivered")
	}
	execute := func(apply, extra, wantErr bool) report {
		t.Helper()
		var buf bytes.Buffer
		err := run(t.Context(), root, apply, extra, &buf)
		if (err != nil) != wantErr {
			t.Fatalf("err=%v %s", err, buf.String())
		}
		var r report
		if err := json.Unmarshal(buf.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	marker := filepath.Join(root, "active-runs", "live.json")
	if err := os.WriteFile(marker, []byte(`{"run_id":"run","case_id":"`+ids[0]+`"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if r := execute(false, false, false); r.Held != 1 || r.BeforeEligible != 4 || r.Changed != 0 {
		t.Fatal(r)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if r := execute(true, false, false); r.Changed != 5 || r.BeforeEligible != 5 || r.AfterEligible != 0 || !r.Results[1].Before.Retry {
		t.Fatal(r)
	}
	if r := execute(true, false, false); r.Changed != 0 || r.BeforeEligible != 0 {
		t.Fatal(r)
	}
	for _, id := range ids {
		evs, err := st.ReadCase(t.Context(), id, 0)
		if err != nil || len(evs) != 4 || evs[3].Type != ledger.CaseClosed || !bytes.Contains(evs[3].Data, []byte("discarded")) {
			t.Fatalf("%s: %v %v", id, evs, err)
		}
	}
	add("CASE-peer-additional", "CASE-373", "delivered")
	add("CASE-peer-pending", "CASE-373", "delivering")
	if r := execute(true, false, true); r.Changed != 0 || r.Held != 1 || r.AfterEligible != 1 {
		t.Fatal(r)
	}
	if r := execute(true, true, true); r.Changed != 1 || r.Held != 1 || r.AfterEligible != 0 {
		t.Fatal(r)
	}
}
