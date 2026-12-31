package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func cmdRelease(dataDir string, args []string) int {
	if len(args) > 0 && args[0] == "test" {
		return cmdReleaseTest(dataDir, args[1:])
	}
	svc, err := openService(dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv: %v\n", err)
		return 1
	}
	// Configured CLI deployments must use the same stage gates as the web host.
	// Preserve the original ledger-only workflow for installations without stages.
	if len(args) > 0 && (args[0] == "deploy" || args[0] == "assignments") && (svc.HasWorkspaces() || len(svc.ListProjects(zone.Secure)) > 0) {
		registry, err := hostCapabilities()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		svc.WithCapabilities(registry)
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
			rep := r.CheckReadiness(issues, resolved, time.Now())
			fmt.Printf("%-16s %-10s %-16s %-12s %d/%-8d %s\n",
				r.ReleaseID, r.Version, r.State, r.ReleaseDate, rep.MilestonesPassed, rep.MilestonesTotal, r.Title)
		}
		return 0
	}

	switch args[0] {
	case "assignments":
		fs := flag.NewFlagSet("release assignments", flag.ContinueOnError)
		snapshot := fs.String("snapshot", "", "read targets for comma-separated case IDs and hash other case ledgers")
		apply := fs.String("apply", "", "apply only this preview digest")
		if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
			return 2
		}
		var report any
		if fs.NFlag() > 1 {
			return 2
		}
		if *snapshot != "" {
			report, err = svc.SnapshotReleaseAssignments(ctx, zone.Secure, strings.Split(*snapshot, ","))
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
		} else {
			report, err = svc.RepairReleaseAssignments(ctx, zone.Secure, *apply)
		}
		if encErr := json.NewEncoder(os.Stdout).Encode(report); encErr != nil {
			fmt.Fprintln(os.Stderr, encErr)
			return 1
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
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
		fmt.Fprintln(os.Stderr, "usage: nerv release [list | assignments | plan | test | request-deploy | request-waive | deploy | rollback | ci | gitops | canary | publish-doc | render]")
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
