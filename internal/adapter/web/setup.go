package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/delivery"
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
	Path           string               `json:"path"`
	RepoID         string               `json:"repo_id"`
	WorkspaceID    string               `json:"workspace_id"`
	WorkspaceName  string               `json:"workspace_name"`
	GitRemote      string               `json:"git_remote,omitempty"`
	GitHubRepo     string               `json:"github_repo,omitempty"`
	Workflows      []string             `json:"workflows,omitempty"`
	Stacks         []string             `json:"stacks,omitempty"`
	SuggestedDraft provisionPlanRequest `json:"suggested_draft"`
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
	ProjectID          string                     `json:"project_id"`
	Name               string                     `json:"name"`
	TargetRepoID       string                     `json:"target_repo_id"`
	DefaultBranch      string                     `json:"default_branch,omitempty"`
	DefaultEnvironment delivery.DeployEnvironment `json:"default_environment,omitempty"`
	CIConnector        string                     `json:"ci_connector,omitempty"`
	UpstreamTargets    []string                   `json:"upstream_targets,omitempty"`
	Description        string                     `json:"description,omitempty"`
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
