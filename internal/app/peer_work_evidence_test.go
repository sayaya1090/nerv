package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestBuildPeerHandoffPrompt_TemplateAndConsultMode(t *testing.T) {
	t.Parallel()
	base := app.PeerWork{From: "owner", Request: "테스트 검증", Expected: "PASS 여부"}
	for _, kind := range []string{"", "verify", "implement"} {
		p := base
		p.Kind = kind
		prompt := app.BuildPeerHandoffPrompt("CASE-child", "CASE-parent", p)
		for _, want := range []string{
			"결론 (Conclusion)",
			"변경·산출물 (Changes)",
			"검증 증빙 (Evidence)",
			"제약·미검증 사항 (Limitations)",
		} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("kind=%q expected template section %q in prompt: %s", kind, want, prompt)
			}
		}
	}

	consult := base
	consult.Kind = "consult"
	consultPrompt := app.BuildPeerHandoffPrompt("CASE-child", "CASE-parent", consult)
	if strings.Contains(consultPrompt, "[표준 회신 형식]") {
		t.Fatalf("consult handoff without evidence_required must not force heavy template: %s", consultPrompt)
	}

	consultReq := consult
	consultReq.EvidenceRequired = true
	if !strings.Contains(app.BuildPeerHandoffPrompt("CASE-child", "CASE-parent", consultReq), "[표준 회신 형식]") {
		t.Fatal("consult handoff with evidence_required=true must include standard template")
	}
}

func TestBuildPeerObservedEvidence_DiffStatToolsCapAndRedaction(t *testing.T) {
	t.Parallel()
	secret := "sk-super-secret-9999"
	stream := strings.Join([]string{
		`{"todos":[{"content":"test","status":"done"}]}`,
		"[thinking] internal thought should be skipped",
		"[tool] run_command go test ./... --token=" + secret,
		"[tool] read_file internal/app/peer_work.go",
		"--- PASS: TestFoo (0.02s)",
		"ok  \tgithub.com/sayaya1090/nerv/internal/app\t0.15s",
		"leaked=" + secret,
	}, "\n")
	diffStat := " internal/app/peer_work.go | 12 +++++++++---\n secret=" + secret

	redact := func(s string) string { return strings.ReplaceAll(s, secret, "[REDACTED]") }
	obs := app.BuildPeerObservedEvidence("CASE-peer-1", "base111", "head222", diffStat, stream, redact)
	if obs == nil {
		t.Fatal("expected non-nil PeerObservedEvidence")
	}
	if obs.ChildCase != "CASE-peer-1" || obs.BaseRevision != "base111" || obs.CommitSHA != "head222" {
		t.Fatalf("unexpected revision metadata: %+v", obs)
	}
	if len(obs.ToolCalls) != 2 {
		t.Fatalf("expected 2 tool calls, got %+v", obs.ToolCalls)
	}
	if !strings.Contains(obs.OutputSample, "PASS: TestFoo") {
		t.Fatalf("expected PASS line in output sample, got %q", obs.OutputSample)
	}
	raw, _ := json.Marshal(obs)
	if strings.Contains(string(raw), secret) {
		t.Fatalf("secret leaked into PeerObservedEvidence: %s", string(raw))
	}

	// Verify overall size cap and Truncated flag on huge streams.
	var huge strings.Builder
	for i := 0; i < 80; i++ {
		fmt.Fprintf(&huge, "[tool] run_command step-%d %s\n", i, strings.Repeat("x", 150))
		fmt.Fprintf(&huge, "PASS step-%d %s\n", i, strings.Repeat("y", 200))
	}
	capped := app.BuildPeerObservedEvidence("CASE-peer-huge", "aaa", "bbb", strings.Repeat("file.go | 1 +\n", 200), huge.String(), nil)
	encoded, err := json.Marshal(capped)
	if err != nil {
		t.Fatal(err)
	}
	if len(encoded) > 3584 {
		t.Fatalf("expected PeerObservedEvidence JSON <= 3584 bytes, got %d", len(encoded))
	}
	if !capped.Truncated {
		t.Fatalf("expected Truncated=true on oversized observed evidence, got %+v", capped)
	}
}

