package delegate

import "testing"

func TestNormalizeAgentStreamLine_ToolLifecycleAndHarnessInterventions(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		line string
		want string
	}{
		{
			name: "magi part.appended tool-call with callId emits tool:start",
			line: `{"type":"part.appended","data":{"role":"assistant","part":{"kind":"tool-call","toolCall":{"callId":"call_1","name":"read","args":{"path":"main.go"}}}}}`,
			want: `[tool:start] read#call_1 | {"path":"main.go"}`,
		},
		{
			name: "magi tool.finished with callId and durationMs emits tool:done",
			line: `{"type":"tool.finished","data":{"callId":"call_1","tool":"read","durationMs":320,"output":"42 lines"}}`,
			want: `[tool:done] read#call_1 (320ms) => 42 lines`,
		},
		{
			name: "magi tool.failed with callId and exitCode emits tool:fail",
			line: `{"type":"tool.failed","data":{"callId":"call_2","tool":"bash","exitCode":1,"durationMs":1460,"error":"test failed"}}`,
			want: `[tool:fail] bash#call_2 (exit 1) (1.5s) => test failed`,
		},
		{
			name: "claude tool_use with id emits tool:start",
			line: `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"toolu_99","name":"Bash","input":{"command":"go test ./..."}}]}}`,
			want: `[tool:start] Bash#toolu_99 | {"command":"go test ./..."}`,
		},
		{
			name: "claude tool_result success emits tool:done with callId",
			line: `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_99","content":"ok\tpkg"}]}}`,
			want: `[tool:done] #toolu_99 => ok pkg`,
		},
		{
			name: "opencode running tool emits tool:start",
			line: `{"type":"tool","part":{"callID":"oc_1","tool":"grep","state":{"status":"running","input":{"pattern":"TODO"}}}}`,
			want: `[tool:start] grep#oc_1 | {"pattern":"TODO"}`,
		},
		{
			name: "opencode completed tool with callID emits tool:done",
			line: `{"type":"tool","part":{"callID":"oc_1","tool":"grep","state":{"status":"completed","duration_ms":85,"output":"3 matches"}}}`,
			want: `[tool:done] grep#oc_1 (85ms) => 3 matches`,
		},
		{
			name: "magi council progressHint emits [council]",
			line: `{"type":"council.progress","data":{"progressHint":"검증 범위를 좁혀서 재확인하세요"}}`,
			want: `[council] 검증 범위를 좁혀서 재확인하세요`,
		},
		{
			name: "magi harness guardrail intervention emits [harness]",
			line: `{"type":"harness.guardrail","data":{"policy":"protected_paths","message":"보호 경로 쓰기 차단됨"}}`,
			want: `[harness] protected_paths: 보호 경로 쓰기 차단됨`,
		},
		{
			name: "magi incremental thinking delta emits [thinking]",
			line: `{"type":"part.delta","data":{"kind":"reasoning","delta":"먼저 락 경합 여부를 확인합니다."}}`,
			want: `[thinking] 먼저 락 경합 여부를 확인합니다.`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := normalizeAgentStreamLine(tc.line)
			if got != tc.want {
				t.Fatalf("normalizeAgentStreamLine:\n got: %q\nwant: %q", got, tc.want)
			}
		})
	}
}
