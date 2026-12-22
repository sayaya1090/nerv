package delegate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var _ port.DelegateAdapter = (*CLIDelegate)(nil)

var (
	ErrConsultMutatedTree       = port.ErrConsultMutatedTree
	ErrOpenWorkdirInsideRepo    = port.ErrOpenWorkdirInsideRepo
	ErrMissingOpenProjection    = errors.New("open-zone Execute requires a redacted ProjectedTaskSpec (fail-closed)")
	errHeadlessCommandDenied    = errors.New("headless permission denied for action command")
	ErrConsultOnlySurface       = errors.New("delegate is bound in read-only consult mode; Execute and Verify are forbidden on this surface")
	ErrRunNotFound              = errors.New("active run_id not found")
	ErrDelegateInterruptTimeout = errors.New("delegate process did not exit within post-SIGKILL timeout")
)

const (
	maxDelegateCaptureBytes = 4 * 1024 * 1024
	maxStreamLineBytes      = 64 * 1024
	streamChunkHoldBytes    = 128
	defaultProcessWaitDelay = 2 * time.Second
	postSIGKILLWaitLimit    = 2 * time.Second
)

// Config configures a native CLI harness adapter (magi, agy, claude, codex, opencode).
// OS sandboxing is ENABLED BY DEFAULT (`DisableOSSandbox == false`, fail-closed).
type Config struct {
	WorkerChanged          func(zone.Zone, string, string, bool)
	WorkerStateChanged     func(zone.Zone, string, string, string)
	WorkerDirectoryChanged func(zone.Zone, string, string, string, string)
	WorkerContext          context.Context                 // nil leaves this adapter in one-shot mode
	Harness                string                          // "magi" | "agy" | "claude" | "codex" | "opencode"
	BinaryOverride         string                          // optional explicit executable path (used in tests or custom installs)
	Model                  string                          // optional model identifier passed via --model / -model
	ModelFamilyOverride    string                          // optional model family override
	Zone                   zone.Zone                       // bound security Zone validated during Probe & applied to env/sandbox
	Endpoint               zone.EndpointProfile            // bound EndpointProfile validated during Probe & applied to env/sandbox
	Endpoints              map[string]zone.EndpointProfile // optional zone-matched EndpointProfile registry from nerv.toml
	RepoRoot               string                          // internal repository root automatically blocked from reading in open Zone!
	ExtraRepoRoots         []string                        // additional polyrepo roots automatically blocked from reading in open Zone!
	StateRoot              string                          // .nerv/state directory whose secure subtrees are blocked in open Zone!
	DisableOSSandbox       bool                            // opt-out flag; false (default) enforces OS Seatbelt / bwrap sandboxing!
	IsolateSecureNetwork   bool                            // true ONLY on airgapped / vpc-private tiers (blocks public internet in secure zone)
	DeniedReadPaths        []string                        // additional sensitive directories blocked at OS kernel level
	PassEnvPrefixes        []string                        // optional non-secret env prefixes forwarded to child
	InterruptGrace         time.Duration                   // grace period between SIGTERM and SIGKILL (default 5s)
}

type consultOnlyDelegate struct {
	inner port.DelegateAdapter
}

// NewConsultOnlyDelegate wraps inner so ONLY read-only Probe/Consult/Interrupt operations are permitted,
// blocking Execute and Verify fail-closed (used by `cmd/nerv-web` for pre-decision inquiries).
func NewConsultOnlyDelegate(inner port.DelegateAdapter) port.DelegateAdapter {
	return &consultOnlyDelegate{inner: inner}
}

func (c *consultOnlyDelegate) TemplateCapabilities() []archetype.Capability {
	runtime, ok := c.inner.(port.TemplateRuntime)
	if !ok {
		return nil
	}
	return slices.Clone(runtime.TemplateCapabilities())
}

func (c *consultOnlyDelegate) SurfaceCanExecuteWrite() bool { return false }

func (d *CLIDelegate) SupportsResidentExecution() bool {
	if d.cfg.StateRoot == "" {
		return false
	}
	switch d.cfg.Harness {
	case "claude", "agy", "magi":
		if d.cfg.WorkerContext == nil {
			return false
		}
		bin, err := exec.LookPath(d.binaryName())
		return err == nil && d.isNativeHarnessBinary(bin)
	case "codex", "opencode":
		// These adapters also support session worktrees in short-lived CLI commands.
		return true
	default:
		return false
	}
}

func (d *CLIDelegate) SurfaceCanExecuteWrite() bool { return true }

func (d *CLIDelegate) TemplateCapabilities() []archetype.Capability {
	if _, err := exec.LookPath(d.binaryName()); err != nil {
		return nil
	}
	switch d.cfg.Harness {
	case "codex", "opencode":
		return []archetype.Capability{
			archetype.CapRepoRead,
			archetype.CapCellWrite,
			archetype.CapWebEgress,
			archetype.CapVisionInput,
		}
	case "agy", "magi", "claude":
		return []archetype.Capability{
			archetype.CapRepoRead,
			archetype.CapCellWrite,
			archetype.CapWebEgress,
		}
	}
	return nil
}

func (c *consultOnlyDelegate) Name() string        { return c.inner.Name() }
func (c *consultOnlyDelegate) ModelFamily() string { return c.inner.ModelFamily() }
func (c *consultOnlyDelegate) Probe(ctx context.Context) (port.ProbeResult, error) {
	return c.inner.Probe(ctx)
}
func (c *consultOnlyDelegate) Consult(ctx context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	return c.inner.Consult(ctx, req)
}
func (c *consultOnlyDelegate) Execute(context.Context, port.ExecuteRequest) (port.RunOutput, error) {
	return port.RunOutput{}, fmt.Errorf("%w: delegate %s", ErrConsultOnlySurface, c.inner.Name())
}
func (c *consultOnlyDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{}, fmt.Errorf("%w: delegate %s", ErrConsultOnlySurface, c.inner.Name())
}
func (c *consultOnlyDelegate) Interrupt(ctx context.Context, runID string) error {
	return c.inner.Interrupt(ctx, runID)
}
func (c *consultOnlyDelegate) SteerInFlight(ctx context.Context, runID, directive string) error {
	if st, ok := c.inner.(port.InFlightSteerer); ok {
		return st.SteerInFlight(ctx, runID, directive)
	}
	return port.ErrInFlightSteerUnsupported
}

type activeProc struct {
	pgid   int
	cancel context.CancelFunc
	done   chan struct{}
	steer  func(ctx context.Context, directive string) error
}

// CLIDelegate implements port.DelegateAdapter with default-on OS sandboxing, loopback egress proxying
// for remote secure endpoints, isolated per-run HOME, environment scrubbing, and full tree-hash checks.
type CLIDelegate struct {
	cfg     Config
	mu      sync.Mutex
	procs   map[string]*activeProc
	workers map[string]*consultWorker
}

// NewCLIDelegate constructs a DelegateAdapter with OS sandboxing enabled by default.
func NewCLIDelegate(cfg Config) *CLIDelegate {
	if cfg.InterruptGrace <= 0 {
		cfg.InterruptGrace = 5 * time.Second
	}
	return &CLIDelegate{
		cfg:     cfg,
		procs:   make(map[string]*activeProc),
		workers: make(map[string]*consultWorker),
	}
}

func (d *CLIDelegate) Name() string {
	return d.cfg.Harness
}

func (d *CLIDelegate) ModelFamily() string {
	if d.cfg.ModelFamilyOverride != "" {
		return d.cfg.ModelFamilyOverride
	}
	return DefaultModelFamily(d.cfg.Harness)
}

func (d *CLIDelegate) binaryName() string {
	if d.cfg.BinaryOverride != "" {
		return d.cfg.BinaryOverride
	}
	return d.cfg.Harness
}

// isNativeHarnessBinary returns true when no BinaryOverride is set OR when BinaryOverride points to a real
// installed CLI binary whose basename matches d.cfg.Harness outside temporary test directories.
func (d *CLIDelegate) isNativeHarnessBinary(binPath string) bool {
	if strings.TrimSpace(d.cfg.BinaryOverride) == "" {
		return true
	}
	base := strings.TrimSuffix(filepath.Base(strings.TrimSpace(binPath)), ".exe")
	if base != d.cfg.Harness {
		return false
	}
	cleanBin := evalOrAbs(binPath)
	for _, td := range []string{os.TempDir(), "/tmp", "/private/tmp"} {
		cleanTD := evalOrAbs(td)
		if cleanTD != "" && (cleanBin == cleanTD || strings.HasPrefix(cleanBin, cleanTD+string(filepath.Separator))) {
			return false
		}
	}
	return true
}

// Probe checks EndpointProfile Zone compatibility, binary availability, and CLI version responsiveness.
func (d *CLIDelegate) Probe(ctx context.Context) (port.ProbeResult, error) {
	res := port.ProbeResult{
		Delegate:    d.cfg.Harness,
		ModelFamily: d.ModelFamily(),
	}
	if d.cfg.Zone != "" {
		if err := zone.ValidateSeatBinding(d.cfg.Zone, d.cfg.Endpoint); err != nil {
			return res, err
		}
	}
	binPath, err := exec.LookPath(d.binaryName())
	if err != nil {
		return res, err
	}
	res.BinaryPath = binPath

	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	tmpHome, _ := os.MkdirTemp("", "nerv-probe-home-*")
	defer os.RemoveAll(tmpHome)
	tmpDir, _ := os.MkdirTemp("", "nerv-probe-tmp-*")
	defer os.RemoveAll(tmpDir)

	verFlag := "--version"
	if d.cfg.Harness == "magi" {
		verFlag = "-version"
	}
	cmd := exec.CommandContext(probeCtx, binPath, verFlag)
	cmd.Env = BuildSanitizedEnv(os.Environ(), tmpHome, tmpDir, d.cfg.Zone, d.cfg.Endpoint, "", "", d.cfg.PassEnvPrefixes)
	out, err := cmd.CombinedOutput()
	if err != nil && d.cfg.Harness == "magi" {
		cmd2 := exec.CommandContext(probeCtx, binPath, "--version")
		cmd2.Env = cmd.Env
		out, err = cmd2.CombinedOutput()
	}
	line := firstNonEmptyLine(string(out))
	if line == "" && err != nil {
		return res, fmt.Errorf("probe %s failed: %w", d.cfg.Harness, err)
	}
	res.Version = line
	res.Healthy = true
	return res, nil
}

func resolveWorkdirImageInputs(workdir string, imagePaths []string) ([]string, error) {
	if len(imagePaths) == 0 {
		return nil, nil
	}
	if strings.TrimSpace(workdir) == "" {
		return nil, errors.New("workdir is required when attaching image_paths")
	}
	baseReal := evalOrAbs(workdir)
	resolved := make([]string, 0, len(imagePaths))
	for _, raw := range imagePaths {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		var cand string
		if filepath.IsAbs(p) {
			cand = filepath.Clean(p)
		} else {
			cleanRel := filepath.Clean(filepath.FromSlash(p))
			if cleanRel == ".." || strings.HasPrefix(cleanRel, ".."+string(filepath.Separator)) {
				return nil, fmt.Errorf("image path %q escapes workdir", raw)
			}
			cand = filepath.Join(baseReal, cleanRel)
		}
		realCand, err := filepath.EvalSymlinks(cand)
		if err != nil {
			return nil, fmt.Errorf("resolve image input %q: %w", raw, err)
		}
		info, stErr := os.Stat(realCand)
		if stErr != nil || info.IsDir() {
			return nil, fmt.Errorf("image input %q is not a regular file", raw)
		}
		rel, relErr := filepath.Rel(baseReal, realCand)
		if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, fmt.Errorf("image input %q resolves outside workdir %q", raw, baseReal)
		}
		resolved = append(resolved, realCand)
	}
	return resolved, nil
}

// OSSandboxEnforced reports whether OS-level read-only kernel confinement (Seatbelt on macOS,
// bwrap on Linux) is active for this delegate instance.
func (d *CLIDelegate) OSSandboxEnforced() bool {
	return !d.cfg.DisableOSSandbox && OSSandboxSupported()
}

