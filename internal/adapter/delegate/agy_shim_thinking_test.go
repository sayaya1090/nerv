package delegate

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestParseAgyModelStdout_StreamJSONAndLegacyFormats(t *testing.T) {
	t.Parallel()

	t.Run("agy stream-json assistant blocks and nested result envelope", func(t *testing.T) {
		raw := strings.Join([]string{
			`{"event":"user","message":{"role":"user","content":"ignore user echo"}}`,
			`{"event":"assistant","message":{"role":"assistant","content":[{"type":"thinking","thinking":"Inspecting auth invariants"},{"type":"text","text":"Draft answer"}]}}`,
			`{"event":"result","result":{"conversation_id":"conv-101","status":"SUCCESS","response":"Final answer","usage":{"input_tokens":1200,"output_tokens":85,"cache_read_tokens":950}}}`,
		}, "\n")

		res, err := parseAgyModelStdout(raw)
		if err != nil {
			t.Fatalf("parseAgyModelStdout returned error: %v", err)
		}
		if res.Reasoning != "Inspecting auth invariants" {
			t.Fatalf("Reasoning = %q, want %q", res.Reasoning, "Inspecting auth invariants")
		}
		if res.Response != "Final answer" {
			t.Fatalf("Response = %q, want %q", res.Response, "Final answer")
		}
		if res.ConversationID != "conv-101" {
			t.Fatalf("ConversationID = %q, want %q", res.ConversationID, "conv-101")
		}
		if res.InputTokens != 1200 || res.OutputTokens != 85 || res.CacheReadTokens != 950 {
			t.Fatalf("usage = (%d, %d, %d), want (1200, 85, 950)", res.InputTokens, res.OutputTokens, res.CacheReadTokens)
		}
	})

	t.Run("stream-json thinking_delta and text_delta without final response field", func(t *testing.T) {
		raw := strings.Join([]string{
			`{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"Step 1: "}}`,
			`{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"verify lock order."}}`,
			`{"type":"content_block_delta","delta":{"type":"text_delta","text":"All checks "}}`,
			`{"type":"content_block_delta","delta":{"type":"text_delta","text":"passed."}}`,
			`{"type":"result","conversation_id":"conv-delta","status":"SUCCESS","usage":{"input_tokens":500,"output_tokens":40,"cache_read_input_tokens":420}}`,
		}, "\n")

		res, err := parseAgyModelStdout(raw)
		if err != nil {
			t.Fatalf("parseAgyModelStdout returned error: %v", err)
		}
		if res.Reasoning != "Step 1: verify lock order." {
			t.Fatalf("Reasoning = %q, want %q", res.Reasoning, "Step 1: verify lock order.")
		}
		if res.Response != "All checks passed." {
			t.Fatalf("Response = %q, want %q", res.Response, "All checks passed.")
		}
		if res.CacheReadTokens != 420 {
			t.Fatalf("CacheReadTokens = %d, want 420", res.CacheReadTokens)
		}
	})

	t.Run("stream-json dedicated thinking and reasoning events", func(t *testing.T) {
		raw := strings.Join([]string{
			`{"event":"thinking","thinking":"First thought"}`,
			`{"type":"reasoning","text":"Second thought"}`,
			`{"type":"assistant","text":"Done."}`,
		}, "\n")

		res, err := parseAgyModelStdout(raw)
		if err != nil {
			t.Fatalf("parseAgyModelStdout returned error: %v", err)
		}
		wantReasoning := "First thought\nSecond thought"
		if res.Reasoning != wantReasoning {
			t.Fatalf("Reasoning = %q, want %q", res.Reasoning, wantReasoning)
		}
		if res.Response != "Done." {
			t.Fatalf("Response = %q, want %q", res.Response, "Done.")
		}
	})

	t.Run("legacy single JSON object backward compatibility", func(t *testing.T) {
		raw := `{"conversation_id":"c-legacy","status":"SUCCESS","response":"Legacy OK","usage":{"input_tokens":300,"output_tokens":20,"cache_read_tokens":180}}`
		res, err := parseAgyModelStdout(raw)
		if err != nil {
			t.Fatalf("parseAgyModelStdout returned error: %v", err)
		}
		if res.Reasoning != "" {
			t.Fatalf("expected empty Reasoning, got %q", res.Reasoning)
		}
		if res.Response != "Legacy OK" || res.ConversationID != "c-legacy" || res.CacheReadTokens != 180 {
			t.Fatalf("unexpected legacy result: %+v", res)
		}
	})

	t.Run("error status returns error", func(t *testing.T) {
		raw := `{"event":"result","result":{"status":"ERROR","error":"quota exceeded"}}`
		if _, err := parseAgyModelStdout(raw); err == nil || !strings.Contains(err.Error(), "quota exceeded") {
			t.Fatalf("expected quota exceeded error, got %v", err)
		}
	})

	t.Run("secret redaction applies to both reasoning and prose", func(t *testing.T) {
		secret := "ya29.super-secret-ephemeral-token"
		raw := strings.Join([]string{
			`{"event":"assistant","message":{"role":"assistant","content":[{"type":"thinking","thinking":"Checking header ` + secret + `"}]}}`,
			`{"event":"result","result":{"conversation_id":"conv-red","status":"SUCCESS","response":"Done with ` + secret + `","usage":{"input_tokens":100,"output_tokens":10,"cache_read_tokens":80}}}`,
		}, "\n")
		res, err := parseAgyModelStdout(zone.RedactSecrets(raw, secret))
		if err != nil {
			t.Fatalf("parseAgyModelStdout returned error: %v", err)
		}
		res.Response = zone.RedactSecrets(res.Response, secret)
		res.Reasoning = zone.RedactSecrets(res.Reasoning, secret)
		if strings.Contains(res.Reasoning, secret) || strings.Contains(res.Response, secret) {
			t.Fatalf("secret leaked after redaction: reasoning=%q response=%q", res.Reasoning, res.Response)
		}
		if res.CacheReadTokens != 80 {
			t.Fatalf("CacheReadTokens = %d, want 80", res.CacheReadTokens)
		}
	})
}

