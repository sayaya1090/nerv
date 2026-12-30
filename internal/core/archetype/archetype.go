package archetype

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

// ID identifies an execution-boundary template in the catalog (or a legacy historical archetype in existing ledgers).
type ID string

// Primary execution-boundary templates (Option B: operator selects execution boundary + required capabilities).
const (
	CodeReadWrite    ID = "code-readwrite"
	CodeReadOnly     ID = "code-readonly"
	ExternalResearch ID = "external-research"
)

// Legacy historical IDs retained strictly for ledger replay and backward compatibility.
const (
	MultimodalWorkspace ID = "multimodal-workspace"
	ExternalOutreach    ID = "external-outreach"
	ImageGenerator      ID = "image-generator"
	VisualReview        ID = "visual-review"
	ExternalPublish     ID = "external-publish"
	BackendDev          ID = "backend-dev"
	FrontendDev         ID = "frontend-dev"
	Architect           ID = "architect"
	SREOps              ID = "sre-ops"
	QARelease           ID = "qa-release"
	ProductDesigner     ID = "product-designer"
	MarketResearcher    ID = "market-researcher"
	GrowthMarketer      ID = "growth-marketer"
	SecurityAuditor     ID = "security-auditor"
)

// Modality describes model input/output modalities declared in nerv.toml.
type Modality string

const (
	ModalityText       Modality = "text"
	ModalityMultimodal Modality = "multimodal"
	ModalityImageGen   Modality = "image_gen"
)

// Capability names a concrete runtime, network, or model capability required by a Seat or Pact Task.
type Capability string

const (
	CapRepoRead    Capability = "repo_read"
	CapCellWrite   Capability = "cell_write"
	CapVisionInput Capability = "vision_input"
	CapWebEgress   Capability = "web_egress"
	CapPublish     Capability = "external_publish"
	CapImageGen    Capability = "image_gen"
)

var capabilityOrder = []Capability{
	CapRepoRead,
	CapCellWrite,
	CapWebEgress,
	CapVisionInput,
	CapPublish,
	CapImageGen,
}

// Valid reports whether c is a recognized capability token.
func (c Capability) Valid() bool {
	return slices.Contains(capabilityOrder, c)
}

// AllowedInZone reports whether capability c may be required or granted in security zone z.
func (c Capability) AllowedInZone(z zone.Zone) bool {
	switch c {
	case CapRepoRead, CapCellWrite:
		return z == zone.Secure
	case CapWebEgress, CapPublish:
		return z == zone.Open
	case CapVisionInput, CapImageGen:
		return z == zone.Secure || z == zone.Open
	default:
		return false
	}
}

// NormalizeCapabilities validates, trims, deduplicates, and canonically orders a capability slice.
func NormalizeCapabilities(raw []Capability) ([]Capability, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	set := make(map[Capability]bool, len(raw))
	for _, item := range raw {
		c := Capability(strings.TrimSpace(string(item)))
		if c == "" {
			continue
		}
		if !c.Valid() {
			return nil, fmt.Errorf("%w: unknown capability %q", ErrDisallowedCapability, item)
		}
		set[c] = true
	}
	if len(set) == 0 {
		return nil, nil
	}
	out := make([]Capability, 0, len(set))
	for _, c := range capabilityOrder {
		if set[c] {
			out = append(out, c)
		}
	}
	return out, nil
}

// EndpointModelCapabilities computes the concrete capabilities supported by (ep, m).
func EndpointModelCapabilities(ep zone.EndpointProfile, m zone.EndpointModel) []Capability {
	var caps []Capability
	if ep.Zone == zone.Secure && ep.ApprovedForSecure {
		caps = append(caps, CapRepoRead, CapCellWrite)
	}
	if ep.Zone == zone.Open {
		caps = append(caps, CapWebEgress)
	}
	if slices.Contains(m.Modalities, string(ModalityMultimodal)) || slices.Contains(m.Capabilities, string(CapVisionInput)) {
		caps = append(caps, CapVisionInput)
	}
	if ep.Zone == zone.Open && (slices.Contains(m.Capabilities, string(CapPublish)) || slices.Contains(ep.Capabilities, string(CapPublish))) {
		caps = append(caps, CapPublish)
	}
	if slices.Contains(m.Modalities, string(ModalityImageGen)) || slices.Contains(m.Capabilities, string(CapImageGen)) {
		caps = append(caps, CapImageGen)
	}
	norm, _ := NormalizeCapabilities(caps)
	return norm
}

// IntersectCapabilities returns the canonical intersection of two capability slices.
func IntersectCapabilities(a, b []Capability) []Capability {
	var out []Capability
	for _, c := range capabilityOrder {
		if slices.Contains(a, c) && slices.Contains(b, c) {
			out = append(out, c)
		}
	}
	return out
}

