package delegate

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

var ErrForbiddenFlag = errors.New("forbidden CLI flag blocked by NERV adapter guard")

// forbiddenFlags lists flags across agy, claude, codex, and magi that bypass workspace
// isolation, approval gates, or zone locality (docs/ARCHITECTURE.md §6).
var forbiddenFlags = []string{
	"--add-dir",
	"--dangerously-skip-permissions",
	"--allow-dangerously-skip-permissions",
	"--dangerously-bypass-approvals-and-sandbox",
	"--dangerously-bypass-hook-trust",
	"--remote-agent",
	"--remote-control",
	"--cloud",
	"--remote",
}

// DefaultModelFamily returns the canonical provider model family for Cross-Model Gate enforcement.
func DefaultModelFamily(harness string) string {
	switch harness {
	case "agy":
		return "google-gemini"
	case "claude":
		return "anthropic-claude"
	case "codex":
		return "openai-gpt"
	case "magi":
		return "magi-council"
	default:
		return "unknown"
	}
}

// AssertSafeArgs verifies that no forbidden escape/remote flags appear in argv.
func AssertSafeArgs(argv []string) error {
	for _, arg := range argv {
		for _, bad := range forbiddenFlags {
			if arg == bad || strings.HasPrefix(arg, bad+"=") {
				return fmt.Errorf("%w: %q", ErrForbiddenFlag, arg)
			}
		}
	}
	return nil
}

// BuildConsultArgs constructs verified read-only invocation arguments for each native harness.
func BuildConsultArgs(harness, workdir, jsonSchemaPath string) ([]string, error) {
	var args []string
	switch harness {
	case "agy":
		args = []string{"--print", "--mode", "plan", "--sandbox"}
		if jsonSchemaPath != "" {
			args = append(args, "--output-format", "json", "--json-schema", jsonSchemaPath)
		}
	case "claude":
		args = []string{"-p", "--restricted", "--permission-mode", "plan", "--permission-prompts", "none", "--strict-mcp-config"}
		if jsonSchemaPath != "" {
			args = append(args, "--output-format", "json", "--json-schema", jsonSchemaPath)
		}
	case "codex":
		args = []string{"exec", "--json", "-C", workdir, "--sandbox", "read-only", "--ephemeral"}
		if jsonSchemaPath != "" {
			args = append(args, "--output-schema", jsonSchemaPath)
		}
	case "magi":
		args = []string{"-p", "-", "-output", "json", "-profile", "safe", "-permission", "deny"}
	default:
		return nil, fmt.Errorf("unsupported harness %q", harness)
	}
	if err := AssertSafeArgs(args); err != nil {
		return nil, err
	}
	return slices.Clone(args), nil
}

// BuildVerifyArgs constructs read-only structured verification arguments for Verify Cell audits.
func BuildVerifyArgs(harness, verifyCellPath, jsonSchemaPath string) ([]string, error) {
	return BuildConsultArgs(harness, verifyCellPath, jsonSchemaPath)
}

// BuildExecuteArgs constructs verified Cell-scoped write invocation arguments for each native harness.
func BuildExecuteArgs(harness, cellPath string, maxBudgetUSD float64, maxMinutes int) ([]string, error) {
	var args []string
	switch harness {
	case "agy":
		args = []string{"--print", "--mode", "auto", "--sandbox", "--input-format", "stream-json", "--output-format", "stream-json"}
		if maxMinutes > 0 {
			args = append(args, "--print-timeout", fmt.Sprintf("%dm", maxMinutes))
		}
	case "claude":
		args = []string{"-p", "--permission-mode", "acceptEdits", "--permission-prompts", "none", "--output-format", "stream-json"}
		if maxBudgetUSD > 0 {
			args = append(args, "--max-budget-usd", strconv.FormatFloat(maxBudgetUSD, 'f', 2, 64))
		}
	case "codex":
		args = []string{"exec", "--json", "-C", cellPath, "--sandbox", "workspace-write", "--approve-for-me"}
	case "magi":
		args = []string{"-daemon", "-client-owned", "-profile", "standard"}
		if maxMinutes > 0 {
			args = append(args, "-time-budget", fmt.Sprintf("%dm", maxMinutes))
		}
	default:
		return nil, fmt.Errorf("unsupported harness %q", harness)
	}
	if err := AssertSafeArgs(args); err != nil {
		return nil, err
	}
	return slices.Clone(args), nil
}
