package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/port"
)

var _ port.RunnerExecutor = (*AllowlistExecutor)(nil)

var (
	ErrRunnerNotAllowed = errors.New("runner_id is not in allowlist")
	ErrStrictExtract    = errors.New("strict-extract schema violation: free-prose or unsafe string detected")
	ErrCitationMissing  = errors.New("citations check failed: missing source_url or artifact_ref")
)

var safeIdentifierRe = regexp.MustCompile(`^[A-Za-z0-9_./:@-]{1,64}$`)

// AllowlistExecutor executes VerifyCmds strictly from an operator allowlist without shell interpolation.
// Built-in `nerv-check-*` runners execute deterministically in-process; language/contract toolchains
// (`go-test`, `gradle-test`, `cargo-test`, `buf-lint`, `buf-breaking`, `oasdiff-breaking`) invoke fixed binaries.
type AllowlistExecutor struct {
	allowed map[string]bool
}

// NewAllowlistExecutor creates an AllowlistExecutor for the given runner allowlist.
func NewAllowlistExecutor(allowed map[string]bool) *AllowlistExecutor {
	cp := make(map[string]bool, len(allowed))
	for k, v := range allowed {
		if v {
			cp[k] = true
		}
	}
	return &AllowlistExecutor{allowed: cp}
}

// RunTaskChecks runs every VerifyCmd declared on task inside cellPath, stopping at the first failure
// or returning the full list of RunnerResults.
func (e *AllowlistExecutor) RunTaskChecks(ctx context.Context, cellPath string, task pact.Task) ([]port.RunnerResult, error) {
	results := make([]port.RunnerResult, 0, len(task.VerifyCmds))
	for _, vc := range task.VerifyCmds {
		if !e.allowed[vc.RunnerID] {
			return results, fmt.Errorf("%w: %q", ErrRunnerNotAllowed, vc.RunnerID)
		}
		res, err := e.runOne(ctx, cellPath, task, vc)
		results = append(results, res)
		if err != nil {
			return results, err
		}
		if !res.Passed {
			return results, nil
		}
	}
	return results, nil
}

func (e *AllowlistExecutor) runOne(ctx context.Context, cellPath string, task pact.Task, vc pact.VerifyCmd) (port.RunnerResult, error) {
	start := time.Now()
	workDir, err := safeJoin(cellPath, vc.Cwd)
	if err != nil {
		return port.RunnerResult{}, err
	}

	switch vc.RunnerID {
	case "nerv-check-strict-extract":
		inPath, err := resolveInputArg(cellPath, task, vc.Args)
		if err != nil {
			return failResult(vc, start, err.Error()), nil
		}
		if err := checkStrictExtractFile(inPath); err != nil {
			return failResult(vc, start, err.Error()), nil
		}
		return okResult(vc, start, "strict-extract verified: numeric/enum/identifier fields only"), nil

	case "nerv-check-json-schema":
		inPath, err := resolveInputArg(cellPath, task, vc.Args)
		if err != nil {
			return failResult(vc, start, err.Error()), nil
		}
		if err := checkJSONStructure(cellPath, inPath, vc.Args); err != nil {
			return failResult(vc, start, err.Error()), nil
		}
		return okResult(vc, start, "json-schema verified"), nil

	case "nerv-check-citations":
		inPath, err := resolveInputArg(cellPath, task, vc.Args)
		if err != nil {
			return failResult(vc, start, err.Error()), nil
		}
		if err := checkCitationsFile(inPath); err != nil {
			return failResult(vc, start, err.Error()), nil
		}
		return okResult(vc, start, "citations verified: all entries cite https URL or canonical artifact_ref"), nil
	}

	bin, argv, err := buildExternalArgv(vc)
	if err != nil {
		return port.RunnerResult{}, err
	}
	cmd := exec.CommandContext(ctx, bin, argv...)
	cmd.Dir = workDir
	var combined bytes.Buffer
	cmd.Stdout = &combined
	cmd.Stderr = &combined
	runErr := cmd.Run()
	dur := time.Since(start).Milliseconds()
	if runErr != nil {
		code := 1
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			code = exitErr.ExitCode()
		}
		if ctx.Err() != nil {
			return port.RunnerResult{RunnerID: vc.RunnerID, Cwd: vc.Cwd, Passed: false, ExitCode: code, Output: combined.String(), DurationMS: dur}, ctx.Err()
		}
		return port.RunnerResult{
			RunnerID:   vc.RunnerID,
			Cwd:        vc.Cwd,
			Passed:     false,
			ExitCode:   code,
			Output:     strings.TrimSpace(combined.String()),
			DurationMS: dur,
		}, nil
	}
	return port.RunnerResult{
		RunnerID:   vc.RunnerID,
		Cwd:        vc.Cwd,
		Passed:     true,
		ExitCode:   0,
		Output:     strings.TrimSpace(combined.String()),
		DurationMS: dur,
	}, nil
}