// ToolPreset names an operator-governed capability bundle (docs/ARCHITECTURE.md §5.1).
type ToolPreset string

const (
	PresetRepoReadonly    ToolPreset = "repo-readonly"
	PresetCellWrite       ToolPreset = "cell-write"
	PresetWebResearch     ToolPreset = "web-research"
	PresetBrowserReadonly ToolPreset = "browser-readonly"
)

// AllowedInZone enforces that external web/browser presets never run inside a secure Zone,
// and internal repository/cell presets never run inside an open Zone.
func (p ToolPreset) AllowedInZone(z zone.Zone) bool {
	switch p {
	case PresetRepoReadonly, PresetCellWrite:
		return z == zone.Secure
	case PresetWebResearch, PresetBrowserReadonly:
		return z == zone.Open
	default:
		return false
	}
}

// Spec defines one execution-boundary template in the operator catalog.
type Spec struct {
	ID                   ID           `json:"id"`
	TitleKO              string       `json:"title_ko"`
	TitleEN              string       `json:"title_en"`
	SummaryKO            string       `json:"summary_ko"`
	SummaryEN            string       `json:"summary_en"`
	DefaultZone          zone.Zone    `json:"default_zone"`
	AllowedZones         []zone.Zone  `json:"allowed_zones"`
	Modality             Modality     `json:"modality"`
	RequiredCapabilities []Capability `json:"required_capabilities"`
	OptionalCapabilities []Capability `json:"optional_capabilities,omitempty"`
	DefaultToolPresets   []ToolPreset `json:"default_tool_presets"`
	ForbiddenPresets     []ToolPreset `json:"forbidden_presets,omitempty"`
	DefaultNamespace     string       `json:"default_namespace"`
	NamespacePrefixes    []string     `json:"namespace_prefixes"`
	DefaultPlaybookID    string       `json:"default_playbook_id"`
	Legacy               bool         `json:"legacy,omitempty"`
}

// AllowsCapability reports whether spec permits requiring capability c.
func (spec Spec) AllowsCapability(c Capability) bool {
	if slices.Contains(spec.RequiredCapabilities, c) || slices.Contains(spec.OptionalCapabilities, c) {
		return true
	}
	return false
}

var primaryOrder = []ID{
	CodeReadWrite,
	CodeReadOnly,
	ExternalResearch,
}

