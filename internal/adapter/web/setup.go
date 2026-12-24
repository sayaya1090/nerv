package web

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/adapter/engine"
	"github.com/sayaya1090/nerv/internal/adapter/nodecatalog"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/a2a"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

const (
	setupTokenHeader   = "X-Nerv-Setup-Token"
	setupTokenFilename = "initial-setup-token"
)

// initSetupBootstrap enables Jenkins-style one-time bootstrap mode whenever ConfigPath
// is configured and the nerv.toml file does not yet exist on disk.
func (s *Server) initSetupBootstrap(cfg Config) error {
	s.setupStateDir = strings.TrimSpace(cfg.StateDir)
	cfgPath := strings.TrimSpace(cfg.ConfigPath)
	if cfgPath == "" {
		return nil
	}
	if _, err := os.Stat(cfgPath); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return nil
	}
	if !cfg.EnableBootstrap {
		return nil
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return fmt.Errorf("generate initial setup token: %w", err)
	}
	tok := hex.EncodeToString(raw)
	s.setupMu.Lock()
	s.setupRequired = true
	s.setupToken = tok
	if s.setupStateDir != "" {
		tokenFile := filepath.Join(s.setupStateDir, setupTokenFilename)
		if mkErr := os.MkdirAll(s.setupStateDir, 0o700); mkErr == nil {
			if wErr := os.WriteFile(tokenFile, []byte(tok+"\n"), 0o600); wErr == nil {
				s.setupTokenFile = tokenFile
			}
		}
	}
	s.setupMu.Unlock()
	return nil
}

// IsSetupRequired reports whether this server is currently in initial zero-config bootstrap mode.
func (s *Server) IsSetupRequired() bool {
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	return s.setupRequired
}

// InitialSetupToken returns the one-time setup unlock token while bootstrap mode is active,
// or an empty string once setup has completed or was not required.
func (s *Server) InitialSetupToken() string {
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	if !s.setupRequired {
		return ""
	}
	return s.setupToken
}

// SetupTokenFile returns the path of the persisted 0600 initial-setup-token file when active.
func (s *Server) SetupTokenFile() string {
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	if !s.setupRequired {
		return ""
	}
	return s.setupTokenFile
}

func (s *Server) verifySetupToken(candidate string) bool {
	clean := strings.TrimSpace(candidate)
	if clean == "" {
		return false
	}
	s.setupMu.Lock()
	active := s.setupRequired
	expected := s.setupToken
	s.setupMu.Unlock()
	if !active || expected == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(clean), []byte(expected)) == 1
}

func (s *Server) completeBootstrap() {
	s.setupMu.Lock()
	s.setupRequired = false
	s.setupToken = ""
	tokenFile := s.setupTokenFile
	s.setupTokenFile = ""
	s.setupMu.Unlock()
	if tokenFile != "" {
		_ = os.Remove(tokenFile)
	}
}

func (s *Server) authorizeSetupOrManager(r *http.Request) (isInitial bool, ok bool) {
	if s.IsSetupRequired() {
		tok := strings.TrimSpace(r.Header.Get(setupTokenHeader))
		if s.verifySetupToken(tok) {
			return true, true
		}
		if s.authenticate(r) == privSecureManager {
			return true, true
		}
		return true, false
	}
	return false, s.authenticate(r) == privSecureManager
}

func (s *Server) registerSetupRoutes() {
	s.mux.HandleFunc("GET /api/setup/status", s.handleSetupStatus)
	s.mux.HandleFunc("POST /api/setup/unlock", s.handleSetupUnlock)
	s.mux.HandleFunc("GET /api/setup/discover", s.handleSetupDiscover)
	s.mux.HandleFunc("POST /api/setup/analyze", s.handleSetupAnalyze)
	s.mux.HandleFunc("POST /api/setup/chat", s.handleSetupChat)
	s.mux.HandleFunc("POST /api/setup/apply", s.handleSetupApply)
	s.mux.HandleFunc("POST /api/workspaces/provision", s.handleWorkspaceProvision)
}

func (s *Server) handleSetupStatus(w http.ResponseWriter, _ *http.Request) {
	req := s.IsSetupRequired()
	mode := "ready"
	if req {
		mode = "initial"
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"setup_required": req,
		"mode":           mode,
	})
}

func (s *Server) handleSetupUnlock(w http.ResponseWriter, r *http.Request) {
	if !s.IsSetupRequired() {
		writeJSONError(w, http.StatusNotFound, "initial setup is already completed")
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if !s.verifySetupToken(req.Token) {
		writeJSONError(w, http.StatusUnauthorized, "invalid initial setup token")
		return
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"unlocked":    true,
		"setup_token": strings.TrimSpace(req.Token),
		"mode":        "initial",
	})
}

type discoveredHarness struct {
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
	Binary    string `json:"binary,omitempty"`
}

func discoverHostEnvironment() (harnesses []discoveredHarness, recommended string, tools map[string]bool) {
	candidates := []string{"agy", "claude", "codex", "magi", "opencode"}
	harnesses = make([]discoveredHarness, 0, len(candidates))
	for _, name := range candidates {
		bin, err := exec.LookPath(name)
		inst := err == nil && bin != ""
		harnesses = append(harnesses, discoveredHarness{
			Name:      name,
			Installed: inst,
			Binary:    bin,
		})
		if inst && recommended == "" {
			recommended = name
		}
	}
	tools = map[string]bool{
		"git": func() bool { _, e := exec.LookPath("git"); return e == nil }(),
		"gh":  func() bool { _, e := exec.LookPath("gh"); return e == nil }(),
	}
	return harnesses, recommended, tools
}

func (s *Server) savedProvisioningAgent() config.SetupProfile {
	cfgPath := s.effectiveConfigPath()
	if strings.TrimSpace(cfgPath) == "" {
		return config.SetupProfile{}
	}
	cfg, err := config.Load(cfgPath)
	if err != nil || cfg == nil {
		return config.SetupProfile{}
	}
	return config.SetupProfile{
		ProvisioningHarness: strings.TrimSpace(cfg.Setup.ProvisioningHarness),
		ProvisioningModel:   strings.TrimSpace(cfg.Setup.ProvisioningModel),
	}
}

