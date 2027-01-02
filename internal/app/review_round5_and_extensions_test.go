package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/connector"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestReviewRound5_AllSixFindingsAndAuditFixes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	stateDir := t.TempDir()
	st, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	openVaultDir := t.TempDir()
	secVaultDir := t.TempDir()

	// 1. P1 #2: Web API MUST reject raw host filesystem paths when zero vaults are configured!
	svcZeroVault := app.NewService(st, declass.New())
	webSrv, err := web.NewServer(svcZeroVault, st, web.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svcZeroVault.OpenCase(ctx, "CASE-OPEN-1", "Public marketing landing copy", zone.Open, 30, 1.5); err != nil {
		t.Fatal(err)
	}
	secretHostDoc := filepath.Join(openVaultDir, "host-secret.md")
	_ = os.WriteFile(secretHostDoc, []byte("# Host Secret\nSENSITIVE_HOST_NOTE\n"), 0o600)

	rawAttachReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18180/api/cases/CASE-OPEN-1/docs",
		strings.NewReader(fmt.Sprintf(`{"provider":"obsidian","vault":%q,"file":"host-secret.md"}`, openVaultDir)))
	rawAttachReq.Header.Set("X-Nerv-Token", webSrv.Token())
	rawAttachRec := httptest.NewRecorder()
	webSrv.ServeHTTP(rawAttachRec, rawAttachReq)
	if rawAttachRec.Code != http.StatusBadRequest {
		t.Fatalf("P1 #2 regression: expected Web API to reject unconfigured raw host directory vault with 400, got %d (%s)",
			rawAttachRec.Code, rawAttachRec.Body.String())
	}
	// Even via CLI helper with zero configured vaults, ad-hoc local directory is treated as `zone.Secure` and blocked on `open` Case!
	if _, err := svcZeroVault.AttachVaultDocCLI(ctx, "CASE-OPEN-1", "", openVaultDir, "host-secret.md"); !errors.Is(err, zone.ErrZoneWriteDownDenied) {
		t.Fatalf("P1 #2 regression: expected ad-hoc CLI vault path to default to secure and deny write-down to open case, got %v", err)
	}

	// 2. P1 #1 + P2 #5: Exporting open Case to registered open Vault MUST exclude `secure` decisions (`deploy_approve`, `milestone_waive`)
	//    AND re-exporting after human edit MUST preserve human notes and write `.draft-*.md`!
	svc := app.NewService(st, declass.New()).WithVaults(map[string]app.VaultConfig{
		"open-vault": {Name: "open-vault", Path: openVaultDir, Zone: zone.Open},
		"sec-vault":  {Name: "sec-vault", Path: secVaultDir, Zone: zone.Secure},
	})
	rel := delivery.Release{
		ReleaseID: "REL-OPEN-MIX", Version: "v1.2.0", Title: "Public Launch", Zone: zone.Secure,
		FreezeDate: "2026-12-01", ReleaseDate: "2026-12-02",
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "m_sec", Title: "Security Audit", OwnerSeat: "sec", PlannedDate: "2026-12-01", Status: delivery.MilestonePassed},
		},
		Deployment: delivery.DeploymentPlan{
			Environment: delivery.EnvProduction, Strategy: delivery.StrategyCanary,
			PlannedWindow: "2026-12-02", CandidateSHA: "deadbeef1234", RollbackRef: "v1.1.0",
			DeployCaseID: "CASE-OPEN-1", DeployDecisionID: "dec_sec_deploy",
		},
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatal(err)
	}
	// Attach a secure deploy_approve decision onto the open Case (as allowed when release references a case):
	if err := svc.RequestDeployApprovalWithCandidate(ctx, "CASE-OPEN-1", "dec_sec_deploy", "REL-OPEN-MIX", "deadbeef1234"); err != nil {
		t.Fatal(err)
	}
	// Close CASE-OPEN-1 in open zone:
	_, _ = st.AppendCase(ctx, "CASE-OPEN-1",
		ledger.Event{Type: ledger.HillMoved, CaseID: "CASE-OPEN-1", Zone: zone.Open, Data: json.RawMessage(`{"from":"investigating","to":"closed"}`)},
		ledger.Event{Type: ledger.CaseClosed, CaseID: "CASE-OPEN-1", Zone: zone.Open, Data: json.RawMessage(`{"resolution":"completed"}`)},
	)
	retro1, err := svc.ExportCaseRetrospective(ctx, "CASE-OPEN-1", "open-vault")
	if err != nil {
		t.Fatalf("ExportCaseRetrospective to open-vault failed: %v", err)
	}
	rawRetro1, err := os.ReadFile(retro1.AbsPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawRetro1), "dec_sec_deploy") || strings.Contains(string(rawRetro1), "REL-OPEN-MIX") {
		t.Fatalf("P1 #1 regression: open-vault retrospective leaked secure deploy_approve decision: %s", string(rawRetro1))
	}

	// Human edits `CASE-OPEN-1.md` to add retrospective notes -> re-export MUST preserve `CASE-OPEN-1.md` and create `.draft-*.md`!
	humanEdited := string(rawRetro1) + "\n- 사람 작성 회고 메모: 절대 덮어쓰면 안 됨!\n"
	if err := os.WriteFile(retro1.AbsPath, []byte(humanEdited), 0o600); err != nil {
		t.Fatal(err)
	}
	retro2, err := svc.ExportCaseRetrospective(ctx, "CASE-OPEN-1", "open-vault")
	if err != nil {
		t.Fatal(err)
	}
	if !retro2.PreservedExisting || retro2.RelPath == retro1.RelPath || !strings.Contains(retro2.RelPath, ".draft-") {
		t.Fatalf("P2 #5 regression: expected re-export after human edit to preserve existing file and create .draft-*, got %+v", retro2)
	}
	preservedDisk, _ := os.ReadFile(retro1.AbsPath)
	if !strings.Contains(string(preservedDisk), "절대 덮어쓰면 안 됨!") {
		t.Fatal("P2 #5 regression: human-edited retrospective note was overwritten!")
	}

	// 3. P1 #4: Approved decision's pinned document version (`v12`) MUST stay immutable when `v13` is attached later!
	var wikiVer atomic.Int32
	wikiVer.Store(12)
	wikiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v := wikiVer.Load()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "55501", "title": "Payment Runbook",
			"version": map[string]any{"number": v},
			"body":    map[string]any{"storage": map[string]any{"value": fmt.Sprintf("<p>Runbook body v%d</p>", v)}},
		})
	}))
	defer wikiSrv.Close()

	confConn, err := connector.NewConfluenceConnector(config.IntegrationProfile{
		Name: "wiki", Provider: "confluence", Project: "OPS", Zone: zone.Secure,
		APIBaseURL: wikiSrv.URL, SyncMode: "envelope_only",
	}, true)
	if err != nil {
		t.Fatal(err)
	}

	// Also add TWO CI connectors (`gh-a`, `gh-b`) to verify P1 #3 multi-repo ambiguity guard!
	ciSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"workflow_runs": []any{
			map[string]any{"id": 1001, "name": "ci.yml", "head_sha": "deadbeef1234", "status": "completed", "conclusion": "success", "html_url": "http://127.0.0.1/run/1"},
		}})
	}))
	defer ciSrv.Close()
	ghA, _ := connector.NewExternalConnector(config.IntegrationProfile{
		Name: "gh-a", Provider: "github", Repo: "acme/service-a", Zone: zone.Secure,
		APIBaseURL: ciSrv.URL, SyncMode: "envelope_only", RequiredWorkflows: []string{"ci.yml"},
	}, true)
	ghB, _ := connector.NewExternalConnector(config.IntegrationProfile{
		Name: "gh-b", Provider: "github", Repo: "acme/service-b", Zone: zone.Secure,
		APIBaseURL: ciSrv.URL, SyncMode: "envelope_only", RequiredWorkflows: []string{"ci.yml"},
	}, true)
	svc.WithConnectors(map[string]port.ExternalConnector{
		"wiki": confConn, "gh-a": ghA, "gh-b": ghB,
	})

	if _, err := svc.OpenCase(ctx, "CASE-SEC-DOC", "Verify immutable decision doc version", zone.Secure, 30, 2.0); err != nil {
		t.Fatal(err)
	}
	if err := svc.RequestDeployApprovalWithCandidate(ctx, "CASE-SEC-DOC", "dec_dep_sec", "REL-OPEN-MIX", "deadbeef1234"); err != nil {
		t.Fatal(err)
	}
	refV12, err := svc.AttachConfluenceDoc(ctx, "CASE-SEC-DOC", "dec_dep_sec", "wiki", "55501")
	if err != nil || refV12.ReviewedVersion != "12" {
		t.Fatalf("AttachConfluenceDoc v12 failed: %+v err=%v", refV12, err)
	}
	evTok, err := svc.InspectDecisionEvidence(ctx, "CASE-SEC-DOC", "dec_dep_sec", "cli")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.ResolveDecisionVerified(ctx, "CASE-SEC-DOC", "dec_dep_sec", "approve_deploy", evTok.EvidenceToken, "cli"); err != nil {
		t.Fatal(err)
	}
	// Audit Bug A-5 check: AllResolvedDecisions MUST preserve TargetSHA so CheckReadiness == true!
	allRes, err := svc.AllResolvedDecisions(ctx)
	if err != nil || allRes["dec_dep_sec"].TargetSHA != "deadbeef1234" {
		t.Fatalf("Bug A-5 regression: AllResolvedDecisions lost TargetSHA: %+v", allRes["dec_dep_sec"])
	}

	// Bump Confluence to v13 AFTER decision is resolved:
	wikiVer.Store(13)
	// Direct attachment onto resolved decision MUST be rejected (`ErrDecisionAlreadyResolved`):
	if _, err := svc.AttachConfluenceDoc(ctx, "CASE-SEC-DOC", "dec_dep_sec", "wiki", "55501"); !errors.Is(err, app.ErrDecisionAlreadyResolved) {
		t.Fatalf("P1 #4 regression: expected ErrDecisionAlreadyResolved when re-attaching onto resolved decision, got %v", err)
	}
	// Subsequent case-level attachment records `PostDecision=true` WITHOUT overwriting v12!
	refV13, err := svc.AttachConfluenceDoc(ctx, "CASE-SEC-DOC", "", "wiki", "55501")
	if err != nil || !refV13.PostDecision || refV13.RefID == refV12.RefID {
		t.Fatalf("P1 #4 regression: expected distinct PostDecision ref for post-approval v13 attachment, got %+v", refV13)
	}
	_, _ = st.AppendCase(ctx, "CASE-SEC-DOC", appTestClosedEvents("CASE-SEC-DOC")...)
	secRetro, err := svc.ExportCaseRetrospective(ctx, "CASE-SEC-DOC", "sec-vault")
	if err != nil {
		t.Fatal(err)
	}
	secRetroText, _ := os.ReadFile(secRetro.AbsPath)
	if !strings.Contains(string(secRetroText), "고정 버전 `12`") || !strings.Contains(string(secRetroText), "승인 이후 후속 첨부 문서") || !strings.Contains(string(secRetroText), "고정 버전 `13`") {
		t.Fatalf("P1 #4 regression: retrospective did not preserve v12 approval snapshot alongside v13 post-decision note:\n%s", string(secRetroText))
	}

	// 4. P1 #3: Multiple CI connectors without explicit `Deployment.Connector` MUST report `ambiguous`, NOT pick `gh-a`!
	ambRep, err := svc.InspectReleaseCI(ctx, "REL-OPEN-MIX", zone.Secure)
	if err != nil || ambRep == nil || ambRep.OverallStatus != delivery.CIStatusAmbiguous {
		t.Fatalf("P1 #3 regression: expected CIStatusAmbiguous when multiple CI repos exist without pinned connector, got %+v err=%v", ambRep, err)
	}
	// Pinning `Connector: "gh-b"` resolves ambiguity cleanly:
	relPinned := rel
	relPinned.ReleaseID = "REL-PINNED"
	relPinned.Deployment.Connector = "gh-b"
	relPinned.Deployment.Environment = delivery.EnvStaging
	relPinned.ReleaseBranch = "none" // Legacy approval bound to a short SHA.
	if _, err := svc.PlanRelease(ctx, relPinned); err != nil {
		t.Fatal(err)
	}
	pinRep, err := svc.InspectReleaseCI(ctx, "REL-PINNED", zone.Secure)
	if err != nil || pinRep == nil || pinRep.Connector != "gh-b" || pinRep.OverallStatus != delivery.CIStatusPassed {
		t.Fatalf("expected pinned gh-b CI report to pass, got %+v err=%v", pinRep, err)
	}

	// 5. P2 #6 + Bug A-8: Pre-upgrade legacy external `verified` issue (`ExternallyVerified == false`) MUST revert on external reopen!
	legacyIss := delivery.Issue{
		IssueID:            "ISS-EXT-legacy01",
		Title:              "Legacy closed external bug",
		Kind:               "bug",
		Severity:           delivery.SeverityHigh,
		Status:             delivery.IssueVerified,
		ExternallyVerified: false, // pre-upgrade ledger had no ExternallyVerified field
		Zone:               zone.Secure,
		ExternalRef:        "github:acme/service-a#777",
	}
	if err := svc.OpenIssue(ctx, legacyIss); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.IngestExternalItems(ctx, "gh-a", zone.Secure, []port.ExternalIssueEnvelope{{
		ExternalRef: "github:acme/service-a#777",
		Title:       "Legacy closed external bug",
		State:       "open",
	}}, nil); err != nil {
		t.Fatal(err)
	}
	issuesAfter, _ := svc.ListIssues(ctx, zone.Secure)
	if issuesAfter["ISS-EXT-legacy01"].Status != delivery.IssueOpen {
		t.Fatalf("P2 #6 regression: pre-upgrade external verified issue stayed %s after external reopen!", issuesAfter["ISS-EXT-legacy01"].Status)
	}
}

