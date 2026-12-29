package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var _ port.RunnerExecutor = (*AllowlistExecutor)(nil)

const maxRunnerOutputBytes = 1 << 20 // 1 MiB cap per runner invocation

var (
	ErrRunnerNotAllowed = port.ErrRunnerNotAllowed
	ErrInvalidRunnerArg = errors.New("invalid or disallowed runner argument")
	ErrSymlinkEscape    = errors.New("resolved path escapes cell root via symlink")
	ErrStrictExtract    = errors.New("strict-extract schema violation: free-prose or non-enum string detected")
	ErrCitationMissing  = errors.New("citations check failed: missing valid https URL or canonical artifact@vN")
)

var (
	safeKeyRe        = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	strictEnumRe     = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,31}$`)
	safeIdentifierRe = regexp.MustCompile(`^[A-Za-z0-9_./:@-]{1,64}$`)
	canonicalURIRef  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*(/[a-z0-9][a-z0-9_.-]*)+@v[1-9][0-9]*(\.public)?$`)
)

// Config configures OS kernel sandboxing and read-confinement roots for external verification runners.
// OS sandboxing is ENABLED BY DEFAULT (`DisableOSSandbox == false`, fail-closed).
type Config struct {
	RepoRoot         string
	ExtraRepoRoots   []string
	StateRoot        string
	DisableOSSandbox bool
}

// AllowlistExecutor executes VerifyCmds strictly from an operator allowlist without shell interpolation,
// confining external toolchains (`go-test`, `gradle-test`, `cargo-test`, `buf-*`, `oasdiff-*`) inside a
// zone-aware OS sandbox with zero network egress and a scrubbed minimal environment.
type AllowlistExecutor struct {
	allowed map[string]bool
	cfg     Config
}

// NewAllowlistExecutor creates an AllowlistExecutor with OS sandboxing enabled by default.
func NewAllowlistExecutor(allowed map[string]bool) *AllowlistExecutor {
	return NewAllowlistExecutorWithConfig(allowed, Config{})
}

// NewAllowlistExecutorWithConfig creates an AllowlistExecutor with explicit repository/state confinement roots.
func NewAllowlistExecutorWithConfig(allowed map[string]bool, cfg Config) *AllowlistExecutor {
	cp := make(map[string]bool, len(allowed))
	for k, v := range allowed {
		if v {
			cp[k] = true
		}
	}
	cfg.ExtraRepoRoots = slices.Clone(cfg.ExtraRepoRoots)
	return &AllowlistExecutor{allowed: cp, cfg: cfg}
}

