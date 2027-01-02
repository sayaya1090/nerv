package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/connector"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func appTestClosedEvents(caseID string) []ledger.Event {
	return []ledger.Event{
		{
			Type:   ledger.HillMoved,
			CaseID: caseID,
			Zone:   zone.Secure,
			Actor:  ledger.Actor{Kind: "coordinator", ID: "test"},
			Data:   json.RawMessage(`{"from":"triage","to":"closed"}`),
		},
		{
			Type:   ledger.CaseClosed,
			CaseID: caseID,
			Zone:   zone.Secure,
			Actor:  ledger.Actor{Kind: "coordinator", ID: "test"},
			Data:   json.RawMessage(`{"resolution":"verified","merge_commit_sha":"1234567890abcdef1234567890abcdef12345678"}`),
		},
	}
}

func TestCIStatusStrictSHAMatchAndInProgressRerunPriority(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const candSHA = "aaaaaaaabbbbbbbbccccccccddddddddeeeeeeee"
	const otherBranchSHA = "ffffffff11111111222222223333333344444444"

	var rerunCompleted atomic.Bool
	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/acme/orders/branches/release/v2.0.0" {
			_ = json.NewEncoder(w).Encode(map[string]any{"commit": map[string]string{"sha": candSHA}})
			return
		}
		if r.URL.Path != "/repos/acme/orders/actions/runs" {
			http.NotFound(w, r)
			return
		}
		e2eStatus := "in_progress"
		e2eConcl := ""
		if rerunCompleted.Load() {
			e2eStatus = "completed"
			e2eConcl = "success"
		}
		// Return a mix including:
		//  1) a branch-latest `success` run on `otherBranchSHA` for `security-scan` (MUST BE IGNORED!),
		//  2) an older `success` run (#101) AND a newer re-run (#102) on `candSHA` for `e2e.yml` (MUST REPORT `running` while #102 is active!),
		//  3) a `completed/success` run (#100) on `candSHA` for `ci.yml`.
		_ = json.NewEncoder(w).Encode(map[string]any{
			"workflow_runs": []map[string]any{
				{
					"id": 999, "name": "security-scan", "path": ".github/workflows/security.yml",
					"head_sha": otherBranchSHA, "status": "completed", "conclusion": "success",
					"html_url":   "https://github.com/acme/orders/actions/runs/999",
					"updated_at": "2026-11-28T10:00:00Z",
					"repository": map[string]any{"full_name": "acme/orders"},
				},
				{
					"id": 100, "name": "Build & Test", "path": ".github/workflows/ci.yml",
					"head_sha": candSHA, "status": "completed", "conclusion": "success",
					"html_url":   "https://github.com/acme/orders/actions/runs/100",
					"updated_at": "2026-11-28T09:05:00Z",
					"repository": map[string]any{"full_name": "acme/orders"},
				},
				{
					"id": 101, "name": "E2E Canary", "path": ".github/workflows/e2e.yml",
					"head_sha": candSHA, "status": "completed", "conclusion": "success", "run_attempt": 1,
					"html_url":   "https://github.com/acme/orders/actions/runs/101",
					"updated_at": "2026-11-28T09:10:00Z",
					"repository": map[string]any{"full_name": "acme/orders"},
				},
				{
					"id": 102, "name": "E2E Canary", "path": ".github/workflows/e2e.yml",
					"head_sha": candSHA, "status": e2eStatus, "conclusion": e2eConcl, "run_attempt": 2,
					"html_url":   "https://github.com/acme/orders/actions/runs/102",
					"updated_at": "2026-11-28T09:20:00Z",
					"repository": map[string]any{"full_name": "acme/orders"},
				},
			},
		})
	}))
	defer ghSrv.Close()

	glSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/statuses") {
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": 10, "sha": candSHA, "name": "unit-test", "status": "success", "target_url": "https://gitlab.example.com/acme/pay/-/jobs/10", "finished_at": "2026-11-28T08:00:00Z"},
				{"id": 11, "sha": candSHA, "name": "unit-test", "status": "running", "target_url": "https://gitlab.example.com/acme/pay/-/jobs/11", "created_at": "2026-11-28T08:15:00Z"},
				{"id": 12, "sha": otherBranchSHA, "name": "lint", "status": "success", "target_url": "https://gitlab.example.com/acme/pay/-/jobs/12"},
			})
			return
		}
		_ = json.NewEncoder(w).Encode([]any{})
	}))
	defer glSrv.Close()

	ghConn, err := connector.NewExternalConnector(config.IntegrationProfile{
		Name:              "gh-orders",
		Provider:          "github",
		Repo:              "acme/orders",
		Zone:              zone.Secure,
		APIBaseURL:        ghSrv.URL,
		RequiredWorkflows: []string{"ci.yml", "e2e.yml", "security-scan"},
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	glConn, err := connector.NewGitLabConnector(config.IntegrationProfile{
		Name:              "gl-pay",
		Provider:          "gitlab",
		Repo:              "acme/pay",
		Zone:              zone.Secure,
		APIBaseURL:        glSrv.URL,
		RequiredWorkflows: []string{"unit-test", "lint"},
	}, true)
	if err != nil {
		t.Fatal(err)
	}

	// Verify GitLab connector directly: re-run #11 is `running` (not `passed` from #10!), and `lint` on otherBranchSHA is `missing`!
	glChecks, err := glConn.FetchCommitCIStatus(ctx, candSHA, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(glChecks) != 2 || glChecks[0].Status != delivery.CIStatusRunning || glChecks[0].RunID != "11" || glChecks[1].Status != delivery.CIStatusMissing {
		t.Fatalf("unexpected GitLab CI checks: %+v", glChecks)
	}

	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New()).WithConnectors(map[string]port.ExternalConnector{
		"gh-orders": ghConn,
		"gl-pay":    glConn,
	})
	svc.WithProjects(map[string]delivery.Project{"orders": {Zone: zone.Secure, BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}}})
	if _, err := svc.PlanRelease(ctx, delivery.Release{ProjectID: "orders",
		ReleaseID:   "REL-CI-1",
		Version:     "v2.0.0",
		Title:       "CI SHA 바인딩 검증",
		Zone:        zone.Secure,
		FreezeDate:  "2026-11-28",
		ReleaseDate: "2026-11-29",
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "m1", Title: "통합 검증", OwnerSeat: "qa", PlannedDate: "2026-11-28", Status: delivery.MilestonePassed},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:       delivery.EnvProduction,
			Strategy:          delivery.StrategyRolling,
			PlannedWindow:     "2026-11-29T02:00Z",
			CandidateSHA:      candSHA,
			Connector:         "gh-orders",
			RequiredWorkflows: []string{"ci.yml", "e2e.yml", "security-scan"},
			RollbackRef:       "v1.9.9",
		},
	}); err != nil {
		t.Fatal(err)
	}

	rep, err := svc.InspectReleaseCI(ctx, "REL-CI-1", zone.Secure)
	if err != nil || rep == nil {
		t.Fatalf("InspectReleaseCI err=%v rep=%v", err, rep)
	}
	// Because security-scan only passed on otherBranchSHA, it MUST be `missing` on candSHA;
	// and because e2e.yml has active re-run #102, e2e.yml MUST be `running` (overall `running` takes precedence over `missing` when non-failed)!
	if rep.OverallStatus != delivery.CIStatusRunning {
		t.Fatalf("expected overall running while re-run #102 is in_progress, got %s (%+v)", rep.OverallStatus, rep.Checks)
	}
	byWF := make(map[string]delivery.CIWorkflowCheck)
	for _, c := range rep.Checks {
		byWF[c.Workflow] = c
	}
	if byWF["ci.yml"].Status != delivery.CIStatusPassed || byWF["e2e.yml"].Status != delivery.CIStatusRunning || byWF["e2e.yml"].RunID != "102" || byWF["security-scan"].Status != delivery.CIStatusMissing {
		t.Fatalf("unexpected per-workflow CI checks: %+v", byWF)
	}

	// Open viewer MUST NOT be able to inspect secure release CI!
	if _, oErr := svc.InspectReleaseCI(ctx, "REL-CI-1", zone.Open); oErr == nil {
		t.Fatal("open reader must not read secure release CI status")
	}

	// Once re-run #102 finishes and we narrow required workflows to ci.yml + e2e.yml, overall status becomes `passed`.
	rerunCompleted.Store(true)
	rep2, err := svc.InspectCommitCI(ctx, delivery.Release{
		ReleaseID: "REL-CI-1",
		Zone:      zone.Secure,
		Deployment: delivery.DeploymentPlan{
			Connector:         "gh-orders",
			RequiredWorkflows: []string{"ci.yml", "e2e.yml"},
		},
	}, candSHA, zone.Secure)
	if err != nil || rep2 == nil || rep2.OverallStatus != delivery.CIStatusPassed {
		t.Fatalf("expected overall passed once both required workflows succeeded on candSHA, got %+v (err=%v)", rep2, err)
	}
}

