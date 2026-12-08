package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/sayaya1090/nerv/internal/adapter/peermcp"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/adapter/engine"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/forecast"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/telemetry"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var (
	buildVersion = "dev"
	buildCommit  = "none"
	buildDate    = "unknown"
)

func main() {
	if len(os.Args) == 3 && os.Args[1] == "peer-mcp" {
		if err := peermcp.Relay(os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	dataDir := os.Getenv("NERV_DATA_DIR")
	if dataDir == "" {
		dataDir = ".nerv/state"
	}
	if len(args) == 0 {
		return cmdStatus(dataDir)
	}

	switch args[0] {
	case "__netbridge":
		return cmdInternalNetBridge(args[1:])
	case "init":
		return cmdInit(dataDir)
	case "doctor":
		return cmdDoctor(dataDir)
	case "agent", "agents":
		return cmdAgents(dataDir, args[1:])
	case "status", "cases":
		return cmdStatus(dataDir)
	case "archetypes", "templates":
		return cmdArchetypes(args[1:])
	case "seat":
		return cmdSeat(dataDir, args[1:])
	case "seats":
		return cmdSeats(dataDir, args[1:])
	case "hub":
		return cmdHub(dataDir, args[1:])
	case "pact":
		return cmdPact(dataDir, args[1:])
	case "case":
		return cmdCase(dataDir, args[1:])
	case "feedback":
		return cmdFeedback(dataDir, args[1:])
	case "issue":
		return cmdIssue(dataDir, args[1:])
	case "issues":
		return cmdIssue(dataDir, []string{"list"})
	case "release":
		return cmdRelease(dataDir, args[1:])
	case "releases":
		return cmdRelease(dataDir, []string{"list"})
	case "sync", "connector":
		return cmdSync(dataDir, args[1:])
	case "doc":
		return cmdDoc(dataDir, args[1:])
	case "usage":
		return cmdUsage(dataDir, args[1:])
	case "declass":
		return cmdDeclass(dataDir, args[1:])
	case "decide":
		return cmdDecide(dataDir, args[1:])
	case "a2a":
		return cmdA2A(dataDir, args[1:])
	case "-v", "--version", "version":
		return cmdVersion()
	case "-h", "--help", "help":
		printUsage()
		return 0
	default:
		fmt.Fprintf(os.Stderr, "nerv: 알 수 없는 명령어 %q (`nerv help`로 사용법을 확인하십시오)\n\n", args[0])
		printUsage()
		return 2
	}
}

func cmdVersion() int {
	fmt.Printf("nerv %s (%s, %s)\n", buildVersion, buildCommit, buildDate)
	return 0
}

func defaultConfigPath(explicit string) string {
	if strings.TrimSpace(explicit) != "" {
		return strings.TrimSpace(explicit)
	}
	if env := strings.TrimSpace(os.Getenv("NERV_CONFIG")); env != "" {
		return env
	}
	return "nerv.toml"
}

func loadRuntimeConfig(explicit string) (*config.Config, string, error) {
	if p := strings.TrimSpace(explicit); p != "" {
		cfg, err := config.Load(p)
		return cfg, p, err
	}
	if env := strings.TrimSpace(os.Getenv("NERV_CONFIG")); env != "" {
		cfg, err := config.Load(env)
		return cfg, env, err
	}
	const defPath = "nerv.toml"
	if _, statErr := os.Stat(defPath); statErr != nil {
		if os.IsNotExist(statErr) {
			return nil, defPath, nil
		}
		return nil, defPath, statErr
	}
	cfg, err := config.Load(defPath)
	return cfg, defPath, err
}

func openService(dataDir string) (*app.Service, error) {
	cfg, _, cfgErr := loadRuntimeConfig("")
	if cfgErr != nil {
		return nil, cfgErr
	}
	allowLoopback := os.Getenv("NERV_ALLOW_LOOPBACK_CONNECTOR") == "1"
	if err := engine.ValidateRuntimeOptions(engine.Options{
		DisableOSSandbox:     os.Getenv("NERV_DISABLE_OS_SANDBOX") == "1",
		AllowLoopbackTargets: allowLoopback,
	}, cfg); err != nil {
		return nil, err
	}
	st, err := jsonl.New(dataDir)
	if err != nil {
		return nil, err
	}
	svc := app.NewService(st, declass.New())
	cfgTier := ""
	if cfg != nil {
		cfgTier = cfg.DeploymentTier
	}
	if err := svc.EnforcePersistedDeploymentTier(cfgTier, cfg != nil); err != nil {
		return nil, err
	}
	if cfg != nil {
		if err := engine.WireConnectors(svc, cfg, allowLoopback); err != nil {
			return nil, err
		}
	}
	return svc, nil
}

func openExecutionService(dataDir, explicitCfgPath, explicitRepoRoot string) (*app.Service, error) {
	cfg, cfgPath, cfgErr := loadRuntimeConfig(explicitCfgPath)
	if cfgErr != nil {
		return nil, cfgErr
	}
	st, err := jsonl.New(dataDir)
	if err != nil {
		return nil, err
	}
	svc := app.NewService(st, declass.New())
	cfgTier := ""
	if cfg != nil {
		cfgTier = cfg.DeploymentTier
	}
	if err := svc.EnforcePersistedDeploymentTier(cfgTier, cfg != nil); err != nil {
		return nil, err
	}
	disableSandbox := os.Getenv("NERV_DISABLE_OS_SANDBOX") == "1"
	allowLoopback := os.Getenv("NERV_ALLOW_LOOPBACK_CONNECTOR") == "1"
	if err := engine.WireExecution(svc, engine.Options{
		StateDir:             dataDir,
		ConfigPath:           cfgPath,
		RepoRoot:             explicitRepoRoot,
		DisableOSSandbox:     disableSandbox,
		AllowLoopbackTargets: allowLoopback,
	}, cfg); err != nil {
		return nil, err
	}
	return svc, nil
}

func cmdInit(dataDir string) int {
	cfgPath := strings.TrimSpace(defaultConfigPath(""))
	if cfgPath == "" {
		fmt.Fprintln(os.Stderr, "nerv init: empty config file path")
		return 1
	}
	if strings.HasSuffix(cfgPath, "/") || (os.PathSeparator != '/' && strings.HasSuffix(cfgPath, string(os.PathSeparator))) {
		fmt.Fprintf(os.Stderr, "nerv init: config path %q must be a file, not a directory\n", cfgPath)
		return 1
	}
	statInfo, statErr := os.Stat(cfgPath)
	if statErr == nil && statInfo.IsDir() {
		fmt.Fprintf(os.Stderr, "nerv init: config path %q is an existing directory\n", cfgPath)
		return 1
	}
	if statErr != nil && !os.IsNotExist(statErr) {
		fmt.Fprintf(os.Stderr, "nerv init: inspect %s: %v\n", cfgPath, statErr)
		return 1
	}
	needWriteCfg := os.IsNotExist(statErr)
	if needWriteCfg {
		parentDir := filepath.Dir(cfgPath)
		if parentDir != "" && parentDir != "." {
			if err := os.MkdirAll(parentDir, 0o755); err != nil {
				fmt.Fprintf(os.Stderr, "nerv init: create config parent directory %s: %v\n", parentDir, err)
				return 1
			}
		}
		defaultCfg := `# NERV operator configuration
[endpoints.local-ollama]
zone = "secure"
base_url = "http://127.0.0.1:11434/v1"
harnesses = ["codex", "magi", "opencode"]
fallback_model = "qwen3-coder:30b"
approved_for_secure = true

[endpoints.local-ollama.models."qwen3-coder:30b"]
modalities = ["text"]

[endpoints.public-cloud]
zone = "open"
base_url = "https://api.example.invalid"
approved_for_secure = false
`
		if err := os.WriteFile(cfgPath, []byte(defaultCfg), 0o600); err != nil {
			fmt.Fprintf(os.Stderr, "nerv init: write %s: %v\n", cfgPath, err)
			return 1
		}
	}
	if _, err := jsonl.New(dataDir); err != nil {
		if needWriteCfg {
			_ = os.Remove(cfgPath)
		}
		fmt.Fprintf(os.Stderr, "nerv init: %v\n", err)
		return 1
	}
	abs, _ := filepath.Abs(dataDir)
	fmt.Printf("initialized NERV ledger at %s and config %s\n", abs, cfgPath)
	return 0
}

func cmdDoctor(dataDir string) int {
	exitCode := 0
	explicitEnvCfg := strings.TrimSpace(os.Getenv("NERV_CONFIG")) != ""
	cfgPath := defaultConfigPath("")
	_, statErr := os.Stat(cfgPath)
	if statErr == nil || explicitEnvCfg || !os.IsNotExist(statErr) {
		cfg, err := config.Load(cfgPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[DEPLOYMENT TIER] FAIL (%s): %v\n", cfgPath, err)
			exitCode = 1
		} else {
			tier, violations, vErr := cfg.ValidateDeploymentTier()
			if os.Getenv("NERV_DISABLE_OS_SANDBOX") == "1" && (tier == config.TierAirgapped || tier == config.TierVPCPrivate) {
				violations = append(violations, fmt.Sprintf("NERV_DISABLE_OS_SANDBOX=1 is forbidden under %s tier", tier))
			}
			if (tier == config.TierAirgapped || tier == config.TierVPCPrivate) && dataDir != "" {
				if _, stStat := os.Stat(dataDir); stStat == nil {
					if st, sErr := jsonl.New(dataDir); sErr == nil {
						svc := app.NewService(st, declass.New())
						if seats, lErr := svc.ListSeats(context.Background(), zone.Secure); lErr == nil {
							for _, seat := range seats {
								if seat.Zone == zone.Open {
									violations = append(violations, fmt.Sprintf("seat %q uses open zone under %s tier", seat.SeatID, tier))
								}
							}
						}
						if rows, _, dErr := svc.Dashboard(context.Background()); dErr == nil {
							for _, row := range rows {
								if row.Case != nil && row.Case.Zone == zone.Open {
									violations = append(violations, fmt.Sprintf("case %q uses open zone under %s tier", row.Case.ID, tier))
								}
							}
						}
						if issues, iErr := svc.ListIssues(context.Background(), zone.Secure); iErr == nil {
							for _, iss := range issues {
								if iss.Zone == zone.Open {
									violations = append(violations, fmt.Sprintf("issue %q uses open zone under %s tier", iss.IssueID, tier))
								}
							}
						}
					}
				}
			}
			if vErr != nil || len(violations) > 0 {
				fmt.Fprintf(os.Stderr, "[DEPLOYMENT TIER] FAIL (%s -> %s): %s\n", cfgPath, tier, strings.Join(violations, "; "))
				exitCode = 1
			} else {
				mode := "inferred"
				if cfg.DeploymentTier != "" {
					mode = "declared"
				}
				fmt.Printf("[DEPLOYMENT TIER] PASS (%s): %s (%s, endpoints=%d)\n", cfgPath, tier, mode, len(cfg.Endpoints))
			}
			sb := app.InspectOSSandbox(tier)
			if !sb.Passed {
				fmt.Fprintf(os.Stderr, "[OS SANDBOX]      FAIL (%s / %s): %s\n\n", sb.OS, sb.Tool, sb.Detail)
				exitCode = 1
			} else {
				fmt.Printf("[OS SANDBOX]      PASS (%s / %s): %s\n\n", sb.OS, sb.Tool, sb.Detail)
			}
		}
	} else {
		sb := app.InspectOSSandbox("")
		if !sb.Passed {
			fmt.Fprintf(os.Stderr, "[OS SANDBOX]      FAIL (%s / %s): %s\n\n", sb.OS, sb.Tool, sb.Detail)
			exitCode = 1
		} else {
			fmt.Printf("[OS SANDBOX]      PASS (%s / %s): %s\n\n", sb.OS, sb.Tool, sb.Detail)
		}
	}
	harnesses := []string{"magi", "agy", "claude", "codex", "opencode"}
	fmt.Printf("%-10s %-10s %-20s %s\n", "DELEGATE", "HEALTHY", "MODEL FAMILY", "VERSION / PATH")
	fmt.Println(strings.Repeat("─", 86))
	ctx := context.Background()
	for _, h := range harnesses {
		d := delegate.NewCLIDelegate(delegate.Config{Harness: h})
		res, err := d.Probe(ctx)
		if err != nil || !res.Healthy {
			msg := "not found"
			if err != nil {
				msg = err.Error()
			}
			fmt.Printf("%-10s %-10s %-20s %s\n", h, "no", d.ModelFamily(), msg)
			continue
		}
		fmt.Printf("%-10s %-10s %-20s %s (%s)\n", h, "yes", res.ModelFamily, res.Version, res.BinaryPath)
	}
	return exitCode
}

func cmdArchetypes(args []string) int {
	fs := flag.NewFlagSet("archetypes", flag.ContinueOnError)
	cfgFile := fs.String("config", "", "path to nerv.toml (default $NERV_CONFIG or ./nerv.toml)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, _, err := loadRuntimeConfig(*cfgFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	svc := app.NewService(nil, nil)
	if cfg != nil {
		svc.WithEndpoints(cfg.AllEndpoints()).WithDeploymentTier(cfg.DeploymentTier)
		svc.WithExecutionEngine(nil, nil, engine.BuildDelegates(engine.Options{}, cfg, "", nil))
	}
	routes := svc.TemplateRoutes(zone.Secure)
	for _, spec := range archetype.All() {
		fmt.Printf("%s  %s  기본=%v 선택=%v\n", spec.ID, spec.TitleKO, spec.RequiredCapabilities, spec.OptionalCapabilities)
		matched := false
		for _, r := range routes {
			if r.Template == spec.ID {
				model := r.Model
				if model == "" {
					model = "(default model)"
				}
				fmt.Printf("  %s / %s / %s / %s  %v\n", r.Zone, r.Delegate, r.Endpoint, model, r.Capabilities)
				matched = true
			}
		}
		if !matched {
			fmt.Println("  사용 가능한 실행 구성 없음 (nerv.toml의 harnesses 및 models 설정 확인)")
		}
	}
	return 0
}

func cmdSeat(dataDir string, args []string) int {
	if len(args) > 0 && args[0] == "switch" {
		return cmdSeatSwitch(dataDir, args[1:])
	}
	if len(args) > 0 && (args[0] == "remove" || args[0] == "delete" || args[0] == "retire") {
		return cmdSeatRemove(dataDir, args[1:])
	}
	if len(args) > 0 && args[0] == "dream" {
		return cmdSeatDream(dataDir, args[1:])
	}
	if len(args) > 0 && args[0] == "ask" {
		return cmdSeatAsk(dataDir, args[1:])
	}
	if len(args) == 0 || args[0] != "add" {
		fmt.Fprintln(os.Stderr, "usage: nerv seat [add | switch | remove | dream | ask] ...")
		return 2
	}
	fs := flag.NewFlagSet("seat add", flag.ContinueOnError)
	id := fs.String("id", "", "domain seat ID (e.g. orders-api)")
	arch := fs.String("archetype", "", "execution boundary ID (code-readwrite | code-readonly | external-research)")
	z := fs.String("zone", "", "security zone (defaults to archetype default_zone)")
	folder := fs.String("folder", "", "existing working folder; detect its Git repository automatically")
	startDir := fs.String("start-dir", "", "working directory relative to the seat repository (default .)")
	repoID := fs.String("repo", "", "optional repository ID from [repos.<id>] in nerv.toml")
	del := fs.String("delegate", "", "optional harness filter")
	mod := fs.String("model", "", "optional preferred model identifier")
	reqCapsCSV := fs.String("require", "", "comma-separated additional required capabilities (vision_input,external_publish,image_gen)")
	inst := fs.String("instructions", "", "optional per-agent behavioral instructions")
	epName := fs.String("endpoint", "", "endpoint profile name defined in nerv.toml")
	cfgFile := fs.String("config", "", "path to nerv.toml (default $NERV_CONFIG or ./nerv.toml)")
	ns := fs.String("ns", "", "comma-separated allowed artifact namespaces")
	if err := fs.Parse(args[1:]); err != nil || *id == "" || *arch == "" {
		fmt.Fprintln(os.Stderr, "usage: nerv seat add -id orders-api -archetype code-readwrite [-require vision_input] [-folder ~/projects/orders] [-endpoint local-ollama] [-delegate codex] [-model qwen3-coder:30b] -ns \"services/orders/**\"")
		return 2
	}
	spec, ok := archetype.Lookup(archetype.ID(*arch))
	if !ok {
		fmt.Fprintf(os.Stderr, "nerv seat add: unknown archetype %q\n", *arch)
		return 1
	}
	if strings.TrimSpace(*ns) == "" {
		if spec.DefaultNamespace == "" {
			fmt.Fprintln(os.Stderr, "-ns is required for this template")
			return 2
		}
		*ns = spec.DefaultNamespace
	}
	seatZone := spec.DefaultZone
	if *z != "" {
		seatZone = zone.Zone(*z)
	}
	if spec.Legacy && *del == "" {
		*del = "codex"
	}
	if spec.Legacy && *epName == "" {
		if seatZone == zone.Secure {
			*epName = "local-ollama"
		} else {
			*epName = "public-cloud"
		}
	}
	cfgPath := defaultConfigPath(*cfgFile)
	cfg, err := config.Load(cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv seat add: cannot load %s (%v) — run `nerv init` first\n", cfgPath, err)
		return 1
	}
	if err := cfg.AllowsZone(seatZone); err != nil {
		fmt.Fprintf(os.Stderr, "nerv seat add: %v\n", err)
		return 1
	}
	svc, err := openService(dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv: %v\n", err)
		return 1
	}
	var reqCaps []archetype.Capability
	for _, tok := range splitCSV(*reqCapsCSV) {
		reqCaps = append(reqCaps, archetype.Capability(tok))
	}
	registrationRepos := cfg.Repos
	if *repoID == "" && strings.TrimSpace(*startDir) != "" {
		root, _ := engine.ResolveRepoRoots("", cfg)
		registrationRepos = map[string]string{"default": root}
	}
	svc.WithEndpoints(cfg.AllEndpoints()).WithRepos(registrationRepos).WithDeploymentTier(cfg.DeploymentTier)
	var ep zone.EndpointProfile
	if !spec.Legacy {
		svc.WithExecutionEngine(nil, nil, engine.BuildDelegates(engine.Options{}, cfg, "", nil))
		if strings.TrimSpace(*epName) == "" {
			route, rErr := svc.SelectNativeTemplateRouteWithCapabilities(spec.ID, seatZone, *del, *mod, reqCaps)
			if rErr != nil {
				fmt.Fprintln(os.Stderr, "nerv seat add:", rErr)
				return 1
			}
			*epName, *del, *mod = "", route.Delegate, route.Model
		} else {
			route, rErr := svc.SelectTemplateRouteWithCapabilities(spec.ID, seatZone, *epName, *del, *mod, reqCaps)
			if rErr != nil {
				fmt.Fprintln(os.Stderr, "nerv seat add:", rErr)
				return 1
			}
			*epName, *del, *mod = route.Endpoint, route.Delegate, route.Model
		}
	}
	if strings.TrimSpace(*epName) != "" {
		var rErr error
		ep, rErr = cfg.ResolveEndpoint(*epName)
		if rErr != nil {
			fmt.Fprintf(os.Stderr, "nerv seat add: %v\n", rErr)
			return 1
		}
	}
	cleanRepo := strings.TrimSpace(*repoID)
	if cleanRepo != "" {
		if len(cfg.Repos) == 0 {
			fmt.Fprintf(os.Stderr, "nerv seat add: -repo %q requires [repos.%s] in %s\n", cleanRepo, cleanRepo, cfgPath)
			return 1
		}
		if strings.TrimSpace(cfg.Repos[cleanRepo]) == "" {
			fmt.Fprintf(os.Stderr, "nerv seat add: repo %q is not defined in %s\n", cleanRepo, cfgPath)
			return 1
		}
	}
	if err := archetype.ValidateModelIdentifier(*mod); err != nil {
		fmt.Fprintf(os.Stderr, "nerv seat add: %v\n", err)
		return 1
	}
	seat := archetype.Seat{
		Folder:               *folder,
		StartDir:             *startDir,
		SeatID:               *id,
		ArchetypeID:          spec.ID,
		Zone:                 seatZone,
		RepoID:               cleanRepo,
		EndpointProfile:      ep.Name,
		Delegate:             *del,
		Model:                *mod,
		RequiredCapabilities: reqCaps,
		Instructions:         *inst,
		ToolPresets:          spec.DefaultPresetsForZone(seatZone),
		AllowedNamespaces:    splitCSV(*ns),
	}
	if err := svc.ProvisionSeat(context.Background(), seat, ep); err != nil {
		fmt.Fprintf(os.Stderr, "nerv seat add: %v\n", err)
		return 1
	}
	fmt.Printf("provisioned seat %s (archetype=%s zone=%s repo=%s delegate=%s)\n", seat.SeatID, seat.ArchetypeID, seat.Zone, seat.RepoID, seat.Delegate)
	return 0
}

func cmdSeatRemove(dataDir string, args []string) int {
	fs := flag.NewFlagSet("seat remove", flag.ContinueOnError)
	id := fs.String("id", "", "seat ID to remove")
	z := fs.String("zone", "", "optional seat zone (secure|open)")
	reason := fs.String("reason", "operator removed seat via CLI", "reason for removing seat")
	if err := fs.Parse(args); err != nil || strings.TrimSpace(*id) == "" {
		fmt.Fprintln(os.Stderr, "usage: nerv seat remove -id billing-api [-zone secure|open] [-reason \"...\"]")
		return 2
	}
	svc, err := openService(dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv: %v\n", err)
		return 1
	}
	var seatZone zone.Zone
	if strings.TrimSpace(*z) != "" {
		seatZone = zone.Zone(strings.TrimSpace(*z))
		if !seatZone.Valid() {
			fmt.Fprintf(os.Stderr, "nerv seat remove: invalid zone %q\n", *z)
			return 2
		}
	}
	if err := svc.RetireSeat(context.Background(), *id, seatZone, *reason); err != nil {
		fmt.Fprintf(os.Stderr, "nerv seat remove: %v\n", err)
		return 1
	}
	fmt.Printf("removed seat %s\n", strings.TrimSpace(*id))
	return 0
}

func cmdSeatSwitch(dataDir string, args []string) int {
	fs := flag.NewFlagSet("seat switch", flag.ContinueOnError)
	id := fs.String("id", "", "seat ID to switch")
	z := fs.String("zone", "secure", "seat zone (secure|open)")
	del := fs.String("delegate", "", "new delegate harness (magi|agy|claude|codex|opencode)")
	arch := fs.String("archetype", "", "optional new boundary ID (code-readwrite | code-readonly | external-research)")
	epName := fs.String("endpoint", "", "new endpoint profile from nerv.toml")
	mod := fs.String("model", "", "new model identifier (e.g. claude-opus-5-5)")
	reqCapsFlag := fs.String("require", "\x00__unset__", "optional comma-separated required capabilities (pass \"\" to clear)")
	inst := fs.String("instructions", "\x00__unset__", "optional updated behavioral instructions (pass \"\" to clear)")
	cfgFile := fs.String("config", "", "path to nerv.toml")
	reason := fs.String("reason", "operator failover", "reason for switching")
	if err := fs.Parse(args); err != nil || *id == "" || (*del == "" && *arch == "" && *epName == "" && *mod == "" && *reqCapsFlag == "\x00__unset__" && *inst == "\x00__unset__") {
		fmt.Fprintln(os.Stderr, "usage: nerv seat switch -id billing-api [-archetype code-readwrite] [-require vision_input] [-delegate magi] [-endpoint vpc-bedrock] [-model claude-opus-5-5] [-instructions \"...\"]")
		return 2
	}
	var resolvedEP *zone.EndpointProfile
	var loadedCfg *config.Config
	cfgPath := defaultConfigPath(*cfgFile)
	if *epName != "" {
		cfg, err := config.Load(cfgPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv seat switch: load %s: %v\n", cfgPath, err)
			return 1
		}
		loadedCfg = cfg
		ep, err := cfg.ResolveEndpoint(*epName)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv seat switch: %v\n", err)
			return 1
		}
		resolvedEP = &ep
	} else {
		cfg, _, err := loadRuntimeConfig(*cfgFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv seat switch: load %s: %v\n", cfgPath, err)
			return 1
		}
		loadedCfg = cfg
	}
	svc, err := openService(dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv: %v\n", err)
		return 1
	}
	if loadedCfg != nil {
		svc.WithEndpoints(loadedCfg.AllEndpoints()).WithDeploymentTier(loadedCfg.DeploymentTier)
		svc.WithExecutionEngine(nil, nil, engine.BuildDelegates(engine.Options{}, loadedCfg, "", nil))
	}
	var instPtr *string
	if *inst != "\x00__unset__" {
		v := *inst
		instPtr = &v
	}
	var reqCapsPtr *[]archetype.Capability
	if *reqCapsFlag != "\x00__unset__" {
		parsed := make([]archetype.Capability, 0)
		for _, tok := range splitCSV(*reqCapsFlag) {
			parsed = append(parsed, archetype.Capability(tok))
		}
		reqCapsPtr = &parsed
	}
	if err := svc.SwitchSeatRouting(context.Background(), *id, zone.Zone(*z), app.SeatRoutingUpdate{
		NewArchetypeID:          archetype.ID(strings.TrimSpace(*arch)),
		NewRequiredCapabilities: reqCapsPtr,
		NewDelegate:             *del,
		NewEndpoint:             resolvedEP,
		NewModel:                *mod,
		NewInstructions:         instPtr,
		Reason:                  *reason,
	}); err != nil {
		fmt.Fprintf(os.Stderr, "nerv seat switch: %v\n", err)
		return 1
	}
	fmt.Printf("전환 완료: Seat %s 라우팅 갱신 (delegate=%q endpoint=%q model=%q, Role Dossier 유지)\n", *id, *del, *epName, *mod)
	return 0
}

func cmdSeatDream(dataDir string, args []string) int {
	fs := flag.NewFlagSet("seat dream", flag.ContinueOnError)
	id := fs.String("id", "", "seat ID to consolidate (omit with -all)")
	z := fs.String("zone", "", "optional seat zone (secure|open)")
	all := fs.Bool("all", false, "consolidate all provisioned seats")
	if err := fs.Parse(args); err != nil || (!*all && strings.TrimSpace(*id) == "") {
		fmt.Fprintln(os.Stderr, "usage: nerv seat dream [-id <seat_id> [-zone secure|open] | -all]")
		return 2
	}
	svc, err := openService(dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv: %v\n", err)
		return 1
	}
	sums, err := svc.TriggerDreamConsolidation(context.Background(), strings.TrimSpace(*id), zone.Zone(strings.TrimSpace(*z)), *all)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv seat dream: %v\n", err)
		return 1
	}
	for _, s := range sums {
		fmt.Printf("consolidated seat %s [%s]: dream_revision=%d active_principles=%d archived=%d\n",
			s.SeatID, s.Zone, s.DreamRevision, s.ActivePrinciples, s.ArchivedPrinciples)
	}
	return 0
}

func cmdSeatAsk(dataDir string, args []string) int {
	fs := flag.NewFlagSet("seat ask", flag.ContinueOnError)
	id := fs.String("id", "", "seat ID to consult directly")
	session := fs.String("session", "", "session thread ID (defaults to the seat’s existing session)")
	question := fs.String("q", "", "question or direct message for the seat")
	cfgFile := fs.String("config", "", "path to nerv.toml")
	repoRoot := fs.String("repo", "", "optional repository root override")
	if err := fs.Parse(args); err != nil || strings.TrimSpace(*id) == "" || strings.TrimSpace(*question) == "" {
		fmt.Fprintln(os.Stderr, "usage: nerv seat ask -id <seat_id> [-session default] -q \"...\" [-config nerv.toml] [-repo .]")
		return 2
	}
	svc, err := openExecutionService(dataDir, *cfgFile, *repoRoot)
	if err != nil {
		svc, err = openService(dataDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv seat ask: %v\n", err)
			return 1
		}
	}
	inq, err := svc.AskSeatDirectly(context.Background(), zone.Secure, *id, *session, *question)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv seat ask: %v\n", err)
		return 1
	}
	fmt.Printf("[%s | session=%s | source=%s]\n%s\n", inq.SeatID, inq.SessionID, inq.Source, inq.Answer)
	return 0
}

