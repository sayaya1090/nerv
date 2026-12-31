package config

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

var (
	ErrEndpointNotConfigured   = errors.New("endpoint profile is not defined in nerv.toml")
	ErrDeploymentTierViolation = errors.New("nerv.toml violates declared deployment_tier security constraints")
)

const (
	TierAirgapped   = "airgapped"
	TierVPCPrivate  = "vpc-private"
	TierHybridZones = "hybrid-zones"
)

// DelegateProfile holds optional operator-configured executable path, default model, and family overrides
// under `[delegates.<harness>]` in nerv.toml.
type DelegateProfile struct {
	Name        string
	Protocol    string // "" | "cli" | "a2a" | "agentruntime@1"
	RuntimePin  string // id:version:ed25519-public-key-hex:sha256-hex
	Binary      string
	A2AURL      string // A2A agent base URL when Protocol == "a2a" (e.g. "http://127.0.0.1:9500")
	AuthEnv     string // optional env var name holding Bearer token for A2A requests (never inline secret)
	Model       string
	ModelFamily string
}

// CanaryMetricSpec defines an operator-allowlisted Prometheus PromQL metric check (`[integrations.<name>.metrics.<key>]`).
type CanaryMetricSpec struct {
	Key         string  `json:"key"`
	Query       string  `json:"query"`
	Threshold   float64 `json:"threshold"`
	Unit        string  `json:"unit,omitempty"`
	Direction   string  `json:"direction,omitempty"` // "max" (default) | "min"
	Baseline    float64 `json:"baseline,omitempty"`
	HasBaseline bool    `json:"has_baseline,omitempty"`
}

// IntegrationProfile configures a Thin Governance Envelope external connector (`[integrations.<name>]` in nerv.toml).
// Credentials are referenced strictly via environment variable names (`auth_env`, `webhook_secret_env`), never inline secrets.
type IntegrationProfile struct {
	IssueFeatures     []string                    `json:"issue_features,omitempty"`
	Name              string                      `json:"name"`
	Provider          string                      `json:"provider"`                     // "github" | "gitlab" | "confluence" | "argocd" | "prometheus" | "jira" | "linear" | "sentry" | "alertmanager" | "slack" | "webhook"
	Repo              string                      `json:"repo,omitempty"`               // "owner/repo" for github, "group/project" for gitlab
	Project           string                      `json:"project,omitempty"`            // project/space key for jira/linear/confluence
	ParentPageID      string                      `json:"parent_page_id,omitempty"`     // optional Confluence parent page ID for published reports/release notes
	App               string                      `json:"app,omitempty"`                // default Argo CD application name
	CanaryWindow      string                      `json:"canary_window,omitempty"`      // default Prometheus canary observation window (e.g. "15m")
	Metrics           map[string]CanaryMetricSpec `json:"metrics,omitempty"`            // allowlisted Prometheus canary metric definitions
	Zone              zone.Zone                   `json:"zone"`                         // defaults to "open" (external inputs tainted fail-closed)
	APIBaseURL        string                      `json:"api_base_url"`                 // defaults to "https://api.github.com" for github
	SyncMode          string                      `json:"sync_mode"`                    // "envelope_only"
	AuthEnv           string                      `json:"auth_env,omitempty"`           // env var holding API bearer token
	WebhookSecretEnv  string                      `json:"webhook_secret_env,omitempty"` // env var holding webhook HMAC/token secret
	Labels            []string                    `json:"labels,omitempty"`
	RequiredWorkflows []string                    `json:"required_workflows,omitempty"`  // required CI workflow/job names for candidate_sha verification
	AllowOutboundPush bool                        `json:"allow_outbound_push,omitempty"` // required to push secure metadata to non-private SaaS hosts
	AutoPR            bool                        `json:"auto_pr,omitempty"`             // push case work branch and open PR/MR instead of local merge
}

// JudgeProfile configures a dedicated LLM judge agent for a security zone (`[judges.<zone>]` in nerv.toml).
// It runs via a selected runtime delegate (agy, codex, claude, magi, opencode) or an optional [endpoints.<name>] profile.
type JudgeProfile struct {
	Zone            zone.Zone `json:"zone"`
	Delegate        string    `json:"delegate,omitempty"`
	EndpointProfile string    `json:"endpoint_profile,omitempty"`
	Model           string    `json:"model"`
	IssueFeatures   []string  `json:"issue_features,omitempty"`
}

// VaultProfile configures an Obsidian-compatible local Markdown directory (`[vaults.<name>]` in nerv.toml)
// for reference-only Case/Decision document attachment and closed-Case/Release Markdown publication.
type VaultProfile struct {
	Name string    `json:"name"`
	Path string    `json:"path"`
	Zone zone.Zone `json:"zone"` // defaults to "secure"
}

// SchedulerProfile configures the background polling, idle Dream consolidation, and Stale artifact triage worker (`[scheduler]` in nerv.toml).
type SchedulerProfile struct {
	Enabled          bool   `json:"enabled"`
	SyncInterval     string `json:"sync_interval,omitempty"`  // e.g. "2m"
	DreamInterval    string `json:"dream_interval,omitempty"` // e.g. "30m"
	StaleInterval    string `json:"stale_interval,omitempty"` // e.g. "15m"
	OpenStaleCases   bool   `json:"open_stale_cases,omitempty"`
	AutoProposeCases bool   `json:"auto_propose_cases,omitempty"`
}

// OrgOptimizationProfile configures optional policy defaults for deterministic org coupling
// observation and seat optimization proposals (`[org_optimization]` in nerv.toml).
type OrgOptimizationProfile struct {
	WindowDays        int  `json:"window_days,omitempty"`
	MinSamples        int  `json:"min_samples,omitempty"`
	DeferCooldownDays int  `json:"defer_cooldown_days,omitempty"`
	DeferCooldownSet  bool `json:"-"`
}

// SetupProfile persists operator-chosen provisioning agent settings (`[setup]` in nerv.toml)
// so subsequent workspace provisioning flows (/workspaces/new) reuse the same agent seamlessly.
type SetupProfile struct {
	ProvisioningHarness string `json:"provisioning_harness,omitempty"`
	ProvisioningModel   string `json:"provisioning_model,omitempty"`
}