// Consult runs a strictly read-only turn and verifies via SHA-256 tree hashing (including .git)
// that zero bytes changed in Workdir unless OS kernel read-only sandboxing is already active and
// SkipTreeHashWhenOSSandboxed is requested.
func (d *CLIDelegate) Consult(ctx context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	model := d.effectiveModel(req.Model)
	cwd, err := archetype.ResolveStartDir(req.Workdir, req.StartDir)
	if err != nil {
		return port.RunOutput{}, err
	}
	argv, err := BuildConsultArgsWithModel(d.cfg.Harness, cwd, req.JSONSchema, model)
	if err != nil {
		return port.RunOutput{}, err
	}
	if len(req.ImagePaths) > 0 {
		imgs, imgErr := resolveWorkdirImageInputs(req.Workdir, req.ImagePaths)
		if imgErr != nil {
			return port.RunOutput{}, imgErr
		}
		argv, err = AppendImageInputArgs(d.cfg.Harness, argv, imgs)
		if err != nil {
			return port.RunOutput{}, err
		}
	}
	consultWritable, cwErr := archetype.NormalizeConsultWritablePaths(req.ConsultWritableRelPaths)
	if cwErr != nil {
		return port.RunOutput{}, cwErr
	}
	execDel := d
	if req.DisableSandbox && !d.cfg.DisableOSSandbox {
		cfgCopy := d.cfg
		cfgCopy.DisableOSSandbox = true
		execDel = NewCLIDelegate(cfgCopy)
	}
	needTreeHash := !req.DisableSandbox && (!req.SkipTreeHashWhenOSSandboxed || !execDel.OSSandboxEnforced())
	var beforeHash string
	if needTreeHash {
		beforeHash, err = hashDirectoryIncludingGit(req.Workdir, consultWritable...)
		if err != nil {
			return port.RunOutput{}, fmt.Errorf("pre-consult tree hash: %w", err)
		}
	}
	run := func(prompt string) (port.RunOutput, error) {
		return execDel.runProcessWithSession(ctx, req.RunID, req.SeatID, req.SessionID, req.Workdir, cwd, req.Zone, req.Endpoint, true, false, consultWritable, req.JSONSchema, argv, prompt, req.OnOutput, false, req.OnQuestion)
	}
	out, runErr := run(req.Prompt)
	if errors.Is(runErr, errHeadlessCommandDenied) && req.JSONSchema == "" && ctx.Err() == nil {
		out, runErr = run(req.Prompt + "\nThe command was denied and produced no evidence. Respond in text with the last known status or explain what you cannot verify.")
	}
	if needTreeHash {
		afterHash, hashErr := hashDirectoryIncludingGit(req.Workdir, consultWritable...)
		if hashErr != nil {
			return out, fmt.Errorf("post-consult tree hash: %w", hashErr)
		}
		if beforeHash != afterHash {
			return out, fmt.Errorf("%w: delegate %s modified %s", ErrConsultMutatedTree, d.cfg.Harness, req.Workdir)
		}
	}
	return out, runErr
}

// Execute runs a Cell-scoped task turn. When req.Zone == open, ProjectedSpec is mandatory (fail-closed).
func (d *CLIDelegate) Execute(ctx context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	if req.Zone == zone.Open && req.ProjectedSpec == nil {
		return port.RunOutput{}, ErrMissingOpenProjection
	}
	model := d.effectiveModel(req.Model)
	minutes := req.Task.Budget.MaxMinutes
	if req.ResidentSession && minutes > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(minutes)*time.Minute)
		defer cancel()
		minutes = 0 // per-turn deadline, independent of the native process lifetime
	}
	cwd, err := archetype.ResolveStartDir(req.CellPath, req.StartDir)
	if err != nil {
		return port.RunOutput{}, err
	}
	argv, err := BuildExecuteArgsWithModel(d.cfg.Harness, cwd, req.MaxCostUSD, minutes, model)
	if err != nil {
		return port.RunOutput{}, err
	}
	var allImages []string
	for _, img := range append(slices.Clone(req.Task.ImageInputs), req.ImagePaths...) {
		if c := strings.TrimSpace(img); c != "" && !slices.Contains(allImages, c) {
			allImages = append(allImages, c)
		}
	}
	if len(allImages) > 0 {
		imgs, imgErr := resolveWorkdirImageInputs(req.CellPath, allImages)
		if imgErr != nil {
			return port.RunOutput{}, imgErr
		}
		argv, err = AppendImageInputArgs(d.cfg.Harness, argv, imgs)
		if err != nil {
			return port.RunOutput{}, err
		}
	}
	var stdinPayload []byte
	if req.Zone == zone.Open {
		projCopy := *req.ProjectedSpec
		if strings.TrimSpace(req.RecallContext) != "" {
			projCopy.RecallContext = req.RecallContext
		}
		stdinPayload, err = json.Marshal(projCopy)
	} else if strings.TrimSpace(req.DirectPrompt) != "" {
		stdinPayload = []byte(req.DirectPrompt)
	} else {
		type secureExecuteEnvelope struct {
			pact.Task
			RecallContext string `json:"recall_context,omitempty"`
		}
		stdinPayload, err = json.Marshal(secureExecuteEnvelope{
			Task:          req.Task,
			RecallContext: strings.TrimSpace(req.RecallContext),
		})
	}
	if err != nil {
		return port.RunOutput{}, err
	}
	return d.runProcessWithSession(ctx, req.RunID, req.Task.Seat, req.Task.SessionID, req.CellPath, cwd, req.Zone, req.Endpoint, false, req.Task.AllowProtectedPaths, nil, "", argv, string(stdinPayload), req.OnOutput, req.ResidentSession, req.OnQuestion)
}

// Verify runs a read-only structured audit inside VerifyCellPath and parses the VerifyVerdict JSON.
func (d *CLIDelegate) Verify(ctx context.Context, req port.VerifyRequest) (port.RunOutput, error) {
	model := d.effectiveModel(req.Model)
	argv, err := BuildConsultArgsWithModel(d.cfg.Harness, req.VerifyCellPath, req.SchemaPath, model)
	if err != nil {
		return port.RunOutput{}, err
	}
	beforeHash, err := hashDirectoryIncludingGit(req.VerifyCellPath)
	if err != nil {
		return port.RunOutput{}, fmt.Errorf("pre-verify tree hash: %w", err)
	}
	out, runErr := d.runProcess(ctx, req.RunID, req.VerifyCellPath, req.Zone, req.Endpoint, true, false, req.SchemaPath, argv, req.Prompt, req.OnOutput)
	afterHash, hashErr := hashDirectoryIncludingGit(req.VerifyCellPath)
	if hashErr != nil {
		return out, fmt.Errorf("post-verify tree hash: %w", hashErr)
	}
	if beforeHash != afterHash {
		return out, fmt.Errorf("%w: verifier %s modified %s", ErrConsultMutatedTree, d.cfg.Harness, req.VerifyCellPath)
	}
	if runErr != nil {
		return out, runErr
	}
	var verdict port.VerifyVerdict
	if err := json.Unmarshal([]byte(strings.TrimSpace(out.Text)), &verdict); err != nil {
		return out, fmt.Errorf("parse verifier JSON verdict: %w", err)
	}
	out.Verdict = &verdict
	return out, nil
}

// SteerInFlight delivers a user directive into an already-running turn when the active harness
// officially supports mid-turn steering (e.g. Codex app-server `turn/steer`).
func (d *CLIDelegate) SteerInFlight(ctx context.Context, runID, directive string) error {
	d.mu.Lock()
	ap, ok := d.procs[runID]
	d.mu.Unlock()
	if !ok || ap == nil {
		return port.ErrInFlightSteerRejected
	}
	if ap.steer == nil {
		return port.ErrInFlightSteerUnsupported
	}
	return ap.steer(ctx, directive)
}

// Interrupt terminates the process group (-pgid) associated with runID via SIGTERM, escalating
// to SIGKILL if the process group does not exit within InterruptGrace, and bounding the post-SIGKILL
// wait so orphan grandchildren holding descriptors can never block callers indefinitely.
func (d *CLIDelegate) Interrupt(ctx context.Context, runID string) error {
	d.mu.Lock()
	ap, ok := d.procs[runID]
	d.mu.Unlock()
	if !ok {
		return fmt.Errorf("%w: %q", ErrRunNotFound, runID)
	}

	if ap.cancel != nil {
		ap.cancel()
		select {
		case <-ap.done:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(d.cfg.InterruptGrace + postSIGKILLWaitLimit):
			return ErrDelegateInterruptTimeout
		}
	}
	if err := syscall.Kill(-ap.pgid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}

	grace := d.cfg.InterruptGrace
	if grace <= 0 {
		grace = 2 * time.Second
	}
	timer := time.NewTimer(grace)
	defer timer.Stop()

	waitAfterKill := func() error {
		killTimer := time.NewTimer(postSIGKILLWaitLimit)
		defer killTimer.Stop()
		select {
		case <-ap.done:
			return nil
		case <-killTimer.C:
			return fmt.Errorf("%w: run %q (pgid %d)", ErrDelegateInterruptTimeout, runID, ap.pgid)
		case <-ctx.Done():
			return fmt.Errorf("%w: %v", ErrDelegateInterruptTimeout, ctx.Err())
		}
	}

	select {
	case <-ap.done:
		return nil
	case <-timer.C:
		_ = syscall.Kill(-ap.pgid, syscall.SIGKILL)
		return waitAfterKill()
	case <-ctx.Done():
		_ = syscall.Kill(-ap.pgid, syscall.SIGKILL)
		select {
		case <-ap.done:
			return nil
		case <-time.After(250 * time.Millisecond):
			return fmt.Errorf("%w: %v", ErrDelegateInterruptTimeout, ctx.Err())
		}
	}
}

func (d *CLIDelegate) effectiveModel(reqModel string) string {
	if strings.TrimSpace(reqModel) != "" {
		return strings.TrimSpace(reqModel)
	}
	return d.cfg.Model
}

func (d *CLIDelegate) resolveEffectiveEndpoint(effectiveZone zone.Zone, reqEP *zone.EndpointProfile) (zone.EndpointProfile, error) {
	if reqEP != nil {
		if err := zone.ValidateSeatBinding(effectiveZone, *reqEP); err != nil {
			return zone.EndpointProfile{}, err
		}
		return *reqEP, nil
	}
	if d.cfg.Endpoint.Name != "" || d.cfg.Endpoint.BaseURL != "" || len(d.cfg.Endpoint.AllowedDomains) > 0 || d.cfg.Endpoint.Zone != "" {
		if d.cfg.Endpoint.Zone != "" {
			if err := zone.ValidateSeatBinding(effectiveZone, d.cfg.Endpoint); err != nil {
				return zone.EndpointProfile{}, err
			}
		}
		return d.cfg.Endpoint, nil
	}
	// Only auto-pick a configured nerv.toml endpoint when strict airgapped/VPC network isolation is active;
	// otherwise an omitted endpoint (`endpoint_profile == ""`) uses the CLI harness's own native config and auth.
	if d.cfg.IsolateSecureNetwork && len(d.cfg.Endpoints) > 0 {
		preferred := "local-ollama"
		if effectiveZone == zone.Open {
			preferred = "public-cloud"
		}
		if ep, ok := d.cfg.Endpoints[preferred]; ok && zone.ValidateSeatBinding(effectiveZone, ep) == nil {
			return ep, nil
		}
		var names []string
		for name := range d.cfg.Endpoints {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			ep := d.cfg.Endpoints[name]
			if zone.ValidateSeatBinding(effectiveZone, ep) == nil {
				return ep, nil
			}
		}
		return zone.EndpointProfile{}, fmt.Errorf("no valid %s endpoint profile configured in nerv.toml", effectiveZone)
	}
	return d.cfg.Endpoint, nil
}

type persistedHarnessBinding struct {
	Harness         string `json:"harness"`
	NativeSessionID string `json:"native_session_id"`
	Cwd             string `json:"cwd,omitempty"`
	LastMode        string `json:"last_mode,omitempty"`
}