func TestArgoCDPrometheusOutboundPublishAndScheduler(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	vaultDir := t.TempDir()

	// Mock Argo CD (`/api/v1/applications/orders-prod`), Prometheus (`/api/v1/query`), and Confluence (`POST/PUT /rest/api/content`)
	var argoHealth atomic.Value
	argoHealth.Store("Degraded")
	argoSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": map[string]any{
				"sync":           map[string]any{"status": "Synced", "revision": "7f3a91c88b0011223344556677889900aabbccdd"},
				"health":         map[string]any{"status": argoHealth.Load().(string)},
				"operationState": map[string]any{"finishedAt": "2026-11-29T03:00:00Z"},
			},
		})
	}))
	defer argoSrv.Close()

	var promErrRate atomic.Value
	promErrRate.Store("0.042") // 4.2% > 1.0% threshold -> breached!
	promSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		val := "120"
		if strings.Contains(q, "error_rate") {
			val = promErrRate.Load().(string)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "success",
			"data": map[string]any{
				"resultType": "vector",
				"result":     []any{map[string]any{"value": []any{1764385200, val}}},
			},
		})
	}))
	defer promSrv.Close()

	var publishedPages atomic.Int32
	confSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := publishedPages.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      fmt.Sprintf("900%d", n),
			"title":   "Published NERV Document",
			"version": map[string]any{"number": 1},
			"_links":  map[string]any{"base": "http://127.0.0.1", "webui": fmt.Sprintf("/pages/900%d", n)},
		})
	}))
	defer confSrv.Close()

	argoConn, err := connector.NewArgoCDConnector(config.IntegrationProfile{
		Name: "argocd", Provider: "argocd", App: "orders-prod", Zone: zone.Secure, APIBaseURL: argoSrv.URL, SyncMode: "envelope_only",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	promConn, err := connector.NewPrometheusConnector(config.IntegrationProfile{
		Name: "prometheus", Provider: "prometheus", Zone: zone.Secure, APIBaseURL: promSrv.URL, SyncMode: "envelope_only",
		CanaryWindow: "10m",
		Metrics: map[string]config.CanaryMetricSpec{
			"error_rate": {Key: "error_rate", Query: "job:http_error_rate:5m", Threshold: 0.01, Unit: "ratio", Direction: "max", Baseline: 0.002, HasBaseline: true},
			"p95_ms":     {Key: "p95_ms", Query: "job:http_p95_ms:5m", Threshold: 200, Unit: "ms", Direction: "max", Baseline: 95, HasBaseline: true},
		},
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	confPub, err := connector.NewConfluenceConnector(config.IntegrationProfile{
		Name: "wiki-pub", Provider: "confluence", Project: "REL", Zone: zone.Secure, APIBaseURL: confSrv.URL, SyncMode: "envelope_only",
	}, true)
	if err != nil {
		t.Fatal(err)
	}

	svc := app.NewService(st, declass.New()).
		WithConnectors(map[string]port.ExternalConnector{
			"argocd": argoConn, "prometheus": promConn, "wiki-pub": confPub,
		}).
		WithVaults(map[string]app.VaultConfig{
			"sec-vault": {Name: "sec-vault", Path: vaultDir, Zone: zone.Secure},
		}).
		WithScheduler(app.SchedulerConfig{
			Enabled: true, DreamInterval: time.Minute, StaleInterval: time.Minute,
		})

	if _, err := svc.OpenCase(ctx, "CASE-PUB-1", "Orders query optimization", zone.Secure, 30, 2.0); err != nil {
		t.Fatal(err)
	}
	_, _ = st.AppendCase(ctx, "CASE-PUB-1", appTestClosedEvents("CASE-PUB-1")...)

	if err := svc.OpenIssue(ctx, delivery.Issue{
		IssueID: "ISS-PUB-1", Title: "Slow orders endpoint", Kind: "perf",
		Severity: delivery.SeverityHigh, Status: delivery.IssueVerified, Zone: zone.Secure, ActiveCaseID: "CASE-PUB-1",
	}); err != nil {
		t.Fatal(err)
	}

	deployedAt := time.Now().UTC().Add(-15 * time.Minute).Format(time.RFC3339)
	rel := delivery.Release{
		ReleaseID: "REL-OBS-1", Version: "v2.1.0", Title: "Orders Canary Release", Zone: zone.Secure,
		FreezeDate: "2026-11-29", ReleaseDate: "2026-11-29",
		IncludedCases: []string{"CASE-PUB-1"}, IncludedIssue: []string{"ISS-PUB-1"},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "m1", Title: "Regression", OwnerSeat: "qa", PlannedDate: "2026-11-29", Status: delivery.MilestonePassed},
		},
		Deployment: delivery.DeploymentPlan{
			Environment: delivery.EnvStaging, Strategy: delivery.StrategyCanary,
			PlannedWindow: "2026-11-29", CandidateSHA: "7f3a91c", RollbackRef: "v2.0.9",
			GitOpsApp: "orders-prod", DeployedAt: deployedAt,
		},
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatal(err)
	}
	deployedRel, err := svc.DeployRelease(ctx, "REL-OBS-1", "7f3a91c")
	if err != nil || deployedRel.State != delivery.ReleaseReleased {
		t.Fatalf("DeployRelease failed: %+v err=%v", deployedRel, err)
	}
	// Bug A-8 verification: IncludedIssue MUST transition from verified -> released!
	issMap, _ := svc.ListIssues(ctx, zone.Secure)
	if issMap["ISS-PUB-1"].Status != delivery.IssueReleased {
		t.Fatalf("Bug A-8 regression: expected ISS-PUB-1 status=released after DeployRelease, got %s", issMap["ISS-PUB-1"].Status)
	}

	// 1. Argo CD GitOps check: Synced + revision_match=true, but HealthStatus == Degraded!
	goRep, err := svc.InspectReleaseGitOps(ctx, "REL-OBS-1", zone.Secure)
	if err != nil || goRep == nil || !goRep.RevisionMatch || goRep.SyncStatus != delivery.GitOpsSynced || goRep.HealthStatus != delivery.GitOpsDegraded {
		t.Fatalf("unexpected Argo CD GitOps report: %+v err=%v", goRep, err)
	}

	// 2. Prometheus Canary check: error_rate 0.042 > 0.01 -> CanaryBreached!
	canRep, err := svc.InspectReleaseCanary(ctx, "REL-OBS-1", zone.Secure)
	if err != nil || canRep == nil || canRep.State != delivery.CanaryBreached {
		t.Fatalf("expected CanaryBreached when error_rate=0.042 > 0.01, got %+v err=%v", canRep, err)
	}
	promErrRate.Store("0.003")
	canHealthy, err := svc.InspectReleaseCanary(ctx, "REL-OBS-1", zone.Secure)
	if err != nil || canHealthy == nil || canHealthy.State != delivery.CanaryHealthy {
		t.Fatalf("expected CanaryHealthy when error_rate=0.003 <= 0.01 after window, got %+v err=%v", canHealthy, err)
	}

	// 3. Publish Case report to Confluence AND Release Notes to BOTH Obsidian Vault & Confluence!
	caseWikiRec, err := svc.PublishCaseReportToConfluence(ctx, "CASE-PUB-1", "wiki-pub")
	if err != nil || caseWikiRec.Provider != "confluence" || caseWikiRec.URL == "" {
		t.Fatalf("PublishCaseReportToConfluence failed: %+v err=%v", caseWikiRec, err)
	}
	relVaultRec, err := svc.PublishReleaseNotes(ctx, "REL-OBS-1", "obsidian", "sec-vault", false)
	if err != nil || relVaultRec.RelPath != "releases/REL-OBS-1.md" {
		t.Fatalf("PublishReleaseNotes to obsidian vault failed: %+v err=%v", relVaultRec, err)
	}
	relWikiRec, err := svc.PublishReleaseNotes(ctx, "REL-OBS-1", "confluence", "wiki-pub", false)
	if err != nil || relWikiRec.Provider != "confluence" || relWikiRec.DocID == "" {
		t.Fatalf("PublishReleaseNotes to confluence failed: %+v err=%v", relWikiRec, err)
	}
	pubByRel, err := svc.ListReleasePublishedDocs(ctx, zone.Secure)
	if err != nil || len(pubByRel["REL-OBS-1"]) != 2 {
		t.Fatalf("expected 2 published release note receipts on REL-OBS-1, got %+v err=%v", pubByRel, err)
	}

	// 4. Background Scheduler TriggerNow + Doctor probe:
	jobSt, err := svc.Scheduler().TriggerNow(ctx, "stale_triage")
	if err != nil || jobSt.LastStatus != "ok" || jobSt.RunsTotal != 1 {
		t.Fatalf("Scheduler TriggerNow(stale_triage) failed: %+v err=%v", jobSt, err)
	}
	docRep := svc.RunDoctor(ctx, "hybrid-zones", "declared", nil, nil)
	if !docRep.TierPassed || len(docRep.Vaults) != 1 || !docRep.Vaults[0].Accessible {
		t.Fatalf("unexpected DoctorReport: %+v", docRep)
	}
}

func TestReviewRound6_CanaryCompletenessAmbiguitySchedulerToggleAndConcurrency(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// 1. Canary completeness & multi-series ambiguity checks:
	var errRateSeries atomic.Value
	errRateSeries.Store(`[{"metric":{"job":"orders"},"value":[1732800000,"0.002"]}]`)
	var p95Series atomic.Value
	p95Series.Store(`[]`) // missing p95 observation!

	promSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		q := r.URL.Query().Get("query")
		res := `[]`
		if strings.Contains(q, "5..") {
			res = errRateSeries.Load().(string)
		} else {
			res = p95Series.Load().(string)
		}
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":%s}}`, res)
	}))
	defer promSrv.Close()

	promConn, err := connector.NewPrometheusConnector(config.IntegrationProfile{
		Name:         "prom-r6",
		Provider:     "prometheus",
		Zone:         zone.Secure,
		APIBaseURL:   promSrv.URL,
		CanaryWindow: "10m",
		Metrics: map[string]config.CanaryMetricSpec{
			"error_rate": {Query: "rate(http_requests_total{status=~'5..'}[5m])", Threshold: 0.01, Direction: "max"},
			"p95_ms":     {Query: "histogram_quantile(0.95, rate(http_duration_bucket[5m]))", Threshold: 250, Direction: "max"},
		},
	}, true)
	if err != nil {
		t.Fatal(err)
	}

	deployedAt := time.Now().UTC().Add(-20 * time.Minute).Format(time.RFC3339)

	// (a) error_rate is healthy (0.002 <= 0.01), but p95_ms is empty -> MUST NOT be healthy; MUST be missing!
	repMissing, err := promConn.FetchCanaryMetrics(ctx, "REL-R6", deployedAt, "10m")
	if err != nil {
		t.Fatal(err)
	}
	if repMissing.State != delivery.CanaryMissing {
		t.Fatalf("expected CanaryMissing when p95_ms is empty despite healthy error_rate, got %+v", repMissing)
	}

	// (b) p95_ms returns multiple unaggregated time series -> MUST be ambiguous, NOT healthy!
	p95Series.Store(`[{"metric":{"instance":"a"},"value":[1732800000,"110"]},{"metric":{"instance":"b"},"value":[1732800000,"420"]}]`)
	repAmb, err := promConn.FetchCanaryMetrics(ctx, "REL-R6", deployedAt, "10m")
	if err != nil {
		t.Fatal(err)
	}
	if repAmb.State != delivery.CanaryAmbiguous {
		t.Fatalf("expected CanaryAmbiguous when PromQL returns 2 series, got %+v", repAmb)
	}

	// (c) Both configured metrics return a single valid scalar within threshold -> CanaryHealthy!
	p95Series.Store(`[{"metric":{"job":"orders"},"value":[1732800000,"145"]}]`)
	repOK, err := promConn.FetchCanaryMetrics(ctx, "REL-R6", deployedAt, "10m")
	if err != nil {
		t.Fatal(err)
	}
	if repOK.State != delivery.CanaryHealthy {
		t.Fatalf("expected CanaryHealthy when all configured metrics return single valid values within threshold, got %+v", repOK)
	}

	// 2. Scheduler started disabled (`enabled=false, running=false`), then enabled via Reconfigure -> MUST start running!
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New())
	hostCtx, cancelHost := context.WithCancel(ctx)
	defer cancelHost()

	svc.WithScheduler(app.SchedulerConfig{Enabled: false, StaleInterval: 30 * time.Millisecond})
	svc.Scheduler().Start(hostCtx, nil)
	if s0 := svc.SchedulerStatus(zone.Secure); s0.Enabled || s0.Running {
		t.Fatalf("expected disabled/stopped scheduler initially, got %+v", s0)
	}

	// Enable via Reconfigure (simulating /settings save):
	svc.WithScheduler(app.SchedulerConfig{Enabled: true, StaleInterval: 20 * time.Millisecond})
	s1 := svc.SchedulerStatus(zone.Secure)
	if !s1.Enabled || !s1.Running {
		t.Fatalf("expected enabled=true && running=true after Reconfigure, got %+v", s1)
	}
	// Disable then re-enable again:
	svc.WithScheduler(app.SchedulerConfig{Enabled: false, StaleInterval: 20 * time.Millisecond})
	if s2 := svc.SchedulerStatus(zone.Secure); s2.Enabled || s2.Running {
		t.Fatalf("expected running=false after disabling scheduler, got %+v", s2)
	}
	svc.WithScheduler(app.SchedulerConfig{Enabled: true, StaleInterval: 20 * time.Millisecond})
	if s3 := svc.SchedulerStatus(zone.Secure); !s3.Enabled || !s3.Running {
		t.Fatalf("expected running=true after re-enabling scheduler, got %+v", s3)
	}
	svc.Scheduler().Stop()

	// 3. Concurrent ApplyRuntimeConfig vs ListConnectors / ListVaults / DeploymentTier under -race:
	var wg sync.WaitGroup
	stopReaders := make(chan struct{})
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stopReaders:
					return
				default:
					_, _ = svc.ListConnectors(zone.Secure)
					_ = svc.ListVaults(zone.Secure)
					_ = svc.DeploymentTier()
					_ = svc.PersistedDeploymentTier()
					_ = svc.ConnectorProviderOrigins(zone.Secure)
				}
			}
		}()
	}
	for iter := 0; iter < 40; iter++ {
		_ = svc.ApplyRuntimeConfig(app.RuntimeConfigBundle{
			DeploymentTier: "hybrid-zones",
			Connectors:     map[string]port.ExternalConnector{"prom-r6": promConn},
			Vaults:         map[string]app.VaultConfig{"v1": {Name: "v1", Path: t.TempDir(), Zone: zone.Secure}},
		})
	}
	close(stopReaders)
	wg.Wait()

	// 4. Canary window > 24h rejected at construction and at query time:
	if _, badWinErr := connector.NewPrometheusConnector(config.IntegrationProfile{
		Name:         "prom-bad-win",
		Provider:     "prometheus",
		Zone:         zone.Secure,
		APIBaseURL:   promSrv.URL,
		CanaryWindow: "48h",
	}, true); badWinErr == nil {
		t.Fatalf("expected error for canary_window > 24h on NewPrometheusConnector")
	}
	if _, overErr := promConn.FetchCanaryMetrics(ctx, "REL-R6", deployedAt, "72h"); overErr == nil {
		t.Fatalf("expected error for windowOverride > 24h on FetchCanaryMetrics")
	}

	// 5. Scheduler Status(zone.Open) redacts LastSummary even when LastStatus == "ok":
	if _, trigErr := svc.Scheduler().TriggerNow(ctx, "stale_triage"); trigErr != nil {
		t.Fatal(trigErr)
	}
	secSched := svc.SchedulerStatus(zone.Secure)
	openSched := svc.SchedulerStatus(zone.Open)
	foundSecSummary := false
	for _, jb := range secSched.Jobs {
		if jb.Job == "stale_triage" && jb.LastSummary != "" {
			foundSecSummary = true
		}
	}
	if !foundSecSummary {
		t.Fatalf("expected non-empty LastSummary for secure viewer, got %+v", secSched)
	}
	for _, jb := range openSched.Jobs {
		if jb.LastSummary != "" {
			t.Fatalf("open scheduler status leaked summary on job %s: %q", jb.Job, jb.LastSummary)
		}
	}

	// 6. Same-zone connector selection & outbound read policy for CI, GitOps, and Canary:
	openGH, err := connector.NewExternalConnector(config.IntegrationProfile{
		Name:     "gh-open-only",
		Provider: "github",
		Zone:     zone.Open,
		Repo:     "acme/public-sdk",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	openArgo, err := connector.NewArgoCDConnector(config.IntegrationProfile{
		Name:       "argo-open-only",
		Provider:   "argocd",
		Zone:       zone.Open,
		APIBaseURL: promSrv.URL,
		App:        "public-app",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	openProm, err := connector.NewPrometheusConnector(config.IntegrationProfile{
		Name:       "prom-open-only",
		Provider:   "prometheus",
		Zone:       zone.Open,
		APIBaseURL: promSrv.URL,
		Metrics: map[string]config.CanaryMetricSpec{
			"error_rate": {Query: "rate(http_requests_total{status=~'5..'}[5m])", Threshold: 0.01, Direction: "max"},
		},
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	svc.WithConnectors(map[string]port.ExternalConnector{
		"gh-open-only":   openGH,
		"argo-open-only": openArgo,
		"prom-open-only": openProm,
	})
	secRel := delivery.Release{
		ReleaseID: "REL-SEC-ONLY",
		Version:   "v9.0.0",
		Zone:      zone.Secure,
		State:     delivery.ReleaseReleased,
		Deployment: delivery.DeploymentPlan{
			CandidateSHA:      "0123456789abcdef0123456789abcdef01234567",
			RequiredWorkflows: []string{"ci.yml"},
			GitOpsApp:         "orders-prod",
			DeployedAt:        deployedAt,
		},
	}
	ciCross, err := svc.InspectCommitCI(ctx, secRel, secRel.Deployment.CandidateSHA, zone.Secure)
	if err != nil || ciCross == nil || ciCross.Connector != "" || ciCross.OverallStatus != delivery.CIStatusMissing {
		t.Fatalf("secure release must never select open CI connector, got %+v err=%v", ciCross, err)
	}
	if goCross, gErr := svc.InspectAppGitOps(ctx, secRel, zone.Secure); gErr != nil || goCross != nil {
		t.Fatalf("secure release must never select open ArgoCD connector, got %+v err=%v", goCross, gErr)
	}
	if canCross, cErr := svc.InspectPlanCanary(ctx, secRel, zone.Secure); cErr != nil || canCross != nil {
		t.Fatalf("secure release must never select open Prometheus connector, got %+v err=%v", canCross, cErr)
	}

	// Secure connectors targeting public hosts without allow_outbound_push (or under vpc-private) MUST be blocked on read!
	secPublicGH, err := connector.NewExternalConnector(config.IntegrationProfile{
		Name:              "gh-sec-pub",
		Provider:          "github",
		Zone:              zone.Secure,
		Repo:              "acme/sec-orders",
		AllowOutboundPush: false,
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	secPublicArgo, err := connector.NewArgoCDConnector(config.IntegrationProfile{
		Name:              "argo-sec-pub",
		Provider:          "argocd",
		Zone:              zone.Secure,
		APIBaseURL:        "https://93.184.216.34",
		App:               "orders-prod",
		AllowOutboundPush: false,
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	secPublicProm, err := connector.NewPrometheusConnector(config.IntegrationProfile{
		Name:              "prom-sec-pub",
		Provider:          "prometheus",
		Zone:              zone.Secure,
		APIBaseURL:        "https://93.184.216.34",
		AllowOutboundPush: false,
		Metrics: map[string]config.CanaryMetricSpec{
			"error_rate": {Query: "up", Threshold: 1, Direction: "min"},
		},
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	svc.WithDeploymentTier("hybrid-zones").WithConnectors(map[string]port.ExternalConnector{
		"gh-sec-pub":   secPublicGH,
		"argo-sec-pub": secPublicArgo,
		"prom-sec-pub": secPublicProm,
	})
	if ciPub, _ := svc.InspectCommitCI(ctx, secRel, secRel.Deployment.CandidateSHA, zone.Secure); ciPub == nil || !strings.Contains(ciPub.Error, "allow_outbound_push") {
		t.Fatalf("expected secure CI query to public host without allow_outbound_push to be blocked, got %+v", ciPub)
	}
	if goPub, _ := svc.InspectAppGitOps(ctx, secRel, zone.Secure); goPub == nil || !strings.Contains(goPub.Error, "allow_outbound_push") {
		t.Fatalf("expected secure GitOps query to public host without allow_outbound_push to be blocked, got %+v", goPub)
	}
	if canPub, _ := svc.InspectPlanCanary(ctx, secRel, zone.Secure); canPub == nil || !strings.Contains(canPub.Error, "allow_outbound_push") {
		t.Fatalf("expected secure Canary query to public host without allow_outbound_push to be blocked, got %+v", canPub)
	}

	// 7. Confluence `_links.base` cross-origin host must be discarded in favor of configured api_base_url:
	evilConfSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"42","title":"Runbook","version":{"number":3},"body":{"storage":{"value":"<p>safe</p>"}},"_links":{"base":"https://evil.example","webui":"/pages/42"}}`))
	}))
	defer evilConfSrv.Close()
	confConn, err := connector.NewConfluenceConnector(config.IntegrationProfile{
		Name:       "conf-origin-guard",
		Provider:   "confluence",
		Zone:       zone.Secure,
		APIBaseURL: evilConfSrv.URL,
		Project:    "OPS",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := confConn.FetchDocSnapshot(ctx, "42")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(snap.URL, "evil.example") || !strings.HasPrefix(snap.URL, evilConfSrv.URL) {
		t.Fatalf("expected Confluence cross-origin _links.base to be rejected, got URL=%q (want prefix %q)", snap.URL, evilConfSrv.URL)
	}

	// 8. Confluence live drift re-check MUST enforce current outbound policy, and ValidateLedgerForTier MUST fail closed on corrupt ledger:
	var driftHits int32
	pubConfSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&driftHits, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"77","title":"Policy Doc","version":{"number":5},"body":{"storage":{"value":"<p>ok</p>"}}}`))
	}))
	defer pubConfSrv.Close()
	// Configure a public-host secure Confluence connector: initially allow_outbound_push=true for attach, then revoke to false!
	confPushAllowed, err := connector.NewConfluenceConnector(config.IntegrationProfile{
		Name:              "conf-pub-sec",
		Provider:          "confluence",
		Zone:              zone.Secure,
		APIBaseURL:        "https://wiki.atlassian.example.com",
		Project:           "OPS",
		AllowOutboundPush: true,
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	confPushRevoked, err := connector.NewConfluenceConnector(config.IntegrationProfile{
		Name:              "conf-pub-sec",
		Provider:          "confluence",
		Zone:              zone.Secure,
		APIBaseURL:        "https://wiki.atlassian.example.com",
		Project:           "OPS",
		AllowOutboundPush: false,
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	_ = confPushAllowed
	// Inject a pre-attached Confluence doc ref onto CASE-SEC-1, then switch connector to revoked outbound policy and verify zero outbound drift call:
	localConfAllow, err := connector.NewConfluenceConnector(config.IntegrationProfile{
		Name:              "conf-local",
		Provider:          "confluence",
		Zone:              zone.Secure,
		APIBaseURL:        pubConfSrv.URL,
		Project:           "OPS",
		AllowOutboundPush: true,
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.OpenCase(ctx, "CASE-SEC-DRIFT", "confluence drift policy test", zone.Secure, 30, 1.0); err != nil {
		t.Fatal(err)
	}
	svc.WithDeploymentTier("hybrid-zones").WithConnectors(map[string]port.ExternalConnector{"conf-local": localConfAllow})
	if _, err := svc.AttachConfluenceDoc(ctx, "CASE-SEC-DRIFT", "", "conf-local", "77"); err != nil {
		t.Fatal(err)
	}
	beforeHits := atomic.LoadInt32(&driftHits)
	// Swap conf-local to public revoked policy and verify zero outbound drift call:
	svc.WithConnectors(map[string]port.ExternalConnector{"conf-local": confPushRevoked})
	refs, err := svc.ListCaseDocReferences(ctx, "CASE-SEC-DRIFT", zone.Secure, true)
	if err != nil || len(refs) == 0 {
		t.Fatalf("expected stored Confluence reference to remain readable from ledger, got len=%d err=%v", len(refs), err)
	}
	if atomic.LoadInt32(&driftHits) != beforeHits {
		t.Fatalf("expected zero live Confluence drift calls when outbound policy is revoked")
	}

	corruptDir := t.TempDir()
	corruptStore, err := jsonl.New(corruptDir)
	if err != nil {
		t.Fatal(err)
	}
	corruptCaseDir := filepath.Join(corruptDir, "cases", "CASE-CORRUPT")
	if err := os.MkdirAll(corruptCaseDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(corruptCaseDir, "events.jsonl"), []byte("{not-json\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	corruptSvc := app.NewService(corruptStore, declass.New())
	if err := corruptSvc.ValidateLedgerForTier(ctx, "airgapped"); err == nil {
		t.Fatalf("expected ValidateLedgerForTier to fail closed when case ledger read fails")
	}
}