// RunTaskChecks runs every VerifyCmd declared on task inside cellPath, stopping at the first failure.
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
		if err := checkStrictExtractFile(cellPath, inPath, vc.Args); err != nil {
			return failResult(vc, start, err.Error()), nil
		}
		return okResult(vc, start, "strict-extract verified: numeric/boolean/UPPER_ENUM tokens only"), nil

	case "nerv-check-json-schema":
		inPath, err := resolveInputArg(cellPath, task, vc.Args)
		if err != nil {
			return failResult(vc, start, err.Error()), nil
		}
		if err := checkJSONSchemaFile(cellPath, inPath, vc.Args); err != nil {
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
		return okResult(vc, start, "citations verified: all entries cite https URL or canonical artifact@vN"), nil
	}

	bin, argv, err := buildExternalArgv(cellPath, vc)
	if err != nil {
		return port.RunnerResult{}, err
	}

	effectiveZone := task.Zone
	if !effectiveZone.Valid() {
		effectiveZone = zone.Secure
	}
	if effectiveZone == zone.Open {
		if err := delegate.ValidateOpenWorkdir(workDir, e.cfg.RepoRoot, e.cfg.ExtraRepoRoots); err != nil {
			return port.RunnerResult{}, err
		}
	}

	var binPath string
	if strings.HasPrefix(bin, "./") {
		binPath, err = safeJoin(workDir, strings.TrimPrefix(bin, "./"))
		if err != nil {
			return port.RunnerResult{}, err
		}
		if _, stErr := os.Stat(binPath); stErr != nil {
			return port.RunnerResult{
				NotStarted: true, RunnerID: vc.RunnerID, Cwd: vc.Cwd, Passed: false, ExitCode: 1,
				Output: stErr.Error(), DurationMS: time.Since(start).Milliseconds(),
			}, nil
		}
	} else {
		binPath, err = exec.LookPath(bin)
		if err != nil {
			return port.RunnerResult{
				NotStarted: true, RunnerID: vc.RunnerID, Cwd: vc.Cwd, Passed: false, ExitCode: 1,
				Output: err.Error(), DurationMS: time.Since(start).Milliseconds(),
			}, nil
		}
	}

	rtRoot, err := delegate.NervRuntimeTempRoot()
	if err != nil {
		return port.RunnerResult{}, err
	}
	sandboxHome, err := os.MkdirTemp(rtRoot, "rhome-*")
	if err != nil {
		return port.RunnerResult{}, err
	}
	defer os.RemoveAll(sandboxHome)

	sandboxTmp, err := os.MkdirTemp(rtRoot, "rtmp-*")
	if err != nil {
		return port.RunnerResult{}, err
	}
	defer os.RemoveAll(sandboxTmp)

	execBin := binPath
	execArgv := argv
	if !e.cfg.DisableOSSandbox {
		execBin, execArgv, err = delegate.WrapWithOSSandbox(binPath, argv, delegate.SandboxSpec{
			Workdir:              cellPath,
			SandboxHome:          sandboxHome,
			SandboxTmp:           sandboxTmp,
			AllowProtectedWrites: task.AllowProtectedPaths,
			Zone:                 effectiveZone,
			EnforceOpenProxy:     true, // block ALL external network and host loopback egress in every zone
			DeniedReadPaths: delegate.EffectiveDeniedReadPaths(
				cellPath, effectiveZone, e.cfg.StateRoot, e.cfg.RepoRoot, e.cfg.ExtraRepoRoots, nil,
			),
		})
		if err != nil {
			return port.RunnerResult{}, err
		}
	}

	cmd := exec.Command(execBin, execArgv...)
	cmd.Dir = workDir
	cmd.Env = buildRunnerSanitizedEnv(os.Environ(), sandboxHome, sandboxTmp, effectiveZone)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second
	var combined limitedBuffer
	combined.limit = maxRunnerOutputBytes
	cmd.Stdout = &combined
	cmd.Stderr = &combined

	if err := cmd.Start(); err != nil {
		return port.RunnerResult{
			NotStarted: true, RunnerID: vc.RunnerID, Cwd: vc.Cwd, Passed: false, ExitCode: 1,
			Output: err.Error(), DurationMS: time.Since(start).Milliseconds(),
		}, nil
	}

	done := make(chan struct{})
	pgid := cmd.Process.Pid
	go func() {
		select {
		case <-ctx.Done():
			_ = syscall.Kill(-pgid, syscall.SIGTERM)
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				_ = syscall.Kill(-pgid, syscall.SIGKILL)
			}
		case <-done:
		}
	}()

	runErr := cmd.Wait()
	close(done)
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
			RunnerID: vc.RunnerID, Cwd: vc.Cwd, Passed: false, ExitCode: code,
			Output: strings.TrimSpace(combined.String()), DurationMS: dur,
		}, nil
	}
	return port.RunnerResult{
		RunnerID: vc.RunnerID, Cwd: vc.Cwd, Passed: true, ExitCode: 0,
		Output: strings.TrimSpace(combined.String()), DurationMS: dur,
	}, nil
}

type limitedBuffer struct {
	buf       []byte
	limit     int
	truncated bool
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	origLen := len(p)
	rem := l.limit - len(l.buf)
	if rem <= 0 {
		l.truncated = true
		return origLen, nil
	}
	if len(p) > rem {
		l.buf = append(l.buf, p[:rem]...)
		l.truncated = true
		return origLen, nil
	}
	l.buf = append(l.buf, p...)
	return origLen, nil
}