const executionModeTransitionNotice = "[NERV 실행 모드 전환] 이전 읽기 전용 상담이 종료되고 쓰기 가능한 작업트리 실행(execute) 모드로 전환되었습니다. 파일 수정·명령 실행·테스트 도구를 정상 호출해 작업을 완수하세요."

func sessionModeLabel(readOnly bool) string {
	if readOnly {
		return "consult"
	}
	return "execute"
}

func applyExecutionModeTransitionPrompt(prompt, prevMode string, resumed, readOnly bool) string {
	prev := strings.TrimSpace(prevMode)
	if !resumed || readOnly || (prev != "consult" && prev != "plan") {
		return prompt
	}
	if strings.Contains(prompt, "[NERV 실행 모드 전환]") {
		return prompt
	}
	if strings.TrimSpace(prompt) == "" {
		return executionModeTransitionNotice
	}
	return executionModeTransitionNotice + "\n\n" + prompt
}

func safeSessionPathSegment(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range trimmed {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	clean := strings.Trim(b.String(), ".")
	if clean == "" || len(clean) > 96 {
		sum := sha256.Sum256([]byte(trimmed))
		return hex.EncodeToString(sum[:12])
	}
	return clean
}

func (d *CLIDelegate) resolvePersistentSessionHome(effectiveZone zone.Zone, seatID, sessionID string) string {
	stateRoot := strings.TrimSpace(d.cfg.StateRoot)
	if stateRoot == "" || !effectiveZone.Valid() {
		return ""
	}
	sSeat := safeSessionPathSegment(seatID)
	sSess := safeSessionPathSegment(sessionID)
	sHarn := safeSessionPathSegment(d.cfg.Harness)
	if sSeat == "" || sSess == "" || sHarn == "" {
		return ""
	}
	absState := evalOrAbs(stateRoot)
	if absState == "" {
		return ""
	}
	dir := filepath.Join(absState, "session-homes", string(effectiveZone), sHarn+"-"+sSeat, sSess)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ""
	}
	return dir
}

func readPersistedNativeSessionID(sessionHome, harness string) string {
	b, _ := loadNativeSessionBinding(sessionHome, harness)
	return b.NativeSessionID
}

func loadNativeSessionBinding(sessionHome, harness string) (persistedHarnessBinding, error) {
	if sessionHome == "" {
		return persistedHarnessBinding{}, nil
	}
	raw, err := os.ReadFile(filepath.Join(sessionHome, ".nerv-session-binding.json"))
	if errors.Is(err, os.ErrNotExist) {
		return persistedHarnessBinding{}, nil
	}
	if err != nil {
		return persistedHarnessBinding{}, err
	}
	var binding persistedHarnessBinding
	if err := json.Unmarshal(raw, &binding); err != nil {
		return persistedHarnessBinding{}, err
	}
	binding.NativeSessionID = strings.TrimSpace(binding.NativeSessionID)
	binding.Cwd = strings.TrimSpace(binding.Cwd)
	if binding.Harness != harness || binding.NativeSessionID == "" {
		return persistedHarnessBinding{}, fmt.Errorf("invalid stored session binding for %s", harness)
	}
	return binding, nil
}

func writePersistedNativeSessionID(sessionHome, harness, nativeID, cwd string) {
	if sessionHome == "" || strings.TrimSpace(nativeID) == "" {
		return
	}
	var lastMode string
	if prev, err := loadNativeSessionBinding(sessionHome, harness); err == nil {
		lastMode = strings.TrimSpace(prev.LastMode)
	}
	raw, err := json.Marshal(persistedHarnessBinding{
		Harness:         harness,
		NativeSessionID: strings.TrimSpace(nativeID),
		Cwd:             evalOrAbs(cwd),
		LastMode:        lastMode,
	})
	if err != nil {
		return
	}
	p := filepath.Join(sessionHome, ".nerv-session-binding.json")
	writeSessionMetadata(p, raw)
}

func updatePersistedSessionMode(sessionHome, harness string, readOnly bool) {
	if sessionHome == "" || strings.TrimSpace(harness) == "" {
		return
	}
	prev, err := loadNativeSessionBinding(sessionHome, harness)
	if err != nil || prev.NativeSessionID == "" {
		return
	}
	mode := sessionModeLabel(readOnly)
	if prev.LastMode == mode {
		return
	}
	prev.LastMode = mode
	raw, err := json.Marshal(prev)
	if err != nil {
		return
	}
	p := filepath.Join(sessionHome, ".nerv-session-binding.json")
	writeSessionMetadata(p, raw)
}

func writeSessionMetadata(path string, data []byte) {
	f, err := os.CreateTemp(filepath.Dir(path), ".nerv-meta-*")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil && closeErr == nil {
		_ = os.Rename(f.Name(), path)
	}
}

func scrubEphemeralSessionSecrets(sessionHome string, keepLearning bool) {
	if sessionHome == "" {
		return
	}
	_ = os.RemoveAll(filepath.Join(sessionHome, "Library", "Keychains"))
	_ = os.Remove(filepath.Join(sessionHome, ".gemini", "antigravity-unified-session"))
	_ = os.Remove(filepath.Join(sessionHome, ".gemini", "antigravity-cli", "antigravity-oauth-token"))
	_ = os.Remove(filepath.Join(sessionHome, ".codex", "config.toml"))
	_ = os.Remove(filepath.Join(sessionHome, ".codex", "auth.json"))
	_ = os.Remove(filepath.Join(sessionHome, ".claude.json"))
	_ = os.Remove(filepath.Join(sessionHome, ".claude", "settings.json"))
	_ = os.Remove(filepath.Join(sessionHome, ".claude", ".credentials.json"))
	_ = os.Remove(filepath.Join(sessionHome, ".local", "share", "opencode", "auth.json"))
	scrubPluginStores(sessionHome, keepLearning)
	_ = os.Remove(filepath.Join(sessionHome, ".magi-cfg", "config.toml"))
}

func stripPersistentSessionInhibitors(harness string, argv []string) []string {
	switch harness {
	case "codex":
		if !slices.Contains(argv, "--ephemeral") {
			return argv
		}
		out := make([]string, 0, len(argv))
		for _, a := range argv {
			if a != "--ephemeral" {
				out = append(out, a)
			}
		}
		return out
	case "opencode":
		if !slices.Contains(argv, "--archived") {
			return argv
		}
		out := make([]string, 0, len(argv))
		for _, a := range argv {
			if a != "--archived" {
				out = append(out, a)
			}
		}
		return out
	default:
		return argv
	}
}

func (d *CLIDelegate) runProcessWithSession(
	ctx context.Context,
	runID, seatID, sessionID, workdir, cwd string,
	reqZone zone.Zone,
	reqEP *zone.EndpointProfile,
	readOnly bool,
	allowProtectedWrites bool,
	consultWritableRelPaths []string,
	schemaFile string,
	argv []string,
	stdinText string,
	onOutput func(string),
	residentWrite bool, onQuestion port.NativeQuestionHandler,
) (port.RunOutput, error) {
	effectiveZone := d.cfg.Zone
	if effectiveZone == "" {
		effectiveZone = reqZone
	}
	var sessionHome string
	if strings.TrimSpace(schemaFile) == "" && strings.TrimSpace(seatID) != "" && strings.TrimSpace(sessionID) != "" {
		sessionHome = d.resolvePersistentSessionHome(effectiveZone, seatID, sessionID)
		if sessionHome == "" && d.cfg.StateRoot != "" {
			return port.RunOutput{}, fmt.Errorf("cannot open session workspace for seat %q session %q", seatID, sessionID)
		}
	}
	if sessionHome == "" {
		return d.runProcessInternal(ctx, runID, "", workdir, cwd, reqZone, reqEP, readOnly, allowProtectedWrites, consultWritableRelPaths, schemaFile, argv, stdinText, onOutput)
	}
	baseArgv := stripPersistentSessionInhibitors(d.cfg.Harness, argv)
	resumed := false
	tryArgv := baseArgv
	prevNative, bindingErr := peekNativeSessionIDForCwd(sessionHome, d.cfg.Harness, cwd)
	if bindingErr != nil {
		return port.RunOutput{}, fmt.Errorf("load session %q: %w", sessionID, bindingErr)
	}
	if prevNative != "" {
		var ok bool
		tryArgv, ok = InjectNativeResumeArg(d.cfg.Harness, baseArgv, prevNative)
		if !ok {
			return port.RunOutput{}, fmt.Errorf("cannot resume bound %s session %q", d.cfg.Harness, sessionID)
		}
		resumed = true
		if prevBinding, bErr := loadNativeSessionBinding(sessionHome, d.cfg.Harness); bErr == nil {
			stdinText = applyExecutionModeTransitionPrompt(stdinText, prevBinding.LastMode, resumed, readOnly)
		}
	}
	writeSession := !readOnly && residentWrite
	if d.cfg.WorkerContext != nil && (readOnly || writeSession) && schemaFile == "" {
		if binary, e := exec.LookPath(d.binaryName()); e == nil && d.isNativeHarnessBinary(binary) {
			ep, e := d.resolveEffectiveEndpoint(effectiveZone, reqEP)
			if e != nil {
				return port.RunOutput{}, e
			}
			workerArgs := tryArgv
			turn := residentTurn{id: runID, prompt: stdinText, output: onOutput, question: onQuestion}
			sessionArgs := baseArgv
			switch d.cfg.Harness {
			case "codex", "opencode", "agy":
				sessionArgs = nil
				for i := 0; i < len(baseArgv); i++ {
					if (baseArgv[i] == "--file" || baseArgv[i] == "--image") && i+1 < len(baseArgv) {
						i++
						turn.images = append(turn.images, baseArgv[i])
						continue
					}
					sessionArgs = append(sessionArgs, baseArgv[i])
				}
				workerArgs = sessionArgs
			}
			rotateOAuth := (d.cfg.Harness == "agy" && (ep.Name == "" && ep.BaseURL == "" || isAntigravityOAuthEndpoint(ep))) ||
				(d.cfg.Harness == "magi" && MagiUsesAntigravityProvider(baseArgv))
			instDigest := stagedSessionInstructionsDigest(sessionHome, d.cfg.Harness)
			signature, e := json.Marshal([]any{sessionHome, workdir, cwd, ep, readOnly, allowProtectedWrites, consultWritableRelPaths, sessionArgs, os.Getenv(ep.AuthEnv), d.effectiveDeniedReadPaths(workdir, effectiveZone), instDigest})
			if e != nil {
				return port.RunOutput{}, e
			}
			out, rErr := d.consultResident(ctx, filepath.Dir(sessionHome), sha256.Sum256(signature), turn, rotateOAuth, func(w *consultWorker) error {
				w.writeSession = writeSession
				if d.cfg.WorkerChanged != nil {
					w.setRunning = func(running bool) { d.cfg.WorkerChanged(effectiveZone, seatID, sessionID, running) }
				}
				if d.cfg.WorkerStateChanged != nil || d.cfg.WorkerDirectoryChanged != nil {
					w.setState = func(state string) {
						if d.cfg.WorkerStateChanged != nil {
							d.cfg.WorkerStateChanged(effectiveZone, seatID, sessionID, state)
						}
						if d.cfg.WorkerDirectoryChanged != nil {
							d.cfg.WorkerDirectoryChanged(effectiveZone, seatID, sessionID, state, cwd)
						}
					}
					w.setState("booting")
					defer w.setState("stopped")
				}
				_, err := d.runProcessInternal(w.ctx, "", sessionHome, workdir, cwd, reqZone, reqEP, readOnly, allowProtectedWrites, consultWritableRelPaths, "", workerArgs, "", nil, w)
				return err
			})
			if rErr == nil {
				updatePersistedSessionMode(sessionHome, d.cfg.Harness, readOnly)
			}
			return out, rErr
		}
	}
	d.mu.Lock()
	w := d.workers[filepath.Dir(sessionHome)]
	d.mu.Unlock()
	if w != nil {
		select {
		case w.retire <- struct{}{}:
		case <-w.done:
		case <-ctx.Done():
			return port.RunOutput{}, ctx.Err()
		}
		select {
		case <-w.done:
		case <-ctx.Done():
			return port.RunOutput{}, ctx.Err()
		}
	}
	// Cache this exact binary's rejected option across short-lived CLI invocations.
	var fingerprint string
	marker := filepath.Join(sessionHome, ".nerv-magi-resume-unsupported")
	if resumed && d.cfg.Harness == "magi" {
		if path, e := exec.LookPath(d.binaryName()); e == nil {
			if info, e := os.Stat(path); e == nil {
				fingerprint = fmt.Sprintf("%s/%d/%d", path, info.Size(), info.ModTime().UnixNano())
			}
		}
		if saved, e := os.ReadFile(marker); e == nil && fingerprint != "" && string(saved) == fingerprint {
			return port.RunOutput{}, port.ErrNativeResumeUnsupported
		}
	}
	out, err := d.runProcessInternal(ctx, runID, sessionHome, workdir, cwd, reqZone, reqEP, readOnly, allowProtectedWrites, consultWritableRelPaths, schemaFile, tryArgv, stdinText, onOutput)
	if errors.Is(err, port.ErrNativeResumeUnsupported) && fingerprint != "" {
		writeSessionMetadata(marker, []byte(fingerprint))
	}
	if err == nil {
		updatePersistedSessionMode(sessionHome, d.cfg.Harness, readOnly)
	}
	return out, err
}