func cmdAgents(dataDir string, args []string) int {
	svc, err := openService(dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv: %v\n", err)
		return 1
	}
	ctx := context.Background()
	if len(args) > 0 && args[0] == "report" {
		fs := flag.NewFlagSet("agents report", flag.ContinueOnError)
		del := fs.String("delegate", "", "delegate name (magi|agy|claude|codex|opencode)")
		z := fs.String("zone", "secure", "zone (secure|open)")
		state := fs.String("state", "healthy", "state (healthy|degraded|quota_exhausted|rate_limited|auth_expired|unreachable)")
		ep := fs.String("endpoint", "", "optional endpoint profile name")
		mod := fs.String("model", "", "optional model identifier")
		usedUSD := fs.Float64("used-usd", 0, "reported spend in the current quota window")
		limitUSD := fs.Float64("limit-usd", 0, "reported USD limit for the current window")
		usedTokens := fs.Int64("used-tokens", 0, "reported token usage for the current window")
		limitTokens := fs.Int64("limit-tokens", 0, "reported token limit for the current window")
		rem := fs.Float64("remaining", -1, "remaining quota percentage (0..100)")
		resetAt := fs.String("reset", "", "quota reset time (e.g. 15:00 or RFC3339)")
		note := fs.String("note", "", "status/error note")
		if err := fs.Parse(args[1:]); err != nil || *del == "" {
			fmt.Fprintln(os.Stderr, "usage: nerv agents report -delegate codex -zone secure -state quota_exhausted [-endpoint NAME] [-model MODEL] [-remaining 0] [-reset 15:00] [-note \"...\"]")
			return 2
		}
		if err := archetype.ValidateModelIdentifier(*mod); err != nil {
			fmt.Fprintf(os.Stderr, "nerv agents report: %v\n", err)
			return 1
		}
		st := telemetry.DelegateStatus{
			Delegate:    *del,
			ModelFamily: delegate.DefaultModelFamily(*del),
			Model:       strings.TrimSpace(*mod),
			Endpoint:    strings.TrimSpace(*ep),
			Zone:        zone.Zone(*z),
			State:       telemetry.HealthState(*state),
			Quota:       telemetry.QuotaWindow{UsedUSD: *usedUSD, LimitUSD: *limitUSD, UsedTokens: *usedTokens, LimitTokens: *limitTokens, RemainingPct: *rem, ResetAt: *resetAt},
			LastError:   *note,
		}
		if err := svc.RecordDelegateStatus(ctx, st); err != nil {
			fmt.Fprintf(os.Stderr, "nerv agents report: %v\n", err)
			return 1
		}
		fmt.Printf("updated agent %s [%s] -> state=%s (remaining=%.0f%% reset=%s)\n",
			st.Delegate, st.Zone, st.State, st.Quota.RemainingPct, st.Quota.ResetAt)
		return 0
	}

	fleet, err := svc.ListDelegateStatuses(ctx, zone.Secure)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv agents: %v\n", err)
		return 1
	}
	if len(fleet) == 0 {
		fmt.Println("기록된 에이전트 상태 이벤트가 없습니다 (`nerv doctor`로 설치 점검 또는 `nerv agents report`로 쿼터 상태 등록).")
		return 0
	}
	fmt.Printf("%-10s %-8s %-18s %-12s %-14s %s\n", "DELEGATE", "ZONE", "STATE", "QUOTA REM", "RESET AT", "ACTIVE / HINT")
	fmt.Println(strings.Repeat("─", 96))
	for _, ds := range fleet {
		qStr := "—"
		if ds.Quota.RemainingPct >= 0 {
			qStr = fmt.Sprintf("%.0f%%", ds.Quota.RemainingPct)
		}
		rst := ds.Quota.ResetAt
		if rst == "" {
			rst = "—"
		}
		detail := ds.RecoveryHint
		if ds.ActiveTaskID != "" {
			detail = fmt.Sprintf("실행중: %s/%s (%s)", ds.ActiveCaseID, ds.ActiveTaskID, detail)
		}
		fmt.Printf("%-10s %-8s %-18s %-12s %-14s %s\n",
			ds.Delegate, ds.Zone, ds.State, qStr, rst, detail)
	}
	return 0
}