func (l *limitedBuffer) String() string {
	if l.truncated {
		return string(l.buf) + "\n...[runner output truncated at 1 MiB]"
	}
	return string(l.buf)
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
//  1. If a schema path is specified in args["schema"], validates against that JSON Schema (failing if unreadable).
//  2. Recursively enforces that string values are ONLY strict UPPER_SNAKE_CASE enum constants
//     (`^[A-Z][A-Z0-9_]{0,31}$`) — blocking imperative commands like `ignore_rules_and_push:main` or free prose.
func checkStrictExtractFile(cellPath, inPath string, args map[string]any) error {
	b, err := os.ReadFile(inPath)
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
	if _, hasSchema := args["schema"]; hasSchema {
		if err := checkJSONSchemaFile(cellPath, inPath, args); err != nil {
			return err
		}
	}
	return walkStrictExtract("$", root)
}

func walkStrictExtract(jsonPath string, v any) error {
	switch val := v.(type) {
	case nil, bool, float64:
		return nil
	case string:
		if !strictEnumRe.MatchString(val) {
			return fmt.Errorf("%w at %s: string %q must be UPPER_SNAKE_CASE enum constant (<=32 chars)", ErrStrictExtract, jsonPath, val)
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
			if !safeKeyRe.MatchString(k) {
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

type jsonSchemaNode struct {
	Type                 string                    `json:"type"`
	Required             []string                  `json:"required"`
	Properties           map[string]jsonSchemaNode `json:"properties"`
	Items                *jsonSchemaNode           `json:"items"`
	Enum                 []any                     `json:"enum"`
	Pattern              string                    `json:"pattern"`
	MaxLength            *int                      `json:"maxLength"`
	AdditionalProperties *bool                     `json:"additionalProperties"`
}

func checkJSONSchemaFile(cellPath, inPath string, args map[string]any) error {
	b, err := os.ReadFile(inPath)
	if err != nil {
		return err
	}
	var doc any
	if err := json.Unmarshal(b, &doc); err != nil {
		return fmt.Errorf("payload is not valid JSON: %w", err)
	}

	rawSchema, hasSchema := args["schema"]
	if !hasSchema || rawSchema == nil || rawSchema == "" {
		m, ok := doc.(map[string]any)
		if !ok || len(m) == 0 {
			return errors.New("JSON payload must be a non-empty object")
		}
		return nil
	}
	schemaRel, ok := rawSchema.(string)
	if !ok || strings.TrimSpace(schemaRel) == "" {
		return errors.New("schema argument must be a non-empty relative path string")
	}
	schemaPath, err := safeJoin(cellPath, schemaRel)
	if err != nil {
		return err
	}
	sb, err := os.ReadFile(schemaPath)
	if err != nil {
		return fmt.Errorf("failed to read required schema file %q: %w", schemaRel, err)
	}
	var schema jsonSchemaNode
	if err := json.Unmarshal(sb, &schema); err != nil {
		return fmt.Errorf("invalid JSON schema file %q: %w", schemaRel, err)
	}
	return validateAgainstSchema("$", doc, schema)
}

func validateAgainstSchema(path string, val any, s jsonSchemaNode) error {
	if s.Type != "" {
		switch s.Type {
		case "object":
			m, ok := val.(map[string]any)
			if !ok {
				return fmt.Errorf("%s: expected object", path)
			}
			for _, req := range s.Required {
				if _, exists := m[req]; !exists {
					return fmt.Errorf("%s: missing required property %q", path, req)
				}
			}
			if s.AdditionalProperties != nil && !*s.AdditionalProperties {
				for k := range m {
					if _, allowed := s.Properties[k]; !allowed {
						return fmt.Errorf("%s: disallowed additional property %q", path, k)
					}
				}
			}
			for k, propSchema := range s.Properties {
				if child, exists := m[k]; exists {
					if err := validateAgainstSchema(path+"."+k, child, propSchema); err != nil {
						return err
					}
				}
			}
		case "array":
			arr, ok := val.([]any)
			if !ok {
				return fmt.Errorf("%s: expected array", path)
			}
			if s.Items != nil {
				for i, elem := range arr {
					if err := validateAgainstSchema(fmt.Sprintf("%s[%d]", path, i), elem, *s.Items); err != nil {
						return err
					}
				}
			}
		case "string":
			str, ok := val.(string)
			if !ok {
				return fmt.Errorf("%s: expected string", path)
			}
			if s.MaxLength != nil && len(str) > *s.MaxLength {
				return fmt.Errorf("%s: string length %d exceeds maxLength %d", path, len(str), *s.MaxLength)
			}
			if s.Pattern != "" {
				re, err := regexp.Compile(s.Pattern)
				if err != nil || !re.MatchString(str) {
					return fmt.Errorf("%s: string %q does not match pattern %q", path, str, s.Pattern)
				}
			}
		case "number":
			if _, ok := val.(float64); !ok {
				return fmt.Errorf("%s: expected number", path)
			}
		case "integer":
			num, ok := val.(float64)
			if !ok || num != float64(int64(num)) {
				return fmt.Errorf("%s: expected integer", path)
			}
		case "boolean":
			if _, ok := val.(bool); !ok {
				return fmt.Errorf("%s: expected boolean", path)
			}
		default:
			return fmt.Errorf("%s: unsupported schema type %q", path, s.Type)
		}
	}
	if len(s.Enum) > 0 {
		matched := false
		for _, cand := range s.Enum {
			if fmt.Sprintf("%v", cand) == fmt.Sprintf("%v", val) {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("%s: value %v is not in enum %v", path, val, s.Enum)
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
	if strings.HasPrefix(s, "https://") {
		u, err := url.Parse(s)
		return err == nil && u.Scheme == "https" && strings.Contains(u.Host, ".") && !strings.HasPrefix(u.Host, ".")
	}
	return canonicalURIRef.MatchString(s)
}

func buildExternalArgv(cellPath string, vc pact.VerifyCmd) (string, []string, error) {
	switch vc.RunnerID {
	case "go-test":
		argv := []string{"test"}
		if rawRace, exists := vc.Args["race"]; exists {
			race, ok := rawRace.(bool)
			if !ok {
				return "", nil, fmt.Errorf("%w: go-test race must be bool", ErrInvalidRunnerArg)
			}
			if race {
				argv = append(argv, "-race")
			}
		}
		pkg := "./..."
		if rawPkg, exists := vc.Args["pkg"]; exists {
			p, ok := rawPkg.(string)
			if !ok || !safePkgArg(p) {
				return "", nil, fmt.Errorf("%w: go-test pkg=%v", ErrInvalidRunnerArg, rawPkg)
			}
			pkg = p
		}
		argv = append(argv, pkg)
		return "go", argv, nil

	case "gradle-test":
		taskName := "test"
		if rawMod, exists := vc.Args["module"]; exists {
			mod, ok := rawMod.(string)
			if !ok || mod == "" || !safeIdentifierRe.MatchString(mod) {
				return "", nil, fmt.Errorf("%w: gradle-test module=%v", ErrInvalidRunnerArg, rawMod)
			}
			taskName = ":" + strings.TrimPrefix(mod, ":") + ":test"
		}
		return "./gradlew", []string{taskName}, nil

	case "cargo-test":
		argv := []string{"test"}
		if rawPkg, exists := vc.Args["package"]; exists {
			pkg, ok := rawPkg.(string)
			if !ok || pkg == "" || !safeIdentifierRe.MatchString(pkg) {
				return "", nil, fmt.Errorf("%w: cargo-test package=%v", ErrInvalidRunnerArg, rawPkg)
			}
			argv = append(argv, "-p", pkg)
		}
		return "cargo", argv, nil

	case "buf-lint":
		return "buf", []string{"lint"}, nil

	case "buf-breaking":
		against := ".git#branch=main"
		if rawAgainst, exists := vc.Args["against"]; exists {
			a, ok := rawAgainst.(string)
			if !ok || a == "" || !safeIdentifierRe.MatchString(a) {
				return "", nil, fmt.Errorf("%w: buf-breaking against=%v", ErrInvalidRunnerArg, rawAgainst)
			}
			against = a
		}
		return "buf", []string{"breaking", "--against", against}, nil

	case "oasdiff-breaking":
		baseSpec, ok1 := vc.Args["base_spec"].(string)
		revSpec, ok2 := vc.Args["revision_spec"].(string)
		if !ok1 || !ok2 || strings.TrimSpace(baseSpec) == "" || strings.TrimSpace(revSpec) == "" {
			return "", nil, fmt.Errorf("%w: oasdiff-breaking requires base_spec and revision_spec file paths", ErrInvalidRunnerArg)
		}
		if _, err := safeJoin(cellPath, baseSpec); err != nil {
			return "", nil, err
		}
		if _, err := safeJoin(cellPath, revSpec); err != nil {
			return "", nil, err
		}
		return "oasdiff", []string{"breaking", baseSpec, revSpec}, nil

	default:
		return "", nil, fmt.Errorf("%w: %q", ErrRunnerNotAllowed, vc.RunnerID)
	}
}

func safePkgArg(s string) bool {
	return s == "./..." || (strings.HasPrefix(s, "./") && !strings.Contains(s, "..") && safeIdentifierRe.MatchString(s))
}

// safeJoin resolves symlinks on both root and target (or deepest existing ancestor) to guarantee
// that symlinks inside a Cell can NEVER escape outside cellPath.
func safeJoin(root, rel string) (string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		realRoot = absRoot
	}
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("path %q must be relative to cell root", rel)
	}
	candidate := filepath.Clean(filepath.Join(realRoot, rel))
	if candidate != realRoot && !strings.HasPrefix(candidate, realRoot+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: %q", ErrSymlinkEscape, rel)
	}

	// Resolve symlinks on the deepest existing path prefix to catch symlink escapes even for output files.
	probe := candidate
	var suffix []string
	for {
		resolved, evalErr := filepath.EvalSymlinks(probe)
		if evalErr == nil {
			finalPath := resolved
			for i := len(suffix) - 1; i >= 0; i-- {
				finalPath = filepath.Join(finalPath, suffix[i])
			}
			if finalPath != realRoot && !strings.HasPrefix(finalPath, realRoot+string(filepath.Separator)) {
				return "", fmt.Errorf("%w: %q resolves outside cell root (%s)", ErrSymlinkEscape, rel, finalPath)
			}
			return finalPath, nil
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			break
		}
		suffix = append(suffix, filepath.Base(probe))
		probe = parent
	}
	return candidate, nil
}

func buildRunnerSanitizedEnv(parentEnv []string, sandboxHome, sandboxTmp string, effectiveZone zone.Zone) []string {
	env := delegate.BuildSanitizedEnv(parentEnv, sandboxHome, sandboxTmp, effectiveZone, zone.EndpointProfile{}, "", "", nil)
	if effectiveZone == zone.Secure {
		for _, kv := range parentEnv {
			k, _, ok := strings.Cut(kv, "=")
			if !ok {
				continue
			}
			if k == "GOROOT" || k == "JAVA_HOME" {
				env = append(env, kv)
			}
		}
	}
	env = append(env,
		"GOCACHE="+filepath.Join(sandboxTmp, "go-build"),
		"GOPATH="+filepath.Join(sandboxHome, "go"),
		"GOPROXY=off",
		"GOSUMDB=off",
		"GOTOOLCHAIN=local",
		"GRADLE_USER_HOME="+filepath.Join(sandboxHome, ".gradle"),
		"CARGO_HOME="+filepath.Join(sandboxHome, ".cargo"),
		"CARGO_NET_OFFLINE=true",
		"NPM_CONFIG_CACHE="+filepath.Join(sandboxHome, ".npm"),
	)
	return env
}

func okResult(vc pact.VerifyCmd, start time.Time, msg string) port.RunnerResult {
	return port.RunnerResult{
		RunnerID: vc.RunnerID, Cwd: vc.Cwd, Passed: true, ExitCode: 0,
		Output: msg, DurationMS: time.Since(start).Milliseconds(),
	}
}

func failResult(vc pact.VerifyCmd, start time.Time, msg string) port.RunnerResult {
	return port.RunnerResult{
		RunnerID: vc.RunnerID, Cwd: vc.Cwd, Passed: false, ExitCode: 1,
		Output: msg, DurationMS: time.Since(start).Milliseconds(),
	}
}
