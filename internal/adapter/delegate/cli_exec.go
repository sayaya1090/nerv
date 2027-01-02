package delegate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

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
		if d.cfg.profile != nil {
			if validResumeID(prevNative) {
				tryArgv, ok = d.cfg.profile.Resume(baseArgv, prevNative)
			}
		} else {
			tryArgv, ok = InjectNativeResumeArg(d.cfg.Harness, baseArgv, prevNative)
		}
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
			if strategyFor(d.cfg.Harness).capabilities().protocol != noRPC {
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
			policy := ""
			if d.cfg.Harness == "codex" && effectiveZone == zone.Secure {
				policy = memoryPolicy(d.cfg.StateRoot, sessionHome)
			}
			signature, e := json.Marshal([]any{policy, sessionHome, workdir, cwd, ep, readOnly, allowProtectedWrites, consultWritableRelPaths, sessionArgs, os.Getenv(ep.AuthEnv), d.effectiveDeniedReadPaths(workdir, effectiveZone), instDigest})
			if e != nil {
				return port.RunOutput{}, e
			}
			out, rErr := d.consultResident(ctx, filepath.Dir(sessionHome), sha256.Sum256(signature), turn, rotateOAuth, func(w *consultWorker) error {
				w.seatID, w.sessionID = seatID, sessionID
				w.zone = effectiveZone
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
		if runtime.GOOS == "darwin" && d.cfg.Harness == "codex" && d.cfg.BinaryOverride != "" {
			// LookPath may wrap both exec.Error and PathError with host paths.
			for errors.Unwrap(err) != nil {
				err = errors.Unwrap(err)
			}
			return port.RunOutput{}, fmt.Errorf("Codex BinaryOverride lookup: %w", err)
		}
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

	if effectiveEP.AuthMode == zone.AuthModeManagedCodex {
		return port.RunOutput{}, errLoginUnsupported
	}
	nativeHarnessBin := d.isNativeHarnessBinary(binPath)
	subscription := effectiveEP.AuthMode == zone.AuthModeOpenCodex
	if subscription {
		if reqEP == nil || reqZone != zone.Open || effectiveZone != zone.Open || !nativeHarnessBin || d.cfg.Harness != "codex" || !d.OSSandboxEnforced() || len(resident) != 1 || resident[0] == nil || resident[0].seatID == "" {
			return port.RunOutput{}, errLoginUnsupported
		}
		resident[0].openLogin = &openCodexLogin{profile: effectiveEP.Name, seat: resident[0].seatID}
	}
	if nativeHarnessBin && d.cfg.Harness == "codex" && effectiveZone == zone.Open {
		if err := checkOpenCodexEndpoint(effectiveEP); err != nil {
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
	} else if runtime.GOOS == "darwin" && !d.cfg.DisableOSSandbox {
		sandboxTmp, err = makeDarwinRunTemp(darwinRunTempRoot())
	} else {
		sandboxTmp, err = os.MkdirTemp(rtRoot, "nw-*")
	}
	if err != nil {
		return port.RunOutput{}, err
	}
	defer func() {
		if cleanupErr := removeWorkerTemp(sandboxTmp); cleanupErr != nil {
			slog.Warn("worker temp cleanup failed", "run", runID, "error", cleanupErr)
		}
	}()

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
	// Classify the configured name before resolving the executable for Seatbelt.
	binPath, grantRead, err := d.sandboxExecutable(binPath, effectiveZone)
	if err != nil {
		return port.RunOutput{}, err
	}
	if grantRead {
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
	if subscription {
		// Do not inherit provider overrides, API keys or host credential stores,
		// even when an operator normally passes additional environment prefixes.
		childEnv = append(childEnv, "CODEX_HOME="+filepath.Join(sandboxHome, ".codex"))
	}
	buildCacheEnv, buildCacheReadSubpaths := PrepareSandboxBuildCaches(sandboxHome, effectiveZone)
	childEnv = mergeEnvVars(childEnv, buildCacheEnv)
	verifyEnv, err := verificationEnv(sandboxTmp, workdir, buildCacheEnv)
	if err != nil {
		return port.RunOutput{}, fmt.Errorf("prepare verification space: %w", err)
	}
	childEnv = mergeEnvVars(childEnv, verifyEnv)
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

	if len(buildCacheReadSubpaths) > 0 {
		allowedReadSubpaths = append(allowedReadSubpaths, buildCacheReadSubpaths...)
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
		Zone:                    effectiveZone,
		AllowedLocalURL:         allowedLocalURL,
		ProxyUnixSocket:         proxy.UnixSocket,
		EnforceOpenProxy:        enforceOpenProxy,
		IsolateSecureNetwork:    d.cfg.IsolateSecureNetwork,
		AllowHostLoopback:       nativeHarnessAuth,
		AllowHostKeychainRead:   allowHostKeychainRead,
		DeniedReadPaths:         effectiveDenied,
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
		strategy := strategyFor(d.cfg.Harness)
		if strategy.capabilities().protocol != noRPC {
			resident[0].nativeArgs = slices.Clone(execArgv)
		}
		execArgv = strategy.residentArgs(execArgv, runtime.GOOS == "darwin" && !d.cfg.DisableOSSandbox)
		if subscription {
			execArgv = append(execArgv, "-c", `cli_auth_credentials_store="ephemeral"`, "-c", `forced_login_method="chatgpt"`, "-c", `model_provider="openai"`, "-c", `chatgpt_base_url="https://chatgpt.com/backend-api/"`)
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
	if nativeHarnessBin && d.cfg.Harness == "codex" && persistentHome != "" && effectiveZone == zone.Secure && !d.cfg.DisableOSSandbox {
		execArgv = codexMemoryFlags(ctx, binPath, sbSpec, childEnv, cwd, memoryPolicy(d.cfg.StateRoot, persistentHome), execArgv)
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
		errMsg := zone.RedactSecrets(d.launchStderr(stderr.String()), redactSecrets...)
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
	if err := ctx.Err(); err != nil {
		return out, err
	}
	completionErr := checkCLICompletion(d.cfg.Harness, stdout.String())
	if completionErr != nil || strings.TrimSpace(out.Text) == "" {
		if errMsg := zone.RedactSecrets(strings.TrimSpace(ExtractHarnessErrorMessage(d.cfg.Harness, stdout.String())), redactSecrets...); errMsg != "" {
			if d.cfg.Harness == "agy" && errMsg == errHeadlessCommandDenied.Error() {
				return out, fmt.Errorf("%s reported error: %w", d.cfg.Harness, errHeadlessCommandDenied)
			}
			return out, fmt.Errorf("%s reported error: %s", d.cfg.Harness, errMsg)
		}
	}
	if completionErr != nil {
		return out, completionErr
	}
	if strings.TrimSpace(persistentHome) != "" {
		var nativeID string
		if d.cfg.profile != nil {
			nativeID = d.cfg.profile.SessionID(stdout.String())
		} else {
			nativeID = ExtractNativeSessionID(d.cfg.Harness, stdout.String())
		}
		if nativeID != "" {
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
	mu    sync.Mutex
	buf   bytes.Buffer
	limit int
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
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
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.String()
}