var catalog = map[ID]Spec{
	CodeReadWrite: {
		ID:                   CodeReadWrite,
		TitleKO:              "내부 수정 (읽기 및 쓰기)",
		TitleEN:              "Internal Workspace (Read & Write)",
		SummaryKO:            "보안 구역 격리 워크트리에서 코드 탐색, 수정, 검증 러너 및 외부 자료 조회 가능 (호스트 비밀키 격리)",
		SummaryEN:            "Reads and modifies code and runs allowlisted verifiers inside an isolated secure worktree (host credentials isolated)",
		DefaultZone:          zone.Secure,
		AllowedZones:         []zone.Zone{zone.Secure},
		Modality:             ModalityText,
		RequiredCapabilities: []Capability{CapRepoRead, CapCellWrite},
		OptionalCapabilities: []Capability{CapVisionInput, CapImageGen},
		DefaultToolPresets:   []ToolPreset{PresetRepoReadonly, PresetCellWrite},
		ForbiddenPresets:     []ToolPreset{PresetWebResearch, PresetBrowserReadonly},
		DefaultNamespace:     "services/**",
		NamespacePrefixes:    []string{""},
		DefaultPlaybookID:    "code-readwrite-v1",
	},
	CodeReadOnly: {
		ID:                   CodeReadOnly,
		TitleKO:              "내부 읽기 전용 (분석 및 검증)",
		TitleEN:              "Internal Read-Only (Inspect & Verify)",
		SummaryKO:            "보안 구역 저장소를 읽기 전용으로 조사 및 검증하며 파일 쓰기 권한 차단",
		SummaryEN:            "Strictly read-only repository inspection and independent verification; file mutation forbidden",
		DefaultZone:          zone.Secure,
		AllowedZones:         []zone.Zone{zone.Secure},
		Modality:             ModalityText,
		RequiredCapabilities: []Capability{CapRepoRead},
		OptionalCapabilities: []Capability{CapVisionInput},
		DefaultToolPresets:   []ToolPreset{PresetRepoReadonly},
		ForbiddenPresets:     []ToolPreset{PresetCellWrite, PresetWebResearch, PresetBrowserReadonly},
		DefaultNamespace:     "reviews/**",
		NamespacePrefixes:    []string{""},
		DefaultPlaybookID:    "code-readonly-v1",
	},
	ExternalResearch: {
		ID:                   ExternalResearch,
		TitleKO:              "외부 작업 (개방 구역 전용)",
		TitleEN:              "External Work (Open Zone Only)",
		SummaryKO:            "외부 허용 도메인 탐색, 시각/시장 분석, 대외 소통 초안 작성 (내부 저장소 마운트 차단)",
		SummaryEN:            "Open-zone external endpoint for web research, visual/market analysis, and public comms (internal repos blocked)",
		DefaultZone:          zone.Open,
		AllowedZones:         []zone.Zone{zone.Open},
		Modality:             ModalityText,
		RequiredCapabilities: []Capability{CapWebEgress},
		OptionalCapabilities: []Capability{CapVisionInput, CapPublish, CapImageGen},
		DefaultToolPresets:   []ToolPreset{PresetWebResearch, PresetBrowserReadonly},
		ForbiddenPresets:     []ToolPreset{PresetRepoReadonly, PresetCellWrite},
		DefaultNamespace:     "research/**",
		NamespacePrefixes:    []string{""},
		DefaultPlaybookID:    "external-research-v1",
	},

	// Legacy IDs preserved for ledger replay and backward compatibility.
	MultimodalWorkspace: {ID: MultimodalWorkspace, TitleKO: "멀티모달 작업 (레거시)", TitleEN: "Multimodal Workspace (Legacy)", DefaultZone: zone.Secure, AllowedZones: []zone.Zone{zone.Secure}, Modality: ModalityMultimodal, RequiredCapabilities: []Capability{CapRepoRead, CapCellWrite, CapVisionInput}, DefaultToolPresets: []ToolPreset{PresetRepoReadonly, PresetCellWrite}, ForbiddenPresets: []ToolPreset{PresetWebResearch, PresetBrowserReadonly}, DefaultNamespace: "ui/**", NamespacePrefixes: []string{""}, DefaultPlaybookID: "multimodal-workspace-v1", Legacy: true},
	VisualReview:        {ID: VisualReview, TitleKO: "화면 검토 (레거시)", TitleEN: "Visual Review (Legacy)", DefaultZone: zone.Secure, AllowedZones: []zone.Zone{zone.Secure, zone.Open}, Modality: ModalityMultimodal, RequiredCapabilities: []Capability{CapVisionInput}, ForbiddenPresets: []ToolPreset{PresetCellWrite}, DefaultNamespace: "reviews/**", NamespacePrefixes: []string{""}, Legacy: true},
	ExternalOutreach:    {ID: ExternalOutreach, TitleKO: "외부 소통 (레거시)", TitleEN: "External Outreach (Legacy)", DefaultZone: zone.Open, AllowedZones: []zone.Zone{zone.Open}, Modality: ModalityText, RequiredCapabilities: []Capability{CapWebEgress}, DefaultToolPresets: []ToolPreset{PresetWebResearch, PresetBrowserReadonly}, ForbiddenPresets: []ToolPreset{PresetRepoReadonly, PresetCellWrite}, DefaultNamespace: "outreach/**", NamespacePrefixes: []string{""}, DefaultPlaybookID: "external-outreach-v1", Legacy: true},
	ExternalPublish:     {ID: ExternalPublish, TitleKO: "외부 게시 (레거시)", TitleEN: "External Publish (Legacy)", DefaultZone: zone.Open, AllowedZones: []zone.Zone{zone.Open}, Modality: ModalityText, RequiredCapabilities: []Capability{CapWebEgress, CapPublish}, DefaultToolPresets: []ToolPreset{PresetWebResearch}, ForbiddenPresets: []ToolPreset{PresetRepoReadonly, PresetCellWrite}, DefaultNamespace: "outreach/**", NamespacePrefixes: []string{""}, Legacy: true},
	ImageGenerator:      {ID: ImageGenerator, TitleKO: "이미지 생성 (레거시)", TitleEN: "Image Generator (Legacy)", DefaultZone: zone.Open, AllowedZones: []zone.Zone{zone.Open, zone.Secure}, Modality: ModalityImageGen, RequiredCapabilities: []Capability{CapImageGen}, DefaultNamespace: "assets/**", NamespacePrefixes: []string{""}, DefaultPlaybookID: "image-generator-v1", Legacy: true},
	BackendDev:          {ID: BackendDev, TitleKO: "코드 작업 (레거시)", TitleEN: "Code Workspace (Legacy)", DefaultZone: zone.Secure, AllowedZones: []zone.Zone{zone.Secure, zone.Open}, Modality: ModalityText, DefaultToolPresets: []ToolPreset{PresetRepoReadonly, PresetCellWrite}, NamespacePrefixes: []string{"services/"}, DefaultPlaybookID: "backend-dev-v1", Legacy: true},
	FrontendDev:         {ID: FrontendDev, TitleKO: "코드 작업 (레거시)", TitleEN: "Code Workspace (Legacy)", DefaultZone: zone.Secure, AllowedZones: []zone.Zone{zone.Secure, zone.Open}, Modality: ModalityText, DefaultToolPresets: []ToolPreset{PresetRepoReadonly, PresetCellWrite}, NamespacePrefixes: []string{"ui/"}, DefaultPlaybookID: "frontend-dev-v1", Legacy: true},
	Architect:           {ID: Architect, TitleKO: "코드 작업 (레거시)", TitleEN: "Code Workspace (Legacy)", DefaultZone: zone.Secure, AllowedZones: []zone.Zone{zone.Secure, zone.Open}, Modality: ModalityText, DefaultToolPresets: []ToolPreset{PresetRepoReadonly, PresetCellWrite}, NamespacePrefixes: []string{"contracts/", "specs/"}, DefaultPlaybookID: "architect-v1", Legacy: true},
	SREOps:              {ID: SREOps, TitleKO: "코드 작업 (레거시)", TitleEN: "Code Workspace (Legacy)", DefaultZone: zone.Secure, AllowedZones: []zone.Zone{zone.Secure, zone.Open}, Modality: ModalityText, DefaultToolPresets: []ToolPreset{PresetRepoReadonly, PresetCellWrite}, NamespacePrefixes: []string{"ops/", "perf/"}, DefaultPlaybookID: "sre-ops-v1", Legacy: true},
	QARelease:           {ID: QARelease, TitleKO: "검증 작업 (레거시)", TitleEN: "Verification (Legacy)", DefaultZone: zone.Secure, AllowedZones: []zone.Zone{zone.Secure, zone.Open}, Modality: ModalityText, DefaultToolPresets: []ToolPreset{PresetRepoReadonly, PresetCellWrite}, NamespacePrefixes: []string{"qa/", "releases/"}, DefaultPlaybookID: "qa-release-v1", Legacy: true},
	ProductDesigner:     {ID: ProductDesigner, TitleKO: "멀티모달 작업 (레거시)", TitleEN: "Multimodal (Legacy)", DefaultZone: zone.Secure, AllowedZones: []zone.Zone{zone.Secure, zone.Open}, Modality: ModalityText, DefaultToolPresets: []ToolPreset{PresetRepoReadonly, PresetCellWrite}, NamespacePrefixes: []string{"design/", "specs/"}, DefaultPlaybookID: "product-designer-v1", Legacy: true},
	MarketResearcher:    {ID: MarketResearcher, TitleKO: "외부 리서치 (레거시)", TitleEN: "External Research (Legacy)", DefaultZone: zone.Open, AllowedZones: []zone.Zone{zone.Open}, Modality: ModalityText, DefaultToolPresets: []ToolPreset{PresetWebResearch, PresetBrowserReadonly}, NamespacePrefixes: []string{"market/"}, DefaultPlaybookID: "market-researcher-v1", Legacy: true},
	GrowthMarketer:      {ID: GrowthMarketer, TitleKO: "외부 커뮤니케이션 (레거시)", TitleEN: "External Comms (Legacy)", DefaultZone: zone.Open, AllowedZones: []zone.Zone{zone.Open}, Modality: ModalityText, DefaultToolPresets: []ToolPreset{PresetWebResearch, PresetBrowserReadonly}, NamespacePrefixes: []string{"marketing/"}, DefaultPlaybookID: "growth-marketer-v1", Legacy: true},
	SecurityAuditor:     {ID: SecurityAuditor, TitleKO: "읽기 전용 검증 (레거시)", TitleEN: "Read-Only Inspector (Legacy)", DefaultZone: zone.Secure, AllowedZones: []zone.Zone{zone.Secure}, Modality: ModalityText, DefaultToolPresets: []ToolPreset{PresetRepoReadonly}, NamespacePrefixes: []string{"security/"}, DefaultPlaybookID: "security-auditor-v1", Legacy: true},
}

