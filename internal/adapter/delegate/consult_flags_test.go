package delegate

import (
	"slices"
	"testing"
)

func TestBuildConsultArgsWithModelAvoidsPlanModeRefusalForAgyAndClaude(t *testing.T) {
	t.Parallel()
	agyArgs, err := BuildConsultArgsWithModel("agy", "/tmp/work", "", "gemini-3.1-pro")
	if err != nil {
		t.Fatalf("BuildConsultArgsWithModel(agy): %v", err)
	}
	if slices.Contains(agyArgs, "plan") {
		t.Fatalf("expected agy consult args not to force plan mode, got %v", agyArgs)
	}
	if !slices.Contains(agyArgs, "--sandbox") || !slices.Contains(agyArgs, "auto") {
		t.Fatalf("expected agy consult args to keep --sandbox and --mode auto, got %v", agyArgs)
	}

	claudeArgs, err := BuildConsultArgsWithModel("claude", "/tmp/work", "", "claude-sonnet-4-6")
	if err != nil {
		t.Fatalf("BuildConsultArgsWithModel(claude): %v", err)
	}
	if slices.Contains(claudeArgs, "plan") {
		t.Fatalf("expected claude consult args not to force plan mode, got %v", claudeArgs)
	}
	if !slices.Contains(claudeArgs, "--restricted") || !slices.Contains(claudeArgs, "default") {
		t.Fatalf("expected claude consult args to keep --restricted and --permission-mode default, got %v", claudeArgs)
	}
}