func (s *Server) handleSetupDiscover(w http.ResponseWriter, r *http.Request) {
	isInitial, ok := s.authorizeSetupOrManager(r)
	if !ok {
		writeJSONError(w, http.StatusForbidden, "setup token or node administrator required")
		return
	}
	harnesses, recommended, tools := discoverHostEnvironment()
	savedAgent := s.savedProvisioningAgent()
	if savedAgent.ProvisioningHarness != "" {
		recommended = savedAgent.ProvisioningHarness
	}
	mode := "workspace"
	if isInitial {
		mode = "initial"
	}
	var existingRepos []string
	var existingConns []string
	var existingSeats []string
	var existingWorkspaces []string
	if s.svc != nil {
		existingRepos = s.svc.ConfiguredRepoIDs(zone.Secure)
		if conns, err := s.svc.ListConnectors(zone.Secure); err == nil {
			for _, c := range conns {
				existingConns = append(existingConns, c.Name)
			}
			slices.Sort(existingConns)
		}
		if seats, err := s.svc.ListSeats(r.Context(), zone.Secure); err == nil {
			for id := range seats {
				existingSeats = append(existingSeats, id)
			}
			slices.Sort(existingSeats)
		}
		for _, ws := range s.svc.Workspaces() {
			existingWorkspaces = append(existingWorkspaces, ws.ID)
		}
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"mode":                mode,
		"harnesses":           harnesses,
		"recommended_harness": recommended,
		"provisioning_agent":  savedAgent,
		"tools":               tools,
		"existing_repos":      existingRepos,
		"existing_connectors": existingConns,
		"existing_seats":      existingSeats,
		"existing_workspaces": existingWorkspaces,
	})
}

type setupRepoAnalysis struct {
	Path              string                `json:"path"`
	RepoID            string                `json:"repo_id"`
	WorkspaceID       string                `json:"workspace_id"`
	WorkspaceName     string                `json:"workspace_name"`
	GitRemote         string                `json:"git_remote,omitempty"`
	GitHubRepo        string                `json:"github_repo,omitempty"`
	Workflows         []string              `json:"workflows,omitempty"`
	Stacks            []string              `json:"stacks,omitempty"`
	SuggestedDraft    provisionPlanRequest  `json:"suggested_draft"`
}

var (
	githubHTTPSRe = regexp.MustCompile(`github\.com[:/]([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+?)(?:\.git)?$`)
	pathExtractRe = regexp.MustCompile(`(?:^|\s)((?:/|~/)[A-Za-z0-9._~/-]+)`)
)

func expandUserHomePath(raw string) string {
	p := strings.TrimSpace(raw)
	if strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil && h != "" {
			return filepath.Join(h, strings.TrimPrefix(p, "~/"))
		}
	}
	return p
}

func slugifyID(raw, fallback string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return fallback
	}
	if len(out) > 40 {
		out = strings.TrimRight(out[:40], "-")
	}
	return out
}

func analyzeLocalRepoForSetup(rawPath, preferredHarness string) (setupRepoAnalysis, error) {
	expanded := expandUserHomePath(rawPath)
	if expanded == "" {
		return setupRepoAnalysis{}, errors.New("repo_path is required")
	}
	absPath, err := filepath.Abs(expanded)
	if err != nil {
		return setupRepoAnalysis{}, err
	}
	fi, err := os.Stat(absPath)
	if err != nil || !fi.IsDir() {
		return setupRepoAnalysis{}, fmt.Errorf("directory not accessible: %s", rawPath)
	}
	base := filepath.Base(absPath)
	repoID := slugifyID(base, "app")
	wsID := repoID
	wsName := base

	var gitRemote, ghRepo string
	if out, gErr := exec.Command("git", "-C", absPath, "remote", "get-url", "origin").Output(); gErr == nil {
		gitRemote = strings.TrimSpace(string(out))
		if m := githubHTTPSRe.FindStringSubmatch(gitRemote); len(m) == 2 {
			ghRepo = m[1]
		}
	}

	var workflows []string
	if entries, rErr := os.ReadDir(filepath.Join(absPath, ".github", "workflows")); rErr == nil {
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			nm := e.Name()
			if strings.HasSuffix(nm, ".yml") || strings.HasSuffix(nm, ".yaml") {
				workflows = append(workflows, nm)
			}
		}
		slices.Sort(workflows)
	}

	var stacks []string
	stackChecks := []struct {
		file  string
		label string
	}{
		{"go.mod", "Go"},
		{"package.json", "Node/TypeScript"},
		{"build.gradle", "Gradle/Java"},
		{"build.gradle.kts", "Gradle/Kotlin"},
		{"pom.xml", "Maven/Java"},
		{"Cargo.toml", "Rust"},
		{"pyproject.toml", "Python"},
		{"requirements.txt", "Python"},
	}
	for _, sc := range stackChecks {
		if _, sErr := os.Stat(filepath.Join(absPath, sc.file)); sErr == nil {
			if !slices.Contains(stacks, sc.label) {
				stacks = append(stacks, sc.label)
			}
		}
	}
	if len(stacks) == 0 {
		stacks = []string{"General"}
	}

	harness := strings.TrimSpace(preferredHarness)
	if harness == "" {
		_, rec, _ := discoverHostEnvironment()
		harness = rec
	}
	if harness == "" {
		harness = "codex"
	}

	draft := provisionPlanRequest{
		DeploymentTier: "hybrid-zones",
		Workspace: provisionWorkspaceSpec{
			ID:          wsID,
			Name:        wsName,
			Description: fmt.Sprintf("%s (%s)", wsName, strings.Join(stacks, ", ")),
		},
		Repos: []webRepoProfile{{
			ID:   repoID,
			Path: absPath,
		}},
		Seats: []provisionSeatSpec{{
			SeatID:            repoID + "-lead",
			ArchetypeID:       archetype.CodeReadWrite,
			Zone:              zone.Secure,
			Delegate:          harness,
			RepoID:            repoID,
			AllowedNamespaces: []string{"services/**"},
			Responsibility:    fmt.Sprintf("%s (%s) 구현, 테스트 검증 및 PR 작성 담당", wsName, strings.Join(stacks, ", ")),
			Instructions:      "변경 전 관련 테스트를 확인하고, 모든 수정은 최소 범위로 검증 후 제출합니다.",
		}},
	}
	if ghRepo != "" {
		connName := "github-" + repoID
		draft.Integrations = []config.IntegrationProfile{{
			Name:              connName,
			Provider:          "github",
			Zone:              zone.Secure,
			Repo:              ghRepo,
			AuthEnv:           "GITHUB_TOKEN",
			SyncMode:          "envelope_only",
			AllowOutboundPush: true,
			AutoPR:            true,
			RequiredWorkflows: workflows,
		}}
		draft.Stages = []provisionStageSpec{
			{
				ProjectID:          repoID + "-staging",
				Name:               repoID + "-staging",
				TargetRepoID:       repoID,
				DefaultBranch:      "main",
				DefaultEnvironment: delivery.EnvStaging,
				CIConnector:        connName,
				Description:        "CI 검증 및 스테이징 게이트",
			},
			{
				ProjectID:          repoID + "-prod",
				Name:               repoID + "-prod",
				TargetRepoID:       repoID,
				DefaultBranch:      "main",
				DefaultEnvironment: delivery.EnvProduction,
				CIConnector:        connName,
				UpstreamTargets:    []string{repoID + "-staging"},
				Description:        "운영 승인 후 배포 스테이지",
			},
		}
	}

	return setupRepoAnalysis{
		Path:           absPath,
		RepoID:         repoID,
		WorkspaceID:    wsID,
		WorkspaceName:  wsName,
		GitRemote:      gitRemote,
		GitHubRepo:     ghRepo,
		Workflows:      workflows,
		Stacks:         stacks,
		SuggestedDraft: draft,
	}, nil
}

