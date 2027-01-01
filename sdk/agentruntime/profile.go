// Package agentruntime implements the data-only CLI profile of AgentRuntime@1.
// Profiles never supply an executable, process environment, or sandbox policy.
package agentruntime

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const Interface = "AgentRuntime@1"

var ErrInvalid = errors.New("invalid AgentRuntime@1 message")
var name = regexp.MustCompile("^[a-z][a-z0-9-]{0,62}$")
var version = regexp.MustCompile("^(0|[1-9][0-9]*)[.](0|[1-9][0-9]*)[.](0|[1-9][0-9]*)$")

//go:embed bundled
var bundles embed.FS

type profile struct {
	Interface  string   `json:"interface"`
	ID         string   `json:"id"`
	Version    string   `json:"version"`
	Runtime    string   `json:"runtime"`
	Operations []string `json:"operations"`
	Features   []string `json:"features"`
	Probe      []string `json:"probe"`
	Read       []string `json:"read"`
	Write      []string `json:"write"`
	Model      string   `json:"model"`
	Schema     string   `json:"schema"`
	Minutes    string   `json:"minutes"`
	Session    struct {
		Field      string `json:"field"`
		Event      string `json:"event"`
		EventField string `json:"event_field"`
		Prefix     string `json:"prefix"`
		Last       bool   `json:"last"`
	} `json:"session"`
	Resume struct {
		Require string   `json:"require"`
		Reject  []string `json:"reject"`
		Drop    []string `json:"drop"`
		After   string   `json:"after"`
		Insert  []string `json:"insert"`
		Append  []string `json:"append"`
	} `json:"resume"`
}

type Profile struct{ p profile }

func (p *Profile) Version() string    { return p.p.Version }
func (p *Profile) Runtime() string    { return p.p.Runtime }
func (p *Profile) Features() []string { return slices.Clone(p.p.Features) }
func (p *Profile) Probe() []string    { return slices.Clone(p.p.Probe) }

// Pin comes from the host approval store, never from the package.
type Pin struct {
	Runtime, ID, Version string
	Publisher            ed25519.PublicKey
	Digest               [32]byte
}

func (pin Pin) Verify(data, signature []byte) (*Profile, error) {
	if len(data) > 65536 || len(pin.Publisher) != ed25519.PublicKeySize || sha256.Sum256(data) != pin.Digest || !ed25519.Verify(pin.Publisher, data, signature) {
		return nil, ErrInvalid
	}
	p, err := parse(data)
	if err != nil || p.p.ID != pin.ID || p.p.Runtime != pin.Runtime || p.p.Version != pin.Version {
		return nil, ErrInvalid
	}
	return p, nil
}

// Bundled reads only build-time assets used by legacy CLI configurations.
func Bundled(runtime string) *Profile {
	if !name.MatchString(runtime) {
		return nil
	}
	data, err := bundles.ReadFile("bundled/" + runtime + "/runtime.json")
	if err != nil {
		return nil
	}
	p, err := parse(data)
	if err != nil || p.Runtime() != runtime {
		return nil
	}
	return p
}

