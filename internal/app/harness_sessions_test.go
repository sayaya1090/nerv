package app_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"unicode/utf8"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/adapter/runner"
	"github.com/sayaya1090/nerv/internal/adapter/sessionstore"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/pact"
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
				"INSERT INTO conversation_summaries VALUES ('agy-remote-host','원격 호스트 대화','','2026-11-29T09:10:18Z','[\"file://other-machine.local"+filepath.ToSlash(realRepoA)+"\"]','',0,0);"+
				"INSERT INTO conversation_summaries VALUES ('agy-edge-1','경계 길이 및 초대형 입력 점검','','2026-11-29T09:10:19Z','[\"file://localhost"+filepath.ToSlash(realRepoA)+"\"]','',0,0);"+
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
		agyLogsEdge := filepath.Join(agyData, "brain", "agy-edge-1", ".system_generated", "logs")
		_ = os.MkdirAll(agyLogsEdge, 0o700)
		// 262143 bytes = maxTurnAnswerAccBytes(262144) - 1 byte! Next PLANNER_RESPONSE used to panic with slice [:-1]!
		nearMaxAns := strings.Repeat("A", 256*1024-1)
		oversizedUserInput := `{"step_index":2,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-11-29T09:10:18Z","content":"<USER_REQUEST>\n` + strings.Repeat("Q", 2200*1024) + `\n</USER_REQUEST>"}`
		_ = os.WriteFile(filepath.Join(agyLogsEdge, "transcript_full.jsonl"), []byte(
			`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-11-29T09:10:16Z","content":"<USER_REQUEST>\n첫 번째 정상 질문\n</USER_REQUEST>"}`+"\n"+
				`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-29T09:10:17Z","content":"`+nearMaxAns+`"}`+"\n"+
				`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-29T09:10:17Z","content":"한글꼬리조각"}`+"\n"+
				oversizedUserInput+"\n"+
				`{"step_index":3,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-29T09:10:19Z","content":"건너뛴 초대형 질문의 답변_절대첫질문에붙으면안됨"}`+"\n"+
				`{"step_index":4,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-11-29T09:10:19Z","content":"<USER_REQUEST>\n세 번째 정상 질문\n</USER_REQUEST>"}`+"\n"+
				`{"step_index":5,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-29T09:10:19Z","content":"세 번째 정상 답변"}`+"\n",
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
	svc := app.NewService(st, declass.New()).WithSessionStores(sessionstore.Local()).WithRepos(map[string]string{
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
		if slices.Contains(sessIDs["alpha-agy"], "agy-remote-host") {
			t.Fatalf("1f1ab26 P1 regression: remote file://other-machine.local URI matched local repo: %v", sessIDs["alpha-agy"])
		}
		edgeTurns, edgeErr := svc.LoadSeatSessionTranscript(ctx, zone.Secure, "alpha-agy", "agy-edge-1")
		if edgeErr != nil || len(edgeTurns) != 2 {
			t.Fatalf("1f1ab26 P2 regression: expected 2 clean turns on agy-edge-1 without panic or oversized turn poisoning, got len=%d err=%v", len(edgeTurns), edgeErr)
		}
		if !utf8.ValidString(edgeTurns[0].Answer) || strings.Contains(edgeTurns[0].Answer, "절대첫질문에붙으면안됨") || edgeTurns[1].Question != "세 번째 정상 질문" {
			t.Fatalf("1f1ab26 P2 regression: UTF-8 boundary or skipped oversized USER_INPUT corrupted turn alignment: q1=%q ans1_tail=%q q2=%q",
				edgeTurns[0].Question, edgeTurns[0].Answer[max(0, len(edgeTurns[0].Answer)-40):], edgeTurns[1].Question)
		}
		limited := svc.LoadHarnessSessionTurns(archetype.Seat{SeatID: "portal-agy", Zone: zone.Secure, RepoID: "portal", Delegate: "agy"}, "agy-space-1", 2)
		if len(limited) != 2 || limited[0].Question != "질문 3" || limited[1].Question != "질문 4" {
			t.Fatalf("cad8ebc P2 regression: expected sliding window maxTurns=2 on Client Portal session, got %+v", limited)
		}
	}

	// Full-transcript session search (`SearchSeatSessions`) + PreferredSeatSessions:
	pref := app.PreferredSeatSessions(sessMeta)
	if pref["alpha-codex"] != "01a21ff7-1111-2222-3333-444455556666" {
		t.Fatalf("expected PreferredSeatSessions to select active codex session, got %v", pref)
	}
	idHits, err := svc.SearchSeatSessions(ctx, zone.Secure, "alpha-codex", "01a21ff7-1111")
	if err != nil || len(idHits) != 1 || idHits[0].SessionID != "01a21ff7-1111-2222-3333-444455556666" {
		t.Fatalf("expected SearchSeatSessions by session ID prefix to match alpha-codex session, got %+v (err=%v)", idHits, err)
	}
	contentHits, err := svc.SearchSeatSessions(ctx, zone.Secure, "alpha-magi", "L2 캐시 무효화")
	if err != nil || len(contentHits) != 1 || contentHits[0].SessionID != "s_top_alpha_1" || !strings.Contains(contentHits[0].MatchSnippet, "L2 캐시 무효화") {
		t.Fatalf("expected SearchSeatSessions by deep message content to match s_top_alpha_1 with MatchSnippet, got %+v (err=%v)", contentHits, err)
	}
	if _, openErr := svc.SearchSeatSessions(ctx, zone.Open, "alpha-magi", "캐시"); openErr == nil {
		t.Fatalf("expected open-zone reader to be blocked from searching secure seat sessions")
	}
}

// Exercise both a checkout already leased by another turn and two browser
// messages that arrive before the first one's answer has been recorded.
func TestDockFollowUpsWhileSeatBusy(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	folder := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		defer close(gate)
		started := make(chan port.ConsultRequest, 4)
		runtime := &templateTestRuntime{
			scriptedDelegate: scriptedDelegate{name: "codex", onConsult: func(req port.ConsultRequest) (string, error) {
				started <- req
				if strings.HasSuffix(req.Prompt, "hold checkout") || strings.HasSuffix(req.Prompt, "first message") {
					<-gate
				}
				lastLine := req.Prompt[strings.LastIndex(req.Prompt, "\n")+1:]
				return "answer to " + lastLine, nil
			}},
			caps: []archetype.Capability{archetype.CapRepoRead},
		}
		ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, Harnesses: []string{"codex"}, BaseURL: "http://localhost/v1", ApprovedForSecure: true, FallbackModel: "model"}
		svc := app.NewService(store, nil).WithRepositoryPorts(gitrepo.Local()).WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"codex": runtime}).
			WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })
		svc.WithEndpoints([]zone.EndpointProfile{ep})
		st := archetype.Seat{SeatID: "review", Zone: zone.Secure, ArchetypeID: archetype.CodeReadOnly, Delegate: "codex", Folder: folder, EndpointProfile: ep.Name, AllowedNamespaces: []string{"services/**"}}
		if err := svc.ProvisionSeat(t.Context(), st, ep); err != nil {
			t.Fatal(err)
		}
		type result struct {
			turn app.SeatInquiry
			err  error
		}
		ask := func(ctx context.Context, session, question, id string) <-chan result {
			out := make(chan result, 1)
			go func() {
				turn, err := svc.AskSeatFromDock(ctx, zone.Secure, st.SeatID, session, question, id)
				out <- result{turn, err}
			}()
			synctest.Wait()
			return out
		}
		checkout := ask(t.Context(), "elsewhere", "hold checkout", "")
		if req := <-started; req.SessionID != "elsewhere" {
			t.Fatal(req)
		}
		first := ask(t.Context(), "conversation", "first message", "one")
		ctx, cancel := context.WithCancel(t.Context())
		withdrawn := ask(ctx, "conversation", "withdrawn message", "withdraw")
		cancel()
		if res := <-withdrawn; !errors.Is(res.err, context.Canceled) {
			t.Fatalf("cancel while queued: %+v", res)
		}
		second := ask(t.Context(), "conversation", "second message", "two")
		select {
		case res := <-first:
			t.Fatalf("busy checkout dropped the first message: %+v", res)
		default:
		}
		gate <- struct{}{}
		if res := <-checkout; res.err != nil || res.turn.Error != "" {
			t.Fatalf("checkout owner: %+v", res)
		}
		if req := <-started; req.SessionID != "conversation" || !strings.HasSuffix(req.Prompt, "first message") {
			t.Fatalf("first message: %+v", req)
		}
		gate <- struct{}{}
		if res := <-first; res.err != nil || res.turn.Error != "" || res.turn.RequestID != "one" {
			t.Fatalf("first result: %+v", res)
		}
		if req := <-started; req.SessionID != "conversation" || !strings.Contains(req.Prompt, "answer to first message") || !strings.HasSuffix(req.Prompt, "second message") {
			t.Fatalf("follow-up did not use the completed turn: %+v", req)
		}
		if res := <-second; res.err != nil || res.turn.Error != "" || res.turn.RequestID != "two" {
			t.Fatalf("follow-up: %+v", res)
		}
	})
}

