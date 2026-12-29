package delegate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/adapter/workdir"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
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
	cwd, err := port.ResolveStartDir(workdir.Local{}, req.Workdir, req.StartDir)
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
	cwd, err := port.ResolveStartDir(workdir.Local{}, req.CellPath, req.StartDir)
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
