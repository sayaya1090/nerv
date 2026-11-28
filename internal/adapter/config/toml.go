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

// Config holds operator-authorized deployment tier, endpoint profiles, repository roots, and delegate overrides loaded from nerv.toml.
type Config struct {
	DeploymentTier string
	Endpoints      map[string]zone.EndpointProfile
	Repos          map[string]string
	Delegates      map[string]DelegateProfile
}

// Load parses a minimal TOML configuration defining [endpoints.<name>], [repos.<id>], and [delegates.<name>] sections,
// preserving '#' characters inside quoted string values.
func Load(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	cfg := &Config{
		Endpoints: make(map[string]zone.EndpointProfile),
		Repos:     make(map[string]string),
		Delegates: make(map[string]DelegateProfile),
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
		switch {
		case hasOpen:
			tier = TierHybridZones
		case allPrivateOrLoopback:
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
	case TierVPCPrivate:
		for _, ep := range c.AllEndpoints() {
			if ep.Zone == zone.Open {
				violations = append(violations, fmt.Sprintf("endpoint %q uses open zone under vpc-private tier", ep.Name))
			}
			if !ep.ApprovedForSecure {
				violations = append(violations, fmt.Sprintf("endpoint %q must set approved_for_secure = true under vpc-private tier", ep.Name))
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
