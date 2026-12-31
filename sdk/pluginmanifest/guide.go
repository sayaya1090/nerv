package pluginmanifest

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	GuideContractVersion = 1
	MaxGuide             = 64 << 10
	MaxGuideActions      = 50
	MaxGuideFields       = 20
	MaxGuideTutorials    = 10
	MaxGuideSteps        = 20
)

var (
	ErrGuide          = errors.New("invalid_guide")
	guideActionSuffix = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,63}$`)
	guideFieldName    = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9._-]{0,63}$`)
	guideTutorialID   = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,63}$`)
	sensitiveKeywords = []string{
		"password", "passwd", "secret", "token", "apikey", "api_key", "api-key",
		"credential", "private_key", "private-key", "cookie", "authorization", "bearer",
	}
)

// GuideDeclaration is the optional plugin-owned guide contract packaged as guide.json
// when a plugin declares the "ui.guide" extension alongside "ui.iframe".
type GuideDeclaration struct {
	ContractVersion int                        `json:"contract_version"`
	PluginID        string                     `json:"plugin_id"`
	PluginVersion   string                     `json:"plugin_version"`
	Actions         map[string]GuideActionSpec `json:"actions"`
	Tutorials       []GuideTutorial            `json:"tutorials,omitempty"`
}

// GuideActionSpec describes a single plugin-owned UI guide action.
// Plugins own target resolution inside their isolated frame; no DOM/CSS selectors are declared to core.
type GuideActionSpec struct {
	Ko            string   `json:"ko"`
	En            string   `json:"en"`
	DescriptionKo string   `json:"description_ko,omitempty"`
	DescriptionEn string   `json:"description_en,omitempty"`
	Supports      []string `json:"supports"`
	Fields        []string `json:"fields,omitempty"`
}

// GuideTutorial is an optional multi-step walkthrough owned by the plugin.
type GuideTutorial struct {
	ID      string              `json:"id"`
	TitleKo string              `json:"title_ko"`
	TitleEn string              `json:"title_en"`
	Steps   []GuideTutorialStep `json:"steps"`
}

// GuideTutorialStep is a single step in a plugin-owned tutorial.
type GuideTutorialStep struct {
	ActionID  string            `json:"action_id"`
	Type      string            `json:"type"`
	Style     string            `json:"style,omitempty"`
	MessageKo string            `json:"message_ko"`
	MessageEn string            `json:"message_en"`
	Fields    map[string]string `json:"fields,omitempty"`
}

// IsSensitiveGuideField reports whether a field identifier looks like a secret/credential input.
func IsSensitiveGuideField(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" {
		return true
	}
	for _, kw := range sensitiveKeywords {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

// ParseGuide validates a plugin's guide.json payload against its verified manifest.
func ParseGuide(m Manifest, raw []byte) (GuideDeclaration, error) {
	if len(raw) == 0 || len(raw) > MaxGuide || !utf8.Valid(raw) {
		return GuideDeclaration{}, ErrGuide
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var g GuideDeclaration
	if err := dec.Decode(&g); err != nil {
		return GuideDeclaration{}, ErrGuide
	}
	if _, err := dec.Token(); err != io.EOF {
		return GuideDeclaration{}, ErrGuide
	}
	if g.ContractVersion != GuideContractVersion || g.PluginID != m.ID || g.PluginVersion != m.Version {
		return GuideDeclaration{}, ErrGuide
	}
	if len(g.Actions) == 0 || len(g.Actions) > MaxGuideActions {
		return GuideDeclaration{}, ErrGuide
	}
	prefix := m.ID + "."
	allowedSupports := []string{"highlight", "attention", "scroll", "fill"}
	for actionID, spec := range g.Actions {
		if !strings.HasPrefix(actionID, prefix) {
			return GuideDeclaration{}, ErrGuide
		}
		suffix := strings.TrimPrefix(actionID, prefix)
		if !guideActionSuffix.MatchString(suffix) {
			return GuideDeclaration{}, ErrGuide
		}
		if strings.TrimSpace(spec.Ko) == "" || len(spec.Ko) > 160 ||
			strings.TrimSpace(spec.En) == "" || len(spec.En) > 160 ||
			len(spec.DescriptionKo) > 512 || len(spec.DescriptionEn) > 512 {
			return GuideDeclaration{}, ErrGuide
		}
		if len(spec.Supports) == 0 || !subset(spec.Supports, allowedSupports) {
			return GuideDeclaration{}, ErrGuide
		}
		if len(spec.Fields) > MaxGuideFields {
			return GuideDeclaration{}, ErrGuide
		}
		if len(spec.Fields) > 0 && !slices.Contains(spec.Supports, "fill") {
			return GuideDeclaration{}, ErrGuide
		}
		seenFields := make(map[string]struct{}, len(spec.Fields))
		for _, f := range spec.Fields {
			if !guideFieldName.MatchString(f) || IsSensitiveGuideField(f) {
				return GuideDeclaration{}, ErrGuide
			}
			if _, dup := seenFields[f]; dup {
				return GuideDeclaration{}, ErrGuide
			}
			seenFields[f] = struct{}{}
		}
	}
	if len(g.Tutorials) > MaxGuideTutorials {
		return GuideDeclaration{}, ErrGuide
	}
	seenTutorials := make(map[string]struct{}, len(g.Tutorials))
	for _, tut := range g.Tutorials {
		if !guideTutorialID.MatchString(tut.ID) ||
			strings.TrimSpace(tut.TitleKo) == "" || len(tut.TitleKo) > 160 ||
			strings.TrimSpace(tut.TitleEn) == "" || len(tut.TitleEn) > 160 ||
			len(tut.Steps) == 0 || len(tut.Steps) > MaxGuideSteps {
			return GuideDeclaration{}, ErrGuide
		}
		if _, dup := seenTutorials[tut.ID]; dup {
			return GuideDeclaration{}, ErrGuide
		}
		seenTutorials[tut.ID] = struct{}{}
		for _, st := range tut.Steps {
			act, ok := g.Actions[st.ActionID]
			if !ok || !slices.Contains(act.Supports, st.Type) {
				return GuideDeclaration{}, ErrGuide
			}
			if strings.TrimSpace(st.MessageKo) == "" || len(st.MessageKo) > 512 ||
				strings.TrimSpace(st.MessageEn) == "" || len(st.MessageEn) > 512 {
				return GuideDeclaration{}, ErrGuide
			}
			if st.Style != "" && st.Style != "coachmark" && st.Style != "spotlight" && st.Style != "pulse" {
				return GuideDeclaration{}, ErrGuide
			}
			if len(st.Fields) > 0 {
				if st.Type != "fill" || len(st.Fields) > MaxGuideFields {
					return GuideDeclaration{}, ErrGuide
				}
				for fk, fv := range st.Fields {
					if !guideFieldName.MatchString(fk) || IsSensitiveGuideField(fk) || len(fv) > 2048 {
						return GuideDeclaration{}, ErrGuide
					}
					if len(act.Fields) > 0 && !slices.Contains(act.Fields, fk) {
						return GuideDeclaration{}, ErrGuide
					}
				}
			}
		}
	}
	return g, nil
}