// Lookup returns the template specification if it exists (including historical legacy IDs).
func Lookup(id ID) (Spec, bool) {
	s, ok := catalog[id]
	return s, ok
}

// All returns the 3 execution-boundary templates in deterministic order (excluding legacy IDs).
func All() []Spec {
	out := make([]Spec, 0, len(primaryOrder))
	for _, id := range primaryOrder {
		out = append(out, catalog[id])
	}
	return out
}

// IsCodeWorkspaceTemplate reports whether id represents a code-capable workspace seat suitable for automatic
// repository Case assignment.
func IsCodeWorkspaceTemplate(id ID) bool {
	switch id {
	case CodeReadWrite, MultimodalWorkspace, BackendDev, FrontendDev, SREOps, Architect:
		return true
	default:
		return false
	}
}

// DefaultPresetsForZone returns zone-appropriate tool presets for spec when provisioning a Seat in z.
func (spec Spec) DefaultPresetsForZone(z zone.Zone) []ToolPreset {
	if len(spec.DefaultToolPresets) > 0 {
		var out []ToolPreset
		for _, p := range spec.DefaultToolPresets {
			if p.AllowedInZone(z) {
				out = append(out, p)
			}
		}
		return out
	}
	return nil
}

// Seat is a standing agent instance provisioned from an execution-boundary Template, carrying optional
// operator-selected RequiredCapabilities and behavioral Instructions.
type Seat struct {
	DedicatedFolder bool   `json:"-"`
	Folder          string `json:"folder,omitempty"`
	RepoRoot        string `json:"repo_root,omitempty"`
	StartDir        string `json:"start_dir,omitempty"`
	SeatID          string `json:"seat_id"`
	DisplayName     string `json:"display_name,omitempty"`
	// Derived only from verified legacy rename batches, never from client input.
	PreviousSeatIDs     []string  `json:"-"`
	SessionStart        time.Time `json:"-"`
	SessionHomeConflict bool      `json:"-"`

	ArchetypeID          ID           `json:"archetype_id"`
	Zone                 zone.Zone    `json:"zone"`
	RepoID               string       `json:"repo_id,omitempty"`
	EndpointProfile      string       `json:"endpoint_profile"`
	Delegate             string       `json:"delegate"`
	Model                string       `json:"model,omitempty"`
	RequiredCapabilities []Capability `json:"required_capabilities,omitempty"`
	Responsibility       string       `json:"responsibility,omitempty"`
	Instructions         string       `json:"instructions,omitempty"`
	ToolPresets          []ToolPreset `json:"tool_presets,omitempty"`
	AllowedNamespaces    []string     `json:"allowed_namespaces"`
	ConsultWritablePaths []string     `json:"consult_writable_paths,omitempty"`
}

