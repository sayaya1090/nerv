package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

var ErrEndpointNotConfigured = errors.New("endpoint profile is not defined in nerv.toml")

// Config holds operator-authorized endpoint profiles and repository roots loaded from nerv.toml.
type Config struct {
	Endpoints map[string]zone.EndpointProfile
	Repos     map[string]string
}

// Load parses a minimal TOML configuration defining [endpoints.<name>] and [repos.<id>] sections,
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
			currentKind = ""
			currentSection = ""
			continue
		}
		if currentSection == "" {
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
			s, err := unquoteString(val)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
			}
			var doms []string
			for _, part := range strings.Split(s, ",") {
				if clean := strings.ToLower(strings.TrimSpace(part)); clean != "" {
					doms = append(doms, clean)
				}
			}
			ep.AllowedDomains = doms
		}
		cfg.Endpoints[currentSection] = ep
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return cfg, nil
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
