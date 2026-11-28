package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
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

func main() {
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
	case "archetypes":
		return cmdArchetypes()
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
	case "declass":
		return cmdDeclass(dataDir, args[1:])
	case "decide":
		return cmdDecide(dataDir, args[1:])
	case "-h", "--help", "help":
		printUsage()
		return 0
	default:
		fmt.Fprintf(os.Stderr, "nerv: 알 수 없는 명령어 %q (`nerv help`로 사용법을 확인하십시오)\n\n", args[0])
		printUsage()
		return 2
	}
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

func openService(dataDir string) (*app.Service, error) {
	st, err := jsonl.New(dataDir)
	if err != nil {
		return nil, err
	}
	svc := app.NewService(st, declass.New())
	cfgPath := defaultConfigPath("")
	if _, statErr := os.Stat(cfgPath); statErr == nil {
		cfg, cErr := config.Load(cfgPath)
		if cErr != nil {
			if errors.Is(cErr, config.ErrDeploymentTierViolation) {
				return nil, cErr
			}
		} else {
			svc.WithEndpoints(cfg.AllEndpoints()).WithDeploymentTier(cfg.DeploymentTier)
		}
	}
	return svc, nil
}

func cmdInit(dataDir string) int {
	if _, err := jsonl.New(dataDir); err != nil {
		fmt.Fprintf(os.Stderr, "nerv init: %v\n", err)
		return 1
	}
	cfgPath := "nerv.toml"
	if _, err := os.Stat(cfgPath); os.IsNotExist(err) {
		defaultCfg := `# NERV operator configuration
[endpoints.local-ollama]
zone = "secure"
base_url = "http://127.0.0.1:11434/v1"
approved_for_secure = true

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
	abs, _ := filepath.Abs(dataDir)
	fmt.Printf("initialized NERV ledger at %s and config %s\n", abs, cfgPath)
	return 0
}

func cmdDoctor(dataDir string) int {
	exitCode := 0
	cfgPath := defaultConfigPath("")
	if _, statErr := os.Stat(cfgPath); statErr == nil {
		cfg, err := config.Load(cfgPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[DEPLOYMENT TIER] FAIL (%s): %v\n", cfgPath, err)
			exitCode = 1
		} else {
			tier, violations, vErr := cfg.ValidateDeploymentTier()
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
				fmt.Printf("[DEPLOYMENT TIER] PASS (%s): %s (%s, endpoints=%d)\n\n", cfgPath, tier, mode, len(cfg.Endpoints))
			}
		}
	}
	harnesses := []string{"magi", "agy", "claude", "codex"}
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

func cmdArchetypes() int {
	fmt.Printf("%-20s %-8s %-24s %-30s %s\n", "ARCHETYPE", "ZONE", "PLAYBOOK", "TOOL PRESETS", "NAMESPACES")
	fmt.Println(strings.Repeat("─", 104))
	for _, a := range archetype.All() {
		presets := make([]string, 0, len(a.DefaultToolPresets))
		for _, p := range a.DefaultToolPresets {
			presets = append(presets, string(p))
		}
		fmt.Printf("%-20s %-8s %-24s %-30s %s\n",
			a.ID, a.DefaultZone, a.DefaultPlaybookID,
			strings.Join(presets, ","),
			strings.Join(a.NamespacePrefixes, ", "))
	}
	return 0
}

func cmdSeat(dataDir string, args []string) int {
	if len(args) > 0 && args[0] == "switch" {
		return cmdSeatSwitch(dataDir, args[1:])
	}
	if len(args) == 0 || args[0] != "add" {
		fmt.Fprintln(os.Stderr, "usage: nerv seat [add | switch] ...")
		return 2
	}
	fs := flag.NewFlagSet("seat add", flag.ContinueOnError)
	id := fs.String("id", "", "domain seat ID (e.g. orders-api)")
	arch := fs.String("archetype", "", "archetype ID (e.g. backend-dev)")
	z := fs.String("zone", "", "security zone (defaults to archetype default_zone)")
	del := fs.String("delegate", "codex", "preferred delegate harness")
	epName := fs.String("endpoint", "", "endpoint profile name defined in nerv.toml")
	cfgFile := fs.String("config", "", "path to nerv.toml (default $NERV_CONFIG or ./nerv.toml)")
	ns := fs.String("ns", "", "comma-separated allowed artifact namespaces")
	if err := fs.Parse(args[1:]); err != nil || *id == "" || *arch == "" || *ns == "" {
		fmt.Fprintln(os.Stderr, "usage: nerv seat add -id orders-api -archetype backend-dev [-endpoint local-ollama] [-delegate codex] -ns \"services/orders/**\"")
		return 2
	}
	spec, ok := archetype.Lookup(archetype.ID(*arch))
	if !ok {
		fmt.Fprintf(os.Stderr, "nerv seat add: unknown archetype %q\n", *arch)
		return 1
	}
	seatZone := spec.DefaultZone
	if *z != "" {
		seatZone = zone.Zone(*z)
	}
	if *epName == "" {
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
	ep, err := cfg.ResolveEndpoint(*epName)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv seat add: %v\n", err)
		return 1
	}
	seat := archetype.Seat{
		SeatID:            *id,
		ArchetypeID:       spec.ID,
		Zone:              seatZone,
		EndpointProfile:   ep.Name,
		Delegate:          *del,
		ToolPresets:       spec.DefaultToolPresets,
		AllowedNamespaces: splitCSV(*ns),
	}
	svc, err := openService(dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv: %v\n", err)
		return 1
	}
	svc.WithEndpoints(cfg.AllEndpoints()).WithDeploymentTier(cfg.DeploymentTier)
	if err := svc.ProvisionSeat(context.Background(), seat, ep); err != nil {
		fmt.Fprintf(os.Stderr, "nerv seat add: %v\n", err)
		return 1
	}
	fmt.Printf("provisioned seat %s (archetype=%s zone=%s delegate=%s)\n", seat.SeatID, seat.ArchetypeID, seat.Zone, seat.Delegate)
	return 0
}

func cmdSeatSwitch(dataDir string, args []string) int {
	fs := flag.NewFlagSet("seat switch", flag.ContinueOnError)
	id := fs.String("id", "", "seat ID to switch")
	z := fs.String("zone", "secure", "seat zone (secure|open)")
	del := fs.String("delegate", "", "new delegate harness (magi|agy|claude|codex)")
	epName := fs.String("endpoint", "", "new endpoint profile from nerv.toml")
	mod := fs.String("model", "", "new model identifier (e.g. claude-sonnet-4-6)")
	cfgFile := fs.String("config", "", "path to nerv.toml")
	reason := fs.String("reason", "operator failover", "reason for switching")
	if err := fs.Parse(args); err != nil || *id == "" || (*del == "" && *epName == "" && *mod == "") {
		fmt.Fprintln(os.Stderr, "usage: nerv seat switch -id billing-api [-delegate magi] [-endpoint vpc-bedrock] [-model claude-sonnet-4-6]")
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
	} else if *cfgFile != "" {
		cfg, err := config.Load(cfgPath)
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
	}
	if err := svc.SwitchSeatRouting(context.Background(), *id, zone.Zone(*z), app.SeatRoutingUpdate{
		NewDelegate: *del,
		NewEndpoint: resolvedEP,
		NewModel:    *mod,
		Reason:      *reason,
	}); err != nil {
		fmt.Fprintf(os.Stderr, "nerv seat switch: %v\n", err)
		return 1
	}
	fmt.Printf("전환 완료: Seat %s 라우팅 갱신 (delegate=%q endpoint=%q model=%q, Role Dossier 유지)\n", *id, *del, *epName, *mod)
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
		del := fs.String("delegate", "", "delegate name (magi|agy|claude|codex)")
		z := fs.String("zone", "secure", "zone (secure|open)")
		state := fs.String("state", "healthy", "state (healthy|degraded|quota_exhausted|rate_limited|auth_expired|unreachable)")
		rem := fs.Float64("remaining", -1, "remaining quota percentage (0..100)")
		resetAt := fs.String("reset", "", "quota reset time (e.g. 15:00 or RFC3339)")
		note := fs.String("note", "", "status/error note")
		if err := fs.Parse(args[1:]); err != nil || *del == "" {
			fmt.Fprintln(os.Stderr, "usage: nerv agents report -delegate codex -zone secure -state quota_exhausted [-remaining 0] [-reset 15:00] [-note \"...\"]")
			return 2
		}
		st := telemetry.DelegateStatus{
			Delegate:    *del,
			ModelFamily: delegate.DefaultModelFamily(*del),
			Zone:        zone.Zone(*z),
			State:       telemetry.HealthState(*state),
			Quota:       telemetry.QuotaWindow{RemainingPct: *rem, ResetAt: *resetAt},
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
	fmt.Printf("%-20s %-18s %-8s %-10s %s\n", "SEAT", "ARCHETYPE", "ZONE", "DELEGATE", "ALLOWED NAMESPACES")
	fmt.Println(strings.Repeat("─", 86))
	for _, k := range keys {
		st := seats[k]
		fmt.Printf("%-20s %-18s %-8s %-10s %s\n", st.SeatID, st.ArchetypeID, st.Zone, st.Delegate, strings.Join(st.AllowedNamespaces, ", "))
	}
	return 0
}

func cmdHub(dataDir string, args []string) int {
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
	if len(args) == 0 || args[0] != "check" {
		fmt.Fprintln(os.Stderr, "usage: nerv pact check -file <pact.json>")
		return 2
	}
	fs := flag.NewFlagSet("pact check", flag.ContinueOnError)
	file := fs.String("file", "", "path to Pact JSON file")
	if err := fs.Parse(args[1:]); err != nil || *file == "" {
		fmt.Fprintln(os.Stderr, "usage: nerv pact check -file <pact.json>")
		return 2
	}
	b, err := os.ReadFile(*file)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv pact check: %v\n", err)
		return 1
	}
	var p pact.Pact
	if err := json.Unmarshal(b, &p); err != nil {
		fmt.Fprintf(os.Stderr, "nerv pact check: invalid JSON: %v\n", err)
		return 1
	}
	svc, err := openService(dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv: %v\n", err)
		return 1
	}
	seats, err := svc.ListSeats(context.Background(), zone.Secure)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv pact check: %v\n", err)
		return 1
	}
	order, err := pact.Validate(p, app.DefaultRunnerAllowlist(), seats, nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "INVALID PACT: %v\n", err)
		return 1
	}
	sum, _ := pact.ComputeSHA256(p)
	fmt.Printf("VALID PACT %s (rev=%d sha256=%s)\n  topological order: %s\n", p.PactID, p.Revision, sum, strings.Join(order, " -> "))
	return 0
}

func cmdCase(dataDir string, args []string) int {
	if len(args) > 0 && args[0] == "retry-learning" {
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
	}

	if len(args) == 0 || args[0] != "new" {
		fmt.Fprintln(os.Stderr, "usage: nerv case new -id CASE-01 -goal \"...\" [-zone secure|open] [-minutes 45] [-cost 2.0]")
		return 2
	}
	fs := flag.NewFlagSet("case new", flag.ContinueOnError)
	id := fs.String("id", "", "case identifier (e.g. CASE-01)")
	goal := fs.String("goal", "", "problem statement and target metric")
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
	c, err := svc.OpenCase(context.Background(), *id, *goal, zone.Zone(*z), *mins, *cost)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv case new: %v\n", err)
		return 1
	}
	fmt.Printf("opened %s [%s] state=%s appetite=%dm/$%.2f\n", c.ID, c.Zone, c.State, c.Appetite.MaxMinutes, c.Appetite.MaxCostUSD)
	return 0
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
	if args[0] != "new" {
		fmt.Fprintln(os.Stderr, "usage: nerv issue new -id ISS-01 -title \"...\" [-severity high] [-kind bug] [-case CASE-01] [-release REL-01]")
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
	status := fs.String("status", "open", "initial status (open|triaged|in_case|verified|scheduled)")
	if err := fs.Parse(args[1:]); err != nil || *id == "" || *title == "" {
		fmt.Fprintln(os.Stderr, "usage: nerv issue new -id ISS-01 -title \"...\" [-severity high] [-kind bug] [-case CASE-01] [-release REL-01]")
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
		id := fs.String("id", "", "release ID (e.g. REL-2026.12.01)")
		ver := fs.String("version", "", "semantic version (e.g. v1.4.0)")
		title := fs.String("title", "", "release title")
		freeze := fs.String("freeze", "2026-12-01", "code freeze date")
		relDate := fs.String("date", "2026-12-03", "target release date")
		rollback := fs.String("rollback", "HEAD~1", "rollback git tag or commit")
		issuesCSV := fs.String("issues", "", "comma-separated Issue IDs")
		casesCSV := fs.String("cases", "", "comma-separated Case IDs")
		if err := fs.Parse(args[1:]); err != nil || *id == "" || *ver == "" || *title == "" {
			fmt.Fprintln(os.Stderr, "usage: nerv release plan -id REL-01 -version v1.4.0 -title \"...\" -freeze YYYY-MM-DD -date YYYY-MM-DD -rollback v1.3.0 [-issues ISS-1]")
			return 2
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
			TestSchedule: []delivery.TestMilestone{
				{MilestoneID: "unit_regression", Title: "단위·경합 회귀 테스트", OwnerSeat: "backend-dev", PlannedDate: *freeze, Status: delivery.MilestonePending},
				{MilestoneID: "staging_e2e", Title: "스테이징 통합 시나리오 검증", OwnerSeat: "qa-release", PlannedDate: *relDate, Status: delivery.MilestonePending},
				{MilestoneID: "security_audit", Title: "보안·반출 감사", OwnerSeat: "security-auditor", PlannedDate: *relDate, Status: delivery.MilestonePending},
			},
			Deployment: delivery.DeploymentPlan{
				Environment:   "production",
				Strategy:      delivery.StrategyCanary,
				PlannedWindow: *relDate,
				RollbackRef:   *rollback,
			},
		}
		artURI, err := svc.PlanRelease(ctx, rel)
		if err != nil {
			fmt.Fprintf(os.Stderr, "nerv release plan: %v\n", err)
			return 1
		}
		fmt.Printf("planned release %s (%s) -> deliverable published to Hub: %s\n", rel.ReleaseID, rel.Version, artURI)
		return 0

	case "test":
		fs := flag.NewFlagSet("release test", flag.ContinueOnError)
		id := fs.String("id", "", "release ID")
		ms := fs.String("milestone", "", "milestone ID (unit_regression|staging_e2e|security_audit)")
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

	default:
		fmt.Fprintln(os.Stderr, "usage: nerv release [list | plan | test | render]")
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
				fmt.Fprintf(os.Stderr, "확인 필요 (수신함 변동 방지): 대상 안건은 [#%d · %s · %s] %q 입니다.\n  확정하려면 스냅샷 토큰을 포함해 실행하십시오: nerv decide %d %s %s\n",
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
			fmt.Printf("결정 완료 [#%d · %s] %s → %q\n", idx, target.CaseID, target.DecisionID, pick)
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
	fmt.Printf("[근거 열람 완료 · 일회용 토큰 발급] %s / %s (위험등급=%s)\n", rec.CaseID, rec.DecisionID, rec.RiskTier)
	if rec.TargetSHA256 != "" {
		fmt.Printf("  · 검토 대상 SHA-256: %s\n", rec.TargetSHA256)
	}
	for _, ev := range rec.TriedAndEvidence {
		fmt.Printf("  · 검증 근거: %s\n", ev)
	}
	if rec.Declassify != nil {
		fmt.Printf("  · 반출 원본 (%s): %s\n", rec.Declassify.SourceURI, rec.Declassify.SourceSHA256)
		fmt.Printf("  · 공개본 (%s): %s\n", rec.Declassify.TargetPublicURI, rec.Declassify.PublicPayloadSHA256)
		fmt.Printf("  · 공개본 전문:\n%s\n", rec.Declassify.PublicPayload)
	}
	fmt.Printf("  · 일회용 열람 토큰: %s\n", rec.EvidenceToken)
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

	fmt.Printf("nerv 상황판   ● 결정 대기 %d건 · 에이전트 경보 %d건 · 케이스 %d건(정체 %d) · 이슈 %d건 · 릴리즈 %d건\n",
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
		fmt.Printf("#%d [%s] %s · %s (id=%s)\n", i+1, d.Kind, d.CaseID, d.Headline, d.DecisionID)
		for _, ev := range d.TriedAndEvidence {
			fmt.Printf("   · 근거: %s\n", ev)
		}
		var opts []string
		for idx, o := range d.Options {
			opts = append(opts, fmt.Sprintf("[%d] %s (%s)", idx+1, o.Label, o.OptionID))
		}
		fmt.Printf("   · 선택: %s  | 공통: [defer] [abort_case]\n", strings.Join(opts, "  "))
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
		fmt.Println("[3. 예정된 릴리즈·배포·테스트 일정 (Release Train)]")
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
			fmt.Printf("  %s (%s) · %s · 목표일 %s · 테스트관문 %d/%d [%s]\n",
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
	fmt.Println(`NERV — 관리자 중심 문제 해결 · 산출물 · 릴리즈 거버넌스 런타임

빠른 조작 (일상 감독):
  nerv status                                    결정 수신함 · 에이전트 맥박 · 케이스 · 릴리즈 통합 상황판
  nerv decide 1 1                                수신함 #1번 안건을 1번 권장 선택지로 즉시 승인
  nerv agents [report ...]                       에이전트 가동·쿼터 소진·리셋 시각 조회 및 갱신
  nerv seat switch -id SEAT -delegate AGENT      쿼터 소진 시 도메인 기억 유지한 채 대체 실행기로 즉시 전환
  nerv feedback [list | add ...]                 외부 고객(open) 및 내부 QA/관측(secure) 피드백 수렴
  nerv issue [list | new ...]                    피드백 연결 이슈 등록 및 케이스·릴리즈 추적
  nerv release [list | plan | test | render ...] 릴리즈·배포·테스트 일정 관리 및 마크다운 산출물 생성

구성 및 거버넌스:
  nerv init                                      현재 작업공간에 .nerv 원장 및 기본 nerv.toml 생성
  nerv doctor                                    로컬 4대 네이티브 대의원(magi, agy, claude, codex) 점검
  nerv archetypes                                내장 9대 표준 직군 프리셋 조회
  nerv seat add -id ID -archetype ARCH -ns NS    도메인 담당 Seat 프로비저닝
  nerv seats [-zone secure|open]                 가시 구역 내 등록된 Seat 목록 조회
  nerv hub [-zone secure|open]                   공유 산출물 허브 및 실물 파일 경로 조회
  nerv pact check -file PACT.json                헌장(Pact) 스키마·러너·오염 격리·위상 순서 검증
  nerv case new -id ID -goal "..." [options]     새 문제 해결 케이스 생성
  nerv case retry-learning CASE-ID               종료된 케이스의 직무 학습 재시도
  nerv declass -case ID -id dec_01 -src URI ...  보안 산출물 비식별 스캔 및 반출 승인 상정`)
}
