package runner_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/runner"
	"github.com/sayaya1090/nerv/internal/core/pact"
)

func TestArtifactRelPathAndStrictExtractUnit(t *testing.T) {
	got := runner.ArtifactRelPath("specs/team-plan@v2")
	if got != filepath.Join("artifacts", "specs", "team-plan", "v2", "output.json") {
		t.Fatalf("unexpected ArtifactRelPath: %q", got)
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "out.json"), []byte(`{"TIER":"PRO","SEATS":25}`), 0o600); err != nil {
		t.Fatal(err)
	}
	exec := runner.NewAllowlistExecutor(map[string]bool{"nerv-check-strict-extract": true})
	res, err := exec.RunTaskChecks(context.Background(), dir, pact.Task{
		TaskID:       "t0",
		LocalOutputs: []string{"out.json"},
		VerifyCmds:   []pact.VerifyCmd{{RunnerID: "nerv-check-strict-extract", Cwd: ".", Args: map[string]any{"input": "$slot:local_output[0]"}}},
	})
	if err != nil || len(res) != 1 || !res[0].Passed {
		t.Fatalf("expected strict-extract unit check to pass, got %+v err=%v", res, err)
	}
}