func strict(data []byte, v any) error {
	if len(data) > 1<<20 || !utf8.Valid(data) {
		return ErrInvalid
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(v) != nil || dec.Decode(new(any)) != io.EOF {
		return ErrInvalid
	}
	// Reject case aliases and duplicate keys even for nested event data.
	dec = json.NewDecoder(bytes.NewReader(data))
	var walk func(int) bool
	walk = func(depth int) bool {
		if depth > 16 {
			return false
		}
		tok, err := dec.Token()
		if err != nil || tok == nil {
			return false
		}
		if tok != json.Delim('{') && tok != json.Delim('[') {
			return true
		}
		seen := map[string]bool{}
		for dec.More() {
			if tok == json.Delim('{') {
				k, err := dec.Token()
				key, ok := k.(string)
				if err != nil || !ok || seen[key] || key != strings.ToLower(key) {
					return false
				}
				seen[key] = true
			}
			if !walk(depth + 1) {
				return false
			}
		}
		_, err = dec.Token()
		return err == nil
	}
	if !walk(0) {
		return ErrInvalid
	}
	return nil
}
func parse(data []byte) (*Profile, error) {
	var p profile
	if strict(data, &p) != nil || p.Interface != Interface || !name.MatchString(p.ID) || !name.MatchString(p.Runtime) || !version.MatchString(p.Version) || len(p.Read) == 0 || len(p.Write) == 0 || len(p.Probe) == 0 {
		return nil, ErrInvalid
	}
	ops := []string{"probe", "consult", "execute", "verify", "interrupt"}
	if len(p.Operations) != len(ops) {
		return nil, ErrInvalid
	}
	for _, op := range ops {
		if !slices.Contains(p.Operations, op) {
			return nil, ErrInvalid
		}
	}
	if len(p.Probe) > 2 {
		return nil, ErrInvalid
	}
	if len(p.Features) > 1 || len(p.Features) == 1 && p.Features[0] != "resume" {
		return nil, ErrInvalid
	}
	for _, a := range p.Probe {
		if a != "-version" && a != "--version" {
			return nil, ErrInvalid
		}
	}
	// A signature alone does not authorize arbitrary CLI switches. The host
	// accepts a bounded vocabulary and only host-injected argument values.
	allowed := []string{"exec", "--json", "-C", "{cwd}", "--sandbox", "read-only", "--ephemeral", "run", "--standalone", "--archived", "--agent", "build", "--format", "json", "-p", "-", "-output", "-profile", "safe", "-permission", "deny"}
	for _, a := range p.Read {
		if !slices.Contains(allowed, a) {
			return nil, ErrInvalid
		}
	}
	allowed = append(allowed, "-c", `approval_policy="never"`, "workspace-write", "--auto", "-daemon", "-client-owned", "standard")
	for i, a := range p.Write {
		if !slices.Contains(allowed, a) || a == "-c" && (i+1 >= len(p.Write) || p.Write[i+1] != `approval_policy="never"`) {
			return nil, ErrInvalid
		}
	}
	if !slices.Contains([]string{"", "--model", "-model"}, p.Model) || p.Schema != "" && p.Schema != "--output-schema" || p.Minutes != "" && p.Minutes != "-time-budget" {
		return nil, ErrInvalid
	}
	for _, a := range p.Resume.Drop {
		if !slices.Contains([]string{"--archived", "--ephemeral", "-"}, a) {
			return nil, ErrInvalid
		}
	}
	for _, a := range slices.Concat(p.Resume.Insert, p.Resume.Append) {
		if !slices.Contains([]string{"--session", "-session", "resume", "{id}", "-"}, a) {
			return nil, ErrInvalid
		}
	}
	if len(p.Features) > 0 && p.Session.Field == "" {
		return nil, ErrInvalid
	}
	if len(p.Features) > 0 && !slices.Contains(p.Resume.Insert, "{id}") && !slices.Contains(p.Resume.Append, "{id}") {
		return nil, ErrInvalid
	}
	return &Profile{p}, nil
}

// Args expands host values as separate arguments. No shell or string interpolation.
func (p *Profile) Args(write bool, cwd, schema, model string, minutes int) []string {
	if p == nil {
		return nil
	}
	a := p.p.Read
	if write {
		a = p.p.Write
	}
	out := slices.Clone(a)
	for i, s := range out {
		if s == "{cwd}" {
			out[i] = cwd
		}
	}
	if model != "" && p.p.Model != "" {
		out = append(out, p.p.Model, model)
	}
	if !write && schema != "" && p.p.Schema != "" {
		out = append(out, p.p.Schema, schema)
	}
	if write && minutes > 0 && p.p.Minutes != "" {
		out = append(out, p.p.Minutes, fmt.Sprintf("%dm", minutes))
	}
	return out
}
func (p *Profile) Resume(argv []string, id string) ([]string, bool) {
	if p == nil || !slices.Contains(p.p.Features, "resume") || id == "" || strings.HasPrefix(id, "-") {
		return argv, false
	}
	r := p.p.Resume
	if r.Require != "" && (len(argv) == 0 || argv[0] != r.Require) {
		return argv, false
	}
	for _, a := range argv {
		if slices.Contains(r.Reject, a) {
			return argv, false
		}
	}
	out := make([]string, 0, len(argv)+3)
	add := func(args []string) {
		for _, a := range args {
			if a == "{id}" {
				a = id
			}
			out = append(out, a)
		}
	}
	idx := 0
	if len(argv) > 0 && r.After != "" && argv[0] == r.After {
		idx = 1
	}
	for i, a := range argv {
		if i == idx {
			add(r.Insert)
		}
		if !slices.Contains(r.Drop, a) {
			out = append(out, a)
		}
	}
	if len(argv) == idx {
		add(r.Insert)
	}
	add(r.Append)
	return out, true
}