// UpgradeProfile configures release feed URL and cluster version synchronization settings (`[upgrade]` in nerv.toml).
type UpgradeProfile struct {
	ReleaseFeedURL string `json:"release_feed_url,omitempty"`
	AutoSync       bool   `json:"auto_sync,omitempty"`
}

// Config holds operator-authorized deployment tier, endpoint profiles, repository roots, delegate overrides,
// external tracker/CI/runbook/GitOps/canary connectors, local Markdown vaults, and background scheduler settings loaded from nerv.toml.
type Config struct {
	DeploymentTier       string
	Endpoints            map[string]zone.EndpointProfile
	Repos                map[string]string
	RepoModuleBoundaries map[string][]string
	Workspaces           map[string]workspace.Workspace
	Projects             map[string]delivery.Project
	Delegates            map[string]DelegateProfile
	Judges               map[zone.Zone]JudgeProfile
	Integrations         map[string]IntegrationProfile
	Vaults               map[string]VaultProfile
	Scheduler            SchedulerProfile
	OrgOptimization      OrgOptimizationProfile
	Setup                SetupProfile
	Upgrade              UpgradeProfile
}

// Load parses a minimal TOML configuration defining [endpoints.<name>], [repos.<id>], [delegates.<name>],
// and [integrations.<name>] sections, preserving '#' characters inside quoted string values.
func Load(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return loadReader(f, path)
}

func loadReader(r io.Reader, path string) (*Config, error) {
	p := newTOMLParser(path)
	sc := bufio.NewScanner(r)
	lineNo := 0
	var pendingLine string
	pendingStart := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(stripTOMLComment(sc.Text()))
		if line == "" {
			continue
		}
		if pendingLine != "" {
			pendingLine = pendingLine + " " + line
			if !hasUnclosedTOMLBracket(pendingLine) {
				full := pendingLine
				start := pendingStart
				pendingLine = ""
				pendingStart = 0
				if err := p.applyKeyValue(full, start); err != nil {
					return nil, err
				}
			}
			continue
		}
		if strings.HasPrefix(line, "[[") && strings.HasSuffix(line, "]]") {
			if err := p.enterArrayTable(strings.TrimSpace(line[2:len(line)-2]), lineNo); err != nil {
				return nil, err
			}
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			if err := p.enterTable(strings.TrimSpace(line[1:len(line)-1]), lineNo); err != nil {
				return nil, err
			}
			continue
		}
		if strings.Contains(line, "=") && hasUnclosedTOMLBracket(line) {
			pendingLine = line
			pendingStart = lineNo
			continue
		}
		if err := p.applyKeyValue(line, lineNo); err != nil {
			return nil, err
		}
	}
	if pendingLine != "" {
		return nil, fmt.Errorf("%s:%d: unclosed TOML array bracket", path, pendingStart)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if err := finalizeLoadedConfig(p.cfg, path); err != nil {
		return nil, err
	}
	return p.cfg, nil
}

func hasUnclosedTOMLBracket(s string) bool {
	depth := 0
	inQuote := false
	escaped := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if escaped {
			escaped = false
			continue
		}
		if inQuote {
			if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inQuote = false
			}
			continue
		}
		switch ch {
		case '"':
			inQuote = true
		case '[':
			depth++
		case ']':
			if depth > 0 {
				depth--
			}
		}
	}
	return depth > 0
}

// ValidateDeploymentTier evaluates c against its declared `deployment_tier` (or infers the effective tier
// when omitted) and returns any security violations.
func (c *Config) ValidateDeploymentTier() (string, []string, error) {
	tier := strings.TrimSpace(c.DeploymentTier)
	explicit := tier != ""
	if !explicit {
		hasOpen := false
		allPrivateOrLoopback := true
		for _, ep := range c.Endpoints {
			if ep.Zone == zone.Open {
				hasOpen = true
			}
			if !isLoopbackOrPrivateEndpoint(ep.BaseURL) {
				allPrivateOrLoopback = false
			}
		}
		for _, ip := range c.Integrations {
			if ip.Zone == zone.Open {
				hasOpen = true
			}
			if !isLoopbackOrPrivateEndpoint(ip.APIBaseURL) {
				allPrivateOrLoopback = false
			}
		}
		switch {
		case hasOpen:
			tier = TierHybridZones
		case allPrivateOrLoopback && len(c.Integrations) == 0:
			tier = TierAirgapped
		default:
			tier = TierVPCPrivate
		}
	}

	var violations []string
	switch tier {
	case TierAirgapped:
		for _, ep := range c.AllEndpoints() {
			if ep.Zone == zone.Open {
				violations = append(violations, fmt.Sprintf("endpoint %q uses open zone under airgapped tier", ep.Name))
			}
			if !ep.ApprovedForSecure {
				violations = append(violations, fmt.Sprintf("endpoint %q must set approved_for_secure = true under airgapped tier", ep.Name))
			}
			if len(ep.AllowedDomains) > 0 {
				violations = append(violations, fmt.Sprintf("endpoint %q declares allowed_domains under airgapped tier", ep.Name))
			}
			if !isLoopbackOrPrivateEndpoint(ep.BaseURL) {
				violations = append(violations, fmt.Sprintf("endpoint %q base_url %q is not loopback or RFC1918 private IP under airgapped tier", ep.Name, ep.BaseURL))
			}
		}
		for _, ip := range c.AllIntegrations() {
			violations = append(violations, fmt.Sprintf("integration %q (%s) is forbidden under airgapped tier", ip.Name, ip.Provider))
		}
		for _, jp := range c.AllJudges() {
			if jp.Zone == zone.Open {
				violations = append(violations, "open judge is forbidden under airgapped tier")
			}
		}
		for _, vp := range c.AllVaults() {
			if vp.Zone == zone.Open {
				violations = append(violations, fmt.Sprintf("vault %q uses open zone under airgapped tier", vp.Name))
			}
		}
	case TierVPCPrivate:
		for _, ep := range c.AllEndpoints() {
			if ep.Zone == zone.Open {
				violations = append(violations, fmt.Sprintf("endpoint %q uses open zone under vpc-private tier", ep.Name))
			}
			if !ep.ApprovedForSecure {
				violations = append(violations, fmt.Sprintf("endpoint %q must set approved_for_secure = true under vpc-private tier", ep.Name))
			}
		}
		for _, ip := range c.AllIntegrations() {
			if ip.Zone == zone.Open {
				violations = append(violations, fmt.Sprintf("integration %q uses open zone under vpc-private tier (use internal secure tracker only)", ip.Name))
			} else if ip.APIBaseURL != "" && !IsPrivateOrInternalURL(ip.APIBaseURL) {
				violations = append(violations, fmt.Sprintf("integration %q api_base_url %q targets public internet under vpc-private tier (use internal VPC/RFC1918 host)", ip.Name, ip.APIBaseURL))
			}
		}
		for _, jp := range c.AllJudges() {
			if jp.Zone == zone.Open {
				violations = append(violations, "open judge is forbidden under vpc-private tier")
			}
		}
		for _, vp := range c.AllVaults() {
			if vp.Zone == zone.Open {
				violations = append(violations, fmt.Sprintf("vault %q uses open zone under vpc-private tier", vp.Name))
			}
		}
	case TierHybridZones:
		for _, ep := range c.AllEndpoints() {
			if ep.Zone == zone.Secure && !ep.ApprovedForSecure {
				violations = append(violations, fmt.Sprintf("secure endpoint %q must set approved_for_secure = true", ep.Name))
			}
			if explicit && ep.Zone == zone.Open && len(ep.AllowedDomains) == 0 {
				violations = append(violations, fmt.Sprintf("open endpoint %q must declare non-empty allowed_domains under explicit hybrid-zones tier", ep.Name))
			}
		}
	default:
		return tier, []string{"unknown deployment_tier"}, fmt.Errorf("%w: unknown deployment_tier %q (want airgapped, vpc-private, or hybrid-zones)", ErrDeploymentTierViolation, tier)
	}
	if len(violations) > 0 {
		return tier, violations, fmt.Errorf("%w (%s): %s", ErrDeploymentTierViolation, tier, strings.Join(violations, "; "))
	}
	return tier, nil, nil
}

