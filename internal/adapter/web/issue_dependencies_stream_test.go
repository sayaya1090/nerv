package web_test

import (
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestIssueDependencyBindingStream(t *testing.T) {
	f := newStreamFixture(t, 0)
	conn := f.connect(f.srv.Token(), "secure", nil)
	defer conn.Close()
	seq, err := f.st.AppendGlobal(t.Context(), zone.Secure,
		ledger.Event{Type: ledger.IssueUpdated, Zone: zone.Secure, Data: []byte(`{"issue_id":"ISS-A","active_case_id":"CASE-A","external_ref":"github:org/repo#1312"}`)},
		ledger.Event{Type: ledger.IssueDependenciesUpdated, Zone: zone.Secure, Data: []byte(`{"key":"private","blocked_by":["private"]}`)})
	if err != nil {
		t.Fatal(err)
	}
	frames, ok := collect(conn, 3*time.Second, func(e web.StreamEnvelope) bool { return e.Stream == "global:secure" && e.Seq == seq[1] })
	if !ok {
		t.Fatal(frames)
	}
	var hint, issue, change bool
	for _, e := range frames {
		switch e.Type {
		case "case.dependencies.updated":
			if e.Data != nil || e.CaseID != "" {
				t.Fatal(e)
			}
			if e.Stream == "" && e.Seq == 0 {
				hint = true
			}
			if e.Stream == "global:secure" && e.Seq == seq[1] {
				change = true
			}
		case "issue.updated":
			issue = e.Seq == seq[0] && hint
		}
	}
	if !issue || !change {
		t.Fatal(frames)
	}
}