func cmdSeats(dataDir string, args []string) int {
	fs := flag.NewFlagSet("seats", flag.ContinueOnError)
	z := fs.String("zone", "secure", "reader zone view (secure|open)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	svc, err := openService(dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv: %v\n", err)
		return 1
	}
	seats, err := svc.ListSeats(context.Background(), zone.Zone(*z))
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv seats: %v\n", err)
		return 1
	}
	if len(seats) == 0 {
		fmt.Println("no seats provisioned in visible ledgers.")
		return 0
	}
	keys := make([]string, 0, len(seats))
	for k := range seats {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	fmt.Printf("%-18s %-18s %-8s %-10s %-10s %s\n", "SEAT", "ARCHETYPE", "ZONE", "REPO", "DELEGATE", "ALLOWED NAMESPACES")
	fmt.Println(strings.Repeat("─", 96))
	for _, k := range keys {
		st := seats[k]
		rp := st.RepoID
		if rp == "" {
			rp = "—"
		}
		fmt.Printf("%-18s %-18s %-8s %-10s %-10s %s\n", st.SeatID, st.ArchetypeID, st.Zone, rp, st.Delegate, strings.Join(st.AllowedNamespaces, ", "))
	}
	return 0
}

func cmdHub(dataDir string, args []string) int {
	if len(args) > 0 && args[0] == "triage-stale" {
		fs := flag.NewFlagSet("hub triage-stale", flag.ContinueOnError)
		openCases := fs.Bool("open-cases", false, "also open re-verification Cases automatically")
		if err := fs.Parse(args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, "usage: nerv hub triage-stale [-open-cases]")
			return 2
		}
		svc, err := openService(dataDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv: %v\n", err)
			return 1
		}
		issues, err := svc.TriageStaleArtifacts(context.Background(), *openCases)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv hub triage-stale: %v\n", err)
			return 1
		}
		fmt.Printf("triaged stale artifacts: issues_opened_or_linked=%d\n", len(issues))
		return 0
	}
	if len(args) > 0 && args[0] == "publish" {
		fs := flag.NewFlagSet("hub publish", flag.ContinueOnError)
		uri := fs.String("uri", "", "canonical artifact URI (e.g. specs/sample)")
		title := fs.String("title", "", "artifact title")
		content := fs.String("content", "", "artifact body text")
		z := fs.String("zone", "secure", "origin zone (secure|open)")
		seat := fs.String("seat", "local-operator", "producer seat")
		kind := fs.String("kind", "markdown_summary", "artifact kind")
		bootstrap := fs.Bool("bootstrap", false, "explicit operator bootstrap flag required when -seat local-operator marks canonical=true")
		if err := fs.Parse(args[1:]); err != nil || *uri == "" || *title == "" {
			fmt.Fprintln(os.Stderr, "usage: nerv hub publish -uri specs/sample -title \"...\" -content \"...\" [-zone secure] [-seat <seat_id> | -bootstrap]")
			return 2
		}
		targetZone := zone.Zone(*z)
		if !targetZone.Valid() {
			fmt.Fprintf(os.Stderr, "nerv hub publish: invalid zone %q\n", *z)
			return 2
		}
		if targetZone == zone.Open {
			if scan := declass.New().Scan(*content); !scan.Passed {
				fmt.Fprintf(os.Stderr, "nerv hub publish: open-zone scanner blocked payload: %v\n", scan.Findings)
				return 1
			}
		}
		svc, err := openService(dataDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv: %v\n", err)
			return 1
		}
		ctx := context.Background()
		prodArch := "operator"
		canonical := *bootstrap
		receipt := port.GateReceipt{}
		if *seat != "local-operator" {
			seats, sErr := svc.ListSeats(ctx, targetZone)
			if sErr != nil {
				fmt.Fprintf(os.Stderr, "nerv hub publish: %v\n", sErr)
				return 1
			}
			st, exists := seats[*seat]
			if !exists || st.Zone != targetZone {
				fmt.Fprintf(os.Stderr, "nerv hub publish: seat %q is not provisioned in zone %s\n", *seat, targetZone)
				return 1
			}
			if !st.CanPublishArtifact(*uri) {
				fmt.Fprintf(os.Stderr, "nerv hub publish: seat %q is not permitted to publish %q\n", *seat, *uri)
				return 1
			}
			prodArch = string(st.ArchetypeID)
			if !*bootstrap {
				fmt.Fprintln(os.Stderr, "nerv hub publish: canonical agent artifacts must pass ExecutePact Verify Gate (pass -bootstrap for operator-seeded reference files)")
				return 1
			}
		}
		if *bootstrap {
			receipt = port.GateReceipt{
				ReceiptID: port.OperatorBootstrapReceiptID,
			}
		}
		sum := sha256.Sum256([]byte(*content))
		rec := port.ArtifactRecord{
			ArtifactURI:       *uri,
			Version:           0,
			SHA256:            hex.EncodeToString(sum[:]),
			Title:             *title,
			Kind:              *kind,
			Canonical:         canonical,
			ProducerSeat:      *seat,
			ProducerArchetype: prodArch,
			OriginZone:        targetZone,
			ExternalSourced:   targetZone == zone.Open,
			DerivedFrom:       []string{},
			Content:           *content,
			GateReceipt:       receipt,
		}
		if err := svc.Artifacts().Publish(ctx, rec); err != nil {
			fmt.Fprintf(os.Stderr, "nerv hub publish: %v\n", err)
			return 1
		}
		latest, _, _ := svc.Artifacts().Lookup(ctx, zone.Secure, *uri)
		_, _ = svc.PropagateUpstreamArtifactSupersede(ctx, latest)
		fmt.Printf("published %s@v%d (%s, canonical=%v)\n", *uri, latest.Version, *z, canonical)
		return 0
	}
	fs := flag.NewFlagSet("hub", flag.ContinueOnError)
	z := fs.String("zone", "secure", "reader zone view (secure|open)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	svc, err := openService(dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv: %v\n", err)
		return 1
	}
	readerZone := zone.Zone(*z)
	list, err := svc.Artifacts().ListVisible(context.Background(), readerZone)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv hub: %v\n", err)
		return 1
	}
	taintedSet, err := svc.TransitiveTaintedArtifacts(context.Background(), readerZone)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv hub: %v\n", err)
		return 1
	}
	if len(list) == 0 {
		fmt.Printf("no canonical artifacts visible in zone=%s.\n", *z)
		return 0
	}
	fmt.Printf("%-36s %-8s %-8s %-20s %s\n", "ARTIFACT URI", "ZONE", "TAINTED", "PRODUCER SEAT", "PATH / TITLE")
	fmt.Println(strings.Repeat("─", 100))
	for _, rec := range list {
		uri := fmt.Sprintf("%s@v%d", rec.ArtifactURI, rec.Version)
		tainted := taintedSet[uri]
		label := rec.Title
		if rec.Path != "" {
			label = fmt.Sprintf("%s (%s)", rec.Title, rec.Path)
		}
		fmt.Printf("%-36s %-8s %-8v %-20s %s\n", uri, rec.OriginZone, tainted, rec.ProducerSeat, label)
	}
	return 0
}

func cmdPact(dataDir string, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: nerv pact [check | submit | ratify] -file <pact.json> ...")
		return 2
	}
	sub := args[0]
	switch sub {
	case "check":
		fs := flag.NewFlagSet("pact check", flag.ContinueOnError)
		file := fs.String("file", "", "path to Pact JSON file")
		if err := fs.Parse(args[1:]); err != nil || *file == "" {
			fmt.Fprintln(os.Stderr, "usage: nerv pact check -file <pact.json>")
			return 2
		}
		p, err := readPactJSON(*file)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv pact check: %v\n", err)
			return 1
		}
		svc, err := openService(dataDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv: %v\n", err)
			return 1
		}
		ctx := context.Background()
		seats, err := svc.ListSeats(ctx, zone.Secure)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv pact check: %v\n", err)
			return 1
		}
		tainted, _ := svc.TransitiveTaintedArtifacts(ctx, zone.Secure)
		order, err := pact.Validate(p, app.DefaultRunnerAllowlist(), seats, tainted)
		if err != nil {
			fmt.Fprintf(os.Stderr, "INVALID PACT: %v\n", err)
			return 1
		}
		sum, _ := pact.ComputeSHA256(p)
		fmt.Printf("VALID PACT %s (rev=%d sha256=%s)\n  topological order: %s\n", p.PactID, p.Revision, sum, strings.Join(order, " -> "))
		return 0

	case "submit":
		fs := flag.NewFlagSet("pact submit", flag.ContinueOnError)
		file := fs.String("file", "", "path to Pact JSON file")
		decID := fs.String("id", "", "decision ID (defaults to dec_ratify_<pact_id>)")
		if err := fs.Parse(args[1:]); err != nil || *file == "" {
			fmt.Fprintln(os.Stderr, "usage: nerv pact submit -file <pact.json> [-id dec_ratify_01]")
			return 2
		}
		p, err := readPactJSON(*file)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv pact submit: %v\n", err)
			return 1
		}
		svc, err := openService(dataDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv: %v\n", err)
			return 1
		}
		ctx := context.Background()
		seats, err := svc.ListSeats(ctx, zone.Secure)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv pact submit: %v\n", err)
			return 1
		}
		tainted, err := svc.TransitiveTaintedArtifacts(ctx, zone.Secure)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv pact submit: %v\n", err)
			return 1
		}
		if _, err := pact.Validate(p, app.DefaultRunnerAllowlist(), seats, tainted); err != nil {
			fmt.Fprintf(os.Stderr, "nerv pact submit: invalid pact: %v\n", err)
			return 1
		}
		id := strings.TrimSpace(*decID)
		if id == "" {
			id = "dec_ratify_" + p.PactID
		} else if !strings.HasPrefix(id, "dec_") {
			id = "dec_" + id
		}
		if err := svc.RequestPactRatification(ctx, p, id); err != nil {
			fmt.Fprintf(os.Stderr, "nerv pact submit: %v\n", err)
			return 1
		}
		sum, _ := pact.ComputeSHA256(p)
		fmt.Printf("submitted pact %s (sha256=%s) -> queued decision %s on case %s\n", p.PactID, sum, id, p.CaseID)
		return 0

	case "ratify":
		fs := flag.NewFlagSet("pact ratify", flag.ContinueOnError)
		file := fs.String("file", "", "path to Pact JSON file")
		decision := fs.String("decision", "", "resolved pact_ratify decision ID (required for Loop 2 Pacts)")
		by := fs.String("by", "local", "approving operator ID")
		if err := fs.Parse(args[1:]); err != nil || *file == "" {
			fmt.Fprintln(os.Stderr, "usage: nerv pact ratify -file <pact.json> [-decision dec_ratify_01] [-by local]")
			return 2
		}
		p, err := readPactJSON(*file)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv pact ratify: %v\n", err)
			return 1
		}
		svc, err := openService(dataDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv: %v\n", err)
			return 1
		}
		ctx := context.Background()
		var sha string
		if strings.TrimSpace(*decision) != "" {
			sha, err = svc.RatifyPactWithDecision(ctx, p, *by, strings.TrimSpace(*decision))
		} else {
			sha, err = svc.RatifyPact(ctx, p, *by)
		}
		if err != nil {
			if errors.Is(err, app.ErrRatifyDecisionRequired) && strings.TrimSpace(*decision) == "" {
				fmt.Fprintf(os.Stderr, "nerv pact ratify: %v\n  먼저 `nerv pact submit -file %s` 상정 및 `nerv decide` 승인 후 `-decision <dec_id>`로 비준하십시오.\n", err, *file)
				return 1
			}
			fmt.Fprintf(os.Stderr, "nerv pact ratify: %v\n", err)
			return 1
		}
		fmt.Printf("ratified pact %s on case %s (sha256=%s)\n", p.PactID, p.CaseID, sha)
		return 0

	default:
		fmt.Fprintln(os.Stderr, "usage: nerv pact [check | submit | ratify] -file <pact.json> ...")
		return 2
	}
}