func TestEvaluatePeerEvidence_KindAndEvidenceRequired(t *testing.T) {
	t.Parallel()

	// 1. verify with bare summary and no observed execution -> evidence_missing=true
	pVerifyMissing := app.PeerWork{Kind: "verify", Result: "잘 되는 것 같습니다."}
	app.EvaluatePeerEvidence(&pVerifyMissing)
	if !pVerifyMissing.EvidenceMissing || pVerifyMissing.EvidenceWarning == "" {
		t.Fatalf("expected evidence_missing=true for verify without evidence, got %+v", pVerifyMissing)
	}

	// 2. verify with "해당 없음" only in Evidence section and no observed execution -> evidence_missing=true
	pVerifyNA := app.PeerWork{Kind: "verify", Result: "### 결론 (Conclusion)\n완료\n### 검증 증빙 (Evidence)\n- 해당 없음"}
	app.EvaluatePeerEvidence(&pVerifyNA)
	if !pVerifyNA.EvidenceMissing {
		t.Fatalf("expected evidence_missing=true when Evidence section only says 해당 없음, got %+v", pVerifyNA)
	}

	// 3. verify with substantive Evidence section -> evidence_missing=false
	pVerifyOK := app.PeerWork{Kind: "verify", Result: "### 결론 (Conclusion)\n완료\n### 검증 증빙 (Evidence)\n- `go test ./...` -> PASS (0.3s)"}
	app.EvaluatePeerEvidence(&pVerifyOK)
	if pVerifyOK.EvidenceMissing || pVerifyOK.EvidenceWarning != "" {
		t.Fatalf("expected evidence_missing=false when Evidence section is present, got %+v", pVerifyOK)
	}

	// 4. implement with observed diff_stat/tool calls -> evidence_missing=false
	pImplObs := app.PeerWork{
		Kind:     "implement",
		Result:   "수정 완료했습니다.",
		Observed: &app.PeerObservedEvidence{DiffStat: " a.go | 3 +++", ToolCalls: []string{"[tool] edit_file a.go"}},
	}
	app.EvaluatePeerEvidence(&pImplObs)
	if pImplObs.EvidenceMissing {
		t.Fatalf("expected observed evidence to satisfy implement requirement, got %+v", pImplObs)
	}

	// 5. consult with bare summary -> evidence_missing=false
	pConsult := app.PeerWork{Kind: "consult", Result: "A안이 더 단순합니다."}
	app.EvaluatePeerEvidence(&pConsult)
	if pConsult.EvidenceMissing {
		t.Fatalf("consult handoff must not require evidence, got %+v", pConsult)
	}

	// 6. evidence_required=true overrides omitted kind
	pExplicit := app.PeerWork{EvidenceRequired: true, Result: "확인 완료"}
	app.EvaluatePeerEvidence(&pExplicit)
	if !pExplicit.EvidenceMissing {
		t.Fatalf("expected evidence_required=true to flag missing evidence, got %+v", pExplicit)
	}

	// 7. failed handoff does not emit misleading evidence_missing
	pFailed := app.PeerWork{Kind: "verify", Failed: true, Result: "timeout"}
	app.EvaluatePeerEvidence(&pFailed)
	if pFailed.EvidenceMissing {
		t.Fatalf("failed handoff must not set evidence_missing, got %+v", pFailed)
	}
}

