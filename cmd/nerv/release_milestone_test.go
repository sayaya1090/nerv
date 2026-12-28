package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestAgentWaiverCLI(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	st, err := jsonl.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)
	const id, ms, dec = "REL-WAIVER", "out-of-band-deploy", "dec_waiver"
	rel := delivery.Release{ReleaseID: id, Version: "v1.0.0", Title: "Waiver test", Zone: zone.Secure, State: delivery.ReleaseTesting,
		Deployment:   delivery.DeploymentPlan{Environment: delivery.EnvProduction, CandidateSHA: strings.Repeat("b", 40)},
		TestSchedule: []delivery.TestMilestone{{MilestoneID: ms, Title: "Independent deployment", Mode: delivery.MilestoneModeAgentAuto, Status: delivery.MilestoneFailed}}}
	raw, err := json.Marshal(rel)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.ReleasePlanned, Zone: zone.Secure, Data: raw}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RequestMilestoneWaive(ctx, "", dec, id, ms, "reviewed"); err != nil {
		t.Fatal(err)
	}

	receipt, err := svc.InspectDecisionEvidence(ctx, "", dec, "web:mgr")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.ResolveDecisionVerified(ctx, "", dec, "approve_waive", receipt.EvidenceToken, "web:mgr"); err != nil {
		t.Fatal(err)
	}
	svc.WithDeploymentTier("hybrid-zones")
	t.Chdir(t.TempDir())
	cfg := filepath.Join(t.TempDir(), "nerv.toml")
	args := []string{"release", "test", "-id", id, "-milestone", ms, "-status", "waived", "-waive-decision", dec}
	check := append(append([]string{}, args...), "-check")
	apply := append(append([]string{}, args...), "-reason", "nonpublic-reason")
	runCLI := func(root string, want string, success bool, argv []string) {
		t.Helper()
		code, out, stderr := captureRun(t, root, argv...)
		if (code == 0) != success || !strings.Contains(out+stderr, want) || strings.Contains(out+stderr, "nonpublic") {
			t.Fatalf("exit=%d stdout=%q stderr=%q", code, out, stderr)
		}
	}
	t.Setenv("NERV_CONFIG", "")
	runCLI(dir, "NERV_CONFIG", false, check)
	runCLI(dir, "NERV_CONFIG", false, apply)
	t.Setenv("NERV_CONFIG", cfg)
	runCLI("", "NERV_DATA_DIR", false, check)
	runCLI("", "NERV_DATA_DIR", false, apply)
	runCLI(dir, "NERV_CONFIG", false, check)
	write := func(text string) {
		if err := os.WriteFile(cfg, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("deployment_tier = \"nonpublic-secret\"\n")
	runCLI(dir, "NERV_CONFIG", false, check)
	write("deployment_tier = \"airgapped\"\n")
	runCLI(dir, "deployment_tier", false, apply)
	write("deployment_tier = \"hybrid-zones\"\n")
	wrong := filepath.Join(t.TempDir(), "missing")
	runCLI(wrong, "NERV_DATA_DIR", false, check)
	if _, err := os.Stat(wrong); !os.IsNotExist(err) {
		t.Fatal("check created a state directory")
	}
	before, _ := st.ReadGlobal(ctx, zone.Secure, zone.Secure, 0)
	runCLI(dir, "status=failed", true, check)
	runCLI(dir, "-reason", false, args)
	after, _ := st.ReadGlobal(ctx, zone.Secure, zone.Secure, 0)
	if len(before) != len(after) {
		t.Fatal("check changed ledger")
	}
	runCLI(dir, "=waived", true, apply)
	runCLI(dir, "applied=true reason_recorded=true", true, check)
	runCLI(dir, "already waived", false, apply)
}
