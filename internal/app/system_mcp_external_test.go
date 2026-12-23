package app

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type fakeConfluenceMCPConnector struct {
	name      string
	target    string
	z         zone.Zone
	allowPush bool
	published []port.DocPublishRequest
}

func (f *fakeConfluenceMCPConnector) Name() string           { return f.name }
func (f *fakeConfluenceMCPConnector) Provider() string       { return "confluence" }
func (f *fakeConfluenceMCPConnector) Target() string         { return f.target }
func (f *fakeConfluenceMCPConnector) Zone() zone.Zone        { return f.z }
func (f *fakeConfluenceMCPConnector) EndpointOrigin() string { return "https://wiki.internal" }
func (f *fakeConfluenceMCPConnector) AllowsPublicPush() bool { return f.allowPush }
func (f *fakeConfluenceMCPConnector) FetchOpenItems(_ context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, nil
}
func (f *fakeConfluenceMCPConnector) VerifyAndParseWebhook(_ map[string]string, _ []byte) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, nil
}
func (f *fakeConfluenceMCPConnector) PushGovernanceStatus(_ context.Context, _ port.ExternalStatusPush) error {
	return nil
}
func (f *fakeConfluenceMCPConnector) SearchPages(_ context.Context, query, spaceKey string, limit int) ([]port.ConfluenceSearchItem, error) {
	return []port.ConfluenceSearchItem{
		{ID: "42", Title: "Runbook: " + query, SpaceKey: spaceKey, Excerpt: "Matched excerpt", URL: "https://wiki.internal/pages/42"},
	}, nil
}
func (f *fakeConfluenceMCPConnector) FetchDocSnapshot(_ context.Context, pageRef string) (delivery.DocSnapshot, error) {
	return delivery.DocSnapshot{
		Provider:        "confluence",
		SourceName:      f.name,
		DocID:           pageRef,
		Title:           "Runbook 42",
		OriginZone:      f.z,
		Version:         "3",
		URL:             "https://wiki.internal/pages/" + pageRef,
		SnapshotExcerpt: "Full runbook content",
	}, nil
}
func (f *fakeConfluenceMCPConnector) PublishDocPage(_ context.Context, req port.DocPublishRequest) (delivery.PublishedDocReceipt, error) {
	f.published = append(f.published, req)
	return delivery.PublishedDocReceipt{
		EntityKind: req.EntityKind,
		EntityID:   req.EntityID,
		Provider:   "confluence",
		SourceName: f.name,
		DocID:      "9001",
		Title:      req.Title,
		Version:    "1",
		URL:        "https://wiki.internal/pages/9001",
		Zone:       f.z,
	}, nil
}

type fakePrometheusMCPConnector struct {
	name       string
	z          zone.Zone
	lastMode   string
	lastPromQL string
}

func (f *fakePrometheusMCPConnector) Name() string           { return f.name }
func (f *fakePrometheusMCPConnector) Provider() string       { return "prometheus" }
func (f *fakePrometheusMCPConnector) Target() string         { return "http://prom.internal:9090" }
func (f *fakePrometheusMCPConnector) Zone() zone.Zone        { return f.z }
func (f *fakePrometheusMCPConnector) DefaultWindow() string  { return "15m" }
func (f *fakePrometheusMCPConnector) AllowsPublicPush() bool { return false }
func (f *fakePrometheusMCPConnector) FetchOpenItems(_ context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, nil
}
func (f *fakePrometheusMCPConnector) VerifyAndParseWebhook(_ map[string]string, _ []byte) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, nil
}
func (f *fakePrometheusMCPConnector) PushGovernanceStatus(_ context.Context, _ port.ExternalStatusPush) error {
	return nil
}
func (f *fakePrometheusMCPConnector) FetchCanaryMetrics(_ context.Context, _, _, _ string) (delivery.ReleaseCanaryReport, error) {
	return delivery.ReleaseCanaryReport{}, nil
}
func (f *fakePrometheusMCPConnector) QueryInstant(_ context.Context, promQL, _ string) (port.PrometheusQueryResult, error) {
	f.lastMode = "instant"
	f.lastPromQL = promQL
	return port.PrometheusQueryResult{
		ResultType: "vector",
		Series:     []port.PrometheusSeries{{Metric: map[string]string{"job": "nerv"}, Value: []any{1700000000, "1"}}},
	}, nil
}
func (f *fakePrometheusMCPConnector) QueryRange(_ context.Context, promQL, _, _, _ string) (port.PrometheusQueryResult, error) {
	f.lastMode = "range"
	f.lastPromQL = promQL
	return port.PrometheusQueryResult{
		ResultType: "matrix",
		Series:     []port.PrometheusSeries{{Metric: map[string]string{"job": "nerv"}, Values: [][]any{{1700000000, "1"}}}},
	}, nil
}

