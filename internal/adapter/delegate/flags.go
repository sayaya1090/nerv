package delegate

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/archetype"
)

var (
	ErrForbiddenFlag         = errors.New("forbidden CLI flag blocked by NERV adapter guard")
	ErrInvalidModelName      = archetype.ErrInvalidModelName
	ErrImageInputUnsupported = errors.New("selected CLI harness cannot attach local image inputs")
)

// SupportsImageInput reports whether the CLI harness has native local image file attachment flags.
func SupportsImageInput(harness string) bool {
	return strategyFor(harness).capabilities().imageFlag != ""
}

// AppendImageInputArgs appends verified local image attachment flags for harnesses that support vision file delivery.
func AppendImageInputArgs(harness string, argv []string, imageFiles []string) ([]string, error) {
	if len(imageFiles) == 0 {
		return slices.Clone(argv), nil
	}
	out := slices.Clone(argv)
	flag := strategyFor(harness).capabilities().imageFlag
	if flag == "" {
		return nil, fmt.Errorf("%w: %q", ErrImageInputUnsupported, harness)
	}
	for _, img := range imageFiles {
		out = append(out, flag, img)
	}
	if err := AssertSafeArgs(out); err != nil {
		return nil, err
	}
	return out, nil
}

// ValidateModelName checks model against the safe CLI model identifier grammar.
func ValidateModelName(model string) error {
	return archetype.ValidateModelIdentifier(model)
}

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
	return strategyFor(harness).capabilities().family
}

var forbiddenPlanModeFlags = []string{
	"--mode",
	"--permission-mode",
	"--agent",
}

