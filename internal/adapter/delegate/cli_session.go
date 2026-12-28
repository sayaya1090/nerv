package delegate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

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
		// Only the coordinator reads the policy and grants. The CLI receives
		// just its selected rule in the isolated session home.
		paths = append(paths, filepath.Join(absState, "seat-memory"))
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
