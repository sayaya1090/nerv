package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// resolveConfluenceConnectorForMCP resolves a workspace- and zone-scoped Confluence connector.
func (s *Service) resolveConfluenceConnectorForMCP(ctx context.Context, st archetype.Seat, connectorName string, requireWrite bool) (port.ExternalConnector, error) {
	if requireWrite && st.Zone != zone.Secure {
		return nil, zone.ErrZoneWriteDownDenied
	}
	var allowed map[string]bool
	if wsScope, role, scoped := s.mcpScopedWorkspace(ctx); scoped {
		if requireWrite && role.IsReadOnly() {
			return nil, errors.New("viewer role cannot publish to Confluence")
		}
		allowed = make(map[string]bool, len(wsScope.Connectors))
		for _, nm := range wsScope.Connectors {
			allowed[strings.TrimSpace(nm)] = true
		}
	}
	snap := s.connectorsSnapshot()
	want := strings.TrimSpace(connectorName)

	check := func(name string, conn port.ExternalConnector) (port.ExternalConnector, error) {
		if allowed != nil && !allowed[name] {
			return nil, fmt.Errorf("connector %q is not available in this workspace", name)
		}
		if conn.Zone() == zone.Secure && st.Zone != zone.Secure {
			return nil, zone.ErrZoneWriteDownDenied
		}
		if !strings.EqualFold(strings.TrimSpace(conn.Provider()), "confluence") {
			return nil, fmt.Errorf("connector %q (%s) is not a Confluence connector", name, conn.Provider())
		}
		if requireWrite {
			pub, ok := conn.(port.KnowledgeDocPublisher)
			if !ok {
				return nil, fmt.Errorf("connector %q does not support Confluence publishing", name)
			}
			if !pub.AllowsPublicPush() {
				return nil, fmt.Errorf("connector %q requires allow_outbound_push = true to publish", name)
			}
		} else {
			if _, ok := conn.(port.KnowledgeDocProvider); !ok {
				return nil, fmt.Errorf("connector %q does not support Confluence document reading", name)
			}
		}
		return conn, nil
	}

	if want != "" {
		conn, ok := snap[want]
		if !ok {
			return nil, fmt.Errorf("connector %q not found", want)
		}
		return check(want, conn)
	}

	var candidates []string
	for name, conn := range snap {
		if allowed != nil && !allowed[name] {
			continue
		}
		if conn.Zone() == zone.Secure && st.Zone != zone.Secure {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(conn.Provider()), "confluence") {
			continue
		}
		if requireWrite {
			pub, ok := conn.(port.KnowledgeDocPublisher)
			if !ok || !pub.AllowsPublicPush() {
				continue
			}
		} else {
			if _, ok := conn.(port.KnowledgeDocProvider); !ok {
				continue
			}
		}
		candidates = append(candidates, name)
	}
	sort.Strings(candidates)
	if len(candidates) == 0 {
		return nil, errors.New("no eligible Confluence connector found in scope")
	}
	if len(candidates) > 1 {
		return nil, fmt.Errorf("multiple Confluence connectors available (%s); specify connector explicitly", strings.Join(candidates, ", "))
	}
	return check(candidates[0], snap[candidates[0]])
}

