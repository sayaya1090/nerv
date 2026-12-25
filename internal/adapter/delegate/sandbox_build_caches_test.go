package delegate

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

func envListToMap(env []string) map[string]string {
	m := make(map[string]string, len(env))
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			m[k] = v
		}
	}
	return m
}

func TestPrepareSandboxBuildCaches_SecureZoneWiresReadOnlyHostCachesAndWritableGradleHome(t *testing.T) {
	t.Parallel()

	sandboxHome := t.TempDir()
	hostHome := t.TempDir()

	// Seed simulated host caches.
	hostGradleCaches := filepath.Join(hostHome, ".gradle", "caches")
	hostDistHash := filepath.Join(hostHome, ".gradle", "wrapper", "dists", "gradle-8.10.2-bin", "abc123")
	hostDistUnpacked := filepath.Join(hostDistHash, "gradle-8.10.2")
	hostPW := filepath.Join(hostHome, "Library", "Caches", "ms-playwright")
	hostGoMod := filepath.Join(hostHome, "go", "pkg", "mod")

	for _, dir := range []string{hostGradleCaches, hostDistUnpacked, hostPW, hostGoMod} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(hostDistHash, "gradle-8.10.2-bin.zip"), []byte("zip"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hostDistHash, "gradle-8.10.2-bin.zip.ok"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	// Host .lck and .part files must NOT be copied/symlinked into sandboxHome.
	if err := os.WriteFile(filepath.Join(hostDistHash, "gradle-8.10.2-bin.zip.lck"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hostDistHash, "gradle-8.10.2-bin.zip.part"), []byte("partial"), 0o644); err != nil {
		t.Fatal(err)
	}

	envExtras, readPaths := prepareSandboxBuildCaches(sandboxHome, hostHome, "darwin", zone.Secure, func(string) string { return "" })
	envMap := envListToMap(envExtras)

	wantGradleHome := filepath.Join(sandboxHome, ".gradle")
	wantGoCache := filepath.Join(sandboxHome, ".cache", "go-build")
	if envMap["GRADLE_USER_HOME"] != wantGradleHome {
		t.Fatalf("GRADLE_USER_HOME = %q, want %q", envMap["GRADLE_USER_HOME"], wantGradleHome)
	}
	if envMap["GOCACHE"] != wantGoCache {
		t.Fatalf("GOCACHE = %q, want %q", envMap["GOCACHE"], wantGoCache)
	}
	if envMap["GRADLE_RO_DEP_CACHE"] != hostGradleCaches {
		t.Fatalf("GRADLE_RO_DEP_CACHE = %q, want %q", envMap["GRADLE_RO_DEP_CACHE"], hostGradleCaches)
	}
	if envMap["PLAYWRIGHT_BROWSERS_PATH"] != hostPW {
		t.Fatalf("PLAYWRIGHT_BROWSERS_PATH = %q, want %q", envMap["PLAYWRIGHT_BROWSERS_PATH"], hostPW)
	}
	if envMap["GOMODCACHE"] != hostGoMod {
		t.Fatalf("GOMODCACHE = %q, want %q", envMap["GOMODCACHE"], hostGoMod)
	}

	// Verify read-only subpaths include all host caches.
	hostWrapperDists := filepath.Join(hostHome, ".gradle", "wrapper", "dists")
	for _, wantPath := range []string{hostGradleCaches, hostWrapperDists, hostPW, hostGoMod} {
		if !slices.Contains(readPaths, wantPath) {
			t.Fatalf("readSubpaths %v missing %q", readPaths, wantPath)
		}
	}

	// Verify staged wrapper dist allows creating a writable .lck inside sandboxHome
	// without touching host ~/.gradle/wrapper/dists.
	stagedHash := filepath.Join(wantGradleHome, "wrapper", "dists", "gradle-8.10.2-bin", "abc123")
	if _, err := os.Stat(filepath.Join(stagedHash, "gradle-8.10.2-bin.zip.ok")); err != nil {
		t.Fatalf("expected copied .ok marker in staged wrapper dist: %v", err)
	}
	linkTarget, err := os.Readlink(filepath.Join(stagedHash, "gradle-8.10.2"))
	if err != nil || linkTarget != hostDistUnpacked {
		t.Fatalf("expected symlink to unpacked dist %q, got %q (err=%v)", hostDistUnpacked, linkTarget, err)
	}
	if _, err := os.Lstat(filepath.Join(stagedHash, "gradle-8.10.2-bin.zip.lck")); !os.IsNotExist(err) {
		t.Fatalf("host .lck file must not be staged into sandboxHome")
	}
	if _, err := os.Lstat(filepath.Join(stagedHash, "gradle-8.10.2-bin.zip.part")); !os.IsNotExist(err) {
		t.Fatalf("host .part file must not be staged into sandboxHome")
	}
	// Simulate Gradle wrapper creating its own .lck file inside sandboxHome.
	if err := os.WriteFile(filepath.Join(stagedHash, "gradle-8.10.2-bin.zip.lck"), []byte("lock"), 0o600); err != nil {
		t.Fatalf("failed to create writable .lck in sandboxHome: %v", err)
	}
}

func TestPrepareSandboxBuildCaches_OpenZoneIsolatesAllHostCaches(t *testing.T) {
	t.Parallel()

	sandboxHome := t.TempDir()
	hostHome := t.TempDir()

	// Seed host caches that exist on disk; open zone MUST ignore all of them.
	for _, dir := range []string{
		filepath.Join(hostHome, ".gradle", "caches"),
		filepath.Join(hostHome, ".gradle", "wrapper", "dists", "gradle-8.10.2-bin", "abc123", "gradle-8.10.2"),
		filepath.Join(hostHome, "Library", "Caches", "ms-playwright"),
		filepath.Join(hostHome, "go", "pkg", "mod"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	envExtras, readPaths := prepareSandboxBuildCaches(sandboxHome, hostHome, "darwin", zone.Open, func(k string) string {
		if k == "PLAYWRIGHT_BROWSERS_PATH" {
			return filepath.Join(hostHome, "Library", "Caches", "ms-playwright")
		}
		if k == "GOMODCACHE" {
			return filepath.Join(hostHome, "go", "pkg", "mod")
		}
		return ""
	})
	envMap := envListToMap(envExtras)

	if len(readPaths) != 0 {
		t.Fatalf("open zone must not expose any host readSubpaths, got %v", readPaths)
	}
	for _, forbidden := range []string{"GRADLE_RO_DEP_CACHE", "PLAYWRIGHT_BROWSERS_PATH", "GOMODCACHE"} {
		if v, ok := envMap[forbidden]; ok {
			t.Fatalf("open zone must not expose %s (got %q)", forbidden, v)
		}
	}
	if envMap["GRADLE_USER_HOME"] != filepath.Join(sandboxHome, ".gradle") {
		t.Fatalf("open zone should still isolate GRADLE_USER_HOME inside sandboxHome, got %q", envMap["GRADLE_USER_HOME"])
	}
	if envMap["GOCACHE"] != filepath.Join(sandboxHome, ".cache", "go-build") {
		t.Fatalf("open zone should still isolate GOCACHE inside sandboxHome, got %q", envMap["GOCACHE"])
	}
	// Ensure no wrapper dists were staged into open-zone sandboxHome.
	if _, err := os.Stat(filepath.Join(sandboxHome, ".gradle", "wrapper")); !os.IsNotExist(err) {
		t.Fatalf("open zone must not stage host gradle wrapper dists")
	}
}

func TestPrepareSandboxBuildCaches_LinuxAndEnvOverrides(t *testing.T) {
	t.Parallel()

	sandboxHome := t.TempDir()
	hostHome := t.TempDir()
	customPW := t.TempDir()
	linuxPW := filepath.Join(hostHome, ".cache", "ms-playwright")
	if err := os.MkdirAll(linuxPW, 0o755); err != nil {
		t.Fatal(err)
	}

	// Default Linux path when env var is unset.
	envLinux, readsLinux := prepareSandboxBuildCaches(sandboxHome, hostHome, "linux", zone.Secure, func(string) string { return "" })
	if envListToMap(envLinux)["PLAYWRIGHT_BROWSERS_PATH"] != linuxPW {
		t.Fatalf("expected Linux playwright cache %q, got %q", linuxPW, envListToMap(envLinux)["PLAYWRIGHT_BROWSERS_PATH"])
	}
	if !slices.Contains(readsLinux, linuxPW) {
		t.Fatalf("expected %q in readSubpaths %v", linuxPW, readsLinux)
	}

	// Explicit env override takes precedence.
	envOverride, readsOverride := prepareSandboxBuildCaches(sandboxHome, hostHome, "linux", zone.Secure, func(k string) string {
		if k == "PLAYWRIGHT_BROWSERS_PATH" {
			return customPW
		}
		return ""
	})
	if envListToMap(envOverride)["PLAYWRIGHT_BROWSERS_PATH"] != customPW {
		t.Fatalf("expected override playwright cache %q, got %q", customPW, envListToMap(envOverride)["PLAYWRIGHT_BROWSERS_PATH"])
	}
	if !slices.Contains(readsOverride, customPW) {
		t.Fatalf("expected %q in readSubpaths %v", customPW, readsOverride)
	}
}

func TestMergeEnvVars_OverridesExistingKeys(t *testing.T) {
	t.Parallel()
	base := []string{"PATH=/usr/bin", "GRADLE_USER_HOME=/host/.gradle", "GOCACHE=/host/gocache", "FOO=bar"}
	merged := mergeEnvVars(base, []string{"GRADLE_USER_HOME=/sb/.gradle", "GOCACHE=/sb/gocache", "GRADLE_RO_DEP_CACHE=/host/.gradle/caches"})
	m := envListToMap(merged)
	if m["GRADLE_USER_HOME"] != "/sb/.gradle" || m["GOCACHE"] != "/sb/gocache" || m["GRADLE_RO_DEP_CACHE"] != "/host/.gradle/caches" || m["FOO"] != "bar" {
		t.Fatalf("unexpected merged env: %v", merged)
	}
	count := 0
	for _, kv := range merged {
		if strings.HasPrefix(kv, "GRADLE_USER_HOME=") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected exactly one GRADLE_USER_HOME entry, got %d in %v", count, merged)
	}
}

func TestSeatbeltProfile_BuildCacheSubpathsAreReadOnly(t *testing.T) {
	t.Parallel()
	sandboxHome := evalOrAbs(t.TempDir())
	sandboxTmp := evalOrAbs(t.TempDir())
	workdir := evalOrAbs(t.TempDir())
	hostGradleCaches := filepath.Join(t.TempDir(), ".gradle", "caches")
	if err := os.MkdirAll(hostGradleCaches, 0o755); err != nil {
		t.Fatal(err)
	}
	spec := SandboxSpec{
		Workdir:             workdir,
		SandboxHome:         sandboxHome,
		SandboxTmp:          sandboxTmp,
		Zone:                zone.Secure,
		AllowedReadSubpaths: []string{hostGradleCaches},
	}
	profile := buildDarwinSeatbeltProfile(workdir, sandboxHome, sandboxTmp, "", nil, nil, spec)
	realCache := evalOrAbs(hostGradleCaches)
	wantRead := `(allow file-read* (subpath "` + realCache + `"))`
	forbidWrite := `(allow file-write* (subpath "` + realCache + `"))`
	if !strings.Contains(profile, wantRead) {
		t.Fatalf("expected %s in seatbelt profile", wantRead)
	}
	if strings.Contains(profile, forbidWrite) {
		t.Fatalf("host cache %q MUST NOT be granted file-write* in seatbelt profile", realCache)
	}
}
