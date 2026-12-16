package delegate

import (
	"bytes"
	"context"
	"testing"

	"github.com/sayaya1090/nerv/internal/port"
)

func TestLiveUsageTracker_MultiStepAcrossHarnesses(t *testing.T) {
	t.Parallel()
	t.Run("magi step.finished accumulates and tracks last_input_tokens", func(t *testing.T) {
		tr := newLiveUsageTracker("magi")
		tot1, cu1, ok1 := tr.FeedLine(`{"type":"step.finished","data":{"usage":{"in":12000,"out":300,"cached":8000,"cacheReported":true}}}`)
		if !ok1 || tot1 != 12300 || cu1 == nil || cu1.LastInputTokens != 12000 || cu1.ReadTokens != 8000 {
			t.Fatalf("step 1 got (%d, %+v, %v)", tot1, cu1, ok1)
		}
		tot2, cu2, ok2 := tr.FeedLine(`{"type":"step.finished","data":{"usage":{"in":18000,"out":400,"cached":14000,"cacheReported":true}}}`)
		if !ok2 || tot2 != 30700 || cu2 == nil || cu2.LastInputTokens != 18000 || cu2.InputTokens != 30000 || cu2.ReadTokens != 22000 || cu2.OutputTokens != 700 {
			t.Fatalf("step 2 got (%d, %+v, %v)", tot2, cu2, ok2)
		}
	})

	t.Run("claude assistant deduplicates by message.id and tracks last step", func(t *testing.T) {
		tr := newLiveUsageTracker("claude")
		// Duplicate message ID should replace, not double-count.
		_, _, _ = tr.FeedLine(`{"type":"assistant","message":{"id":"msg_1","usage":{"input_tokens":1000,"cache_creation_input_tokens":2000,"cache_read_input_tokens":7000,"output_tokens":100}}}`)
		tot1, cu1, ok1 := tr.FeedLine(`{"type":"assistant","message":{"id":"msg_1","usage":{"input_tokens":1000,"cache_creation_input_tokens":2000,"cache_read_input_tokens":7000,"output_tokens":250}}}`)
		if !ok1 || tot1 != 10250 || cu1 == nil || cu1.LastInputTokens != 10000 || cu1.OutputTokens != 250 {
			t.Fatalf("msg_1 got (%d, %+v, %v)", tot1, cu1, ok1)
		}
		tot2, cu2, ok2 := tr.FeedLine(`{"type":"assistant","message":{"id":"msg_2","usage":{"input_tokens":500,"cache_creation_input_tokens":500,"cache_read_input_tokens":14000,"output_tokens":300}}}`)
		if !ok2 || tot2 != 25550 || cu2 == nil || cu2.LastInputTokens != 15000 || cu2.InputTokens != 25000 || cu2.ReadTokens != 21000 || cu2.OutputTokens != 550 {
			t.Fatalf("msg_2 got (%d, %+v, %v)", tot2, cu2, ok2)
		}
	})

	t.Run("opencode step_finish extracts live usage even when output line is suppressed", func(t *testing.T) {
		var buf bytes.Buffer
		var updates []port.CacheUsage
		var outputs []string
		tap := newStreamTapWriter(&buf, nil, func(chunk string) {
			outputs = append(outputs, chunk)
		}).withLiveUsage("opencode", func(_ int, cu *port.CacheUsage) {
			if cu != nil {
				updates = append(updates, *cu)
			}
		})
		_, _ = tap.Write([]byte(`{"type":"step_finish","part":{"tokens":{"input":2000,"output":150,"cache":{"read":8000,"write":0}}}}` + "\n"))
		_, _ = tap.Write([]byte(`{"type":"step_finish","part":{"tokens":{"input":3000,"output":200,"cache":{"read":12000,"write":1000}}}}` + "\n"))
		tap.flush()

		if len(outputs) != 0 {
			t.Fatalf("expected step_finish frames to remain suppressed in text output, got %v", outputs)
		}
		if len(updates) != 2 {
			t.Fatalf("expected 2 live usage updates, got %d", len(updates))
		}
		if updates[0].LastInputTokens != 10000 || updates[1].LastInputTokens != 16000 || updates[1].InputTokens != 26000 || updates[1].ReadTokens != 20000 || updates[1].OutputTokens != 350 {
			t.Fatalf("unexpected opencode live usage updates: %+v", updates)
		}
	})

	t.Run("codex turn.completed reports live usage", func(t *testing.T) {
		tr := newLiveUsageTracker("codex")
		tot, cu, ok := tr.FeedLine(`{"type":"turn.completed","usage":{"input_tokens":42000,"cached_input_tokens":35000,"output_tokens":600}}`)
		if !ok || tot != 42600 || cu == nil || cu.LastInputTokens != 42000 || cu.ReadTokens != 35000 || cu.OutputTokens != 600 {
			t.Fatalf("codex got (%d, %+v, %v)", tot, cu, ok)
		}
	})
}