func (d *CLIDelegate) runProcess(
	ctx context.Context,
	runID, workdir string,
	reqZone zone.Zone,
	reqEP *zone.EndpointProfile,
	readOnly bool,
	allowProtectedWrites bool,
	schemaFile string,
	argv []string,
	stdinText string,
	onOutput func(string),
) (port.RunOutput, error) {
	return d.runProcessInternal(ctx, runID, "", workdir, workdir, reqZone, reqEP, readOnly, allowProtectedWrites, nil, schemaFile, argv, stdinText, onOutput)
}

func (d *CLIDelegate) runProcessInternal(
	ctx context.Context,
	runID, persistentHome, workdir, cwd string,
	reqZone zone.Zone,
	reqEP *zone.EndpointProfile,
	readOnly bool,
	allowProtectedWrites bool,
	consultWritableRelPaths []string,
	schemaFile string,
	argv []string,
	stdinText string,
	onOutput func(string),
	resident ...*consultWorker,
) (port.RunOutput, error) {
	if err := AssertSafeArgs(argv); err != nil {
		return port.RunOutput{}, err
	}
	binPath, err := exec.LookPath(d.binaryName())
	if err != nil {
		return port.RunOutput{}, err
	}

	effectiveZone := d.cfg.Zone
	if effectiveZone == "" {
		effectiveZone = reqZone
	}
	effectiveEP, err := d.resolveEffectiveEndpoint(effectiveZone, reqEP)
	if err != nil {
		return port.RunOutput{}, err
	}

	// SECURITY INVARIANT (Fail-Closed): open-zone delegates may NEVER execute with Workdir inside ANY git
	// repository or configured RepoRoot/ExtraRepoRoots (preventing Workdir="." from re-exposing internal code!).
	if effectiveZone == zone.Open {
		if err := d.validateOpenWorkdir(workdir); err != nil {
			return port.RunOutput{}, err
		}
	}

	// Create isolated disposable HOME and TMPDIR per run so CLI state/temp writes never touch host ~,
	// global /tmp, sibling runs, or read-only Consult/Verify schemas!
	rtRoot, err := NervRuntimeTempRoot()
	if err != nil {
		return port.RunOutput{}, err
	}
	var sandboxHome string
	if strings.TrimSpace(persistentHome) != "" {
		sandboxHome = persistentHome
		lock, lockErr := os.OpenFile(filepath.Join(sandboxHome, ".nerv-worker.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
		if lockErr != nil {
			return port.RunOutput{}, lockErr
		}
		defer lock.Close()
		if lockErr = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); lockErr != nil {
			return port.RunOutput{}, fmt.Errorf("session is in use: %w", lockErr)
		}
		// Re-sync after acquiring the exclusive session lock so any final flush from a
		// retiring resident worker in a different cwd is reflected before launch.
		if _, prepErr := prepareSessionHomeForCwd(sandboxHome, d.cfg.Harness, cwd); prepErr != nil {
			return port.RunOutput{}, fmt.Errorf("prepare %s session home: %w", d.cfg.Harness, prepErr)
		}
		keepLearning := d.cfg.Harness == "magi" && workspaceSessionName.MatchString(filepath.Base(persistentHome))
		releaseHomeLease := acquireSandboxHomeLease(sandboxHome)
		defer releaseHomeLease(func() {
			scrubEphemeralSessionSecrets(sandboxHome, keepLearning)
		})
		// A crashed worker may have left provider state in the session home.
		if keepLearning {
			scrubPluginStores(sandboxHome, true)
		}
	} else {
		sandboxHome, err = os.MkdirTemp(rtRoot, "home-*")
		if err != nil {
			return port.RunOutput{}, err
		}
		defer os.RemoveAll(sandboxHome)
	}

	var sandboxTmp string
	if len(resident) > 0 && d.cfg.Harness == "magi" {
		sandboxTmp, err = makeMagiRuntimeDir()
	} else {
		sandboxTmp, err = os.MkdirTemp(rtRoot, "nw-*")
	}
	if err != nil {
		return port.RunOutput{}, err
	}
	defer os.RemoveAll(sandboxTmp)

	if effectiveZone == zone.Open && len(effectiveEP.AllowedDomains) > 0 && strings.TrimSpace(effectiveEP.BaseURL) != "" {
		if err := ValidateOpenEgressTarget(effectiveEP.BaseURL, effectiveEP.AllowedDomains); err != nil {
			return port.RunOutput{}, err
		}
	}

	// Front ALL secure-zone endpoints AND EVERY open-zone endpoint declaring `allowed_domains` (even when
	// `base_url` is omitted so the CLI uses its default endpoint!) with a local proxy so Seatbelt and Linux
	// `bwrap --unshare-net` enforce egress domain allowlists at the OS kernel level!
	var proxy EgressProxyHandle
	proxy.Close = func() {}
	allowedLocalURL := effectiveEP.BaseURL
	enforceOpenProxy := effectiveZone == zone.Open && len(effectiveEP.AllowedDomains) > 0
	bridgeOpenEndpoint := runtime.GOOS == "linux" && !d.cfg.DisableOSSandbox && effectiveZone == zone.Open && isLoopbackHost(allowedLocalURL)
	nativeHarnessBin := d.isNativeHarnessBinary(binPath)
	effectiveDenied := d.effectiveDeniedReadPaths(workdir, effectiveZone)
	if enforceOpenProxy {
		proxy, err = StartOpenDomainAllowlistProxy(effectiveEP)
		if err != nil {
			return port.RunOutput{}, err
		}
		allowedLocalURL = proxy.LocalTCPURL
	} else if bridgeOpenEndpoint || (effectiveZone == zone.Secure && strings.TrimSpace(effectiveEP.BaseURL) != "") {
		proxy, err = StartEndpointEgressProxyWithPolicy(effectiveEP, ProxySandboxPolicy{
			EnforceOSSandbox: !d.cfg.DisableOSSandbox,
			Zone:             effectiveZone,
			StateRoot:        d.cfg.StateRoot,
			RepoRoot:         d.cfg.RepoRoot,
			ExtraRepoRoots:   d.cfg.ExtraRepoRoots,
			DeniedReadPaths:  effectiveDenied,
		})
		if err != nil {
			return port.RunOutput{}, err
		}
		allowedLocalURL = proxy.LocalTCPURL
	}
	defer proxy.Close()

	var allowedReadFiles []string
	var allowedReadSubpaths []string
	var extraRedactSecret string
	if readOnly && strings.TrimSpace(schemaFile) != "" {
		allowedReadFiles = append(allowedReadFiles, schemaFile)
	}
	// If BinaryOverride lives inside os.TempDir() (e.g. unit test helper scripts), explicitly allow reading that binary!
	if strings.TrimSpace(d.cfg.BinaryOverride) != "" {
		allowedReadFiles = append(allowedReadFiles, binPath)
	}

	execBin := binPath
	execArgv := argv
	nativeHarnessAuth := effectiveZone == zone.Secure &&
		strings.TrimSpace(effectiveEP.Name) == "" &&
		strings.TrimSpace(effectiveEP.BaseURL) == "" &&
		len(effectiveEP.AllowedDomains) == 0 &&
		!d.cfg.IsolateSecureNetwork
	allowHostKeychainRead := false
	childEnv := BuildSanitizedEnv(os.Environ(), sandboxHome, sandboxTmp, effectiveZone, effectiveEP, allowedLocalURL, proxy.ProxyToken, d.cfg.PassEnvPrefixes)
	if nativeHarnessBin {
		if nativeHarnessAuth {
			credSyncState := newNativeCredentialSyncState()
			allowHostKeychainRead = syncNativeHarnessCredentials(d.cfg.Harness, sandboxHome, credSyncState, true)
			if len(resident) > 0 && resident[0] != nil {
				harnessName := d.cfg.Harness
				sbHome := sandboxHome
				resident[0].syncCreds = func(force bool) {
					_ = syncNativeHarnessCredentials(harnessName, sbHome, credSyncState, force)
				}
			}
		}
		switch d.cfg.Harness {
		case "codex":
			codexEndpointURL := allowedLocalURL
			if proxy.ProxyToken == "" && strings.TrimSpace(effectiveEP.BaseURL) == "" {
				// Open-zone forward proxy with allowed_domains only (empty base_url): keep baseURL empty so Codex
				// uses its default provider URL over HTTP_PROXY/HTTPS_PROXY instead of targeting the forward proxy itself!
				codexEndpointURL = ""
			}
			execArgv, childEnv, err = PrepareCodexRuntime(sandboxHome, workdir, effectiveZone, !d.cfg.DisableOSSandbox, codexEndpointURL, proxy.ProxyToken, effectiveEP.AuthEnv, execArgv, childEnv)
			if err != nil {
				return port.RunOutput{}, err
			}
		case "agy":
			agyEP := effectiveEP
			if nativeHarnessAuth {
				agyEP = zone.EndpointProfile{
					Name:              "native-gemini-oauth",
					Zone:              zone.Secure,
					BaseURL:           "https://daily-cloudcode-pa.googleapis.com",
					AuthMode:          zone.AuthModeGeminiOAuth,
					ApprovedForSecure: true,
				}
				adjArgv, adjEnv, remStdin, redactSec, aErr := PrepareAgyRuntimeForEndpoint(ctx, sandboxHome, effectiveZone, agyEP, !d.cfg.DisableOSSandbox, stdinText, execArgv, childEnv)
				if aErr == nil {
					execArgv, childEnv, stdinText, extraRedactSecret = adjArgv, adjEnv, remStdin, redactSec
				} else {
					execArgv, stdinText, _ = PrepareAgyRuntime(sandboxHome, effectiveZone, !d.cfg.DisableOSSandbox, stdinText, execArgv)
				}
			} else {
				execArgv, childEnv, stdinText, extraRedactSecret, err = PrepareAgyRuntimeForEndpoint(ctx, sandboxHome, effectiveZone, effectiveEP, !d.cfg.DisableOSSandbox, stdinText, execArgv, childEnv)
				if err != nil {
					return port.RunOutput{}, err
				}
			}
		case "magi":
			magiEndpointURL := allowedLocalURL
			if proxy.ProxyToken == "" && strings.TrimSpace(effectiveEP.BaseURL) == "" {
				magiEndpointURL = ""
			}
			usesAgyPlugin := nativeHarnessAuth && MagiUsesAntigravityProvider(execArgv)
			execArgv, childEnv, allowedReadSubpaths, err = PrepareMagiRuntimeForMode(sandboxHome, effectiveZone, effectiveEP, !d.cfg.DisableOSSandbox, nativeHarnessAuth, readOnly, magiEndpointURL, proxy.ProxyToken, execArgv, childEnv)
			if err != nil {
				return port.RunOutput{}, err
			}
			if persistentHome != "" && workspaceSessionName.MatchString(filepath.Base(persistentHome)) {
				childEnv = append(childEnv, "MAGI_READER_STATS=1")
			}
			if usesAgyPlugin {
				childEnv, extraRedactSecret, err = StageMagiAntigravityWrapper(ctx, sandboxHome, readOnly, !d.cfg.DisableOSSandbox, childEnv)
				if err != nil {
					return port.RunOutput{}, err
				}
				if len(resident) > 0 && resident[0] != nil {
					sbHome := sandboxHome
					ro := readOnly
					var oauthMu sync.Mutex
					lastRefreshed := time.Now()
					resident[0].refreshOAuth = func(rctx context.Context) {
						oauthMu.Lock()
						due := time.Since(lastRefreshed) >= magiAntigravityOAuthRefreshInterval
						oauthMu.Unlock()
						if !due {
							return
						}
						if _, rErr := refreshMagiAntigravityOAuthFunc(rctx, sbHome, ro); rErr == nil {
							oauthMu.Lock()
							lastRefreshed = time.Now()
							oauthMu.Unlock()
						}
					}
				}
			}
		}
	}
	if d.cfg.Harness == "opencode" {
		openCodeEndpointURL := allowedLocalURL
		if proxy.ProxyToken == "" && strings.TrimSpace(effectiveEP.BaseURL) == "" {
			// Pure HTTP_PROXY/HTTPS_PROXY open allowlist without a custom base_url: keep baseURL empty so
			// OpenCode talks to its native provider URL over HTTPS_PROXY using effectiveEP.AuthEnv!
			openCodeEndpointURL = ""
		}
		if strings.TrimSpace(effectiveEP.FallbackModel) != "" && !hasFlagArg(execArgv, "--model", "-m") {
			execArgv = append(execArgv, "--model", strings.TrimSpace(effectiveEP.FallbackModel))
		}
		if inlineCfg, adjusted := BuildOpenCodeInlineConfig(openCodeEndpointURL, proxy.ProxyToken, effectiveEP, execArgv); inlineCfg != "" {
			childEnv = append(childEnv, "OPENCODE_CONFIG_CONTENT="+inlineCfg)
			execArgv = adjusted
		}
	}

	sbSpec := SandboxSpec{
		Workdir:                 workdir,
		SandboxHome:             sandboxHome,
		SandboxTmp:              sandboxTmp,
		AllowedReadFiles:        allowedReadFiles,
		AllowedReadSubpaths:     allowedReadSubpaths,
		ReadOnlyWorkdir:         readOnly,
		ConsultWritableRelPaths: consultWritableRelPaths,
		AllowProtectedWrites:    allowProtectedWrites,
		Zone:                  effectiveZone,
		AllowedLocalURL:       allowedLocalURL,
		ProxyUnixSocket:       proxy.UnixSocket,
		EnforceOpenProxy:      enforceOpenProxy,
		IsolateSecureNetwork:  d.cfg.IsolateSecureNetwork,
		AllowHostLoopback:     nativeHarnessAuth,
		AllowHostKeychainRead: allowHostKeychainRead,
		DeniedReadPaths:       effectiveDenied,
	}
	var peers *peerMCP
	if len(resident) > 0 && nativeHarnessBin {
		peers = &resident[0].peers
	} else if port.CasePeerTools(ctx) != nil && nativeHarnessBin {
		peers = &peerMCP{}
	}
	if peers != nil {
		stop, e := peers.start(ctx)
		if e != nil {
			return port.RunOutput{}, e
		}
		defer stop()
		if len(resident) == 0 {
			unbind := peers.server.Bind(ctx)
			defer unbind()
		}
		sbSpec.AllowedReadFiles = append(sbSpec.AllowedReadFiles, peers.command, peers.socket)
		sbSpec.PeerSocket = peers.socket
		execArgv, childEnv, err = peers.configure(d.cfg.Harness, sandboxHome, execArgv, childEnv)
		if err != nil {
			return port.RunOutput{}, err
		}
	}
	var openCodePW string
	var socketDir string
	if len(resident) > 0 {
		switch d.cfg.Harness {
		case "agy", "codex", "opencode":
			resident[0].nativeArgs = slices.Clone(execArgv)
			if d.cfg.Harness == "codex" {
				execArgv = []string{"app-server", "--listen", "stdio://"}
			} else if d.cfg.Harness == "agy" || runtime.GOOS != "darwin" || d.cfg.DisableOSSandbox {
				execArgv = []string{"acp"}
				if d.cfg.Harness == "agy" && hasFlagArg(resident[0].nativeArgs, "--sandbox") {
					execArgv = append(execArgv, "--sandbox")
				}
			}
		default:
			execArgv = residentArgs(d.cfg.Harness, execArgv)
		}
		if d.cfg.Harness == "magi" {
			// Magi locks the directory containing its executable even with automatic
			// updates disabled. Give the daemon a private install, never write access to the host install.
			original, openErr := os.Open(binPath)
			if openErr != nil {
				return port.RunOutput{}, openErr
			}
			privateBin := filepath.Join(sandboxTmp, "magi")
			dst, copyErr := os.OpenFile(privateBin, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
			if copyErr == nil {
				_, copyErr = io.Copy(dst, original)
				copyErr = errors.Join(copyErr, dst.Close())
			}
			original.Close()
			if copyErr != nil {
				return port.RunOutput{}, copyErr
			}
			binPath = privateBin
			socketDir = sandboxTmp
			childEnv = append(childEnv, "MAGI_SOCKET_DIR="+socketDir)
		}
	}
	var clientArgs []string
	if !d.cfg.DisableOSSandbox {
		if d.cfg.Harness == "opencode" && nativeHarnessBin && runtime.GOOS == "darwin" {
			srvURL, extraPort, pw, stopSrv, exited, sErr := startSandboxedOpenCodeServer(ctx, binPath, cwd, childEnv, sbSpec, d.cfg.InterruptGrace)
			if sErr != nil {
				return port.RunOutput{}, sErr
			}
			defer stopSrv()
			if len(resident) > 0 {
				resident[0].serverExited = exited
			}
			openCodePW = pw
			sbSpec.ExtraAllowedLocalPort = extraPort
			execArgv = rewriteOpenCodeServerArgs(execArgv, srvURL)
			clientArgs = execArgv
			childEnv = append(childEnv, "OPENCODE_SERVER_PASSWORD="+pw, "OPENCODE_PASSWORD="+pw)
		}
		execBin, execArgv, err = WrapWithOSSandbox(binPath, execArgv, sbSpec)
		if err != nil {
			return port.RunOutput{}, err
		}
	}

	var redactSecrets []string
	if peers != nil {
		redactSecrets = append(redactSecrets, peers.token)
	}
	if proxy.ProxyToken != "" {
		redactSecrets = append(redactSecrets, proxy.ProxyToken)
	}
	if openCodePW != "" {
		redactSecrets = append(redactSecrets, openCodePW)
	}
	if extraRedactSecret != "" {
		redactSecrets = append(redactSecrets, extraRedactSecret)
	}
	if authKey := strings.TrimSpace(effectiveEP.AuthEnv); authKey != "" {
		if v := strings.TrimSpace(os.Getenv(authKey)); v != "" {
			redactSecrets = append(redactSecrets, v)
		}
	}

	start := time.Now()
	cmd := exec.Command(execBin, execArgv...)
	cmd.Dir = cwd
	cmd.Env = childEnv
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = defaultProcessWaitDelay
	if len(resident) > 0 {
		w := resident[0]
		if w.serverExited != nil {
			return port.RunOutput{}, d.serveOpenCodeTurns(w, persistentHome, binPath, cwd, sbSpec, clientArgs, childEnv, redactSecrets)
		}
		return port.RunOutput{}, d.serveResident(resident[0], cmd, socketDir, persistentHome, redactSecrets)
	}
	if stdinText != "" {
		cmd.Stdin = strings.NewReader(stdinText)
	}
	stdout := &cappedBuffer{limit: maxDelegateCaptureBytes}
	stderr := &cappedBuffer{limit: maxDelegateCaptureBytes}
	tap := newStreamTapWriter(stdout, redactSecrets, onOutput).withLiveUsage(d.cfg.Harness, func(tokens int, cache *port.CacheUsage) {
		port.ReportLiveUsage(ctx, tokens, cache)
	})
	cmd.Stdout = tap
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		return port.RunOutput{}, err
	}

	ap := &activeProc{
		pgid: cmd.Process.Pid,
		done: make(chan struct{}),
	}
	if runID != "" {
		d.mu.Lock()
		d.procs[runID] = ap
		d.mu.Unlock()
	}

	stopWatch := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = syscall.Kill(-ap.pgid, syscall.SIGTERM)
			select {
			case <-ap.done:
			case <-time.After(d.cfg.InterruptGrace):
				_ = syscall.Kill(-ap.pgid, syscall.SIGKILL)
			}
		case <-stopWatch:
		}
	}()

	waitErr := cmd.Wait()
	tap.flush()
	close(stopWatch)
	close(ap.done)
	if runID != "" {
		d.mu.Lock()
		delete(d.procs, runID)
		d.mu.Unlock()
	}

	dur := time.Since(start).Milliseconds()
	outText, outTokens := NormalizeHarnessOutput(d.cfg.Harness, stdout.String(), strings.TrimSpace(schemaFile) != "")
	outText = zone.RedactSecrets(outText, redactSecrets...)
	out := port.RunOutput{
		Text:           outText,
		ModelFamily:    d.ModelFamily(),
		TokensUsed:     outTokens,
		CacheUsage:     readCacheUsage(d.cfg.Harness, stdout.String()),
		DurationMS:     dur,
		NeedsUserInput: DetectHarnessUserInputRequest(stdout.String()),
		QuestionText:   zone.RedactSecrets(harnessQuestionText(stdout.String()), redactSecrets...),
	}
	if waitErr != nil {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		if d.cfg.Harness == "magi" && slices.Contains(execArgv, "-session") &&
			strings.HasPrefix(strings.TrimSpace(stderr.String()), "flag provided but not defined: -session\n") {
			return out, port.ErrNativeResumeUnsupported
		}
		errMsg := zone.RedactSecrets(strings.TrimSpace(stderr.String()), redactSecrets...)
		stdoutErr := zone.RedactSecrets(strings.TrimSpace(ExtractHarnessErrorMessage(d.cfg.Harness, stdout.String())), redactSecrets...)
		if errMsg == "" || errMsg == "Reading prompt from stdin..." {
			if stdoutErr != "" {
				errMsg = stdoutErr
			}
		} else if stdoutErr != "" && !strings.Contains(errMsg, stdoutErr) {
			errMsg = errMsg + " | " + stdoutErr
		}
		if errMsg != "" {
			return out, fmt.Errorf("%s exited with error: %w (%s)", d.cfg.Harness, waitErr, errMsg)
		}
		return out, fmt.Errorf("%s exited with error: %w", d.cfg.Harness, waitErr)
	}
	if strings.TrimSpace(out.Text) == "" {
		if errMsg := zone.RedactSecrets(strings.TrimSpace(ExtractHarnessErrorMessage(d.cfg.Harness, stdout.String())), redactSecrets...); errMsg != "" {
			if d.cfg.Harness == "agy" && errMsg == errHeadlessCommandDenied.Error() {
				return out, fmt.Errorf("%s reported error: %w", d.cfg.Harness, errHeadlessCommandDenied)
			}
			return out, fmt.Errorf("%s reported error: %s", d.cfg.Harness, errMsg)
		}
	}
	if strings.TrimSpace(persistentHome) != "" {
		if nativeID := ExtractNativeSessionID(d.cfg.Harness, stdout.String()); nativeID != "" {
			writePersistedNativeSessionID(persistentHome, d.cfg.Harness, nativeID, cwd)
		}
	}
	return out, nil
}

func firstNonEmptyLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

type cappedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	origLen := len(p)
	if c.limit <= 0 {
		return origLen, nil
	}
	rem := c.limit - c.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			p = p[:rem]
		}
		_, _ = c.buf.Write(p)
	}
	return origLen, nil
}

func (c *cappedBuffer) String() string {
	return c.buf.String()
}

type streamTapWriter struct {
	buf           io.Writer
	redactSecrets []string
	onOutput      func(string)
	usageTracker  *liveUsageTracker
	onUsage       func(int, *port.CacheUsage)
	lineBuf       string
}

func newStreamTapWriter(buf io.Writer, redactSecrets []string, onOutput func(string)) *streamTapWriter {
	var cleaned []string
	for _, s := range redactSecrets {
		if t := strings.TrimSpace(s); t != "" {
			cleaned = append(cleaned, t)
		}
	}
	return &streamTapWriter{
		buf:           buf,
		redactSecrets: cleaned,
		onOutput:      onOutput,
	}
}

func (w *streamTapWriter) withLiveUsage(harness string, onUsage func(int, *port.CacheUsage)) *streamTapWriter {
	if onUsage != nil {
		w.usageTracker = newLiveUsageTracker(harness)
		w.onUsage = onUsage
	}
	return w
}

func (w *streamTapWriter) Write(p []byte) (int, error) {
	n, err := w.buf.Write(p)
	if (w.onOutput == nil && w.onUsage == nil) || len(p) == 0 {
		return n, err
	}
	w.lineBuf += string(p)
	for {
		idx := strings.IndexByte(w.lineBuf, '\n')
		if idx < 0 {
			break
		}
		rawLine := w.lineBuf[:idx]
		w.lineBuf = w.lineBuf[idx+1:]
		w.emitLine(rawLine, true)
	}
	if w.onOutput != nil {
		trimmed := strings.TrimSpace(w.lineBuf)
		if len(w.lineBuf) > maxStreamLineBytes {
			// Hard upper bound even for lines starting with `{` so malformed/huge single-line JSON never grows unboundedly.
			emitNow, holdTail := zone.SplitSafeRedactionWindow(w.lineBuf, streamChunkHoldBytes)
			w.emitChunk(emitNow)
			w.lineBuf = holdTail
		} else if len(w.lineBuf) > 1024 && !strings.HasPrefix(trimmed, "{") {
			emitNow, holdTail := zone.SplitSafeRedactionWindow(w.lineBuf, streamChunkHoldBytes)
			w.emitChunk(emitNow)
			w.lineBuf = holdTail
		}
	}
	return n, err
}

