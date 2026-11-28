package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

var ErrEndpointNotConfigured = errors.New("endpoint profile is not defined in nerv.toml")

// Config holds operator-authorized endpoint profiles loaded from nerv.toml.
type Config struct {
	Endpoints map[string]zone.EndpointProfile
}

// Load parses a minimal TOML configuration defining [endpoints.<name>] sections.
// Operator security policy (approved_for_secure) comes strictly from nerv.toml, never CLI flags.
func Load(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	cfg := &Config{Endpoints: make(map[string]zone.EndpointProfile)}
	var currentSection string

	sc := bufio.NewScanner(f)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		if idx := strings.IndexByte(line, '#'); idx >= 0 {
			line = strings.TrimSpace(line[:idx])
		}
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			sec := strings.TrimSpace(line[1 : len(line)-1])
			if name, ok := strings.CutPrefix(sec, "endpoints."); ok && strings.TrimSpace(name) != "" {
				currentSection = strings.TrimSpace(name)
				ep := cfg.Endpoints[currentSection]
				ep.Name = currentSection
				cfg.Endpoints[currentSection] = ep
				continue
			}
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

func unquoteString(s string) (string, error) {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return strconv.Unquote(s)
	}
	return "", fmt.Errorf("expected quoted string, got %q", s)
}
