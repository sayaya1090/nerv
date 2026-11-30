package web

import (
	"testing"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestRuntimeFrameOnlyPushesMatchingRunTails(t *testing.T) {
	old := []app.ActiveRunInfo{{RunID: "run-1", CaseID: "case-1", RequestPrompt: "original request"}}
	next := append([]app.ActiveRunInfo(nil), old...)
	next[0].LatestOutput = "new output"
	frame := runtimeFrame(zone.Secure, old, next, false)
	tails, ok := frame["tails"].([]outputTail)
	if !ok || len(tails) != 1 || tails[0].RunID != "run-1" || tails[0].LatestOutput != "new output" {
		t.Fatalf("unexpected output frame: %+v", frame)
	}
	if runtimeFrame(zone.Secure, next, next, false) != nil {
		t.Fatal("identical output triggered a frame")
	}
	next[0].RunID = "replacement"
	if frame := runtimeFrame(zone.Secure, old, next, false); frame == nil || frame["tails"] != nil {
		t.Fatalf("run replacement needs a fresh snapshot: %v", frame)
	}
}