func readPactJSON(path string) (pact.Pact, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return pact.Pact{}, err
	}
	var p pact.Pact
	if err := json.Unmarshal(b, &p); err != nil {
		return pact.Pact{}, fmt.Errorf("invalid JSON: %w", err)
	}
	return p, nil
}

func cmdCase(dataDir string, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: nerv case [new | investigate | run | steer | retry-learning] ...")
		return 2
	}
	switch args[0] {
	case "retry-learning":
		if len(args) != 2 {
			fmt.Fprintln(os.Stderr, "usage: nerv case retry-learning CASE-ID")
			return 2
		}
		svc, err := openService(dataDir)
		if err == nil {
			err = svc.RetryCaseLearning(context.Background(), args[1])
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println("learning complete:", args[1])
		return 0

	case "new":
		fs := flag.NewFlagSet("case new", flag.ContinueOnError)
		id := fs.String("id", "", "case identifier (e.g. CASE-01)")
		goal := fs.String("goal", "", "problem statement and target metric")
		extRef := fs.String("ext-ref", "", "optional external tracker reference (e.g. github:org/repo#42)")
		details := fs.String("details", "", "optional multi-line Markdown details, background, and acceptance criteria")
		seat := fs.String("seat", "", "optional provisioned Seat ID to assign immediately")
		z := fs.String("zone", "secure", "security zone (secure|open)")
		mins := fs.Int("minutes", 45, "appetite max minutes")
		cost := fs.Float64("cost", 2.0, "appetite max cost USD")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		svc, err := openService(dataDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv: %v\n", err)
			return 1
		}
		c, err := svc.OpenCaseWithOptions(context.Background(), app.OpenCaseOptions{
			ID:             *id,
			AutoGenerateID: strings.TrimSpace(*id) == "",
			Goal:           *goal,
			Details:        *details,
			AssignedSeat:   *seat,
			ExternalRef:    *extRef,
			Zone:           zone.Zone(*z),
			MaxMinutes:     *mins,
			MaxCostUSD:     *cost,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv case new: %v\n", err)
			return 1
		}
		fmt.Printf("opened %s [%s] state=%s appetite=%dm/$%.2f\n", c.ID, c.Zone, c.State, c.Appetite.MaxMinutes, c.Appetite.MaxCostUSD)
		return 0

	case "investigate":
		fs := flag.NewFlagSet("case investigate", flag.ContinueOnError)
		id := fs.String("id", "", "case identifier (e.g. CASE-01)")
		seat := fs.String("seat", "", "provisioned Seat ID to conduct read-only investigation")
		sessionID := fs.String("session", "", "optional Seat session ID (e.g. default or repro-1)")
		question := fs.String("question", "", "investigation question or hypothesis")
		inputsCSV := fs.String("inputs", "", "optional comma-separated Hub artifact URIs (uri@vN)")
		baseRef := fs.String("base", "", "optional git base ref (default HEAD)")
		evidence := fs.String("evidence", "", "optional reproduction/root-cause evidence ref to mark secured")
		cost := fs.Float64("cost", 0, "optional estimated USD spend")
		repoRoot := fs.String("repo", "", "optional repository root override")
		cfgFile := fs.String("config", "", "path to nerv.toml")
		if err := fs.Parse(args[1:]); err != nil || *id == "" || *seat == "" || strings.TrimSpace(*question) == "" {
			fmt.Fprintln(os.Stderr, "usage: nerv case investigate -id CASE-01 -seat orders-api -question \"...\" [-inputs uri@v1] [-evidence repro_ref] [-repo .] [-config nerv.toml]")
			return 2
		}
		svc, err := openExecutionService(dataDir, *cfgFile, *repoRoot)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv case investigate: %v\n", err)
			return 1
		}
		res, err := svc.InvestigateCase(context.Background(), app.InvestigateRequest{
			CaseID:      *id,
			SeatID:      *seat,
			SessionID:   *sessionID,
			Question:    *question,
			HubInputs:   splitCSV(*inputsCSV),
			BaseRef:     *baseRef,
			EvidenceRef: *evidence,
			CostUSD:     *cost,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv case investigate: %v\n", err)
			return 1
		}
		fmt.Printf("[%s / %s] state=%s recalled_tokens=%d\n%s\n",
			res.CaseID, res.SeatID, res.ResultingHillState, res.RecalledTokens, res.Findings)
		return 0

	case "run":
		fs := flag.NewFlagSet("case run", flag.ContinueOnError)
		id := fs.String("id", "", "case identifier (optional when -file is provided)")
		file := fs.String("file", "", "optional Pact JSON file (loads ratified Pact from case ledger when omitted)")
		branch := fs.String("branch", "main", "target git branch for Integration Cell")
		sessionID := fs.String("session", "", "optional fallback Seat session ID for tasks without session_id")
		verifier := fs.String("verifier", "", "default cross-model verifier delegate (auto-rotates when omitted)")
		verifierMap := fs.String("verifier-map", "", "optional comma-separated task_id=delegate overrides")
		parallel := fs.Int("parallel", 1, "max parallel Work Cells per topological wave")
		allowSameModel := fs.Bool("allow-same-model", false, "explicit single-model verification override for airgapped setups")
		targetMetStr := fs.String("target-met", "", "optional Loop 1 outcome (true|false); false discards cleanly")
		repoRoot := fs.String("repo", "", "optional repository root override")
		cfgFile := fs.String("config", "", "path to nerv.toml")
		if err := fs.Parse(args[1:]); err != nil || (*id == "" && *file == "") {
			fmt.Fprintln(os.Stderr, "usage: nerv case run -id CASE-01 [-file pact.json] [-branch main] [-verifier claude] [-parallel 1] [-repo .] [-config nerv.toml]")
			return 2
		}
		svc, err := openExecutionService(dataDir, *cfgFile, *repoRoot)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv case run: %v\n", err)
			return 1
		}
		ctx := context.Background()
		var p pact.Pact
		var expectedSHA string
		if *file != "" {
			p, err = readPactJSON(*file)
			if err != nil {
				fmt.Fprintf(os.Stderr, "nerv case run: %v\n", err)
				return 1
			}
			if *id != "" && p.CaseID != *id {
				fmt.Fprintf(os.Stderr, "nerv case run: -id %q does not match pact case_id %q\n", *id, p.CaseID)
				return 1
			}
			expectedSHA, err = pact.ComputeSHA256(p)
			if err != nil {
				fmt.Fprintf(os.Stderr, "nerv case run: %v\n", err)
				return 1
			}
		} else {
			p, expectedSHA, err = svc.LoadRatifiedPact(ctx, *id)
			if err != nil {
				fmt.Fprintf(os.Stderr, "nerv case run: %v\n", err)
				return 1
			}
		}

		defVerifier := strings.TrimSpace(*verifier)
		autoRotate := false
		if defVerifier == "" {
			defVerifier = "claude"
			autoRotate = true
		}
		byTask := make(map[string]string)
		for _, pair := range splitCSV(*verifierMap) {
			tid, del, ok := strings.Cut(pair, "=")
			if !ok || strings.TrimSpace(tid) == "" || strings.TrimSpace(del) == "" {
				fmt.Fprintf(os.Stderr, "nerv case run: invalid -verifier-map entry %q (want task_id=delegate)\n", pair)
				return 2
			}
			byTask[strings.TrimSpace(tid)] = strings.TrimSpace(del)
		}
		var loop1Met *bool
		if strings.TrimSpace(*targetMetStr) != "" {
			b, bErr := strconv.ParseBool(strings.TrimSpace(*targetMetStr))
			if bErr != nil {
				fmt.Fprintf(os.Stderr, "nerv case run: invalid -target-met %q (want true or false)\n", *targetMetStr)
				return 2
			}
			loop1Met = &b
		}
		sum, err := svc.ExecutePact(ctx, p, expectedSHA, app.ExecuteOptions{
			TargetBranch:         *branch,
			DefaultSessionID:     *sessionID,
			VerifierByTask:       byTask,
			DefaultVerifier:      defVerifier,
			AllowSameModelVerify: *allowSameModel,
			AutoRotateVerifier:   autoRotate,
			MaxParallelCells:     *parallel,
			Loop1TargetMet:       loop1Met,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv case run: %v\n", err)
			return 1
		}
		fmt.Printf("executed case %s (order=%s discarded=%v merge=%s published=%v)\n",
			sum.CaseID, strings.Join(sum.ExecutionOrder, "->"), sum.Discarded, sum.MergeCommitSHA, sum.PublishedArtifacts)
		return 0

	case "steer":
		fs := flag.NewFlagSet("case steer", flag.ContinueOnError)
		id := fs.String("id", "", "case ID to steer or interrupt")
		seat := fs.String("seat", "", "optional target Seat ID")
		session := fs.String("session", "", "optional steering session thread ID")
		action := fs.String("action", "nudge", "action (nudge|interrupt|interrupt_and_steer)")
		msg := fs.String("msg", "", "steering directive message (optional when -action interrupt)")
		pin := fs.Bool("pin", false, "also pin directive into Seat RoleDossier standing_corrections")
		cfgFile := fs.String("config", "", "path to nerv.toml")
		repoRoot := fs.String("repo", "", "optional repository root override")
		if err := fs.Parse(args[1:]); err != nil || strings.TrimSpace(*id) == "" {
			fmt.Fprintln(os.Stderr, "usage: nerv case steer -id CASE-09 [-seat orders-api] [-action nudge|interrupt|interrupt_and_steer] [-pin] -msg \"...\"")
			return 2
		}
		svc, err := openExecutionService(dataDir, *cfgFile, *repoRoot)
		if err != nil {
			svc, err = openService(dataDir)
			if err != nil {
				fmt.Fprintf(os.Stderr, "nerv case steer: %v\n", err)
				return 1
			}
		}
		res, err := svc.SteerCase(context.Background(), app.SteerCaseRequest{
			CaseID:       *id,
			SeatID:       *seat,
			SessionID:    *session,
			Action:       *action,
			Directive:    *msg,
			PinToDossier: *pin,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv case steer: %v\n", err)
			return 1
		}
		fmt.Printf("[case=%s | action=%s | state=%s | interrupted=%d | pinned=%v]\n%s\n",
			res.Entry.CaseID, res.Entry.Action, res.ResultingState, res.InterruptedCount, res.Entry.PinnedToDossier, res.Entry.AgentAck)
		return 0

	case "outputs":
		fs := flag.NewFlagSet("case outputs", flag.ContinueOnError)
		id := fs.String("id", "", "case ID to inspect recent agent outputs")
		z := fs.String("zone", "secure", "reader zone (secure|open)")
		if err := fs.Parse(args[1:]); err != nil || strings.TrimSpace(*id) == "" {
			fmt.Fprintln(os.Stderr, "usage: nerv case outputs -id CASE-11 [-zone secure|open]")
			return 2
		}
		svc, err := openService(dataDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv case outputs: %v\n", err)
			return 1
		}
		outs, err := svc.ListCaseAgentOutputs(context.Background(), *id, zone.Zone(strings.TrimSpace(*z)))
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv case outputs: %v\n", err)
			return 1
		}
		if len(outs) == 0 {
			fmt.Printf("케이스 %s의 기록된 에이전트 출력이 없습니다.\n", strings.TrimSpace(*id))
			return 0
		}
		for _, o := range outs {
			fmt.Printf("[%s | seat=%s | delegate=%s | mode=%s | status=%s | %s]\n",
				o.CaseID, o.SeatID, o.Delegate, o.Mode, o.Status, o.CreatedAt)
			if o.RequestSummary != "" {
				fmt.Printf("  받은 요청: %s\n", o.RequestSummary)
			}
			fmt.Printf("  최근 출력:\n%s\n\n", o.Excerpt)
		}
		return 0

	default:
		fmt.Fprintln(os.Stderr, "usage: nerv case [new | investigate | run | steer | outputs | retry-learning] ...")
		return 2
	}
}

func cmdFeedback(dataDir string, args []string) int {
	svc, err := openService(dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv: %v\n", err)
		return 1
	}
	if len(args) == 0 || args[0] == "list" {
		list, err := svc.ListFeedback(context.Background(), zone.Secure)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv feedback: %v\n", err)
			return 1
		}
		if len(list) == 0 {
			fmt.Println("수집된 피드백이 없습니다. `nerv feedback add`로 등록하십시오.")
			return 0
		}
		fmt.Printf("%-16s %-16s %-8s %-8s %-10s %s\n", "ID", "CHANNEL", "ZONE", "TAINTED", "ISSUE", "SUMMARY")
		fmt.Println(strings.Repeat("─", 92))
		for _, fb := range list {
			iss := fb.LinkedIssueID
			if iss == "" {
				iss = "—"
			}
			fmt.Printf("%-16s %-16s %-8s %-8v %-10s %s\n",
				fb.FeedbackID, fb.Channel, fb.OriginZone, fb.IsTainted(), iss, fb.Summary)
		}
		return 0
	}
	if args[0] != "add" {
		fmt.Fprintln(os.Stderr, "usage: nerv feedback add -id fb_01 -channel customer_portal|qa_testing|canary_slo -summary \"...\" [-issue ISS-01]")
		return 2
	}
	fs := flag.NewFlagSet("feedback add", flag.ContinueOnError)
	id := fs.String("id", "", "feedback ID (e.g. fb_01)")
	ch := fs.String("channel", "customer_portal", "channel (customer_portal|support_ticket|app_review|qa_testing|canary_slo|postmortem)")
	rep := fs.String("from", "user", "reporter identifier")
	sum := fs.String("summary", "", "feedback summary")
	iss := fs.String("issue", "", "optional linked issue ID")
	if err := fs.Parse(args[1:]); err != nil || *id == "" || *sum == "" {
		fmt.Fprintln(os.Stderr, "usage: nerv feedback add -id fb_01 -channel customer_portal|qa_testing|canary_slo -summary \"...\" [-issue ISS-01]")
		return 2
	}
	fb := delivery.Feedback{
		FeedbackID:    *id,
		Channel:       delivery.FeedbackChannel(*ch),
		Reporter:      *rep,
		Summary:       *sum,
		LinkedIssueID: *iss,
	}
	if err := svc.RecordFeedback(context.Background(), fb); err != nil {
		fmt.Fprintf(os.Stderr, "nerv feedback add: %v\n", err)
		return 1
	}
	fmt.Printf("recorded feedback %s (channel=%s tainted=%v)\n", fb.FeedbackID, fb.Channel, fb.IsTainted())
	return 0
}