func (w *streamTapWriter) flush() {
	if (w.onOutput == nil && w.onUsage == nil) || strings.TrimSpace(w.lineBuf) == "" {
		w.lineBuf = ""
		return
	}
	w.emitLine(w.lineBuf, true)
	w.lineBuf = ""
}

func (w *streamTapWriter) emitChunk(rawChunk string) {
	if w.onOutput == nil || strings.TrimSpace(rawChunk) == "" {
		return
	}
	redacted := zone.RedactSecrets(rawChunk, w.redactSecrets...)
	w.onOutput(redacted)
}

func (w *streamTapWriter) emitLine(rawLine string, withNewline bool) {
	if w.usageTracker != nil && w.onUsage != nil {
		if tokens, cache, ok := w.usageTracker.FeedLine(rawLine); ok {
			w.onUsage(tokens, cache)
		}
	}
	if w.onOutput == nil {
		return
	}
	norm := normalizeAgentStreamLine(rawLine)
	if norm == "" {
		return
	}
	norm = zone.RedactSecrets(norm, w.redactSecrets...)
	if withNewline {
		w.onOutput(norm + "\n")
	} else {
		w.onOutput(norm)
	}
}

// DetectHarnessUserInputRequest reports whether a JSONL harness event stream contained a native
// user-input or question tool request across any supported harness (magi, claude, agy, codex, opencode).
func DetectHarnessUserInputRequest(raw string) bool {
	for _, line := range strings.Split(raw, "\n") {
		if frameRequestsUserInput([]byte(line)) {
			return true
		}
	}
	return false
}

func isUserQuestionToolName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "askuserquestion", "ask_user_question", "ask_question", "ask_user", "request_user_input", "question":
		return true
	default:
		return false
	}
}

func frameRequestsUserInput(raw []byte) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) < 2 || trimmed[0] != '{' || trimmed[len(trimmed)-1] != '}' {
		return false
	}
	var obj map[string]any
	if json.Unmarshal(trimmed, &obj) != nil {
		return false
	}
	tp, _ := obj["type"].(string)
	ev, _ := obj["event"].(string)
	switch strings.ToLower(strings.TrimSpace(tp)) {
	case "question.requested", "request_user_input", "user_input.requested":
		return true
	}
	switch strings.ToLower(strings.TrimSpace(ev)) {
	case "question.requested", "question_requested", "request_user_input":
		return true
	}
	if dataMap, ok := obj["data"].(map[string]any); ok {
		if part, ok := dataMap["part"].(map[string]any); ok {
			if tc, ok := part["toolCall"].(map[string]any); ok {
				if name, _ := tc["name"].(string); isUserQuestionToolName(name) {
					return true
				}
			}
			if tc, ok := part["tool_call"].(map[string]any); ok {
				if name, _ := tc["name"].(string); isUserQuestionToolName(name) {
					return true
				}
			}
			if name, _ := part["name"].(string); isUserQuestionToolName(name) {
				return true
			}
		}
		if toolName, _ := dataMap["tool"].(string); isUserQuestionToolName(toolName) {
			return true
		}
		if name, _ := dataMap["name"].(string); isUserQuestionToolName(name) {
			return true
		}
	}
	if part, ok := obj["part"].(map[string]any); ok {
		if toolName, _ := part["tool"].(string); isUserQuestionToolName(toolName) {
			return true
		}
	}
	if item, ok := obj["item"].(map[string]any); ok {
		if name, _ := item["name"].(string); isUserQuestionToolName(name) {
			return true
		}
		if toolName, _ := item["tool"].(string); isUserQuestionToolName(toolName) {
			return true
		}
	}
	if msg, ok := obj["message"].(map[string]any); ok {
		if content, ok := msg["content"].([]any); ok {
			for _, c := range content {
				cm, ok := c.(map[string]any)
				if !ok {
					continue
				}
				cType, _ := cm["type"].(string)
				if cType == "tool_use" || cType == "tool-call" || cType == "function_call" {
					if name, _ := cm["name"].(string); isUserQuestionToolName(name) {
						return true
					}
				}
			}
		}
	}
	return false
}

// normalizeAgentStreamLine extracts human-readable agent output from stream-json / opencode JSONL events
// while preserving plain text output lines as-is.
func nativeTodoSnapshot(list any) string {
	items, ok := list.([]any)
	if !ok {
		return ""
	}
	rows := make([]map[string]any, 0, len(items))
	for _, item := range items {
		task, ok := item.(map[string]any)
		if !ok {
			return ""
		}
		row := map[string]any{}
		for _, key := range []string{"id", "content", "title", "text", "step", "status"} {
			if v, ok := task[key].(string); ok {
				row[key] = v
			}
		}
		if v, ok := task["completed"].(bool); ok {
			row["completed"] = v
		}
		rows = append(rows, row)
	}
	b, _ := json.Marshal(map[string]any{"todos": rows})
	return string(b)
}

func truncateStreamField(raw string, maxBytes int) string {
	s := strings.Join(strings.Fields(strings.ReplaceAll(raw, "\r\n", "\n")), " ")
	if maxBytes > 0 && len(s) > maxBytes {
		cut := maxBytes
		for cut > 0 && (s[cut]&0xC0) == 0x80 {
			cut--
		}
		s = strings.TrimSpace(s[:cut]) + "…"
	}
	return s
}

func formatMagiHarnessNotice(tag, toolName, decision, msg string) string {
	toolName = strings.TrimSpace(toolName)
	decision = strings.TrimSpace(decision)
	msg = truncateStreamField(msg, 500)
	var head string
	switch {
	case toolName != "" && decision != "":
		head = fmt.Sprintf("%s (%s)", toolName, decision)
	case toolName != "":
		head = toolName
	case decision != "":
		head = fmt.Sprintf("(%s)", decision)
	}
	switch {
	case head != "" && msg != "":
		return fmt.Sprintf("%s %s: %s", tag, head, msg)
	case head != "":
		return fmt.Sprintf("%s %s", tag, head)
	case msg != "":
		return fmt.Sprintf("%s %s", tag, msg)
	default:
		return ""
	}
}

