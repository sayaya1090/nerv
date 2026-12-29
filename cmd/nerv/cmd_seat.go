package main

import (
	"context"
	"flag"
	"fmt"
	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/adapter/engine"
	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/adapter/sessionstore"
	"github.com/sayaya1090/nerv/internal/adapter/workdir"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/telemetry"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"os"
	"slices"
	"strings"
)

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
	svc := app.NewService(nil, nil).WithWorkdirFS(workdir.Local{}).WithRepositoryPorts(gitrepo.Local()).WithSessionStores(sessionstore.Local())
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