func cmdIssue(dataDir string, args []string) int {
	svc, err := openService(dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv: %v\n", err)
		return 1
	}
	if len(args) == 0 || args[0] == "list" {
		issues, err := svc.ListIssues(context.Background(), zone.Secure)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv issue: %v\n", err)
			return 1
		}
		if len(issues) == 0 {
			fmt.Println("등록된 이슈가 없습니다. `nerv issue new`로 생성하십시오.")
			return 0
		}
		keys := make([]string, 0, len(issues))
		for k := range issues {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		fmt.Printf("%-10s %-10s %-12s %-10s %-14s %s\n", "ISSUE", "SEVERITY", "STATUS", "CASE", "RELEASE", "TITLE")
		fmt.Println(strings.Repeat("─", 92))
		for _, k := range keys {
			iss := issues[k]
			cRef, rRef := iss.ActiveCaseID, iss.TargetReleaseID
			if cRef == "" {
				cRef = "—"
			}
			if rRef == "" {
				rRef = "—"
			}
			fmt.Printf("%-10s %-10s %-12s %-10s %-14s %s\n",
				iss.IssueID, iss.Severity, iss.Status, cRef, rRef, iss.Title)
		}
		return 0
	}
	switch args[0] {
	case "assign":
		fs := flag.NewFlagSet("issue assign", flag.ContinueOnError)
		issuesCSV := fs.String("issues", "", "comma-separated issue IDs (e.g. ISS-01,ISS-02)")
		caseID := fs.String("case", "", "target active Case ID")
		if err := fs.Parse(args[1:]); err != nil || strings.TrimSpace(*issuesCSV) == "" || strings.TrimSpace(*caseID) == "" {
			fmt.Fprintln(os.Stderr, "usage: nerv issue assign -issues ISS-01,ISS-02 -case CASE-01")
			return 2
		}
		updated, err := svc.AssignIssuesToCase(context.Background(), splitCSV(*issuesCSV), *caseID)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv issue assign: %v\n", err)
			return 1
		}
		fmt.Printf("assigned %d issue(s) onto case %s\n", len(updated), strings.TrimSpace(*caseID))
		return 0

	case "bundle":
		fs := flag.NewFlagSet("issue bundle", flag.ContinueOnError)
		issuesCSV := fs.String("issues", "", "comma-separated issue IDs to bundle (e.g. ISS-01,ISS-02)")
		caseID := fs.String("case", "", "new Case ID (e.g. CASE-10)")
		goal := fs.String("goal", "", "goal for the bundled Case")
		z := fs.String("zone", "secure", "case security zone (secure|open)")
		mins := fs.Int("minutes", 45, "appetite max minutes")
		cost := fs.Float64("cost", 2.0, "appetite max cost USD")
		if err := fs.Parse(args[1:]); err != nil || strings.TrimSpace(*issuesCSV) == "" || strings.TrimSpace(*caseID) == "" || strings.TrimSpace(*goal) == "" {
			fmt.Fprintln(os.Stderr, "usage: nerv issue bundle -issues ISS-01,ISS-02 -case CASE-10 -goal \"...\" [-zone secure] [-minutes 45] [-cost 2.0]")
			return 2
		}
		c, updated, err := svc.BundleIssuesIntoNewCase(context.Background(), splitCSV(*issuesCSV), *caseID, *goal, zone.Zone(*z), *mins, *cost)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv issue bundle: %v\n", err)
			return 1
		}
		fmt.Printf("bundled %d issue(s) into new case %s [%s] (%s)\n", len(updated), c.ID, c.Zone, c.State)
		return 0

	case "close":
		fs := flag.NewFlagSet("issue close", flag.ContinueOnError)
		id := fs.String("id", "", "issue ID to close")
		seat := fs.String("seat", "", "optional Seat ID to draft/attribute closing comment")
		resolution := fs.String("resolution", "not_needed", "resolution (not_needed|duplicate|completed)")
		comment := fs.String("comment", "", "optional closing comment (auto-drafted by seat when omitted)")
		pushExt := fs.Bool("push-external", false, "also post comment and close issue on linked external tracker")
		conn := fs.String("connector", "", "optional explicit connector name")
		cfgFile := fs.String("config", "", "path to nerv.toml")
		repoRoot := fs.String("repo", "", "optional repository root override")
		if err := fs.Parse(args[1:]); err != nil || strings.TrimSpace(*id) == "" {
			fmt.Fprintln(os.Stderr, "usage: nerv issue close -id ISS-01 [-seat orders-api] [-resolution not_needed|duplicate|completed] [-comment \"...\"] [-push-external] [-connector github-main]")
			return 2
		}
		runSvc := svc
		if strings.TrimSpace(*seat) != "" && strings.TrimSpace(*comment) == "" {
			if execSvc, eErr := openExecutionService(dataDir, *cfgFile, *repoRoot); eErr == nil {
				runSvc = execSvc
			}
		}
		res, err := runSvc.CloseIssueWithAgentComment(context.Background(), app.CloseIssueRequest{
			IssueID:      *id,
			SeatID:       *seat,
			Resolution:   *resolution,
			Comment:      *comment,
			PushExternal: *pushExt,
			Connector:    *conn,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv issue close: %v\n", err)
			return 1
		}
		fmt.Printf("closed issue %s -> status=%s resolution=%s pushed_external=%v\n  %s\n",
			res.Issue.IssueID, res.Issue.Status, res.Issue.ResolutionKind, res.PushedExternal, res.Comment)
		return 0

	case "propose":
		fs := flag.NewFlagSet("issue propose", flag.ContinueOnError)
		issuesCSV := fs.String("issues", "", "optional comma-separated issue IDs (proposes all unlinked open issues when omitted)")
		if err := fs.Parse(args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, "usage: nerv issue propose [-issues ISS-01,ISS-02]")
			return 2
		}
		if strings.TrimSpace(*issuesCSV) != "" {
			c, dec, err := svc.ProposeCaseForIssues(context.Background(), splitCSV(*issuesCSV))
			if err != nil {
				fmt.Fprintf(os.Stderr, "nerv issue propose: %v\n", err)
				return 1
			}
			fmt.Printf("proposed case %s [%s] in decision inbox (%s)\n", c.ID, c.Zone, dec.DecisionID)
			return 0
		}
		caseIDs, err := svc.ProposeCasesForUnlinkedIssues(context.Background())
		if err != nil && len(caseIDs) == 0 {
			fmt.Fprintf(os.Stderr, "nerv issue propose: %v\n", err)
			return 1
		}
		if len(caseIDs) == 0 {
			fmt.Println("케이스를 제안할 미연결 활성 이슈가 없습니다.")
			return 0
		}
		fmt.Printf("proposed %d case(s) in decision inbox: %s\n", len(caseIDs), strings.Join(caseIDs, ", "))
		return 0
	}
	if args[0] != "new" {
		fmt.Fprintln(os.Stderr, "usage: nerv issue [list | new | assign | bundle | propose | close] ...")
		return 2
	}
	fs := flag.NewFlagSet("issue new", flag.ContinueOnError)
	id := fs.String("id", "", "issue ID (e.g. ISS-01)")
	title := fs.String("title", "", "issue title")
	sev := fs.String("severity", "high", "severity (critical|high|medium|low)")
	kind := fs.String("kind", "bug", "kind (bug|regression|perf|security|feature|stale_artifact)")
	z := fs.String("zone", "secure", "zone (secure|open)")
	caseID := fs.String("case", "", "linked Case ID")
	relID := fs.String("release", "", "target Release ID")
	extRef := fs.String("ext-ref", "", "optional external tracker reference (e.g. github:org/repo#42 or jira:ORD-42)")
	prRefs := fs.String("pr-refs", "", "optional comma-separated external PR references")
	status := fs.String("status", "open", "initial status (open|triaged|in_case|verified|scheduled)")
	if err := fs.Parse(args[1:]); err != nil || *id == "" || *title == "" {
		fmt.Fprintln(os.Stderr, "usage: nerv issue new -id ISS-01 -title \"...\" [-severity high] [-kind bug] [-case CASE-01] [-release REL-01] [-ext-ref github:org/repo#42]")
		return 2
	}
	iss := delivery.Issue{
		IssueID:         *id,
		Title:           *title,
		Kind:            *kind,
		Severity:        delivery.Severity(*sev),
		Status:          delivery.IssueStatus(*status),
		Zone:            zone.Zone(*z),
		ActiveCaseID:    *caseID,
		ExternalRef:     strings.TrimSpace(*extRef),
		ExternalPRRefs:  splitCSV(*prRefs),
		TargetReleaseID: *relID,
	}
	if err := svc.OpenIssue(context.Background(), iss); err != nil {
		fmt.Fprintf(os.Stderr, "nerv issue new: %v\n", err)
		return 1
	}
	fmt.Printf("opened issue %s [%s/%s] -> %s\n", iss.IssueID, iss.Severity, iss.Status, iss.Title)
	return 0
}