// resolvePrometheusConnectorForMCP resolves a workspace- and zone-scoped read-only Prometheus connector.
func (s *Service) resolvePrometheusConnectorForMCP(ctx context.Context, st archetype.Seat, connectorName string) (port.ExternalConnector, port.MetricsQuerier, error) {
	var allowed map[string]bool
	if wsScope, _, scoped := s.mcpScopedWorkspace(ctx); scoped {
		allowed = make(map[string]bool, len(wsScope.Connectors))
		for _, nm := range wsScope.Connectors {
			allowed[strings.TrimSpace(nm)] = true
		}
	}
	snap := s.connectorsSnapshot()
	want := strings.TrimSpace(connectorName)

	check := func(name string, conn port.ExternalConnector) (port.ExternalConnector, port.MetricsQuerier, error) {
		if allowed != nil && !allowed[name] {
			return nil, nil, fmt.Errorf("connector %q is not available in this workspace", name)
		}
		if conn.Zone() == zone.Secure && st.Zone != zone.Secure {
			return nil, nil, zone.ErrZoneWriteDownDenied
		}
		if !strings.EqualFold(strings.TrimSpace(conn.Provider()), "prometheus") {
			return nil, nil, fmt.Errorf("connector %q (%s) is not a Prometheus connector", name, conn.Provider())
		}
		querier, ok := conn.(port.MetricsQuerier)
		if !ok {
			return nil, nil, fmt.Errorf("connector %q does not support PromQL queries", name)
		}
		return conn, querier, nil
	}

	if want != "" {
		conn, ok := snap[want]
		if !ok {
			return nil, nil, fmt.Errorf("connector %q not found", want)
		}
		return check(want, conn)
	}

	var candidates []string
	for name, conn := range snap {
		if allowed != nil && !allowed[name] {
			continue
		}
		if conn.Zone() == zone.Secure && st.Zone != zone.Secure {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(conn.Provider()), "prometheus") {
			continue
		}
		if _, ok := conn.(port.MetricsQuerier); !ok {
			continue
		}
		candidates = append(candidates, name)
	}
	sort.Strings(candidates)
	if len(candidates) == 0 {
		return nil, nil, errors.New("no eligible Prometheus connector found in scope")
	}
	if len(candidates) > 1 {
		return nil, nil, fmt.Errorf("multiple Prometheus connectors available (%s); specify connector explicitly", strings.Join(candidates, ", "))
	}
	return check(candidates[0], snap[candidates[0]])
}

func (s *Service) mcpConfluenceSearch(ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error) {
	var a struct {
		Connector string `json:"connector"`
		Query     string `json:"query"`
		SpaceKey  string `json:"space_key"`
		Limit     int    `json:"limit"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, fmt.Errorf("invalid arguments: %w", err)
	}
	conn, err := s.resolveConfluenceConnectorForMCP(ctx, st, a.Connector, false)
	if err != nil {
		return nil, err
	}
	searcher, ok := conn.(port.KnowledgeDocSearcher)
	if !ok {
		return nil, fmt.Errorf("connector %q does not support Confluence search", conn.Name())
	}
	items, err := searcher.SearchPages(ctx, a.Query, a.SpaceKey, a.Limit)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"connector": conn.Name(),
		"target":    conn.Target(),
		"count":     len(items),
		"results":   items,
	}, nil
}

func (s *Service) mcpConfluenceRead(ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error) {
	var a struct {
		Connector string `json:"connector"`
		PageID    string `json:"page_id"`
		URL       string `json:"url"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, fmt.Errorf("invalid arguments: %w", err)
	}
	ref := strings.TrimSpace(a.PageID)
	if ref == "" {
		ref = strings.TrimSpace(a.URL)
	}
	if ref == "" {
		return nil, errors.New("page_id or url is required")
	}
	conn, err := s.resolveConfluenceConnectorForMCP(ctx, st, a.Connector, false)
	if err != nil {
		return nil, err
	}
	prov := conn.(port.KnowledgeDocProvider)
	snap, err := prov.FetchDocSnapshot(ctx, ref)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"connector": conn.Name(),
		"page":      snap,
	}, nil
}

