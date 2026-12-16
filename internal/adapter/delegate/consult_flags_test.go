package delegate

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestBuildConsultArgsWithModelAvoidsPlanModeAcrossHarnesses(t *testing.T) {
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

	ocArgs, err := BuildConsultArgsWithModel("opencode", "/tmp/work", "", "openai/gpt-5")
	if err != nil {
		t.Fatalf("BuildConsultArgsWithModel(opencode): %v", err)
	}
	if slices.Contains(ocArgs, "plan") {
		t.Fatalf("expected opencode consult args not to force --agent plan, got %v", ocArgs)
	}
	if !slices.Contains(ocArgs, "--agent") || !slices.Contains(ocArgs, "build") || slices.Contains(ocArgs, "--auto") {
		t.Fatalf("expected opencode consult args to use --agent build without --auto, got %v", ocArgs)
	}

	codexArgs, err := BuildConsultArgsWithModel("codex", "/tmp/work", "", "gpt-5-codex")
	if err != nil {
		t.Fatalf("BuildConsultArgsWithModel(codex): %v", err)
	}
	if slices.Contains(codexArgs, "plan") || !slices.Contains(codexArgs, "read-only") {
		t.Fatalf("expected codex consult args to use --sandbox read-only without plan, got %v", codexArgs)
	}

	magiArgs, err := BuildConsultArgsWithModel("magi", "/tmp/work", "", "gemini-3.1-pro")
	if err != nil {
		t.Fatalf("BuildConsultArgsWithModel(magi): %v", err)
	}
	if slices.Contains(magiArgs, "plan") || !slices.Contains(magiArgs, "deny") {
		t.Fatalf("expected magi consult args to keep -permission deny without plan, got %v", magiArgs)
	}
}

func TestAssertSafeArgsRejectsHarnessPlanModeFlags(t *testing.T) {
	t.Parallel()
	cases := [][]string{
		{"--mode", "plan"},
		{"--mode=plan"},
		{"--permission-mode", "plan"},
		{"--permission-mode=plan"},
		{"run", "--agent", "plan"},
		{"run", "--agent=plan"},
	}
	for _, argv := range cases {
		if err := AssertSafeArgs(argv); !errors.Is(err, ErrForbiddenFlag) {
			t.Fatalf("expected AssertSafeArgs(%v) to reject harness plan mode with ErrForbiddenFlag, got %v", argv, err)
		}
	}
}

func TestPrepareAgyRuntimeDoesNotInjectHeadlessPlanGuidance(t *testing.T) {
	t.Parallel()
	argv, _, _ := PrepareAgyRuntime(t.TempDir(), zone.Secure, true, "상태 확인해줘", []string{"--mode", "auto", "--sandbox"})
	joined := strings.Join(argv, " ")
	if strings.Contains(joined, "[Read-only consultation]") {
		t.Fatalf("PrepareAgyRuntime must not inject plan-mode consultation guidance, got %q", joined)
	}
	if !strings.Contains(joined, "--print=상태 확인해줘") {
		t.Fatalf("expected raw prompt in --print, got %q", joined)
	}
}
