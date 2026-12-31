package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/adapter/engine"
	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/adapter/peermcp"
	"github.com/sayaya1090/nerv/internal/adapter/sessionstore"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/workdir"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/forecast"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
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
	svc := app.NewService(st, declass.New()).WithWorkdirFS(workdir.Local{}).WithRepositoryPorts(gitrepo.Local()).WithSessionStores(sessionstore.Local())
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
	svc := app.NewService(st, declass.New()).WithWorkdirFS(workdir.Local{}).WithRepositoryPorts(gitrepo.Local()).WithSessionStores(sessionstore.Local())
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
						svc := app.NewService(st, declass.New()).WithWorkdirFS(workdir.Local{}).WithRepositoryPorts(gitrepo.Local()).WithSessionStores(sessionstore.Local())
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
			rep := rel.CheckReadiness(issues, resolved, time.Now())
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
  nerv release [list | assignments | plan | test | render ...] 릴리즈, 배포, 테스트 일정 관리 및 문서 발행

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
	nerv release [list | assignments | plan | test | request-waive | request-deploy | deploy | rollback | ci | gitops | canary | publish-doc | render] 릴리즈 및 배포 관문, 관측 및 노트 발행
	nerv doc [attach | list | export-retro]        옵시디언/컨플루언스 문서 버전 고정 첨부 및 결과 보고서 발행
	nerv sync [list | ci | pull | push]            외부 트래커(GitHub, GitLab, Jira 업무 항목, Linear 등) 동기화 및 CI 조회
	nerv usage [-zone secure|open] [-json]         담당 에이전트, 런타임, 케이스별 토큰, 재시도 낭비 및 승인 품질 집계
	nerv declass -case ID -id dec_01 -src URI ...  보안 구역 산출물 스캔 및 반출 승인 요청`)
}
