package delegate

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/webcred"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestLinuxBwrapAlwaysUnsharesNetworkInSecureZone(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	home := t.TempDir()
	runTmp := t.TempDir()
	deniedRepo := t.TempDir()
	sockDir := t.TempDir()
	sockPath := filepath.Join(sockDir, "egress.sock")
	if err := os.WriteFile(sockPath, []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}

	// Under strict secure network isolation (`IsolateSecureNetwork: true`, used for airgapped / vpc-private tiers),
	// Linux secure-zone bwrap MUST unconditionally include --unshare-net and bridge ONLY the Unix socket!
	_, wrapped, err := buildLinuxBwrapCommand(
		"/usr/bin/bwrap",
		"/usr/local/bin/codex",
		[]string{"exec", "--json"},
		work, home, runTmp,
		nil,
		[]string{deniedRepo},
		SandboxSpec{
			Workdir:              work,
			SandboxHome:          home,
			SandboxTmp:           runTmp,
			Zone:                 zone.Secure,
			AllowedLocalURL:      "http://127.0.0.1:54321",
			ProxyUnixSocket:      sockPath,
			IsolateSecureNetwork: true,
			DeniedReadPaths:      []string{deniedRepo},
		},
	)
	if err != nil {
		t.Fatalf("buildLinuxBwrapCommand: %v", err)
	}
	if i := slices.Index(wrapped, webcred.Directory()); i < 1 || wrapped[i-1] != "--tmpfs" {
		t.Fatal("credential vault is visible")
	}
	if !slices.Contains(wrapped, "--unshare-net") {
		t.Fatalf("CRITICAL regression: Linux secure bwrap omitted --unshare-net when AllowedLocalURL was set: %v", wrapped)
	}
	if !slices.Contains(wrapped, evalOrAbs(sockDir)) {
		t.Fatalf("expected Unix socket directory %s to be bind-mounted into bwrap, got %v", evalOrAbs(sockDir), wrapped)
	}

	// Verify deniedRepo is masked with --tmpfs!
	masked := false
	realDenied := evalOrAbs(deniedRepo)
	for i := 0; i+1 < len(wrapped); i++ {
		if wrapped[i] == "--tmpfs" && (wrapped[i+1] == deniedRepo || wrapped[i+1] == realDenied) {
			masked = true
			break
		}
	}
	if !masked {
		t.Fatalf("expected deniedRepo %s to be masked by --tmpfs, got %v", deniedRepo, wrapped)
	}
}