func TestSessionStickyReuseAcrossSeatCaseAndInbox(t *testing.T) {
	ctx := context.Background()
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("MAGI_DATA_DIR", filepath.Join(fakeHome, "magi-empty"))
	t.Setenv("CODEX_HOME", filepath.Join(fakeHome, "codex-empty"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(fakeHome, "claude-empty"))
	t.Setenv("AGY_DATA_DIR", filepath.Join(fakeHome, "agy-empty"))
	t.Setenv("OPENCODE_DATA_DIR", filepath.Join(fakeHome, "oc-empty"))

	repoDir, _ := initBillingRepo(t)
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cells, err := cell.NewGitWorktreeProvider(repoDir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runners := runner.NewAllowlistExecutor(app.DefaultRunnerAllowlist())
	var seenConsults []port.ConsultRequest
	rt := &templateTestRuntime{
		scriptedDelegate: scriptedDelegate{
			name:   "codex",
			family: "openai-gpt",
			onConsult: func(req port.ConsultRequest) (string, error) {
				seenConsults = append(seenConsults, req)
				return "조사 및 질의 응답 완료: 멱등성 키 검증 확인", nil
			},
		},
		caps: []archetype.Capability{archetype.CapRepoRead, archetype.CapCellWrite},
	}
	svc := app.NewService(st, declass.New()).WithRepos(map[string]string{"default": repoDir}).WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })
	svc.WithExecutionEngine(cells, runners, map[string]port.DelegateAdapter{"codex": rt})
	ep := zone.EndpointProfile{Name: "sec-cdx", Zone: zone.Secure, Harnesses: []string{"codex"}, BaseURL: "http://127.0.0.1:2455/v1", AuthMode: zone.AuthModeCodexOAuth, FallbackModel: "gpt-5", ApprovedForSecure: true}
	svc.WithEndpoints([]zone.EndpointProfile{ep})
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "orders-api", ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure,
		EndpointProfile: "sec-cdx", Delegate: "codex", AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}

	// 1. Explicit session "sess-alpha" becomes preferred session; subsequent omitted session ("") reuses "sess-alpha":
	if _, err := svc.AskSeatDirectly(ctx, zone.Secure, "orders-api", "sess-alpha", "결제 멱등성 키 설계 확인해줘"); err != nil {
		t.Fatal(err)
	}
	reusedInq, err := svc.AskSeatDirectly(ctx, zone.Secure, "orders-api", "", "후속 질문: 재시도 시 만료시간은?")
	if err != nil {
		t.Fatal(err)
	}
	if reusedInq.SessionID != "sess-alpha" {
		t.Fatalf("expected omitted sessionID in AskSeatDirectly to reuse active session sess-alpha, got %q", reusedInq.SessionID)
	}
	if len(seenConsults) != 2 || seenConsults[1].SeatID != "orders-api" || seenConsults[1].SessionID != "sess-alpha" {
		t.Fatalf("expected ConsultRequest to carry SeatID=orders-api and SessionID=sess-alpha, got %+v", seenConsults)
	}

	// 2. InvestigateCase with explicit session persists Case.AssignedSession, and Inbox inquiry with omitted session inherits it:
	if _, err := svc.OpenCase(ctx, "CASE-STICKY-1", "멱등성 경합 수정", zone.Secure, 30, 2.0); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.InvestigateCase(ctx, app.InvestigateRequest{
		CaseID: "CASE-STICKY-1", SeatID: "orders-api", SessionID: "case-sess-99", Question: "경합 지점 조사",
	}); err != nil {
		t.Fatal(err)
	}
	loadedCase, err := svc.LoadCase(ctx, "CASE-STICKY-1")
	if err != nil || loadedCase.AssignedSession != "case-sess-99" || loadedCase.AssignedSeat != "orders-api" {
		t.Fatalf("expected InvestigateCase to stick Case to (orders-api, case-sess-99), got %+v (err=%v)", loadedCase, err)
	}
	stickyPact := pact.Pact{
		SchemaVersion:   1,
		PactID:          "pact_sticky_1",
		Revision:        1,
		CaseID:          "CASE-STICKY-1",
		Zone:            zone.Secure,
		OutcomeForecast: pact.OutcomeForecast{BlastRadius: []string{"services/**"}, Compatibility: "backward_compatible", Rollback: "instant_git_revert"},
		Tasks: []pact.Task{{
			TaskID: "t1", TaskClass: pact.TaskPatchSmall, Seat: "orders-api", Zone: zone.Secure,
			Mode: pact.ModeCellExecute, Delegate: "codex", NonGoals: []string{"스키마 변경 금지"},
			Handoff:    pact.HandoffSpec{AnswerAs: "diff", SoThat: "검증"},
			Budget:     pact.Budget{MaxMinutes: 10, MaxTokens: 20000},
			VerifyCmds: []pact.VerifyCmd{{RunnerID: "go-test", Cwd: "."}},
		}},
	}
	if err := svc.RequestPactRatification(ctx, stickyPact, "dec_sticky_1"); err != nil {
		t.Fatal(err)
	}
	decInq, err := svc.AskDecisionOwnerInSession(ctx, "CASE-STICKY-1", "dec_sticky_1", "orders-api", "", "롤백 영향도 알려줘")
	if err != nil {
		t.Fatal(err)
	}
	if decInq.SessionID != "case-sess-99" {
		t.Fatalf("expected Inbox inquiry with empty sessionID to inherit Case.AssignedSession case-sess-99, got %q", decInq.SessionID)
	}
	lastConsult := seenConsults[len(seenConsults)-1]
	if lastConsult.SessionID != "case-sess-99" || !strings.Contains(lastConsult.Prompt, "경합 지점 조사") {
		t.Fatalf("expected Inbox consult on case-sess-99 to inherit InvestigateCase output in session context, got:\n%s", lastConsult.Prompt)
	}

	// 3. [1f1ab26 P2] 6 consecutive disconnected dossier_brief fallback turns MUST NOT evict earlier real conversation turns!
	svc.WithExecutionEngine(cells, runners, nil)
	for i := 0; i < 6; i++ {
		if _, err := svc.AskSeatDirectly(ctx, zone.Secure, "orders-api", "sess-alpha", "연결 끊긴 상태 질문"); err != nil {
			t.Fatal(err)
		}
	}
	svc.WithExecutionEngine(cells, runners, map[string]port.DelegateAdapter{"codex": rt})
	if _, err := svc.AskSeatDirectly(ctx, zone.Secure, "orders-api", "sess-alpha", "재연결 후 첫 질문"); err != nil {
		t.Fatal(err)
	}
	reconnectedPrompt := seenConsults[len(seenConsults)-1].Prompt
	if !strings.Contains(reconnectedPrompt, "결제 멱등성 키 설계 확인해줘") {
		t.Fatalf("1f1ab26 P2 regression: 6 dossier_brief fallback turns evicted prior real conversation from prompt:\n%s", reconnectedPrompt)
	}
}