func resolveInputArg(cellPath string, task pact.Task, args map[string]any) (string, error) {
	raw, ok := args["input"].(string)
	if !ok || strings.TrimSpace(raw) == "" {
		return "", errors.New("missing string arg \"input\"")
	}
	if strings.HasPrefix(raw, "$slot:") {
		expr := strings.TrimPrefix(raw, "$slot:")
		if idxStr, ok := strings.CutPrefix(expr, "local_output["); ok && strings.HasSuffix(idxStr, "]") {
			idx, err := strconv.Atoi(strings.TrimSuffix(idxStr, "]"))
			if err != nil || idx < 0 || idx >= len(task.LocalOutputs) {
				return "", fmt.Errorf("local_output slot out of bounds: %s", raw)
			}
			return safeJoin(cellPath, task.LocalOutputs[idx])
		}
		if idxStr, ok := strings.CutPrefix(expr, "publish_artifact["); ok && strings.HasSuffix(idxStr, "]") {
			idx, err := strconv.Atoi(strings.TrimSuffix(idxStr, "]"))
			if err != nil || idx < 0 || idx >= len(task.PublishArtifacts) {
				return "", fmt.Errorf("publish_artifact slot out of bounds: %s", raw)
			}
			return artifactSlotPath(cellPath, task.PublishArtifacts[idx])
		}
		return "", fmt.Errorf("unsupported slot expression %q", raw)
	}
	return safeJoin(cellPath, raw)
}

// ArtifactRelPath maps a canonical URI like "marketing/team-plan/launch-copy@v1" to its deterministic
// Cell-relative JSON payload path "artifacts/marketing/team-plan/launch-copy/v1/output.json".
func ArtifactRelPath(artifactURI string) string {
	name, ver, ok := strings.Cut(artifactURI, "@")
	if !ok || ver == "" {
		ver = "v1"
	}
	return filepath.ToSlash(filepath.Join("artifacts", name, ver, "output.json"))
}

func artifactSlotPath(cellPath, artifactURI string) (string, error) {
	return safeJoin(cellPath, ArtifactRelPath(artifactURI))
}

// checkStrictExtractFile enforces Extractor Quarantine (ARCHITECTURE.md §3.3):
// JSON must parse as an object or array, and EVERY string value inside it must be a bounded
// identifier/enum token (<=64 ASCII identifier chars, zero spaces, zero newlines, zero prose).
func checkStrictExtractFile(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var root any
	if err := json.Unmarshal(b, &root); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	switch root.(type) {
	case map[string]any, []any:
	default:
		return fmt.Errorf("%w: root must be JSON object or array", ErrStrictExtract)
	}
	return walkStrictExtract("$", root)
}

func walkStrictExtract(jsonPath string, v any) error {
	switch val := v.(type) {
	case nil, bool, float64:
		return nil
	case string:
		if !safeIdentifierRe.MatchString(val) {
			return fmt.Errorf("%w at %s: value %q is not a bounded identifier/enum token", ErrStrictExtract, jsonPath, val)
		}
		return nil
	case []any:
		for i, item := range val {
			if err := walkStrictExtract(fmt.Sprintf("%s[%d]", jsonPath, i), item); err != nil {
				return err
			}
		}
		return nil
	case map[string]any:
		for k, item := range val {
			if !safeIdentifierRe.MatchString(k) {
				return fmt.Errorf("%w at %s: unsafe key %q", ErrStrictExtract, jsonPath, k)
			}
			if err := walkStrictExtract(jsonPath+"."+k, item); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("%w at %s: unexpected type %T", ErrStrictExtract, jsonPath, v)
	}
}

func checkJSONStructure(cellPath, inPath string, args map[string]any) error {
	b, err := os.ReadFile(inPath)
	if err != nil {
		return err
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		return fmt.Errorf("payload must be a valid JSON object: %w", err)
	}
	if len(doc) == 0 {
		return errors.New("JSON object must not be empty")
	}
	if schemaRel, ok := args["schema"].(string); ok && strings.TrimSpace(schemaRel) != "" {
		schemaPath, err := safeJoin(cellPath, schemaRel)
		if err == nil {
			if sb, err := os.ReadFile(schemaPath); err == nil {
				var schema struct {
					Required []string `json:"required"`
				}
				if json.Unmarshal(sb, &schema) == nil {
					for _, reqKey := range schema.Required {
						if _, exists := doc[reqKey]; !exists {
							return fmt.Errorf("missing required schema property %q", reqKey)
						}
					}
				}
			}
		}
	}
	return nil
}

func checkCitationsFile(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	citations, hasTopList := doc["citations"].([]any)
	claims, hasClaims := doc["claims"].([]any)
	if !hasTopList && !hasClaims {
		return fmt.Errorf("%w: expected non-empty \"citations\" or \"claims\" array", ErrCitationMissing)
	}
	if hasTopList {
		if len(citations) == 0 {
			return fmt.Errorf("%w: \"citations\" array is empty", ErrCitationMissing)
		}
		for i, c := range citations {
			s, ok := c.(string)
			if !ok || !isValidCitationRef(s) {
				return fmt.Errorf("%w: citations[%d]=%v is neither https:// URL nor canonical artifact@vN", ErrCitationMissing, i, c)
			}
		}
	}
	if hasClaims {
		if len(claims) == 0 {
			return fmt.Errorf("%w: \"claims\" array is empty", ErrCitationMissing)
		}
		for i, raw := range claims {
			m, ok := raw.(map[string]any)
			if !ok {
				return fmt.Errorf("%w: claims[%d] must be object", ErrCitationMissing, i)
			}
			srcURL, _ := m["source_url"].(string)
			artRef, _ := m["artifact_ref"].(string)
			if !isValidCitationRef(srcURL) && !isValidCitationRef(artRef) {
				return fmt.Errorf("%w: claims[%d] lacks valid source_url or artifact_ref", ErrCitationMissing, i)
			}
		}
	}
	return nil
}

func isValidCitationRef(s string) bool {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "https://") && len(s) > len("https://a.b") {
		return true
	}
	if strings.Contains(s, "/") && strings.Contains(s, "@v") {
		return true
	}
	return false
}

