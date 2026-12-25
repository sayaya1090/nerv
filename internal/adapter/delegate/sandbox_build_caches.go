package delegate

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

// PrepareSandboxBuildCaches configures writable per-session build caches inside
// sandboxHome (GRADLE_USER_HOME, GOCACHE) and, for zone.Secure only, exposes
// existing host read-only build/test caches so agents can run Gradle/GWT builds,
// Go package tests, and Playwright smoke tests inside the OS sandbox without
// writing to host directories.
//
// Security invariants:
//   - Host cache directories are NEVER made writable; they are only returned as
//     read-only AllowedReadSubpaths (and referenced via read-only cache vars or
//     staged symlinks for Gradle wrapper distributions).
//   - zone.Open NEVER receives any host cache paths, symlinks, or read subpaths.
func PrepareSandboxBuildCaches(sandboxHome string, z zone.Zone) (envExtras []string, readSubpaths []string) {
	hostHome, _ := os.UserHomeDir()
	return prepareSandboxBuildCaches(sandboxHome, hostHome, runtime.GOOS, z, os.Getenv)
}

func prepareSandboxBuildCaches(sandboxHome, hostHome, goos string, z zone.Zone, lookupEnv func(string) string) ([]string, []string) {
	sandboxHome = strings.TrimSpace(sandboxHome)
	if sandboxHome == "" {
		return nil, nil
	}
	if lookupEnv == nil {
		lookupEnv = func(string) string { return "" }
	}

	// Always isolate writable Gradle user home and Go build cache inside sandboxHome.
	// On macOS, Java's user.home reads /etc/passwd instead of $HOME, so setting
	// GRADLE_USER_HOME explicitly prevents ./gradlew from attempting to create
	// *.lck files inside the read-only host ~/.gradle directory.
	gradleHome := filepath.Join(sandboxHome, ".gradle")
	_ = os.MkdirAll(gradleHome, 0o700)
	goBuildCache := filepath.Join(sandboxHome, ".cache", "go-build")
	_ = os.MkdirAll(goBuildCache, 0o700)

	envExtras := []string{
		"GRADLE_USER_HOME=" + gradleHome,
		"GOCACHE=" + goBuildCache,
	}

	// Open zone must never see host caches or host filesystem paths.
	if z != zone.Secure {
		return envExtras, nil
	}

	hostHome = strings.TrimSpace(hostHome)
	var readSubpaths []string
	seenRead := make(map[string]struct{})
	addReadPath := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		clean := filepath.Clean(p)
		if _, dup := seenRead[clean]; dup {
			return
		}
		seenRead[clean] = struct{}{}
		readSubpaths = append(readSubpaths, clean)
	}

	// 1. Gradle read-only dependency cache (official Gradle feature; zero write locks on host).
	if hostHome != "" {
		hostGradleCaches := filepath.Join(hostHome, ".gradle", "caches")
		if dirExists(hostGradleCaches) {
			envExtras = append(envExtras, "GRADLE_RO_DEP_CACHE="+hostGradleCaches)
			addReadPath(hostGradleCaches)
		}

		// 2. Pre-downloaded Gradle wrapper distributions: stage writable hash dirs in
		// sandboxHome with symlinks to host unpacked dists and copied .ok markers so
		// org.gradle.wrapper.Install creates its .lck file in sandboxHome without
		// touching host ~/.gradle/wrapper/dists.
		hostWrapperDists := filepath.Join(hostHome, ".gradle", "wrapper", "dists")
		if dirExists(hostWrapperDists) {
			stageGradleWrapperDists(hostWrapperDists, filepath.Join(gradleHome, "wrapper", "dists"))
			addReadPath(hostWrapperDists)
		}
	}

	// 3. Playwright browser binaries (read-only).
	pwDir := strings.TrimSpace(lookupEnv("PLAYWRIGHT_BROWSERS_PATH"))
	if pwDir == "" && hostHome != "" {
		if goos == "darwin" {
			pwDir = filepath.Join(hostHome, "Library", "Caches", "ms-playwright")
		} else {
			pwDir = filepath.Join(hostHome, ".cache", "ms-playwright")
		}
	}
	if pwDir != "" && dirExists(pwDir) {
		envExtras = append(envExtras, "PLAYWRIGHT_BROWSERS_PATH="+pwDir)
		addReadPath(pwDir)
	}

	// 4. Go module cache (read-only fallback for offline/cached go test).
	goModCache := strings.TrimSpace(lookupEnv("GOMODCACHE"))
	if goModCache == "" {
		if gopath := strings.TrimSpace(lookupEnv("GOPATH")); gopath != "" {
			if parts := filepath.SplitList(gopath); len(parts) > 0 && strings.TrimSpace(parts[0]) != "" {
				goModCache = filepath.Join(strings.TrimSpace(parts[0]), "pkg", "mod")
			}
		}
	}
	if goModCache == "" && hostHome != "" {
		goModCache = filepath.Join(hostHome, "go", "pkg", "mod")
	}
	if goModCache != "" && dirExists(goModCache) {
		envExtras = append(envExtras, "GOMODCACHE="+goModCache)
		addReadPath(goModCache)
	}

	return envExtras, readSubpaths
}