func TestExtractAgentTodoStepsAndAutonomousCaseSolve(t *testing.T) {
	// 1. Multi-harness Todo step extractor:
	magiStream := `{"type":"todos.changed","todos":[{"id":"1","content":"재현 테스트 작성","status":"completed"},{"id":"2","content":"핵심 로직 패치","status":"in_progress"},{"id":"3","content":"회귀 검증 실행","status":"pending"}]}`
	steps := app.ExtractAgentTodoSteps(magiStream)
	if len(steps) != 3 || steps[0].Status != "done" || steps[1].Status != "in_progress" || steps[2].Status != "pending" {
		t.Fatalf("expected magi todos.changed extraction [done, in_progress, pending], got %+v", steps)
	}

	agyStream := `{"type":"tool_use","name":"update_steps","args":{"steps":[{"title":"원인 파일 탐색","status":"done"},{"title":"락 경합 수정","status":"in_progress"}]}}`
	agySteps := app.ExtractAgentTodoSteps(agyStream)
	if len(agySteps) != 2 || agySteps[0].Title != "원인 파일 탐색" || agySteps[1].Status != "in_progress" {
		t.Fatalf("expected agy update_steps extraction, got %+v", agySteps)
	}

	claudeStream := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"TodoWrite","input":{"todos":[{"content":"원인 파악","status":"completed"},{"content":"단위 테스트 통과","status":"in_progress"}]}}]}}`
	claudeSteps := app.ExtractAgentTodoSteps(claudeStream)
	if len(claudeSteps) != 2 || claudeSteps[0].Status != "done" || claudeSteps[1].Status != "in_progress" {
		t.Fatalf("expected claude TodoWrite extraction, got %+v", claudeSteps)
	}

	codexStream := `{"type":"item.updated","item":{"type":"todo_list","items":[{"text":"코드베이스 조사","completed":true},{"text":"수정안 검증","completed":false}]}}`
	codexSteps := app.ExtractAgentTodoSteps(codexStream)
	if len(codexSteps) != 2 || codexSteps[0].Status != "done" || codexSteps[1].Status != "in_progress" {
		t.Fatalf("expected codex todo_list extraction, got %+v", codexSteps)
	}

	single := app.ExtractAgentTodoSteps("- [ ] Inspect logs\n- [x] Inspect logs")
	if len(single) != 1 || single[0].Status != "done" {
		t.Fatalf("expected latest status for a single Todo, got %+v", single)
	}
	mdChecklist := "진행 계획:\n- [x] 재현 조건 확보\n- [-] 패치 작성 중\n- [ ] 전체 테스트 검증\n"
	mdSteps := app.ExtractAgentTodoSteps(mdChecklist)
	if len(mdSteps) != 3 || mdSteps[0].Status != "done" || mdSteps[1].Status != "in_progress" || mdSteps[2].Status != "pending" {
		t.Fatalf("expected Markdown checklist extraction, got %+v", mdSteps)
	}

	// 2. End-to-end SolveCaseAutonomously without NERV wrapper prompt doctoring + live Todo step sync + isolated Cell merge:
	ctx := context.Background()
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("MAGI_DATA_DIR", filepath.Join(fakeHome, "magi-empty"))
	t.Setenv("CODEX_HOME", filepath.Join(fakeHome, "codex-empty"))

	repoDir, _ := initBillingRepo(t)
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cells, err := cell.NewGitWorktreeProvider(repoDir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runners := runner.NewAllowlistExecutor(app.DefaultRunnerAllowlist())

	var svc *app.Service
	var capturedExecReq port.ExecuteRequest
	var midRunSteps []app.CaseStep
	var turns int
	rt := &templateTestRuntime{
		scriptedDelegate: scriptedDelegate{
			name:   "magi",
			family: "anthropic-claude",
			onExecute: func(req port.ExecuteRequest) error {
				turns++
				if turns == 2 {
					if !strings.Contains(req.DirectPrompt, "검증 마무리") {
						t.Fatalf("missing remaining todo: %s", req.DirectPrompt)
					}
					req.OnOutput("- [x] 원인 코드 확인\n- [x] 한도 상향 반영\n- [x] 검증 마무리\n")
					return nil
				}
				capturedExecReq = req
				if req.OnOutput != nil {
					req.OnOutput(`{"type":"todos.changed","todos":[{"id":"1","content":"원인 코드 확인","status":"completed"},{"id":"2","content":"한도 상향 반영","status":"in_progress"},{"id":"3","content":"검증 마무리","status":"pending"}]}`)
					midRunSteps = svc.ListCaseSteps("CASE-SOLVE-1", zone.Secure, zone.Secure)
				}
				return os.WriteFile(
					filepath.Join(req.CellPath, "services", "billing", "billing.go"),
					[]byte("package billing\n\nfunc MaxTeamSeats() int { return 25 }\n"),
					0o600,
				)
			},
		},
		caps: []archetype.Capability{archetype.CapRepoRead, archetype.CapCellWrite},
	}

	svc = app.NewService(st, declass.New()).WithRepos(map[string]string{"default": repoDir}).WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })
	svc.WithExecutionEngine(cells, runners, map[string]port.DelegateAdapter{"magi": rt})
	ep := zone.EndpointProfile{Name: "sec-magi", Zone: zone.Secure, Harnesses: []string{"magi"}, BaseURL: "http://127.0.0.1:8080/v1", FallbackModel: "claude-sonnet-4-6", ApprovedForSecure: true}
	svc.WithEndpoints([]zone.EndpointProfile{ep})
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "magi", ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure,
		EndpointProfile: "sec-magi", Delegate: "magi", AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}

	if err := svc.OpenIssue(ctx, delivery.Issue{
		IssueID: "ISS-SOLVE-1", Title: "팀 최대 좌석 상향", Body: "MaxTeamSeats를 25로 조정합니다.",
		Kind: "feature", Severity: delivery.SeverityMedium, Status: delivery.IssueTriaged,
		Zone: zone.Secure, ExternalRef: "github:acme/billing#101",
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.BundleIssuesIntoNewCase(ctx, []string{"ISS-SOLVE-1"}, "CASE-SOLVE-1", "IDE 화면 인수 및 팀 최대 좌석 상향", zone.Secure, 30, 2.0); err != nil {
		t.Fatal(err)
	}

	res, err := svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{
		CaseID: "CASE-SOLVE-1", SeatID: "magi", SessionID: "solve-sess-1", TargetBranch: "main",
	})
	if err != nil {
		t.Fatalf("SolveCaseAutonomously failed: %v", err)
	}
	if strings.Contains(capturedExecReq.DirectPrompt, "Markdown 체크리스트") {
		t.Fatalf("NERV must NOT inject Markdown checklist Todo boilerplate into DirectPrompt:\n%s", capturedExecReq.DirectPrompt)
	}
	if strings.Contains(capturedExecReq.DirectPrompt, "원인 및 영향 범위를 읽기 전용으로") {
		t.Fatalf("NERV must NOT inject read-only wrapper boilerplate into DirectPrompt:\n%s", capturedExecReq.DirectPrompt)
	}
	if !strings.Contains(capturedExecReq.DirectPrompt, "IDE 화면 인수 및 팀 최대 좌석 상향") || !strings.Contains(capturedExecReq.DirectPrompt, "MaxTeamSeats를 25로 조정합니다.") {
		t.Fatalf("expected DirectPrompt to pass Case goal and full Issue Body directly, got:\n%s", capturedExecReq.DirectPrompt)
	}
	if len(midRunSteps) != 3 || midRunSteps[1].Status != "in_progress" {
		t.Fatalf("expected live mid-run Todo extraction to populate ListCaseSteps while running, got %+v", midRunSteps)
	}
	if res.ResultingHillState != caseflow.Verified || res.MergeCommitSHA == "" {
		t.Fatalf("expected AutonomousSolveResult resulting_hill_state=verified and non-empty MergeCommitSHA, got %+v", res)
	}
	finalSteps := svc.ListCaseSteps("CASE-SOLVE-1", zone.Secure, zone.Secure)
	if turns != 2 || len(finalSteps) != 3 || finalSteps[2].Status != "done" {
		t.Fatalf("expected all extracted Todo steps to be marked done upon Verified completion, got %+v", finalSteps)
	}
	mergedGo, err := os.ReadFile(filepath.Join(repoDir, "services", "billing", "billing.go"))
	if err != nil || !strings.Contains(string(mergedGo), "return 25") {
		t.Fatalf("expected autonomous solve commit to integrate onto main branch, got %q (err=%v)", string(mergedGo), err)
	}

	// 3. Mid-flight dynamic step editing via SaveCaseSteps:
	updatedSteps, err := svc.SaveCaseSteps("CASE-SOLVE-1", zone.Secure, []app.CaseStep{
		{StepID: "s1", Title: "사후 카나리 지표 점검", Status: "in_progress"},
		{StepID: "s2", Title: "릴리즈 노트 반영", Status: "pending"},
	})
	if err != nil || len(updatedSteps) != 2 || updatedSteps[0].Title != "사후 카나리 지표 점검" {
		t.Fatalf("expected SaveCaseSteps to persist dynamic per-case steps, got %+v (err=%v)", updatedSteps, err)
	}

	// 4. Agent pausing for user input (zero commits) MUST surface a KindAgentClarify DecisionItem in Decision Inbox,
	//    and replying + resolving resume_autonomous unlocks the Case with the operator's answer in session context!
	turnNo := 0
	clarifyRT := &templateTestRuntime{
		scriptedDelegate: scriptedDelegate{
			name:   "magi",
			family: "anthropic-claude",
			onConsult: func(req port.ConsultRequest) (string, error) {
				return "헤드리스 4건부터 먼저 진행하겠습니다.", nil
			},
			executeReply: func() port.RunOutput {
				if turnNo == 1 {
					return port.RunOutput{Text: "어느 쪽을 먼저 수정할지 알려 주세요.", NeedsUserInput: true}
				}
				return port.RunOutput{Text: "수정 완료"}
			},
			onExecute: func(req port.ExecuteRequest) error {
				turnNo++
				if turnNo <= 3 {
					capturedExecReq = req
				}
				if turnNo == 1 {
					if req.OnOutput != nil {
						req.OnOutput("이 중 어느 쪽을 먼저 수정할지 알려 주시면 이어서 진행하겠습니다.")
					}
					return nil // Zero file changes -> agent paused awaiting user clarification!
				}
				return os.WriteFile(
					filepath.Join(req.CellPath, "services", "billing", "billing.go"),
					[]byte("package billing\n\nfunc MaxTeamSeats() int { return 50 }\n"),
					0o600,
				)
			},
		},
		caps: []archetype.Capability{archetype.CapRepoRead, archetype.CapCellWrite},
	}
	svc.WithExecutionEngine(cells, runners, map[string]port.DelegateAdapter{"magi": clarifyRT})
	if _, err := svc.OpenCase(ctx, "CASE-CLARIFY-1", "IDE 화면 인수 — 헤드리스와 수동 검증 분리", zone.Secure, 30, 2.0); err != nil {
		t.Fatal(err)
	}
	pausedRes, err := svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{
		CaseID: "CASE-CLARIFY-1", SeatID: "magi", SessionID: "clarify-sess-1", TargetBranch: "main",
	})
	if err != nil || pausedRes.ResultingHillState != caseflow.BlockedOnDecision {
		t.Fatalf("expected zero-commit agent question to pause in BlockedOnDecision, got %+v (err=%v)", pausedRes, err)
	}
	pausedCase, err := svc.LoadCase(ctx, "CASE-CLARIFY-1")
	if err != nil {
		t.Fatal(err)
	}
	var clarifyCard *caseflow.DecisionItem
	for _, d := range pausedCase.Decisions {
		if d.Kind == caseflow.KindAgentClarify && !d.Resolved {
			dCopy := d
			clarifyCard = &dCopy
			break
		}
	}
	if clarifyCard == nil {
		t.Fatalf("expected unresolved KindAgentClarify card in Case decisions when agent awaits user input, got %+v", pausedCase.Decisions)
	}
	if _, err := svc.AskDecisionOwnerInSession(ctx, "CASE-CLARIFY-1", clarifyCard.DecisionID, "magi", "", "헤드리스 4건을 코드 수정으로 바로 반영해 줘"); err != nil {
		t.Fatal(err)
	}
	if err := svc.ResolveDecision(ctx, "CASE-CLARIFY-1", clarifyCard.DecisionID, "resume_autonomous"); err != nil {
		t.Fatal(err)
	}
	resumedRes, err := svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{
		CaseID: "CASE-CLARIFY-1", TargetBranch: "main",
	})
	if err != nil || resumedRes.ResultingHillState != caseflow.Verified {
		t.Fatalf("expected resumed autonomous solve to complete Verified, got %+v (err=%v)", resumedRes, err)
	}
	if !strings.Contains(capturedExecReq.DirectPrompt, "헤드리스 4건을 코드 수정으로 바로 반영해 줘") {
		t.Fatalf("expected resumed autonomous solve to include operator's Inbox answer on sticky session, got:\n%s", capturedExecReq.DirectPrompt)
	}

	// 5. Direct Case creation (`OpenCaseWithOptions`) with auto-generated Case ID (`AutoGenerateID: true`, `ID: ""`)
	//    and multi-line Markdown `Details` (omitting `Goal`): auto-derives 1-line `Goal`, seeds initial Todo steps from checklist,
	//    binds explicit Seat, and passes `Details` into `DirectPrompt`!
	richCase, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		AutoGenerateID: true,
		Details:        "## 결제 웹훅 중복 적재 수정\n재현 순서:\n1. 동일 이벤트 ID 2회 전송\n2. 멱등성 테이블 누락 확인\n\n- [ ] 유니크 제약 추가\n- [ ] 회귀 테스트 작성",
		AssignedSeat:   "magi",
		Zone:           zone.Secure,
		MaxMinutes:     45,
		MaxCostUSD:     2.0,
	})
	if err != nil {
		t.Fatalf("OpenCaseWithOptions failed: %v", err)
	}
	if richCase.ID != "CASE-01" || richCase.Goal != "결제 웹훅 중복 적재 수정" || richCase.AssignedSeat != "magi" {
		t.Fatalf("expected auto-generated ID=CASE-01, auto-derived Goal, and AssignedSeat=magi, got %+v", richCase)
	}
	seededSteps := svc.ListCaseSteps("CASE-01", zone.Secure, zone.Secure)
	if len(seededSteps) != 2 || seededSteps[0].Title != "유니크 제약 추가" {
		t.Fatalf("expected checklist inside Details to seed initial dynamic steps, got %+v", seededSteps)
	}
	incomplete, err := svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{CaseID: "CASE-01", TargetBranch: "main"})
	if err == nil && (incomplete.ResultingHillState != caseflow.BlockedOnDecision || len(incomplete.Steps) != 2 || incomplete.Steps[0].Status != "pending") {
		t.Fatalf("unchecked requirements were finalized: %+v", incomplete)
	}
	if err != nil {
		t.Fatalf("SolveCaseAutonomously on CASE-01 failed: %v", err)
	}
	if !strings.Contains(capturedExecReq.DirectPrompt, "동일 이벤트 ID 2회 전송") {
		t.Fatalf("expected DirectPrompt to include multi-line Case.Details, got:\n%s", capturedExecReq.DirectPrompt)
	}
}

func TestNonMainDefaultBranchAndPreflightEscalation(t *testing.T) {
	ctx := context.Background()
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("MAGI_DATA_DIR", filepath.Join(fakeHome, "magi-empty"))

	// Create a repository whose ONLY local branch is `dev` (NO `main` branch!), plus `refs/remotes/origin/HEAD -> refs/remotes/origin/dev`:
	devRepo := t.TempDir()
	gitRun := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = devRepo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, string(out))
		}
	}
	gitRun("init", "-b", "dev")
	gitRun("config", "user.name", "Test")
	gitRun("config", "user.email", "test@local.invalid")
	if err := os.MkdirAll(filepath.Join(devRepo, "pkg", "clip"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(devRepo, "pkg", "clip", "wsl.go"), []byte("package clip\n\nfunc Fallback() bool { return false }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitRun("add", ".")
	gitRun("commit", "-m", "initial on dev")
	gitRun("update-ref", "refs/remotes/origin/dev", "HEAD")
	gitRun("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/dev")
	// Check out a release branch while `origin/HEAD -> origin/dev` so we mirror `opencode` (`release-v2.3.2` + `dev`):
	gitRun("checkout", "-b", "release-v2.3.2")

	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cells, err := cell.NewMultiRepoProvider(map[string]string{"opencode": devRepo}, "opencode", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runners := runner.NewAllowlistExecutor(app.DefaultRunnerAllowlist())
	rt := &templateTestRuntime{
		scriptedDelegate: scriptedDelegate{
			name:   "magi",
			family: "anthropic-claude",
			onConsult: func(req port.ConsultRequest) (string, error) {
				if req.SessionID != "existing-target" {
					t.Fatalf("delegate received question in %q", req.SessionID)
				}
				return "검토 완료", nil
			},
			onExecute: func(req port.ExecuteRequest) error {
				return os.WriteFile(
					filepath.Join(req.CellPath, "pkg", "clip", "wsl.go"),
					[]byte("package clip\n\nfunc Fallback() bool { return true }\n"),
					0o600,
				)
			},
		},
		caps: []archetype.Capability{archetype.CapRepoRead, archetype.CapCellWrite},
	}

	svc := app.NewService(st, declass.New()).WithRepositoryPorts(gitrepo.Local()).
		WithRepos(map[string]string{"opencode": devRepo}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })
	svc.WithExecutionEngine(cells, runners, map[string]port.DelegateAdapter{"magi": rt})
	ep := zone.EndpointProfile{Name: "sec-magi", Zone: zone.Secure, Harnesses: []string{"magi"}, BaseURL: "http://127.0.0.1:8080/v1", FallbackModel: "claude-sonnet-4-6", ApprovedForSecure: true}
	svc.WithEndpoints([]zone.EndpointProfile{ep})
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "opencode-magi", ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure,
		RepoID: "opencode", EndpointProfile: "sec-magi", Delegate: "magi", AllowedNamespaces: []string{"pkg/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}

	if gotBr := svc.ResolveDefaultBranchForRepo("opencode"); gotBr != "dev" {
		t.Fatalf("expected ResolveDefaultBranchForRepo(opencode) = dev, got %q", gotBr)
	}

	// 1. Omitted TargetBranch ("") MUST automatically use `dev` (NOT `main`!) and merge onto `dev` cleanly:
	if _, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID: "CASE-OPENCODE-DEV", Goal: "WSL 이미지 붙여넣기 폴백 추가", AssignedSeat: "opencode-magi",
		Zone: zone.Secure, MaxMinutes: 45, MaxCostUSD: 2.0,
	}); err != nil {
		t.Fatal(err)
	}
	res, err := svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{CaseID: "CASE-OPENCODE-DEV"})
	if err != nil || res.ResultingHillState != caseflow.Verified || res.MergeCommitSHA == "" {
		t.Fatalf("expected autonomous solve on non-main repo to resolve `dev` and finish Verified, got %+v (err=%v)", res, err)
	}
	showCmd := exec.Command("git", "-C", devRepo, "show", "dev:pkg/clip/wsl.go")
	devContent, err := showCmd.CombinedOutput()
	if err != nil || !strings.Contains(string(devContent), "return true") {
		t.Fatalf("expected `dev` branch to receive integrated fix while `release-v2.3.2` stays checked out, got %q (err=%v)", string(devContent), err)
	}

	// 2. Invalid explicit TargetBranch MUST record a failed output entry AND escalate to BlockedOnDecision (never leave Case stuck in Investigating!):
	if _, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID: "CASE-BAD-BRANCH", Goal: "존재하지 않는 브랜치 오류 기록 검증", AssignedSeat: "opencode-magi",
		Zone: zone.Secure, MaxMinutes: 45, MaxCostUSD: 2.0,
	}); err != nil {
		t.Fatal(err)
	}
	badRes, badErr := svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{
		CaseID: "CASE-BAD-BRANCH", TargetBranch: "nonexistent-branch",
	})
	if badErr == nil || badRes.ResultingHillState != caseflow.BlockedOnDecision {
		t.Fatalf("expected nonexistent branch preflight failure to move Case to BlockedOnDecision, got %+v (err=%v)", badRes, badErr)
	}
	badCase, _ := svc.LoadCase(ctx, "CASE-BAD-BRANCH")
	outs := svc.CaseAgentOutputsForLoaded(badCase, zone.Secure, nil)
	if len(outs) == 0 || outs[len(outs)-1].Status != "failed" {
		t.Fatalf("expected preflight worktree failure to persist failed CaseAgentOutputEntry, got %+v", outs)
	}

	// 3. Reassigning an already Verified (or BlockedOnDecision) Case onto a different Seat with ResetFresh: true
	//    reopens the Case, resets old steps, opens a fresh session, and solves cleanly!
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "opencode-codex", ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure,
		RepoID: "opencode", Delegate: "magi", AllowedNamespaces: []string{"pkg/**"},
	}, zone.EndpointProfile{}); err != nil {
		t.Fatal(err)
	}
	const targetSession = "existing-target"
	svc.SetResidentSession(zone.Secure, "opencode-codex", targetSession, true)
	turn, err := svc.AskSeatDirectly(ctx, zone.Secure, "opencode-codex", "", "현재 작업은?")
	if err != nil || turn.SessionID != targetSession {
		t.Fatalf("unqualified question used session %q, want %q (err=%v)", turn.SessionID, targetSession, err)
	}
	for _, seat := range []string{"opencode-codex", ""} {
		resumed, err := svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{
			CaseID: "CASE-OPENCODE-DEV", SeatID: seat, Prompt: "재검증",
		})
		if err != nil || resumed.SessionID != targetSession {
			t.Fatalf("reassign/rerun used session %q, want %q (err=%v)", resumed.SessionID, targetSession, err)
		}
	}
	_, _ = svc.SaveCaseSteps("CASE-OPENCODE-DEV", zone.Secure, []app.CaseStep{
		{StepID: "old_1", Title: "이전 에이전트 단계", Status: "done"},
	})
	reRes, reErr := svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{
		CaseID:     "CASE-OPENCODE-DEV",
		SeatID:     "opencode-codex",
		ResetFresh: true,
		Prompt:     "새 에이전트 관점에서 처음부터 재검증",
	})
	if reErr != nil || reRes.SeatID != "opencode-codex" || reRes.SessionID == targetSession || reRes.SessionID == "" {
		t.Fatalf("expected reassigned ResetFresh solve on Verified Case to succeed with new Seat & fresh SessionID, got %+v (prevSess=%s, err=%v)", reRes, res.SessionID, reErr)
	}
}

func TestExistingHarnessSessionAppendSyncBackAndPurePrompt(t *testing.T) {
	ctx := context.Background()
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	magiData := filepath.Join(fakeHome, "magi-host-data")
	claudeCfg := filepath.Join(fakeHome, "claude-host-cfg")
	codexHome := filepath.Join(fakeHome, "codex-host-home")
	t.Setenv("MAGI_DATA_DIR", magiData)
	t.Setenv("CLAUDE_CONFIG_DIR", claudeCfg)
	t.Setenv("CODEX_HOME", codexHome)

	repoA := filepath.Join(fakeHome, "repos", "alpha")
	repoB := filepath.Join(fakeHome, "repos", "beta")
	if err := os.MkdirAll(repoA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repoB, 0o755); err != nil {
		t.Fatal(err)
	}
	realRepoA, _ := filepath.EvalSymlinks(repoA)
	realRepoB, _ := filepath.EvalSymlinks(repoB)
	encA := encodeHyphenPathForTest(realRepoA)
	encB := encodeHyphenPathForTest(realRepoB)

	// 1. Seed existing host CLI sessions for magi, claude, codex on repoA + foreign session on repoB:
	magiHostFile := filepath.Join(magiData, "projects", encA, "s_existing_magi_1.jsonl")
	_ = os.MkdirAll(filepath.Dir(magiHostFile), 0o700)
	_ = os.WriteFile(magiHostFile, []byte(
		`{"seq":1,"sessionId":"s_existing_magi_1","type":"session.created","ts":"2026-11-30T08:00:00Z","data":{"workdir":"`+realRepoA+`"}}`+"\n"+
			`{"seq":2,"sessionId":"s_existing_magi_1","type":"prompt.submitted","ts":"2026-11-30T08:00:01Z","data":{"messageId":"m1","parts":[{"kind":"text","text":"기존 터미널 질문 1"}]}}`+"\n"+
			`{"seq":3,"sessionId":"s_existing_magi_1","type":"part.appended","ts":"2026-11-30T08:00:02Z","data":{"messageId":"m2","role":"assistant","part":{"kind":"text","text":"기존 터미널 답변 1"}}}`+"\n",
	), 0o600)

	magiForeignFile := filepath.Join(magiData, "projects", encB, "s_foreign_beta_1.jsonl")
	_ = os.MkdirAll(filepath.Dir(magiForeignFile), 0o700)
	_ = os.WriteFile(magiForeignFile, []byte(
		`{"seq":1,"sessionId":"s_foreign_beta_1","type":"session.created","ts":"2026-11-30T08:00:00Z","data":{"workdir":"`+realRepoB+`"}}`+"\n"+
			`{"seq":2,"sessionId":"s_foreign_beta_1","type":"prompt.submitted","ts":"2026-11-30T08:00:01Z","data":{"messageId":"m1","parts":[{"kind":"text","text":"타 저장소 대화"}]}}`+"\n"+
			`{"seq":3,"sessionId":"s_foreign_beta_1","type":"part.appended","ts":"2026-11-30T08:00:02Z","data":{"messageId":"m2","role":"assistant","part":{"kind":"text","text":"타 저장소 답변"}}}`+"\n",
	), 0o600)

	claudeHostFile := filepath.Join(claudeCfg, "projects", encA, "cl_existing_1.jsonl")
	_ = os.MkdirAll(filepath.Dir(claudeHostFile), 0o700)
	_ = os.WriteFile(claudeHostFile, []byte(
		`{"sessionId":"cl_existing_1","type":"user","message":{"content":"클로드 기존 질문"}}`+"\n"+
			`{"sessionId":"cl_existing_1","type":"assistant","message":{"content":[{"type":"text","text":"클로드 기존 답변"}]}}`+"\n",
	), 0o600)

	codexHostFile := filepath.Join(codexHome, "sessions", "2026", "11", "30", "rollout-019a0000-1111-2222-3333-444455556666.jsonl")
	_ = os.MkdirAll(filepath.Dir(codexHostFile), 0o700)
	_ = os.WriteFile(codexHostFile, []byte(
		`{"type":"session_meta","payload":{"id":"019a0000-1111-2222-3333-444455556666","cwd":"`+realRepoA+`"}}`+"\n"+
			`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"코덱스 기존 질문"}]}}`+"\n"+
			`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"코덱스 기존 답변"}]}}`+"\n",
	), 0o600)

	// 2. Write mock CLI harness scripts (`magi`, `claude`, `codex`) verifying Question #1 resume flags,
	//    exact repoRoot cwd, pure stdin prompt, pre-staged session file, and appending a new JSONL turn:
	binDir := filepath.Join(fakeHome, "fake-bin")
	_ = os.MkdirAll(binDir, 0o755)

	writeExec := func(name, body string) string {
		p := filepath.Join(binDir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\nset -eu\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}

	magiBin := writeExec("magi", `
