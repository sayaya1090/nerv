package archetype_test

import (
	"errors"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestBoundaryTemplatesAndRequiredCapabilitiesValidation(t *testing.T) {
	t.Parallel()
	secMultiModelEP := zone.EndpointProfile{
		Name:              "corp-gateway",
		Zone:              zone.Secure,
		BaseURL:           "https://gateway.corp.internal/v1",
		Harnesses:         []string{"codex", "claude", "opencode"},
		FallbackModel:     "gpt-5.4",
		ApprovedForSecure: true,
		Models: []zone.EndpointModel{
			{Name: "qwen3-coder:30b", Modalities: []string{"text"}},
			{Name: "gpt-5.4", Modalities: []string{"text", "multimodal"}},
		},
	}
	openWebEP := zone.EndpointProfile{
		Name:           "public-gemini",
		Zone:           zone.Open,
		BaseURL:        "https://generativelanguage.googleapis.com",
		Harnesses:      []string{"codex", "agy", "opencode"},
		FallbackModel:  "gemini-2.5-flash",
		AllowedDomains: []string{"generativelanguage.googleapis.com"},
		Models: []zone.EndpointModel{
			{Name: "gemini-2.5-flash", Modalities: []string{"text"}},
			{Name: "gemini-2.5-pro", Modalities: []string{"text", "multimodal"}},
		},
	}

	// 1. Catalog exposes the 3 execution boundaries (Option B); historical IDs remain Legacy for replay.
	templates := archetype.All()
	if len(templates) != 3 {
		t.Fatalf("expected 3 execution-boundary templates, got %d", len(templates))
	}
	for _, sp := range templates {
		if sp.Legacy {
			t.Fatalf("expected non-legacy template in All(), got %+v", sp)
		}
	}
	if leg, ok := archetype.Lookup(archetype.BackendDev); !ok || !leg.Legacy {
		t.Fatalf("expected legacy backend-dev for replay, got ok=%v spec=%+v", ok, leg)
	}
	if leg, ok := archetype.Lookup(archetype.MultimodalWorkspace); !ok || !leg.Legacy {
		t.Fatalf("expected legacy multimodal-workspace for replay, got ok=%v spec=%+v", ok, leg)
	}

	// 2. External work CANNOT run in secure zone, and internal workspace CANNOT run in open zone.
	if err := archetype.ValidateSeat(archetype.Seat{
		SeatID:            "internal-marketer",
		ArchetypeID:       archetype.ExternalResearch,
		Zone:              zone.Secure,
		EndpointProfile:   secMultiModelEP.Name,
		Delegate:          "codex",
		AllowedNamespaces: []string{"research/**"},
	}, secMultiModelEP); !errors.Is(err, archetype.ErrTemplateZoneIncompatible) {
		t.Fatalf("expected ErrTemplateZoneIncompatible for external-research in secure zone, got %v", err)
	}
	if err := archetype.ValidateSeat(archetype.Seat{
		SeatID:            "open-coder",
		ArchetypeID:       archetype.CodeReadWrite,
		Zone:              zone.Open,
		EndpointProfile:   openWebEP.Name,
		Delegate:          "codex",
		AllowedNamespaces: []string{"services/**"},
	}, openWebEP); !errors.Is(err, archetype.ErrTemplateZoneIncompatible) {
		t.Fatalf("expected ErrTemplateZoneIncompatible for code-readwrite in open zone, got %v", err)
	}

	// 3. Competitor UI marketer: external-research + vision_input rejects text model, accepts multimodal model.
	if err := archetype.ValidateSeat(archetype.Seat{
		SeatID:               "competitor-ui-marketer",
		ArchetypeID:          archetype.ExternalResearch,
		Zone:                 zone.Open,
		EndpointProfile:      openWebEP.Name,
		Delegate:             "codex",
		Model:                "gemini-2.5-flash",
		RequiredCapabilities: []archetype.Capability{archetype.CapVisionInput},
		Instructions:         "경쟁사 온보딩 화면의 단계 수와 CTA 문구 차이를 표로 정리한다.",
		AllowedNamespaces:    []string{"research/**"},
	}, openWebEP); !errors.Is(err, archetype.ErrTemplateModalityIncompatible) {
		t.Fatalf("expected ErrTemplateModalityIncompatible for text model when vision_input required, got %v", err)
	}
	if err := archetype.ValidateSeat(archetype.Seat{
		SeatID:               "competitor-ui-marketer",
		ArchetypeID:          archetype.ExternalResearch,
		Zone:                 zone.Open,
		EndpointProfile:      openWebEP.Name,
		Delegate:             "codex",
		Model:                "gemini-2.5-pro",
		RequiredCapabilities: []archetype.Capability{archetype.CapVisionInput},
		Instructions:         "경쟁사 온보딩 화면의 단계 수와 CTA 문구 차이를 표로 정리한다.",
		AllowedNamespaces:    []string{"research/**"},
	}, openWebEP); err != nil {
		t.Fatalf("expected multimodal model on external-research + vision_input to succeed, got %v", err)
	}

	// 4. Adding external_publish fails unless endpoint/model declares external_publish capability.
	if err := archetype.ValidateSeat(archetype.Seat{
		SeatID:               "publisher",
		ArchetypeID:          archetype.ExternalResearch,
		Zone:                 zone.Open,
		EndpointProfile:      openWebEP.Name,
		Delegate:             "codex",
		Model:                "gemini-2.5-pro",
		RequiredCapabilities: []archetype.Capability{archetype.CapVisionInput, archetype.CapPublish},
		AllowedNamespaces:    []string{"outreach/**"},
	}, openWebEP); !errors.Is(err, archetype.ErrTemplateModalityIncompatible) {
		t.Fatalf("expected ErrTemplateModalityIncompatible without external_publish capability, got %v", err)
	}

	// 5. Same endpoint: code-readwrite + vision_input rejects qwen3-coder:30b (text), accepts gpt-5.4 (multimodal).
	if err := archetype.ValidateSeat(archetype.Seat{
		SeatID:               "ui-coder",
		ArchetypeID:          archetype.CodeReadWrite,
		Zone:                 zone.Secure,
		EndpointProfile:      secMultiModelEP.Name,
		Delegate:             "codex",
		Model:                "qwen3-coder:30b",
		RequiredCapabilities: []archetype.Capability{archetype.CapVisionInput},
		AllowedNamespaces:    []string{"ui/**"},
	}, secMultiModelEP); !errors.Is(err, archetype.ErrTemplateModalityIncompatible) {
		t.Fatalf("expected ErrTemplateModalityIncompatible on text model qwen3-coder:30b, got %v", err)
	}
	if err := archetype.ValidateSeat(archetype.Seat{
		SeatID:               "ui-coder",
		ArchetypeID:          archetype.CodeReadWrite,
		Zone:                 zone.Secure,
		EndpointProfile:      secMultiModelEP.Name,
		Delegate:             "codex",
		Model:                "gpt-5.4",
		RequiredCapabilities: []archetype.Capability{archetype.CapVisionInput},
		AllowedNamespaces:    []string{"ui/**"},
	}, secMultiModelEP); err != nil {
		t.Fatalf("expected gpt-5.4 on code-readwrite + vision_input to succeed, got %v", err)
	}

	// 6. Code-readonly forbids cell-write preset and external_publish capability.
	if err := archetype.ValidateSeat(archetype.Seat{
		SeatID:            "strict-reviewer",
		ArchetypeID:       archetype.CodeReadOnly,
		Zone:              zone.Secure,
		EndpointProfile:   secMultiModelEP.Name,
		Delegate:          "codex",
		Model:             "gpt-5.4",
		ToolPresets:       []archetype.ToolPreset{archetype.PresetRepoReadonly, archetype.PresetCellWrite},
		AllowedNamespaces: []string{"reviews/**"},
	}, secMultiModelEP); !errors.Is(err, archetype.ErrDisallowedToolPreset) {
		t.Fatalf("expected ErrDisallowedToolPreset for cell-write on code-readonly, got %v", err)
	}
}