func TestOpenNetworkRequiresIsolatedPublicEgress(t *testing.T) {
	binDir := t.TempDir()
	t.Setenv("PATH", binDir)
	if _, _, err := wrapOpenNetwork("bwrap", nil, ""); err == nil {
		t.Fatal("missing network isolation helper accepted")
	}
	if err := os.WriteFile(filepath.Join(binDir, "rootlesskit"), []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tmp := range []string{"", filepath.Join(binDir, strings.Repeat("long-path-", 16))} {
		cmd, argv, err := wrapOpenNetwork("bwrap", []string{"--", "delegate"}, tmp)
		want := []string{"TMPDIR=/tmp", filepath.Join(binDir, "rootlesskit"), "--net=slirp4netns", "--disable-host-loopback", "--copy-up=/etc", "--", "bwrap", "--cap-drop", "ALL"}
		if tmp == "" {
			want = append(want, "--unsetenv", "TMPDIR")
		} else {
			want = append(want, "--setenv", "TMPDIR", tmp)
		}
		want = append(want, "--", "delegate")
		if err != nil || cmd != "/usr/bin/env" || !slices.Equal(argv, want) {
			t.Fatalf("unexpected isolated network command: %s %v %v", cmd, argv, err)
		}
	}
}

func TestLinuxBwrapOpenZoneMasksEntireHostHomeEvenWhenWorkdirIsUnderHome(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	nestedWork := filepath.Join(fakeHome, "IdeaProjects", "nerv", "cells", "open-1")
	siblingSecret := filepath.Join(fakeHome, "IdeaProjects", "secret-repo")
	if err := os.MkdirAll(nestedWork, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(siblingSecret, 0o700); err != nil {
		t.Fatal(err)
	}
	runHome := t.TempDir()
	runTmp := t.TempDir()

	_, wrapped, err := buildLinuxBwrapCommand(
		"/usr/bin/bwrap",
		"/usr/bin/sh",
		[]string{"-c", "true"},
		evalOrAbs(nestedWork), evalOrAbs(runHome), evalOrAbs(runTmp),
		nil, nil,
		SandboxSpec{
			Workdir:     nestedWork,
			SandboxHome: runHome,
			SandboxTmp:  runTmp,
			Zone:        zone.Open,
		},
	)
	if err != nil {
		t.Fatalf("buildLinuxBwrapCommand: %v", err)
	}
	realFakeHome := evalOrAbs(fakeHome)
	homeTmpfsIdx := -1
	workBindIdx := -1
	for i := 0; i+1 < len(wrapped); i++ {
		if wrapped[i] == "--tmpfs" && wrapped[i+1] == realFakeHome {
			homeTmpfsIdx = i
		}
		if wrapped[i] == "--bind" && wrapped[i+1] == evalOrAbs(nestedWork) {
			workBindIdx = i
		}
	}
	if homeTmpfsIdx < 0 || workBindIdx <= homeTmpfsIdx {
		t.Fatalf("expected entire host HOME %s to be masked with --tmpfs BEFORE re-binding nested Workdir (preventing sibling ~/IdeaProjects leak), got %v", realFakeHome, wrapped)
	}
}

func TestSecureCloudHarnessesConstrainedToEgressProxyOnDarwinAndLinux(t *testing.T) {
	t.Parallel()
	// P1-1 & P1-3 regression: approved remote HTTPS endpoints on agy / claude / magi / codex MUST always
	// launch StartEndpointEgressProxy so:
	//   - macOS Seatbelt permits ONLY localhost:<proxyPort> (NEVER *:443 or localhost:*)
	//   - Linux bwrap --unshare-net bind-mounts ProxyUnixSocket AND starts the in-namespace relay!
	ep := zone.EndpointProfile{
		Name:              "gemini-cloud",
		Zone:              zone.Secure,
		BaseURL:           "https://generativelanguage.googleapis.com",
		ApprovedForSecure: true,
		AuthEnv:           "GEMINI_CORP_KEY",
	}
	pxy, err := StartEndpointEgressProxy(ep)
	if err != nil {
		t.Fatalf("StartEndpointEgressProxy: %v", err)
	}
	defer pxy.Close()

	work := t.TempDir()
	home := t.TempDir()
	runTmp := t.TempDir()
	spec := SandboxSpec{
		Workdir:              work,
		SandboxHome:          home,
		SandboxTmp:           runTmp,
		Zone:                 zone.Secure,
		AllowedLocalURL:      pxy.LocalTCPURL,
		ProxyUnixSocket:      pxy.UnixSocket,
		IsolateSecureNetwork: true,
	}

	profile := buildDarwinSeatbeltProfile(evalOrAbs(work), evalOrAbs(home), evalOrAbs(runTmp), "", nil, nil, spec)
	if strings.Contains(profile, `*:443`) || strings.Contains(profile, `localhost:*`) || strings.Contains(profile, `mDNSResponder`) {
		t.Fatalf("P1-1 regression: Darwin Seatbelt profile leaked broad network egress rules:\n%s", profile)
	}
	port := extractLoopbackPort(pxy.LocalTCPURL)
	if port == "" || !strings.Contains(profile, `(deny network-outbound)`) || !strings.Contains(profile, `localhost:`+port) {
		t.Fatalf("expected Darwin Seatbelt profile to restrict outbound strictly to localhost:%s, got:\n%s", port, profile)
	}

	for _, harnessBin := range []string{"/usr/local/bin/agy", "/usr/local/bin/claude", "/usr/local/bin/magi"} {
		_, wrapped, bErr := buildLinuxBwrapCommand(
			"/usr/bin/bwrap",
			harnessBin,
			[]string{"--version"},
			evalOrAbs(work), evalOrAbs(home), evalOrAbs(runTmp),
			nil, nil,
			spec,
		)
		if bErr != nil {
			t.Fatalf("buildLinuxBwrapCommand(%s): %v", harnessBin, bErr)
		}
		if !slices.Contains(wrapped, "--unshare-net") {
			t.Fatalf("P1-3 regression: Linux bwrap omitted --unshare-net for %s: %v", harnessBin, wrapped)
		}
		if !slices.Contains(wrapped, evalOrAbs(filepath.Dir(pxy.UnixSocket))) {
			t.Fatalf("P1-3 regression: Linux bwrap did not mount Unix socket dir for %s: %v", harnessBin, wrapped)
		}
		if !slices.Contains(wrapped, pxy.UnixSocket) && !slices.Contains(wrapped, "__internal-unix-relay") {
			// Either python3/socat passes pxy.UnixSocket directly in argv or nerv __internal-unix-relay passes it!
			foundSockArg := false
			for _, a := range wrapped {
				if strings.Contains(a, pxy.UnixSocket) {
					foundSockArg = true
					break
				}
			}
			if !foundSockArg {
				t.Fatalf("P1-3 regression: Linux bwrap did not wire in-namespace Unix relay for %s: %v", harnessBin, wrapped)
			}
		}
	}
}

func TestSecureHybridDefaultAllowsPublicInternetWhileIsolatingSecrets(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	home := t.TempDir()
	runTmp := t.TempDir()

	// 1. Default hybrid-zones secure mode (`IsolateSecureNetwork: false`) permits public internet outbound
	//    (no global `(deny network-outbound)` and no `--unshare-net`), while blocking arbitrary localhost ports
	//    when a proxy URL is active!
	spec := SandboxSpec{
		Workdir:         work,
		SandboxHome:     home,
		SandboxTmp:      runTmp,
		Zone:            zone.Secure,
		AllowedLocalURL: "http://127.0.0.1:54321",
	}
	profile := buildDarwinSeatbeltProfile(evalOrAbs(work), evalOrAbs(home), evalOrAbs(runTmp), "", nil, nil, spec)
	if strings.Contains(profile, "(deny network-outbound)\n") {
		t.Fatalf("expected default hybrid secure Seatbelt profile to allow public internet outbound, got:\n%s", profile)
	}
	if !strings.Contains(profile, `(deny network-outbound (remote ip "localhost:*"))`) || !strings.Contains(profile, `localhost:54321`) {
		t.Fatalf("expected hybrid secure Seatbelt profile with proxy to restrict localhost to proxy port, got:\n%s", profile)
	}
	_, wrapped, err := buildLinuxBwrapCommand("/usr/bin/bwrap", "/usr/local/bin/magi", []string{"--version"}, evalOrAbs(work), evalOrAbs(home), evalOrAbs(runTmp), nil, nil, spec)
	if err != nil {
		t.Fatalf("buildLinuxBwrapCommand: %v", err)
	}
	if slices.Contains(wrapped, "--unshare-net") {
		t.Fatalf("expected default hybrid secure bwrap to allow public internet (no --unshare-net), got %v", wrapped)
	}

	// 2. Host GITHUB_TOKEN and AWS_SECRET_ACCESS_KEY remain stripped from child environment!
	sanitized := BuildSanitizedEnv([]string{"PATH=/usr/bin", "GITHUB_TOKEN=ghp_secret", "AWS_SECRET_ACCESS_KEY=aws_secret"}, home, runTmp, zone.Secure, zone.EndpointProfile{}, "", "", nil)
	for _, kv := range sanitized {
		if strings.HasPrefix(kv, "GITHUB_TOKEN=") || strings.HasPrefix(kv, "AWS_SECRET_ACCESS_KEY=") {
			t.Fatalf("host secret leaked into child env: %s", kv)
		}
	}

	// 3. Magi config builder disables nested sandbox (`sandbox = "full"`) when outer macOS Seatbelt is active!
	cfgTOML := buildMagiSandboxConfigTOML("model = \"codex-default\"\nbase_url = \"http://localhost:11434/v1\"\n", true, false)
	if !strings.Contains(cfgTOML, `sandbox = "full"`) || !strings.Contains(cfgTOML, `model = "codex-default"`) {
		t.Fatalf("expected buildMagiSandboxConfigTOML to set sandbox=full while preserving host config, got:\n%s", cfgTOML)
	}
}

func TestMagiProviderSelectionAndSubCLICredentialStaging(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	if err := os.MkdirAll(filepath.Join(fakeHome, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(fakeHome, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fakeHome, ".codex", "config.toml"), []byte("model_provider = \"codex_lb\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fakeHome, ".codex", "auth.json"), []byte(`{"token":"t"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fakeHome, ".claude.json"), []byte(`{"oauthAccount":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fakeHome, ".claude", "settings.json"), []byte(`{"theme":"dark"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fakeHome, ".claude", ".credentials.json"), []byte(`{"claudeAiOauth":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	sandboxHome := t.TempDir()
	allowKeychain := StageNativeHarnessCredentials("magi", sandboxHome)
	if allowKeychain {
		t.Fatalf("expected StageNativeHarnessCredentials(magi) to keep host Keychain blocked (staging ephemeral sandbox keychain instead)")
	}
	// Verify BuildSanitizedEnv injects USER and LOGNAME even when launchd omits them from parentEnv!
	launchdEnv := BuildSanitizedEnv([]string{"PATH=/usr/bin:/bin"}, sandboxHome, sandboxHome, zone.Secure, zone.EndpointProfile{}, "", "", nil)
	hasUserEnv := slices.ContainsFunc(launchdEnv, func(kv string) bool { return strings.HasPrefix(kv, "USER=") && len(kv) > len("USER=") })
	hasLognameEnv := slices.ContainsFunc(launchdEnv, func(kv string) bool { return strings.HasPrefix(kv, "LOGNAME=") && len(kv) > len("LOGNAME=") })
	if !hasUserEnv || !hasLognameEnv {
		t.Fatalf("expected USER and LOGNAME populated under launchd-like empty env, got %v", launchdEnv)
	}
	for _, rel := range []string{
		".codex/config.toml",
		".codex/auth.json",
		".claude.json",
		".claude/settings.json",
		".claude/.credentials.json",
	} {
		if _, err := os.Stat(filepath.Join(sandboxHome, rel)); err != nil {
			t.Fatalf("expected %s staged in sandboxHome for magi: %v", rel, err)
		}
	}
	scrubEphemeralSessionSecrets(sandboxHome, false)
	for _, rel := range []string{
		".codex/config.toml",
		".codex/auth.json",
		".claude.json",
		".claude/settings.json",
		".claude/.credentials.json",
	} {
		if _, err := os.Stat(filepath.Join(sandboxHome, rel)); !os.IsNotExist(err) {
			t.Fatalf("expected %s scrubbed from sandboxHome, got err=%v", rel, err)
		}
	}

	baseHostTOML := strings.Join([]string{
		`base_url = "http://localhost:11434/v1"`,
		`model = "codex-default"`,
		``,
		`[plugins.claudecode]`,
		`enabled = true`,
		``,
		`[plugins.codex]`,
		`defer_to_claude = false`,
		`enabled = true`,
		``,
		`[plugins.antigravity]`,
		`defer_to_claude = false`,
		`enabled = true`,
		``,
		`[llm.profiles.Test]`,
		`model = "gpt-oss:20b"`,
		`base_url = "http://localhost:11434/v1"`,
	}, "\n")

	// 1. Bare "claudecode" strips `-model claudecode`, drops root `model = "codex-default"`, keeps `[llm.profiles.Test]` model,
	//    and enables only `[plugins.claudecode]`!
	argv1, prov1, mod1 := extractAndRewriteMagiModelArg([]string{"-p", "-", "-output", "json", "-model", "claudecode"})
	if prov1 != "claudecode" || mod1 != "" || slices.Contains(argv1, "-model") {
		t.Fatalf("unexpected rewrite for bare claudecode: argv=%v prov=%q mod=%q", argv1, prov1, mod1)
	}
	toml1 := buildMagiSandboxConfigTOMLWithProvider(baseHostTOML, true, true, prov1, mod1)
	if strings.Contains(toml1, `model = "codex-default"`) {
		t.Fatalf("expected root codex-default removed when claudecode selected:\n%s", toml1)
	}
	if !strings.Contains(toml1, `model = "gpt-oss:20b"`) {
		t.Fatalf("expected [llm.profiles.Test] model preserved:\n%s", toml1)
	}
	if !strings.Contains(toml1, "[plugins.claudecode]\nenabled = true") || !strings.Contains(toml1, "[plugins.codex]\nenabled = false") {
		t.Fatalf("expected claudecode enabled and codex disabled:\n%s", toml1)
	}

	// 2. "claudecode/sonnet" rewrites `-model claudecode/sonnet` -> `-model sonnet` and sets `model = "sonnet"` on claudecode!
	argv2, prov2, mod2 := extractAndRewriteMagiModelArg([]string{"-p", "-", "-model", "claudecode/sonnet"})
	if prov2 != "claudecode" || mod2 != "sonnet" || !slices.Equal(argv2, []string{"-p", "-", "-model", "sonnet"}) {
		t.Fatalf("unexpected rewrite for claudecode/sonnet: argv=%v prov=%q mod=%q", argv2, prov2, mod2)
	}
	toml2 := buildMagiSandboxConfigTOMLWithProvider(baseHostTOML, false, false, prov2, mod2)
	if !strings.Contains(toml2, "[plugins.claudecode]\nenabled = true\nmodel = \"sonnet\"") {
		t.Fatalf("expected claudecode model=sonnet:\n%s", toml2)
	}

	// 3. Sanitize plugin-data store strips shim_port and persisted overrides while keeping spend/window metadata!
	sanitizedStore := string(sanitizeMagiShimPluginStore("claudecode.json", []byte(`{"shim_port":53345,"enabled":false,"defer_to_claude":false,"learned_windows":{"opus":1000000}}`)))
	if strings.Contains(sanitizedStore, "shim_port") || strings.Contains(sanitizedStore, "enabled") || !strings.Contains(sanitizedStore, "learned_windows") {
		t.Fatalf("unexpected sanitized plugin store: %s", sanitizedStore)
	}

	// 4. Display-style provider/model identifiers (spaces and parentheses) pass validation while leading dashes are rejected!
	if err := ValidateModelName("antigravity/Gemini 4 Neon (High)"); err != nil {
		t.Fatalf("expected display-style provider/model to pass ValidateModelName, got %v", err)
	}
	if err := ValidateModelName("--dangerously-skip-permissions"); err == nil {
		t.Fatalf("expected flag-like model identifier to be rejected")
	}
	argv3, prov3, mod3 := extractAndRewriteMagiModelArg([]string{"-p", "-", "-model", "antigravity/Gemini 4 Neon (High)"})
	if prov3 != "antigravity" || mod3 != "Gemini 4 Neon (High)" || !slices.Equal(argv3, []string{"-p", "-", "-model", "Gemini 4 Neon (High)"}) {
		t.Fatalf("unexpected rewrite for antigravity display model: argv=%v prov=%q mod=%q", argv3, prov3, mod3)
	}
}
