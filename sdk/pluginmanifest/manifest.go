// Package pluginmanifest validates external plugin declarations without loading code.
package pluginmanifest

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	MaxManifest          = 16 << 10
	MaxArtifact          = 16 << 20
	SDKVersion           = "1.0.0"
	UIModeNone           = "none"
	UIModeHostData       = "host_data"
	UIModeDesignSystem   = "design_system"
	UIModeIsolatedIframe = "isolated_iframe"
)

var (
	ErrInvalid                = errors.New("invalid_manifest")
	ErrUnsupportedCombination = errors.New("unsupported_ui_combination")
	ErrVersion                = errors.New("incompatible_version")
	ErrSource                 = errors.New("source_untrusted")
	ErrSignature              = errors.New("signature_invalid")
	ErrIntegrity              = errors.New("integrity_mismatch")
	identifier                = regexp.MustCompile("^[a-z][a-z0-9]*(-[a-z0-9]+)*$")
	version                   = regexp.MustCompile("^(0|[1-9][0-9]{0,8})[.](0|[1-9][0-9]{0,8})[.](0|[1-9][0-9]{0,8})$")
	digest                    = regexp.MustCompile("^[0-9a-f]{64}$")
)

// Manifest is a request. It carries neither grants nor host-chosen paths.
type Manifest struct {
	Services     *Services `json:"services,omitempty"`
	Contract     int       `json:"contract_version"`
	SDK          string    `json:"sdk_version"`
	Kind         string    `json:"kind"`
	ID           string    `json:"id"`
	Version      string    `json:"version"`
	Source       string    `json:"source"`
	KeyID        string    `json:"key_id"`
	SHA256       string    `json:"artifact_sha256"`
	Installation string    `json:"installation"`
	Runtime      string    `json:"runtime"`
	UIMode       string    `json:"ui_mode,omitempty"`
	Extensions   []string  `json:"extensions"`
	Permissions  []string  `json:"permissions"`
	DataVersion  int       `json:"data_version"`
}

// Parse performs structural checks only. Reject duplicates and case aliases
// instead of letting encoding/json merge two declarations of the same field.
func Parse(raw []byte) (Manifest, error) {
	var m Manifest
	if len(raw) > MaxManifest || !utf8.Valid(raw) {
		return Manifest{}, ErrInvalid
	}
	var services json.RawMessage
	fields := map[string]any{
		"services":         &services,
		"contract_version": &m.Contract, "sdk_version": &m.SDK, "kind": &m.Kind,
		"id": &m.ID, "version": &m.Version, "source": &m.Source, "key_id": &m.KeyID,
		"artifact_sha256": &m.SHA256, "installation": &m.Installation, "runtime": &m.Runtime,
		"extensions": &m.Extensions, "permissions": &m.Permissions, "data_version": &m.DataVersion,
	}
	optionalFields := map[string]any{
		"ui_mode": &m.UIMode,
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return Manifest{}, ErrInvalid
	}
	for d.More() {
		tok, err := d.Token()
		key, ok := tok.(string)
		if err != nil || !ok {
			return Manifest{}, ErrInvalid
		}
		if dst := fields[key]; dst != nil {
			if d.Decode(dst) != nil {
				return Manifest{}, ErrInvalid
			}
			delete(fields, key)
		} else if dst := optionalFields[key]; dst != nil {
			if d.Decode(dst) != nil {
				return Manifest{}, ErrInvalid
			}
			delete(optionalFields, key)
		} else {
			return Manifest{}, ErrInvalid
		}
	}
	delete(fields, "services")
	if services != nil {
		var err error
		m.Services, err = parseServices(services)
		if err != nil || m.Installation != "workspace" || len(m.Permissions) != 1 || slices.Contains(m.Extensions, "api.command") {
			return Manifest{}, ErrInvalid
		}
	}
	if tok, err := d.Token(); err != nil || tok != json.Delim('}') || len(fields) != 0 {
		return Manifest{}, ErrInvalid
	}
	if _, err := d.Token(); err != io.EOF {
		return Manifest{}, ErrInvalid
	}
	if m.Contract != 1 || m.SDK != SDKVersion || !version.MatchString(m.Version) {
		return Manifest{}, ErrVersion
	}
	if m.Kind != "external" || len(m.ID) <= 4 || len(m.ID) > 63 || m.ID[:4] != "ext-" ||
		!identifier.MatchString(m.ID) || !identifier.MatchString(m.Source) || len(m.Source) > 63 ||
		!identifier.MatchString(m.KeyID) || len(m.KeyID) > 63 || !digest.MatchString(m.SHA256) ||
		(m.Installation != "workspace" && m.Installation != "node") || m.Runtime != "wasm" ||
		m.DataVersion < 1 || m.DataVersion > 2147483647 {
		return Manifest{}, ErrInvalid
	}
	if err := ValidateUIMode(m); err != nil {
		return Manifest{}, err
	}
	if !validAccess(m) {
		return Manifest{}, ErrInvalid
	}
	return m, nil
}

// CouplingRead is a read-only projection, never an implicit grant by package name.
const CouplingRead = "org.coupling.read"
const AnalysisRead = "org.analysis.read"

// UIModeOf derives the effective UI rendering mode for a validated manifest.
// Legacy manifests omitting ui_mode remain fully compatible.
func UIModeOf(m Manifest) string {
	hasHostData := slices.Contains(m.Extensions, "ui.host_data")
	hasIframe := slices.Contains(m.Extensions, "ui.iframe")
	hasDS := slices.Contains(m.Extensions, "ui.design_system")
	if hasHostData {
		return UIModeHostData
	}
	if hasIframe && hasDS {
		return UIModeDesignSystem
	}
	if hasIframe {
		return UIModeIsolatedIframe
	}
	return UIModeNone
}

