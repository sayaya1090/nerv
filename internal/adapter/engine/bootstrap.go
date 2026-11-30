package engine

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/connector"
	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/adapter/runner"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// DefaultHarnesses lists the 5 standard native CLI harnesses supported by NERV.
var DefaultHarnesses = []string{"magi", "agy", "claude", "codex", "opencode"}

// Options configures execution-engine or read-only consult assembly for `cmd/nerv` and `cmd/nerv-web`.
type Options struct {
	workerChanged        func(zone.Zone, string, string, bool)
	WorkerContext        context.Context // lifetime of the web server; nil for standalone CLI calls
	StateDir             string
	ConfigPath           string
	RepoRoot             string
	CellsRoot            string
	ConsultOnly          bool
	DisableOSSandbox     bool
	AllowLoopbackTargets bool
}

// ResolveCellsRoot derives the ephemeral cells root directory alongside StateDir (e.g. `.nerv/cells`).
func ResolveCellsRoot(stateDir, explicitCellsRoot string) string {
	if strings.TrimSpace(explicitCellsRoot) != "" {
		return strings.TrimSpace(explicitCellsRoot)
	}
	cleanState := filepath.Clean(stateDir)
	if cleanState == "." || cleanState == "" {
		return filepath.Join(".nerv", "cells")
	}
	return filepath.Join(filepath.Dir(cleanState), "cells")
}