func TestPeerWorkEndToEndAttachesObservedDiffStatAndEvidenceFlag(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	repo, _ := initBillingRepo(t)
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cells, err := cell.NewMultiRepoProvider(map[string]string{"billing": repo}, "billing", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(store, declass.New()).WithRepositoryPorts(gitrepo.Local()).
		WithHomeDir(t.TempDir()).
		WithRepos(map[string]string{"billing": repo}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })

	var delivered []app.PeerWork
	ownerCalls := 0
	adapter := &peerTestDelegate{multiSeatStepFakeDelegate: multiSeatStepFakeDelegate{delegate: "magi"}}
	adapter.run = func(runCtx context.Context, r port.ExecuteRequest) (port.RunOutput, error) {
		switch r.Task.Seat {
		case "peer-impl":
			if !strings.Contains(r.DirectPrompt, "[표준 회신 형식]") {
				return port.RunOutput{}, fmt.Errorf("missing standard reply template in peer-impl prompt")
			}
			if r.OnOutput != nil {
				r.OnOutput("[tool] edit_file services/feature.txt\nPASS: TestFeature\n")
			}
			if err := os.WriteFile(filepath.Join(r.CellPath, "services", "feature.txt"), []byte("implemented\n"), 0o600); err != nil {
				return port.RunOutput{}, err
			}
			return port.RunOutput{Text: "### 결론 (Conclusion)\n완료\n### 검증 증빙 (Evidence)\n- PASS: TestFeature", TokensUsed: 50, DurationMS: 10}, nil
		case "peer-bare":
			// No tool output, no file change, bare summary -> must trigger evidence_missing=true
			return port.RunOutput{Text: "아마 괜찮을 것 같습니다.", TokensUsed: 20, DurationMS: 5}, nil
		}

		ownerCalls++
		if ownerCalls == 1 {
			tool := port.CasePeerTools(runCtx)
			args1, _ := json.Marshal(map[string]any{
				"key":      "impl-1",
				"seat":     "peer-impl",
				"kind":     "implement",
				"request":  "기능 파일 추가",
				"expected": "파일 추가 및 테스트 증빙",
			})
			if _, err := tool(runCtx, "request_work", args1); err != nil {
				return port.RunOutput{}, err
			}
			args2, _ := json.Marshal(map[string]any{
				"key":      "verify-bare",
				"seat":     "peer-bare",
				"kind":     "verify",
				"request":  "회귀 검증",
				"expected": "실행 증빙",
			})
			if _, err := tool(runCtx, "request_work", args2); err != nil {
				return port.RunOutput{}, err
			}
			return port.RunOutput{Text: "위임 완료"}, nil
		}
		var pw app.PeerWork
		_, raw, _ := strings.Cut(r.DirectPrompt, "\n")
		if err := json.Unmarshal([]byte(raw), &pw); err != nil {
			return port.RunOutput{}, err
		}
		delivered = append(delivered, pw)
		return port.RunOutput{Text: "수신 확인"}, nil
	}

	svc.WithExecutionEngine(cells, &stepTestRunner{}, map[string]port.DelegateAdapter{"magi": adapter})
	ep := zone.EndpointProfile{Name: "corp", Zone: zone.Secure, Harnesses: []string{"magi"}, BaseURL: "http://127.0.0.1:8080/v1", FallbackModel: "m1", ApprovedForSecure: true}
	svc.WithEndpoints([]zone.EndpointProfile{ep})
	for _, seatID := range []string{"owner", "peer-impl", "peer-bare"} {
		if err := svc.ProvisionSeat(ctx, archetype.Seat{
			SeatID: seatID, ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure,
			RepoID: "billing", Delegate: "magi", EndpointProfile: "corp", Model: "m1",
			AllowedNamespaces: []string{"services/**"},
		}, ep); err != nil {
			t.Fatal(err)
		}
	}
	c, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID: "CASE-EVIDENCE-E2E", Goal: "핸드오프 증빙 첨부 검증",
		AssignedSeat: "owner", AssignedSession: "owner-session", Zone: zone.Secure,
		MaxMinutes: 3, MaxCostUSD: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{CaseID: c.ID}); err != nil {
		t.Fatalf("SolveCaseAutonomously: %v", err)
	}
	if len(delivered) != 2 {
		t.Fatalf("expected 2 delivered peer works, got %d (%+v)", len(delivered), delivered)
	}
	bySeat := map[string]app.PeerWork{}
	for _, pw := range delivered {
		bySeat[pw.To] = pw
	}

	impl := bySeat["peer-impl"]
	if impl.EvidenceMissing {
		t.Fatalf("expected peer-impl evidence_missing=false, got %+v", impl)
	}
	if impl.Observed == nil || impl.Observed.ChildCase == "" || impl.Observed.CommitSHA == "" || !strings.Contains(impl.Observed.DiffStat, "feature.txt") || len(impl.Observed.ToolCalls) == 0 {
		t.Fatalf("expected peer-impl Observed evidence with child_case, commit_sha, diff_stat, tool_calls, got %+v", impl.Observed)
	}

	bare := bySeat["peer-bare"]
	if !bare.EvidenceMissing || bare.EvidenceWarning == "" {
		t.Fatalf("expected peer-bare verify handoff without evidence to set evidence_missing=true, got %+v", bare)
	}
}