PROMPT="$(cat)"
ONE_LINE="$(printf '%s' "$PROMPT" | tr '\n' '|')"
JSON_PROMPT="$(printf '%s' "$PROMPT" | python3 -c 'import json,sys; print(json.dumps(sys.stdin.read())[1:-1], end="")')"
CWD="$(pwd -P)"
SESS=""
PREV=""
for arg in "$@"; do
  if [ "$PREV" = "-session" ]; then SESS="$arg"; fi
  PREV="$arg"
done
if [ -n "$SESS" ]; then
  SFILE="$HOME/.magi-data/projects/`+encA+`/${SESS}.jsonl"
  if [ ! -f "$SFILE" ]; then
    echo "missing staged magi file: $SFILE" >&2
    exit 2
  fi
  printf '{"seq":4,"sessionId":"%s","type":"prompt.submitted","ts":"2026-11-30T08:05:00Z","data":{"messageId":"m3","parts":[{"kind":"text","text":"%s"}]}}\n' "$SESS" "$JSON_PROMPT" >> "$SFILE"
  printf '{"seq":5,"sessionId":"%s","type":"part.appended","ts":"2026-11-30T08:05:01Z","data":{"messageId":"m4","role":"assistant","part":{"kind":"text","text":"MAGI_APPENDED cwd=%s prompt=%s"}}}\n' "$SESS" "$CWD" "$ONE_LINE" >> "$SFILE"
  printf '{"sessionId":"%s","type":"part.appended","data":{"role":"assistant","part":{"kind":"text","text":"MAGI_APPENDED cwd=%s prompt=%s"}}}\n' "$SESS" "$CWD" "$ONE_LINE"
  printf '{"sessionId":"%s","type":"turn.finished","data":{}}\n' "$SESS"