func (s *Server) handleSetupAnalyze(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorizeSetupOrManager(r); !ok {
		writeJSONError(w, http.StatusForbidden, "setup token or node administrator required")
		return
	}
	var req struct {
		RepoPath string `json:"repo_path"`
		Harness  string `json:"harness,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	analysis, err := analyzeLocalRepoForSetup(req.RepoPath, req.Harness)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeNoStoreJSON(w, http.StatusOK, analysis)
}

func (s *Server) handleSetupChat(w http.ResponseWriter, r *http.Request) {
	isInitial, ok := s.authorizeSetupOrManager(r)
	if !ok {
		writeJSONError(w, http.StatusForbidden, "setup token or node administrator required")
		return
	}
	var req struct {
		Mode    string                `json:"mode,omitempty"`
		Message string                `json:"message"`
		Harness string                `json:"harness,omitempty"`
		Draft   *provisionPlanRequest `json:"draft,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	msg := strings.TrimSpace(req.Message)
	if msg == "" {
		writeJSONError(w, http.StatusBadRequest, "message is required")
		return
	}
	mode := strings.TrimSpace(req.Mode)
	if mode == "" {
		if isInitial {
			mode = "initial"
		} else {
			mode = "workspace"
		}
	}

	savedAgent := s.savedProvisioningAgent()
	harness := strings.TrimSpace(req.Harness)
	if harness == "" {
		harness = savedAgent.ProvisioningHarness
	}
	if harness == "" {
		_, recommended, _ := discoverHostEnvironment()
		harness = recommended
	}
	model := savedAgent.ProvisioningModel

	var analysis *setupRepoAnalysis
	var proposed *provisionPlanRequest
	if m := pathExtractRe.FindStringSubmatch(msg); len(m) == 2 {
		if res, err := analyzeLocalRepoForSetup(m[1], harness); err == nil {
			analysis = &res
			p := res.SuggestedDraft
			proposed = &p
		}
	}

	// Provisioning agent consult (bootstrap-architect) runs with OS sandbox disabled so it can
	// freely inspect host repositories, git remotes, Obsidian vaults, and local CLI tools, while
	// remaining strictly bounded to read/discovery + UI draft proposals (never mutating nerv.toml).
	var reply string
	if harness != "" {
		if _, lookErr := exec.LookPath(harness); lookErr == nil && os.Getenv("NERV_SETUP_SKIP_AGENT_EXEC") != "1" {
			workdir := ""
			if analysis != nil {
				workdir = analysis.Path
			} else if h, hErr := os.UserHomeDir(); hErr == nil && h != "" {
				workdir = h
			} else if wd, wdErr := os.Getwd(); wdErr == nil && wd != "" {
				workdir = wd
			} else {
				workdir = s.setupStateDir
			}
			if workdir != "" {
				del := delegate.NewCLIDelegate(delegate.Config{
					Harness:          harness,
					Model:            model,
					Zone:             zone.Secure,
					StateRoot:        s.setupStateDir,
					DisableOSSandbox: true,
				})
				cctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
				roleGuidance := "간결하게 워크스페이스 구성 초안의 핵심 변경점과 필요한 설정을 안내하세요."
				if mode == "initial" {
					roleGuidance = "NERV를 처음 사용하는 운영자에게 이 설정으로 무엇을 할 수 있는지(이슈 동기화, 에이전트 케이스 실행, 자동 PR, 릴리즈 게이트)와 우측 초안에서 무엇을 확인해야 하는지 친절하게 설명하세요."
				}
				contextInfo := "지정된 저장소 경로 없음 (필요 시 호스트 홈 디렉터리나 프로젝트 폴더를 읽기 전용으로 탐색해 안내할 수 있습니다)"
				if analysis != nil {
					contextInfo = fmt.Sprintf("분석된 저장소: %s (스택: %s, GitHub: %s, 워크플로: %s)", analysis.Path, strings.Join(analysis.Stacks, ", "), analysis.GitHubRepo, strings.Join(analysis.Workflows, ", "))
				}
				prompt := fmt.Sprintf(
					"당신은 NERV 프로비저닝 가이드(bootstrap-architect)입니다.\n"+
						"[보안 경계] 호스트 탐색과 구성 초안 제안·안내까지만 수행하세요. 절대로 호스트 파일이나 nerv.toml을 직접 수정하지 마세요. 비밀 토큰 원문을 요청하거나 출력하지 말고 서버 환경변수 이름(예: GITHUB_TOKEN)만 안내하세요. 실제 반영은 운영자가 UI에서 사전 검증(Dry-Run) 후 [적용] 버튼을 직접 클릭해야 확정됩니다.\n"+
						"%s\n\n사용자 메시지: %s\n%s",
					roleGuidance, msg, contextInfo,
				)
				if out, cErr := del.Consult(cctx, port.ConsultRequest{
					RunID:                       "setup-chat-" + fmt.Sprintf("%d", time.Now().UnixNano()),
					Workdir:                     workdir,
					Zone:                        zone.Secure,
					Model:                       model,
					Prompt:                      prompt,
					SkipTreeHashWhenOSSandboxed: true,
					DisableSandbox:              true,
				}); cErr == nil && strings.TrimSpace(out.Text) != "" {
					reply = strings.TrimSpace(out.Text)
				}
				cancel()
			}
		}
	}

	if reply == "" {
		if analysis != nil {
			if mode == "initial" {
				reply = fmt.Sprintf(
					"저장소 `%s`를 읽기 전용으로 분석했습니다 (감지된 스택: %s).\n\n"+
						"우측 구성 초안에 아래 항목을 자동으로 채워두었습니다:\n"+
						"- **워크스페이스 & 저장소**: `%s` — 케이스 실행 시 격리된 Git worktree가 생성됩니다.\n"+
						"- **에이전트 좌석**: `%s` — 이 저장소의 구현·테스트·PR 작업을 담당합니다.\n"+
						"- **외부 커넥터 / 릴리즈 스테이지**: %s\n\n"+
						"우측 초안을 직접 수정하거나 대화로 조율한 뒤 **사전 검증(Dry-Run)** 후 **적용**을 눌러주세요.",
					analysis.Path,
					strings.Join(analysis.Stacks, ", "),
					analysis.WorkspaceName,
					analysis.SuggestedDraft.Seats[0].SeatID,
					func() string {
						if analysis.GitHubRepo != "" {
							return fmt.Sprintf("GitHub `%s` 커넥터(자동 PR 활성) 및 `staging → prod` 스테이지 초안이 준비되었습니다.", analysis.GitHubRepo)
						}
						return "원격 GitHub 저장소가 감지되지 않아 로컬 저장소 기준으로 구성했습니다(필요 시 우측에서 커넥터를 추가할 수 있습니다)."
					}(),
				)
			} else {
				reply = fmt.Sprintf(
					"`%s` 분석 완료 (%s). 우측 초안에 워크스페이스 `%s`, 좌석 `%s`%s를 채웠습니다. 확인 후 적용해 주세요.",
					analysis.Path,
					strings.Join(analysis.Stacks, ", "),
					analysis.WorkspaceID,
					analysis.SuggestedDraft.Seats[0].SeatID,
					func() string {
						if analysis.GitHubRepo != "" {
							return fmt.Sprintf(", GitHub 커넥터 `%s` 및 스테이지", analysis.GitHubRepo)
						}
						return ""
					}(),
				)
			}
		} else if mode == "initial" {
			reply = "연결할 로컬 Git 저장소 경로(예: `~/IdeaProjects/my-app`)를 알려주시면 구조를 읽기 전용으로 분석해 저장소·GitHub 커넥터·추천 에이전트 좌석·릴리즈 파이프라인 초안을 우측에 자동으로 채워드리겠습니다. 각 섹션의 가이드에서 이 설정으로 어떤 자동화가 열리는지도 바로 확인하실 수 있습니다."
		} else {
			reply = "새 워크스페이스에 연결할 로컬 저장소 경로(예: `~/IdeaProjects/service-b`)를 입력해 주시면 초안을 자동으로 채워드려요. 각 섹션의 `?` 버튼으로 상세 설명도 확인하실 수 있습니다."
		}
	}

	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"mode":           mode,
		"harness":        harness,
		"reply":          reply,
		"analysis":       analysis,
		"proposed_draft": proposed,
	})
}