// EffectiveRequiredCapabilities returns the canonical union of the Seat template's mandatory capabilities
// and any additional RequiredCapabilities selected by the operator.
func (s Seat) EffectiveRequiredCapabilities() []Capability {
	var merged []Capability
	if spec, ok := Lookup(s.ArchetypeID); ok {
		merged = append(merged, spec.RequiredCapabilities...)
	}
	merged = append(merged, s.RequiredCapabilities...)
	norm, _ := NormalizeCapabilities(merged)
	return norm
}

const MaxSeatInstructionsRunes = 4000

var (
	ErrUnknownArchetype             = errors.New("unknown template id")
	ErrSeatMatchesArchetypeID       = errors.New("seat_id must be a distinct agent identifier, not the template id")
	ErrTemplateZoneIncompatible     = errors.New("template capability is not permitted in the selected security zone")
	ErrTemplateDelegateIncompatible = errors.New("selected harness does not support this template's required capabilities")
	ErrTemplateModalityIncompatible = errors.New("selected model/endpoint does not satisfy required capabilities")
	ErrDisallowedCapability         = errors.New("capability is not permitted for this seat template or zone")
	ErrNamespaceOutOfBounds         = errors.New("seat allowed_namespace exceeds template namespace prefix")
	ErrDisallowedToolPreset         = errors.New("tool preset is not permitted for this seat zone or template")
	ErrInvalidModelName             = errors.New("invalid model identifier")
	ErrInvalidRepoID                = errors.New("invalid repository identifier")
	ErrInvalidInstructions          = errors.New("invalid seat behavioral instructions")
	ErrInvalidConsultWritablePath   = errors.New("invalid consult writable path")
)

var (
	safeModelNameRe        = regexp.MustCompile(`^[A-Za-z0-9_.:/#][A-Za-z0-9_.:/#-]{0,95}$`)
	safeDisplayModelNameRe = regexp.MustCompile(`^(?:[A-Za-z0-9_-]+/)?[A-Za-z0-9][A-Za-z0-9 ._-]{0,64}\([A-Za-z0-9_-]{1,24}\)$`)
	safeRepoIDRe           = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
)

