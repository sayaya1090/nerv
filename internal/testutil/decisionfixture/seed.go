package decisionfixture

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// 19,800 secure events. Size historical reports to ~84 MB and the entire
// stream to ~105 MiB. Keep the last release report small and constant.
func Seed(t *testing.T, st *jsonl.Store) {
	t.Helper()
	const cases = 1235
	const releases = 4200
	const events = 19800
	for i := range cases {
		id := fmt.Sprintf("CASE-%04d", i)
		if _, err := st.AppendCase(t.Context(), id, ledger.Event{Type: ledger.CaseOpened, CaseID: id, Zone: zone.Secure, Data: json.RawMessage(`{"workspace_id":"alpha","goal":"test","zone":"secure","max_minutes":10,"max_cost_usd":1}`)}); err != nil {
			t.Fatal(err)
		}
	}
	report := delivery.Release{ReleaseID: "REL-PERF", WorkspaceID: "alpha", Zone: zone.Secure, State: delivery.ReleaseTesting, Version: "1", TestSchedule: []delivery.TestMilestone{{MilestoneID: "unit", Status: delivery.MilestonePassed}}}
	raw := func(x any) json.RawMessage {
		b, err := json.Marshal(x)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	report.Deployment.CandidateSHA = strings.Repeat("a", 40)
	report.Deployment.DeployDecisionID = "dec_deploy_REL-PERF"
	report.TestSchedule[0].Report = strings.Repeat("r", 84000000/releases-len(raw(report))-200)
	update := raw(report)
	report.TestSchedule[0].Report = "ok"
	other := raw(map[string]string{"note": strings.Repeat("x", ((105<<20)-84000000)/(events-releases)-210)})
	batch := make([]ledger.Event, events)
	for i := range batch {
		e := ledger.Event{Type: ledger.ReflectionRecorded, Data: other}
		if i < releases {
			e.Type = ledger.ReleaseTestUpdated
			e.Data = update
		}
		if i == 0 {
			e.Type = ledger.ReleasePlanned
		}
		if i == releases-1 {
			e.Data = raw(report)
		}
		e.TS = time.Unix(1735689600+int64(i), 0).UTC()
		batch[i] = e
	}
	batch[events-2].Type = ledger.DecisionRequested
	batch[events-2].Data = raw(caseflow.DecisionItem{DecisionID: report.Deployment.DeployDecisionID, Kind: caseflow.KindDeployApprove, Zone: zone.Secure, RefID: report.ReleaseID, TargetSHA256: report.Deployment.CandidateSHA})
	batch[events-1].Type = ledger.DecisionResolved
	batch[events-1].Data = raw(map[string]string{"decision_id": report.Deployment.DeployDecisionID, "action": "approve_deploy"})
	if _, err := st.AppendGlobal(t.Context(), zone.Secure, batch[:releases]...); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(st.Root(), "ledger", "secure", "global.jsonl")
	releaseInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendGlobal(t.Context(), zone.Secure, batch[releases:]...); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("cases=%d events=%d release_events=%d release_bytes=%d ledger_bytes=%d", cases, events, releases, releaseInfo.Size(), info.Size())
}
