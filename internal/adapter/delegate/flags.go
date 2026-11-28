package delegate

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	ErrForbiddenFlag    = errors.New("forbidden CLI flag blocked by NERV adapter guard")
	ErrInvalidModelName = errors.New("invalid model identifier")
)

var safeModelNameRe = regexp.MustCompile(`^[A-Za-z0-9_.:/#-]{1,96}$`)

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
	case "opencode":
		return "opencode-multi"
	default:
		return "unknown"
	}
}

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

func BuildConsultArgs(harness, workdir, jsonSchemaPath string) ([]string, error) {
	return BuildConsultArgsWithModel(harness, workdir, jsonSchemaPath, "")
}

// BuildConsultArgsWithModel constructs verified read-only invocation arguments with optional model override.
func BuildConsultArgsWithModel(harness, workdir, jsonSchemaPath, model string) ([]string, error) {
	if model != "" && !safeModelNameRe.MatchString(model) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidModelName, model)
	}
	var args []string
	switch harness {
	case "agy":
		args = []string{"--print", "--mode", "plan", "--sandbox"}
		if model != "" {
			args = append(args, "--model", model)
		}
		if jsonSchemaPath != "" {
			args = append(args, "--output-format", "json", "--json-schema", jsonSchemaPath)
		}
	case "claude":
		args = []string{"-p", "--restricted", "--permission-mode", "plan", "--permission-prompts", "none", "--strict-mcp-config"}
		if model != "" {
			args = append(args, "--model", model)
		}
		if jsonSchemaPath != "" {
			args = append(args, "--output-format", "json", "--json-schema", jsonSchemaPath)
		}
	case "codex":
		args = []string{"exec", "--json", "-C", workdir, "--sandbox", "read-only", "--ephemeral"}
		if model != "" {
			args = append(args, "--model", model)
		}
		if jsonSchemaPath != "" {
			args = append(args, "--output-schema", jsonSchemaPath)
		}
	case "magi":
		args = []string{"-p", "-", "-output", "json", "-profile", "safe", "-permission", "deny"}
		if model != "" {
			args = append(args, "-model", model)
		}
	case "opencode":
		args = []string{"run", "--standalone", "--archived", "--agent", "plan", "--format", "json"}
		if model != "" {
			args = append(args, "--model", model)
		}
	default:
		return nil, fmt.Errorf("unsupported harness %q", harness)
	}
	if err := AssertSafeArgs(args); err != nil {
		return nil, err
	}
	return slices.Clone(args), nil
}

func BuildVerifyArgs(harness, verifyCellPath, jsonSchemaPath string) ([]string, error) {
	return BuildConsultArgs(harness, verifyCellPath, jsonSchemaPath)
}

func BuildExecuteArgs(harness, cellPath string, maxBudgetUSD float64, maxMinutes int) ([]string, error) {
	return BuildExecuteArgsWithModel(harness, cellPath, maxBudgetUSD, maxMinutes, "")
}

// BuildExecuteArgsWithModel constructs verified Cell-scoped write arguments with optional model override.
func BuildExecuteArgsWithModel(harness, cellPath string, maxBudgetUSD float64, maxMinutes int, model string) ([]string, error) {
	if model != "" && !safeModelNameRe.MatchString(model) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidModelName, model)
	}
	var args []string
	switch harness {
	case "agy":
		args = []string{"--print", "--mode", "auto", "--sandbox", "--input-format", "stream-json", "--output-format", "stream-json"}
		if model != "" {
			args = append(args, "--model", model)
		}
		if maxMinutes > 0 {
			args = append(args, "--print-timeout", fmt.Sprintf("%dm", maxMinutes))
		}
	case "claude":
		args = []string{"-p", "--permission-mode", "acceptEdits", "--permission-prompts", "none", "--output-format", "stream-json"}
		if model != "" {
			args = append(args, "--model", model)
		}
		if maxBudgetUSD > 0 {
			args = append(args, "--max-budget-usd", strconv.FormatFloat(maxBudgetUSD, 'f', 2, 64))
		}
	case "codex":
		args = []string{"exec", "--json", "-C", cellPath, "--sandbox", "workspace-write", "--approve-for-me"}
		if model != "" {
			args = append(args, "--model", model)
		}
	case "magi":
		args = []string{"-daemon", "-client-owned", "-profile", "standard"}
		if model != "" {
			args = append(args, "-model", model)
		}
		if maxMinutes > 0 {
			args = append(args, "-time-budget", fmt.Sprintf("%dm", maxMinutes))
		}
	case "opencode":
		args = []string{"run", "--standalone", "--archived", "--agent", "build", "--auto", "--format", "json"}
		if model != "" {
			args = append(args, "--model", model)
		}
	default:
		return nil, fmt.Errorf("unsupported harness %q", harness)
	}
	if err := AssertSafeArgs(args); err != nil {
		return nil, err
	}
	return slices.Clone(args), nil
}