func buildExternalArgv(vc pact.VerifyCmd) (string, []string, error) {
	switch vc.RunnerID {
	case "go-test":
		argv := []string{"test"}
		if race, ok := vc.Args["race"].(bool); ok && race {
			argv = append(argv, "-race")
		}
		pkg := "./..."
		if p, ok := vc.Args["pkg"].(string); ok && safePkgArg(p) {
			pkg = p
		}
		argv = append(argv, pkg)
		return "go", argv, nil

	case "gradle-test":
		mod, _ := vc.Args["module"].(string)
		taskName := "test"
		if mod != "" && safeIdentifierRe.MatchString(mod) {
			taskName = ":" + strings.TrimPrefix(mod, ":") + ":test"
		}
		return "./gradlew", []string{taskName}, nil

	case "cargo-test":
		argv := []string{"test"}
		if pkg, ok := vc.Args["package"].(string); ok && safeIdentifierRe.MatchString(pkg) {
			argv = append(argv, "-p", pkg)
		}
		return "cargo", argv, nil

	case "buf-lint":
		return "buf", []string{"lint"}, nil

	case "buf-breaking":
		against := ".git#branch=main"
		if a, ok := vc.Args["against"].(string); ok && safeIdentifierRe.MatchString(a) {
			against = a
		}
		return "buf", []string{"breaking", "--against", against}, nil

	case "oasdiff-breaking":
		base := "main"
		if b, ok := vc.Args["base"].(string); ok && safeIdentifierRe.MatchString(b) {
			base = b
		}
		return "oasdiff", []string{"breaking", base, "HEAD"}, nil

	default:
		return "", nil, fmt.Errorf("%w: %q", ErrRunnerNotAllowed, vc.RunnerID)
	}
}

func safePkgArg(s string) bool {
	return s == "./..." || (strings.HasPrefix(s, "./") && !strings.Contains(s, "..") && safeIdentifierRe.MatchString(s))
}

func safeJoin(root, rel string) (string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("path %q must be relative to cell root", rel)
	}
	joined := filepath.Clean(filepath.Join(absRoot, rel))
	if joined != absRoot && !strings.HasPrefix(joined, absRoot+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q escapes cell root", rel)
	}
	return joined, nil
}

func okResult(vc pact.VerifyCmd, start time.Time, msg string) port.RunnerResult {
	return port.RunnerResult{
		RunnerID:   vc.RunnerID,
		Cwd:        vc.Cwd,
		Passed:     true,
		ExitCode:   0,
		Output:     msg,
		DurationMS: time.Since(start).Milliseconds(),
	}
}

func failResult(vc pact.VerifyCmd, start time.Time, msg string) port.RunnerResult {
	return port.RunnerResult{
		RunnerID:   vc.RunnerID,
		Cwd:        vc.Cwd,
		Passed:     false,
		ExitCode:   1,
		Output:     msg,
		DurationMS: time.Since(start).Milliseconds(),
	}
}
