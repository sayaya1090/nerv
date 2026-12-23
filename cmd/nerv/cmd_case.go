package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"os"
	"slices"
	"strconv"
	"strings"
)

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