func TestVaultMarkdownAndConfluenceDriftSeparationAndRetroExport(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var confVersion atomic.Int32
	confVersion.Store(12)
	confSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ver := confVersion.Load()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":    "983041",
			"title": "장애 대응 및 카나리 배포 런북",
			"version": map[string]any{
				"number": ver,
			},
			"body": map[string]any{
				"storage": map[string]any{
					"value": "<p>카나리 10% 관측 시간: " + map[bool]string{true: "30분", false: "15분"}[ver > 12] + "</p>",
				},
			},
			"_links": map[string]any{
				"webui": "/spaces/OPS/pages/983041",
			},
		})
	}))
	defer confSrv.Close()

	confConn, err := connector.NewConfluenceConnector(config.IntegrationProfile{
		Name:       "ops-wiki",
		Provider:   "confluence",
		Zone:       zone.Secure,
		APIBaseURL: confSrv.URL,
	}, true)
	if err != nil {
		t.Fatal(err)
	}

	secVaultDir := filepath.Join(t.TempDir(), "secure-vault")
	openVaultDir := filepath.Join(t.TempDir(), "open-vault")
	if err := os.MkdirAll(filepath.Join(secVaultDir, "adr"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(openVaultDir, 0o700); err != nil {
		t.Fatal(err)
	}
	adrPath := filepath.Join(secVaultDir, "adr", "004-batch-orders.md")
	if err := os.WriteFile(adrPath, []byte("---\ntitle: 주문 배치 조회 전환 ADR\nversion: v1\n---\n# 배경\n단건 루프 쿼리를 IN 배치로 전환한다.\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New()).
		WithConnectors(map[string]port.ExternalConnector{"ops-wiki": confConn}).
		WithVaults(map[string]app.VaultConfig{
			"sec-notes":  {Name: "sec-notes", Path: secVaultDir, Zone: zone.Secure},
			"open-notes": {Name: "open-notes", Path: openVaultDir, Zone: zone.Open},
		})

	if _, err := svc.OpenCase(ctx, "CASE-DOC-1", "주문 배치 조회 및 배포 런북 확인", zone.Secure, 30, 5.0); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.OpenCase(ctx, "CASE-OPEN-1", "공개 가격표 조사", zone.Open, 20, 2.0); err != nil {
		t.Fatal(err)
	}

	// 1. Path traversal outside vault root MUST be rejected!
	if _, err := svc.AttachVaultDoc(ctx, "CASE-DOC-1", "", "sec-notes", "../escape.md"); !errors.Is(err, app.ErrVaultPathEscape) {
		t.Fatalf("expected ErrVaultPathEscape on .. traversal, got %v", err)
	}
	// 2. Attaching a secure vault note to an open case MUST fail closed (`ErrZoneWriteDownDenied`)!
	if _, err := svc.AttachVaultDoc(ctx, "CASE-OPEN-1", "", "sec-notes", "adr/004-batch-orders.md"); !errors.Is(err, zone.ErrZoneWriteDownDenied) {
		t.Fatalf("expected ErrZoneWriteDownDenied attaching secure vault doc to open case, got %v", err)
	}

	// 3. Request a decision on CASE-DOC-1 and attach BOTH Obsidian ADR and Confluence Runbook (v12).
	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:   "REL-DOC-1",
		Version:     "v1.2.0",
		Title:       "주문 배치 배포",
		Zone:        zone.Secure,
		FreezeDate:  "2026-11-28",
		ReleaseDate: "2026-11-29",
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "m1", Title: "회귀 검증", OwnerSeat: "qa", PlannedDate: "2026-11-28", Status: delivery.MilestonePassed},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:   delivery.EnvProduction,
			Strategy:      delivery.StrategyCanary,
			PlannedWindow: "2026-11-29T03:00Z",
			CandidateSHA:  "1234567890abcdef1234567890abcdef12345678",
			RollbackRef:   "v1.1.9",
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RequestDeployApprovalWithCandidate(ctx, "CASE-DOC-1", "dec_deploy_doc1", "REL-DOC-1", "1234567890abcdef1234567890abcdef12345678"); err != nil {
		t.Fatal(err)
	}

	vaultRef, err := svc.AttachVaultDoc(ctx, "CASE-DOC-1", "", "sec-notes", "adr/004-batch-orders.md")
	if err != nil {
		t.Fatal(err)
	}
	if vaultRef.Authority != delivery.DocAuthorityReferenceOnly || !vaultRef.ExternalSourced || vaultRef.ReviewedVersion != "v1" {
		t.Fatalf("unexpected vaultRef metadata: %+v", vaultRef)
	}

	confRef, err := svc.AttachConfluenceDoc(ctx, "CASE-DOC-1", "dec_deploy_doc1", "ops-wiki", "983041")
	if err != nil {
		t.Fatal(err)
	}
	if confRef.Authority != delivery.DocAuthorityReferenceOnly || confRef.ReviewedVersion != "12" {
		t.Fatalf("expected pinned Confluence version 12 with reference_only authority, got %+v", confRef)
	}

	// 4. Mutate Confluence runbook to version 13 BEFORE approval -> Drift MUST show `"검토한 버전 12 / 현재 버전 13"`
	//    while preserving the pinned `ReviewedVersion == "12"` and original `SnapshotExcerpt`!
	confVersion.Store(13)
	refsBefore, err := svc.ListCaseDocReferences(ctx, "CASE-DOC-1", zone.Secure, true)
	if err != nil || len(refsBefore) != 2 {
		t.Fatalf("ListCaseDocReferences err=%v len=%d", err, len(refsBefore))
	}
	gotConf := refsBefore[1]
	if !gotConf.Drifted || gotConf.DriftNotice != "검토한 버전 12 / 현재 버전 13" || gotConf.ReviewedVersion != "12" || !strings.Contains(gotConf.SnapshotExcerpt, "15분") {
		t.Fatalf("expected exact drift notice '검토한 버전 12 / 현재 버전 13' with immutable v12 snapshot, got %+v", gotConf)
	}

	// 5. Exporting retrospective BEFORE case is closed MUST fail!
	if _, err := svc.ExportCaseRetrospective(ctx, "CASE-DOC-1", "sec-notes"); !errors.Is(err, app.ErrCaseNotClosedForRetro) {
		t.Fatalf("expected ErrCaseNotClosedForRetro on active case, got %v", err)
	}

	// 6. Resolve decision & close case, then mutate Vault file & Confluence to v14:
	//    resolved decision's recorded reference MUST NOT report drift or alter past evidence,
	//    and exporting secure case to open vault MUST fail (`ErrZoneWriteDownDenied`) while secure vault succeeds!
	evRec, err := svc.InspectDecisionEvidence(ctx, "CASE-DOC-1", "dec_deploy_doc1", "cli")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.ResolveDecisionVerified(ctx, "CASE-DOC-1", "dec_deploy_doc1", "approve_deploy", evRec.EvidenceToken, "cli"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendCase(ctx, "CASE-DOC-1", appTestClosedEvents("CASE-DOC-1")...); err != nil {
		t.Fatal(err)
	}
	confVersion.Store(14)
	if err := os.WriteFile(adrPath, []byte("---\ntitle: 주문 배치 조회 전환 ADR\nversion: v2\n---\n사후 편집된 메모\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	refsAfterClose, err := svc.ListCaseDocReferences(ctx, "CASE-DOC-1", zone.Secure, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range refsAfterClose {
		if r.Drifted {
			t.Fatalf("closed case / resolved decision must freeze historical reviewed evidence without live drift mutation: %+v", r)
		}
	}

	if _, err := svc.ExportCaseRetrospective(ctx, "CASE-DOC-1", "open-notes"); !errors.Is(err, zone.ErrZoneWriteDownDenied) {
		t.Fatalf("expected ErrZoneWriteDownDenied exporting secure case to open vault, got %v", err)
	}
	retro, err := svc.ExportCaseRetrospective(ctx, "CASE-DOC-1", "sec-notes")
	if err != nil {
		t.Fatal(err)
	}
	retroBytes, err := os.ReadFile(filepath.Join(secVaultDir, filepath.FromSlash(retro.RelPath)))
	if err != nil {
		t.Fatal(err)
	}
	retroText := string(retroBytes)
	if !strings.Contains(retroText, `authority: "retrospective_draft"`) ||
		!strings.Contains(retroText, "[[adr/004-batch-orders|주문 배치 조회 전환 ADR]]") ||
		!strings.Contains(retroText, "고정 버전 `12`") {
		t.Fatalf("unexpected exported Obsidian retrospective Markdown:\n%s", retroText)
	}
}