// AllowsZone verifies whether security zone z is permitted under the declared deployment_tier.
// Both airgapped and vpc-private tiers forbid open-zone Seats, Cases, and external egress.
func (c *Config) AllowsZone(z zone.Zone) error {
	if !z.Valid() {
		return zone.ErrInvalidZone
	}
	tier := strings.TrimSpace(c.DeploymentTier)
	if tier == TierAirgapped || tier == TierVPCPrivate {
		if z == zone.Open {
			return fmt.Errorf("%w (%s): open zone is forbidden under %s deployment_tier", ErrDeploymentTierViolation, tier, tier)
		}
	}
	return nil
}

func isLoopbackOrPrivateEndpoint(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return false
	}
	host := strings.ToLower(strings.Trim(u.Hostname(), "[]"))
	if host == "localhost" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate()
	}
	return false
}

func splitTOMLCommaItems(inner string) []string {
	var parts []string
	var cur strings.Builder
	var quote byte
	escaped := false
	for i := 0; i < len(inner); i++ {
		ch := inner[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			continue
		}
		if quote != 0 {
			if quote == '"' && ch == '\\' {
				cur.WriteByte(ch)
				escaped = true
				continue
			}
			if ch == quote {
				quote = 0
			}
			cur.WriteByte(ch)
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			cur.WriteByte(ch)
			continue
		}
		if ch == ',' {
			parts = append(parts, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(ch)
	}
	if strings.TrimSpace(cur.String()) != "" {
		parts = append(parts, cur.String())
	}
	return parts
}

func parseStringArrayPreserveCase(val string) ([]string, error) {
	trimmed := strings.TrimSpace(val)
	if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
		inner := strings.TrimSpace(trimmed[1 : len(trimmed)-1])
		if inner == "" {
			return nil, nil
		}
		var out []string
		for _, item := range splitTOMLCommaItems(inner) {
			s, err := unquoteString(strings.TrimSpace(item))
			if err != nil {
				return nil, err
			}
			if clean := strings.TrimSpace(s); clean != "" {
				out = append(out, clean)
			}
		}
		return out, nil
	}
	s, err := unquoteString(trimmed)
	if err != nil {
		return nil, err
	}
	if clean := strings.TrimSpace(s); clean != "" {
		return []string{clean}, nil
	}
	return nil, nil
}

func parseStringOrArray(val string) ([]string, error) {
	trimmed := strings.TrimSpace(val)
	if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
		inner := strings.TrimSpace(trimmed[1 : len(trimmed)-1])
		if inner == "" {
			return nil, nil
		}
		var out []string
		for _, item := range splitTOMLCommaItems(inner) {
			s, err := unquoteString(strings.TrimSpace(item))
			if err != nil {
				return nil, err
			}
			if clean := strings.ToLower(strings.TrimSpace(s)); clean != "" {
				out = append(out, clean)
			}
		}
		return out, nil
	}
	s, err := unquoteString(trimmed)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, part := range strings.Split(s, ",") {
		if clean := strings.ToLower(strings.TrimSpace(part)); clean != "" {
			out = append(out, clean)
		}
	}
	return out, nil
}

func parseCasePreservingArray(val string) ([]string, error) {
	trimmed := strings.TrimSpace(val)
	if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
		inner := strings.TrimSpace(trimmed[1 : len(trimmed)-1])
		if inner == "" {
			return nil, nil
		}
		var out []string
		for _, item := range strings.Split(inner, ",") {
			s, err := unquoteString(strings.TrimSpace(item))
			if err != nil {
				return nil, err
			}
			if clean := strings.TrimSpace(s); clean != "" {
				out = append(out, clean)
			}
		}
		return out, nil
	}
	s, err := unquoteString(trimmed)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, part := range strings.Split(s, ",") {
		if clean := strings.TrimSpace(part); clean != "" {
			out = append(out, clean)
		}
	}
	return out, nil
}

// AllVaults returns configured local Obsidian-compatible Markdown Vault profiles sorted by name.
func (c *Config) AllVaults() []VaultProfile {
	if c == nil || len(c.Vaults) == 0 {
		return nil
	}
	names := make([]string, 0, len(c.Vaults))
	for k := range c.Vaults {
		names = append(names, k)
	}
	slices.Sort(names)
	out := make([]VaultProfile, 0, len(names))
	for _, k := range names {
		out = append(out, c.Vaults[k])
	}
	return out
}