func normalizeAgentStreamLine(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if !strings.HasPrefix(trimmed, "{") || !strings.HasSuffix(trimmed, "}") {
		return strings.TrimRight(raw, "\r\n")
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
		return strings.TrimRight(raw, "\r\n")
	}
	tp, _ := obj["type"].(string)
	tpLower := strings.ToLower(strings.TrimSpace(tp))
	if tpLower == "step_start" || tpLower == "step_finish" || tpLower == "ping" {
		return ""
	}
	// Claude Code stream-json emits `system` frames for compaction status & boundary markers.
	if tpLower == "system" {
		subLower := strings.ToLower(jsonStringField(obj, "subtype"))
		statusLower := strings.ToLower(jsonStringField(obj, "status"))
		if subLower == "compact_boundary" || subLower == "compaction" {
			meta, _ := obj["compact_metadata"].(map[string]any)
			pre := jsonIntField(meta, "pre_tokens", "tokens_before", "tokensBefore")
			if pre == 0 {
				pre = jsonIntField(obj, "pre_tokens", "tokens_before", "tokensBefore")
			}
			post := jsonIntField(meta, "post_tokens", "tokens_after", "tokensAfter")
			trigger := jsonStringField(meta, "trigger", "reason")
			return formatCompactionDone(pre, post, trigger)
		}
		if statusLower == "compacting" || subLower == "compacting" || subLower == "compaction_started" {
			return formatCompactionStart(jsonStringField(obj, "trigger", "reason", "message"))
		}
		return ""
	}
	// Generic top-level compaction events across Codex, OpenCode, Claude, and AGY (skip when wrapped in Magi `data`).
	if _, hasDataMap := obj["data"].(map[string]any); !hasDataMap {
		switch tpLower {
		case "compaction.started", "compaction_started", "session.compacting", "context.compacting":
			return formatCompactionStart(jsonStringField(obj, "trigger", "reason", "message"))
		case "context_compacted", "compaction.completed", "compaction_completed", "session.compacted", "context_summary", "context.compacted":
			before := jsonIntField(obj, "tokens_before", "tokensBefore", "pre_tokens")
			after := jsonIntField(obj, "tokens_after", "tokensAfter", "post_tokens")
			return formatCompactionDone(before, after, jsonStringField(obj, "trigger", "reason"))
		}
		if strings.EqualFold(jsonStringField(obj, "status"), "compacting") {
			return formatCompactionStart(jsonStringField(obj, "trigger", "reason", "message"))
		}
	}
	// Magi `-output json` wraps event payloads inside `data` (`part.appended`, `tool.started`, `compaction`, `council.*`).
	if dataMap, ok := obj["data"].(map[string]any); ok {
		switch tpLower {
		case "todos.changed":
			return nativeTodoSnapshot(dataMap["todos"])
		case "compaction.started", "compaction_started", "compaction.running":
			return formatCompactionStart(jsonStringField(dataMap, "trigger", "reason", "message"))
		case "tool.progress":
			if strings.EqualFold(jsonStringField(dataMap, "name", "tool"), "compact") {
				return formatCompactionProgress(dataMap)
			}
			return ""
		case "compaction", "compaction.completed", "compaction.finished", "compaction_completed":
			before := jsonIntField(dataMap, "tokensBefore", "tokens_before", "pre_tokens")
			after := jsonIntField(dataMap, "tokensAfter", "tokens_after", "post_tokens")
			return formatCompactionDone(before, after, jsonStringField(dataMap, "trigger", "reason"))
		case "status":
			if strings.EqualFold(jsonStringField(dataMap, "status", "state"), "compacting") {
				return formatCompactionStart(jsonStringField(dataMap, "message", "detail"))
			}
			if msg := jsonStringField(dataMap, "message", "detail", "note", "text"); msg != "" {
				return formatMagiHarnessNotice("[note]", "", "", msg)
			}
			return ""
		case "permission.requested", "permission.resolved", "permission.note", "permission_note":
			toolName := jsonStringField(dataMap, "name", "tool", "toolName", "command")
			dec := jsonStringField(dataMap, "decision", "outcome", "status")
			msg := jsonStringField(dataMap, "note", "message", "reason", "detail", "text")
			return formatMagiHarnessNotice("[permission]", toolName, dec, msg)
		case "note", "system.note", "notice", "harness.note":
			msg := jsonStringField(dataMap, "note", "message", "detail", "text", "reason")
			return formatMagiHarnessNotice("[note]", "", "", msg)
		case "warning", "harness.warning":
			msg := jsonStringField(dataMap, "message", "note", "detail", "text", "reason")
			return formatMagiHarnessNotice("[warning]", "", "", msg)
		case "part.appended":
			role, _ := dataMap["role"].(string)
			if part, ok := dataMap["part"].(map[string]any); ok {
				kind, _ := part["kind"].(string)
				if strings.EqualFold(kind, "reasoning") || strings.EqualFold(kind, "thinking") {
					txt, _ := part["text"].(string)
					if strings.TrimSpace(txt) == "" {
						txt, _ = part["thinking"].(string)
					}
					if line := formatThinkingLine(txt); line != "" {
						return line
					}
					return ""
				}
				if role == "assistant" && (kind == "" || kind == "text") {
					if txt, _ := part["text"].(string); strings.TrimSpace(txt) != "" {
						return strings.TrimSpace(txt)
					}
				}
				if kind == "tool-call" {
					if tc, ok := part["toolCall"].(map[string]any); ok {
						if name, _ := tc["name"].(string); strings.TrimSpace(name) != "" {
							rawArgs := firstNonNilField(tc, "args", "input", "arguments")
							if line, ok := formatSubagentToolCall(name, rawArgs); ok {
								return line
							}
							return formatToolCallLine("[tool] ", name, rawArgs)
						}
					}
				}
				if kind == "tool-result" {
					tr, _ := part["toolResult"].(map[string]any)
					if tr == nil {
						tr = part
					}
					errMsg := toolFailMapString(tr, "error", "err")
					exitCode, _ := toolFailMapInt(tr, "exitCode", "exit_code")
					isErr := toolFailMapBool(tr, "isError", "is_error", "failed") || errMsg != "" || exitCode != 0
					if isErr {
						name := toolFailMapString(tr, "name", "tool", "toolName")
						if name == "" {
							name = toolFailMapString(part, "name", "tool")
						}
						detail := errMsg
						if detail == "" {
							detail = extractToolResultText(tr["output"])
						}
						if detail == "" {
							detail = extractToolResultText(tr["content"])
						}
						if detail == "" {
							detail = toolFailMapString(tr, "text", "message")
						}
						return formatToolFailLine(name, exitCode, detail)
					}
				}
				kindLower := strings.ToLower(strings.TrimSpace(kind))
				roleLower := strings.ToLower(strings.TrimSpace(role))
				switch kindLower {
				case "permission", "permission-note", "permission_note":
					toolName := jsonStringField(part, "name", "tool", "toolName")
					dec := jsonStringField(part, "decision", "outcome", "status")
					msg := jsonStringField(part, "text", "note", "message", "reason", "detail")
					return formatMagiHarnessNotice("[permission]", toolName, dec, msg)
				case "warning":
					msg := jsonStringField(part, "text", "message", "note", "detail")
					return formatMagiHarnessNotice("[warning]", "", "", msg)
				case "note", "notice", "system", "system-note", "system_note":
					msg := jsonStringField(part, "text", "note", "message", "detail")
					return formatMagiHarnessNotice("[note]", "", "", msg)
				default:
					if roleLower != "" && roleLower != "assistant" && roleLower != "user" && roleLower != "tool" {
						if msg := jsonStringField(part, "text", "note", "message", "detail"); msg != "" {
							return formatMagiHarnessNotice("[note]", "", "", msg)
						}
					}
				}
			}
			return ""
		case "tool.started":
			if toolName, _ := dataMap["tool"].(string); strings.TrimSpace(toolName) != "" {
				rawArgs := firstNonNilField(dataMap, "args", "input", "arguments")
				if rawArgs == nil {
					// Magi emits `tool.started` (callId+tool only, no args) immediately after
					// `part.appended(tool-call)` which already carries full JSON args.
					return ""
				}
				if line, ok := formatSubagentToolCall(toolName, rawArgs); ok {
					return line
				}
				return formatToolCallLine("[tool] ", toolName, rawArgs)
			}
			return ""
		case "tool.finished", "tool.failed", "tool.error":
			errMsg := toolFailMapString(dataMap, "error", "err", "message")
			exitCode, _ := toolFailMapInt(dataMap, "exitCode", "exit_code")
			status := strings.ToLower(toolFailMapString(dataMap, "status"))
			failed := tp == "tool.failed" || tp == "tool.error" ||
				toolFailMapBool(dataMap, "failed", "isError", "is_error") ||
				status == "failed" || status == "error" ||
				errMsg != "" || exitCode != 0
			if failed {
				name := toolFailMapString(dataMap, "tool", "name", "command")
				detail := errMsg
				if detail == "" {
					detail = extractToolResultText(dataMap["output"])
				}
				return formatToolFailLine(name, exitCode, detail)
			}
			return ""
		case "child.started", "subagent.started", "spawn.started":
			role := subagentMapString(dataMap, "role", "name", "agent", "session", "child")
			detail := subagentMapString(dataMap, "task", "prompt", "goal", "description", "title")
			return formatSubagentLine("start", role, detail)
		case "child.finished", "child.completed", "subagent.finished", "subagent.completed", "spawn.finished":
			role := subagentMapString(dataMap, "role", "name", "agent", "session", "child")
			errMsg := subagentMapString(dataMap, "err", "error", "failure")
			failed, _ := dataMap["failed"].(bool)
			if failed || errMsg != "" {
				return formatSubagentLine("fail", role, errMsg)
			}
			summary := subagentMapString(dataMap, "summary", "text", "result", "output", "title")
			return formatSubagentLine("done", role, summary)
		case "child.failed", "subagent.failed", "spawn.failed":
			role := subagentMapString(dataMap, "role", "name", "agent", "session", "child")
			errMsg := subagentMapString(dataMap, "err", "error", "message", "failure")
			return formatSubagentLine("fail", role, errMsg)
		case "council.convened":
			return "[council] consensus review started"
		case "council.verdict":
			member, _ := dataMap["member"].(string)
			decision, _ := dataMap["decision"].(string)
			if member != "" && decision != "" {
				return "[council/" + member + "] " + decision
			}
			return ""
		case "council.decided":
			if dec, _ := dataMap["closingDecision"].(string); strings.TrimSpace(dec) != "" {
				return "[council] " + strings.TrimSpace(dec)
			}
			return ""
		case "error", "turn.failed":
			if msg, _ := dataMap["message"].(string); strings.TrimSpace(msg) != "" {
				return strings.TrimSpace(msg)
			}
			if errStr, _ := dataMap["error"].(string); strings.TrimSpace(errStr) != "" {
				return strings.TrimSpace(errStr)
			}
		default:
			return ""
		}
	}
	if part, ok := obj["part"].(map[string]any); ok {
		partType, _ := part["type"].(string)
		if strings.EqualFold(partType, "compaction") {
			partStatus := strings.ToLower(jsonStringField(part, "status", "state"))
			if partStatus == "running" || partStatus == "started" || partStatus == "compacting" || partStatus == "pending" {
				return formatCompactionStart(jsonStringField(part, "trigger", "reason"))
			}
			before := jsonIntField(part, "tokens_before", "tokensBefore", "pre_tokens")
			after := jsonIntField(part, "tokens_after", "tokensAfter", "post_tokens")
			detail := jsonStringField(part, "trigger", "reason")
			if detail == "" {
				if autoVal, ok := part["auto"].(bool); ok && autoVal {
					detail = "auto"
				}
			}
			return formatCompactionDone(before, after, detail)
		}
		if name, _ := part["tool"].(string); strings.TrimSpace(name) != "" {
			state, _ := part["state"].(map[string]any)
			if strings.EqualFold(name, "todowrite") && state != nil && state["status"] == "completed" {
				input, _ := state["input"].(map[string]any)
				if snap := nativeTodoSnapshot(input["todos"]); snap != "" {
					return snap
				}
			}
			if isSubagentToolName(name) {
				var inp any
				var st, outStr, errStr string
				if state != nil {
					inp = state["input"]
					st, _ = state["status"].(string)
					outStr, _ = state["output"].(string)
					errStr, _ = state["error"].(string)
				}
				switch strings.ToLower(strings.TrimSpace(st)) {
				case "error", "failed":
					if line, ok := formatSubagentToolResult(name, inp, true, errStr); ok {
						return line
					}
				case "completed", "done":
					if line, ok := formatSubagentToolResult(name, inp, false, outStr); ok {
						return line
					}
				default:
					if line, ok := formatSubagentToolCall(name, inp); ok {
						return line
					}
				}
			}
			prefix := "[tool] "
			if state != nil {
				if st, _ := state["status"].(string); strings.EqualFold(st, "error") || strings.EqualFold(st, "failed") {
					prefix = "[tool:fail] "
				}
			}
			var argsStr, outStr string
			if state != nil {
				if inp, exists := state["input"]; exists && inp != nil {
					argsStr = formatToolArgsJSON(inp, defaultToolArgsMaxBytes)
				}
				if rawOut, _ := state["output"].(string); strings.TrimSpace(rawOut) != "" {
					outStr = truncateStreamField(rawOut, 220)
				} else if rawErr, _ := state["error"].(string); strings.TrimSpace(rawErr) != "" {
					outStr = truncateStreamField(rawErr, 220)
				}
			}
			line := prefix + strings.TrimSpace(name)
			if argsStr != "" {
				line += " | " + argsStr
			}
			if outStr != "" {
				line += " => " + outStr
			}
			return line
		}
		if txt, _ := part["text"].(string); strings.TrimSpace(txt) != "" {
			if strings.EqualFold(partType, "reasoning") || strings.EqualFold(partType, "thinking") {
				return formatThinkingLine(txt)
			}
			return strings.TrimSpace(txt)
		}
	}
	if delta, ok := obj["delta"].(map[string]any); ok {
		deltaType, _ := delta["type"].(string)
		if thinking, _ := delta["thinking"].(string); strings.TrimSpace(thinking) != "" || strings.EqualFold(deltaType, "thinking_delta") {
			if line := formatThinkingLine(thinking); line != "" {
				return line
			}
		}
		if txt, _ := delta["text"].(string); strings.TrimSpace(txt) != "" {
			return strings.TrimSpace(txt)
		}
	}
	if msg, ok := obj["message"].(map[string]any); ok {
		if content, ok := msg["content"].([]any); ok {
			var parts []string
			for _, c := range content {
				if cm, ok := c.(map[string]any); ok {
					cType, _ := cm["type"].(string)
					if strings.EqualFold(cType, "tool_result") && toolFailMapBool(cm, "is_error", "isError") {
						name := toolFailMapString(cm, "name", "tool_name", "tool_use_id")
						detail := extractToolResultText(cm["content"])
						parts = append(parts, formatToolFailLine(name, 0, detail))
						continue
					}
					if strings.EqualFold(cType, "thinking") || strings.EqualFold(cType, "reasoning") {
						thinking, _ := cm["thinking"].(string)
						if strings.TrimSpace(thinking) == "" {
							thinking, _ = cm["text"].(string)
						}
						if line := formatThinkingLine(thinking); line != "" {
							parts = append(parts, line)
						}
						continue
					}
					if txt, _ := cm["text"].(string); strings.TrimSpace(txt) != "" {
						parts = append(parts, strings.TrimSpace(txt))
					} else if name, _ := cm["name"].(string); strings.TrimSpace(name) != "" {
						if strings.EqualFold(name, "TodoWrite") {
							input, _ := cm["input"].(map[string]any)
							if snap := nativeTodoSnapshot(input["todos"]); snap != "" {
								parts = append(parts, snap)
								continue
							}
						}
						if line, ok := formatSubagentToolCall(name, cm["input"]); ok {
							parts = append(parts, line)
							continue
						}
						parts = append(parts, formatToolCallLine("[tool] ", name, cm["input"]))
					}
				}
			}
			if len(parts) > 0 {
				return strings.Join(parts, "\n")
			}
		}
	}
	if item, ok := obj["item"].(map[string]any); ok {
		itemType := strings.ToLower(jsonStringField(item, "type"))
		if itemType == "todo_list" {
			return nativeTodoSnapshot(item["items"])
		}
		if itemType == "compaction" || itemType == "context_compaction" {
			if tpLower == "item.started" {
				return formatCompactionStart(jsonStringField(item, "trigger", "reason"))
			}
			before := jsonIntField(item, "tokens_before", "tokensBefore", "pre_tokens")
			after := jsonIntField(item, "tokens_after", "tokensAfter", "post_tokens")
			return formatCompactionDone(before, after, jsonStringField(item, "trigger", "reason"))
		}
		if itemType == "reasoning" || itemType == "thinking" {
			if line := formatThinkingLine(extractCodexReasoningText(item)); line != "" {
				return line
			}
			return ""
		}
		exitCode, hasExit := toolFailMapInt(item, "exit_code", "exitCode")
		itemStatus := strings.ToLower(toolFailMapString(item, "status"))
		itemErr := toolFailMapString(item, "error", "err")
		if (hasExit && exitCode != 0) || itemStatus == "failed" || itemStatus == "error" || itemErr != "" {
			name := toolFailMapString(item, "command", "tool", "name", "type")
			detail := itemErr
			if detail == "" {
				detail = toolFailMapString(item, "aggregated_output", "output", "text")
			}
			return formatToolFailLine(name, exitCode, detail)
		}
		if txt, _ := item["text"].(string); strings.TrimSpace(txt) != "" {
			return strings.TrimSpace(txt)
		}
		if cmdStr, _ := item["command"].(string); formatSingleLineText(cmdStr) != "" {
			return "[cmd] " + formatSingleLineText(cmdStr)
		}
	}
	for _, k := range []string{"text", "result", "answer", "output", "summary", "message"} {
		if s, ok := obj[k].(string); ok && strings.TrimSpace(s) != "" {
			trimmedVal := strings.TrimSpace(s)
			if strings.Contains(trimmedVal, "<CONTEXT_SUMMARY>") {
				return formatCompactionDone(0, 0, "context summary")
			}
			return trimmedVal
		}
	}
	if tp != "" {
		return ""
	}
	return trimmed
}

