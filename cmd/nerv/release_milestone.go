package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"github.com/sayaya1090/nerv/internal/adapter/workdir"
	"os"
	"path/filepath"
	"strings"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/engine"
	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/adapter/sessionstore"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
)

// Unlike openService, the waiver check must neither initialize an empty
// ledger at a mistyped path nor persist a changed deployment tier.
func openWaiverService(dataDir string, cfg *config.Config) (*app.Service, error) {
	opts := engine.Options{DisableOSSandbox: os.Getenv("NERV_DISABLE_OS_SANDBOX") == "1", AllowLoopbackTargets: os.Getenv("NERV_ALLOW_LOOPBACK_CONNECTOR") == "1"}
	if engine.ValidateRuntimeOptions(opts, cfg) != nil {
		return nil, errors.New("invalid deployment_tier or runtime options")
	}
	st, err := jsonl.OpenExisting(dataDir)
	if err != nil {
		return nil, errors.New("check NERV_DATA_DIR (existing state required)")
	}
	svc := app.NewService(st, declass.New()).WithWorkdirFS(workdir.Local{}).WithRepositoryPorts(gitrepo.Local()).WithSessionStores(sessionstore.Local())
	saved := svc.PersistedDeploymentTier()
	if saved == "" {
		if _, err := os.Stat(filepath.Join(dataDir, "deployment-tier.json")); !os.IsNotExist(err) {
			return nil, errors.New("cannot verify persisted deployment_tier in NERV_DATA_DIR")
		}
	}
	if saved != "" && saved != cfg.DeploymentTier {
		return nil, errors.New("deployment_tier mismatch: verify NERV_CONFIG and NERV_DATA_DIR")
	}
	if err := svc.CheckDeploymentTierTransition(cfg.DeploymentTier, true); err != nil {
		return nil, errors.New("check deployment_tier in NERV_CONFIG and NERV_DATA_DIR")
	}
	return svc, nil
}

func cmdReleaseTest(dataDir string, args []string) int {
	fs := flag.NewFlagSet("release test", flag.ContinueOnError)
	id := fs.String("id", "", "release ID")
	ms := fs.String("milestone", "", "configured milestone ID")
	st := fs.String("status", "passed", "status (pending|running|passed|failed|waived)")
	art := fs.String("artifact", "", "evidence artifact URI")
	dec := fs.String("waive-decision", "", "approved waiver decision ID")
	check := fs.Bool("check", false, "check waiver configuration, target and approval without applying")
	reason := fs.String("reason", "", "non-sensitive waiver reason")
	if err := fs.Parse(args); err != nil || *id == "" || *ms == "" || fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: nerv release test -id REL-01 -milestone staging_e2e -status passed [-artifact URI] [-waive-decision ID -reason TEXT] [-check]")
		return 2
	}
	ctx := context.Background()
	waived := *st == string(delivery.MilestoneWaived)
	if !waived && (*check || *reason != "" || *dec != "") {
		fmt.Fprintln(os.Stderr, "waiver options require -status waived")
		return 2
	}
	var svc *app.Service
	var err error
	var patch *app.MilestoneMetaPatch
	if waived {
		if *dec == "" {
			fmt.Fprintln(os.Stderr, "-waive-decision is required")
			return 2
		}
		if strings.TrimSpace(os.Getenv("NERV_CONFIG")) == "" || strings.TrimSpace(os.Getenv("NERV_DATA_DIR")) == "" {
			fmt.Fprintln(os.Stderr, "set NERV_CONFIG and NERV_DATA_DIR to the running server's files")
			return 1
		}
		cfg, _, cfgErr := loadRuntimeConfig("")
		if cfgErr != nil || cfg == nil {
			fmt.Fprintln(os.Stderr, "check NERV_CONFIG and deployment_tier")
			return 1
		}
		svc, err = openWaiverService(dataDir, cfg)
		if err != nil {
			fmt.Fprintln(os.Stderr, "nerv release test:", err)
			return 1
		}
		m, err := svc.CheckMilestoneWaiver(ctx, *id, *ms, *dec)
		if err != nil {
			fmt.Fprintln(os.Stderr, "waiver check failed: verify NERV_CONFIG, NERV_DATA_DIR, release, milestone and approval")
			return 1
		}
		if *check {
			fmt.Printf("waiver check: release=%s milestone=%s status=%s approved=true applied=%t reason_recorded=%t\n", *id, *ms, m.Status, m.Status == delivery.MilestoneWaived && m.WaiveDecisionID == *dec, m.CompletionReason != "")
			return 0
		}
		if m.Status == delivery.MilestoneWaived {
			fmt.Fprintln(os.Stderr, "already waived: use -check to verify the decision")
			return 1
		}
		if m.Mode == delivery.MilestoneModeAgentAuto && strings.TrimSpace(*reason) == "" {
			fmt.Fprintln(os.Stderr, "-reason is required for agent_auto waiver")
			return 2
		}
		// Wire the same runtime as other mutations only after the read-only checks.
		if engine.WireConnectors(svc, cfg, os.Getenv("NERV_ALLOW_LOOPBACK_CONNECTOR") == "1") != nil {
			fmt.Fprintln(os.Stderr, "check runtime configuration in NERV_CONFIG")
			return 1
		}
		patch = &app.MilestoneMetaPatch{AddComment: strings.TrimSpace(*reason)}
	} else {
		svc, err = openService(dataDir)
		if err != nil {
			fmt.Fprintln(os.Stderr, "nerv:", err)
			return 1
		}
	}
	_, uri, err := svc.UpdateReleaseMilestoneWithMeta(ctx, *id, *ms, delivery.MilestoneStatus(*st), *art, *dec, "local", patch)
	if err != nil {
		if waived {
			fmt.Fprintln(os.Stderr, "waiver update returned an error: verify with -check before retrying")
		} else {
			fmt.Fprintf(os.Stderr, "nerv release test: %v\n", err)
		}
		return 1
	}
	fmt.Printf("updated %s milestone %s=%s -> refreshed deliverable %s\n", *id, *ms, *st, uri)
	return 0
}