func TestSystemMCPConfluenceAndPrometheusToolsAndSecurityGuards(t *testing.T) {
	t.Parallel()
	confMain := &fakeConfluenceMCPConnector{name: "conf-main", target: "ENG", z: zone.Secure, allowPush: true}
	confRO := &fakeConfluenceMCPConnector{name: "conf-ro", target: "ENG", z: zone.Secure, allowPush: false}
	confOther := &fakeConfluenceMCPConnector{name: "conf-other", target: "OTHER", z: zone.Secure, allowPush: true}
	promMain := &fakePrometheusMCPConnector{name: "prom-main", z: zone.Secure}
	promOther := &fakePrometheusMCPConnector{name: "prom-other", z: zone.Secure}

	svc := &Service{
		connectorState: connectorState{
			connectors: map[string]port.ExternalConnector{
				"conf-main":  confMain,
				"conf-ro":    confRO,
				"conf-other": confOther,
				"prom-main":  promMain,
				"prom-other": promOther,
			},
		},
		workspaces: map[string]workspace.Workspace{
			"nerv": {ID: "nerv", Name: "NERV", Connectors: []string{"conf-main", "prom-main"}},
			"ro":   {ID: "ro", Name: "RO", Connectors: []string{"conf-ro"}},
		},
	}

	secSeat := archetype.Seat{SeatID: "agy", Zone: zone.Secure}
	openSeat := archetype.Seat{SeatID: "open-bot", Zone: zone.Open}
	wsCtx := WithMCPCallerScope(context.Background(), MCPCallerScope{WorkspaceID: "nerv", Role: "admin"})
	viewerCtx := WithMCPCallerScope(context.Background(), MCPCallerScope{WorkspaceID: "nerv", Role: "viewer"})
	roCtx := WithMCPCallerScope(context.Background(), MCPCallerScope{WorkspaceID: "ro", Role: "admin"})

	// 1. Confluence search, read, and publish succeed for workspace-scoped secure seat.
	if _, handled, err := svc.handleSystemMCP(wsCtx, secSeat, "nerv_confluence_search", json.RawMessage(`{"query":"deploy","space_key":"ENG","limit":5}`)); !handled || err != nil {
		t.Fatalf("nerv_confluence_search failed: handled=%v err=%v", handled, err)
	}
	if _, handled, err := svc.handleSystemMCP(wsCtx, secSeat, "nerv_confluence_read", json.RawMessage(`{"page_id":"42"}`)); !handled || err != nil {
		t.Fatalf("nerv_confluence_read failed: handled=%v err=%v", handled, err)
	}
	if _, handled, err := svc.handleSystemMCP(wsCtx, secSeat, "nerv_confluence_publish", json.RawMessage(`{"title":"Release Summary","markdown_body":"# Summary\n- OK"}`)); !handled || err != nil {
		t.Fatalf("nerv_confluence_publish failed: handled=%v err=%v", handled, err)
	}
	if len(confMain.published) != 1 || confMain.published[0].Title != "Release Summary" {
		t.Fatalf("expected publish recorded on conf-main, got %+v", confMain.published)
	}

	// 2. Prometheus instant and range queries succeed.
	if _, handled, err := svc.handleSystemMCP(wsCtx, secSeat, "nerv_prometheus_query", json.RawMessage(`{"query":"up"}`)); !handled || err != nil {
		t.Fatalf("nerv_prometheus_query instant failed: handled=%v err=%v", handled, err)
	}
	if promMain.lastMode != "instant" || promMain.lastPromQL != "up" {
		t.Fatalf("unexpected instant query state: mode=%q query=%q", promMain.lastMode, promMain.lastPromQL)
	}
	if _, handled, err := svc.handleSystemMCP(wsCtx, secSeat, "nerv_prometheus_query", json.RawMessage(`{"query":"rate(http_requests_total[5m])","start":"1700000000","end":"1700000600","step":"60s"}`)); !handled || err != nil {
		t.Fatalf("nerv_prometheus_query range failed: handled=%v err=%v", handled, err)
	}
	if promMain.lastMode != "range" {
		t.Fatalf("expected range mode, got %q", promMain.lastMode)
	}

	// 3. Cross-workspace connector access MUST be denied.
	if _, _, err := svc.handleSystemMCP(wsCtx, secSeat, "nerv_confluence_search", json.RawMessage(`{"connector":"conf-other","query":"secret"}`)); err == nil {
		t.Fatalf("expected cross-workspace confluence search to be denied")
	}
	if _, _, err := svc.handleSystemMCP(wsCtx, secSeat, "nerv_prometheus_query", json.RawMessage(`{"connector":"prom-other","query":"up"}`)); err == nil {
		t.Fatalf("expected cross-workspace prometheus query to be denied")
	}

	// 4. Viewer role: allowed read-only search/read/promql, denied publish.
	if _, _, err := svc.handleSystemMCP(viewerCtx, secSeat, "nerv_confluence_search", json.RawMessage(`{"query":"deploy"}`)); err != nil {
		t.Fatalf("expected viewer confluence search to succeed, got %v", err)
	}
	if _, _, err := svc.handleSystemMCP(viewerCtx, secSeat, "nerv_prometheus_query", json.RawMessage(`{"query":"up"}`)); err != nil {
		t.Fatalf("expected viewer prometheus query to succeed, got %v", err)
	}
	if _, _, err := svc.handleSystemMCP(viewerCtx, secSeat, "nerv_confluence_publish", json.RawMessage(`{"title":"Nope","markdown_body":"denied"}`)); err == nil {
		t.Fatalf("expected viewer confluence publish to be denied")
	}

	// 5. Open-zone seat MUST be denied access to secure Confluence & Prometheus connectors.
	if _, _, err := svc.handleSystemMCP(wsCtx, openSeat, "nerv_confluence_search", json.RawMessage(`{"query":"secret"}`)); err == nil {
		t.Fatalf("expected open-zone seat to be denied secure confluence search")
	}
	if _, _, err := svc.handleSystemMCP(wsCtx, openSeat, "nerv_confluence_publish", json.RawMessage(`{"title":"Nope","markdown_body":"denied"}`)); !errors.Is(err, zone.ErrZoneWriteDownDenied) {
		t.Fatalf("expected ErrZoneWriteDownDenied for open seat publish, got %v", err)
	}
	if _, _, err := svc.handleSystemMCP(wsCtx, openSeat, "nerv_prometheus_query", json.RawMessage(`{"connector":"prom-main","query":"up"}`)); !errors.Is(err, zone.ErrZoneWriteDownDenied) {
		t.Fatalf("expected ErrZoneWriteDownDenied for open seat secure prometheus query, got %v", err)
	}

	// 6. Confluence connector with allow_outbound_push = false allows read/search but denies publish.
	if _, _, err := svc.handleSystemMCP(roCtx, secSeat, "nerv_confluence_search", json.RawMessage(`{"query":"ok"}`)); err != nil {
		t.Fatalf("expected read-only confluence search to succeed, got %v", err)
	}
	if _, _, err := svc.handleSystemMCP(roCtx, secSeat, "nerv_confluence_publish", json.RawMessage(`{"title":"Nope","markdown_body":"denied"}`)); err == nil {
		t.Fatalf("expected read-only confluence publish to be denied")
	}
}