func TestMagiCacheUnreportedAndExplicitMiss(t *testing.T) {
	t.Parallel()
	tr := newLiveUsageTracker("magi")
	for _, kind := range []string{"step.finished", "turn.finished"} {
		total, cache, ok := tr.FeedLine(`{"type":"` + kind + `","data":{"usage":{"in":20,"out":2}}}`)
		if !ok || total != 22 || cache != nil {
			t.Fatalf("%s total=%d cache=%+v", kind, total, cache)
		}
	}
	_, cache, _ := tr.FeedLine(`{"type":"turn.finished","data":{"usage":{"in":20,"cacheReported":true,"cached":0}}}`)
	if cache == nil || cache.ReadTokens != 0 {
		t.Fatalf("expected a measured miss, got %+v", cache)
	}
}

func TestResidentAndOneShotUsageAggregationParity(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		harness string
		lines   []string
	}{
		{
			name:    "magi multi-step and turn.finished",
			harness: "magi",
			lines: []string{
				`{"type":"step.finished","data":{"usage":{"in":12000,"out":300,"cached":8000,"cacheReported":true}}}`,
				`{"type":"step.finished","data":{"usage":{"in":18000,"out":450,"cached":14000,"cacheReported":true}}}`,
				`{"type":"turn.finished","data":{"usage":{"in":30000,"out":750,"cached":22000,"cacheReported":true}}}`,
			},
		},
		{
			name:    "claude assistant duplicate message.id deduplication and result",
			harness: "claude",
			lines: []string{
				`{"type":"assistant","message":{"id":"msg_1","usage":{"input_tokens":1000,"cache_creation_input_tokens":2000,"cache_read_input_tokens":7000,"output_tokens":100}}}`,
				`{"type":"assistant","message":{"id":"msg_1","usage":{"input_tokens":1000,"cache_creation_input_tokens":2000,"cache_read_input_tokens":7000,"output_tokens":250}}}`,
				`{"type":"assistant","message":{"id":"msg_2","usage":{"input_tokens":500,"cache_creation_input_tokens":500,"cache_read_input_tokens":14000,"output_tokens":300}}}`,
				`{"type":"result","usage":{"input_tokens":1500,"cache_creation_input_tokens":2500,"cache_read_input_tokens":21000,"output_tokens":550}}`,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// 1. One-shot CLI streamTapWriter path
			var buf bytes.Buffer
			var oneshotTokens int
			var oneshotCache *port.CacheUsage
			tap := newStreamTapWriter(&buf, nil, nil).withLiveUsage(tc.harness, func(tokens int, cu *port.CacheUsage) {
				oneshotTokens = tokens
				if cu != nil {
					cp := *cu
					oneshotCache = &cp
				} else {
					oneshotCache = nil
				}
			})
			for _, ln := range tc.lines {
				_, _ = tap.Write([]byte(ln + "\n"))
			}
			tap.flush()

			// 2. Resident emitter path
			var residentMeasured port.RunOutput
			var residentEmitted bool
			_, emit := newResidentStreamEmitter(context.Background(), tc.harness, nil, nil, &residentEmitted, &residentMeasured)
			for _, ln := range tc.lines {
				emit(ln)
			}

			if residentMeasured.TokensUsed != oneshotTokens {
				t.Fatalf("TokensUsed mismatch: resident=%d oneshot=%d", residentMeasured.TokensUsed, oneshotTokens)
			}
			if (residentMeasured.CacheUsage == nil) != (oneshotCache == nil) {
				t.Fatalf("CacheUsage nilness mismatch: resident=%+v oneshot=%+v", residentMeasured.CacheUsage, oneshotCache)
			}
			if residentMeasured.CacheUsage != nil && *residentMeasured.CacheUsage != *oneshotCache {
				t.Fatalf("CacheUsage mismatch: resident=%+v oneshot=%+v", *residentMeasured.CacheUsage, *oneshotCache)
			}
		})
	}
}
