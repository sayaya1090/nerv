package delegate

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCacheUsageTracksLastInputAndOutputSeparately(t *testing.T) {
	t.Parallel()
	// Claude multi-step stream: step 1 has 30k input, step 2 has 40k input; result sums to 70k.
	claudeRaw := strings.Join([]string{
		`{"type":"assistant","message":{"usage":{"input_tokens":2000,"cache_creation_input_tokens":0,"cache_read_input_tokens":28000}}}`,
		`{"type":"assistant","message":{"usage":{"input_tokens":3000,"cache_creation_input_tokens":0,"cache_read_input_tokens":37000}}}`,
		`{"type":"result","usage":{"input_tokens":5000,"cache_creation_input_tokens":0,"cache_read_input_tokens":65000,"output_tokens":420}}`,
	}, "\n")
	cu := readCacheUsage("claude", claudeRaw)
	if cu == nil {
		t.Fatalf("expected non-nil claude CacheUsage")
	}
	if cu.InputTokens != 70000 || cu.ReadTokens != 65000 {
		t.Fatalf("unexpected cumulative claude usage: %+v", cu)
	}
	if cu.LastInputTokens != 40000 || cu.OutputTokens != 420 {
		t.Fatalf("expected LastInputTokens=40000 OutputTokens=420, got %+v", cu)
	}

	// OpenCode multi-step stream: step 1 = 10k, step 2 = 15k -> LastInputTokens = 15k, OutputTokens = 300.
	opencodeRaw := strings.Join([]string{
		`{"type":"step_finish","part":{"tokens":{"input":1000,"output":100,"cache":{"read":9000,"write":0}}}}`,
		`{"type":"step_finish","part":{"tokens":{"input":2000,"output":200,"cache":{"read":13000,"write":0}}}}`,
	}, "\n")
	oc := readCacheUsage("opencode", opencodeRaw)
	if oc == nil || oc.LastInputTokens != 15000 || oc.OutputTokens != 300 || oc.InputTokens != 25000 {
		t.Fatalf("unexpected opencode usage: %+v", oc)
	}

	// AGY transcript multi-step: step 1 = 12k, step 2 = 18k -> LastInputTokens = 18k, OutputTokens = 250.
	p := filepath.Join(t.TempDir(), "transcript.jsonl")
	content := strings.Join([]string{
		`{"step_index":1,"input_tokens":2000,"cache_read_tokens":10000,"output_tokens":100}`,
		`{"step_index":2,"input_tokens":3000,"cache_read_tokens":15000,"output_tokens":150}`,
	}, "\n") + "\n"
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	ag := agyTranscriptUsage(p, 0)
	if ag == nil || ag.LastInputTokens != 18000 || ag.OutputTokens != 250 || ag.InputTokens != 30000 {
		t.Fatalf("unexpected agy transcript usage: %+v", ag)
	}
}

func TestResidentNativeACPPopulatesLastInputAndOutputTokens(t *testing.T) {
	t.Parallel()
	frames := make(chan rpcMessage, 8)
	var written bytes.Buffer
	rpc := &nativeRPC{input: json.NewEncoder(&written), frames: frames}

	frames <- rpcMessage{Method: "session/update", Params: json.RawMessage(`{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"최종 요약: 이상 없습니다."}}}`)}
	frames <- rpcMessage{ID: json.RawMessage("1"), Result: json.RawMessage(`{"stopReason":"end_turn","usage":{"totalTokens":1200,"inputTokens":200,"outputTokens":100,"cachedReadTokens":900}}`)}

	out, err := rpc.turn(context.Background(), context.Background(), "agy", "s", nil, residentTurn{prompt: "상태 확인"}, nil)
	if err != nil {
		t.Fatalf("rpc.turn error: %v", err)
	}
	if out.Text != "최종 요약: 이상 없습니다." {
		t.Fatalf("unexpected final text: %q", out.Text)
	}
	if out.CacheUsage == nil || out.CacheUsage.LastInputTokens != 1100 || out.CacheUsage.OutputTokens != 100 {
		t.Fatalf("unexpected ACP CacheUsage: %+v", out.CacheUsage)
	}
}
