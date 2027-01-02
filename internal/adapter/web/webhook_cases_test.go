package web_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/connector"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type recordingWebhookDelegate struct {
	mu      sync.Mutex
	started chan string
	calls   []string
}

func (d *recordingWebhookDelegate) Name() string        { return "agy" }
func (d *recordingWebhookDelegate) ModelFamily() string { return "webhook-test" }
func (d *recordingWebhookDelegate) TemplateCapabilities() []archetype.Capability {
	return []archetype.Capability{archetype.CapRepoRead, archetype.CapCellWrite}
}
func (d *recordingWebhookDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{Delegate: "agy", Healthy: true}, nil
}
func (d *recordingWebhookDelegate) Execute(_ context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	d.mu.Lock()
	d.calls = append(d.calls, req.RunID)
	d.mu.Unlock()
	select {
	case d.started <- req.RunID:
	default:
	}
	return port.RunOutput{Text: "executed via webhook trigger"}, nil
}
func (d *recordingWebhookDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (d *recordingWebhookDelegate) Interrupt(context.Context, string) error { return nil }
func (d *recordingWebhookDelegate) Consult(_ context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	d.mu.Lock()
	d.calls = append(d.calls, req.RunID)
	d.mu.Unlock()
	select {
	case d.started <- req.RunID:
	default:
	}
	return port.RunOutput{
		Text: "investigated via webhook trigger",
	}, nil
}

func TestWebhookCaseTriggerHTTP_AutoInvestigateAndRouting(t *testing.T) {
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("WEB_GHA_CASE_SECRET", "whsec_web_gha_case")

	ghConn, err := connector.NewExternalConnector(config.IntegrationProfile{
		Name:             "github-nerv",
		Provider:         "github",
		Repo:             "acme/nerv",
		Zone:             zone.Secure,
		APIBaseURL:       "https://api.github.com",
		SyncMode:         "envelope_only",
		WebhookSecretEnv: "WEB_GHA_CASE_SECRET",
	}, true)
	if err != nil {
		t.Fatal(err)
	}

	del := &recordingWebhookDelegate{started: make(chan string, 8)}
	ep := zone.EndpointProfile{
		Name:              "local-ep",
		Zone:              zone.Secure,
		BaseURL:           "http://127.0.0.1:11434",
		ApprovedForSecure: true,
		Harnesses:         []string{"agy"},
		FallbackModel:     "test-model",
	}
	svc := app.NewService(st, declass.New()).
		WithDeploymentTier("hybrid-zones").
		WithExecutionEngine(noopCellProvider{root: t.TempDir()}, nil, map[string]port.DelegateAdapter{"agy": del}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true }).
		WithConnectors(map[string]port.ExternalConnector{"github-nerv": ghConn})
	svc.WithEndpoints([]zone.EndpointProfile{ep})
	svc.WithJudges(map[zone.Zone]port.JudgmentProvider{zone.Secure: alwaysCompleteJudge{}})
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"nerv": {
			ID:           "nerv",
			Name:         "NERV",
			Repositories: []string{"nerv"},
			Seats:        []string{"agy"},
			Connectors:   []string{"github-nerv"},
		},
		"other": {
			ID:    "other",
			Name:  "Other",
			Seats: []string{"other-seat"},
		},
	})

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

	srv, err := web.NewServer(svc, st, web.Config{
		SessionToken: "sec-tok",
		OpenToken:    "open-tok",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	ts := httptest.NewServer(srv)
	defer ts.Close()

	postSigned := func(path string, body []byte, extraHeaders map[string]string) *http.Response {
		req, err := http.NewRequest(http.MethodPost, ts.URL+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Nerv-Signature-256", connector.SignHMACSHA256("whsec_web_gha_case", body))
		req.Header.Set("X-Nerv-Timestamp", fmt.Sprintf("%d", time.Now().Unix()))
		for k, v := range extraHeaders {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// 1. Unsigned request -> 401 Unauthorized.
	unsignedReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/webhooks/github-nerv/cases", bytes.NewReader([]byte(`{"goal":"unsigned"}`)))
	unsignedResp, err := http.DefaultClient.Do(unsignedReq)
	if err != nil {
		t.Fatal(err)
	}
	unsignedResp.Body.Close()
	if unsignedResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unsigned webhook case request, got %d", unsignedResp.StatusCode)
	}

	// 2. Forbidden workspace -> 403 Forbidden.
	forbResp := postSigned("/webhooks/github-nerv/cases", []byte(`{"goal":"wrong ws","workspace_id":"other"}`), nil)
	forbResp.Body.Close()
	if forbResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on unbound workspace, got %d", forbResp.StatusCode)
	}

	// 3. Valid POST /webhooks/github-nerv/cases -> 201 Created + triggers auto_investigate!
	payload := []byte(`{"goal":"CI failure in go-test-app","details":"race detected","external_ref":"https://github.com/acme/nerv/actions/runs/99","idempotency_key":"gha-99"}`)
	resp1 := postSigned("/webhooks/github-nerv/cases", payload, map[string]string{"X-Nerv-Delivery": "gha-99-try-1"})
	var out1 app.WebhookCaseTriggerResult
	if err := json.NewDecoder(resp1.Body).Decode(&out1); err != nil {
		t.Fatal(err)
	}
	resp1.Body.Close()
	if resp1.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d", resp1.StatusCode)
	}
	if !out1.Created || out1.Case == nil || out1.Case.ID == "" {
		t.Fatalf("expected created case in response, got %+v", out1)
	}
	if out1.Case.WorkspaceID != "nerv" || out1.Case.AssignedSeat != "agy" {
		t.Fatalf("unexpected case scope/seat: ws=%q seat=%q", out1.Case.WorkspaceID, out1.Case.AssignedSeat)
	}

	select {
	case runID := <-del.started:
		if runID == "" {
			t.Fatal("expected non-empty runID from auto_investigate")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for auto_investigate to trigger delegate")
	}

	// 4. Idempotent retry with same idempotency_key -> 200 OK, created=false, same case ID.
	resp2 := postSigned("/webhooks/github-nerv/cases", payload, map[string]string{"X-Nerv-Delivery": "gha-99-try-2"})
	var out2 app.WebhookCaseTriggerResult
	if err := json.NewDecoder(resp2.Body).Decode(&out2); err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK on idempotent retry, got %d", resp2.StatusCode)
	}
	if out2.Created || out2.Case == nil || out2.Case.ID != out1.Case.ID {
		t.Fatalf("expected deduplicated case %q, got %+v", out1.Case.ID, out2)
	}

	// 5. POST /webhooks/{name} with X-Nerv-Event: case.create and auto_investigate: false -> 201 Created.
	payloadNoAuto := []byte(`{"goal":"Manual triage case","auto_investigate":false,"idempotency_key":"gha-100"}`)
	resp3 := postSigned("/webhooks/github-nerv", payloadNoAuto, map[string]string{"X-Nerv-Event": "case.create"})
	var out3 app.WebhookCaseTriggerResult
	if err := json.NewDecoder(resp3.Body).Decode(&out3); err != nil {
		t.Fatal(err)
	}
	resp3.Body.Close()
	if resp3.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 Created via X-Nerv-Event: case.create, got %d", resp3.StatusCode)
	}
	if !out3.Created || out3.AutoInvestigate {
		t.Fatalf("expected Created=true and AutoInvestigate=false, got %+v", out3)
	}
}