func hashDirectoryIncludingGit(dir string, skipRelPaths ...string) (string, error) {
	var cleanSkips []string
	for _, sp := range skipRelPaths {
		if s := strings.Trim(strings.TrimSpace(filepath.ToSlash(sp)), "/"); s != "" {
			cleanSkips = append(cleanSkips, s)
		}
	}
	isSkipped := func(relSlash string) bool {
		for _, skip := range cleanSkips {
			if relSlash == skip || strings.HasPrefix(relSlash, skip+"/") {
				return true
			}
		}
		return false
	}
	var rels []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if relSlash != "." && isSkipped(relSlash) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rels = append(rels, relSlash)
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(rels)

	h := sha256.New()
	for _, rel := range rels {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		info, err := os.Lstat(full)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s:%o\n", rel, info.Mode()&fs.ModePerm)
		if info.Mode()&os.ModeSymlink != 0 {
			link, err := os.Readlink(full)
			if err != nil {
				return "", err
			}
			fmt.Fprintf(h, "->%s\n", link)
			continue
		}
		f, err := os.Open(full)
		if err != nil {
			return "", err
		}
		if _, err := io.Copy(h, f); err != nil {
			f.Close()
			return "", err
		}
		f.Close()
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// effectiveDeniedReadPaths automatically blocks internal repositories, nerv.toml, and secure ledger/hub/case
// directories whenever running in open Zone (even if the caller left Config.DeniedReadPaths empty!).
func (d *CLIDelegate) effectiveDeniedReadPaths(workdir string, effectiveZone zone.Zone) []string {
	return EffectiveDeniedReadPaths(workdir, effectiveZone, d.cfg.StateRoot, d.cfg.RepoRoot, d.cfg.ExtraRepoRoots, d.cfg.DeniedReadPaths)
}

// EffectiveDeniedReadPaths computes the OS kernel read-deny list for child processes (shared by both
// CLIDelegate and AllowlistExecutor verification runners).
func EffectiveDeniedReadPaths(
	workdir string,
	effectiveZone zone.Zone,
	stateRoot, repoRoot string,
	extraRepoRoots, customDenied []string,
) []string {
	var paths []string
	paths = append(paths, customDenied...)

	stateRoot = strings.TrimSpace(stateRoot)
	if stateRoot == "" {
		stateRoot = os.Getenv("NERV_DATA_DIR")
	}
	if stateRoot == "" {
		stateRoot = filepath.Join(".nerv", "state")
	}
	if absState := evalOrAbs(stateRoot); absState != "" {
		if effectiveZone == zone.Open {
			// Open-zone processes may NEVER read secure ledgers, secure dossiers, secure hub, case ledgers,
			// coordinator-only active-runs, or secure agent output/steering/inquiry/token stores!
			paths = append(paths,
				filepath.Join(absState, "ledger", "secure"),
				filepath.Join(absState, "dossiers", "secure"),
				filepath.Join(absState, "hub", "secure"),
				filepath.Join(absState, "cases"),
				filepath.Join(absState, "active-runs"),
				filepath.Join(absState, "case-outputs", "secure"),
				filepath.Join(absState, "case-steering", "secure"),
				filepath.Join(absState, "seat-inquiries", "secure"),
				filepath.Join(absState, "session-homes"),
				filepath.Join(absState, "evidence-tokens.json"),
				filepath.Join(absState, "evidence-tokens.json.lock"),
				filepath.Join(absState, "webhook-deliveries.json"),
				filepath.Join(absState, "webhook-deliveries.json.lock"),
				filepath.Join(absState, "web-session.token"),
			)
		} else {
			// Even secure-zone child agents/runners should not directly read raw coordinator ledgers or runtime stores outside their Cell.
			paths = append(paths,
				filepath.Join(absState, "ledger"),
				filepath.Join(absState, "cases"),
				filepath.Join(absState, "active-runs"),
				filepath.Join(absState, "case-outputs"),
				filepath.Join(absState, "case-steering"),
				filepath.Join(absState, "seat-inquiries"),
				filepath.Join(absState, "session-homes"),
				filepath.Join(absState, "evidence-tokens.json"),
				filepath.Join(absState, "evidence-tokens.json.lock"),
				filepath.Join(absState, "webhook-deliveries.json"),
				filepath.Join(absState, "webhook-deliveries.json.lock"),
				filepath.Join(absState, "web-session.token"),
			)
		}
	}
	if absToml, err := filepath.Abs("nerv.toml"); err == nil {
		paths = append(paths, absToml)
	}

	if effectiveZone == zone.Open {
		if strings.TrimSpace(repoRoot) != "" {
			paths = append(paths, repoRoot)
		}
		paths = append(paths, extraRepoRoots...)
		if cwd, err := os.Getwd(); err == nil && cwd != "" {
			if gitTop := findGitAncestor(cwd); gitTop != "" {
				paths = append(paths, gitTop)
			} else if evalOrAbs(cwd) != evalOrAbs(workdir) {
				paths = append(paths, evalOrAbs(cwd))
			}
		}
	}
	return paths
}

func (d *CLIDelegate) validateOpenWorkdir(workdir string) error {
	return ValidateOpenWorkdir(workdir, d.cfg.RepoRoot, d.cfg.ExtraRepoRoots)
}

// ValidateOpenWorkdir fails closed if an open-zone process attempts to execute inside the coordinator's
// working directory, any git repository, or any configured repository root.
func ValidateOpenWorkdir(workdir, repoRoot string, extraRepoRoots []string) error {
	if strings.TrimSpace(workdir) == "" {
		return fmt.Errorf("%w: empty workdir", ErrOpenWorkdirInsideRepo)
	}
	realWork := evalOrAbs(workdir)
	if cwd, err := os.Getwd(); err == nil && cwd != "" && realWork == evalOrAbs(cwd) {
		return fmt.Errorf("%w: workdir %q equals coordinator working directory", ErrOpenWorkdirInsideRepo, realWork)
	}
	if gitTop := findGitAncestor(realWork); gitTop != "" {
		return fmt.Errorf("%w: workdir %q is inside git repository %q", ErrOpenWorkdirInsideRepo, realWork, gitTop)
	}
	var roots []string
	if strings.TrimSpace(repoRoot) != "" {
		roots = append(roots, repoRoot)
	}
	roots = append(roots, extraRepoRoots...)
	for _, r := range roots {
		cleanRoot := evalOrAbs(r)
		if cleanRoot == "" {
			continue
		}
		if realWork == cleanRoot || strings.HasPrefix(realWork, cleanRoot+string(filepath.Separator)) {
			return fmt.Errorf("%w: workdir %q is inside configured repo root %q", ErrOpenWorkdirInsideRepo, realWork, cleanRoot)
		}
	}
	return nil
}

func findGitAncestor(dir string) string {
	curr := evalOrAbs(dir)
	if curr == "" {
		return ""
	}
	for {
		if _, err := os.Lstat(filepath.Join(curr, ".git")); err == nil {
			return curr
		}
		parent := filepath.Dir(curr)
		if parent == curr || parent == "/" {
			return ""
		}
		curr = parent
	}
}

func detectGitToplevelOrDir(dir string) string {
	if top := findGitAncestor(dir); top != "" {
		return top
	}
	return evalOrAbs(dir)
}

// harnessQuestionText retains the question and choices from headless tool frames
// even when the final assistant message contains only a status summary.
func harnessQuestionText(raw string) string {
	var latest string
	for line := range strings.SplitSeq(raw, "\n") {
		if !frameRequestsUserInput([]byte(line)) {
			continue
		}
		var obj map[string]any
		if json.Unmarshal([]byte(line), &obj) != nil {
			continue
		}
		var lines []string
		var walk func(any, int)
		walk = func(node any, depth int) {
			if depth > 10 {
				return
			}
			switch n := node.(type) {
			case []any:
				for _, v := range n {
					walk(v, depth+1)
				}
			case map[string]any:
				if q, ok := n["question"].(string); ok && q != "" {
					lines = append(lines, q)
					if opts, ok := n["options"].([]any); ok {
						for _, v := range opts {
							label, _ := v.(string)
							if m, ok := v.(map[string]any); ok {
								label, _ = m["label"].(string)
							}
							if label != "" {
								lines = append(lines, "- "+label)
							}
						}
					}
				}
				for _, key := range []string{"data", "message", "content", "part", "state", "item", "toolCall", "tool_call", "input", "arguments", "questions"} {
					if v, ok := n[key]; ok {
						walk(v, depth+1)
					}
				}
			case string:
				if strings.HasPrefix(n, "{") {
					var m map[string]any
					if json.Unmarshal([]byte(n), &m) == nil {
						walk(m, depth+1)
					}
				}
			}
		}
		walk(obj, 0)
		if len(lines) > 0 {
			latest = strings.Join(lines, "\n")
		}
	}
	return latest
}

// stagedSessionInstructionsDigest returns the SHA-256 hex digest of the isolated session-home
// global instructions file for harnesses that natively load system instructions from HOME.
// Including this digest in the resident worker signature ensures edits to seat.Instructions
// recycle the resident worker cleanly so updated system instructions apply on the next turn.
func stagedSessionInstructionsDigest(sessionHome, harness string) string {
	if strings.TrimSpace(sessionHome) == "" {
		return ""
	}
	var path string
	switch strings.ToLower(strings.TrimSpace(harness)) {
	case "claude":
		path = filepath.Join(sessionHome, ".claude", "CLAUDE.md")
	case "agy":
		path = filepath.Join(sessionHome, ".gemini", "GEMINI.md")
	case "codex":
		path = filepath.Join(sessionHome, ".codex", "AGENTS.md")
	case "opencode":
		path = filepath.Join(sessionHome, ".config", "opencode", "AGENTS.md")
	default:
		return ""
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