func TestWriteAntigravityShimSSEAndJSON_ReasoningAndCachedTokens(t *testing.T) {
	t.Parallel()

	t.Run("SSE emits reasoning_content before prose and tool_calls with cached_tokens", func(t *testing.T) {
		rec := httptest.NewRecorder()
		calls := []parsedToolCall{{Name: "read_file", Args: `{"path":"a.go"}`}}
		writeAntigravityShimSSE(rec, "gemini-4-neon", "Checking file first", "Reading a.go", calls, 1000, 50, 800)

		body := rec.Body.String()
		var chunks []map[string]any
		for _, line := range strings.Split(body, "\n") {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "data: ") || line == "data: [DONE]" {
				continue
			}
			var obj map[string]any
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &obj); err != nil {
				t.Fatalf("unmarshal SSE chunk %q: %v", line, err)
			}
			chunks = append(chunks, obj)
		}
		if len(chunks) < 5 {
			t.Fatalf("expected >= 5 SSE chunks, got %d (%s)", len(chunks), body)
		}

		// Chunk 0: reasoning_content with role=assistant
		c0Delta := chunks[0]["choices"].([]any)[0].(map[string]any)["delta"].(map[string]any)
		if c0Delta["role"] != "assistant" || c0Delta["reasoning_content"] != "Checking file first" {
			t.Fatalf("chunk 0 delta = %#v, want role=assistant and reasoning_content", c0Delta)
		}
		if _, hasContent := c0Delta["content"]; hasContent {
			t.Fatalf("chunk 0 should not carry content: %#v", c0Delta)
		}

		// Chunk 1: prose content without duplicate role
		c1Delta := chunks[1]["choices"].([]any)[0].(map[string]any)["delta"].(map[string]any)
		if c1Delta["content"] != "Reading a.go" {
			t.Fatalf("chunk 1 delta = %#v, want content", c1Delta)
		}
		if _, hasRole := c1Delta["role"]; hasRole {
			t.Fatalf("chunk 1 should not repeat role: %#v", c1Delta)
		}

		// Chunk 2: tool_calls
		c2Delta := chunks[2]["choices"].([]any)[0].(map[string]any)["delta"].(map[string]any)
		if _, hasTC := c2Delta["tool_calls"]; !hasTC {
			t.Fatalf("chunk 2 delta = %#v, want tool_calls", c2Delta)
		}

		// Last chunk before [DONE]: usage with prompt_tokens_details.cached_tokens
		usage := chunks[len(chunks)-1]["usage"].(map[string]any)
		details, ok := usage["prompt_tokens_details"].(map[string]any)
		if !ok || int(details["cached_tokens"].(float64)) != 800 {
			t.Fatalf("usage = %#v, want prompt_tokens_details.cached_tokens=800", usage)
		}
	})

	t.Run("SSE omits reasoning_content and prompt_tokens_details when empty/zero", func(t *testing.T) {
		rec := httptest.NewRecorder()
		writeAntigravityShimSSE(rec, "gemini-4-neon", "", "Plain reply", nil, 100, 10, 0)

		body := rec.Body.String()
		if strings.Contains(body, "reasoning_content") {
			t.Fatalf("unexpected reasoning_content in SSE: %s", body)
		}
		if strings.Contains(body, "prompt_tokens_details") {
			t.Fatalf("unexpected prompt_tokens_details in SSE: %s", body)
		}
	})

	t.Run("JSON includes reasoning_content and cached_tokens when present", func(t *testing.T) {
		rec := httptest.NewRecorder()
		writeAntigravityShimJSON(rec, "gemini-4-neon", "Deep thought", "Answer", nil, 500, 25, 400)

		var payload map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("unmarshal JSON response: %v", err)
		}
		msg := payload["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)
		if msg["reasoning_content"] != "Deep thought" || msg["content"] != "Answer" {
			t.Fatalf("message = %#v, want reasoning_content and content", msg)
		}
		usage := payload["usage"].(map[string]any)
		details, ok := usage["prompt_tokens_details"].(map[string]any)
		if !ok || int(details["cached_tokens"].(float64)) != 400 {
			t.Fatalf("usage = %#v, want prompt_tokens_details.cached_tokens=400", usage)
		}
	})

	t.Run("JSON omits reasoning_content and prompt_tokens_details when empty/zero", func(t *testing.T) {
		rec := httptest.NewRecorder()
		writeAntigravityShimJSON(rec, "gemini-4-neon", "", "Answer", nil, 500, 25, 0)

		raw := rec.Body.String()
		if strings.Contains(raw, "reasoning_content") || strings.Contains(raw, "prompt_tokens_details") {
			t.Fatalf("unexpected optional fields in JSON: %s", raw)
		}
	})
}

