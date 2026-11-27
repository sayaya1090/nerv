package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/forecast"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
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
	case "init":
		return cmdInit(dataDir)
	case "doctor":
		return cmdDoctor()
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
	case "declass":
		return cmdDeclass(dataDir, args[1:])
	case "decide":
		return cmdDecide(dataDir, args[1:])
	case "-h", "--help", "help":
		printUsage()
		return 0
	default:
		fmt.Fprintf(os.Stderr, "nerv: unknown subcommand %q\n\n", args[0])
		printUsage()
		return 2
	}
}

func openService(dataDir string) (*app.Service, error) {
	st, err := jsonl.New(dataDir)
	if err != nil {
		return nil, err
	}
	return app.NewService(st, declass.New()), nil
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

func cmdDoctor() int {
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
	return 0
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
	if len(args) == 0 || args[0] != "add" {
		fmt.Fprintln(os.Stderr, "usage: nerv seat add -id orders-api -archetype backend-dev [-zone secure|open] [-delegate codex] -ns \"services/orders/**\"")
		return 2
	}
	fs := flag.NewFlagSet("seat add", flag.ContinueOnError)
	id := fs.String("id", "", "domain seat ID (e.g. orders-api)")
	arch := fs.String("archetype", "", "archetype ID (e.g. backend-dev)")
	z := fs.String("zone", "", "security zone (defaults to archetype default_zone)")
	del := fs.String("delegate", "codex", "preferred delegate harness")
	epName := fs.String("endpoint", "default", "endpoint profile name")
	ns := fs.String("ns", "", "comma-separated allowed artifact namespaces")
	if err := fs.Parse(args[1:]); err != nil || *id == "" || *arch == "" || *ns == "" {
		fmt.Fprintln(os.Stderr, "usage: nerv seat add -id orders-api -archetype backend-dev [-zone secure|open] [-delegate codex] -ns \"services/orders/**\"")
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
	ep := zone.EndpointProfile{
		Name:              *epName,
		Zone:              seatZone,
		ApprovedForSecure: seatZone == zone.Secure,
	}
	seat := archetype.Seat{
		SeatID:            *id,
		ArchetypeID:       spec.ID,
		Zone:              seatZone,
		EndpointProfile:   *epName,
		Delegate:          *del,
		ToolPresets:       spec.DefaultToolPresets,
		AllowedNamespaces: splitCSV(*ns),
	}
	svc, err := openService(dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv: %v\n", err)
		return 1
	}
	if err := svc.ProvisionSeat(context.Background(), seat, ep); err != nil {
		fmt.Fprintf(os.Stderr, "nerv seat add: %v\n", err)
		return 1
	}
	fmt.Printf("provisioned seat %s (archetype=%s zone=%s delegate=%s)\n", seat.SeatID, seat.ArchetypeID, seat.Zone, seat.Delegate)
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
	list, err := svc.Artifacts().ListVisible(context.Background(), zone.Zone(*z))
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv hub: %v\n", err)
		return 1
	}
	if len(list) == 0 {
		fmt.Printf("no canonical artifacts visible in zone=%s.\n", *z)
		return 0
	}
	fmt.Printf("%-38s %-8s %-10s %-18s %s\n", "ARTIFACT URI", "ZONE", "TAINTED", "PRODUCER SEAT", "TITLE")
	fmt.Println(strings.Repeat("─", 96))
	for _, rec := range list {
		tainted := zone.IsTainted(rec.ExternalSourced, false, rec.UntaintedVia)
		uri := fmt.Sprintf("%s@v%d", rec.ArtifactURI, rec.Version)
		fmt.Printf("%-38s %-8s %-10v %-18s %s\n", uri, rec.OriginZone, tainted, rec.ProducerSeat, rec.Title)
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

func cmdDecide(dataDir string, args []string) int {
	fs := flag.NewFlagSet("decide", flag.ContinueOnError)
	caseID := fs.String("case", "", "case ID")
	id := fs.String("id", "", "decision ID (dec_*)")
	opt := fs.String("pick", "", "option ID or system action (defer|abort_case)")
	if err := fs.Parse(args); err != nil || *caseID == "" || *id == "" || *opt == "" {
		fmt.Fprintln(os.Stderr, "usage: nerv decide -case CASE-01 -id dec_20261128_002 -pick <option_id|defer|abort_case>")
		return 2
	}
	svc, err := openService(dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv: %v\n", err)
		return 1
	}
	if err := svc.ResolveDecision(context.Background(), *caseID, *id, *opt); err != nil {
		fmt.Fprintf(os.Stderr, "nerv decide: %v\n", err)
		return 1
	}
	fmt.Printf("resolved %s on %s with %q\n", *id, *caseID, *opt)
	return 0
}

func cmdStatus(dataDir string) int {
	svc, err := openService(dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv: %v\n", err)
		return 1
	}
	rows, inbox, err := svc.Dashboard(context.Background())
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv status: %v\n", err)
		return 1
	}

	atRisk := 0
	for _, r := range rows {
		if r.Forecast.HillPosition == caseflow.AtRisk {
			atRisk++
		}
	}

	fmt.Printf("nerv / cases                                     ● 결정 대기 %d건 · 케이스 %d건 · 정체 경보 %d건\n", len(inbox), len(rows), atRisk)
	fmt.Println(strings.Repeat("═", 90))
	fmt.Printf("[내가 결정해야 할 일 (Decision Inbox) — %d건]\n", len(inbox))
	fmt.Println(strings.Repeat("─", 90))
	if len(inbox) == 0 {
		fmt.Println("  대기 중인 결정 안건이 없습니다.")
	}
	for i, d := range inbox {
		fmt.Printf("%d. [%s] %s · %s (id=%s)\n", i+1, d.Kind, d.CaseID, d.Headline, d.DecisionID)
		for _, ev := range d.TriedAndEvidence {
			fmt.Printf("   · 근거: %s\n", ev)
		}
		var opts []string
		for _, o := range d.Options {
			opts = append(opts, fmt.Sprintf("[%s: %s]", o.OptionID, o.Label))
		}
		fmt.Printf("   · 선택지: %s  (공통: [defer] [abort_case])\n", strings.Join(opts, " "))
	}

	fmt.Println()
	fmt.Println("[진행 중인 케이스 (Active Cases)]")
	fmt.Println(strings.Repeat("─", 90))
	if len(rows) == 0 {
		fmt.Println("  등록된 케이스가 없습니다. `nerv case new`로 시작하십시오.")
		return 0
	}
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

func printUsage() {
	fmt.Println(`NERV — 관리자용 문제 해결·작전 통제 런타임

Usage:
  nerv init                                      현재 작업공간에 .nerv 원장 및 기본 nerv.toml 생성
  nerv doctor                                    로컬 설치된 4대 네이티브 대의원(magi, agy, claude, codex) 점검
  nerv status                                    결정 수신함 및 케이스 언덕 현황판 조회
  nerv archetypes                                내장 8대 표준 직군 프리셋 및 도구 권한 조회
  nerv seat add -id ID -archetype ARCH -ns NS    도메인 담당 Seat 프로비저닝
  nerv seats [-zone secure|open]                 가시 구역 내 등록된 Seat 목록 조회
  nerv hub [-zone secure|open]                   가시 구역 내 공유 산출물 허브(Artifact Hub) 조회
  nerv pact check -file PACT.json                헌장(Pact) 스키마·러너 허용목록·오염 격리·위상 순서 검증
  nerv case new -id ID -goal "..." [options]     새 문제 해결 케이스 생성
  nerv declass -case ID -id dec_01 -src URI ...  보안 산출물 비식별 스캔 및 반출 승인 상정
  nerv decide -case ID -id dec_01 -pick OPT      결정 수신함 안건 승인·거절 처리`)
}