// ValidateModelIdentifier enforces the exact CLI model-flag grammar accepted by DelegateAdapters.
func ValidateModelIdentifier(model string) error {
	if model == "" {
		return nil
	}
	if !safeModelNameRe.MatchString(model) && !safeDisplayModelNameRe.MatchString(model) {
		return fmt.Errorf("%w: %q", ErrInvalidModelName, model)
	}
	return nil
}

// ValidateRepoID checks that a non-empty repository identifier is a safe single token.
func ValidateRepoID(repoID string) error {
	if repoID == "" {
		return nil
	}
	if !safeRepoIDRe.MatchString(repoID) {
		return fmt.Errorf("%w: %q", ErrInvalidRepoID, repoID)
	}
	return nil
}

// ValidateInstructions ensures custom per-seat behavioral instructions are valid UTF-8 within size limits.
func ValidateInstructions(inst string) error {
	if inst == "" {
		return nil
	}
	if strings.ContainsRune(inst, '\x00') || !utf8.ValidString(inst) {
		return fmt.Errorf("%w: contains invalid UTF-8 or NUL byte", ErrInvalidInstructions)
	}
	if utf8.RuneCountInString(inst) > MaxSeatInstructionsRunes {
		return fmt.Errorf("%w: exceeds %d characters", ErrInvalidInstructions, MaxSeatInstructionsRunes)
	}
	return nil
}

const (
	maxConsultWritablePaths     = 32
	maxConsultWritablePathRunes = 256
)

// IsProtectedConsultPathSegment reports whether a single path segment matches a protected
// agent harness, instruction, or git control file/directory name (case-insensitively).
func IsProtectedConsultPathSegment(seg string) bool {
	switch strings.ToLower(strings.TrimSpace(seg)) {
	case ".claude", ".codex", ".gemini", ".opencode", ".agents", ".cursor", ".vscode",
		".git", ".github", ".gitmodules", ".gitattributes", ".gitconfig", ".nerv",
		"agents.md", "claude.md", "gemini.md", "opencode.json", "opencode.jsonc", "nerv.toml":
		return true
	default:
		return false
	}
}