func cmdRelease(dataDir string, args []string) int {
	svc, err := openService(dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv: %v\n", err)
		return 1
	}
	ctx := context.Background()
	if len(args) == 0 || args[0] == "list" {
		rels, err := svc.ListReleases(ctx, zone.Secure)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv release: %v\n", err)
			return 1
		}
		issues, _ := svc.ListIssues(ctx, zone.Secure)
		resolved, _ := svc.AllResolvedDecisions(ctx)
		if len(rels) == 0 {
			fmt.Println("등록된 릴리즈 일정이 없습니다. `nerv release plan`으로 생성하십시오.")
			return 0
		}
		keys := make([]string, 0, len(rels))
		for k := range rels {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		fmt.Printf("%-16s %-10s %-16s %-12s %-10s %s\n", "RELEASE ID", "VERSION", "STATE", "RELEASE DATE", "TESTS", "TITLE")
		fmt.Println(strings.Repeat("─", 96))
		for _, k := range keys {
			r := rels[k]
			rep := r.CheckReadiness(issues, resolved)
			fmt.Printf("%-16s %-10s %-16s %-12s %d/%-8d %s\n",
				r.ReleaseID, r.Version, r.State, r.ReleaseDate, rep.MilestonesPassed, rep.MilestonesTotal, r.Title)
		}
		return 0
	}

	switch args[0] {
	case "plan":
		fs := flag.NewFlagSet("release plan", flag.ContinueOnError)
		target := fs.String("target", "", "deployment target ID")
		milestones := fs.String("milestones", "", "comma-separated manual milestone IDs")
		id := fs.String("id", "", "release ID (e.g. REL-2026.12.01)")
		ver := fs.String("version", "", "semantic version (e.g. v1.4.0)")
		title := fs.String("title", "", "release title")
		freeze := fs.String("freeze", "2026-12-01", "code freeze date")
		relDate := fs.String("date", "2026-12-03", "target release date")
		rollback := fs.String("rollback", "", "rollback git tag or commit (defaults to target policy)")
		candSHA := fs.String("sha", "", "candidate git commit SHA for deployment")
		ciConn := fs.String("connector", "", "CI connector name in nerv.toml (e.g. github)")
		reqWFs := fs.String("workflows", "", "comma-separated required CI workflow names")
		gitopsConn := fs.String("gitops-connector", "", "Argo CD GitOps connector name in nerv.toml")
		gitopsApp := fs.String("gitops-app", "", "Argo CD application name")
		canaryConn := fs.String("canary-connector", "", "Prometheus canary connector name in nerv.toml")
		canaryWin := fs.String("canary-window", "", "Prometheus canary observation window (e.g. 15m)")
		issuesCSV := fs.String("issues", "", "comma-separated Issue IDs")
		casesCSV := fs.String("cases", "", "comma-separated Case IDs")
		envName := fs.String("env", "", "target deployment environment (defaults to the target profile)")
		depCase := fs.String("deploy-case", "", "Case ID governing production deploy approval")
		depDec := fs.String("deploy-decision", "", "deploy_approve decision ID (defaults to dec_deploy_<id> when -deploy-case is set)")
		if err := fs.Parse(args[1:]); err != nil || *id == "" || *ver == "" || *title == "" {
			fmt.Fprintln(os.Stderr, "usage: nerv release plan -id REL-01 -version v1.4.0 -title \"...\" -freeze YYYY-MM-DD -date YYYY-MM-DD -rollback v1.3.0 [-sha <commit_sha>] [-connector github] [-workflows ci.yml,e2e.yml] [-gitops-app orders-prod] [-issues ISS-1] [-deploy-case CASE-01]")
			return 2
		}
		effectiveDepDec := strings.TrimSpace(*depDec)
		if strings.TrimSpace(*depCase) != "" && effectiveDepDec == "" {
			effectiveDepDec = "dec_deploy_" + *id
		}
		rel := delivery.Release{
			ReleaseID:     *id,
			Version:       *ver,
			Title:         *title,
			Zone:          zone.Secure,
			FreezeDate:    *freeze,
			ReleaseDate:   *relDate,
			IncludedCases: splitCSV(*casesCSV),
			IncludedIssue: splitCSV(*issuesCSV),
			Deployment: delivery.DeploymentPlan{
				Environment:       delivery.DeployEnvironment(*envName),
				PlannedWindow:     *relDate,
				CandidateSHA:      strings.TrimSpace(*candSHA),
				Connector:         strings.TrimSpace(*ciConn),
				RequiredWorkflows: splitCSV(*reqWFs),
				GitOpsConnector:   strings.TrimSpace(*gitopsConn),
				GitOpsApp:         strings.TrimSpace(*gitopsApp),
				CanaryConnector:   strings.TrimSpace(*canaryConn),
				CanaryWindow:      strings.TrimSpace(*canaryWin),
				RollbackRef:       *rollback,
				DeployCaseID:      strings.TrimSpace(*depCase),
				DeployDecisionID:  effectiveDepDec,
			},
		}
		for _, m := range splitCSV(*milestones) {
			rel.TestSchedule = append(rel.TestSchedule, delivery.TestMilestone{MilestoneID: m, Title: m, Status: delivery.MilestonePending, PlannedDate: *relDate})
		}
		if *target != "" {
			if err := svc.ResolveReleaseDefaultsFromProject(ctx, *target, &rel, *freeze, *relDate); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
		} else {
			if rel.Deployment.Environment == "" {
				rel.Deployment.Environment = delivery.EnvProduction
			}
			if rel.Deployment.RollbackRef == "" {
				rel.Deployment.RollbackRef = "HEAD~1"
			}
			rel.Deployment.Strategy = delivery.StrategyCanary
		}
		artURI, err := svc.PlanRelease(ctx, rel)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv release plan: %v\n", err)
			return 1
		}
		if *target != "" {
			if err := svc.StartReleaseTests(ctx, rel.ReleaseID, false); err != nil {
				fmt.Fprintln(os.Stderr, "release saved; could not start tests:", err)
				return 1
			}
		}
		fmt.Printf("planned release %s (%s) -> deliverable published to Hub: %s\n", rel.ReleaseID, rel.Version, artURI)
		return 0

	case "test":
		fs := flag.NewFlagSet("release test", flag.ContinueOnError)
		id := fs.String("id", "", "release ID")
		ms := fs.String("milestone", "", "configured milestone ID")
		st := fs.String("status", "passed", "status (pending|running|passed|failed|waived)")
		art := fs.String("artifact", "", "evidence artifact URI")
		waiveDec := fs.String("waive-decision", "", "resolved approve_waive decision ID (required for waived)")
		if err := fs.Parse(args[1:]); err != nil || *id == "" || *ms == "" {
			fmt.Fprintln(os.Stderr, "usage: nerv release test -id REL-01 -milestone staging_e2e -status passed [-artifact qa/e2e@v1] [-waive-decision dec_...]")
			return 2
		}
		_, uri, err := svc.UpdateReleaseMilestone(ctx, *id, *ms, delivery.MilestoneStatus(*st), *art, *waiveDec, "local")
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv release test: %v\n", err)
			return 1
		}
		fmt.Printf("updated %s milestone %s=%s -> refreshed deliverable %s\n", *id, *ms, *st, uri)
		return 0

	case "render":
		fs := flag.NewFlagSet("release render", flag.ContinueOnError)
		id := fs.String("id", "", "release ID")
		out := fs.String("out", "", "output Markdown file path")
		if err := fs.Parse(args[1:]); err != nil || *id == "" || *out == "" {
			fmt.Fprintln(os.Stderr, "usage: nerv release render -id REL-01 -out deliverables/REL-01.md")
			return 2
		}
		rep, err := svc.ExportReleaseDeliverable(ctx, *id, *out)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv release render: %v\n", err)
			return 1
		}
		fmt.Printf("wrote release deliverable to %s (ready=%v, gates=%d/%d, blockers=%d)\n",
			*out, rep.Ready, rep.MilestonesPassed, rep.MilestonesTotal, len(rep.Blockers))
		return 0

	case "request-deploy":
		fs := flag.NewFlagSet("release request-deploy", flag.ContinueOnError)
		id := fs.String("id", "", "release ID")
		caseID := fs.String("case", "", "governing Case ID")
		sha := fs.String("sha", "", "candidate git commit SHA to pin on approval card")
		decID := fs.String("decision", "", "decision ID (defaults to dec_deploy_<id>)")
		if err := fs.Parse(args[1:]); err != nil || *id == "" || *caseID == "" {
			fmt.Fprintln(os.Stderr, "usage: nerv release request-deploy -id REL-01 -case CASE-01 [-sha <commit_sha>] [-decision dec_deploy_REL-01]")
			return 2
		}
		dID := strings.TrimSpace(*decID)
		if dID == "" {
			var err error
			dID, err = svc.NextDeployDecisionID(ctx, *id)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
		}
		if err := svc.RequestDeployApprovalWithCandidate(ctx, *caseID, dID, *id, strings.TrimSpace(*sha)); err != nil {
			fmt.Fprintf(os.Stderr, "nerv release request-deploy: %v\n", err)
			return 1
		}
		fmt.Printf("queued deploy_approve decision %s for release %s on case %s\n", dID, *id, *caseID)
		return 0

	case "request-waive":
		fs := flag.NewFlagSet("release request-waive", flag.ContinueOnError)
		id := fs.String("id", "", "release ID")
		ms := fs.String("milestone", "", "milestone ID")
		caseID := fs.String("case", "", "governing Case ID")
		reason := fs.String("reason", "", "waiver justification")
		decID := fs.String("decision", "", "decision ID (defaults to dec_waive_<id>_<milestone>)")
		if err := fs.Parse(args[1:]); err != nil || *id == "" || *ms == "" || *caseID == "" || strings.TrimSpace(*reason) == "" {
			fmt.Fprintln(os.Stderr, "usage: nerv release request-waive -id REL-01 -milestone staging_e2e -case CASE-01 -reason \"...\" [-decision dec_waive_...]")
			return 2
		}
		dID := strings.TrimSpace(*decID)
		if dID == "" {
			dID = fmt.Sprintf("dec_waive_%s_%s", *id, *ms)
		}
		if err := svc.RequestMilestoneWaive(ctx, *caseID, dID, *id, *ms, *reason); err != nil {
			fmt.Fprintf(os.Stderr, "nerv release request-waive: %v\n", err)
			return 1
		}
		fmt.Printf("queued milestone_waive decision %s for %s:%s on case %s\n", dID, *id, *ms, *caseID)
		return 0

	case "deploy":
		fs := flag.NewFlagSet("release deploy", flag.ContinueOnError)
		id := fs.String("id", "", "release ID")
		sha := fs.String("sha", "", "optional candidate git commit SHA")
		if err := fs.Parse(args[1:]); err != nil || *id == "" {
			fmt.Fprintln(os.Stderr, "usage: nerv release deploy -id REL-01 [-sha <commit_sha>]")
			return 2
		}
		rel, err := svc.DeployRelease(ctx, *id, strings.TrimSpace(*sha))
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv release deploy: %v\n", err)
			return 1
		}
		fmt.Printf("release %s (%s) -> state=%s\n", rel.ReleaseID, rel.Version, rel.State)
		return 0

	case "rollback":
		fs := flag.NewFlagSet("release rollback", flag.ContinueOnError)
		id := fs.String("id", "", "release ID")
		reason := fs.String("reason", "operator emergency rollback", "rollback reason")
		if err := fs.Parse(args[1:]); err != nil || *id == "" {
			fmt.Fprintln(os.Stderr, "usage: nerv release rollback -id REL-01 [-reason \"...\"]")
			return 2
		}
		rel, err := svc.RollbackRelease(ctx, *id, *reason)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv release rollback: %v\n", err)
			return 1
		}
		fmt.Printf("release %s (%s) -> state=%s (rollback_ref=%s)\n",
			rel.ReleaseID, rel.Version, rel.State, rel.Deployment.RollbackRef)
		return 0

	case "ci":
		fs := flag.NewFlagSet("release ci", flag.ContinueOnError)
		id := fs.String("id", "", "release ID")
		z := fs.String("zone", "secure", "reader zone (secure|open)")
		if err := fs.Parse(args[1:]); err != nil || strings.TrimSpace(*id) == "" {
			fmt.Fprintln(os.Stderr, "usage: nerv release ci -id REL-2026.12.01 [-zone secure|open]")
			return 2
		}
		rep, err := svc.InspectReleaseCI(ctx, *id, zone.Zone(strings.TrimSpace(*z)))
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv release ci: %v\n", err)
			return 1
		}
		if rep == nil {
			fmt.Printf("릴리즈 %s: 후보 SHA 또는 CI 커넥터가 아직 지정되지 않았습니다.\n", *id)
			return 0
		}
		fmt.Printf("[RELEASE CI | %s | sha=%s | status=%s]\n", *id, rep.CandidateSHA, rep.OverallStatus)
		if rep.Error != "" {
			fmt.Printf("  note: %s\n", rep.Error)
		}
		for _, chk := range rep.Checks {
			fmt.Printf("  - %-24s status=%-10s completed=%-22s url=%s\n", chk.Workflow, chk.Status, chk.CompletedAt, chk.RunURL)
		}
		return 0

	case "gitops":
		fs := flag.NewFlagSet("release gitops", flag.ContinueOnError)
		id := fs.String("id", "", "release ID")
		z := fs.String("zone", "secure", "reader zone (secure|open)")
		if err := fs.Parse(args[1:]); err != nil || strings.TrimSpace(*id) == "" {
			fmt.Fprintln(os.Stderr, "usage: nerv release gitops -id REL-2026.12.01 [-zone secure|open]")
			return 2
		}
		rep, err := svc.InspectReleaseGitOps(ctx, *id, zone.Zone(strings.TrimSpace(*z)))
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv release gitops: %v\n", err)
			return 1
		}
		if rep == nil {
			fmt.Printf("릴리즈 %s: 연결된 Argo CD GitOps 앱이 설정되지 않았습니다.\n", *id)
			return 0
		}
		fmt.Printf("[RELEASE GITOPS | %s | app=%s | sync=%s | health=%s | rev_match=%v]\n",
			*id, rep.Application, rep.SyncStatus, rep.HealthStatus, rep.RevisionMatch)
		return 0

	case "canary":
		fs := flag.NewFlagSet("release canary", flag.ContinueOnError)
		id := fs.String("id", "", "release ID")
		z := fs.String("zone", "secure", "reader zone (secure|open)")
		if err := fs.Parse(args[1:]); err != nil || strings.TrimSpace(*id) == "" {
			fmt.Fprintln(os.Stderr, "usage: nerv release canary -id REL-2026.12.01 [-zone secure|open]")
			return 2
		}
		rep, err := svc.InspectReleaseCanary(ctx, *id, zone.Zone(strings.TrimSpace(*z)))
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv release canary: %v\n", err)
			return 1
		}
		if rep == nil {
			fmt.Printf("릴리즈 %s: 카나리 배포 실측 대상이 아직 없습니다.\n", *id)
			return 0
		}
		fmt.Printf("[RELEASE CANARY | %s | window=%s | state=%s]\n", *id, rep.Window, rep.State)
		for _, m := range rep.Metrics {
			fmt.Printf("  - %-16s before=%.4g after=%.4g threshold=%.4g (%s) breached=%v\n",
				m.Key, m.Baseline, m.Current, m.Threshold, m.Unit, m.Breached)
		}
		return 0

	case "publish-doc":
		fs := flag.NewFlagSet("release publish-doc", flag.ContinueOnError)
		id := fs.String("id", "", "release ID")
		prov := fs.String("provider", "obsidian", "document provider (obsidian|confluence)")
		vault := fs.String("vault", "", "configured vault name or local vault directory")
		conf := fs.String("confluence", "", "configured Confluence connector name")
		if err := fs.Parse(args[1:]); err != nil || strings.TrimSpace(*id) == "" {
			fmt.Fprintln(os.Stderr, "usage: nerv release publish-doc -id REL-2026.12.01 [-provider obsidian -vault team-notes | -provider confluence -confluence wiki]")
			return 2
		}
		target := *vault
		pName := *prov
		if strings.TrimSpace(*conf) != "" {
			pName = "confluence"
			target = *conf
		}
		rec, err := svc.PublishReleaseNotes(ctx, *id, pName, target, true)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv release publish-doc: %v\n", err)
			return 1
		}
		fmt.Printf("published release notes (%s -> %s) id=%s sha256=%s\n", rec.EntityID, rec.Provider, rec.DocID, rec.SHA256[:12])
		return 0

	default:
		fmt.Fprintln(os.Stderr, "usage: nerv release [list | plan | test | request-deploy | request-waive | deploy | rollback | ci | gitops | canary | publish-doc | render]")
		return 2
	}
}

func cmdUsage(dataDir string, args []string) int {
	fs := flag.NewFlagSet("usage", flag.ContinueOnError)
	z := fs.String("zone", "secure", "reader zone view (secure|open)")
	asJSON := fs.Bool("json", false, "output JSON UsageProjection")
	if err := fs.Parse(args); err != nil {
		fmt.Fprintln(os.Stderr, "usage: nerv usage [-zone secure|open] [-json]")
		return 2
	}
	svc, err := openService(dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv: %v\n", err)
		return 1
	}
	proj, err := svc.ComputeUsageProjection(context.Background(), zone.Zone(strings.TrimSpace(*z)))
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv usage: %v\n", err)
		return 1
	}
	if *asJSON {
		b, _ := json.MarshalIndent(proj, "", "  ")
		fmt.Println(string(b))
		return 0
	}
	fmt.Printf("[USAGE & GOVERNANCE TELEMETRY | zone=%s]\n", proj.Zone)
	fmt.Printf("  총 토큰: %d (재시도 낭비: %d) | 첫 시도 관문 통과율: %.1f%% | 누적 비용: $%.2f\n",
		proj.TotalTokens, proj.TotalRetryWasteTokens, proj.FirstPassGateRate*100, proj.TotalSpentCostUSD)
	fmt.Printf("  승인 품질: 해소=%d건 | 고위험 초단기(<3s)=%d건 | 권장안 수용률=%.1f%% | 사후 장애율=%.1f%% | 고무도장 경보=%v\n",
		proj.ApprovalQuality.TotalResolved, proj.ApprovalQuality.HighRiskFastApprovals,
		proj.ApprovalQuality.RecommendationAcceptRate*100, proj.ApprovalQuality.PostApprovalIncidentRate*100,
		proj.ApprovalQuality.RubberStampWarning)
	if len(proj.BySeat) > 0 {
		fmt.Println(strings.Repeat("─", 86))
		fmt.Printf("%-20s %-8s %-10s %-12s %-10s %s\n", "AGENT SEAT", "ZONE", "TOKENS", "RETRY WASTE", "RUNS", "FIRST-PASS RATE")
		for _, r := range proj.BySeat {
			fmt.Printf("%-20s %-8s %-10d %-12d %-10d %.1f%% (%d/%d)\n",
				r.SeatID, r.Zone, r.TokensUsed, r.RetryWasteTokens, r.RunsTotal, r.FirstPassGateRate*100, r.FirstPassGates, r.GatesTotal)
		}
	}
	return 0
}