else
  printf '{"sessionId":"s_brand_new","type":"part.appended","data":{"role":"assistant","part":{"kind":"text","text":"MAGI_FRESH prompt=%s"}}}\n' "$ONE_LINE"
  printf '{"sessionId":"s_brand_new","type":"turn.finished","data":{}}\n'
fi
`)

	claudeBin := writeExec("claude", `
PROMPT="$(cat)"
ONE_LINE="$(printf '%s' "$PROMPT" | tr '\n' '|')"
JSON_PROMPT="$(printf '%s' "$PROMPT" | python3 -c 'import json,sys; print(json.dumps(sys.stdin.read())[1:-1], end="")')"
CWD="$(pwd -P)"
SESS=""
PREV=""
for arg in "$@"; do
  if [ "$PREV" = "--resume" ]; then SESS="$arg"; fi
  PREV="$arg"
done
if [ -z "$SESS" ]; then
  echo "expected --resume on Question #1" >&2
  exit 2
fi
SFILE="$HOME/.claude/projects/`+encA+`/${SESS}.jsonl"
if [ ! -f "$SFILE" ]; then
  echo "missing staged claude file: $SFILE" >&2
  exit 2
fi
printf '{"sessionId":"%s","type":"user","message":{"content":"%s"}}\n' "$SESS" "$JSON_PROMPT" >> "$SFILE"
printf '{"sessionId":"%s","type":"assistant","message":{"content":[{"type":"text","text":"CLAUDE_APPENDED cwd=%s prompt=%s"}]}}\n' "$SESS" "$CWD" "$ONE_LINE" >> "$SFILE"
printf 'CLAUDE_APPENDED cwd=%s prompt=%s\n' "$CWD" "$ONE_LINE"
`)

	codexBin := writeExec("codex", `
PROMPT="$(cat)"
ONE_LINE="$(printf '%s' "$PROMPT" | tr '\n' '|')"
JSON_PROMPT="$(printf '%s' "$PROMPT" | python3 -c 'import json,sys; print(json.dumps(sys.stdin.read())[1:-1], end="")')"
CWD="$(pwd -P)"
SESS=""
PREV=""
for arg in "$@"; do
  if [ "$PREV" = "resume" ]; then SESS="$arg"; fi
  PREV="$arg"
done
if [ -z "$SESS" ]; then
  echo "expected exec ... resume <id> on Question #1, got: $*" >&2
  exit 2
fi
SFILE="$HOME/.codex/sessions/2026/11/30/rollout-${SESS}.jsonl"
if [ ! -f "$SFILE" ]; then
  echo "missing staged codex file: $SFILE" >&2
  exit 2
