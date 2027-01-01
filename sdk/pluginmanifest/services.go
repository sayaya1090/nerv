package pluginmanifest

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
)

// Services requests no ambient host access. All fields are signed.
type Services struct {
	Version   int           `json:"version"`
	Transport string        `json:"transport"`
	Provides  []Offer       `json:"provides,omitempty"`
	Requires  []Requirement `json:"requires,omitempty"`
	Publish   []string      `json:"publish,omitempty"`
	Subscribe []string      `json:"subscribe,omitempty"`
	UI        string        `json:"ui,omitempty"`
	Storage   string        `json:"storage,omitempty"`
}
type Offer struct {
	Name       string   `json:"name"`
	Major      int      `json:"major"`
	Operations []string `json:"operations"`
}
type Requirement struct {
	Name       string   `json:"name"`
	Min        int      `json:"min"`
	Max        int      `json:"max"`
	Optional   bool     `json:"optional,omitempty"`
	Operations []string `json:"operations"`
}

var serviceName = regexp.MustCompile("^[A-Z][A-Za-z0-9]{0,62}$")
var operationName = regexp.MustCompile("^[a-z][a-z0-9.]{0,62}$")

func namesOK(xs []string) bool {
	for i, x := range xs {
		if !operationName.MatchString(x) || slices.Contains(xs[:i], x) {
			return false
		}
	}
	return true
}
func (s *Services) valid() bool {
	if s == nil || s.Version != 1 || s.Transport == "" || !namesOK(s.Publish) || !namesOK(s.Subscribe) {
		return false
	}
	seen := map[string]bool{}
	check := func(name string, min, max int, ops []string) bool {
		if !serviceName.MatchString(name) || seen[name] || min < 1 || max < min || max > 65535 || len(ops) == 0 || !namesOK(ops) {
			return false
		}
		seen[name] = true
		return true
	}
	for _, o := range s.Provides {
		if !check(o.Name, o.Major, o.Major, o.Operations) {
			return false
		}
	}
	for _, d := range s.Requires {
		if !check(d.Name, d.Min, d.Max, d.Operations) {
			return false
		}
	}
	return len(seen)+len(s.Publish)+len(s.Subscribe) > 0
}

// Reject duplicate and case-aliased fields in nested declarations.
func parseServices(raw []byte) (*Services, error) {
	var s Services
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&s) != nil || !s.valid() {
		return nil, ErrInvalid
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	var walk func() bool
	walk = func() bool {
		t, err := d.Token()
		if err != nil || t == nil {
			return false
		}
		if t != json.Delim('{') && t != json.Delim('[') {
			return true
		}
		seen := map[string]bool{}
		for d.More() {
			if t == json.Delim('{') {
				k, err := d.Token()
				key, ok := k.(string)
				if err != nil || !ok || seen[key] || !identifier.MatchString(key) {
					return false
				}
				seen[key] = true
			}
			if !walk() {
				return false
			}
		}
		_, err = d.Token()
		return err == nil
	}
	if !walk() {
		return nil, ErrInvalid
	}
	return &s, nil
}
