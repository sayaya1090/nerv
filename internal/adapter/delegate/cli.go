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
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var _ port.DelegateAdapter = (*CLIDelegate)(nil)

var (
	ErrConsultMutatedTree    = errors.New("read-only Consult/Verify turn mutated files on disk")
	ErrMissingOpenProjection = errors.New("open-zone Execute requires a redacted ProjectedTaskSpec (fail-closed)")
	ErrRunNotFound           = errors.New("active run_id not found")
)

// Config configures a native CLI harness adapter (magi, agy, claude, codex).
// OS sandboxing is ENABLED BY DEFAULT (`DisableOSSandbox == false`, fail-closed).
type Config struct {
	Harness             string               // "magi" | "agy" | "claude" | "codex"
	BinaryOverride      string               // optional explicit executable path (used in tests or custom installs)
	Model               string               // optional model identifier passed via --model / -model
	ModelFamilyOverride string               // optional model family override
	Zone                zone.Zone            // bound security Zone validated during Probe & applied to env/sandbox
	Endpoint            zone.EndpointProfile // bound EndpointProfile validated during Probe & applied to env/sandbox
	DisableOSSandbox    bool                 // opt-out flag; false (default) enforces OS Seatbelt / bwrap sandboxing!
	DeniedReadPaths     []string             // sensitive directories blocked at OS kernel level (e.g. repoRoot & secure ledger for open Zone)
	PassEnvPrefixes     []string             // optional non-secret env prefixes forwarded to child
	InterruptGrace      time.Duration        // grace period between SIGTERM and SIGKILL (default 5s)
}

type activeProc struct {
	pgid int
	done chan struct{}
}

// CLIDelegate implements port.DelegateAdapter with default-on OS sandboxing, loopback egress proxying
// for remote secure endpoints, isolated per-run HOME, environment scrubbing, and full tree-hash checks.
type CLIDelegate struct {
	cfg   Config
	mu    sync.Mutex
	procs map[string]*activeProc
}

