package app_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func encodeHyphenPathForTest(p string) string {
	var b strings.Builder
	for _, r := range p {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

func TestHarnessResumeSessionsDiscoveryTranscriptAndZoneIsolation(t *testing.T) {
	ctx := context.Background()
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	magiData := filepath.Join(fakeHome, "magi-data")
	codexHome := filepath.Join(fakeHome, "codex-home")
	claudeCfg := filepath.Join(fakeHome, "claude-cfg")
	agyData := filepath.Join(fakeHome, "agy-data")
	opencodeData := filepath.Join(fakeHome, "opencode-data")
	t.Setenv("MAGI_DATA_DIR", magiData)
	t.Setenv("CODEX_HOME", codexHome)
	t.Setenv("CLAUDE_CONFIG_DIR", claudeCfg)
	t.Setenv("AGY_DATA_DIR", agyData)
	t.Setenv("OPENCODE_DATA_DIR", opencodeData)

	repoA := filepath.Join(fakeHome, "repos", "alpha")
	repoB := filepath.Join(fakeHome, "repos", "beta")
	repoSpace := filepath.Join(fakeHome, "repos", "Client Portal")
	if err := os.MkdirAll(repoA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repoB, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repoSpace, 0o755); err != nil {
		t.Fatal(err)
	}
	realRepoA, _ := filepath.EvalSymlinks(repoA)
	realRepoB, _ := filepath.EvalSymlinks(repoB)
	realRepoSpace, _ := filepath.EvalSymlinks(repoSpace)

	// 1. Seed magi sessions (1 top-level on repoA, 1 child subagent on repoA that MUST be hidden, 1 on repoB):
	magiProjA := filepath.Join(magiData, "projects", encodeHyphenPathForTest(realRepoA))
	if err := os.MkdirAll(magiProjA, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(magiProjA, "s_top_alpha_1.jsonl"), []byte(
		`{"seq":1,"sessionId":"s_top_alpha_1","type":"session.created","ts":"2026-11-29T08:00:00Z","data":{"workdir":"`+realRepoA+`","agent":"coder"}}`+"\n"+
			`{"seq":2,"sessionId":"s_top_alpha_1","type":"prompt.submitted","ts":"2026-11-29T08:01:00Z","data":{"messageId":"m1","parts":[{"kind":"text","text":"캐시 레이스 조건 분석해줘"}]}}`+"\n"+
			`{"seq":3,"sessionId":"s_top_alpha_1","type":"part.appended","ts":"2026-11-29T08:01:05Z","data":{"messageId":"m2","role":"assistant","part":{"kind":"text","text":"L2 캐시 무효화 순서에서 경합이 발생합니다."}}}`+"\n",
	), 0o600)
	_ = os.WriteFile(filepath.Join(magiProjA, "s_child_subagent.jsonl"), []byte(
		`{"seq":1,"sessionId":"s_child_subagent","type":"session.created","ts":"2026-11-29T08:02:00Z","data":{"workdir":"`+realRepoA+`","parent":"s_top_alpha_1"}}`+"\n",
	), 0o600)

	// 1b. Seed Magi shared sessions/ directory (P1-1 regression):
	//   - s_shared_unattributed: NO workdir/project -> MUST NOT leak into alpha-magi list, transcript, or prompt context!
	//   - s_shared_beta: workdir=realRepoB -> MUST NOT leak into alpha-magi!
	//   - s_shared_alpha: workdir=realRepoA -> MUST appear in alpha-magi and load transcript cleanly!
	magiShared := filepath.Join(magiData, "sessions")
	if err := os.MkdirAll(magiShared, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(magiShared, "s_shared_unattributed.jsonl"), []byte(
		`{"seq":1,"sessionId":"s_shared_unattributed","type":"prompt.submitted","ts":"2026-11-29T08:05:00Z","data":{"messageId":"mu1","parts":[{"kind":"text","text":"출처 미상 민감 대화"}]}}`+"\n"+
			`{"seq":2,"sessionId":"s_shared_unattributed","type":"part.appended","ts":"2026-11-29T08:05:05Z","data":{"messageId":"mu2","role":"assistant","part":{"kind":"text","text":"절대 다른 저장소에 노출되면 안 되는 응답"}}}`+"\n",
	), 0o600)
	_ = os.WriteFile(filepath.Join(magiShared, "s_shared_beta.jsonl"), []byte(
		`{"seq":1,"sessionId":"s_shared_beta","type":"session.created","ts":"2026-11-29T08:06:00Z","data":{"workdir":"`+realRepoB+`"}}`+"\n"+
			`{"seq":2,"sessionId":"s_shared_beta","type":"prompt.submitted","ts":"2026-11-29T08:06:01Z","data":{"messageId":"mb1","parts":[{"kind":"text","text":"베타 저장소 전용 대화"}]}}`+"\n",
	), 0o600)
	_ = os.WriteFile(filepath.Join(magiShared, "s_shared_alpha.jsonl"), []byte(
		`{"seq":1,"sessionId":"s_shared_alpha","type":"prompt.submitted","ts":"2026-11-29T08:07:00Z","data":{"messageId":"ma1","parts":[{"kind":"text","text":"공용 폴더 알파 대화"}]}}`+"\n"+
			`{"seq":2,"sessionId":"s_shared_alpha","type":"session.created","ts":"2026-11-29T08:07:01Z","data":{"workdir":"`+realRepoA+`"}}`+"\n"+
			`{"seq":3,"sessionId":"s_shared_alpha","type":"part.appended","ts":"2026-11-29T08:07:02Z","data":{"messageId":"ma2","role":"assistant","part":{"kind":"text","text":"저장소 일치가 확인된 공용 알파 응답입니다."}}}`+"\n",
	), 0o600)

	// 2. Seed codex sessions (1 on repoA, 1 on repoB):
	cdxDir := filepath.Join(codexHome, "sessions", "2026", "11", "29")
	if err := os.MkdirAll(cdxDir, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(codexHome, "session_index.jsonl"), []byte(
		`{"id":"01a21ff7-1111-2222-3333-444455556666","thread_name":"프록시 인증 범위 점검","updated_at":"2026-11-29T09:00:00Z"}`+"\n",
	), 0o600)
	_ = os.WriteFile(filepath.Join(cdxDir, "rollout-01a21ff7-1111-2222-3333-444455556666.jsonl"), []byte(
		`{"type":"session_meta","payload":{"id":"01a21ff7-1111-2222-3333-444455556666","cwd":"`+realRepoA+`"}}`+"\n"+
			`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"프록시 인증 범위 점검해줘"}]}}`+"\n"+
			`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"주 엔드포인트 원본 일치 시에만 헤더를 부여합니다."}]}}`+"\n",
	), 0o600)
	_ = os.WriteFile(filepath.Join(cdxDir, "rollout-other-repo.jsonl"), []byte(
		`{"type":"session_meta","payload":{"id":"01a21ff7-9999-9999-9999-999999999999","cwd":"`+realRepoB+`"}}`+"\n",
	), 0o600)

	// 3. Seed claude sessions (1 top-level on repoA, 1 agent-* subagent):
	clProjA := filepath.Join(claudeCfg, "projects", encodeHyphenPathForTest(realRepoA))
	if err := os.MkdirAll(clProjA, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(clProjA, "cl-sess-77.jsonl"), []byte(
		`{"sessionId":"cl-sess-77","type":"user","message":{"content":"원장 시퀀스 검증"}}`+"\n"+
			`{"sessionId":"cl-sess-77","type":"assistant","message":{"content":[{"type":"text","text":"AppendCaseIfSeq로 중복 생성을 차단했습니다."}]}}`+"\n",
	), 0o600)
	_ = os.WriteFile(filepath.Join(clProjA, "agent-sub1.jsonl"), []byte(
		`{"sessionId":"agent-sub1","isSidechain":true,"type":"user","message":{"content":"sub"}}`+"\n",
	), 0o600)

	// 4. Seed agy & opencode SQLite DBs if sqlite3 CLI is available:
	hasSQLite := false
	if sqliteBin, lErr := exec.LookPath("sqlite3"); lErr == nil {
		hasSQLite = true
		_ = os.MkdirAll(agyData, 0o700)
		agyDB := filepath.Join(agyData, "conversation_summaries.db")
		encodedSpaceURI := "file://" + strings.ReplaceAll(filepath.ToSlash(realRepoSpace), " ", "%20")
		_ = exec.Command(sqliteBin, agyDB,
			"CREATE TABLE conversation_summaries (conversation_id text PRIMARY KEY, title text, preview text, last_modified_time text, workspace_uris text, parent_conversation_id text, nesting_depth int, killed int);"+
				"INSERT INTO conversation_summaries VALUES ('agy-conv-1','UI 스캔라인 레이어 조정','','2026-11-29T09:10:00Z','[\"file://"+filepath.ToSlash(realRepoA)+"\"]','',0,0);"+
				"INSERT INTO conversation_summaries VALUES ('agy-multi-ab','다중 저장소 대화','','2026-11-29T09:10:15Z','[\"file://"+filepath.ToSlash(realRepoA)+"\",\"file://"+filepath.ToSlash(realRepoB)+"\"]','',0,0);"+
				"INSERT INTO conversation_summaries VALUES ('agy-space-1','공백 경로 포털 점검','','2026-11-29T09:10:20Z','[\""+encodedSpaceURI+"\"]','',0,0);"+
				"INSERT INTO conversation_summaries VALUES ('agy-beta-1','베타 대화','','2026-11-29T09:10:30Z','[\"file://"+filepath.ToSlash(realRepoB)+"\"]','',0,0);"+
				"INSERT INTO conversation_summaries VALUES ('agy-child-1','sub','','2026-11-29T09:11:00Z','[\"file://"+filepath.ToSlash(realRepoA)+"\"]','agy-conv-1',1,0);").Run()
		agyLogsA := filepath.Join(agyData, "brain", "agy-conv-1", ".system_generated", "logs")
		_ = os.MkdirAll(agyLogsA, 0o700)
		hugeGeneric := `{"step_index":1,"type":"GENERIC","content":"` + strings.Repeat("X", 2300*1024) + `"}`
		_ = os.WriteFile(filepath.Join(agyLogsA, "transcript_full.jsonl"), []byte(
			`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-11-29T09:09:50Z","content":"<USER_REQUEST>\n스캔라인 레이어 z-index 확인해줘\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nmeta\n</ADDITIONAL_METADATA>"}`+"\n"+
				hugeGeneric+"\n"+
				`{"step_index":2,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-29T09:10:00Z","content":"스캔라인 오버레이를 z-index 40으로 조정했습니다."}`+"\n",
		), 0o600)
		agyLogsMulti := filepath.Join(agyData, "brain", "agy-multi-ab", ".system_generated", "logs")
		_ = os.MkdirAll(agyLogsMulti, 0o700)
		_ = os.WriteFile(filepath.Join(agyLogsMulti, "transcript_full.jsonl"), []byte(
			`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-11-29T09:10:10Z","content":"<USER_REQUEST>\n베타 비밀 설계 포함 질문\n</USER_REQUEST>"}`+"\n"+
				`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-29T09:10:15Z","content":"베타 저장소 기밀 내용입니다."}`+"\n",
		), 0o600)
		agyLogsSpace := filepath.Join(agyData, "brain", "agy-space-1", ".system_generated", "logs")
		_ = os.MkdirAll(agyLogsSpace, 0o700)
		var spaceBuf strings.Builder
		for idx := 1; idx <= 4; idx++ {
			spaceBuf.WriteString(`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-11-29T09:10:20Z","content":"<USER_REQUEST>\n질문 ` + string(rune('0'+idx)) + `\n</USER_REQUEST>"}` + "\n")
			spaceBuf.WriteString(`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-29T09:10:21Z","content":"응답 ` + string(rune('0'+idx)) + `"}` + "\n")
		}
		_ = os.WriteFile(filepath.Join(agyLogsSpace, "transcript_full.jsonl"), []byte(spaceBuf.String()), 0o600)
		agyLogsB := filepath.Join(agyData, "brain", "agy-beta-1", ".system_generated", "logs")
		_ = os.MkdirAll(agyLogsB, 0o700)
		_ = os.WriteFile(filepath.Join(agyLogsB, "transcript_full.jsonl"), []byte(
			`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-11-29T09:10:20Z","content":"<USER_REQUEST>\n베타 전용 질문\n</USER_REQUEST>"}`+"\n"+
				`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-29T09:10:30Z","content":"베타 전용 응답입니다."}`+"\n",
		), 0o600)

		_ = os.MkdirAll(opencodeData, 0o700)
		ocDB := filepath.Join(opencodeData, "opencode.db")
		_ = exec.Command(sqliteBin, ocDB,
			"CREATE TABLE session (id text PRIMARY KEY, parent_id text, directory text, title text, time_updated int, time_archived int);"+
				"INSERT INTO session VALUES ('ses_oc_alpha_1', NULL, '"+realRepoA+"', 'OpenCode 빌드 점검', 1764408000000, NULL);").Run()
	}

	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New()).WithRepos(map[string]string{
		"alpha":  realRepoA,
		"beta":   realRepoB,
		"portal": realRepoSpace,
	}).WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })
	names := []string{"magi", "agy", "opencode", "claude", "codex"}
	runtimes := map[string]port.DelegateAdapter{}
	for _, name := range names {
		runtimes[name] = &templateTestRuntime{scriptedDelegate: scriptedDelegate{name: name}, caps: []archetype.Capability{archetype.CapRepoRead, archetype.CapCellWrite, archetype.CapWebEgress}}
	}
	svc.WithExecutionEngine(nil, nil, runtimes)
	secEP := zone.EndpointProfile{Harnesses: []string{"magi", "agy", "opencode", "claude"}, Name: "sec-ep", Zone: zone.Secure, BaseURL: "https://daily-cloudcode-pa.googleapis.com", AuthMode: zone.AuthModeGeminiOAuth, FallbackModel: "gemini-4-carbon-medium", ApprovedForSecure: true}
	cdxEP := zone.EndpointProfile{Harnesses: []string{"codex"}, Name: "cdx-ep", Zone: zone.Secure, BaseURL: "http://127.0.0.1:2455/v1", AuthMode: zone.AuthModeCodexOAuth, FallbackModel: "gpt-6.2-astra", ApprovedForSecure: true}
	openEP := zone.EndpointProfile{Harnesses: names, Name: "open-ep", Zone: zone.Open, BaseURL: "https://generativelanguage.googleapis.com", AllowedDomains: []string{"generativelanguage.googleapis.com"}}
	svc.WithEndpoints([]zone.EndpointProfile{secEP, cdxEP, openEP})

	for _, seat := range []archetype.Seat{
		{SeatID: "alpha-magi", ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure, RepoID: "alpha", EndpointProfile: "sec-ep", Delegate: "magi", AllowedNamespaces: []string{"services/**"}},
		{SeatID: "alpha-codex", ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure, RepoID: "alpha", EndpointProfile: "cdx-ep", Delegate: "codex", AllowedNamespaces: []string{"services/**"}},
		{SeatID: "alpha-claude", ArchetypeID: archetype.CodeReadOnly, Zone: zone.Secure, RepoID: "alpha", EndpointProfile: "sec-ep", Delegate: "claude", AllowedNamespaces: []string{"reviews/**"}},
		{SeatID: "alpha-agy", ArchetypeID: archetype.CodeReadOnly, Zone: zone.Secure, RepoID: "alpha", EndpointProfile: "sec-ep", Delegate: "agy", AllowedNamespaces: []string{"ui/**"}},
		{SeatID: "portal-agy", ArchetypeID: archetype.CodeReadOnly, Zone: zone.Secure, RepoID: "portal", EndpointProfile: "sec-ep", Delegate: "agy", AllowedNamespaces: []string{"ui/**"}},
		{SeatID: "alpha-oc", ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure, RepoID: "alpha", EndpointProfile: "sec-ep", Delegate: "opencode", AllowedNamespaces: []string{"services/**"}},
		{SeatID: "open-comms", ArchetypeID: archetype.ExternalOutreach, Zone: zone.Open, EndpointProfile: "open-ep", Delegate: "codex", AllowedNamespaces: []string{"outreach/**"}},
	} {
		ep := secEP
		if seat.EndpointProfile == "cdx-ep" {
			ep = cdxEP
		} else if seat.Zone == zone.Open {
			ep = openEP
		}
		if err := svc.ProvisionSeat(ctx, seat, ep); err != nil {
			t.Fatalf("ProvisionSeat(%s): %v", seat.SeatID, err)
		}
	}

	sessIDs, sessMeta := svc.BuildSeatSessionsAndMeta(ctx, zone.Secure, nil, nil, nil, nil, nil)
	if !slices.Contains(sessIDs["alpha-magi"], "s_top_alpha_1") || !slices.Contains(sessIDs["alpha-magi"], "s_shared_alpha") || slices.Contains(sessIDs["alpha-magi"], "s_child_subagent") {
		t.Fatalf("expected alpha-magi to list s_top_alpha_1 + s_shared_alpha and hide child subagent, got %v", sessIDs["alpha-magi"])
	}
	if slices.Contains(sessIDs["alpha-magi"], "s_shared_unattributed") || slices.Contains(sessIDs["alpha-magi"], "s_shared_beta") {
		t.Fatalf("P1-1 regression: shared Magi session without matching repo leaked into alpha-magi: %v", sessIDs["alpha-magi"])
	}
	if !slices.Contains(sessIDs["alpha-codex"], "01a21ff7-1111-2222-3333-444455556666") || slices.Contains(sessIDs["alpha-codex"], "01a21ff7-9999-9999-9999-999999999999") {
		t.Fatalf("expected alpha-codex to list only repoA codex session, got %v", sessIDs["alpha-codex"])
	}
	if !slices.Contains(sessIDs["alpha-claude"], "cl-sess-77") || slices.Contains(sessIDs["alpha-claude"], "agent-sub1") {
		t.Fatalf("expected alpha-claude to list cl-sess-77 and hide sidechain, got %v", sessIDs["alpha-claude"])
	}
	if hasSQLite {
		if !slices.Contains(sessIDs["alpha-agy"], "agy-conv-1") || slices.Contains(sessIDs["alpha-agy"], "agy-child-1") || slices.Contains(sessIDs["alpha-agy"], "agy-multi-ab") {
			t.Fatalf("expected alpha-agy to list agy-conv-1 and exclude child + multi-repo session, got %v", sessIDs["alpha-agy"])
		}
		if !slices.Contains(sessIDs["portal-agy"], "agy-space-1") {
			t.Fatalf("expected portal-agy to match percent-encoded Client%%20Portal URI, got %v", sessIDs["portal-agy"])
		}
		if !slices.Contains(sessIDs["alpha-oc"], "ses_oc_alpha_1") {
			t.Fatalf("expected alpha-oc to list ses_oc_alpha_1, got %v", sessIDs["alpha-oc"])
		}
	}
	if len(sessMeta["alpha-codex"]) < 2 || sessMeta["alpha-codex"][1].Title != "프록시 인증 범위 점검" {
		t.Fatalf("expected codex session title preserved in metadata, got %+v", sessMeta["alpha-codex"])
	}

	// Open-zone reader MUST NOT see any secure seat sessions or host harness sessions!
	openIDs, _ := svc.BuildSeatSessionsAndMeta(ctx, zone.Open, nil, nil, nil, nil, nil)
	if !slices.Equal(openIDs["open-comms"], []string{"default"}) || len(openIDs["alpha-magi"]) != 0 {
		t.Fatalf("expected open-zone reader to see only default on open-comms and zero secure sessions, got %v", openIDs)
	}

	// Transcript loading & context inheritance for `/resume` session:
	turns, err := svc.LoadSeatSessionTranscript(ctx, zone.Secure, "alpha-magi", "s_top_alpha_1")
	if err != nil || len(turns) != 1 || !strings.Contains(turns[0].Answer, "L2 캐시 무효화") {
		t.Fatalf("expected LoadSeatSessionTranscript to load magi Q/A turn, got %+v (err=%v)", turns, err)
	}
	sharedTurns, err := svc.LoadSeatSessionTranscript(ctx, zone.Secure, "alpha-magi", "s_shared_alpha")
	if err != nil || len(sharedTurns) != 1 || !strings.Contains(sharedTurns[0].Answer, "저장소 일치가 확인된 공용 알파 응답") {
		t.Fatalf("expected LoadSeatSessionTranscript to load attributed shared magi session, got %+v (err=%v)", sharedTurns, err)
	}
	if unattrTurns, _ := svc.LoadSeatSessionTranscript(ctx, zone.Secure, "alpha-magi", "s_shared_unattributed"); len(unattrTurns) != 0 {
		t.Fatalf("P1-1 regression: unattributed shared Magi transcript leaked into alpha-magi: %+v", unattrTurns)
	}
	if leakCtx := svc.BuildSeatSessionContext(zone.Secure, "alpha-magi", "s_shared_unattributed"); strings.Contains(leakCtx, "절대 다른 저장소에 노출되면 안 되는 응답") {
		t.Fatalf("P1-1 regression: unattributed shared Magi session leaked into prompt context:\n%s", leakCtx)
	}
	sessCtx := svc.BuildSeatSessionContext(zone.Secure, "alpha-codex", "01a21ff7-1111-2222-3333-444455556666")
	if !strings.Contains(sessCtx, "주 엔드포인트 원본 일치") {
		t.Fatalf("expected BuildSeatSessionContext to inherit resumed codex session transcript, got:\n%s", sessCtx)
	}
	if hasSQLite {
		agyTurns, err := svc.LoadSeatSessionTranscript(ctx, zone.Secure, "alpha-agy", "agy-conv-1")
		if err != nil || len(agyTurns) != 1 || agyTurns[0].Question != "스캔라인 레이어 z-index 확인해줘" || !strings.Contains(agyTurns[0].Answer, "z-index 40") {
			t.Fatalf("expected LoadSeatSessionTranscript to load agy Q/A turn, got %+v (err=%v)", agyTurns, err)
		}
		if betaLeak, _ := svc.LoadSeatSessionTranscript(ctx, zone.Secure, "alpha-agy", "agy-beta-1"); len(betaLeak) != 0 {
			t.Fatalf("expected cross-repo agy session transcript to be blocked on alpha-agy, got %+v", betaLeak)
		}
		if multiLeak, _ := svc.LoadSeatSessionTranscript(ctx, zone.Secure, "alpha-agy", "agy-multi-ab"); len(multiLeak) != 0 {
			t.Fatalf("cad8ebc P1 regression: multi-repo agy session transcript leaked into single-repo alpha-agy: %+v", multiLeak)
		}
		limited := svc.LoadHarnessSessionTurns(archetype.Seat{SeatID: "portal-agy", Zone: zone.Secure, RepoID: "portal", Delegate: "agy"}, "agy-space-1", 2)
		if len(limited) != 2 || limited[0].Question != "질문 3" || limited[1].Question != "질문 4" {
			t.Fatalf("cad8ebc P2 regression: expected sliding window maxTurns=2 on Client Portal session, got %+v", limited)
		}
	}
}