func AssertSafeArgs(argv []string) error {
	for i, arg := range argv {
		for _, bad := range forbiddenFlags {
			if arg == bad || strings.HasPrefix(arg, bad+"=") {
				return fmt.Errorf("%w: %q", ErrForbiddenFlag, arg)
			}
		}
		for _, pf := range forbiddenPlanModeFlags {
			if strings.EqualFold(arg, pf+"=plan") {
				return fmt.Errorf("%w: %q (harness plan mode is disabled; NERV enforces read-only via OS sandbox)", ErrForbiddenFlag, arg)
			}
			if arg == pf && i+1 < len(argv) && strings.EqualFold(argv[i+1], "plan") {
				return fmt.Errorf("%w: %q %q (harness plan mode is disabled; NERV enforces read-only via OS sandbox)", ErrForbiddenFlag, arg, argv[i+1])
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
	if err := ValidateModelName(model); err != nil {
		return nil, err
	}
	args := strategyFor(harness).consultArgs(workdir, jsonSchemaPath, model)
	if args == nil {
		return nil, fmt.Errorf("unsupported harness %q", harness)
	}
	if err := AssertSafeArgs(args); err != nil {
		return nil, err
	}
	return slices.Clone(args), nil
}

func (agyStrategy) consultArgs(workdir, jsonSchemaPath, model string) []string {
	// Use --mode auto with --sandbox (plus NERV's OS read-only sandbox and ErrConsultMutatedTree
	// tree-hash guard) instead of --mode plan so read-only verification agents do not refuse
	// read-only checks or MCP tool calls (request_work, nerv_release_update_milestone).
	args := []string{"--mode", "auto", "--disable-slash-commands", "--sandbox", "--output-format", "json"}
	if model != "" {
		args = append(args, "--model", model)
	}
	if jsonSchemaPath != "" {
		args = append(args, "--json-schema", jsonSchemaPath)
	}
	return args
}

func (claudeStrategy) consultArgs(workdir, jsonSchemaPath, model string) []string {
	// Use --restricted + --permission-mode default (with OS read-only sandbox and tree-hash
	// verification) instead of --permission-mode plan so Claude does not refuse MCP tool calls
	// during read-only verification runs.
	args := []string{"-p", "--restricted", "--permission-mode", "default", "--permission-prompts", "none", "--strict-mcp-config"}
	if model != "" {
		args = append(args, "--model", model)
	}
	if jsonSchemaPath != "" {
		schemaArg := strings.TrimSpace(jsonSchemaPath)
		if !strings.HasPrefix(schemaArg, "{") {
			if raw, rErr := os.ReadFile(schemaArg); rErr == nil && len(bytes.TrimSpace(raw)) > 0 {
				schemaArg = string(bytes.TrimSpace(raw))
			}
		}
		args = append(args, "--output-format", "json", "--json-schema", schemaArg)
	}
	return args
}

func (codexStrategy) consultArgs(workdir, jsonSchemaPath, model string) []string {
	args := []string{"exec", "--json", "-C", workdir, "--sandbox", "read-only", "--ephemeral"}
	if model != "" {
		args = append(args, "--model", model)
	}
	if jsonSchemaPath != "" {
		args = append(args, "--output-schema", jsonSchemaPath)
	}
	return args
}

func (magiStrategy) consultArgs(workdir, jsonSchemaPath, model string) []string {
	args := []string{"-p", "-", "-output", "json", "-profile", "safe", "-permission", "deny"}
	if model != "" {
		args = append(args, "-model", model)
	}
	return args
}

func (openCodeStrategy) consultArgs(workdir, jsonSchemaPath, model string) []string {
	// Use --agent build (with NERV's OS read-only sandbox and ErrConsultMutatedTree
	// tree-hash guard) instead of --agent plan so resident OpenCode sessions do not
	// imprint plan-mode refusals into conversation history across Consult -> Execute.
	args := []string{"run", "--standalone", "--archived", "--agent", "build", "--format", "json"}
	if model != "" {
		args = append(args, "--model", model)
	}
	return args
}

func BuildVerifyArgs(harness, verifyCellPath, jsonSchemaPath string) ([]string, error) {
	return BuildConsultArgs(harness, verifyCellPath, jsonSchemaPath)
}

func BuildExecuteArgs(harness, cellPath string, maxBudgetUSD float64, maxMinutes int) ([]string, error) {
	return BuildExecuteArgsWithModel(harness, cellPath, maxBudgetUSD, maxMinutes, "")
}

// BuildExecuteArgsWithModel constructs verified Cell-scoped write arguments with optional model override.
func BuildExecuteArgsWithModel(harness, cellPath string, maxBudgetUSD float64, maxMinutes int, model string) ([]string, error) {
	if err := ValidateModelName(model); err != nil {
		return nil, err
	}
	args := strategyFor(harness).executeArgs(cellPath, maxBudgetUSD, maxMinutes, model)
	if args == nil {
		return nil, fmt.Errorf("unsupported harness %q", harness)
	}
	if err := AssertSafeArgs(args); err != nil {
		return nil, err
	}
	return slices.Clone(args), nil
}

func (agyStrategy) executeArgs(cellPath string, maxBudgetUSD float64, maxMinutes int, model string) []string {
	args := []string{"--mode", "auto", "--disable-slash-commands", "--sandbox", "--output-format", "json"}
	if model != "" {
		args = append(args, "--model", model)
	}
	if maxMinutes > 0 {
		args = append(args, "--print-timeout", fmt.Sprintf("%dm", maxMinutes))
	}
	return args
}

func (claudeStrategy) executeArgs(cellPath string, maxBudgetUSD float64, maxMinutes int, model string) []string {
	args := []string{"-p", "--verbose", "--permission-mode", "acceptEdits", "--permission-prompts", "none", "--output-format", "stream-json"}
	if model != "" {
		args = append(args, "--model", model)
	}
	if maxBudgetUSD > 0 {
		args = append(args, "--max-budget-usd", strconv.FormatFloat(maxBudgetUSD, 'f', 2, 64))
	}
	return args
}

func (codexStrategy) executeArgs(cellPath string, maxBudgetUSD float64, maxMinutes int, model string) []string {
	args := []string{"exec", "--json", "-C", cellPath, "-c", "approval_policy=\"never\"", "--sandbox", "workspace-write"}
	if model != "" {
		args = append(args, "--model", model)
	}
	return args
}

func (magiStrategy) executeArgs(cellPath string, maxBudgetUSD float64, maxMinutes int, model string) []string {
	args := []string{"-daemon", "-client-owned", "-profile", "standard"}
	if model != "" {
		args = append(args, "-model", model)
	}
	if maxMinutes > 0 {
		args = append(args, "-time-budget", fmt.Sprintf("%dm", maxMinutes))
	}
	return args
}

func (openCodeStrategy) executeArgs(cellPath string, maxBudgetUSD float64, maxMinutes int, model string) []string {
	args := []string{"run", "--standalone", "--archived", "--agent", "build", "--auto", "--format", "json"}
	if model != "" {
		args = append(args, "--model", model)
	}
	return args
}
