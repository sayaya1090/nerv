package web

import (
	"testing"

	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestIssueDependencyStream(t *testing.T) {
	ev := ledger.Event{Type: ledger.IssueDependenciesUpdated, Zone: zone.Secure, Seq: 9, Data: []byte(`{"issue_id":"private","blocked_by":["private"]}`)}
	env, ok := projectStreamEvent(zone.Secure, "global:secure", zone.Secure, ev, nil)
	if !ok || env.Type != "case.dependencies.updated" || env.Data != nil || env.CaseID != "" || env.Seq != 9 {
		t.Fatal(env)
	}
	if _, ok := projectStreamEvent(zone.Open, "global:secure", zone.Secure, ev, nil); ok {
		t.Fatal("leak")
	}
}
