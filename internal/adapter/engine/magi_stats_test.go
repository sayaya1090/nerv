package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/sdk/organalysis"
)

func TestMagiStatsReport(t *testing.T) {
	root := t.TempDir()
	now := time.Now().UTC().Add(time.Minute)
	dir := filepath.Join(root, "session-homes", "secure", "magi-seat-ide", workspace.SeatSessionID("ws-nerv", "seat-ide"), ".magi-data", "reader-stats-v1")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, r := range []struct {
		run, key string
		fields   string
	}{
		{"aaaaaaaaaaaaaaaaaaaaaaaa", "111111111111111111111111", `"tokens":220,"area":"123456789012345678901234","evidence":["ffffffffffffffffffffffff"]`},
		{"bbbbbbbbbbbbbbbbbbbbbbbb", "111111111111111111111111", `"tokens":110,"reused":true`},
		{"cccccccccccccccccccccccc", "222222222222222222222222", `"tokens":110`},
	} {
		b := `{"version":1,"topic":"abcdefabcdefabcdefabcdef","run":"` + r.run + `","key":"` + r.key + `","at":"` + now.Add(-time.Hour).Format(time.RFC3339) + `",` + r.fields + `}`
		if err := os.WriteFile(filepath.Join(dir, r.run+".json"), []byte(b), 0600); err != nil {
			t.Fatal(err)
		}
	}
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(store, nil)
	svc.WithWorkspaces(map[string]workspace.Workspace{"ws-nerv": {ID: "ws-nerv", Repositories: []string{"nerv"}, Seats: []string{"seat-ide"}}})
	if err := WireWebConsult(svc, Options{StateDir: root, RepoRoot: t.TempDir()}, nil); err != nil {
		t.Fatal(err)
	}
	req := app.OrgImpactRequest{Zone: zone.Secure, WorkspaceID: "ws-nerv", Now: now, WindowDays: 30}
	if _, err := svc.EvaluateOrgImpact(context.Background(), req); err != app.ErrCapabilityDenied {
		t.Fatalf("missing analysis provider: got %v, want capability denial", err)
	}
	// Stats are available with a provider, but there is no provision to analyze.
	req.Analysis = func(context.Context, organalysis.Request) (json.RawMessage, error) {
		t.Fatal("unexpected analysis without a provision")
		return nil, app.ErrCapabilityDenied
	}
	report, err := svc.EvaluateOrgImpact(context.Background(), req)
	rows := report.SpecializedSessions
	if err != nil || !report.SpecializedStatsSupported || len(rows) != 2 || rows[0].RunCount != 2 || rows[0].CreationCount != 1 || rows[0].ReuseCount != 1 || rows[0].TokensUsed != 330 || rows[1].TokensUsed != 110 || rows[1].ReuseCount != 0 || rows[0].Scope == "" || len(rows[0].EvidenceRefs) != 1 || report.LLMCalls != 0 {
		t.Fatal(err, report)
	}
	t.Logf("%+v", rows)
}