func TestAntigravityShim_StreamJSONEndToEndThinkingCachedTokensAndRedaction(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	fakeAgy := filepath.Join(tmpDir, "fake-agy.sh")
	secretAccessTok := "ya29.fake-ephemeral-secret-token-987654"
	rawKeyring := "go-keyring-base64:" + base64.StdEncoding.EncodeToString([]byte(
		`{"token":{"access_token":"`+secretAccessTok+`","refresh_token":"1//fake-refresh-secret","expiry":"2099-01-01T00:00:00Z"},"auth_method":"consumer"}`,
	))

	script := "#!/bin/sh\n" +
		"set -eu\n" +
		"case \"$*\" in\n" +
		"  *\"--output-format stream-json\"*) ;;\n" +
		"  *) echo \"EXPECTED_STREAM_JSON_ARG:$*\" >&2; exit 1 ;;\n" +
		"esac\n" +
		"printf '%s\\n' '{\"event\":\"assistant\",\"message\":{\"role\":\"assistant\",\"content\":[{\"type\":\"thinking\",\"thinking\":\"Analyzing with token " + secretAccessTok + "\"}]}}'\n" +
		"printf '%s\\n' '{\"event\":\"result\",\"result\":{\"conversation_id\":\"conv-e2e\",\"status\":\"SUCCESS\",\"response\":\"Result with " + secretAccessTok + "\",\"usage\":{\"input_tokens\":1500,\"output_tokens\":60,\"cache_read_tokens\":1200}}}'\n"
	if err := os.WriteFile(fakeAgy, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	ep := zone.EndpointProfile{
		Name:              "ep-agy-neon",
		Zone:              zone.Secure,
		BaseURL:           "https://daily-cloudcode-pa.googleapis.com",
		AuthMode:          zone.AuthModeGeminiOAuth,
		FallbackModel:     "gemini-4-neon",
		ApprovedForSecure: true,
		Models:            []zone.EndpointModel{{Name: "gemini-4-neon"}},
	}
	pxy, err := StartAntigravityOAuthProxyForTest(ep, ProxySandboxPolicy{
		EnforceOSSandbox: false,
		Zone:             zone.Secure,
		AgyBinOverride:   fakeAgy,
		OAuthFetcher: func(_ context.Context) (string, error) {
			return rawKeyring, nil
		},
	})
	if err != nil {
		if errors.Is(err, os.ErrPermission) || strings.Contains(err.Error(), "operation not permitted") {
			t.Skipf("skipping proxy socket e2e test under restricted sandbox: %v", err)
		}
		t.Fatalf("StartAntigravityOAuthProxyForTest: %v", err)
	}
	defer pxy.Close()

	// 1. Streaming SSE request
	sseReq, _ := http.NewRequest(http.MethodPost, pxy.LocalTCPURL+"/v1/chat/completions",
		strings.NewReader(`{"model":"gemini-4-neon","stream":true,"messages":[{"role":"user","content":"hello"}]}`))
	sseReq.Header.Set("Authorization", "Bearer "+pxy.ProxyToken)
	sseReq.Header.Set("Content-Type", "application/json")
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	sseBytes, _ := io.ReadAll(sseResp.Body)
	_ = sseResp.Body.Close()
	sseBody := string(sseBytes)
	if sseResp.StatusCode != http.StatusOK {
		t.Fatalf("SSE status=%d body=%s", sseResp.StatusCode, sseBody)
	}
	if strings.Contains(sseBody, secretAccessTok) {
		t.Fatalf("SSE leaked secret access token: %s", sseBody)
	}
	reasonIdx := strings.Index(sseBody, `"reasoning_content":"Analyzing with token `)
	contentIdx := strings.Index(sseBody, `"content":"Result with `)
	if reasonIdx < 0 || contentIdx < 0 || reasonIdx >= contentIdx {
		t.Fatalf("expected reasoning_content before content in SSE, body=%s", sseBody)
	}
	if !strings.Contains(sseBody, `"cached_tokens":1200`) {
		t.Fatalf("expected cached_tokens:1200 in SSE usage, body=%s", sseBody)
	}

	// 2. Non-streaming JSON request
	jsonReq, _ := http.NewRequest(http.MethodPost, pxy.LocalTCPURL+"/v1/chat/completions",
		strings.NewReader(`{"model":"gemini-4-neon","stream":false,"messages":[{"role":"user","content":"hello"}]}`))
	jsonReq.Header.Set("Authorization", "Bearer "+pxy.ProxyToken)
	jsonReq.Header.Set("Content-Type", "application/json")
	jsonResp, err := http.DefaultClient.Do(jsonReq)
	if err != nil {
		t.Fatal(err)
	}
	jsonBytes, _ := io.ReadAll(jsonResp.Body)
	_ = jsonResp.Body.Close()
	jsonBody := string(jsonBytes)
	if jsonResp.StatusCode != http.StatusOK {
		t.Fatalf("JSON status=%d body=%s", jsonResp.StatusCode, jsonBody)
	}
	if strings.Contains(jsonBody, secretAccessTok) {
		t.Fatalf("JSON leaked secret access token: %s", jsonBody)
	}
	if !strings.Contains(jsonBody, `"reasoning_content":"Analyzing with token `) {
		t.Fatalf("expected reasoning_content in JSON response, body=%s", jsonBody)
	}
	if !strings.Contains(jsonBody, `"cached_tokens":1200`) {
		t.Fatalf("expected cached_tokens:1200 in JSON usage, body=%s", jsonBody)
	}
}