type provisionWorkspaceSpec struct {
	ID          string `json:"workspace_id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type provisionSeatSpec struct {
	SeatID               string                 `json:"seat_id"`
	ArchetypeID          archetype.ID           `json:"archetype_id,omitempty"`
	Zone                 zone.Zone              `json:"zone,omitempty"`
	Delegate             string                 `json:"delegate"`
	EndpointProfile      string                 `json:"endpoint_profile,omitempty"`
	Model                string                 `json:"model,omitempty"`
	RepoID               string                 `json:"repo_id,omitempty"`
	AllowedNamespaces    []string               `json:"allowed_namespaces,omitempty"`
	ConsultWritablePaths []string               `json:"consult_writable_paths,omitempty"`
	Responsibility       string                 `json:"responsibility,omitempty"`
	Instructions         string                 `json:"instructions,omitempty"`
	RequiredCapabilities []archetype.Capability `json:"required_capabilities,omitempty"`
}

type provisionStageSpec struct {
	ProjectID          string               `json:"project_id"`
	Name               string               `json:"name"`
	TargetRepoID       string               `json:"target_repo_id"`
	DefaultBranch      string                     `json:"default_branch,omitempty"`
	DefaultEnvironment delivery.DeployEnvironment `json:"default_environment,omitempty"`
	CIConnector        string                     `json:"ci_connector,omitempty"`
	UpstreamTargets    []string             `json:"upstream_targets,omitempty"`
	Description        string               `json:"description,omitempty"`
}

type provisionMemberSpec struct {
	Subject string `json:"subject"`
	Role    string `json:"role"` // "admin" | "operator" | "viewer"
}

type provisionJoinPeerSpec struct {
	InviteKey    string   `json:"invite_key,omitempty"`
	URL          string   `json:"url,omitempty"`
	NodeID       string   `json:"node_id,omitempty"`
	CertSHA256   string   `json:"cert_sha256,omitempty"`
	Zone         string   `json:"zone,omitempty"`
	Project      string   `json:"project,omitempty"`
	PairingToken string   `json:"pairing_token,omitempty"`
	LocalURL     string   `json:"local_url,omitempty"`
	SendHandoffs bool     `json:"send_handoffs,omitempty"`
	PublishSeats []string `json:"publish_seats,omitempty"`
}

func resolveJoinPeerBundle(jp *provisionJoinPeerSpec) (nodecatalog.PairingInviteBundle, error) {
	if jp == nil {
		return nodecatalog.PairingInviteBundle{}, errors.New("join_peer specification is required")
	}
	rawKey := strings.TrimSpace(jp.InviteKey)
	if rawKey != "" {
		if strings.HasPrefix(rawKey, nodecatalog.InviteKeyPrefix) {
			return nodecatalog.ParseInviteKey(rawKey)
		}
		if strings.HasPrefix(rawKey, "{") {
			var b nodecatalog.PairingInviteBundle
			if err := json.Unmarshal([]byte(rawKey), &b); err != nil {
				return nodecatalog.PairingInviteBundle{}, fmt.Errorf("invalid invite JSON payload: %w", err)
			}
			if b.Version == 0 {
				b.Version = 1
			}
			if !b.Zone.Valid() {
				b.Zone = zone.Secure
			}
			if strings.TrimSpace(b.URL) == "" || strings.TrimSpace(b.PairingToken) == "" || strings.TrimSpace(b.Project) == "" {
				return nodecatalog.PairingInviteBundle{}, errors.New("invite JSON must include url, project, and pairing_token")
			}
			if u, err := url.Parse(strings.TrimSpace(b.URL)); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
				return nodecatalog.PairingInviteBundle{}, errors.New("invalid remote cluster url")
			}
			return b, nil
		}
		return nodecatalog.PairingInviteBundle{}, fmt.Errorf("invite_key must start with %s or be valid JSON", nodecatalog.InviteKeyPrefix)
	}
	remoteURL := strings.TrimSpace(jp.URL)
	tok := strings.TrimSpace(jp.PairingToken)
	proj := strings.TrimSpace(jp.Project)
	if remoteURL == "" || tok == "" || proj == "" {
		return nodecatalog.PairingInviteBundle{}, errors.New("join_peer requires invite_key or (url, project, pairing_token)")
	}
	if u, err := url.Parse(remoteURL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nodecatalog.PairingInviteBundle{}, errors.New("invalid remote cluster url")
	}
	z := zone.Zone(strings.TrimSpace(jp.Zone))
	if !z.Valid() {
		z = zone.Secure
	}
	return nodecatalog.PairingInviteBundle{
		Version:      1,
		NodeID:       strings.TrimSpace(jp.NodeID),
		URL:          remoteURL,
		CertSHA256:   strings.TrimSpace(jp.CertSHA256),
		Zone:         z,
		Project:      proj,
		PairingToken: tok,
	}, nil
}

func (s *Server) probeJoinPeerReachability(ctx context.Context, remoteURL string) error {
	probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	baseURL := strings.TrimRight(strings.TrimSpace(remoteURL), "/")
	client := s.peerPairClient
	if client == nil {
		client = &http.Client{Timeout: 4 * time.Second}
	}
	doProbe := func(path string) (int, error) {
		req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, baseURL+path, nil)
		if err != nil {
			return 0, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0, err
		}
		_ = resp.Body.Close()
		return resp.StatusCode, nil
	}

	status, err := doProbe(a2a.AgentCardPath)
	if err != nil {
		return err
	}
	// Legacy fallback: allow console-proxied peers that expose /api/a2a/card instead of /.well-known/agent.json.
	if status == http.StatusNotFound {
		if fbStatus, fbErr := doProbe("/api/a2a/card"); fbErr == nil {
			status = fbStatus
		}
	}
	// Accept 2xx (Agent Card OK) and 401/403 (unpaired mTLS catalog or authenticated console endpoint).
	// Reject 404 and all other non-2xx error responses so invalid endpoints fail reachability checks.
	if (status >= 200 && status < 300) || status == http.StatusUnauthorized || status == http.StatusForbidden {
		return nil
	}
	return fmt.Errorf("remote peer returned HTTP %d", status)
}

type provisionPlanRequest struct {
	DryRun              bool                        `json:"dry_run,omitempty"`
	DeploymentTier      string                      `json:"deployment_tier,omitempty"`
	ProvisioningHarness string                      `json:"provisioning_harness,omitempty"`
	ProvisioningModel   string                      `json:"provisioning_model,omitempty"`
	AdminUsername       string                      `json:"admin_username,omitempty"`
	AdminPassword       string                      `json:"admin_password,omitempty"`
	JoinPeer            *provisionJoinPeerSpec      `json:"join_peer,omitempty"`
	Workspace           provisionWorkspaceSpec      `json:"workspace"`
	Repos               []webRepoProfile            `json:"repos,omitempty"`
	Integrations        []config.IntegrationProfile `json:"integrations,omitempty"`
	Endpoints           []zone.EndpointProfile      `json:"endpoints,omitempty"`
	Vaults              []config.VaultProfile       `json:"vaults,omitempty"`
	Seats               []provisionSeatSpec         `json:"seats,omitempty"`
	ExistingSeats       []string                    `json:"existing_seats,omitempty"`
	Stages              []provisionStageSpec        `json:"stages,omitempty"`
	Members             []provisionMemberSpec       `json:"members,omitempty"`
}

func (s *Server) handleSetupApply(w http.ResponseWriter, r *http.Request) {
	if !s.IsSetupRequired() {
		writeJSONError(w, http.StatusNotFound, "initial setup is already completed")
		return
	}
	if !s.verifySetupToken(r.Header.Get(setupTokenHeader)) {
		writeJSONError(w, http.StatusForbidden, "valid initial setup token required")
		return
	}
	var plan provisionPlanRequest
	if !decodeRequiredJSONBody(w, r, &plan) {
		return
	}
	s.executeProvisionPlan(w, r, plan, true)
}

func (s *Server) handleWorkspaceProvision(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "node administrator required")
		return
	}
	var plan provisionPlanRequest
	if !decodeRequiredJSONBody(w, r, &plan) {
		return
	}
	s.executeProvisionPlan(w, r, plan, false)
}

func (s *Server) executeProvisionPlan(w http.ResponseWriter, r *http.Request, plan provisionPlanRequest, isInitial bool) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()

	checks := make([]map[string]any, 0, 8)
	addCheck := func(id string, ok bool, detail string) {
		checks = append(checks, map[string]any{"id": id, "ok": ok, "detail": detail})
	}

	var joinBundle nodecatalog.PairingInviteBundle
	hasJoinPeer := plan.JoinPeer != nil
	if hasJoinPeer {
		b, jErr := resolveJoinPeerBundle(plan.JoinPeer)
		if jErr != nil {
			addCheck("join_peer:invite", false, jErr.Error())
			if !plan.DryRun {
				writeJSONError(w, http.StatusBadRequest, jErr.Error())
				return
			}
		} else if !b.ExpiresAt.IsZero() && time.Now().UTC().After(b.ExpiresAt) {
			addCheck("join_peer:invite", false, "pairing invite has expired")
			if !plan.DryRun {
				writeJSONError(w, http.StatusBadRequest, "pairing invite has expired")
				return
			}
		} else {
			joinBundle = b
			addCheck("join_peer:invite", true, fmt.Sprintf("%s (%s / %s)", b.URL, b.Zone, b.Project))
			if s.nodeCatalog == nil {
				addCheck("join_peer:catalog", false, "node catalog is not enabled on this node")
				if !plan.DryRun {
					writeJSONError(w, http.StatusServiceUnavailable, "node catalog is not enabled on this node")
					return
				}
			} else {
				addCheck("join_peer:catalog", true, "local mTLS node catalog ready")
			}
			if plan.DryRun {
				if pErr := s.probeJoinPeerReachability(r.Context(), b.URL); pErr != nil {
					addCheck("join_peer:reachability", false, fmt.Sprintf("remote cluster unreachable: %v", pErr))
				} else {
					addCheck("join_peer:reachability", true, fmt.Sprintf("reachable (%s)", b.URL))
				}
			}
		}
	}

	wsName := strings.TrimSpace(plan.Workspace.Name)
	wsID := strings.TrimSpace(plan.Workspace.ID)
	if wsID == "" && wsName != "" {
		wsID = slugifyID(wsName, "default")
	}
	if wsID == "" && hasJoinPeer && strings.TrimSpace(joinBundle.Project) != "" {
		wsID = strings.TrimSpace(joinBundle.Project)
		if wsName == "" {
			wsName = wsID
		}
	}
	if wsName == "" {
		wsName = wsID
	}
	if !workspace.ValidID(wsID) {
		if plan.DryRun && hasJoinPeer {
			addCheck("workspace", false, "valid workspace_id or invite project is required")
		} else {
			writeJSONError(w, http.StatusBadRequest, "valid workspace_id is required")
			return
		}
	}

	cfgPath := s.effectiveConfigPath()
	existing, loadErr := config.Load(cfgPath)
	if loadErr != nil && !os.IsNotExist(loadErr) {
		writeJSONError(w, http.StatusInternalServerError, "failed to load existing runtime configuration")
		return
	}

	nextCfg := &config.Config{
		DeploymentTier: strings.TrimSpace(plan.DeploymentTier),
		Endpoints:      make(map[string]zone.EndpointProfile),
		Repos:          make(map[string]string),
		Delegates:      make(map[string]config.DelegateProfile),
		Judges:         make(map[zone.Zone]config.JudgeProfile),
		Integrations:   make(map[string]config.IntegrationProfile),
		Vaults:         make(map[string]config.VaultProfile),
		Workspaces:     make(map[string]workspace.Workspace),
		Projects:       make(map[string]delivery.Project),
	}
	if existing != nil {
		if nextCfg.DeploymentTier == "" {
			nextCfg.DeploymentTier = existing.DeploymentTier
		}
		nextCfg.Scheduler = existing.Scheduler
		nextCfg.OrgOptimization = existing.OrgOptimization
		nextCfg.Setup = existing.Setup
		for k, v := range existing.Endpoints {
			nextCfg.Endpoints[k] = v
		}
		for k, v := range existing.Repos {
			nextCfg.Repos[k] = v
		}
		for k, v := range existing.Delegates {
			nextCfg.Delegates[k] = v
		}
		for k, v := range existing.Judges {
			nextCfg.Judges[k] = v
		}
		for k, v := range existing.Integrations {
			nextCfg.Integrations[k] = v
		}
		for k, v := range existing.Vaults {
			nextCfg.Vaults[k] = v
		}
		for k, v := range existing.Workspaces {
			nextCfg.Workspaces[k] = v
		}
		for k, v := range existing.Projects {
			nextCfg.Projects[k] = v
		}
	}
	if nextCfg.DeploymentTier == "" {
		nextCfg.DeploymentTier = "hybrid-zones"
	}

	var wsRepoIDs []string
	for _, rp := range plan.Repos {
		id := strings.TrimSpace(rp.ID)
		p := expandUserHomePath(rp.Path)
		if id == "" || p == "" {
			continue
		}
		if fi, stErr := os.Stat(p); stErr != nil || !fi.IsDir() {
			addCheck("repo:"+id, false, fmt.Sprintf("repository path does not exist: %s", rp.Path))
			if !plan.DryRun {
				writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("repository path does not exist for %q", id))
				return
			}
		} else {
			addCheck("repo:"+id, true, p)
		}
		nextCfg.Repos[id] = p
		if !slices.Contains(wsRepoIDs, id) {
			wsRepoIDs = append(wsRepoIDs, id)
		}
	}

	for _, vp := range plan.Vaults {
		nm := strings.TrimSpace(vp.Name)
		if nm == "" {
			continue
		}
		vp.Name = nm
		if vp.Zone == "" {
			vp.Zone = zone.Secure
		}
		vp.Path = expandUserHomePath(vp.Path)
		nextCfg.Vaults[nm] = vp
		addCheck("vault:"+nm, true, vp.Path)
	}

	for _, ep := range plan.Endpoints {
		nm := strings.TrimSpace(ep.Name)
		if nm == "" {
			continue
		}
		ep.Name = nm
		if ep.Zone == "" {
			ep.Zone = zone.Secure
		}
		nextCfg.Endpoints[nm] = ep
		addCheck("endpoint:"+nm, true, ep.BaseURL)
	}

	var wsConnNames []string
	for _, ip := range plan.Integrations {
		nm := strings.TrimSpace(ip.Name)
		if nm == "" {
			continue
		}
		ip.Name = nm
		if ip.Zone == "" {
			ip.Zone = zone.Secure
		}
		if ip.AutoPR && !ip.AllowOutboundPush {
			addCheck("connector:"+nm, false, "auto_pr requires allow_outbound_push = true")
			if !plan.DryRun {
				writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("connector %q: auto_pr requires allow_outbound_push = true", nm))
				return
			}
		} else {
			addCheck("connector:"+nm, true, fmt.Sprintf("%s (%s)", ip.Provider, ip.Repo))
		}
		nextCfg.Integrations[nm] = ip
		if !slices.Contains(wsConnNames, nm) {
			wsConnNames = append(wsConnNames, nm)
		}
	}

	var wsSeatIDs []string
	for _, sid := range plan.ExistingSeats {
		if clean := strings.TrimSpace(sid); clean != "" && !slices.Contains(wsSeatIDs, clean) {
			wsSeatIDs = append(wsSeatIDs, clean)
		}
	}
	seatsToCreate := make([]archetype.Seat, 0, len(plan.Seats))
	for _, sp := range plan.Seats {
		sid := strings.TrimSpace(sp.SeatID)
		if sid == "" {
			continue
		}
		arch := sp.ArchetypeID
		if arch == "" {
			arch = archetype.CodeReadWrite
		}
		spec, ok := archetype.Lookup(arch)
		if !ok {
			addCheck("seat:"+sid, false, fmt.Sprintf("unknown archetype %q", arch))
			if !plan.DryRun {
				writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("seat %q: unknown archetype %q", sid, arch))
				return
			}
			continue
		}
		sz := sp.Zone
		if sz == "" {
			sz = spec.DefaultZone
		}
		del := strings.TrimSpace(sp.Delegate)
		if del == "" {
			del = "codex"
		}
		ns := sp.AllowedNamespaces
		if len(ns) == 0 {
			ns = []string{"services/**"}
		}
		seat := archetype.Seat{
			SeatID:               sid,
			ArchetypeID:          spec.ID,
			Zone:                 sz,
			Delegate:             del,
			EndpointProfile:      strings.TrimSpace(sp.EndpointProfile),
			Model:                strings.TrimSpace(sp.Model),
			RepoID:               strings.TrimSpace(sp.RepoID),
			AllowedNamespaces:    ns,
			Responsibility:       strings.TrimSpace(sp.Responsibility),
			Instructions:         strings.TrimSpace(sp.Instructions),
			RequiredCapabilities: sp.RequiredCapabilities,
			ToolPresets:          spec.DefaultPresetsForZone(sz),
		}
		var ep zone.EndpointProfile
		if seat.EndpointProfile != "" {
			if found, ok := nextCfg.Endpoints[seat.EndpointProfile]; ok {
				ep = found
			}
		}
		if vErr := archetype.ValidateSeat(seat, ep); vErr != nil {
			addCheck("seat:"+sid, false, vErr.Error())
			if !plan.DryRun {
				writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("seat %q: %v", sid, vErr))
				return
			}
			continue
		}
		addCheck("seat:"+sid, true, fmt.Sprintf("%s (%s)", seat.Delegate, seat.ArchetypeID))
		seatsToCreate = append(seatsToCreate, seat)
		if !slices.Contains(wsSeatIDs, sid) {
			wsSeatIDs = append(wsSeatIDs, sid)
		}
	}

	if h := strings.TrimSpace(plan.ProvisioningHarness); h != "" {
		nextCfg.Setup.ProvisioningHarness = h
	}
	if m := strings.TrimSpace(plan.ProvisioningModel); m != "" {
		nextCfg.Setup.ProvisioningModel = m
	}
	if isInitial && nextCfg.Setup.ProvisioningHarness == "" && len(seatsToCreate) > 0 {
		nextCfg.Setup.ProvisioningHarness = strings.TrimSpace(seatsToCreate[0].Delegate)
	}

	if workspace.ValidID(wsID) {
		if existingWS, exists := nextCfg.Workspaces[wsID]; exists && hasJoinPeer {
			// When joining a remote cluster into an existing local workspace ID,
			// preserve existing local metadata/repos/seats/connectors and append any new items.
			merged := existingWS
			for _, rid := range wsRepoIDs {
				if !slices.Contains(merged.Repositories, rid) {
					merged.Repositories = append(merged.Repositories, rid)
				}
			}
			for _, sid := range wsSeatIDs {
				if !slices.Contains(merged.Seats, sid) {
					merged.Seats = append(merged.Seats, sid)
				}
			}
			for _, cid := range wsConnNames {
				if !slices.Contains(merged.Connectors, cid) {
					merged.Connectors = append(merged.Connectors, cid)
				}
			}
			nextCfg.Workspaces[wsID] = merged
		} else {
			nextCfg.Workspaces[wsID] = workspace.Workspace{
				ID:           wsID,
				Name:         wsName,
				Description:  strings.TrimSpace(plan.Workspace.Description),
				Repositories: wsRepoIDs,
				Seats:        wsSeatIDs,
				Connectors:   wsConnNames,
			}
		}
	}

	defaultPlanner := ""
	if len(wsSeatIDs) > 0 {
		defaultPlanner = wsSeatIDs[0]
	}
	var createdStageIDs []string
	for _, stg := range plan.Stages {
		pid := strings.TrimSpace(stg.ProjectID)
		if pid == "" {
			continue
		}
		env := stg.DefaultEnvironment
		if env == "" {
			env = delivery.EnvStaging
		}
		branch := strings.TrimSpace(stg.DefaultBranch)
		if branch == "" {
			branch = "main"
		}
		nextCfg.Projects[pid] = delivery.Project{
			ProjectID:          pid,
			Name:               strings.TrimSpace(stg.Name),
			WorkspaceID:        wsID,
			RepoID:             strings.TrimSpace(stg.TargetRepoID),
			DefaultBranch:      branch,
			DefaultEnvironment: env,
			CIConnector:        strings.TrimSpace(stg.CIConnector),
			UpstreamTargets:    slices.Clone(stg.UpstreamTargets),
			DefaultPlannerSeat: defaultPlanner,
			Description:        strings.TrimSpace(stg.Description),
		}
		createdStageIDs = append(createdStageIDs, pid)
		addCheck("stage:"+pid, true, string(env))
	}

	validatedCfg, valErr := config.ValidateRoundTrip(nextCfg)
	if valErr != nil {
		addCheck("config", false, sanitizeSettingsError(valErr, cfgPath))
		if !plan.DryRun {
			writeJSONError(w, http.StatusBadRequest, sanitizeSettingsError(valErr, cfgPath))
			return
		}
	} else {
		addCheck("config", true, "nerv.toml validation passed")
	}

	if plan.DryRun {
		allOK := true
		for _, ch := range checks {
			if ok, _ := ch["ok"].(bool); !ok {
				allOK = false
				break
			}
		}
		dryResp := map[string]any{
			"dry_run":      true,
			"valid":        allOK,
			"workspace_id": wsID,
			"checks":       checks,
		}
		if hasJoinPeer && joinBundle.URL != "" {
			if previewMeta := s.probeRemoteWorkspaceMeta(r.Context(), joinBundle); previewMeta != nil {
				dryResp["workspace_meta"] = previewMeta
			}
		}
		writeNoStoreJSON(w, http.StatusOK, dryResp)
		return
	}

	bundle, err := engine.PrepareRuntimeConfig(r.Context(), s.svc, validatedCfg, engine.Options{
		DisableOSSandbox:     os.Getenv("NERV_DISABLE_OS_SANDBOX") == "1",
		AllowLoopbackTargets: s.allowLoopback,
	})
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, sanitizeSettingsError(err, cfgPath))
		return
	}

	var prevBundle app.RuntimeConfigBundle
	var hasPrevBundle bool
	if existing != nil {
		if pb, pbErr := engine.PrepareRuntimeConfig(r.Context(), s.svc, existing, engine.Options{
			DisableOSSandbox:     os.Getenv("NERV_DISABLE_OS_SANDBOX") == "1",
			AllowLoopbackTargets: s.allowLoopback,
		}); pbErr == nil {
			prevBundle = pb
			hasPrevBundle = true
		}
	}

	prevBytes, prevReadErr := os.ReadFile(cfgPath)
	hadPrevFile := prevReadErr == nil
	prevWorkspaces := s.svc.Workspaces()
	prevProjects := s.svc.ListProjects(zone.Secure)

	rollbackAll := func(provisionedSeats []archetype.Seat) {
		for _, ps := range provisionedSeats {
			_ = s.svc.RetireSeat(r.Context(), ps.SeatID, ps.Zone, "rollback after workspace provisioning failure")
		}
		if hadPrevFile {
			_ = os.WriteFile(cfgPath, prevBytes, 0o600)
		} else {
			_ = os.Remove(cfgPath)
		}
		if hasPrevBundle {
			_ = s.svc.ApplyRuntimeConfig(prevBundle)
		}
		wsMap := make(map[string]workspace.Workspace, len(prevWorkspaces))
		for _, wItem := range prevWorkspaces {
			wsMap[wItem.ID] = wItem
		}
		s.svc.WithWorkspaces(wsMap)
		projMap := make(map[string]delivery.Project, len(prevProjects))
		for _, pItem := range prevProjects {
			projMap[pItem.ProjectID] = pItem
		}
		s.svc.WithProjects(projMap)
	}

	if err := config.SaveAtomic(cfgPath, validatedCfg); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to persist nerv.toml")
		return
	}
	if err := s.svc.ApplyRuntimeConfig(bundle); err != nil {
		rollbackAll(nil)
		writeJSONError(w, http.StatusInternalServerError, "failed to apply runtime configuration: "+err.Error())
		return
	}

	wsMap := make(map[string]workspace.Workspace, len(validatedCfg.Workspaces))
	for id, wp := range validatedCfg.Workspaces {
		wp.ID = id
		wsMap[id] = wp
	}
	s.svc.WithWorkspaces(wsMap)

	projMap := make(map[string]delivery.Project, len(validatedCfg.Projects))
	for id, pp := range validatedCfg.Projects {
		pp.ProjectID = id
		projMap[id] = pp
	}
	s.svc.WithProjects(projMap)

	var provisionedSeats []archetype.Seat
	for _, seat := range seatsToCreate {
		var ep zone.EndpointProfile
		if seat.EndpointProfile != "" {
			ep = validatedCfg.Endpoints[seat.EndpointProfile]
		}
		if err := s.svc.ProvisionSeat(r.Context(), seat, ep); err != nil {
			rollbackAll(provisionedSeats)
			writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("provision seat %q: %v", seat.SeatID, err))
			return
		}
		provisionedSeats = append(provisionedSeats, seat)
	}

	var joinedPeer *nodecatalog.Peer
	var joinedWorkspaceMeta *nodecatalog.WorkspaceMetaSnapshot
	var publishedSeats []string
	if hasJoinPeer {
		if s.nodeCatalog == nil {
			rollbackAll(provisionedSeats)
			writeJSONError(w, http.StatusServiceUnavailable, "node catalog is not enabled on this node")
			return
		}
		peer, remoteMeta, pErr := s.nodeCatalog.PairWithRemoteWithMeta(r.Context(), joinBundle, plan.JoinPeer.LocalURL, plan.JoinPeer.SendHandoffs, s.peerPairClient)
		if pErr != nil {
			rollbackAll(provisionedSeats)
			writeJSONError(w, http.StatusBadGateway, fmt.Sprintf("pair with remote cluster: %v", pErr))
			return
		}
		if remoteMeta != nil {
			joinedWorkspaceMeta = remoteMeta
			metaChanged := false
			if curWS, ok := validatedCfg.Workspaces[wsID]; ok {
				if strings.TrimSpace(plan.Workspace.Name) == "" && strings.TrimSpace(remoteMeta.Name) != "" {
					curWS.Name = strings.TrimSpace(remoteMeta.Name)
					wsName = curWS.Name
					metaChanged = true
				}
				if strings.TrimSpace(plan.Workspace.Description) == "" && strings.TrimSpace(remoteMeta.Description) != "" {
					curWS.Description = strings.TrimSpace(remoteMeta.Description)
					metaChanged = true
				}
				validatedCfg.Workspaces[wsID] = curWS
				wsMap[wsID] = curWS
			}
			for _, stg := range remoteMeta.Stages {
				pid := strings.TrimSpace(stg.ProjectID)
				if pid == "" {
					continue
				}
				if _, exists := validatedCfg.Projects[pid]; exists {
					continue
				}
				env := delivery.DeployEnvironment(strings.TrimSpace(stg.DefaultEnvironment))
				if env == "" {
					env = delivery.EnvStaging
				}
				branch := strings.TrimSpace(stg.DefaultBranch)
				if branch == "" {
					branch = "main"
				}
				name := strings.TrimSpace(stg.Name)
				if name == "" {
					name = pid
				}
				p := delivery.Project{
					ProjectID:          pid,
					Name:               name,
					WorkspaceID:        wsID,
					RepoID:             strings.TrimSpace(stg.TargetRepoID),
					DefaultBranch:      branch,
					DefaultEnvironment: env,
					UpstreamTargets:    slices.Clone(stg.UpstreamTargets),
					DefaultPlannerSeat: defaultPlanner,
					Description:        strings.TrimSpace(stg.Description),
					Zone:               zone.Secure,
				}
				validatedCfg.Projects[pid] = p
				projMap[pid] = p
				createdStageIDs = append(createdStageIDs, pid)
				metaChanged = true
			}
			if metaChanged {
				s.svc.WithWorkspaces(wsMap)
				s.svc.WithProjects(projMap)
				_ = config.SaveAtomic(cfgPath, validatedCfg)
			}
			s.wsMetaMu.Lock()
			if s.wsMetaState == nil {
				s.wsMetaState = make(map[string]nodecatalog.WorkspaceMetaSnapshot)
			}
			adopted := *remoteMeta
			if adopted.SHA256 == "" {
				adopted.SHA256 = adopted.ComputeSHA256()
			}
			s.wsMetaState[wsID] = adopted
			s.wsMetaMu.Unlock()
		}
		if len(plan.JoinPeer.PublishSeats) > 0 {
			pubs := make([]nodecatalog.Publication, 0, len(plan.JoinPeer.PublishSeats))
			for _, sid := range plan.JoinPeer.PublishSeats {
				cleanSID := strings.TrimSpace(sid)
				if cleanSID == "" {
					continue
				}
				pubs = append(pubs, nodecatalog.Publication{
					Seat:    cleanSID,
					Role:    cleanSID,
					Handoff: true,
				})
				publishedSeats = append(publishedSeats, cleanSID)
			}
			if len(pubs) > 0 {
				if updated, uErr := s.nodeCatalog.UpdatePeerPublish(peer.ID, nil, pubs); uErr == nil {
					peer = updated
				}
			}
		}
		joinedPeer = &peer
	}

	// Optional member role assignments.
	if s.users != nil {
		for _, m := range plan.Members {
			subj := strings.TrimSpace(m.Subject)
			role := strings.TrimSpace(m.Role)
			if subj == "" || !validWorkspaceRole(role) {
				continue
			}
			_ = s.users.update(userGrant{
				Issuer:         localIssuer,
				Subject:        subj,
				Role:           "member",
				Scope:          zone.Secure,
				WorkspaceRoles: map[string]string{wsID: role},
			}, false)
		}
	}

	// Optional initial local administrator account creation.
	var adminCreated bool
	if isInitial && s.users != nil && strings.TrimSpace(plan.AdminUsername) != "" && len(plan.AdminPassword) >= 8 {
		hash, hErr := bcrypt.GenerateFromPassword([]byte(plan.AdminPassword), bcrypt.DefaultCost)
		if hErr == nil {
			s.users.mu.Lock()
			rec := storedUser{
				userGrant: userGrant{
					Issuer:  localIssuer,
					Subject: strings.TrimSpace(plan.AdminUsername),
					Role:    "admin",
					Scope:   zone.Secure,
				},
				Hash: string(hash),
			}
			if rErr := s.users.replaceLocked(rec, false); rErr == nil {
				adminCreated = true
			}
			s.users.mu.Unlock()
		}
	}

	if savedBytes, rErr := os.ReadFile(cfgPath); rErr == nil {
		sum := sha256.Sum256(savedBytes)
		_ = s.svc.RecordRuntimeConfigChange(r.Context(), s.webActorID(r), validatedCfg.DeploymentTier, hex.EncodeToString(sum[:]), validatedCfg.Scheduler.Enabled, []string{"provision:" + wsID})
	}
	_, _, _ = s.svc.SyncTeamRolesFromSeats(r.Context(), zone.Secure)

	if isInitial {
		s.completeBootstrap()
	}

	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)

	resp := map[string]any{
		"provisioned":        true,
		"mode":               map[bool]string{true: "initial", false: "workspace"}[isInitial],
		"workspace_id":       wsID,
		"workspace_name":     wsName,
		"provisioning_agent": validatedCfg.Setup,
		"repos":              wsRepoIDs,
		"connectors":         wsConnNames,
		"seats":              wsSeatIDs,
		"stages":             createdStageIDs,
		"admin_created":      adminCreated,
		"checks":             checks,
	}
	if isInitial {
		resp["session_token"] = s.secureToken
	}
	if joinedPeer != nil {
		resp["joined_peer"] = joinedPeer
		resp["published_seats"] = publishedSeats
	}
	if joinedWorkspaceMeta != nil {
		resp["workspace_meta"] = joinedWorkspaceMeta
	}
	writeNoStoreJSON(w, http.StatusOK, resp)
}
