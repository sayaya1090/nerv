package config

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"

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
	Binary      string
	Model       string
	ModelFamily string
}

// IntegrationProfile configures a Thin Governance Envelope external connector (`[integrations.<name>]` in nerv.toml).
// Credentials are referenced strictly via environment variable names (`auth_env`, `webhook_secret_env`), never inline secrets.
type IntegrationProfile struct {
	Name              string    `json:"name"`
	Provider          string    `json:"provider"`                     // "github" | "gitlab" | "confluence" | "jira" | "linear" | "sentry" | "alertmanager" | "slack" | "webhook"
	Repo              string    `json:"repo,omitempty"`               // "owner/repo" for github, "group/project" for gitlab
	Project           string    `json:"project,omitempty"`            // project/space key for jira/linear/confluence
	Zone              zone.Zone `json:"zone"`                         // defaults to "open" (external inputs tainted fail-closed)
	APIBaseURL        string    `json:"api_base_url"`                 // defaults to "https://api.github.com" for github
	SyncMode          string    `json:"sync_mode"`                    // "envelope_only"
	AuthEnv           string    `json:"auth_env,omitempty"`           // env var holding API bearer token
	WebhookSecretEnv  string    `json:"webhook_secret_env,omitempty"` // env var holding webhook HMAC/token secret
	Labels            []string  `json:"labels,omitempty"`
	RequiredWorkflows []string  `json:"required_workflows,omitempty"`  // required CI workflow/job names for candidate_sha verification
	AllowOutboundPush bool      `json:"allow_outbound_push,omitempty"` // required to push secure metadata to non-private SaaS hosts
}

// VaultProfile configures an Obsidian-compatible local Markdown directory (`[vaults.<name>]` in nerv.toml)
// for reference-only Case/Decision document attachment and closed-Case retrospective export.
type VaultProfile struct {
	Name string    `json:"name"`
	Path string    `json:"path"`
	Zone zone.Zone `json:"zone"` // defaults to "secure"
}

// Config holds operator-authorized deployment tier, endpoint profiles, repository roots, delegate overrides,
// external tracker/CI/runbook connectors, and local Markdown vaults loaded from nerv.toml.
type Config struct {
	DeploymentTier string
	Endpoints      map[string]zone.EndpointProfile
	Repos          map[string]string
	Delegates      map[string]DelegateProfile
	Integrations   map[string]IntegrationProfile
	Vaults         map[string]VaultProfile
}