// ResolveEndpoint looks up an EndpointProfile by name from nerv.toml.
func (c *Config) ResolveEndpoint(name string) (zone.EndpointProfile, error) {
	ep, ok := c.Endpoints[name]
	if !ok {
		return zone.EndpointProfile{}, fmt.Errorf("%w: %q", ErrEndpointNotConfigured, name)
	}
	return ep, nil
}

// AllEndpoints returns all configured EndpointProfiles in deterministic name order.
func (c *Config) AllEndpoints() []zone.EndpointProfile {
	names := make([]string, 0, len(c.Endpoints))
	for k := range c.Endpoints {
		names = append(names, k)
	}
	slices.Sort(names)
	out := make([]zone.EndpointProfile, 0, len(names))
	for _, n := range names {
		out = append(out, c.Endpoints[n])
	}
	return out
}

// AllIntegrations returns all configured IntegrationProfiles in deterministic name order.
func (c *Config) AllIntegrations() []IntegrationProfile {
	names := make([]string, 0, len(c.Integrations))
	for k := range c.Integrations {
		names = append(names, k)
	}
	slices.Sort(names)
	out := make([]IntegrationProfile, 0, len(names))
	for _, n := range names {
		out = append(out, c.Integrations[n])
	}
	return out
}

// AllJudges returns all configured JudgeProfiles in deterministic zone order (secure, then open).
func (c *Config) AllJudges() []JudgeProfile {
	if c == nil || len(c.Judges) == 0 {
		return nil
	}
	out := make([]JudgeProfile, 0, len(c.Judges))
	for _, z := range []zone.Zone{zone.Secure, zone.Open} {
		if jp, ok := c.Judges[z]; ok {
			out = append(out, jp)
		}
	}
	return out
}

func stripTOMLComment(s string) string {
	inDouble := false
	inSingle := false
	escaped := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if escaped {
			escaped = false
			continue
		}
		if ch == '\\' && inDouble {
			escaped = true
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if ch == '#' && !inDouble && !inSingle {
			return s[:i]
		}
	}
	return s
}

func unquoteString(s string) (string, error) {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return strconv.Unquote(s)
	}
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return s[1 : len(s)-1], nil
	}
	return "", fmt.Errorf("expected quoted string, got %q", s)
}

// IsPrivateOrInternalURL reports whether rawURL targets a loopback, RFC1918 private IP, or internal corporate domain (`.internal` / `.corp` / `.lan`).
func IsPrivateOrInternalURL(rawURL string) bool {
	if isLoopbackOrPrivateEndpoint(rawURL) {
		return true
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.Trim(u.Hostname(), "[]"))
	return strings.HasSuffix(host, ".internal") || strings.HasSuffix(host, ".corp") || strings.HasSuffix(host, ".lan")
}

func isValidEndpointCapability(capName string) bool {
	switch strings.TrimSpace(capName) {
	case "repo_read", "cell_write", "vision_input", "web_egress", "external_publish", "image_gen":
		return true
	default:
		return false
	}
}

