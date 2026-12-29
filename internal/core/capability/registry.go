// Package capability defines host-independent feature declarations. Registration
// describes a provider, never a grant or a configured resource.
package capability

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"
)

const ContractVersion = 1
const (
	Initial   = "initial"
	Workspace = "workspace"
	Join      = "join_cluster"
)

var (
	ErrInvalid   = errors.New("invalid_descriptor")
	ErrVersion   = errors.New("unsupported_contract")
	ErrDuplicate = errors.New("duplicate_id")
	identifier   = regexp.MustCompile(`^[a-z][a-z0-9_-]*(\.[a-z][a-z0-9_-]*)*$`)
	version      = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
	key          = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]*(\.[a-zA-Z][a-zA-Z0-9_-]*)+$`)
)

func ValidMode(m string) bool { return m == Initial || m == Workspace || m == Join }

type Ref struct {
	Capability string `json:"capability"`
	Version    string `json:"version"`
}

type Conditional struct {
	Field    string `json:"field"`
	Equals   string `json:"equals"`
	Requires []Ref  `json:"requires"`
}

type Schema struct {
	Type string `json:"type"`
}
type I18n struct {
	Title    string `json:"title_key"`
	Summary  string `json:"summary_key"`
	On       string `json:"on_key"`
	Off      string `json:"off_key"`
	Short    string `json:"short_key"`
	What     string `json:"what_key"`
	Define   string `json:"define_key"`
	Workflow string `json:"workflow_key"`
}

type Descriptor struct {
	Policy              Policy        `json:"-"`
	ResourceOnly        bool          `json:"-"`
	ID                  string        `json:"id"`
	Version             string        `json:"version"`
	ContractVersion     int           `json:"contract_version"`
	Provides            []Ref         `json:"provides"`
	Requires            []Ref         `json:"requires"`
	Optional            []Ref         `json:"optional"`
	ConditionalRequires []Conditional `json:"conditional_requires"`
	Conflicts           []Ref         `json:"conflicts"`
	DependsOn           []string      `json:"depends_on"`
	Permissions         []string      `json:"permissions"`
	Modes               []string      `json:"modes"`
	ConfigSchema        Schema        `json:"config_schema"`
	I18n                I18n          `json:"i18n"`
	Group               string        `json:"group"`
	Order               int           `json:"order"`
	StepID              string        `json:"step_id"`
	LaterPath           string        `json:"later_path"`
	ExtensionPoints     []string      `json:"extension_points"`
	UIExtensionIDs      []string      `json:"ui_extension_ids"`
}

func validIDs(ids []string) bool {
	seen := map[string]bool{}
	for _, id := range ids {
		if !identifier.MatchString(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func validRefs(refs []Ref, exact bool) bool {
	ids := make([]string, 0, len(refs))
	for _, ref := range refs {
		v := ref.Version
		if !exact {
			v = strings.TrimPrefix(v, "^")
		}
		if !version.MatchString(v) {
			return false
		}
		ids = append(ids, ref.Capability)
	}
	return validIDs(ids)
}

func (d Descriptor) Validate() error {
	if d.ContractVersion != ContractVersion {
		return ErrVersion
	}
	if !identifier.MatchString(d.ID) || !version.MatchString(d.Version) || len(d.Modes) == 0 || d.Order < 0 ||
		d.ConfigSchema.Type != "object" || !identifier.MatchString(d.StepID) || !identifier.MatchString(d.Group) ||
		len(d.Provides) == 0 || !validRefs(d.Provides, true) || !validRefs(d.Requires, false) || !validRefs(d.Optional, false) || !validRefs(d.Conflicts, false) {
		return ErrInvalid
	}
	for _, ids := range [][]string{d.Modes, d.DependsOn, d.Permissions, d.UIExtensionIDs, d.ExtensionPoints} {
		if !validIDs(ids) {
			return ErrInvalid
		}
	}
	if slices.Contains(d.DependsOn, d.ID) || len(d.ExtensionPoints) == 0 {
		return ErrInvalid
	}
	for _, point := range d.ExtensionPoints {
		switch point {
		case "menu", "route", "settings", "dashboard_widget", "onboarding":
		default:
			return ErrInvalid
		}
	}
	switch d.LaterPath {
	case "/settings", "/companions", "/releases/stages":
	default:
		return ErrInvalid
	}
	for _, m := range d.Modes {
		if !ValidMode(m) {
			return ErrInvalid
		}
	}
	for _, k := range []string{d.I18n.Title, d.I18n.Summary, d.I18n.On, d.I18n.Off, d.I18n.Short, d.I18n.What, d.I18n.Define, d.I18n.Workflow} {
		if !key.MatchString(k) {
			return ErrInvalid
		}
	}
	for _, c := range d.ConditionalRequires {
		if !identifier.MatchString(c.Field) || !identifier.MatchString(c.Equals) || len(c.Requires) == 0 || !validRefs(c.Requires, false) {
			return ErrInvalid
		}
	}
	return nil
}

// Copy nested arrays on both boundaries and emit [] even for absent lists.
func copyList[T any](v []T) []T { return append([]T{}, v...) }

func (d Descriptor) clone() Descriptor {
	d.Provides = copyList(d.Provides)
	d.Requires = copyList(d.Requires)
	d.Optional = copyList(d.Optional)
	d.Conflicts = copyList(d.Conflicts)
	d.ConditionalRequires = copyList(d.ConditionalRequires)
	for i, c := range d.ConditionalRequires {
		d.ConditionalRequires[i].Requires = copyList(c.Requires)
	}
	d.DependsOn = copyList(d.DependsOn)
	d.Permissions = copyList(d.Permissions)
	d.Modes = copyList(d.Modes)
	d.ExtensionPoints = copyList(d.ExtensionPoints)
	d.UIExtensionIDs = copyList(d.UIExtensionIDs)
	return d
}

// Registry is assembled by the host. Its zero value is ready for use.
type Registry struct {
	mu          sync.RWMutex
	entries     []Descriptor
	generations map[string]uint64
}

func (r *Registry) Register(d Descriptor) error {
	if err := d.Validate(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.entries {
		if p.ID == d.ID || p.StepID == d.StepID {
			return ErrDuplicate
		}
	}
	if r.generations == nil {
		r.generations = map[string]uint64{}
	}
	r.generations[d.ID]++
	r.entries = append(r.entries, d.clone())
	slices.SortStableFunc(r.entries, func(a, b Descriptor) int { return a.Order - b.Order })
	return nil
}

func (r *Registry) Unregister(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, d := range r.entries {
		if d.ID == id {
			r.entries = slices.Delete(r.entries, i, i+1)
			return true
		}
	}
	return false
}

func (r *Registry) Catalog(mode string, grants map[string]bool) []Descriptor {
	out := []Descriptor{}
	if r == nil {
		return out
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, d := range r.entries {
		if !slices.Contains(d.Modes, mode) {
			continue
		}
		if slices.ContainsFunc(d.Permissions, func(p string) bool { return !grants[p] }) {
			continue
		}
		out = append(out, d.clone())
	}
	return out
}

// WithRegistrations keeps removal and replacement out of the host commit
// window. The callback receives detached descriptors and must not reenter r.
func (r *Registry) WithRegistrations(mode string, fn func([]Descriptor, map[string]uint64)) {
	if r == nil {
		fn(nil, nil)
		return
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var list []Descriptor
	epochs := map[string]uint64{}
	for _, d := range r.entries {
		if slices.Contains(d.Modes, mode) {
			list = append(list, d.clone())
			epochs[d.ID] = r.generations[d.ID]
		}
	}
	fn(list, epochs)
}