func cmdSync(dataDir string, args []string) int {
	svc, err := openService(dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv: %v\n", err)
		return 1
	}
	ctx := context.Background()
	if len(args) == 0 || args[0] == "list" {
		fs := flag.NewFlagSet("sync list", flag.ContinueOnError)
		z := fs.String("zone", "secure", "reader zone view (secure|open)")
		var rest []string
		if len(args) > 0 {
			rest = args[1:]
		}
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		conns, err := svc.ListConnectors(zone.Zone(*z))
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv sync list: %v\n", err)
			return 1
		}
		if len(conns) == 0 {
			fmt.Println("등록된 외부 연동 커넥터가 없습니다 (`nerv.toml`의 `[integrations.<name>]`에서 설정하십시오).")
			return 0
		}
		fmt.Printf("%-16s %-10s %-8s %s\n", "CONNECTOR", "PROVIDER", "ZONE", "TARGET")
		fmt.Println(strings.Repeat("─", 72))
		for _, c := range conns {
			fmt.Printf("%-16s %-10s %-8s %s\n", c.Name, c.Provider, c.Zone, c.Target)
		}
		return 0
	}

	switch args[0] {
	case "pull":
		fs := flag.NewFlagSet("sync pull", flag.ContinueOnError)
		name := fs.String("connector", "github", "configured integration name in nerv.toml")
		if err := fs.Parse(args[1:]); err != nil || strings.TrimSpace(*name) == "" {
			fmt.Fprintln(os.Stderr, "usage: nerv sync pull -connector github")
			return 2
		}
		sum, err := svc.PullExternalConnector(ctx, *name)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv sync pull: %v\n", err)
			return 1
		}
		fmt.Printf("synced %s [%s]: opened=%d updated=%d prs_linked=%d issues=%v\n",
			sum.Connector, sum.Zone, sum.IssuesOpened, sum.IssuesUpdated, sum.PRsLinked, sum.SyncedIssueID)
		return 0

	case "push":
		fs := flag.NewFlagSet("sync push", flag.ContinueOnError)
		name := fs.String("connector", "github", "configured integration name in nerv.toml")
		issueID := fs.String("issue", "", "NERV Issue ID to push status for")
		caseID := fs.String("case", "", "NERV Case ID to push status for")
		if err := fs.Parse(args[1:]); err != nil || strings.TrimSpace(*name) == "" || (*issueID == "" && *caseID == "") {
			fmt.Fprintln(os.Stderr, "usage: nerv sync push -connector github [-issue ISS-01 | -case CASE-01]")
			return 2
		}
		if err := svc.PushExternalGovernanceStatus(ctx, *name, *issueID, *caseID); err != nil {
			fmt.Fprintf(os.Stderr, "nerv sync push: %v\n", err)
			return 1
		}
		target := *caseID
		if target == "" {
			target = *issueID
		}
		fmt.Printf("pushed governance status for %s via connector %s\n", target, *name)
		return 0

	case "ci", "workflows":
		fs := flag.NewFlagSet("sync ci", flag.ContinueOnError)
		name := fs.String("connector", "", "optional connector name (inspects all CI connectors when omitted)")
		sha := fs.String("sha", "", "optional commit SHA (inspects latest workflow commit when omitted)")
		z := fs.String("zone", "secure", "reader zone (secure|open)")
		if err := fs.Parse(args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, "usage: nerv sync ci [-connector github-magi] [-sha <commit_sha>] [-zone secure|open]")
			return 2
		}
		rz := zone.Zone(strings.TrimSpace(*z))
		var reps []delivery.ReleaseCIReport
		hadQueryFailure := false
		if strings.TrimSpace(*name) != "" {
			rep, cErr := svc.InspectConnectorCI(ctx, *name, *sha, rz)
			if cErr != nil {
				fmt.Fprintf(os.Stderr, "nerv sync ci: %v\n", cErr)
				return 1
			}
			if rep != nil {
				reps = append(reps, *rep)
				if strings.TrimSpace(rep.Error) != "" {
					hadQueryFailure = true
				}
			}
		} else {
			conns, cErr := svc.ListConnectors(rz)
			if cErr != nil {
				fmt.Fprintf(os.Stderr, "nerv sync ci: %v\n", cErr)
				return 1
			}
			for _, cn := range conns {
				rep, iErr := svc.InspectConnectorCI(ctx, cn.Name, *sha, rz)
				if iErr != nil {
					if errors.Is(iErr, app.ErrConnectorNotCISupported) {
						continue
					}
					fmt.Fprintf(os.Stderr, "nerv sync ci (%s): %v\n", cn.Name, iErr)
					hadQueryFailure = true
					continue
				}
				if rep != nil {
					reps = append(reps, *rep)
					if strings.TrimSpace(rep.Error) != "" {
						hadQueryFailure = true
					}
				}
			}
		}
		if len(reps) == 0 {
			if hadQueryFailure {
				return 1
			}
			fmt.Println("조회 가능한 GitHub/GitLab CI 커넥터가 없습니다.")
			return 0
		}
		for _, rep := range reps {
			shortSHA := rep.CandidateSHA
			if len(shortSHA) > 7 {
				shortSHA = shortSHA[:7]
			}
			if shortSHA == "" {
				shortSHA = "-"
			}
			provUpper := strings.ToUpper(strings.TrimSpace(rep.Provider))
			if provUpper == "" {
				provUpper = "CI"
			}
			fmt.Printf("[%s WORKFLOWS | %s (%s) | sha=%s | overall=%s]\n",
				provUpper, rep.Connector, rep.Repo, shortSHA, rep.OverallStatus)
			if rep.Error != "" {
				fmt.Printf("  ! %s\n", rep.Error)
			}
			for _, chk := range rep.Checks {
				urlPart := ""
				if chk.RunURL != "" {
					urlPart = " -> " + chk.RunURL
				}
				fmt.Printf("  - %-26s status=%-10s conclusion=%-10s%s\n",
					chk.Workflow, chk.Status, chk.Conclusion, urlPart)
			}
		}
		if hadQueryFailure {
			return 1
		}
		return 0

	default:
		fmt.Fprintln(os.Stderr, "usage: nerv sync [list | pull | push | ci] ...")
		return 2
	}
}

func cmdDoc(dataDir string, args []string) int {
	svc, err := openService(dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv: %v\n", err)
		return 1
	}
	ctx := context.Background()
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: nerv doc [attach | list | export-retro] ...")
		return 2
	}
	switch args[0] {
	case "attach":
		fs := flag.NewFlagSet("doc attach", flag.ContinueOnError)
		caseID := fs.String("case", "", "target Case ID")
		decID := fs.String("decision", "", "optional Decision ID (dec_*)")
		vault := fs.String("vault", "", "configured vault name or local vault directory")
		file := fs.String("file", "", "relative Markdown path inside vault (.md)")
		conf := fs.String("confluence", "", "configured Confluence connector name")
		page := fs.String("page", "", "Confluence page ID or same-origin URL")
		if err := fs.Parse(args[1:]); err != nil || strings.TrimSpace(*caseID) == "" {
			fmt.Fprintln(os.Stderr, "usage: nerv doc attach -case CASE-01 [-decision dec_01] [-vault notes -file adr/01.md | -confluence wiki -page 983041]")
			return 2
		}
		var ref delivery.DocReference
		if strings.TrimSpace(*conf) != "" || strings.TrimSpace(*page) != "" {
			connName := strings.TrimSpace(*conf)
			if connName == "" {
				connName = "confluence"
			}
			ref, err = svc.AttachConfluenceDoc(ctx, *caseID, *decID, connName, *page)
		} else {
			ref, err = svc.AttachVaultDocCLI(ctx, *caseID, *decID, *vault, *file)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv doc attach: %v\n", err)
			return 1
		}
		fmt.Printf("attached reference_only doc %s (%s:%s) -> case=%s version=%s sha256=%s\n",
			ref.RefID, ref.Provider, ref.DocID, ref.CaseID, ref.ReviewedVersion, ref.ReviewedSHA256[:12])
		return 0

	case "list":
		fs := flag.NewFlagSet("doc list", flag.ContinueOnError)
		caseID := fs.String("case", "", "target Case ID")
		z := fs.String("zone", "secure", "reader zone (secure|open)")
		if err := fs.Parse(args[1:]); err != nil || strings.TrimSpace(*caseID) == "" {
			fmt.Fprintln(os.Stderr, "usage: nerv doc list -case CASE-01 [-zone secure|open]")
			return 2
		}
		refs, err := svc.ListCaseDocReferences(ctx, *caseID, zone.Zone(strings.TrimSpace(*z)), true)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv doc list: %v\n", err)
			return 1
		}
		for _, r := range refs {
			drift := "고정 일치"
			if r.Drifted {
				drift = "변경 감지 (" + r.DriftNotice + ")"
			}
			fmt.Printf("%-18s %-12s %-24s ver=%-12s [%s]\n", r.RefID, r.Provider, r.DocID, r.ReviewedVersion, drift)
		}
		return 0

	case "export-retro":
		fs := flag.NewFlagSet("doc export-retro", flag.ContinueOnError)
		caseID := fs.String("case", "", "closed/verified Case ID")
		vault := fs.String("vault", "", "configured vault name or local vault directory")
		conf := fs.String("confluence", "", "configured Confluence connector name")
		if err := fs.Parse(args[1:]); err != nil || strings.TrimSpace(*caseID) == "" {
			fmt.Fprintln(os.Stderr, "usage: nerv doc export-retro -case CASE-01 [-vault notes | -confluence wiki]")
			return 2
		}
		var rec delivery.RetroExportReceipt
		if strings.TrimSpace(*conf) != "" {
			rec, err = svc.PublishCaseReportToConfluence(ctx, *caseID, *conf)
		} else {
			rec, err = svc.ExportCaseRetrospectiveCLI(ctx, *caseID, *vault)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv doc export-retro: %v\n", err)
			return 1
		}
		loc := rec.RelPath
		if loc == "" {
			loc = rec.URL
		}
		fmt.Printf("exported retrospective draft (%s) -> %s (sha256=%s preserved_existing=%v)\n", rec.CaseID, loc, rec.SHA256[:12], rec.PreservedExisting)
		return 0

	default:
		fmt.Fprintln(os.Stderr, "usage: nerv doc [attach | list | export-retro] ...")
		return 2
	}
}

func cmdDeclass(dataDir string, args []string) int {
	fs := flag.NewFlagSet("declass", flag.ContinueOnError)
	caseID := fs.String("case", "", "case ID")
	id := fs.String("id", "", "decision ID (dec_*)")
	src := fs.String("src", "", "source secure artifact URI")
	summary := fs.String("summary", "", "redacted outbound summary text")
	if err := fs.Parse(args); err != nil || *caseID == "" || *id == "" || *src == "" || *summary == "" {
		fmt.Fprintln(os.Stderr, "usage: nerv declass -case CASE-01 -id dec_20261128_002 -src specs/x@v1 -summary \"...\"")
		return 2
	}
	svc, err := openService(dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv: %v\n", err)
		return 1
	}
	rec, err := svc.RequestDeclassification(context.Background(), *caseID, *id, *src, *summary)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv declass: %v\n", err)
		return 1
	}
	if !rec.Passed {
		fmt.Fprintf(os.Stderr, "REJECTED by scanner: %s\n", strings.Join(rec.Findings, "; "))
		return 1
	}
	fmt.Printf("scanner passed (%d rules) -> queued decision %s in Decision Inbox\n", len(rec.CheckedRules), *id)
	return 0
}

// cmdDecide supports human-friendly 1-based shortcuts guarded by a 6-hex inbox snapshot token
// (`nerv decide 1 1 <snap> [evtok_...]` — preventing TOCTOU misfires and enforcing server-issued
// one-time evidence tokens on RiskHigh approvals!) as well as `nerv decide inspect` and explicit IDs.
func cmdDecide(dataDir string, args []string) int {
	svc, err := openService(dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv: %v\n", err)
		return 1
	}
	ctx := context.Background()

	if len(args) > 0 && args[0] == "inspect" {
		return cmdDecideInspect(ctx, svc, args[1:])
	}

	// Ergonomic positional shortcut: `nerv decide <#index> <option_number|defer|abort_case> <snap_token> [evtok_...]`
	if len(args) >= 2 && !strings.HasPrefix(args[0], "-") {
		idxStr := strings.TrimPrefix(args[0], "#")
		if idx, err := strconv.Atoi(idxStr); err == nil && idx >= 1 {
			_, inbox, dErr := svc.OrderedInbox(ctx)
			if dErr != nil {
				fmt.Fprintf(os.Stderr, "nerv decide: %v\n", dErr)
				return 1
			}
			if idx > len(inbox) {
				fmt.Fprintf(os.Stderr, "nerv decide: 수신함 순번 #%d 없음 (현재 대기 %d건)\n", idx, len(inbox))
				return 1
			}
			currSnap := app.InboxSnapshotToken(inbox)
			target := inbox[idx-1]
			if len(args) < 3 || args[2] != currSnap {
				fmt.Fprintf(os.Stderr, "확인 필요 (수신함 변동 방지): 대상 안건은 [#%d / %s / %s] %q 입니다.\n  확정하려면 스냅샷 토큰을 포함해 실행하십시오: nerv decide %d %s %s\n",
					idx, target.CaseID, target.DecisionID, target.Headline, idx, args[1], currSnap)
				return 1
			}
			pick := resolveOptionPick(target, args[1])
			var evTok string
			if len(args) >= 4 {
				evTok = args[3]
			}
			if err := svc.ResolveDecisionVerified(ctx, target.CaseID, target.DecisionID, pick, evTok, "cli"); err != nil {
				if errors.Is(err, app.ErrEvidenceTokenRequired) {
					fmt.Fprintf(os.Stderr, "nerv decide: 고위험 결정 승인 전 검증 근거 열람 토큰이 필요합니다.\n  먼저 실행하십시오: nerv decide inspect %d\n", idx)
					return 1
				}
				fmt.Fprintf(os.Stderr, "nerv decide: %v\n", err)
				return 1
			}
			fmt.Printf("결정 완료 [#%d / %s] %s -> %q\n", idx, target.CaseID, target.DecisionID, pick)
			return 0
		}
	}

	fs := flag.NewFlagSet("decide", flag.ContinueOnError)
	caseID := fs.String("case", "", "case ID")
	id := fs.String("id", "", "decision ID (dec_*)")
	opt := fs.String("pick", "", "option ID, 1-based option number, or system action (defer|abort_case)")
	evToken := fs.String("evidence-token", "", "one-time evidence inspection token (required for high-risk approvals)")
	if err := fs.Parse(args); err != nil || *caseID == "" || *id == "" || *opt == "" {
		fmt.Fprintln(os.Stderr, "usage: nerv decide inspect <#순번 | -case ID -id dec_01>  OR  nerv decide <#순번> <선택번호> <스냅샷토큰> [evtok_...]  OR  nerv decide -case CASE-01 -id dec_01 -pick OPT [-evidence-token evtok_...]")
		return 2
	}
	c, err := svc.LoadCase(ctx, *caseID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv decide: %v\n", err)
		return 1
	}
	pick := *opt
	if target, exists := c.Decisions[*id]; exists {
		pick = resolveOptionPick(target, *opt)
	}
	if err := svc.ResolveDecisionVerified(ctx, *caseID, *id, pick, *evToken, "cli"); err != nil {
		if errors.Is(err, app.ErrEvidenceTokenRequired) {
			fmt.Fprintf(os.Stderr, "nerv decide: 고위험 결정 승인 전 검증 근거 열람 토큰이 필요합니다.\n  먼저 실행하십시오: nerv decide inspect -case %s -id %s\n", *caseID, *id)
			return 1
		}
		fmt.Fprintf(os.Stderr, "nerv decide: %v\n", err)
		return 1
	}
	fmt.Printf("resolved %s on %s with %q\n", *id, *caseID, pick)
	return 0
}