func quoteStringSliceTOML(items []string) string {
	quoted := make([]string, 0, len(items))
	for _, it := range items {
		if s := strings.TrimSpace(it); s != "" {
			quoted = append(quoted, strconv.Quote(s))
		}
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// FormatTOML serializes c into NERV's canonical TOML format (strictly referencing env var names, never inline secrets).
func FormatTOML(c *Config) string {
	if c == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("# NERV operator configuration\n")
	if strings.TrimSpace(c.DeploymentTier) != "" {
		fmt.Fprintf(&b, "deployment_tier = %s\n\n", strconv.Quote(strings.TrimSpace(c.DeploymentTier)))
	}
	if c.Scheduler.Enabled || c.Scheduler.SyncInterval != "" || c.Scheduler.DreamInterval != "" || c.Scheduler.StaleInterval != "" || c.Scheduler.OpenStaleCases || c.Scheduler.AutoProposeCases {
		b.WriteString("[scheduler]\n")
		fmt.Fprintf(&b, "enabled = %t\n", c.Scheduler.Enabled)
		if strings.TrimSpace(c.Scheduler.SyncInterval) != "" {
			fmt.Fprintf(&b, "sync_interval = %s\n", strconv.Quote(strings.TrimSpace(c.Scheduler.SyncInterval)))
		}
		if strings.TrimSpace(c.Scheduler.DreamInterval) != "" {
			fmt.Fprintf(&b, "dream_interval = %s\n", strconv.Quote(strings.TrimSpace(c.Scheduler.DreamInterval)))
		}
		if strings.TrimSpace(c.Scheduler.StaleInterval) != "" {
			fmt.Fprintf(&b, "stale_interval = %s\n", strconv.Quote(strings.TrimSpace(c.Scheduler.StaleInterval)))
		}
		if c.Scheduler.OpenStaleCases {
			b.WriteString("open_stale_cases = true\n")
		}
		if c.Scheduler.AutoProposeCases {
			b.WriteString("auto_propose_cases = true\n")
		}
		b.WriteString("\n")
	}
	if strings.TrimSpace(c.Setup.ProvisioningHarness) != "" || strings.TrimSpace(c.Setup.ProvisioningModel) != "" {
		b.WriteString("[setup]\n")
		if strings.TrimSpace(c.Setup.ProvisioningHarness) != "" {
			fmt.Fprintf(&b, "provisioning_harness = %s\n", strconv.Quote(strings.TrimSpace(c.Setup.ProvisioningHarness)))
		}
		if strings.TrimSpace(c.Setup.ProvisioningModel) != "" {
			fmt.Fprintf(&b, "provisioning_model = %s\n", strconv.Quote(strings.TrimSpace(c.Setup.ProvisioningModel)))
		}
		b.WriteString("\n")
	}
	if strings.TrimSpace(c.Upgrade.ReleaseFeedURL) != "" || c.Upgrade.AutoSync {
		b.WriteString("[upgrade]\n")
		if strings.TrimSpace(c.Upgrade.ReleaseFeedURL) != "" {
			fmt.Fprintf(&b, "release_feed_url = %s\n", strconv.Quote(strings.TrimSpace(c.Upgrade.ReleaseFeedURL)))
		}
		if c.Upgrade.AutoSync {
			b.WriteString("auto_sync = true\n")
		}
		b.WriteString("\n")
	}
	for _, ep := range c.AllEndpoints() {
		fmt.Fprintf(&b, "[endpoints.%s]\n", ep.Name)
		fmt.Fprintf(&b, "zone = %s\n", strconv.Quote(string(ep.Zone)))
		fmt.Fprintf(&b, "base_url = %s\n", strconv.Quote(strings.TrimSpace(ep.BaseURL)))
		if strings.TrimSpace(ep.AuthEnv) != "" {
			fmt.Fprintf(&b, "auth_env = %s\n", strconv.Quote(strings.TrimSpace(ep.AuthEnv)))
		}
		if len(ep.Harnesses) > 0 {
			fmt.Fprintf(&b, "harnesses = %s\n", quoteStringSliceTOML(ep.Harnesses))
		}
		if len(ep.ModelModalities) > 0 {
			fmt.Fprintf(&b, "model_modalities = %s\n", quoteStringSliceTOML(ep.ModelModalities))
		}
		if len(ep.Capabilities) > 0 {
			fmt.Fprintf(&b, "capabilities = %s\n", quoteStringSliceTOML(ep.Capabilities))
		}
		if strings.TrimSpace(ep.AuthMode) != "" {
			fmt.Fprintf(&b, "auth_mode = %s\n", strconv.Quote(ep.AuthMode))
		}
		if strings.TrimSpace(ep.FallbackModel) != "" {
			fmt.Fprintf(&b, "fallback_model = %s\n", strconv.Quote(strings.TrimSpace(ep.FallbackModel)))
		}
		if len(ep.AllowedDomains) > 0 {
			fmt.Fprintf(&b, "allowed_domains = %s\n", quoteStringSliceTOML(ep.AllowedDomains))
		}
		fmt.Fprintf(&b, "approved_for_secure = %t\n\n", ep.ApprovedForSecure)
		for _, m := range ep.Models {
			if strings.TrimSpace(m.Name) == "" {
				continue
			}
			fmt.Fprintf(&b, "[endpoints.%s.models.%s]\n", ep.Name, strconv.Quote(strings.TrimSpace(m.Name)))
			if m.ContextTokens != 0 {
				fmt.Fprintf(&b, "context_tokens = %d\n", m.ContextTokens)
			}
			if m.OutputTokens != 0 {
				fmt.Fprintf(&b, "output_tokens = %d\n", m.OutputTokens)
			}
			if len(m.Modalities) > 0 {
				fmt.Fprintf(&b, "modalities = %s\n", quoteStringSliceTOML(m.Modalities))
			}
			if len(m.Capabilities) > 0 {
				fmt.Fprintf(&b, "capabilities = %s\n", quoteStringSliceTOML(m.Capabilities))
			}
			b.WriteString("\n")
		}
	}
	repoNames := make([]string, 0, len(c.Repos))
	for k := range c.Repos {
		repoNames = append(repoNames, k)
	}
	slices.Sort(repoNames)
	for _, rName := range repoNames {
		fmt.Fprintf(&b, "[repos.%s]\npath = %s\n", rName, strconv.Quote(strings.TrimSpace(c.Repos[rName])))
		if bounds := c.RepoModuleBoundaries[rName]; len(bounds) > 0 {
			fmt.Fprintf(&b, "module_boundaries = %s\n", quoteStringSliceTOML(bounds))
		}
		b.WriteString("\n")
	}
	for _, id := range slices.Sorted(maps.Keys(c.Workspaces)) {
		ws := c.Workspaces[id]
		fmt.Fprintf(&b, "[workspaces.%s]\nname = %s\nrepositories = %s\nseats = %s\n", id, strconv.Quote(ws.Name), quoteStringSliceTOML(ws.Repositories), quoteStringSliceTOML(ws.Seats))
		if ws.Description != "" {
			fmt.Fprintf(&b, "description = %s\n", strconv.Quote(ws.Description))
		}
		if len(ws.Connectors) > 0 {
			fmt.Fprintf(&b, "connectors = %s\n", quoteStringSliceTOML(ws.Connectors))
		}
		b.WriteString("\n")
		for _, pid := range slices.Sorted(maps.Keys(ws.Projects)) {
			p := ws.Projects[pid]
			fmt.Fprintf(&b, "[workspaces.%s.projects.%s]\nname = %s\ndescription = %s\nrepositories = %s\nresources = %s\ndeployment_targets = %s\n\n", id, pid, strconv.Quote(p.Name), strconv.Quote(p.Description), quoteStringSliceTOML(p.Repositories), quoteStringSliceTOML(p.Resources), quoteStringSliceTOML(p.Targets))
		}
	}
	projNames := make([]string, 0, len(c.Projects))
	for k := range c.Projects {
		projNames = append(projNames, k)
	}
	slices.Sort(projNames)
	for _, pName := range projNames {
		pr := delivery.NormalizeProject(c.Projects[pName])
		fmt.Fprintf(&b, "[projects.%s]\n", pr.ProjectID)
		if pr.Policy != nil {
			raw, _ := json.Marshal(pr.Policy)
			fmt.Fprintf(&b, "release_policy = %s\n", strconv.Quote(string(raw)))
		}
		if pr.WorkspaceID != "" {
			fmt.Fprintf(&b, "workspace_id = %s\n", strconv.Quote(pr.WorkspaceID))
		}
		if pr.Name != "" {
			fmt.Fprintf(&b, "name = %s\n", strconv.Quote(pr.Name))
		}
		if pr.Description != "" {
			fmt.Fprintf(&b, "description = %s\n", strconv.Quote(pr.Description))
		}
		fmt.Fprintf(&b, "zone = %s\n", strconv.Quote(string(pr.Zone)))
		if pr.RepoID != "" {
			fmt.Fprintf(&b, "repo_id = %s\n", strconv.Quote(pr.RepoID))
		}
		if pr.BackMergeVerification != "" {
			fmt.Fprintf(&b, "back_merge_verification = %s\n", strconv.Quote(pr.BackMergeVerification))
		}
		if pr.BackMergeMode != "" {
			fmt.Fprintf(&b, "back_merge_mode = %s\n", strconv.Quote(pr.BackMergeMode))
		}
		if pr.PRUsage != "" {
			fmt.Fprintf(&b, "pr_usage = %s\n", strconv.Quote(pr.PRUsage))
		}
		if pr.BackMergeWorkflow != "" {
			fmt.Fprintf(&b, "back_merge_workflow = %s\n", strconv.Quote(pr.BackMergeWorkflow))
		}
		if pr.BackMergeCI != "" {
			fmt.Fprintf(&b, "back_merge_ci = %s\n", strconv.Quote(pr.BackMergeCI))
		}
		if pr.BackMergeCheck != "" {
			fmt.Fprintf(&b, "back_merge_check = %s\n", strconv.Quote(pr.BackMergeCheck))
		}
		if pr.BackMergeMethod != "" {
			fmt.Fprintf(&b, "back_merge_method = %s\n", strconv.Quote(pr.BackMergeMethod))
		}
		if len(pr.VerificationRunners) > 0 {
			fmt.Fprintf(&b, "verification_runners = %s\n", quoteStringSliceTOML(pr.VerificationRunners))
		}
		if pr.VerificationInstructions != "" {
			fmt.Fprintf(&b, "verification_instructions = %s\n", strconv.Quote(pr.VerificationInstructions))
		}
		if pr.DefaultBranch != "" {
			fmt.Fprintf(&b, "default_branch = %s\n", strconv.Quote(pr.DefaultBranch))
		}
		if pr.VersionScheme != "" {
			fmt.Fprintf(&b, "version_scheme = %s\n", strconv.Quote(pr.VersionScheme))
		}
		if pr.TagPattern != "" {
			fmt.Fprintf(&b, "tag_pattern = %s\n", strconv.Quote(pr.TagPattern))
		}
		if pr.CIConnector != "" {
			fmt.Fprintf(&b, "ci_connector = %s\n", strconv.Quote(pr.CIConnector))
		}
		if pr.DeploymentMode != "" {
			fmt.Fprintf(&b, "deployment_mode = %s\n", strconv.Quote(string(pr.DeploymentMode)))
		}
		if pr.GitOpsConnector != "" {
			fmt.Fprintf(&b, "gitops_connector = %s\n", strconv.Quote(pr.GitOpsConnector))
		}
		if pr.GitOpsApp != "" {
			fmt.Fprintf(&b, "gitops_app = %s\n", strconv.Quote(pr.GitOpsApp))
		}
		if pr.CanaryConnector != "" {
			fmt.Fprintf(&b, "canary_connector = %s\n", strconv.Quote(pr.CanaryConnector))
		}
		if pr.CanaryWindow != "" {
			fmt.Fprintf(&b, "canary_window = %s\n", strconv.Quote(pr.CanaryWindow))
		}
		if pr.DocTarget != "" {
			fmt.Fprintf(&b, "doc_target = %s\n", strconv.Quote(pr.DocTarget))
		}
		if pr.DefaultPlannerSeat != "" {
			fmt.Fprintf(&b, "default_planner_seat = %s\n", strconv.Quote(pr.DefaultPlannerSeat))
		}
		if len(pr.UpstreamTargets) > 0 {
			fmt.Fprintf(&b, "upstream_targets = %s\n", quoteStringSliceTOML(pr.UpstreamTargets))
		}
		if pr.DefaultEnvironment != "" {
			fmt.Fprintf(&b, "default_environment = %s\n", strconv.Quote(string(pr.DefaultEnvironment)))
		}
		if pr.DefaultStrategy != "" {
			fmt.Fprintf(&b, "default_strategy = %s\n", strconv.Quote(string(pr.DefaultStrategy)))
		}
		if pr.RollbackRefPolicy != "" {
			fmt.Fprintf(&b, "rollback_ref_policy = %s\n", strconv.Quote(pr.RollbackRefPolicy))
		}
		if pr.MilestoneSource != "" {
			fmt.Fprintf(&b, "milestone_source = %s\n", strconv.Quote(string(pr.MilestoneSource)))
		}
		if pr.RepoMilestoneFile != "" {
			fmt.Fprintf(&b, "repo_milestone_file = %s\n", strconv.Quote(pr.RepoMilestoneFile))
		}
		b.WriteString("\n")
		for _, m := range pr.Milestones {
			fmt.Fprintf(&b, "[[projects.%s.milestones]]\n", pr.ProjectID)
			fmt.Fprintf(&b, "milestone_id = %s\n", strconv.Quote(m.MilestoneID))
			if m.Mode == delivery.MilestoneModeAgentAuto && m.OwnerSeat != "" {
				fmt.Fprintf(&b, "owner_seat = %s\n", strconv.Quote(m.OwnerSeat))
			}
			if m.Title != "" {
				fmt.Fprintf(&b, "title = %s\n", strconv.Quote(m.Title))
			}
			if m.Mode != "" {
				fmt.Fprintf(&b, "mode = %s\n", strconv.Quote(string(m.Mode)))
			}
			if m.Workflow != "" {
				fmt.Fprintf(&b, "workflow = %s\n", strconv.Quote(m.Workflow))
			}
			if m.Script != "" {
				fmt.Fprintf(&b, "script = %s\n", strconv.Quote(m.Script))
			}
			if len(m.ScriptArgs) > 0 {
				fmt.Fprintf(&b, "script_args = %s\n", quoteStringSliceTOML(m.ScriptArgs))
			}
			if m.Detached {
				fmt.Fprintf(&b, "detached = true\n")
			}
			if m.Trigger != "" {
				fmt.Fprintf(&b, "trigger = %s\n", strconv.Quote(string(m.Trigger)))
			}
			if m.Report != "" {
				fmt.Fprintf(&b, "report = %s\n", strconv.Quote(m.Report))
			}
			if m.PublishArtifact != "" {
				fmt.Fprintf(&b, "publish_artifact = %s\n", strconv.Quote(m.PublishArtifact))
			}
			if m.Environment != "" {
				fmt.Fprintf(&b, "environment = %s\n", strconv.Quote(m.Environment))
			}
			if m.TestKind != "" {
				fmt.Fprintf(&b, "test_kind = %s\n", strconv.Quote(m.TestKind))
			}
			if len(m.Platforms) > 0 {
				fmt.Fprintf(&b, "platforms = %s\n", formatInlineStringMapTOML(m.Platforms))
			}
			if len(m.WorkflowInputs) > 0 {
				fmt.Fprintf(&b, "workflow_inputs = %s\n", formatInlineStringMapTOML(m.WorkflowInputs))
			}
			if len(m.Labels) > 0 {
				fmt.Fprintf(&b, "labels = %s\n", quoteStringSliceTOML(m.Labels))
			}
			if len(m.Checklist) > 0 {
				fmt.Fprintf(&b, "checklist = %s\n", quoteStringSliceTOML(m.Checklist))
			}
			if len(m.Attachments) > 0 {
				am := make(map[string]string, len(m.Attachments))
				for _, a := range m.Attachments {
					if a.Title != "" && a.URL != "" {
						am[a.Title] = a.URL
					}
				}
				if len(am) > 0 {
					fmt.Fprintf(&b, "attachments = %s\n", formatInlineStringMapTOML(am))
				}
			}
			for _, rule := range m.Required {
				fmt.Fprintf(&b, "[[projects.%s.milestones.required]]\ntest_id = %s\nplatforms = %s\n", pr.ProjectID, strconv.Quote(rule.ID), quoteStringSliceTOML(rule.Platforms))
				if rule.PR != 0 {
					fmt.Fprintf(&b, "pr = %d\n", rule.PR)
				}
				if rule.Requirement != "" {
					fmt.Fprintf(&b, "requirement = %s\n", strconv.Quote(rule.Requirement))
				}
			}
			b.WriteString("\n")
		}
	}
	delNames := make([]string, 0, len(c.Delegates))
	for k := range c.Delegates {
		delNames = append(delNames, k)
	}
	slices.Sort(delNames)
	for _, dName := range delNames {
		dp := c.Delegates[dName]
		fmt.Fprintf(&b, "[delegates.%s]\n", dName)
		if strings.TrimSpace(dp.Protocol) != "" {
			fmt.Fprintf(&b, "protocol = %s\n", strconv.Quote(strings.TrimSpace(dp.Protocol)))
		}
		if dp.RuntimePin != "" {
			fmt.Fprintf(&b, "runtime_pin = %s\n", strconv.Quote(dp.RuntimePin))
		}
		if strings.TrimSpace(dp.Binary) != "" {
			fmt.Fprintf(&b, "binary = %s\n", strconv.Quote(strings.TrimSpace(dp.Binary)))
		}
		if strings.TrimSpace(dp.A2AURL) != "" {
			fmt.Fprintf(&b, "a2a_url = %s\n", strconv.Quote(strings.TrimSpace(dp.A2AURL)))
		}
		if strings.TrimSpace(dp.AuthEnv) != "" {
			fmt.Fprintf(&b, "auth_env = %s\n", strconv.Quote(strings.TrimSpace(dp.AuthEnv)))
		}
		if strings.TrimSpace(dp.Model) != "" {
			fmt.Fprintf(&b, "model = %s\n", strconv.Quote(strings.TrimSpace(dp.Model)))
		}
		if strings.TrimSpace(dp.ModelFamily) != "" {
			fmt.Fprintf(&b, "model_family = %s\n", strconv.Quote(strings.TrimSpace(dp.ModelFamily)))
		}
		b.WriteString("\n")
	}
	for _, ip := range c.AllIntegrations() {
		fmt.Fprintf(&b, "[integrations.%s]\n", ip.Name)
		fmt.Fprintf(&b, "provider = %s\n", strconv.Quote(strings.TrimSpace(ip.Provider)))
		z := ip.Zone
		if z == "" {
			z = zone.Open
		}
		fmt.Fprintf(&b, "zone = %s\n", strconv.Quote(string(z)))
		if strings.TrimSpace(ip.Repo) != "" {
			fmt.Fprintf(&b, "repo = %s\n", strconv.Quote(strings.TrimSpace(ip.Repo)))
		}
		if strings.TrimSpace(ip.Project) != "" {
			fmt.Fprintf(&b, "project = %s\n", strconv.Quote(strings.TrimSpace(ip.Project)))
		}
		if strings.TrimSpace(ip.ParentPageID) != "" {
			fmt.Fprintf(&b, "parent_page_id = %s\n", strconv.Quote(strings.TrimSpace(ip.ParentPageID)))
		}
		if strings.TrimSpace(ip.App) != "" {
			fmt.Fprintf(&b, "app = %s\n", strconv.Quote(strings.TrimSpace(ip.App)))
		}
		if strings.TrimSpace(ip.CanaryWindow) != "" {
			fmt.Fprintf(&b, "canary_window = %s\n", strconv.Quote(strings.TrimSpace(ip.CanaryWindow)))
		}
		if strings.TrimSpace(ip.APIBaseURL) != "" {
			fmt.Fprintf(&b, "api_base_url = %s\n", strconv.Quote(strings.TrimSpace(ip.APIBaseURL)))
		}
		syncMode := strings.TrimSpace(ip.SyncMode)
		if syncMode == "" {
			syncMode = "envelope_only"
		}
		fmt.Fprintf(&b, "sync_mode = %s\n", strconv.Quote(syncMode))
		if len(ip.IssueFeatures) > 0 {
			fmt.Fprintf(&b, "issue_features = %s\n", quoteStringSliceTOML(ip.IssueFeatures))
		}
		if len(ip.RequiredWorkflows) > 0 {
			fmt.Fprintf(&b, "required_workflows = %s\n", quoteStringSliceTOML(ip.RequiredWorkflows))
		}
		if len(ip.Labels) > 0 {
			fmt.Fprintf(&b, "labels = %s\n", quoteStringSliceTOML(ip.Labels))
		}
		if ip.AllowOutboundPush {
			b.WriteString("allow_outbound_push = true\n")
		}
		if ip.AutoPR {
			b.WriteString("auto_pr = true\n")
		}
		if strings.TrimSpace(ip.AuthEnv) != "" {
			fmt.Fprintf(&b, "auth_env = %s\n", strconv.Quote(strings.TrimSpace(ip.AuthEnv)))
		}
		if strings.TrimSpace(ip.WebhookSecretEnv) != "" {
			fmt.Fprintf(&b, "webhook_secret_env = %s\n", strconv.Quote(strings.TrimSpace(ip.WebhookSecretEnv)))
		}
		b.WriteString("\n")
		if len(ip.Metrics) > 0 {
			mKeys := make([]string, 0, len(ip.Metrics))
			for mk := range ip.Metrics {
				mKeys = append(mKeys, mk)
			}
			slices.Sort(mKeys)
			for _, mk := range mKeys {
				ms := ip.Metrics[mk]
				fmt.Fprintf(&b, "[integrations.%s.metrics.%s]\n", ip.Name, mk)
				fmt.Fprintf(&b, "query = %s\n", strconv.Quote(strings.TrimSpace(ms.Query)))
				fmt.Fprintf(&b, "threshold = %g\n", ms.Threshold)
				if strings.TrimSpace(ms.Unit) != "" {
					fmt.Fprintf(&b, "unit = %s\n", strconv.Quote(strings.TrimSpace(ms.Unit)))
				}
				if strings.TrimSpace(ms.Direction) != "" {
					fmt.Fprintf(&b, "direction = %s\n", strconv.Quote(strings.TrimSpace(ms.Direction)))
				}
				if ms.HasBaseline {
					fmt.Fprintf(&b, "baseline = %g\n", ms.Baseline)
				}
				b.WriteString("\n")
			}
		}
	}
	for _, jp := range c.AllJudges() {
		fmt.Fprintf(&b, "[judges.%s]\n", jp.Zone)
		if d := strings.TrimSpace(jp.Delegate); d != "" {
			fmt.Fprintf(&b, "delegate = %s\n", strconv.Quote(d))
		}
		if ep := strings.TrimSpace(jp.EndpointProfile); ep != "" {
			fmt.Fprintf(&b, "endpoint_profile = %s\n", strconv.Quote(ep))
		}
		if m := strings.TrimSpace(jp.Model); m != "" {
			fmt.Fprintf(&b, "model = %s\n", strconv.Quote(m))
		}
		if len(jp.IssueFeatures) > 0 {
			fmt.Fprintf(&b, "issue_features = %s\n", quoteStringSliceTOML(jp.IssueFeatures))
		}
		b.WriteString("\n")
	}
	for _, vp := range c.AllVaults() {
		fmt.Fprintf(&b, "[vaults.%s]\n", vp.Name)
		fmt.Fprintf(&b, "path = %s\n", strconv.Quote(strings.TrimSpace(vp.Path)))
		z := vp.Zone
		if z == "" {
			z = zone.Secure
		}
		fmt.Fprintf(&b, "zone = %s\n\n", strconv.Quote(string(z)))
	}
	if c.OrgOptimization.WindowDays > 0 || c.OrgOptimization.MinSamples > 0 || c.OrgOptimization.DeferCooldownDays > 0 || c.OrgOptimization.DeferCooldownSet {
		b.WriteString("[org_optimization]\n")
		if c.OrgOptimization.WindowDays > 0 {
			fmt.Fprintf(&b, "window_days = %d\n", c.OrgOptimization.WindowDays)
		}
		if c.OrgOptimization.MinSamples > 0 {
			fmt.Fprintf(&b, "min_samples = %d\n", c.OrgOptimization.MinSamples)
		}
		if c.OrgOptimization.DeferCooldownDays > 0 || c.OrgOptimization.DeferCooldownSet {
			fmt.Fprintf(&b, "defer_cooldown_days = %d\n", c.OrgOptimization.DeferCooldownDays)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// ValidateRoundTrip validates c against deployment_tier rules, serializes it to TOML in memory,
// and re-parses it without touching any file on disk.
func ValidateRoundTrip(c *Config) (*Config, error) {
	if c == nil {
		return nil, errors.New("nil config")
	}
	if _, _, err := c.ValidateDeploymentTier(); err != nil {
		return nil, err
	}
	return loadReader(strings.NewReader(FormatTOML(c)), "<memory>")
}

// SaveAtomic validates c against deployment_tier rules, writes it to a temporary 0600 file, re-parses it to verify
// round-trip integrity, and atomically replaces path.
func SaveAtomic(path string, c *Config) error {
	if c == nil {
		return errors.New("nil config")
	}
	if _, _, err := c.ValidateDeploymentTier(); err != nil {
		return err
	}
	cleanPath := strings.TrimSpace(path)
	if cleanPath == "" {
		cleanPath = "nerv.toml"
	}
	if err := os.MkdirAll(filepath.Dir(cleanPath), 0o700); err != nil {
		return err
	}
	raw := FormatTOML(c)
	tmp := cleanPath + ".tmp"
	if err := os.WriteFile(tmp, []byte(raw), 0o600); err != nil {
		return err
	}
	if _, err := Load(tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, cleanPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func parseInlineStringMapTOML(raw string) (map[string]string, error) {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, "{") || !strings.HasSuffix(s, "}") {
		return nil, fmt.Errorf("expected inline table {...}, got %q", raw)
	}
	inner := strings.TrimSpace(s[1 : len(s)-1])
	out := make(map[string]string)
	if inner == "" {
		return out, nil
	}
	parts := splitTopLevelCSV(inner)
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			return nil, fmt.Errorf("invalid inline table entry %q", part)
		}
		key := strings.TrimSpace(k)
		if len(key) >= 2 && ((key[0] == '"' && key[len(key)-1] == '"') || (key[0] == '\'' && key[len(key)-1] == '\'')) {
			uq, err := unquoteString(key)
			if err != nil {
				return nil, err
			}
			key = strings.TrimSpace(uq)
		}
		val, err := unquoteString(strings.TrimSpace(v))
		if err != nil {
			return nil, err
		}
		if key != "" && strings.TrimSpace(val) != "" {
			out[key] = strings.TrimSpace(val)
		}
	}
	return out, nil
}

func splitTopLevelCSV(s string) []string {
	var parts []string
	var cur strings.Builder
	var quote byte
	escaped := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			continue
		}
		if quote != 0 {
			if ch == '\\' && quote == '"' {
				escaped = true
			} else if ch == quote {
				quote = 0
			}
			cur.WriteByte(ch)
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			cur.WriteByte(ch)
			continue
		}
		if ch == ',' {
			parts = append(parts, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(ch)
	}
	if cur.Len() > 0 {
		parts = append(parts, cur.String())
	}
	return parts
}

func formatInlineStringMapTOML(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s = %s", strconv.Quote(k), strconv.Quote(m[k])))
	}
	return "{ " + strings.Join(parts, ", ") + " }"
}