// ResolveRepoRoots determines the primary repository root and any additional polyrepo roots from cfg/cwd.
func ResolveRepoRoots(explicitRepoRoot string, cfg *config.Config) (string, []string) {
	var extra []string
	primary := strings.TrimSpace(explicitRepoRoot)
	if cfg != nil && len(cfg.Repos) > 0 {
		ids := make([]string, 0, len(cfg.Repos))
		for id := range cfg.Repos {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		if defPath, hasDef := cfg.Repos["default"]; hasDef && primary == "" {
			primary = defPath
		}
		for _, id := range ids {
			p := strings.TrimSpace(cfg.Repos[id])
			if p == "" {
				continue
			}
			if primary == "" {
				primary = p
			} else if p != primary {
				extra = append(extra, p)
			}
		}
	}
	if primary == "" {
		if cwd, err := os.Getwd(); err == nil && cwd != "" {
			primary = findGitTopOrDir(cwd)
		} else {
			primary = "."
		}
	}
	return primary, extra
}

// BuildCellProvider constructs a MultiRepoProvider when `[repos.<id>]` entries exist in cfg,
// or a single-repository GitWorktreeProvider otherwise.
func BuildCellProvider(opts Options, cfg *config.Config) (port.CellProvider, string, []string, error) {
	cellsRoot := ResolveCellsRoot(opts.StateDir, opts.CellsRoot)
	primary, extra := ResolveRepoRoots(opts.RepoRoot, cfg)
	if cfg != nil && len(cfg.Repos) > 0 {
		mp, err := cell.NewMultiRepoProvider(cfg.Repos, "", cellsRoot)
		if err != nil {
			return nil, "", nil, err
		}
		return mp, primary, extra, nil
	}
	gp, err := cell.NewGitWorktreeProvider(primary, cellsRoot)
	if err != nil {
		return nil, "", nil, err
	}
	return gp, primary, extra, nil
}

// BuildDelegates constructs native CLIDelegate adapters (with OS sandboxing enabled by default,
// zone-matched nerv.toml endpoints, and automatic open-zone repository/state read-deny lists).
// When opts.ConsultOnly is true, every adapter is wrapped in `NewConsultOnlyDelegate` so Execute/Verify fail closed.
func BuildDelegates(opts Options, cfg *config.Config, primaryRepo string, extraRepos []string) map[string]port.DelegateAdapter {
	var epMap map[string]zone.EndpointProfile
	if cfg != nil && len(cfg.Endpoints) > 0 {
		epMap = maps.Clone(cfg.Endpoints)
	}
	names := slices.Clone(DefaultHarnesses)
	if cfg != nil {
		for k := range cfg.Delegates {
			if !slices.Contains(names, k) {
				names = append(names, k)
			}
		}
	}
	slices.Sort(names)

	isolateSecNet := false
	if cfg != nil {
		tier := strings.TrimSpace(cfg.DeploymentTier)
		isolateSecNet = tier == config.TierAirgapped || tier == config.TierVPCPrivate
	}

	out := make(map[string]port.DelegateAdapter, len(names))
	for _, name := range names {
		var binOverride, modelOverride, familyOverride string
		if cfg != nil {
			if dp, ok := cfg.Delegates[name]; ok {
				binOverride = dp.Binary
				modelOverride = dp.Model
				familyOverride = dp.ModelFamily
			}
		}
		var adapter port.DelegateAdapter = delegate.NewCLIDelegate(delegate.Config{
			Harness:              name,
			WorkerContext:        opts.WorkerContext,
			WorkerChanged:        opts.workerChanged,
			BinaryOverride:       binOverride,
			Model:                modelOverride,
			ModelFamilyOverride:  familyOverride,
			Endpoints:            epMap,
			RepoRoot:             primaryRepo,
			ExtraRepoRoots:       slices.Clone(extraRepos),
			StateRoot:            opts.StateDir,
			DisableOSSandbox:     opts.DisableOSSandbox,
			IsolateSecureNetwork: isolateSecNet,
		})
		if opts.ConsultOnly {
			adapter = delegate.NewConsultOnlyDelegate(adapter)
		}
		out[name] = adapter
	}
	return out
}

// ValidateRuntimeOptions enforces deployment-tier security invariants on runtime flags:
// `airgapped` and `vpc-private` tiers strictly forbid disabling OS process sandboxing (`DisableOSSandbox`)
// or bypassing connector loopback SSRF guards (`AllowLoopbackTargets`).
func ValidateRuntimeOptions(opts Options, cfg *config.Config) error {
	if cfg == nil {
		return nil
	}
	tier := strings.TrimSpace(cfg.DeploymentTier)
	if tier == config.TierAirgapped || tier == config.TierVPCPrivate {
		if opts.DisableOSSandbox {
			return fmt.Errorf("%w: deployment_tier %q forbids disabling OS sandbox (NERV_DISABLE_OS_SANDBOX)", config.ErrDeploymentTierViolation, tier)
		}
		if opts.AllowLoopbackTargets {
			return fmt.Errorf("%w: deployment_tier %q forbids NERV_ALLOW_LOOPBACK_CONNECTOR", config.ErrDeploymentTierViolation, tier)
		}
	}
	return nil
}

// PrepareRuntimeConfig validates deployment_tier transitions, existing ledger state, runtime options,
// and connector construction into a detached RuntimeConfigBundle WITHOUT mutating svc or touching disk.
func PrepareRuntimeConfig(ctx context.Context, svc *app.Service, cfg *config.Config, opts Options) (app.RuntimeConfigBundle, error) {
	if cfg == nil {
		return app.RuntimeConfigBundle{}, nil
	}
	if _, _, err := cfg.ValidateDeploymentTier(); err != nil {
		return app.RuntimeConfigBundle{}, err
	}
	if err := ValidateRuntimeOptions(opts, cfg); err != nil {
		return app.RuntimeConfigBundle{}, err
	}
	if svc != nil {
		if err := svc.CheckDeploymentTierTransition(cfg.DeploymentTier, true); err != nil {
			return app.RuntimeConfigBundle{}, err
		}
		if err := svc.ValidateLedgerForTier(ctx, cfg.DeploymentTier); err != nil {
			return app.RuntimeConfigBundle{}, err
		}
	}
	conns, err := connector.BuildFromConfig(cfg, opts.AllowLoopbackTargets)
	if err != nil {
		return app.RuntimeConfigBundle{}, err
	}
	attachAntigravityJudges(cfg, conns, opts)
	vaults := make(map[string]app.VaultConfig, len(cfg.Vaults))
	for _, vp := range cfg.AllVaults() {
		vaults[vp.Name] = app.VaultConfig{Name: vp.Name, Path: vp.Path, Zone: vp.Zone}
	}
	return app.RuntimeConfigBundle{
		DeploymentTier: cfg.DeploymentTier,
		Endpoints:      cfg.AllEndpoints(),
		Repos:          maps.Clone(cfg.Repos),
		Connectors:     conns,
		Vaults:         vaults,
		Scheduler:      BuildSchedulerConfig(cfg),
	}, nil
}

// WireConnectors attaches configured `[integrations.*]` ExternalConnectors and `[vaults.*]` Markdown vaults onto svc.
func WireConnectors(svc *app.Service, cfg *config.Config, allowLoopbackForTest bool) error {
	if cfg == nil {
		return nil
	}
	conns, err := connector.BuildFromConfig(cfg, allowLoopbackForTest)
	if err != nil {
		return err
	}
	attachAntigravityJudges(cfg, conns, Options{AllowLoopbackTargets: allowLoopbackForTest})
	vaults := make(map[string]app.VaultConfig, len(cfg.Vaults))
	for _, vp := range cfg.AllVaults() {
		vaults[vp.Name] = app.VaultConfig{Name: vp.Name, Path: vp.Path, Zone: vp.Zone}
	}
	return svc.ApplyRuntimeConfig(app.RuntimeConfigBundle{
		DeploymentTier: cfg.DeploymentTier,
		Endpoints:      cfg.AllEndpoints(),
		Repos:          maps.Clone(cfg.Repos),
		Connectors:     conns,
		Vaults:         vaults,
		Scheduler:      BuildSchedulerConfig(cfg),
	})
}

func attachAntigravityJudges(cfg *config.Config, conns map[string]port.ExternalConnector, opts Options) {
	if cfg == nil || len(conns) == 0 {
		return
	}
	agyBin := strings.TrimSpace(cfg.Delegates["agy"].Binary)
	for _, prof := range cfg.AllIntegrations() {
		if prof.Provider != "llm_judge" || strings.TrimSpace(prof.AuthEnv) != "" {
			continue
		}
		conn, ok := conns[prof.Name]
		if !ok {
			continue
		}
		var matchedEP *zone.EndpointProfile
		targetBase := strings.TrimRight(strings.TrimSpace(prof.APIBaseURL), "/")
		for _, ep := range cfg.AllEndpoints() {
			if ep.Zone == prof.Zone && delegate.IsAntigravityOAuthEndpoint(ep) &&
				strings.EqualFold(strings.TrimRight(strings.TrimSpace(ep.BaseURL), "/"), targetBase) {
				epCopy := ep
				matchedEP = &epCopy
				break
			}
		}
		if matchedEP == nil {
			continue
		}
		epVal := *matchedEP
		model := strings.TrimSpace(prof.Model)
		policy := delegate.ProxySandboxPolicy{
			EnforceOSSandbox: !opts.DisableOSSandbox,
			Zone:             epVal.Zone,
			StateRoot:        opts.StateDir,
			RepoRoot:         opts.RepoRoot,
			AgyBinOverride:   agyBin,
		}
		connector.AttachJudgeCompleter(conn, func(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
			return delegate.CompleteViaAntigravityOAuth(ctx, epVal, model, systemPrompt, userPrompt, policy)
		})
	}
}

// BuildSchedulerConfig parses duration strings in `[scheduler]` into an `app.SchedulerConfig`.
func BuildSchedulerConfig(cfg *config.Config) app.SchedulerConfig {
	if cfg == nil {
		return app.SchedulerConfig{}
	}
	parseDur := func(raw string) time.Duration {
		s := strings.TrimSpace(raw)
		if s == "" {
			return 0
		}
		d, err := time.ParseDuration(s)
		if err != nil || d < 0 {
			return 0
		}
		return d
	}
	return app.SchedulerConfig{
		Enabled:          cfg.Scheduler.Enabled,
		SyncInterval:     parseDur(cfg.Scheduler.SyncInterval),
		DreamInterval:    parseDur(cfg.Scheduler.DreamInterval),
		StaleInterval:    parseDur(cfg.Scheduler.StaleInterval),
		OpenStaleCases:   cfg.Scheduler.OpenStaleCases,
		AutoProposeCases: cfg.Scheduler.AutoProposeCases,
	}
}

// WireExecution attaches CellProvider, sandboxed AllowlistExecutor, ExternalConnectors, and full CLIDelegates onto svc
// for Uphill investigation (`nerv case investigate`) and Downhill execution (`nerv case run`).
func WireExecution(svc *app.Service, opts Options, cfg *config.Config) error {
	if err := ValidateRuntimeOptions(opts, cfg); err != nil {
		return err
	}
	if err := WireConnectors(svc, cfg, opts.AllowLoopbackTargets); err != nil {
		return err
	}
	cells, primary, extra, err := BuildCellProvider(opts, cfg)
	if err != nil {
		return err
	}
	runners := runner.NewAllowlistExecutorWithConfig(app.DefaultRunnerAllowlist(), runner.Config{
		RepoRoot:         primary,
		ExtraRepoRoots:   slices.Clone(extra),
		StateRoot:        opts.StateDir,
		DisableOSSandbox: opts.DisableOSSandbox,
	})
	opts.workerChanged = svc.SetResidentSession
	delegates := BuildDelegates(opts, cfg, primary, extra)
	svc.WithExecutionEngine(cells, runners, delegates)
	return nil
}

// WireWebConsult attaches ExternalConnectors and read-only `ConsultOnlyDelegate` adapters onto svc (without
// write-capable CellProvider or RunnerExecutor) so `cmd/nerv-web` can receive signed webhooks and answer
// pre-decision manager inquiries safely.
func WireWebConsult(svc *app.Service, opts Options, cfg *config.Config) error {
	opts.ConsultOnly = true
	if err := ValidateRuntimeOptions(opts, cfg); err != nil {
		return err
	}
	if err := WireConnectors(svc, cfg, opts.AllowLoopbackTargets); err != nil {
		return err
	}
	primary, extra := ResolveRepoRoots(opts.RepoRoot, cfg)
	opts.workerChanged = svc.SetResidentSession
	delegates := BuildDelegates(opts, cfg, primary, extra)
	svc.WithExecutionEngine(nil, nil, delegates)
	if cells, _, _, cErr := BuildCellProvider(opts, cfg); cErr == nil && cells != nil {
		svc.WithConsultCells(cells)
	}
	return nil
}

func findGitTopOrDir(start string) string {
	abs, err := filepath.Abs(start)
	if err != nil {
		return start
	}
	cur := abs
	for {
		if _, stErr := os.Lstat(filepath.Join(cur, ".git")); stErr == nil {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur || parent == "/" {
			return abs
		}
		cur = parent
	}
}