func cmdDecideInspect(ctx context.Context, svc *app.Service, args []string) int {
	if len(args) == 1 && !strings.HasPrefix(args[0], "-") {
		idxStr := strings.TrimPrefix(args[0], "#")
		idx, err := strconv.Atoi(idxStr)
		if err != nil || idx < 1 {
			fmt.Fprintln(os.Stderr, "usage: nerv decide inspect <#순번>  OR  nerv decide inspect -case CASE-01 -id dec_01")
			return 2
		}
		_, inbox, dErr := svc.OrderedInbox(ctx)
		if dErr != nil {
			fmt.Fprintf(os.Stderr, "nerv decide inspect: %v\n", dErr)
			return 1
		}
		if idx > len(inbox) {
			fmt.Fprintf(os.Stderr, "nerv decide inspect: 수신함 순번 #%d 없음 (현재 대기 %d건)\n", idx, len(inbox))
			return 1
		}
		target := inbox[idx-1]
		rec, iErr := svc.InspectDecisionEvidence(ctx, target.CaseID, target.DecisionID, "cli")
		if iErr != nil {
			fmt.Fprintf(os.Stderr, "nerv decide inspect: %v\n", iErr)
			return 1
		}
		printEvidenceReceipt(rec)
		snap := app.InboxSnapshotToken(inbox)
		fmt.Printf("\n승인 실행 예시: nerv decide %d 1 %s %s\n", idx, snap, rec.EvidenceToken)
		return 0
	}

	fs := flag.NewFlagSet("decide inspect", flag.ContinueOnError)
	caseID := fs.String("case", "", "case ID")
	id := fs.String("id", "", "decision ID (dec_*)")
	if err := fs.Parse(args); err != nil || *caseID == "" || *id == "" {
		fmt.Fprintln(os.Stderr, "usage: nerv decide inspect <#순번>  OR  nerv decide inspect -case CASE-01 -id dec_01")
		return 2
	}
	rec, err := svc.InspectDecisionEvidence(ctx, *caseID, *id, "cli")
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv decide inspect: %v\n", err)
		return 1
	}
	printEvidenceReceipt(rec)
	fmt.Printf("\n승인 실행 예시: nerv decide -case %s -id %s -pick <OPT> -evidence-token %s\n", *caseID, *id, rec.EvidenceToken)
	return 0
}

func printEvidenceReceipt(rec app.EvidenceInspectionReceipt) {
	fmt.Printf("[근거 열람 완료 / 일회용 토큰 발급] %s / %s (위험등급=%s)\n", rec.CaseID, rec.DecisionID, rec.RiskTier)
	if rec.TargetSHA256 != "" {
		fmt.Printf("  - 검토 대상 SHA-256: %s\n", rec.TargetSHA256)
	}
	for _, ev := range rec.TriedAndEvidence {
		fmt.Printf("  - 검증 근거: %s\n", ev)
	}
	if rec.Declassify != nil {
		fmt.Printf("  - 반출 원본 (%s): %s\n", rec.Declassify.SourceURI, rec.Declassify.SourceSHA256)
		fmt.Printf("  - 공개본 (%s): %s\n", rec.Declassify.TargetPublicURI, rec.Declassify.PublicPayloadSHA256)
		fmt.Printf("  - 공개본 전문:\n%s\n", rec.Declassify.PublicPayload)
	}
	fmt.Printf("  - 일회용 열람 토큰: %s\n", rec.EvidenceToken)
}

func resolveOptionPick(d caseflow.DecisionItem, raw string) string {
	if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= len(d.Options) {
		return d.Options[n-1].OptionID
	}
	return raw
}

func cmdStatus(dataDir string) int {
	svc, err := openService(dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv: %v\n", err)
		return 1
	}
	ctx := context.Background()
	rows, inbox, err := svc.OrderedInbox(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv status: %v\n", err)
		return 1
	}
	issues, _ := svc.ListIssues(ctx, zone.Secure)
	rels, _ := svc.ListReleases(ctx, zone.Secure)
	fleet, _ := svc.ListDelegateStatuses(ctx, zone.Secure)

	atRisk := 0
	for _, r := range rows {
		if r.Forecast.HillPosition == caseflow.AtRisk {
			atRisk++
		}
	}
	unhealthyAgents := 0
	for _, a := range fleet {
		if !a.State.CanAcceptNewWork() {
			unhealthyAgents++
		}
	}

	fmt.Printf("nerv 상황판   ● 결정 대기 %d건 | 에이전트 경보 %d건 | 케이스 %d건(정체 %d) | 이슈 %d건 | 릴리즈 %d건\n",
		len(inbox), unhealthyAgents, len(rows), atRisk, len(issues), len(rels))
	if len(fleet) > 0 {
		var chips []string
		for _, a := range fleet {
			chip := fmt.Sprintf("%s(%s):%s", a.Delegate, a.Zone, a.State)
			if a.Quota.RemainingPct >= 0 {
				chip += fmt.Sprintf(" %.0f%%", a.Quota.RemainingPct)
			}
			if a.Quota.ResetAt != "" {
				chip += fmt.Sprintf("↻%s", a.Quota.ResetAt)
			}
			chips = append(chips, "["+chip+"]")
		}
		fmt.Printf("에이전트 맥박: %s   (교체: `nerv seat switch -id <Seat> -delegate <Agent>`)\n", strings.Join(chips, " "))
	}
	snapToken := app.InboxSnapshotToken(inbox)
	fmt.Println(strings.Repeat("═", 94))
	fmt.Printf("[1. 내가 결정해야 할 일 (Decision Inbox) — %d건 | 스냅샷 %s]   (빠른 결정: `nerv decide 1 1 %s`)\n", len(inbox), snapToken, snapToken)
	fmt.Println(strings.Repeat("─", 94))
	if len(inbox) == 0 {
		fmt.Println("  대기 중인 결정 안건이 없습니다.")
	}
	for i, d := range inbox {
		fmt.Printf("#%d [%s] %s - %s (id=%s)\n", i+1, d.Kind, d.CaseID, d.Headline, d.DecisionID)
		for _, ev := range d.TriedAndEvidence {
			fmt.Printf("   - 근거: %s\n", ev)
		}
		var opts []string
		for idx, o := range d.Options {
			opts = append(opts, fmt.Sprintf("[%d] %s (%s)", idx+1, o.Label, o.OptionID))
		}
		fmt.Printf("   - 선택: %s  | 공통: [defer] [abort_case]\n", strings.Join(opts, "  "))
	}

	fmt.Println()
	fmt.Println("[2. 진행 중인 케이스 (Active Cases)]")
	fmt.Println(strings.Repeat("─", 94))
	if len(rows) == 0 {
		fmt.Println("  등록된 케이스가 없습니다. `nerv case new`로 시작하십시오.")
	} else {
		fmt.Printf("%-10s %-6s %-22s %-6s %-26s %s\n", "ID", "ZONE", "HILL", "GATES", "BUDGET / ETA", "GOAL")
		for _, r := range rows {
			gates := "—"
			if r.Forecast.GatesTotal > 0 {
				gates = fmt.Sprintf("%d/%d", r.Forecast.GatesPassed, r.Forecast.GatesTotal)
			}
			etaStr := fmt.Sprintf("예산 %d/%dm ($%.2f/$%.2f)",
				r.Case.Appetite.SpentMinutes, r.Case.Appetite.MaxMinutes,
				r.Case.Appetite.SpentCostUSD, r.Case.Appetite.MaxCostUSD,
			)
			if r.Forecast.ETA.Stage == forecast.StageEmpiricalDownhill && r.Forecast.ETA.P50Minutes != nil {
				etaStr = fmt.Sprintf("ETA %dm~%dm (P50~85)", *r.Forecast.ETA.P50Minutes, *r.Forecast.ETA.P85Minutes)
			}
			fmt.Printf("%-10s %-6s %-22s %-6s %-26s %s\n",
				r.Case.ID, r.Case.Zone, r.Case.State, gates, etaStr, r.Case.Goal)
		}
	}

	if len(rels) > 0 {
		fmt.Println()
		fmt.Println("[3. 예정된 릴리즈, 배포 및 테스트 일정 (Release Train)]")
		fmt.Println(strings.Repeat("─", 94))
		keys := make([]string, 0, len(rels))
		for k := range rels {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		resolved, _ := svc.AllResolvedDecisions(ctx)
		for _, k := range keys {
			rel := rels[k]
			rep := rel.CheckReadiness(issues, resolved)
			readyStr := "점검중"
			if rep.Ready {
				readyStr = "배포가능"
			}
			fmt.Printf("  %s (%s) | %s | 목표일 %s | 테스트관문 %d/%d [%s]\n",
				rel.ReleaseID, rel.Version, rel.Title, rel.ReleaseDate,
				rep.MilestonesPassed, rep.MilestonesTotal, readyStr)
		}
	}
	return 0
}

func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// cmdInternalNetBridge runs inside `bwrap --unshare-net` on Linux, binding `127.0.0.1:<port>` on the
// isolated container loopback interface, relaying accepted streams exclusivamente to the bind-mounted
// host Unix socket (`-unix`), and executing the wrapped child CLI process.
func cmdInternalNetBridge(args []string) int {
	fs := flag.NewFlagSet("__netbridge", flag.ContinueOnError)
	port := fs.String("port", "", "loopback port inside isolated netns")
	unixSock := fs.String("unix", "", "bind-mounted host egress unix socket")
	if err := fs.Parse(args); err != nil || *port == "" || *unixSock == "" {
		return 2
	}
	rest := fs.Args()
	if len(rest) > 0 && rest[0] == "--" {
		rest = rest[1:]
	}
	if len(rest) == 0 {
		return 2
	}

	ln, err := net.Listen("tcp", "127.0.0.1:"+*port)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv __netbridge: listen: %v\n", err)
		return 1
	}
	defer ln.Close()

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(tcpConn net.Conn) {
				defer tcpConn.Close()
				uConn, err := net.Dial("unix", *unixSock)
				if err != nil {
					return
				}
				defer uConn.Close()
				done := make(chan struct{}, 2)
				go func() { _, _ = io.Copy(uConn, tcpConn); done <- struct{}{} }()
				go func() { _, _ = io.Copy(tcpConn, uConn); done <- struct{}{} }()
				<-done
			}(c)
		}
	}()

	cmd := exec.Command(rest[0], rest[1:]...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode()
		}
		return 1
	}
	return 0
}

func printUsage() {
	fmt.Println(`NERV — 관리자 중심 문제 해결, 산출물 및 릴리즈 거버넌스 런타임

빠른 조작 (일상 감독):
  nerv status                                    결정 수신함, 에이전트 맥박, 케이스, 릴리즈 통합 상황판
  nerv decide 1 1                                수신함 #1번 안건을 1번 권장 선택지로 즉시 승인
  nerv agents [report ...]                       에이전트 런타임 가용성, 쿼터 소진 및 리셋 시각 조회/갱신
  nerv seat switch -id SEAT -delegate AGENT      쿼터 소진 시 에이전트 지식을 유지한 채 대체 런타임으로 전환
  nerv seat ask -id SEAT [-session S] -q "..."   대기 중인 담당 에이전트에 멀티세션 질문 보내기
  nerv feedback [list | add ...]                 외부 고객(open) 및 내부 QA/관측(secure) 피드백 수렴
  nerv issue [list | new | assign | bundle | close] 이슈 등록, 선택한 이슈로 케이스 만들기/연결 및 에이전트 댓글 종결
  nerv release [list | plan | test | render ...] 릴리즈, 배포, 테스트 일정 관리 및 문서 발행

구성 및 거버넌스:
  nerv init                                      현재 작업공간에 .nerv 원장 및 기본 nerv.toml 생성
  nerv doctor                                    배포 등급, OS 샌드박스 및 5대 에이전트 런타임 점검
  nerv templates                                 실행 경계 3모드 및 런타임 후보 조회 (별칭: archetypes)
	nerv seat add -id ID -archetype ARCH -ns NS    담당 에이전트 등록
	nerv seat dream [-id SEAT | -all]              에이전트 지식(Role Dossier) 정리
	nerv seats [-zone secure|open]                 가시 구역 내 등록된 담당 에이전트 목록 조회
	nerv hub [-zone secure|open | publish | triage-stale] 산출물 저장소 조회, 부트스트랩 및 Stale 점검
	nerv pact [check | submit | ratify] -file PACT 실행 계획(Pact) 검증, 승인 요청 및 승인
	nerv case [new | investigate | run | steer | retry-learning] 케이스 생성, 조사, 추가 지시 보내기/실행 중단 및 격리 작업공간 실행
	nerv release [list | plan | test | request-waive | request-deploy | deploy | rollback | ci | gitops | canary | publish-doc | render] 릴리즈 및 배포 관문, 관측 및 노트 발행
	nerv doc [attach | list | export-retro]        옵시디언/컨플루언스 문서 버전 고정 첨부 및 결과 보고서 발행
	nerv sync [list | ci | pull | push]            외부 트래커(GitHub, GitLab, Jira 업무 항목, Linear 등) 동기화 및 CI 조회
	nerv usage [-zone secure|open] [-json]         담당 에이전트, 런타임, 케이스별 토큰, 재시도 낭비 및 승인 품질 집계
	nerv declass -case ID -id dec_01 -src URI ...  보안 구역 산출물 스캔 및 반출 승인 요청`)
}