// Load parses a minimal TOML configuration defining [endpoints.<name>], [repos.<id>], [delegates.<name>],
// and [integrations.<name>] sections, preserving '#' characters inside quoted string values.
func Load(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	cfg := &Config{
		Endpoints:    make(map[string]zone.EndpointProfile),
		Repos:        make(map[string]string),
		Delegates:    make(map[string]DelegateProfile),
		Integrations: make(map[string]IntegrationProfile),
		Vaults:       make(map[string]VaultProfile),
	}
	var currentKind, currentSection string

	sc := bufio.NewScanner(f)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(stripTOMLComment(sc.Text()))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			sec := strings.TrimSpace(line[1 : len(line)-1])
			if name, ok := strings.CutPrefix(sec, "endpoints."); ok && strings.TrimSpace(name) != "" {
				currentKind = "endpoint"
				currentSection = strings.TrimSpace(name)
				ep := cfg.Endpoints[currentSection]
				ep.Name = currentSection
				cfg.Endpoints[currentSection] = ep
				continue
			}
			if repoID, ok := strings.CutPrefix(sec, "repos."); ok && strings.TrimSpace(repoID) != "" {
				currentKind = "repo"
				currentSection = strings.TrimSpace(repoID)
				continue
			}
			if delName, ok := strings.CutPrefix(sec, "delegates."); ok && strings.TrimSpace(delName) != "" {
				currentKind = "delegate"
				currentSection = strings.TrimSpace(delName)
				dp := cfg.Delegates[currentSection]
				dp.Name = currentSection
				cfg.Delegates[currentSection] = dp
				continue
			}
			if intName, ok := strings.CutPrefix(sec, "integrations."); ok && strings.TrimSpace(intName) != "" {
				currentKind = "integration"
				currentSection = strings.TrimSpace(intName)
				ip := cfg.Integrations[currentSection]
				ip.Name = currentSection
				if ip.Zone == "" {
					ip.Zone = zone.Open
				}
				if ip.SyncMode == "" {
					ip.SyncMode = "envelope_only"
				}
				switch strings.ToLower(currentSection) {
				case "github", "gitlab", "confluence", "jira", "linear", "sentry", "alertmanager", "slack", "webhook":
					if ip.Provider == "" {
						ip.Provider = strings.ToLower(currentSection)
					}
				}
				cfg.Integrations[currentSection] = ip
				continue
			}
			if vaultName, ok := strings.CutPrefix(sec, "vaults."); ok && strings.TrimSpace(vaultName) != "" {
				currentKind = "vault"
				currentSection = strings.TrimSpace(vaultName)
				vp := cfg.Vaults[currentSection]
				vp.Name = currentSection
				if vp.Zone == "" {
					vp.Zone = zone.Secure
				}
				cfg.Vaults[currentSection] = vp
				continue
			}
			currentKind = ""
			currentSection = ""
			continue
		}
		if currentSection == "" {
			k, rawVal, ok := strings.Cut(line, "=")
			if !ok {
				return nil, fmt.Errorf("%s:%d: invalid key=value syntax", path, lineNo)
			}
			if strings.TrimSpace(k) == "deployment_tier" {
				tier, err := unquoteString(strings.TrimSpace(rawVal))
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				cfg.DeploymentTier = strings.TrimSpace(tier)
			}
			continue
		}
		k, rawVal, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("%s:%d: invalid key=value syntax", path, lineNo)
		}
		key := strings.TrimSpace(k)
		val := strings.TrimSpace(rawVal)
		if currentKind == "repo" {
			if key == "path" {
				s, err := unquoteString(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				cfg.Repos[currentSection] = s
			}
			continue
		}
		if currentKind == "delegate" {
			dp := cfg.Delegates[currentSection]
			s, err := unquoteString(val)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
			}
			switch key {
			case "binary":
				dp.Binary = strings.TrimSpace(s)
			case "model":
				dp.Model = strings.TrimSpace(s)
			case "model_family":
				dp.ModelFamily = strings.TrimSpace(s)
			}
			cfg.Delegates[currentSection] = dp
			continue
		}
		if currentKind == "vault" {
			vp := cfg.Vaults[currentSection]
			s, err := unquoteString(val)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
			}
			s = strings.TrimSpace(s)
			switch key {
			case "path":
				vp.Path = s
			case "zone":
				vp.Zone = zone.Zone(s)
			}
			cfg.Vaults[currentSection] = vp
			continue
		}
		if currentKind == "integration" {
			ip := cfg.Integrations[currentSection]
			switch key {
			case "token", "secret", "webhook_secret", "api_key", "password":
				return nil, fmt.Errorf("%s:%d: inline secret %q is forbidden in [integrations.%s]; use auth_env / webhook_secret_env instead", path, lineNo, key, currentSection)
			case "labels":
				lbls, err := parseStringOrArray(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				ip.Labels = lbls
			case "required_workflows":
				wfs, err := parseCasePreservingArray(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				ip.RequiredWorkflows = wfs
			case "allow_outbound_push":
				b, err := strconv.ParseBool(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: invalid bool for allow_outbound_push: %w", path, lineNo, err)
				}
				ip.AllowOutboundPush = b
			default:
				s, err := unquoteString(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				s = strings.TrimSpace(s)
				switch key {
				case "provider":
					ip.Provider = strings.ToLower(s)
				case "repo":
					ip.Repo = s
				case "project":
					ip.Project = s
				case "zone":
					ip.Zone = zone.Zone(s)
				case "api_base_url":
					ip.APIBaseURL = s
				case "sync_mode":
					ip.SyncMode = s
				case "auth_env":
					ip.AuthEnv = s
				case "webhook_secret_env":
					ip.WebhookSecretEnv = s
				}
			}
			cfg.Integrations[currentSection] = ip
			continue
		}
		ep := cfg.Endpoints[currentSection]
		switch key {
		case "zone":
			s, err := unquoteString(val)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
			}
			ep.Zone = zone.Zone(s)
		case "base_url":
			s, err := unquoteString(val)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
			}
			ep.BaseURL = s
		case "approved_for_secure":
			b, err := strconv.ParseBool(val)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: invalid bool for approved_for_secure: %w", path, lineNo, err)
			}
			ep.ApprovedForSecure = b
		case "auth_env":
			s, err := unquoteString(val)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
			}
			ep.AuthEnv = s
		case "fallback_model":
			s, err := unquoteString(val)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
			}
			ep.FallbackModel = s
		case "allowed_domains":
			doms, err := parseStringOrArray(val)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
			}
			ep.AllowedDomains = doms
		}
		cfg.Endpoints[currentSection] = ep
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	for name, ip := range cfg.Integrations {
		if ip.Provider == "" {
			ip.Provider = "webhook"
		}
		if ip.Provider == "github" && ip.APIBaseURL == "" {
			ip.APIBaseURL = "https://api.github.com"
		}
		if ip.Provider == "gitlab" && ip.APIBaseURL == "" {
			ip.APIBaseURL = "https://gitlab.com/api/v4"
		}
		if ip.Provider == "sentry" && ip.APIBaseURL == "" {
			ip.APIBaseURL = "https://sentry.io"
		}
		if !ip.Zone.Valid() {
			return nil, fmt.Errorf("%s: [integrations.%s]: %w (%q)", path, name, zone.ErrInvalidZone, ip.Zone)
		}
		if ip.SyncMode != "envelope_only" {
			return nil, fmt.Errorf("%s: [integrations.%s]: sync_mode must be \"envelope_only\" (got %q)", path, name, ip.SyncMode)
		}
		cfg.Integrations[name] = ip
	}
	for name, vp := range cfg.Vaults {
		if strings.TrimSpace(vp.Path) == "" {
			return nil, fmt.Errorf("%s: [vaults.%s]: path is required", path, name)
		}
		if !vp.Zone.Valid() {
			return nil, fmt.Errorf("%s: [vaults.%s]: %w (%q)", path, name, zone.ErrInvalidZone, vp.Zone)
		}
		cfg.Vaults[name] = vp
	}
	if cfg.DeploymentTier != "" {
		if _, _, err := cfg.ValidateDeploymentTier(); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	return cfg, nil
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

func parseStringOrArray(val string) ([]string, error) {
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