func (s *Service) mcpConfluencePublish(ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error) {
	var a struct {
		Connector       string `json:"connector"`
		Title           string `json:"title"`
		MarkdownBody    string `json:"markdown_body"`
		PreviousDocID   string `json:"previous_doc_id"`
		PreviousVersion string `json:"previous_version"`
		CaseID          string `json:"case_id"`
		ReleaseID       string `json:"release_id"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, fmt.Errorf("invalid arguments: %w", err)
	}
	if strings.TrimSpace(a.Title) == "" || strings.TrimSpace(a.MarkdownBody) == "" {
		return nil, errors.New("title and markdown_body are required")
	}
	conn, err := s.resolveConfluenceConnectorForMCP(ctx, st, a.Connector, true)
	if err != nil {
		return nil, err
	}
	pub := conn.(port.KnowledgeDocPublisher)

	entityKind := "case"
	entityID := strings.TrimSpace(a.CaseID)
	authority := delivery.DocAuthorityRetrospectiveDraft
	if relID := strings.TrimSpace(a.ReleaseID); relID != "" && entityID == "" {
		entityKind = "release"
		entityID = relID
		authority = delivery.DocAuthorityReleaseNotesDraft
	}
	if entityID == "" {
		entityID = st.SeatID
	}

	receipt, err := pub.PublishDocPage(ctx, port.DocPublishRequest{
		EntityKind:      entityKind,
		EntityID:        entityID,
		Title:           a.Title,
		MarkdownBody:    a.MarkdownBody,
		Authority:       authority,
		SourceZone:      st.Zone,
		PreviousDocID:   strings.TrimSpace(a.PreviousDocID),
		PreviousVersion: strings.TrimSpace(a.PreviousVersion),
	})
	if err != nil {
		return nil, err
	}

	// Record in audit ledger when store is initialized.
	if s.store != nil {
		actor := ledger.Actor{Kind: "seat", ID: st.SeatID}
		if strings.TrimSpace(a.CaseID) != "" {
			b, _ := json.Marshal(delivery.RetroExportReceipt{
				CaseID:            strings.TrimSpace(a.CaseID),
				Provider:          "confluence",
				Connector:         pub.Name(),
				DocID:             receipt.DocID,
				Title:             receipt.Title,
				Version:           receipt.Version,
				URL:               receipt.URL,
				SHA256:            receipt.SHA256,
				Zone:              pub.Zone(),
				Authority:         receipt.Authority,
				PreservedExisting: receipt.PreservedExisting,
				ExportedAt:        receipt.PublishedAt,
			})
			_, _ = s.store.AppendCase(ctx, strings.TrimSpace(a.CaseID), ledger.Event{
				Type:   ledger.RetroExported,
				CaseID: strings.TrimSpace(a.CaseID),
				Zone:   pub.Zone(),
				Actor:  actor,
				Data:   b,
			})
		} else {
			b, _ := json.Marshal(receipt)
			_, _ = s.store.AppendGlobal(ctx, pub.Zone(), ledger.Event{
				Type:  ledger.ReleaseDocPublished,
				Zone:  pub.Zone(),
				Actor: actor,
				Data:  b,
			})
		}
	}

	recordMCPChange(ctx, receipt.DocID, fmt.Sprintf("Confluence 페이지 발행: %s (v%s)", receipt.Title, receipt.Version), "/hub")
	return map[string]any{
		"connector": conn.Name(),
		"receipt":   receipt,
	}, nil
}

func (s *Service) mcpPrometheusQuery(ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error) {
	var a struct {
		Connector string `json:"connector"`
		Query     string `json:"query"`
		Time      string `json:"time"`
		Start     string `json:"start"`
		End       string `json:"end"`
		Step      string `json:"step"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, fmt.Errorf("invalid arguments: %w", err)
	}
	conn, querier, err := s.resolvePrometheusConnectorForMCP(ctx, st, a.Connector)
	if err != nil {
		return nil, err
	}
	var res port.PrometheusQueryResult
	mode := "instant"
	if strings.TrimSpace(a.Start) != "" && strings.TrimSpace(a.End) != "" {
		mode = "range"
		res, err = querier.QueryRange(ctx, a.Query, a.Start, a.End, a.Step)
	} else {
		res, err = querier.QueryInstant(ctx, a.Query, a.Time)
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"connector": conn.Name(),
		"target":    conn.Target(),
		"mode":      mode,
		"query":     strings.TrimSpace(a.Query),
		"result":    res,
	}, nil
}