fi
printf '{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"%s"}]}}\n' "$JSON_PROMPT" >> "$SFILE"
printf '{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"CODEX_APPENDED cwd=%s prompt=%s"}]}}\n' "$CWD" "$ONE_LINE" >> "$SFILE"
printf '{"type":"thread.started","thread_id":"%s"}\n' "$SESS"
printf '{"type":"item.completed","item":{"type":"agent_message","text":"CODEX_APPENDED cwd=%s prompt=%s"}}\n' "$CWD" "$ONE_LINE"
printf '{"type":"turn.completed"}\n'
`)

	stateDir := filepath.Join(fakeHome, "nerv-state")
	st, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	mkDel := func(harness, bin string) port.DelegateAdapter {
		return delegate.NewCLIDelegate(delegate.Config{
			Harness:          harness,
			BinaryOverride:   bin,
			Zone:             zone.Secure,
			RepoRoot:         realRepoA,
			ExtraRepoRoots:   []string{realRepoB},
			StateRoot:        stateDir,
			DisableOSSandbox: true,
		})
	}

	// For magi, omit BinaryOverride so PrepareMagiRuntimeWithOptions sets MAGI_DATA_DIR=$HOME/.magi-data:
	magiDel := delegate.NewCLIDelegate(delegate.Config{
		Harness:          "magi",
		Zone:             zone.Secure,
		RepoRoot:         realRepoA,
		ExtraRepoRoots:   []string{realRepoB},
		StateRoot:        stateDir,
		DisableOSSandbox: true,
	})
	_ = magiBin

	svc := app.NewService(st, declass.New()).
		WithRepos(map[string]string{"alpha": realRepoA, "beta": realRepoB}).
		WithExecutionEngine(nil, runner.NewAllowlistExecutor(app.DefaultRunnerAllowlist()), map[string]port.DelegateAdapter{
			"magi":   magiDel,
			"claude": mkDel("claude", claudeBin),
			"codex":  mkDel("codex", codexBin),
		})
	localEP := zone.EndpointProfile{Name: "local-test", Zone: zone.Secure, ApprovedForSecure: true}
	svc.WithEndpoints([]zone.EndpointProfile{localEP})

	for _, spec := range []struct {
		seatID   string
		delegate string
	}{
		{"alpha-magi", "magi"},
		{"alpha-claude", "claude"},
		{"alpha-codex", "codex"},
	} {
		if err := svc.ProvisionSeat(ctx, archetype.Seat{
			SeatID:            spec.seatID,
			ArchetypeID:       archetype.BackendDev,
			Zone:              zone.Secure,
			RepoID:            "alpha",
			EndpointProfile:   "local-test",
			Delegate:          spec.delegate,
			Instructions:      "좌석 전용 기본 지침",
			AllowedNamespaces: []string{"services/**"},
		}, localEP); err != nil {
			t.Fatalf("ProvisionSeat %s: %v", spec.seatID, err)
		}
	}

	// 3. Question #1 on existing magi session MUST append directly without touching prior turns, attach seat instructions
	//    only onto the new user message (never duplicating Q:/A: history), run in realRepoA, sync back to host, and deduplicate transcript:
	qText := "첫 질문부터 캐시 적중 확인"
	wantWrappedOneLine := "좌석 전용 기본 지침||" + qText
	magiReply, err := svc.AskSeatDirectly(ctx, zone.Secure, "alpha-magi", "s_existing_magi_1", qText)
	if err != nil {
		t.Fatalf("AskSeatDirectly existing magi session failed: %v", err)
	}
	wantMagiPrefix := "MAGI_APPENDED cwd=" + realRepoA + " prompt="
	if !strings.HasPrefix(magiReply.Answer, wantMagiPrefix) ||
		strings.Contains(magiReply.Answer, "[NERV 시스템 작업 프로토콜 온보딩 - rev ") ||
		!strings.HasSuffix(magiReply.Answer, wantWrappedOneLine) ||
		strings.Contains(magiReply.Answer, "기존 터미널 질문 1") {
		t.Fatalf("expected magi Question #1 to resume in realRepoA with instructions+new-message wrapper (no user-prompt onboarding):\ngot:  %q\nwant prefix: %q suffix: %q", magiReply.Answer, wantMagiPrefix, wantWrappedOneLine)
	}
	syncedMagiRaw, err := os.ReadFile(magiHostFile)
	if err != nil || !strings.Contains(string(syncedMagiRaw), qText) || !strings.Contains(string(syncedMagiRaw), "기존 터미널 질문 1") {
		t.Fatalf("expected host magi .jsonl to preserve prior turn and append new turn, got:\n%s", string(syncedMagiRaw))
	}
	magiTranscript, err := svc.LoadSeatSessionTranscript(ctx, zone.Secure, "alpha-magi", "s_existing_magi_1")
	if err != nil || len(magiTranscript) != 2 {
		t.Fatalf("expected deduplicated 2-turn transcript [CLI turn 1, NERV turn 2], got %d: %+v (err=%v)", len(magiTranscript), magiTranscript, err)
	}
	if magiTranscript[0].Question != "기존 터미널 질문 1" || magiTranscript[1].Question != qText {
		t.Fatalf("unexpected transcript order: %+v", magiTranscript)
	}

	// 4. Question #1 on existing claude & codex sessions MUST ALSO resume, append, and sync back to host.
	//    Because claude & codex natively load persistent system instructions from isolated sessionHome
	//    (`.claude/CLAUDE.md`, `.codex/AGENTS.md`), user-prompt duplication is omitted while the staged
	//    sessionHome file carries the seat instructions outside compaction scope.
	clReply, err := svc.AskSeatDirectly(ctx, zone.Secure, "alpha-claude", "cl_existing_1", qText)
	if err != nil || !strings.HasPrefix(clReply.Answer, "CLAUDE_APPENDED cwd="+realRepoA+" prompt=") || strings.Contains(clReply.Answer, "[NERV 시스템 작업 프로토콜 온보딩 - rev ") || !strings.HasSuffix(clReply.Answer, qText) {
		t.Fatalf("expected claude Question #1 resume+append without user-prompt onboarding/duplication, got %+v (err=%v)", clReply, err)
	}
	clInstPath := filepath.Join(stateDir, "session-homes", "secure", "claude-alpha-claude", "cl_existing_1", ".claude", "CLAUDE.md")
	if clInstRaw, rErr := os.ReadFile(clInstPath); rErr != nil || !strings.Contains(string(clInstRaw), "좌석 전용 기본 지침") {
		t.Fatalf("expected claude seat instructions staged in %s, got %q (err=%v)", clInstPath, string(clInstRaw), rErr)
	}
	syncedClaudeRaw, _ := os.ReadFile(claudeHostFile)
	if !strings.Contains(string(syncedClaudeRaw), qText) || !strings.Contains(string(syncedClaudeRaw), "클로드 기존 질문") {
		t.Fatalf("expected host claude .jsonl to preserve prior turn and append new turn, got:\n%s", string(syncedClaudeRaw))
	}

	cdxReply, err := svc.AskSeatDirectly(ctx, zone.Secure, "alpha-codex", "019a0000-1111-2222-3333-444455556666", qText)
	if err != nil || !strings.HasPrefix(cdxReply.Answer, "CODEX_APPENDED cwd="+realRepoA+" prompt=") || strings.Contains(cdxReply.Answer, "[NERV 시스템 작업 프로토콜 온보딩 - rev ") || !strings.HasSuffix(cdxReply.Answer, qText) {
		t.Fatalf("expected codex Question #1 resume+append without user-prompt onboarding/duplication, got %+v (err=%v)", cdxReply, err)
	}
	cdxInstPath := filepath.Join(stateDir, "session-homes", "secure", "codex-alpha-codex", "019a0000-1111-2222-3333-444455556666", ".codex", "AGENTS.md")
	if cdxInstRaw, rErr := os.ReadFile(cdxInstPath); rErr != nil || !strings.Contains(string(cdxInstRaw), "좌석 전용 기본 지침") {
		t.Fatalf("expected codex seat instructions staged in %s, got %q (err=%v)", cdxInstPath, string(cdxInstRaw), rErr)
	}
	syncedCodexRaw, _ := os.ReadFile(codexHostFile)
	if !strings.Contains(string(syncedCodexRaw), qText) || !strings.Contains(string(syncedCodexRaw), "코덱스 기존 질문") {
		t.Fatalf("expected host codex rollout .jsonl to preserve prior turn and append new turn, got:\n%s", string(syncedCodexRaw))
	}

	// 5. Cross-repo isolation: attempting to use repoB's session ID on repoA's seat MUST NOT stage repoB's session!
	foreignReply, err := svc.AskSeatDirectly(ctx, zone.Secure, "alpha-magi", "s_foreign_beta_1", "타 저장소 세션 접근 시도")
	if err != nil {
		t.Fatalf("AskSeatDirectly foreign session ID failed: %v", err)
	}
	if !strings.HasPrefix(foreignReply.Answer, "MAGI_FRESH ") {
		t.Fatalf("SECURITY regression: foreign repo session was staged onto alpha-magi: %q", foreignReply.Answer)
	}
	foreignRawAfter, _ := os.ReadFile(magiForeignFile)
	if strings.Contains(string(foreignRawAfter), "타 저장소 세션 접근 시도") {
		t.Fatalf("SECURITY regression: foreign repo session file was modified!")
	}
}

type needsInputFakeDelegate struct {
	delegate string
	out      port.RunOutput
	lastCell string
}

func (f *needsInputFakeDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{Delegate: f.delegate, Healthy: true}, nil
}
func (f *needsInputFakeDelegate) Consult(context.Context, port.ConsultRequest) (port.RunOutput, error) {
	return f.out, nil
}
func (f *needsInputFakeDelegate) Execute(_ context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	f.lastCell = req.CellPath
	return f.out, nil
}
func (f *needsInputFakeDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{Verdict: &port.VerifyVerdict{Passed: true}}, nil
}
func (f *needsInputFakeDelegate) Name() string                            { return f.delegate }
func (f *needsInputFakeDelegate) Interrupt(context.Context, string) error { return nil }
func (f *needsInputFakeDelegate) ModelFamily() string                     { return "test-family" }
func (f *needsInputFakeDelegate) TemplateCapabilities() []archetype.Capability {
	return []archetype.Capability{archetype.CapRepoRead, archetype.CapCellWrite}
}
func (f *needsInputFakeDelegate) SupportsResidentExecution() bool { return true }

func TestAutonomousSolveNoDiffCompletionAndNeedsUserInput(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()
	repoDir, _ := initBillingRepo(t)

	st, err := jsonl.New(filepath.Join(tmp, "state"))
	if err != nil {
		t.Fatal(err)
	}
	cells, err := cell.NewGitWorktreeProvider(repoDir, filepath.Join(tmp, "cells"))
	if err != nil {
		t.Fatal(err)
	}
	runners := runner.NewAllowlistExecutor(app.DefaultRunnerAllowlist())
	svc := app.NewService(st, declass.New()).
		WithRepos(map[string]string{"default": repoDir}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })
	ep := zone.EndpointProfile{Name: "corp-gw", Zone: zone.Secure, Harnesses: []string{"codex"}, BaseURL: "https://gw.local/v1", FallbackModel: "m1", ApprovedForSecure: true}
	svc.WithEndpoints([]zone.EndpointProfile{ep})

	del := &needsInputFakeDelegate{delegate: "codex", out: port.RunOutput{Text: "최근 커밋 검토 완료: 회귀 위험이나 누락 사항 없습니다.\n위 검토 항목 중 코드 수정을 원하시는 항목을 알려주시면 별도 케이스로 반영하겠습니다."}}
	svc.WithExecutionEngine(cells, runners, map[string]port.DelegateAdapter{"codex": del})
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "sec-codex", ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure, Delegate: "codex",
		EndpointProfile: "corp-gw", Model: "m1", AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}

	// 1. No-diff clean review MUST complete Verified (not falsely escalated to Decision Inbox),
	//    and use a separate case checkout while preserving the dialogue session in ListSeatInquiries.
	if _, err := svc.AskSeatDirectly(ctx, zone.Secure, "sec-codex", "shared-sess-1", "현재 브랜치 상태 확인해 줘"); err != nil {
		t.Fatal(err)
	}
	dialogueCell := del.lastCell
	if dialogueCell == "" {
		t.Fatal("expected dialogue to use AcquireSessionCell")
	}
	if _, err := svc.OpenCase(ctx, "CASE-REVIEW-1", "최근 커밋 검토", zone.Secure, 30, 2.0); err != nil {
		t.Fatal(err)
	}
	res1, err := svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{
		CaseID: "CASE-REVIEW-1", SeatID: "sec-codex", SessionID: "shared-sess-1", TargetBranch: "main",
	})
	if err != nil || res1.ResultingHillState != caseflow.Verified {
		t.Fatalf("expected clean no-diff review to finish Verified, got %+v (err=%v)", res1, err)
	}
	if del.lastCell == "" || del.lastCell == dialogueCell || del.lastCell == repoDir {
		t.Fatalf("expected isolated case checkout, got %q (dialogue %q)", del.lastCell, dialogueCell)
	}
	inqs, err := svc.ListSeatInquiries(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	foundCaseWork := false
	for _, inq := range inqs["sec-codex"] {
		if inq.Source == "case_work" && inq.CaseID == "CASE-REVIEW-1" && inq.SessionID == "shared-sess-1" {
			foundCaseWork = true
			break
		}
	}
	if !foundCaseWork {
		t.Fatalf("expected ListSeatInquiries to project case_work onto shared-sess-1, got %+v", inqs["sec-codex"])
	}

	// 2. Native NeedsUserInput=true MUST pause in BlockedOnDecision even without question markers in text.
	del.out = port.RunOutput{Text: "옵션 A와 B를 정리했습니다.", NeedsUserInput: true}
	if _, err := svc.OpenCase(ctx, "CASE-NEED-INPUT-1", "배포 전략 선택", zone.Secure, 30, 2.0); err != nil {
		t.Fatal(err)
	}
	res2, err := svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{
		CaseID: "CASE-NEED-INPUT-1", SeatID: "sec-codex", SessionID: "shared-sess-1", TargetBranch: "main",
	})
	if err != nil || res2.ResultingHillState != caseflow.BlockedOnDecision {
		t.Fatalf("expected NeedsUserInput=true to pause in BlockedOnDecision, got %+v (err=%v)", res2, err)
	}
}

type multiSeatStepFakeDelegate struct {
	delegate string
	fn       func(req port.ExecuteRequest) (port.RunOutput, error)
}

func (f *multiSeatStepFakeDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{Delegate: f.delegate, Healthy: true}, nil
}
func (f *multiSeatStepFakeDelegate) Consult(context.Context, port.ConsultRequest) (port.RunOutput, error) {
	return port.RunOutput{Text: "ok"}, nil
}
func (f *multiSeatStepFakeDelegate) Execute(_ context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	return f.fn(req)
}
func (f *multiSeatStepFakeDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{Verdict: &port.VerifyVerdict{Passed: true}}, nil
}
func (f *multiSeatStepFakeDelegate) Name() string                            { return f.delegate }
func (f *multiSeatStepFakeDelegate) Interrupt(context.Context, string) error { return nil }
func (f *multiSeatStepFakeDelegate) ModelFamily() string                     { return "test-family" }
func (f *multiSeatStepFakeDelegate) TemplateCapabilities() []archetype.Capability {
	return []archetype.Capability{archetype.CapRepoRead, archetype.CapCellWrite}
}
func (f *multiSeatStepFakeDelegate) SupportsResidentExecution() bool { return true }

type stepTestRunner struct {
	id    string
	pass  bool
	calls int
}

func (r *stepTestRunner) RunTaskChecks(_ context.Context, dir string, task pact.Task) ([]port.RunnerResult, error) {
	if len(task.VerifyCmds) != 1 || task.VerifyCmds[0].RunnerID != r.id || task.VerifyCmds[0].Cwd != "." || len(task.VerifyCmds[0].Args) != 0 {
		return nil, fmt.Errorf("unexpected runner")
	}
	if _, err := os.Stat(filepath.Join(dir, "partial.txt")); err != nil {
		return nil, err
	}
	r.calls++
	return []port.RunnerResult{{RunnerID: r.id, Passed: r.pass}}, nil
}

func TestPlanCaseStepsAndMultiSeatStepExecution(t *testing.T) {
	for _, id := range []string{"go-test", "gradle-test"} {
		t.Run(id, func(t *testing.T) { testMultiSeatRunner(t, id) })
	}
}

func testMultiSeatRunner(t *testing.T, id string) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()
	repoDir, _ := initBillingRepo(t)

	st, err := jsonl.New(filepath.Join(tmp, "state"))
	if err != nil {
		t.Fatal(err)
	}
	cells, err := cell.NewGitWorktreeProvider(repoDir, filepath.Join(tmp, "cells"))
	if err != nil {
		t.Fatal(err)
	}
	var provider port.CellProvider = cells
	repoID := ""
	if id != "go-test" {
		repoID = "default"
		provider, err = cell.NewMultiRepoProvider(map[string]string{"default": repoDir}, "default", t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
	}
	runners := &stepTestRunner{id: id}
	condition := "change+go-test"
	if id != "go-test" {
		condition = "change+test:" + id
	}
	svc := app.NewService(st, declass.New()).
		WithRepos(map[string]string{"default": repoDir}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })
	ep := zone.EndpointProfile{
		Name: "corp-gw", Zone: zone.Secure, Harnesses: []string{"codex", "magi"},
		BaseURL: "https://gw.local/v1", FallbackModel: "m1", ApprovedForSecure: true,
	}
	svc.WithEndpoints([]zone.EndpointProfile{ep})

	if id != "go-test" {
		svc.WithProjects(map[string]delivery.Project{"java": {RepoID: "default", Zone: zone.Secure, VerificationRunners: []string{id}}})
	}
	var backendRuns int
	var qaRuns int
	var qaSawStep1File bool
	var qaSawHandoff bool
	qaTaskID := ""
	qaPauseOnce := true
	invalidDraft := false
	deliverChange := false
	qaSession := ""

	codexDel := &multiSeatStepFakeDelegate{
		delegate: "codex",
		fn: func(req port.ExecuteRequest) (port.RunOutput, error) {
			if strings.Contains(req.DirectPrompt, "실행 단계(Todo) 초안") {
				if id == "gradle-test" && !strings.Contains(req.DirectPrompt, "승인 테스트 ID: gradle-test") {
					t.Fatal("missing approved runner hint")
				}
				if invalidDraft {
					return port.RunOutput{Text: "계획을 세우겠습니다."}, nil
				}
				return port.RunOutput{
					Text: "투두 초안:\n- [ ] @seat-backend [change] 백엔드 핸들러 구현\n- [ ] @seat-qa [" + condition + "] 통합 테스트 작성",
				}, nil
			}
			backendRuns++
			if err := os.WriteFile(filepath.Join(req.CellPath, "services", "billing", "step1.txt"), []byte("from-backend\n"), 0o600); err != nil {
				return port.RunOutput{}, err
			}
			return port.RunOutput{Text: "백엔드 핸들러 구현 완료 (step1.txt 생성)"}, nil
		},
	}
	magiDel := &multiSeatStepFakeDelegate{
		delegate: "magi",
		fn: func(req port.ExecuteRequest) (port.RunOutput, error) {
			if req.Task.TaskID == "only-test" {
				return port.RunOutput{Text: "테스트 준비 완료"}, nil
			}
			qaRuns++
			if qaSession == "" {
				qaSession = req.Task.SessionID
			}
			if req.Task.SessionID != qaSession || req.Task.TaskID != qaTaskID {
				t.Fatalf("wrong resumed assignment %+v", req.Task)
			}
			if raw, err := os.ReadFile(filepath.Join(req.CellPath, "services", "billing", "step1.txt")); err == nil && strings.Contains(string(raw), "from-backend") {
				qaSawStep1File = true
			}
			if strings.Contains(req.DirectPrompt, "백엔드 핸들러 구현 완료") {
				qaSawHandoff = true
			}
			if qaRuns == 1 {
				req.OnOutput("- [ ] 경계값 검증\n")
				return port.RunOutput{Text: "원인을 찾았습니다. 이제 수정하겠습니다."}, nil
			}
			if qaPauseOnce {
				qaPauseOnce = false
				if err := os.WriteFile(filepath.Join(req.CellPath, "partial.txt"), []byte("draft"), 0600); err != nil {
					return port.RunOutput{}, err
				}
				return port.RunOutput{Text: "테스트 범위를 스모크만 돌릴지 전체로 돌릴지 확인 부탁합니다.", NeedsUserInput: true}, nil
			}
			req.OnOutput("- [x] 경계값 검증\n")
			deliverChange = deliverChange || strings.Contains(req.DirectPrompt, "전체 통합 테스트 작성으로 진행해 줘")
			if _, err := os.Stat(filepath.Join(req.CellPath, "partial.txt")); err != nil {
				return port.RunOutput{}, err
			}
			if runners.calls == 0 {
				var nativeAnswer string
				withdraw, err := req.OnQuestion("call-1", "어느 범위를 검토할까요?", []string{"전체", "일부"}, func(_ context.Context, reply string) error { nativeAnswer = reply; return nil })
				if err != nil {
					return port.RunOutput{}, err
				}
				defer withdraw()
				pending, err := svc.LoadCase(ctx, "CASE-MULTI-1")
				if err != nil {
					return port.RunOutput{}, err
				}
				if pending.State != caseflow.BlockedOnDecision {
					t.Fatalf("question not visible before turn end: %s", pending.State)
				}
				for _, card := range pending.Decisions {
					if card.NativeQuestion != nil && card.NativeQuestion.CallID == "call-1" {
						if err := svc.ResolveDecision(ctx, pending.ID, card.DecisionID, "answer_1"); err != nil {
							t.Fatal(err)
						}
						if err := svc.ResolveDecision(ctx, pending.ID, card.DecisionID, "answer_2"); err == nil {
							t.Fatal("accepted duplicate answer")
						}
					}
				}
				if nativeAnswer != "전체" {
					t.Fatalf("native answer = %q", nativeAnswer)
				}
			}
			if err := os.WriteFile(filepath.Join(req.CellPath, "services", "billing", "step2.txt"), []byte("from-qa\n"), 0o600); err != nil {
				return port.RunOutput{}, err
			}
			return port.RunOutput{Text: "통합 테스트 작성 완료 (step2.txt 생성)"}, nil
		},
	}

	svc.WithExecutionEngine(provider, runners, map[string]port.DelegateAdapter{
		"codex": codexDel,
		"magi":  magiDel,
	})
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "seat-backend", ArchetypeID: archetype.BackendDev, Zone: zone.Secure, Delegate: "codex",
		EndpointProfile: "corp-gw", Model: "m1", AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "seat-qa", RepoID: repoID, ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure, Delegate: "magi",
		EndpointProfile: "corp-gw", Model: "m1", AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID: "CASE-MULTI-1", Goal: "결제 핸들러 구현 및 통합 테스트", AssignedSeat: "seat-backend",
		Zone: zone.Secure, MaxMinutes: 30, MaxCostUSD: 2.0,
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Lead seat drafts multi-seat Todo steps.
	planRes, err := svc.PlanCaseSteps(ctx, app.PlanCaseStepsRequest{
		CaseID: "CASE-MULTI-1", SeatID: "seat-backend",
	})
	if err != nil {
		t.Fatalf("PlanCaseSteps failed: %v", err)
	}
	if len(planRes.Steps) != 2 || planRes.Steps[0].AssignedSeat != "seat-backend" || planRes.Steps[1].AssignedSeat != "seat-qa" {
		t.Fatalf("expected 2 multi-seat steps (@seat-backend, @seat-qa), got %+v", planRes.Steps)
	}

	qaTaskID = planRes.Steps[1].StepID
	invalidDraft = true
	if _, err := svc.PlanCaseSteps(ctx, app.PlanCaseStepsRequest{CaseID: "CASE-MULTI-1", SeatID: "seat-backend"}); err == nil {
		t.Fatal("malformed draft replaced existing plan")
	}
	held := svc.ListCaseSteps("CASE-MULTI-1", zone.Secure, zone.Secure)
	if len(held) != 2 || held[1].Completion != condition || held[1].AssignedSession == "" {
		t.Fatalf("lost execution plan: %+v", held)
	}
	unfinished, err := svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{CaseID: "CASE-MULTI-1", TargetBranch: "main"})
	if err != nil || unfinished.ResultingHillState != caseflow.BlockedOnDecision || unfinished.Steps[1].Status == "done" || len(unfinished.Steps[1].Todos) != 1 || unfinished.Steps[1].Todos[0].Status != "pending" {
		t.Fatalf("unfinished change accepted or not escalated to inbox: %+v, %v", unfinished, err)
	}
	// 2. First autonomous run executes step 1 on seat-backend, merges step1.txt to main,
	//    then hands off to seat-qa which sees step1.txt + handoff summary and pauses via NeedsUserInput.
	res1, err := svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{
		CaseID: "CASE-MULTI-1", TargetBranch: "main",
	})
	if err != nil || res1.ResultingHillState != caseflow.BlockedOnDecision {
		t.Fatalf("expected mid-way pause in BlockedOnDecision, got %+v (err=%v)", res1, err)
	}
	if backendRuns != 1 || qaRuns != 2 {
		t.Fatalf("expected backendRuns=1, qaRuns=2, got %d, %d", backendRuns, qaRuns)
	}
	if !qaSawStep1File || !qaSawHandoff {
		t.Fatalf("expected seat-qa to inherit step1.txt (%v) and handoff summary (%v)", qaSawStep1File, qaSawHandoff)
	}
	midSteps := svc.ListCaseSteps("CASE-MULTI-1", zone.Secure, zone.Secure)
	if len(midSteps) != 2 || midSteps[0].Status != "done" || midSteps[1].Status != "in_progress" {
		t.Fatalf("expected step 1 done and step 2 in_progress, got %+v", midSteps)
	}

	if err := exec.Command("git", "-C", repoDir, "cat-file", "-e", "main:partial.txt").Run(); err == nil {
		t.Fatal("unanswered turn was merged")
	}
	paused, err := svc.LoadCase(ctx, "CASE-MULTI-1")
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range paused.Decisions {
		if d.NativeQuestion != nil && !d.Resolved {
			if err := svc.AnswerNativeQuestion(ctx, paused.ID, d.DecisionID, "전체 통합 테스트 작성으로 진행해 줘"); err != nil {
				t.Fatal(err)
			}
		}
	}
	// 3. Resume autonomous solve: skips already-done step 1 (backendRuns stays 1) and completes step 2 on seat-qa.
	res2, err := svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{
		CaseID: "CASE-MULTI-1", TargetBranch: "main",
	})
	if err != nil || res2.ResultingHillState != caseflow.BlockedOnDecision || runners.calls != 1 {
		t.Fatalf("failed check did not keep step pending and escalate to inbox: %+v, %v", res2, err)
	}
	if err := exec.Command("git", "-C", repoDir, "cat-file", "-e", "main:partial.txt").Run(); err == nil {
		t.Fatal("failed check advanced main")
	}
	runners.pass = true
	res2, err = svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{CaseID: "CASE-MULTI-1", TargetBranch: "main"})
	if err != nil || res2.ResultingHillState != caseflow.Verified || res2.MergeCommitSHA == "" {
		t.Fatalf("expected resumed multi-seat solve to finish Verified with MergeCommitSHA, got %+v (err=%v)", res2, err)
	}
	entries, err := svc.ListCaseAgentOutputs(ctx, "CASE-MULTI-1", zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	var failed, passed bool
	for _, entry := range entries {
		if entry.Mode == "step_test" && entry.TaskID == qaTaskID && strings.Contains(entry.Excerpt, "runner="+id+" ") {
			failed = failed || entry.Status == app.OutputStatusFailed
			passed = passed || entry.Status == app.OutputStatusCompleted && strings.Contains(entry.Excerpt, "revision="+res2.MergeCommitSHA)
		}
	}
	if !failed || !passed {
		t.Fatalf("runner evidence failed=%v passed=%v", failed, passed)
	}
	if !deliverChange || backendRuns != 1 || qaRuns != 4 || runners.calls != 2 {
		t.Fatalf("unexpected final dispatch counts or answer: backend=%d qa=%d checks=%d received=%v", backendRuns, qaRuns, runners.calls, deliverChange)
	}
	finalSteps := svc.ListCaseSteps("CASE-MULTI-1", zone.Secure, zone.Secure)
	if len(finalSteps) != 2 || finalSteps[0].Status != "done" || finalSteps[1].Status != "done" {
		t.Fatalf("expected all steps done, got %+v", finalSteps)
	}
	for _, rel := range []string{"services/billing/step1.txt", "services/billing/step2.txt"} {
		if out, err := exec.Command("git", "-C", repoDir, "show", "main:"+rel).CombinedOutput(); err != nil {
			t.Fatalf("expected %s on main branch, err=%v (%s)", rel, err, string(out))
		}
	}

	if _, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{ID: "CASE-TEST-ONLY", Goal: "run tests", AssignedSeat: "seat-qa", Zone: zone.Secure, MaxMinutes: 20, MaxCostUSD: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveCaseSteps("CASE-TEST-ONLY", zone.Secure, []app.CaseStep{{StepID: "only-test", Title: "verify", AssignedSeat: "seat-qa", Completion: strings.TrimPrefix(condition, "change+")}}); err != nil {
		t.Fatal(err)
	}
	only, err := svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{CaseID: "CASE-TEST-ONLY", TargetBranch: "main"})
	if err != nil || only.ResultingHillState != caseflow.Verified || runners.calls != 3 || only.MergeCommitSHA != "" {
		t.Fatalf("test only: calls=%d state=%v merge=%q err=%v", runners.calls, only.ResultingHillState, only.MergeCommitSHA, err)
	}
}

func TestAssignedStepsUseEachRepositoryDefaultBranch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	leadRepo, _ := initBillingRepo(t)
	workerRepo, _ := initBillingRepo(t)
	if out, err := exec.Command("git", "-C", workerRepo, "branch", "-m", "develop").CombinedOutput(); err != nil {
		t.Fatalf("rename branch: %v %s", err, out)
	}
	repos := map[string]string{"lead": leadRepo, "worker": workerRepo}
	state, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cells, err := cell.NewMultiRepoProvider(repos, "lead", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ep := zone.EndpointProfile{Name: "gateway", Zone: zone.Secure, Harnesses: []string{"codex"}, BaseURL: "https://gw.local/v1", FallbackModel: "m1", ApprovedForSecure: true}
	var tasks []string
	delegate := &multiSeatStepFakeDelegate{delegate: "codex", fn: func(req port.ExecuteRequest) (port.RunOutput, error) {
		tasks = append(tasks, req.Task.TaskID)
		return port.RunOutput{Text: "done"}, os.WriteFile(filepath.Join(req.CellPath, "result.txt"), []byte(req.Task.TaskID), 0600)
	}}
	svc := app.NewService(state, declass.New()).WithRepositoryPorts(gitrepo.Local()).WithRepos(repos).WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true }).WithEndpoints([]zone.EndpointProfile{ep}).WithExecutionEngine(cells, nil, map[string]port.DelegateAdapter{"codex": delegate})
	for _, id := range []string{"lead", "worker"} {
		seat := archetype.Seat{SeatID: id, RepoID: id, ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure, Delegate: "codex", EndpointProfile: ep.Name, Model: "m1", AllowedNamespaces: []string{"services/**"}}
		if err := svc.ProvisionSeat(ctx, seat, ep); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		id       string
		steps    []app.CaseStep
		expected string
	}{
		{"MIXED", []app.CaseStep{{StepID: "lead-step", Title: "lead task", AssignedSeat: "lead"}, {StepID: "worker-step", Title: "worker task", AssignedSeat: "worker"}}, "lead-step,worker-step"},
		{"SINGLE", []app.CaseStep{{StepID: "manual-step", Title: "manual task", AssignedSeat: "lead"}}, "manual-step"},
	} {
		tasks = nil
		if _, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{ID: tc.id, Goal: "apply updates", AssignedSeat: "lead", Zone: zone.Secure, MaxMinutes: 30, MaxCostUSD: 2}); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.SaveCaseSteps(tc.id, zone.Secure, tc.steps); err != nil {
			t.Fatal(err)
		}
		result, err := svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{CaseID: tc.id})
		if err != nil || result.ResultingHillState != caseflow.Verified || strings.Join(tasks, ",") != tc.expected {
			t.Fatalf("%s: tasks=%v result=%+v err=%v", tc.id, tasks, result, err)
		}
	}
	for _, r := range []struct{ repo, branch, task string }{{leadRepo, "main", "manual-step"}, {workerRepo, "develop", "worker-step"}} {
		out, err := exec.Command("git", "-C", r.repo, "show", r.branch+":result.txt").CombinedOutput()
		if err != nil || string(out) != r.task {
			t.Fatalf("%s result: %q, %v", r.branch, out, err)
		}
	}
}

type consultReviewJudge struct {
	port.ExternalConnector
	calls int
}

func (*consultReviewJudge) Zone() zone.Zone { return zone.Secure }
func (j *consultReviewJudge) Judge(context.Context, string, any) (port.Judgment, error) {
	j.calls++
	return port.Judgment{Verdict: "incomplete", Reason: "Include the missing result."}, nil
}
func TestReadOnlyReviewKeepsIncompleteReason(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo, _ := initBillingRepo(t)
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cells, err := cell.NewGitWorktreeProvider(repo, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New()).WithRepos(map[string]string{"default": repo}).WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, Harnesses: []string{"codex"}, BaseURL: "https://gw.local/v1", FallbackModel: "m1", ApprovedForSecure: true}
	svc.WithEndpoints([]zone.EndpointProfile{ep})
	svc.WithExecutionEngine(cells, runner.NewAllowlistExecutor(app.DefaultRunnerAllowlist()), map[string]port.DelegateAdapter{"codex": &needsInputFakeDelegate{delegate: "codex", out: port.RunOutput{Text: "Partial analysis."}}})
	if err := svc.ProvisionSeat(ctx, archetype.Seat{SeatID: "reader", AllowedNamespaces: []string{"services/**"}, ArchetypeID: archetype.CodeReadOnly, Zone: zone.Secure, Delegate: "codex", EndpointProfile: "local", Model: "m1"}, ep); err != nil {
		t.Fatal(err)
	}
	c, err := svc.OpenCase(ctx, "CASE-R", "Review", zone.Secure, 30, 2)
	if err != nil {
		t.Fatal(err)
	}
	judge := &consultReviewJudge{}
	svc.WithJudges(map[zone.Zone]port.JudgmentProvider{zone.Secure: judge})
	res, err := svc.SolveCaseAutonomously(ctx, app.AutonomousSolveRequest{CaseID: c.ID, SeatID: "reader", SessionID: "review"})
	if err != nil {
		t.Fatal(err)
	}
	if judge.calls != 1 || res.ResultingHillState != caseflow.Coordinating {
		t.Fatalf("calls %d, result %+v", judge.calls, res)
	}
	count := 0
	for _, out := range svc.CaseAgentOutputsForLoaded(c, zone.Secure, nil) {
		if out.Status == "incomplete" && out.SessionID == "review" && out.Excerpt == "Include the missing result." {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected a single assessment without an automatic retry, got %d", count)
	}
}

type lifecycleReviewJudge struct {
	consultReviewJudge
	closed int
}

func (j *lifecycleReviewJudge) CloseWorkers() { j.closed++ }

func TestJudgeReplacementAndShutdown(t *testing.T) {
	t.Parallel()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New())
	old, next := &lifecycleReviewJudge{}, &lifecycleReviewJudge{}
	active := map[zone.Zone]port.JudgmentProvider{zone.Secure: old}
	svc.WithJudges(active)
	if err := svc.ApplyRuntimeConfig(app.RuntimeConfigBundle{Judges: active}); err != nil {
		t.Fatal(err)
	}
	if old.closed != 0 {
		t.Fatal("still active judge was closed")
	}
	if err := svc.ApplyRuntimeConfig(app.RuntimeConfigBundle{Judges: map[zone.Zone]port.JudgmentProvider{zone.Secure: next}}); err != nil {
		t.Fatal(err)
	}
	if old.closed != 1 || next.closed != 0 {
		t.Fatalf("reload old=%d new=%d", old.closed, next.closed)
	}
	svc.CloseWorkers()
	if old.closed != 1 || next.closed != 1 {
		t.Fatalf("shutdown old=%d new=%d", old.closed, next.closed)
	}
}