// NormalizeConsultWritablePaths validates and canonicalizes workdir-relative paths that a Seat
// is explicitly permitted to write during read-only Consult turns (e.g. ".omc").
// It strictly rejects absolute paths, home-relative paths, parent traversal (".."), ".",
// wildcards, and any path touching a protected harness/instruction/git control segment.
func NormalizeConsultWritablePaths(paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(paths))
	out := make([]string, 0, len(paths))
	for _, raw := range paths {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if strings.ContainsRune(s, '\x00') || !utf8.ValidString(s) {
			return nil, fmt.Errorf("%w: %q contains invalid UTF-8 or NUL byte", ErrInvalidConsultWritablePath, raw)
		}
		if utf8.RuneCountInString(s) > maxConsultWritablePathRunes {
			return nil, fmt.Errorf("%w: %q exceeds %d characters", ErrInvalidConsultWritablePath, raw, maxConsultWritablePathRunes)
		}
		s = strings.ReplaceAll(s, "\\", "/")
		if strings.HasPrefix(s, "/") || strings.HasPrefix(s, "~") || (len(s) >= 2 && s[1] == ':') {
			return nil, fmt.Errorf("%w: %q must be a workdir-relative path", ErrInvalidConsultWritablePath, raw)
		}
		if strings.ContainsAny(s, "*?[]") {
			return nil, fmt.Errorf("%w: %q must be a concrete relative path without glob wildcards", ErrInvalidConsultWritablePath, raw)
		}
		for _, seg := range strings.Split(s, "/") {
			if seg == ".." {
				return nil, fmt.Errorf("%w: %q must not traverse parent directories", ErrInvalidConsultWritablePath, raw)
			}
		}
		cleaned := path.Clean(s)
		if cleaned == "." || cleaned == "" || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
			return nil, fmt.Errorf("%w: %q resolves outside workdir or to workdir root", ErrInvalidConsultWritablePath, raw)
		}
		for _, seg := range strings.Split(cleaned, "/") {
			if IsProtectedConsultPathSegment(seg) {
				return nil, fmt.Errorf("%w: %q touches protected harness or git path %q", ErrInvalidConsultWritablePath, raw, seg)
			}
		}
		if _, dup := seen[cleaned]; dup {
			continue
		}
		seen[cleaned] = struct{}{}
		out = append(out, cleaned)
		if len(out) > maxConsultWritablePaths {
			return nil, fmt.Errorf("%w: exceeds maximum of %d entries", ErrInvalidConsultWritablePath, maxConsultWritablePaths)
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// IsEndpointHarnessProtocolCompatible reports whether `harness` speaks a wire protocol compatible with `ep`.
//   - `codex` requires the OpenAI Responses API (`/responses`), which `gemini_oauth` endpoints do not expose.
//   - `magi` (`-base-url`) speaks OpenAI Chat Completions (`<base_url>/chat/completions`), so bare Anthropic
//     native REST roots (`https://api.anthropic.com` without `/v1`) always fail with HTTP 404.
func IsEndpointHarnessProtocolCompatible(ep zone.EndpointProfile, harness string) bool {
	cleanHarness := strings.ToLower(strings.TrimSpace(harness))
	if ep.AuthMode == zone.AuthModeOpenCodex {
		return cleanHarness == "codex"
	}
	if strings.EqualFold(strings.TrimSpace(ep.AuthMode), zone.AuthModeGeminiOAuth) && cleanHarness == "codex" {
		return false
	}
	if cleanHarness == "magi" && strings.TrimSpace(ep.BaseURL) != "" {
		if u, err := url.Parse(strings.TrimSpace(ep.BaseURL)); err == nil {
			cleanPath := strings.TrimRight(strings.TrimSpace(u.Path), "/")
			if strings.EqualFold(strings.TrimSpace(u.Hostname()), "api.anthropic.com") && cleanPath == "" {
				return false
			}
		}
	}
	return true
}

// EndpointHarnessModelCapabilities returns the capabilities supported by `(ep, m)` when accessed via `harness`.
// On `gemini_oauth` (`daily-cloudcode-pa.googleapis.com`), non-native harnesses use the text-only chat-completions
// shim, so `vision_input` is excluded until image forwarding is supported on that gateway path.
func EndpointHarnessModelCapabilities(ep zone.EndpointProfile, harness string, m zone.EndpointModel) []Capability {
	caps := EndpointModelCapabilities(ep, m)
	cleanHarness := strings.ToLower(strings.TrimSpace(harness))
	if strings.EqualFold(strings.TrimSpace(ep.AuthMode), zone.AuthModeGeminiOAuth) &&
		strings.Contains(strings.ToLower(strings.TrimSpace(ep.BaseURL)), "daily-cloudcode-pa.googleapis.com") &&
		cleanHarness != "agy" {
		filtered := make([]Capability, 0, len(caps))
		for _, c := range caps {
			if c == CapVisionInput {
				continue
			}
			filtered = append(filtered, c)
		}
		return filtered
	}
	return caps
}

// ValidateSeat enforces template zone eligibility, endpoint zone safety, harness declaration,
// model & endpoint capability satisfaction, tool presets, custom instruction bounds, and artifact namespace prefixes.
func ValidateSeat(s Seat, ep zone.EndpointProfile) error {
	if strings.TrimSpace(s.SeatID) == "" {
		return errors.New("seat_id is required")
	}
	spec, ok := Lookup(s.ArchetypeID)
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknownArchetype, s.ArchetypeID)
	}
	if s.SeatID == string(s.ArchetypeID) {
		return fmt.Errorf("%w: %q", ErrSeatMatchesArchetypeID, s.SeatID)
	}
	if !s.Zone.Valid() {
		return zone.ErrInvalidZone
	}
	hasExplicitEndpoint := strings.TrimSpace(s.EndpointProfile) != "" ||
		strings.TrimSpace(ep.Name) != "" ||
		strings.TrimSpace(ep.BaseURL) != "" ||
		ep.Zone != "" ||
		len(ep.AllowedDomains) > 0
	if hasExplicitEndpoint {
		if ep.AuthMode == zone.AuthModeOpenCodex && (s.EndpointProfile != ep.Name || s.Delegate != "codex") {
			return fmt.Errorf("codex_auth_unsupported: open 구독 프로필은 codex 컴패니언에 명시적으로 연결하세요")
		}
		if err := zone.ValidateSeatBinding(s.Zone, ep); err != nil {
			return err
		}
	}
	if len(spec.AllowedZones) > 0 && !slices.Contains(spec.AllowedZones, s.Zone) {
		return fmt.Errorf("%w: template %q requires zone %v (got %q)", ErrTemplateZoneIncompatible, s.ArchetypeID, spec.AllowedZones, s.Zone)
	}
	if s.Zone == zone.Open && strings.TrimSpace(s.RepoID) != "" {
		return fmt.Errorf("%w: open-zone agent %q cannot mount internal repository %q", ErrTemplateZoneIncompatible, s.SeatID, s.RepoID)
	}
	if err := ValidateModelIdentifier(s.Model); err != nil {
		return err
	}
	if err := ValidateRepoID(s.RepoID); err != nil {
		return err
	}
	if err := ValidateInstructions(s.Instructions); err != nil {
		return err
	}
	if _, err := NormalizeConsultWritablePaths(s.ConsultWritablePaths); err != nil {
		return err
	}
	normCaps, err := NormalizeCapabilities(s.RequiredCapabilities)
	if err != nil {
		return err
	}
	for _, c := range normCaps {
		if !c.AllowedInZone(s.Zone) {
			return fmt.Errorf("%w: capability %q is forbidden in zone %s", ErrTemplateZoneIncompatible, c, s.Zone)
		}
		if !spec.Legacy && !spec.AllowsCapability(c) {
			return fmt.Errorf("%w: capability %q is not permitted on template %q", ErrDisallowedCapability, c, s.ArchetypeID)
		}
	}

	if hasExplicitEndpoint {
		if !spec.Legacy {
			if !slices.Contains(ep.Harnesses, s.Delegate) {
				return fmt.Errorf("%w: endpoint %q does not declare harness %q", ErrTemplateDelegateIncompatible, ep.Name, s.Delegate)
			}
			if !IsEndpointHarnessProtocolCompatible(ep, s.Delegate) {
				return fmt.Errorf("%w: endpoint %q (auth_mode=%s) wire protocol is incompatible with harness %q", ErrTemplateDelegateIncompatible, ep.Name, ep.AuthMode, s.Delegate)
			}
			matchedModel, hasModel := ep.ResolveModel(s.Model)
			if !hasModel {
				return fmt.Errorf("%w: model %q is not declared on endpoint %q", ErrTemplateModalityIncompatible, s.Model, ep.Name)
			}
			modelCaps := EndpointHarnessModelCapabilities(ep, s.Delegate, matchedModel)
			for _, reqCap := range s.EffectiveRequiredCapabilities() {
				if !slices.Contains(modelCaps, reqCap) {
					return fmt.Errorf("%w: endpoint %q (model %q, harness %q) lacks capability %s", ErrTemplateModalityIncompatible, ep.Name, matchedModel.Name, s.Delegate, reqCap)
				}
			}
		} else if len(normCaps) > 0 {
			if !IsEndpointHarnessProtocolCompatible(ep, s.Delegate) {
				return fmt.Errorf("%w: endpoint %q (auth_mode=%s) wire protocol is incompatible with harness %q", ErrTemplateDelegateIncompatible, ep.Name, ep.AuthMode, s.Delegate)
			}
			matchedModel, hasModel := ep.ResolveModel(s.Model)
			if !hasModel {
				return fmt.Errorf("%w: model %q is not declared on endpoint %q", ErrTemplateModalityIncompatible, s.Model, ep.Name)
			}
			modelCaps := EndpointHarnessModelCapabilities(ep, s.Delegate, matchedModel)
			for _, reqCap := range normCaps {
				if !slices.Contains(modelCaps, reqCap) {
					return fmt.Errorf("%w: endpoint %q (model %q, harness %q) lacks capability %s", ErrTemplateModalityIncompatible, ep.Name, matchedModel.Name, s.Delegate, reqCap)
				}
			}
		}
	}

	for _, preset := range s.ToolPresets {
		if !preset.AllowedInZone(s.Zone) || slices.Contains(spec.ForbiddenPresets, preset) {
			return fmt.Errorf("%w: preset %q in zone %s for template %q", ErrDisallowedToolPreset, preset, s.Zone, s.ArchetypeID)
		}
	}
	if len(s.AllowedNamespaces) == 0 {
		return errors.New("allowed_namespaces must not be empty")
	}
	for _, ns := range s.AllowedNamespaces {
		clean := strings.TrimSpace(strings.TrimSuffix(ns, "**"))
		if clean == "" {
			return errors.New("allowed_namespaces entry must not be empty")
		}
		allowed := false
		for _, pfx := range spec.NamespacePrefixes {
			if pfx == "" || strings.HasPrefix(clean, pfx) {
				allowed = true
				break
			}
		}
		if !allowed {
			return fmt.Errorf("%w: %q not permitted for template %q", ErrNamespaceOutOfBounds, ns, s.ArchetypeID)
		}
	}
	return nil
}

// CanPublishArtifact checks whether s is authorized to publish an artifact URI (e.g. "contracts/billing@v1").
func (s Seat) CanPublishArtifact(artifactURI string) bool {
	uri := artifactURI
	if idx := strings.IndexByte(uri, '@'); idx >= 0 {
		uri = uri[:idx]
	}
	for _, pattern := range s.AllowedNamespaces {
		pfx := strings.TrimSuffix(pattern, "**")
		if strings.HasPrefix(uri, pfx) {
			return true
		}
	}
	return false
}