// NewCLIDelegate constructs a DelegateAdapter with OS sandboxing enabled by default.
func NewCLIDelegate(cfg Config) *CLIDelegate {
	if cfg.InterruptGrace <= 0 {
		cfg.InterruptGrace = 5 * time.Second
	}
	return &CLIDelegate{
		cfg:   cfg,
		procs: make(map[string]*activeProc),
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

	verFlag := "--version"
	if d.cfg.Harness == "magi" {
		verFlag = "-version"
	}
	cmd := exec.CommandContext(probeCtx, binPath, verFlag)
	cmd.Env = BuildSanitizedEnv(os.Environ(), tmpHome, d.cfg.Zone, d.cfg.Endpoint, "", d.cfg.PassEnvPrefixes)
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

// Consult runs a strictly read-only turn and verifies via SHA-256 tree hashing (including .git)
// that zero bytes changed in Workdir.
func (d *CLIDelegate) Consult(ctx context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	argv, err := BuildConsultArgsWithModel(d.cfg.Harness, req.Workdir, req.JSONSchema, d.cfg.Model)
	if err != nil {
		return port.RunOutput{}, err
	}
	beforeHash, err := hashDirectoryIncludingGit(req.Workdir)
	if err != nil {
		return port.RunOutput{}, fmt.Errorf("pre-consult tree hash: %w", err)
	}
	out, runErr := d.runProcess(ctx, req.RunID, req.Workdir, req.Zone, true, argv, req.Prompt)
	afterHash, hashErr := hashDirectoryIncludingGit(req.Workdir)
	if hashErr != nil {
		return out, fmt.Errorf("post-consult tree hash: %w", hashErr)
	}
	if beforeHash != afterHash {
		return out, fmt.Errorf("%w: delegate %s modified %s", ErrConsultMutatedTree, d.cfg.Harness, req.Workdir)
	}
	return out, runErr
}

// Execute runs a Cell-scoped task turn. When req.Zone == open, ProjectedSpec is mandatory (fail-closed).
func (d *CLIDelegate) Execute(ctx context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	if req.Zone == zone.Open && req.ProjectedSpec == nil {
		return port.RunOutput{}, ErrMissingOpenProjection
	}
	argv, err := BuildExecuteArgsWithModel(d.cfg.Harness, req.CellPath, req.MaxCostUSD, req.Task.Budget.MaxMinutes, d.cfg.Model)
	if err != nil {
		return port.RunOutput{}, err
	}
	var stdinPayload []byte
	if req.Zone == zone.Open {
		stdinPayload, err = json.Marshal(req.ProjectedSpec)
	} else {
		stdinPayload, err = json.Marshal(req.Task)
	}
	if err != nil {
		return port.RunOutput{}, err
	}
	payloadStr := string(stdinPayload)
	if strings.TrimSpace(req.RecallContext) != "" {
		payloadStr = payloadStr + "\n\n" + req.RecallContext
	}
	return d.runProcess(ctx, req.RunID, req.CellPath, req.Zone, false, argv, payloadStr)
}

// Verify runs a read-only structured audit inside VerifyCellPath and parses the VerifyVerdict JSON.
func (d *CLIDelegate) Verify(ctx context.Context, req port.VerifyRequest) (port.RunOutput, error) {
	argv, err := BuildConsultArgsWithModel(d.cfg.Harness, req.VerifyCellPath, req.SchemaPath, d.cfg.Model)
	if err != nil {
		return port.RunOutput{}, err
	}
	beforeHash, err := hashDirectoryIncludingGit(req.VerifyCellPath)
	if err != nil {
		return port.RunOutput{}, fmt.Errorf("pre-verify tree hash: %w", err)
	}
	out, runErr := d.runProcess(ctx, req.RunID, req.VerifyCellPath, req.Zone, true, argv, req.Prompt)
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

// Interrupt terminates the process group (-pgid) associated with runID via SIGTERM, escalating
// to SIGKILL if the process group does not exit within InterruptGrace.
func (d *CLIDelegate) Interrupt(ctx context.Context, runID string) error {
	d.mu.Lock()
	ap, ok := d.procs[runID]
	d.mu.Unlock()
	if !ok {
		return fmt.Errorf("%w: %q", ErrRunNotFound, runID)
	}

	if err := syscall.Kill(-ap.pgid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}

	timer := time.NewTimer(d.cfg.InterruptGrace)
	defer timer.Stop()

	select {
	case <-ap.done:
		return nil
	case <-timer.C:
		_ = syscall.Kill(-ap.pgid, syscall.SIGKILL)
		<-ap.done
		return nil
	case <-ctx.Done():
		_ = syscall.Kill(-ap.pgid, syscall.SIGKILL)
		return ctx.Err()
	}
}

func (d *CLIDelegate) runProcess(
	ctx context.Context,
	runID, workdir string,
	reqZone zone.Zone,
	readOnly bool,
	argv []string,
	stdinText string,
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

	// Create an isolated disposable HOME per run so CLI state writes never touch host ~ or Workdir.
	sandboxHome, err := os.MkdirTemp("", "nerv-home-*")
	if err != nil {
		return port.RunOutput{}, err
	}
	defer os.RemoveAll(sandboxHome)

	// For secure-zone remote endpoints, front them with a loopback proxy so Seatbelt blocks ALL internet egress.
	allowedLocalURL := d.cfg.Endpoint.BaseURL
	closeProxy := func() {}
	if effectiveZone == zone.Secure && d.cfg.Endpoint.BaseURL != "" {
		allowedLocalURL, closeProxy, err = StartEndpointEgressProxy(d.cfg.Endpoint)
		if err != nil {
			return port.RunOutput{}, err
		}
	}
	defer closeProxy()

	execBin := binPath
	execArgv := argv
	if !d.cfg.DisableOSSandbox {
		execBin, execArgv, err = WrapWithOSSandbox(binPath, argv, SandboxSpec{
			Workdir:         workdir,
			SandboxHome:     sandboxHome,
			ReadOnlyWorkdir: readOnly,
			Zone:            effectiveZone,
			AllowedLocalURL: allowedLocalURL,
			DeniedReadPaths: d.cfg.DeniedReadPaths,
		})
		if err != nil {
			return port.RunOutput{}, err
		}
	}

	start := time.Now()
	cmd := exec.Command(execBin, execArgv...)
	cmd.Dir = workdir
	cmd.Env = BuildSanitizedEnv(os.Environ(), sandboxHome, effectiveZone, d.cfg.Endpoint, allowedLocalURL, d.cfg.PassEnvPrefixes)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if stdinText != "" {
		cmd.Stdin = strings.NewReader(stdinText)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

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
	close(stopWatch)
	close(ap.done)
	if runID != "" {
		d.mu.Lock()
		delete(d.procs, runID)
		d.mu.Unlock()
	}

	dur := time.Since(start).Milliseconds()
	out := port.RunOutput{
		Text:        strings.TrimSpace(stdout.String()),
		ModelFamily: d.ModelFamily(),
		DurationMS:  dur,
	}
	if waitErr != nil {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		errMsg := strings.TrimSpace(stderr.String())
		if errMsg != "" {
			return out, fmt.Errorf("%s exited with error: %w (%s)", d.cfg.Harness, waitErr, errMsg)
		}
		return out, fmt.Errorf("%s exited with error: %w", d.cfg.Harness, waitErr)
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

func hashDirectoryIncludingGit(dir string) (string, error) {
	var rels []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		rels = append(rels, filepath.ToSlash(rel))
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