// stageGradleWrapperDists mirrors host ~/.gradle/wrapper/dists/<dist>/<hash>/
// into sandboxHome as real writable directories containing:
//   - copied 0-byte *.ok markers (so Gradle wrapper treats the dist as already installed)
//   - symlinks to unpacked distribution directories and *.zip archives
//   - NO *.lck or *.part files (Gradle wrapper creates fresh .lck files inside sandboxHome)
func stageGradleWrapperDists(hostDistsDir, sandboxDistsDir string) {
	distEntries, err := os.ReadDir(hostDistsDir)
	if err != nil {
		return
	}
	for _, distEnt := range distEntries {
		if !distEnt.IsDir() {
			continue
		}
		hostDistPath := filepath.Join(hostDistsDir, distEnt.Name())
		hashEntries, err := os.ReadDir(hostDistPath)
		if err != nil {
			continue
		}
		for _, hashEnt := range hashEntries {
			if !hashEnt.IsDir() {
				continue
			}
			hostHashPath := filepath.Join(hostDistPath, hashEnt.Name())
			sandboxHashPath := filepath.Join(sandboxDistsDir, distEnt.Name(), hashEnt.Name())
			if err := os.MkdirAll(sandboxHashPath, 0o700); err != nil {
				continue
			}
			items, err := os.ReadDir(hostHashPath)
			if err != nil {
				continue
			}
			for _, item := range items {
				name := item.Name()
				if strings.HasSuffix(name, ".lck") || strings.HasSuffix(name, ".part") {
					continue
				}
				hostItem := filepath.Join(hostHashPath, name)
				sandboxItem := filepath.Join(sandboxHashPath, name)
				if strings.HasSuffix(name, ".ok") {
					// Create an empty marker file in sandboxHome if missing.
					if _, statErr := os.Lstat(sandboxItem); os.IsNotExist(statErr) {
						_ = os.WriteFile(sandboxItem, nil, 0o600)
					}
					continue
				}
				if _, statErr := os.Lstat(sandboxItem); os.IsNotExist(statErr) {
					_ = os.Symlink(hostItem, sandboxItem)
				}
			}
		}
	}
}

func dirExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

// mergeEnvVars merges overrides into base, replacing any existing entry with
// the same key (exact case match) while preserving order for other keys.
func mergeEnvVars(base, overrides []string) []string {
	if len(overrides) == 0 {
		return base
	}
	overrideKeys := make(map[string]struct{}, len(overrides))
	for _, kv := range overrides {
		if idx := strings.IndexByte(kv, '='); idx > 0 {
			overrideKeys[kv[:idx]] = struct{}{}
		}
	}
	out := make([]string, 0, len(base)+len(overrides))
	for _, kv := range base {
		if idx := strings.IndexByte(kv, '='); idx > 0 {
			if _, replaced := overrideKeys[kv[:idx]]; replaced {
				continue
			}
		}
		out = append(out, kv)
	}
	return append(out, overrides...)
}