// ValidateUIMode checks whether ui_mode and UI extensions form a supported
// combination before activation, returning an actionable error reason.
func ValidateUIMode(m Manifest) error {
	hasHostData := slices.Contains(m.Extensions, "ui.host_data")
	hasIframe := slices.Contains(m.Extensions, "ui.iframe")
	hasDS := slices.Contains(m.Extensions, "ui.design_system")
	hasGuide := slices.Contains(m.Extensions, "ui.guide")

	if hasHostData && (hasIframe || hasDS) {
		return errors.Join(ErrUnsupportedCombination, errors.New("ui.host_data cannot be combined with ui.iframe or ui.design_system"))
	}
	if hasDS && !hasIframe {
		return errors.Join(ErrUnsupportedCombination, errors.New("ui.design_system requires ui.iframe"))
	}
	if hasGuide && !hasIframe && !hasHostData {
		if m.UIMode == "" {
			return ErrInvalid
		}
		return errors.Join(ErrUnsupportedCombination, errors.New("ui.guide requires ui.iframe or ui.host_data"))
	}
	if m.UIMode == "" {
		return nil
	}
	switch m.UIMode {
	case UIModeNone:
		if hasHostData || hasIframe || hasDS || hasGuide {
			return errors.Join(ErrUnsupportedCombination, errors.New("ui_mode=none cannot declare UI extensions"))
		}
	case UIModeHostData:
		if !hasHostData || hasIframe || hasDS {
			return errors.Join(ErrUnsupportedCombination, errors.New("ui_mode=host_data requires ui.host_data without ui.iframe"))
		}
	case UIModeDesignSystem:
		if !hasIframe || !hasDS || hasHostData {
			return errors.Join(ErrUnsupportedCombination, errors.New("ui_mode=design_system requires both ui.iframe and ui.design_system"))
		}
	case UIModeIsolatedIframe:
		if !hasIframe || hasDS || hasHostData {
			return errors.Join(ErrUnsupportedCombination, errors.New("ui_mode=isolated_iframe requires ui.iframe without ui.design_system or ui.host_data"))
		}
	default:
		return errors.Join(ErrUnsupportedCombination, errors.New("unknown ui_mode: "+m.UIMode))
	}
	return nil
}

// SourceConfigurationRead is limited to the source provider selected by the host.
const SourceConfigurationRead = "source.configuration.read"

func (p Pin) SourceProvider() string {
	provider, ok := strings.CutPrefix(p.Projection, SourceConfigurationRead+":")
	if !ok || len(provider) > 63 || !identifier.MatchString(provider) {
		return ""
	}
	return provider
}

func validAccess(m Manifest) bool {
	// A read projection is mandatory. No ambient permissions or implied writes.
	if !slices.Contains(m.Extensions, "api.read") || !slices.Contains(m.Permissions, "workspace.read") {
		return false
	}
	allowed := []string{"api.read", "ui.iframe", "ui.host_data", "ui.design_system", "ui.guide", "api.command"}
	permissions := []string{"workspace.read", "case.read", "plugin.data.write"}
	if slices.Contains(m.Permissions, CouplingRead) || slices.Contains(m.Permissions, AnalysisRead) || slices.Contains(m.Permissions, SourceConfigurationRead) {
		return m.Installation == "workspace" && m.DataVersion == 1 && len(m.Permissions) == 2 &&
			subset(m.Extensions, []string{"api.read", "ui.iframe", "ui.design_system", "ui.host_data", "ui.guide"})
	}
	return subset(m.Extensions, allowed) && subset(m.Permissions, permissions) &&
		slices.Contains(m.Extensions, "api.command") == slices.Contains(m.Permissions, "plugin.data.write")
}

func subset(values, allowed []string) bool {
	for i, v := range values {
		if !slices.Contains(allowed, v) || slices.Contains(values[:i], v) {
			return false
		}
	}
	return true
}

// Pin must come from the host's current trusted registry configuration,
// independently of the files being verified.
type Pin struct {
	Source, ID, KeyID string
	PublicKey         ed25519.PublicKey
	Projection        string // Optional privileged projection selected by the host, outside the signed bundle.
}

// Verify binds a detached signature over the original manifest bytes to the
// requested release and artifact. Success does not authorize installation.
func Verify(raw, signature []byte, artifact io.Reader, pin Pin, wantVersion string) (Manifest, error) {
	m, err := Parse(raw)
	if err != nil {
		return Manifest{}, err
	}
	if m.Source != pin.Source || m.ID != pin.ID || m.KeyID != pin.KeyID || len(pin.PublicKey) != ed25519.PublicKeySize {
		return Manifest{}, ErrSource
	}
	if !ed25519.Verify(pin.PublicKey, raw, signature) {
		return Manifest{}, ErrSignature
	}
	source := pin.SourceProvider() != ""
	if (pin.Projection != "" && pin.Projection != CouplingRead && pin.Projection != AnalysisRead && !source) ||
		slices.Contains(m.Permissions, AnalysisRead) != (pin.Projection == AnalysisRead) ||
		slices.Contains(m.Permissions, SourceConfigurationRead) != source ||
		slices.Contains(m.Permissions, CouplingRead) != (pin.Projection == CouplingRead) {
		return Manifest{}, ErrSource
	}
	if m.Version != wantVersion {
		return Manifest{}, ErrVersion
	}
	h := sha256.New()
	if artifact == nil {
		return Manifest{}, ErrIntegrity
	}
	n, err := io.Copy(h, io.LimitReader(artifact, MaxArtifact+1))
	if err != nil || n == 0 || n > MaxArtifact || hex.EncodeToString(h.Sum(nil)) != m.SHA256 {
		return Manifest{}, ErrIntegrity
	}
	return m, nil
}
