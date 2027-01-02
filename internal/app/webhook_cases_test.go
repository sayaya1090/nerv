package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/connector"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type stubWebhookCaseDelegate struct{}

func (stubWebhookCaseDelegate) Name() string        { return "agy" }
func (stubWebhookCaseDelegate) ModelFamily() string { return "stub" }
func (stubWebhookCaseDelegate) TemplateCapabilities() []archetype.Capability {
	return []archetype.Capability{archetype.CapRepoRead, archetype.CapCellWrite}
}
func (stubWebhookCaseDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{Delegate: "agy", Healthy: true}, nil
}
func (stubWebhookCaseDelegate) Consult(context.Context, port.ConsultRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (stubWebhookCaseDelegate) Execute(context.Context, port.ExecuteRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (stubWebhookCaseDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (stubWebhookCaseDelegate) Interrupt(context.Context, string) error { return nil }

func TestHandleExternalCaseWebhook_AuthScopeAndIdempotency(t *testing.T) {
	ctx := context.Background()
	stateDir := t.TempDir()
	st, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("TEST_GHA_WH_SECRET", "whsec_gha_case_trigger")

	ghSecure, err := connector.NewExternalConnector(config.IntegrationProfile{
		Name:             "github-nerv",
		Provider:         "github",
		Repo:             "acme/nerv",
		Zone:             zone.Secure,
		APIBaseURL:       "https://api.github.com",
		SyncMode:         "envelope_only",
		WebhookSecretEnv: "TEST_GHA_WH_SECRET",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	ghNoSecret, err := connector.NewExternalConnector(config.IntegrationProfile{
		Name:       "github-nosecret",
		Provider:   "github",
		Repo:       "acme/nerv",
		Zone:       zone.Secure,
		APIBaseURL: "https://api.github.com",
		SyncMode:   "envelope_only",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	ghOpen, err := connector.NewExternalConnector(config.IntegrationProfile{
		Name:             "github-open",
		Provider:         "github",
		Repo:             "acme/public",
		Zone:             zone.Open,
		APIBaseURL:       "https://api.github.com",
		SyncMode:         "envelope_only",
		WebhookSecretEnv: "TEST_GHA_WH_SECRET",
	}, true)
	if err != nil {
		t.Fatal(err)
	}

	ep := zone.EndpointProfile{
		Name:              "local-ep",
		Zone:              zone.Secure,
		BaseURL:           "http://127.0.0.1:11434",
		ApprovedForSecure: true,
		Harnesses:         []string{"agy"},
		FallbackModel:     "test-model",
	}
	wsMap := map[string]workspace.Workspace{
		"nerv": {
			ID:           "nerv",
			Name:         "NERV",
			Repositories: []string{"nerv"},
			Seats:        []string{"agy"},
			Connectors:   []string{"github-nerv", "github-nosecret", "github-open"},
		},
		"other": {
			ID:           "other",
			Name:         "Other",
			Repositories: []string{"other"},
			Seats:        []string{"other-seat"},
			Connectors:   []string{},
		},
	}

	newSvc := func() *app.Service {
		s := app.NewService(st, declass.New()).
			WithDeploymentTier("hybrid-zones").
			WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"agy": stubWebhookCaseDelegate{}}).
			WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true }).
			WithConnectors(map[string]port.ExternalConnector{
				"github-nerv":     ghSecure,
				"github-nosecret": ghNoSecret,
				"github-open":     ghOpen,
			})
		s.WithEndpoints([]zone.EndpointProfile{ep})
		s.WithWorkspaces(wsMap)
		return s
	}

	svc := newSvc()
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "agy",
		ArchetypeID:       archetype.CodeReadWrite,
		Zone:              zone.Secure,
		Delegate:          "agy",
		EndpointProfile:   ep.Name,
		Model:             "test-model",
		AllowedNamespaces: []string{"internal/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}

	sign := func(body []byte) map[string]string {
		return map[string]string{
			"X-Nerv-Signature-256": connector.SignHMACSHA256("whsec_gha_case_trigger", body),
			"X-Nerv-Timestamp":     fmt.Sprintf("%d", time.Now().Unix()),
		}
	}

	// 1. Fail-closed when connector has no webhook_secret_env configured.
	body1 := []byte(`{"goal":"CI failure on main","idempotency_key":"gha-1"}`)
	if _, err := svc.HandleExternalCaseWebhook(ctx, "github-nosecret", sign(body1), body1); !errors.Is(err, port.ErrInvalidWebhookSignature) {
		t.Fatalf("expected ErrInvalidWebhookSignature when secret unset, got %v", err)
	}

	// 2. Reject invalid HMAC signature.
	if _, err := svc.HandleExternalCaseWebhook(ctx, "github-nerv", map[string]string{
		"X-Nerv-Signature-256": "sha256=0000000000000000000000000000000000000000000000000000000000000000",
	}, body1); !errors.Is(err, port.ErrInvalidWebhookSignature) {
		t.Fatalf("expected ErrInvalidWebhookSignature on bad sig, got %v", err)
	}

	// 3. Reject stale X-Nerv-Timestamp (>300s old).
	if _, err := svc.HandleExternalCaseWebhook(ctx, "github-nerv", map[string]string{
		"X-Nerv-Signature-256": connector.SignHMACSHA256("whsec_gha_case_trigger", body1),
		"X-Nerv-Timestamp":     fmt.Sprintf("%d", time.Now().Add(-10*time.Minute).Unix()),
	}, body1); !errors.Is(err, port.ErrInvalidWebhookSignature) {
		t.Fatalf("expected ErrInvalidWebhookSignature on stale timestamp, got %v", err)
	}

	// 4. Reject workspace boundary violation (connector not bound to "other").
	wrongWS := []byte(`{"goal":"Cross-workspace attempt","workspace_id":"other"}`)
	if _, err := svc.HandleExternalCaseWebhook(ctx, "github-nerv", sign(wrongWS), wrongWS); !errors.Is(err, app.ErrWebhookWorkspaceForbidden) {
		t.Fatalf("expected ErrWebhookWorkspaceForbidden, got %v", err)
	}

	// 5. Reject zone boundary violation (open connector trying to create secure case).
	wrongZone := []byte(`{"goal":"Open to secure escalation","zone":"secure"}`)
	if _, err := svc.HandleExternalCaseWebhook(ctx, "github-open", sign(wrongZone), wrongZone); !errors.Is(err, app.ErrWebhookZoneForbidden) {
		t.Fatalf("expected ErrWebhookZoneForbidden, got %v", err)
	}

	// 6. Valid request auto-resolves single workspace, auto-assigns workspace seat, defaults auto_investigate=true.
	validBody, _ := json.Marshal(map[string]any{
		"goal":            "Fix flaky CI job #42",
		"details":         "go test -race failed in internal/app",
		"external_ref":    "https://github.com/acme/nerv/actions/runs/42",
		"idempotency_key": "gha-run-42-attempt-1",
	})
	res1, err := svc.HandleExternalCaseWebhook(ctx, "github-nerv", sign(validBody), validBody)
	if err != nil {
		t.Fatalf("expected valid webhook case trigger to succeed, got %v", err)
	}
	if !res1.Created {
		t.Fatalf("expected Created=true on first delivery")
	}
	if !res1.AutoInvestigate {
		t.Fatalf("expected AutoInvestigate=true by default")
	}
	if res1.WorkspaceID != "nerv" || res1.Case.WorkspaceID != "nerv" {
		t.Fatalf("expected workspace_id=nerv, got %q / %q", res1.WorkspaceID, res1.Case.WorkspaceID)
	}
	if res1.Case.AssignedSeat != "agy" {
		t.Fatalf("expected auto-assigned seat agy, got %q", res1.Case.AssignedSeat)
	}
	if res1.Case.ExternalRef != "https://github.com/acme/nerv/actions/runs/42" {
		t.Fatalf("unexpected external_ref: %q", res1.Case.ExternalRef)
	}

	// 7. Retry with same idempotency_key (even after fresh Service restart) returns existing case without duplicating.
	svc2 := newSvc()
	res2, err := svc2.HandleExternalCaseWebhook(ctx, "github-nerv", sign(validBody), validBody)
	if err != nil {
		t.Fatalf("expected idempotent retry to succeed, got %v", err)
	}
	if res2.Created {
		t.Fatalf("expected Created=false on idempotent retry")
	}
	if res2.Case.ID != res1.Case.ID {
		t.Fatalf("expected same case ID %q, got %q", res1.Case.ID, res2.Case.ID)
	}

	// 8. Without idempotency_key, exact replay is rejected with ErrWebhookReplayDetected.
	noIdemBody := []byte(`{"goal":"One-shot CI alert without idempotency key"}`)
	hdrs := sign(noIdemBody)
	hdrs["X-Nerv-Delivery"] = "deliv-unique-1"
	if _, err := svc2.HandleExternalCaseWebhook(ctx, "github-nerv", hdrs, noIdemBody); err != nil {
		t.Fatalf("first non-idempotent delivery failed: %v", err)
	}
	if _, err := svc2.HandleExternalCaseWebhook(ctx, "github-nerv", hdrs, noIdemBody); !errors.Is(err, app.ErrWebhookReplayDetected) {
		t.Fatalf("expected ErrWebhookReplayDetected on replay, got %v", err)
	}
}
