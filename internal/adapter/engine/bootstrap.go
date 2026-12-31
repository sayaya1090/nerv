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
	// RuntimeSlots explicitly binds managed names. A nil entry blocks fallback.
	RuntimeSlots         map[string]func(*delegate.RuntimeSlot)
	workerChanged        func(zone.Zone, string, string, bool)
	workerStateChanged   func(zone.Zone, string, string, string, string)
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
	return cell.WithFolderRepositories(gp), primary, extra, nil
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
	for k := range opts.RuntimeSlots {
		if !slices.Contains(names, k) {
			names = append(names, k)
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
		var dp config.DelegateProfile
		if cfg != nil {
			dp = cfg.Delegates[name]
		}
		var adapter port.DelegateAdapter
		cliCfg := delegate.Config{
			Harness:                name,
			WorkerContext:          opts.WorkerContext,
			WorkerChanged:          opts.workerChanged,
			WorkerDirectoryChanged: opts.workerStateChanged,
			BinaryOverride:         dp.Binary,
			Model:                  dp.Model,
			ModelFamilyOverride:    dp.ModelFamily,
			Endpoints:              epMap,
			RepoRoot:               primaryRepo,
			ExtraRepoRoots:         slices.Clone(extraRepos),
			StateRoot:              opts.StateDir,
			DisableOSSandbox:       opts.DisableOSSandbox,
			IsolateSecureNetwork:   isolateSecNet,
		}
		if register, managed := opts.RuntimeSlots[name]; managed || managedProfile(dp) {
			slot := delegate.NewRuntimeSlot(cliCfg)
			if register != nil {
				register(slot)
			} else if !managed && strings.EqualFold(strings.TrimSpace(dp.Protocol), "agentruntime@1") {
				loadRuntime(slot, opts.StateDir, dp.RuntimePin)
			}
			adapter = slot
		} else if strings.EqualFold(strings.TrimSpace(dp.Protocol), "a2a") || strings.TrimSpace(dp.A2AURL) != "" {
			adapter = delegate.NewA2ADelegate(delegate.A2AConfig{
				Name:        name,
				BaseURL:     dp.A2AURL,
				AuthEnv:     dp.AuthEnv,
				Model:       dp.Model,
				ModelFamily: dp.ModelFamily,
			})
		} else {
			adapter = delegate.NewCLIDelegate(cliCfg)
		}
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
	for _, ep := range cfg.Endpoints {
		if err := ep.ValidateOpenCodex(); err != nil {
			return err
		}
		if ep.AuthMode == zone.AuthModeOpenCodex {
			dp := cfg.Delegates["codex"]
			if opts.DisableOSSandbox || strings.EqualFold(strings.TrimSpace(dp.Protocol), "a2a") || dp.A2AURL != "" {
				return fmt.Errorf("codex_auth_unsupported: open 구독은 OS 샌드박스가 활성화된 로컬 Codex 앱 서버가 필요합니다. 별도 Responses 프로필을 사용할 수 있습니다")
			}
		}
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
	judges, err := buildJudgesFromConfig(cfg, opts)
	if err != nil {
		return app.RuntimeConfigBundle{}, err
	}
	vaults := make(map[string]app.VaultConfig, len(cfg.Vaults))
	for _, vp := range cfg.AllVaults() {
		vaults[vp.Name] = app.VaultConfig{Name: vp.Name, Path: vp.Path, Zone: vp.Zone}
	}
	return app.RuntimeConfigBundle{
		DeploymentTier: cfg.DeploymentTier,
		Endpoints:      cfg.AllEndpoints(),
		Repos:          maps.Clone(cfg.Repos),
		Projects:       maps.Clone(cfg.Projects),
		Workspaces:     maps.Clone(cfg.Workspaces),
		Connectors:     conns,
		Judges:         judges,
		Vaults:         vaults,
		Scheduler:      BuildSchedulerConfig(cfg),
	}, nil
}

// WireConnectors attaches configured `[integrations.*]` ExternalConnectors, `[judges.*]` JudgeAgents, and `[vaults.*]` Markdown vaults onto svc.
func WireConnectors(svc *app.Service, cfg *config.Config, allowLoopbackForTest bool) error {
	if cfg == nil {
		return nil
	}
	conns, err := connector.BuildFromConfig(cfg, allowLoopbackForTest)
	if err != nil {
		return err
	}
	judges, err := buildJudgesFromConfig(cfg, Options{AllowLoopbackTargets: allowLoopbackForTest})
	if err != nil {
		return err
	}
	vaults := make(map[string]app.VaultConfig, len(cfg.Vaults))
	for _, vp := range cfg.AllVaults() {
		vaults[vp.Name] = app.VaultConfig{Name: vp.Name, Path: vp.Path, Zone: vp.Zone}
	}
	return svc.ApplyRuntimeConfig(app.RuntimeConfigBundle{
		DeploymentTier: cfg.DeploymentTier,
		Endpoints:      cfg.AllEndpoints(),
		Repos:          maps.Clone(cfg.Repos),
		Projects:       maps.Clone(cfg.Projects),
		Workspaces:     maps.Clone(cfg.Workspaces),
		Connectors:     conns,
		Judges:         judges,
		Vaults:         vaults,
		Scheduler:      BuildSchedulerConfig(cfg),
	})
}

func buildJudgesFromConfig(cfg *config.Config, opts Options) (map[zone.Zone]port.JudgmentProvider, error) {
	out := make(map[zone.Zone]port.JudgmentProvider)
	if cfg == nil {
		return out, nil
	}
	agyBin := strings.TrimSpace(cfg.Delegates["agy"].Binary)
	for _, jp := range cfg.AllJudges() {
		if strings.TrimSpace(jp.Delegate) != "" && strings.TrimSpace(jp.EndpointProfile) == "" {
			j, err := connector.NewDelegateJudge(jp)
			if err != nil {
				return nil, err
			}
			harness := strings.ToLower(strings.TrimSpace(jp.Delegate))
			if harness == "agy" {
				ep := zone.EndpointProfile{
					Name:          "agy",
					Zone:          jp.Zone,
					AuthMode:      "gemini_oauth",
					FallbackModel: strings.TrimSpace(jp.Model),
				}
				policy := delegate.ProxySandboxPolicy{
					EnforceOSSandbox: !opts.DisableOSSandbox,
					Zone:             jp.Zone,
					StateRoot:        opts.StateDir,
					RepoRoot:         opts.RepoRoot,
					AgyBinOverride:   agyBin,
				}
				runner := delegate.NewAntigravityJudgeRunner(ep, strings.TrimSpace(jp.Model), policy)
				j.AttachCompleter(runner.Complete, runner.Close)
			} else {
				var binOverride, familyOverride string
				if dp, ok := cfg.Delegates[harness]; ok {
					binOverride = strings.TrimSpace(dp.Binary)
					familyOverride = strings.TrimSpace(dp.ModelFamily)
				}
				// Resolve explicit paths before changing directories. Bare names
				// must still go through the delegate's PATH lookup.
				if strings.ContainsRune(binOverride, filepath.Separator) && !filepath.IsAbs(binOverride) {
					binOverride, err = filepath.Abs(binOverride)
					if err != nil {
						return nil, fmt.Errorf("judge[%s] resolve binary: %w", jp.Zone, err)
					}
				}
				isolateSecNet := zone.NormalizeDeploymentTier(cfg.DeploymentTier).ForbidsOpenZone()
				judgeConfig := delegate.Config{
					Harness:              harness,
					WorkerContext:        opts.WorkerContext,
					BinaryOverride:       binOverride,
					Model:                strings.TrimSpace(jp.Model),
					ModelFamilyOverride:  familyOverride,
					Zone:                 jp.Zone,
					StateRoot:            opts.StateDir,
					DisableOSSandbox:     opts.DisableOSSandbox,
					IsolateSecureNetwork: isolateSecNet,
				}
				var d interface {
					Consult(context.Context, port.ConsultRequest) (port.RunOutput, error)
					CloseWorkers()
				}
				dp := cfg.Delegates[harness]
				if _, injected := opts.RuntimeSlots[harness]; injected || managedProfile(dp) {
					slot := delegate.NewRuntimeSlot(judgeConfig)
					if !injected && strings.EqualFold(strings.TrimSpace(dp.Protocol), "agentruntime@1") {
						loadRuntime(slot, opts.StateDir, dp.RuntimePin)
					}
					d = slot
				} else {
					d = delegate.NewCLIDelegate(judgeConfig)
				}
				// Both cmd.Dir and Codex -C use this path. A relative -C would
				// resolve the cell a second time inside the child process.
				judgeCell, err := filepath.Abs(filepath.Join(opts.StateDir, "judge-cells", string(jp.Zone)))
				if err != nil {
					return nil, fmt.Errorf("judge[%s] resolve workdir: %w", jp.Zone, err)
				}
				judgeModel := strings.TrimSpace(jp.Model)
				judgeZone := jp.Zone
				j.AttachCompleter(func(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
					if err := os.MkdirAll(judgeCell, 0700); err != nil {
						return "", fmt.Errorf("judge[%s] prepare workdir: %w", judgeZone, err)
					}
					res, err := d.Consult(ctx, port.ConsultRequest{
						RunID:     fmt.Sprintf("judge-%s-%d", judgeZone, time.Now().UnixNano()),
						SeatID:    "judge-" + string(judgeZone),
						SessionID: "judge-" + string(judgeZone),
						Workdir:   judgeCell,
						Zone:      judgeZone,
						Model:     judgeModel,
						Prompt:    systemPrompt + "\n\n" + userPrompt,
					})
					if err != nil {
						return "", err
					}
					return res.Text, nil
				}, d.CloseWorkers)
			}
			out[jp.Zone] = j
			continue
		}
		ep, ok := cfg.Endpoints[jp.EndpointProfile]
		if !ok {
			return nil, fmt.Errorf("judge[%s]: %w (%q)", jp.Zone, config.ErrEndpointNotConfigured, jp.EndpointProfile)
		}
		j, err := connector.NewJudge(jp, ep, opts.AllowLoopbackTargets)
		if err != nil {
			return nil, err
		}
		if delegate.IsAntigravityOAuthEndpoint(ep) {
			policy := delegate.ProxySandboxPolicy{
				EnforceOSSandbox: !opts.DisableOSSandbox,
				Zone:             ep.Zone,
				StateRoot:        opts.StateDir,
				RepoRoot:         opts.RepoRoot,
				AgyBinOverride:   agyBin,
			}
			runner := delegate.NewAntigravityJudgeRunner(ep, strings.TrimSpace(jp.Model), policy)
			j.AttachCompleter(runner.Complete, runner.Close)
		}
		out[jp.Zone] = j
	}
	return out, nil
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
	opts.workerStateChanged = svc.SetResidentDirectoryState
	delegates := BuildDelegates(opts, cfg, primary, extra)
	wireMagiStats(svc, opts, cfg)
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
	opts.workerStateChanged = svc.SetResidentDirectoryState
	delegates := BuildDelegates(opts, cfg, primary, extra)
	wireMagiStats(svc, opts, cfg)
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

func wireMagiStats(svc *app.Service, opts Options, cfg *config.Config) {
	if opts.StateDir == "" {
		return
	}
	if cfg != nil {
		dp := cfg.Delegates["magi"]
		if _, managed := opts.RuntimeSlots["magi"]; managed || managedProfile(dp) || strings.EqualFold(strings.TrimSpace(dp.Protocol), "a2a") || strings.TrimSpace(dp.A2AURL) != "" {
			return
		}
	}
	svc.WithSpecializedSessionStatsProvider(delegate.MagiStats{StateRoot: opts.StateDir})
}
