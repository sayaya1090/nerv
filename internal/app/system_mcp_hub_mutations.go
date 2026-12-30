package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func (s *Service) mcpHubRequestDeclassify(ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error) {
	if st.Zone != zone.Secure {
		return nil, zone.ErrZoneWriteDownDenied
	}
	var a struct {
		SourceURI  string `json:"source_uri"`
		Summary    string `json:"summary"`
		CaseID     string `json:"case_id"`
		DecisionID string `json:"decision_id"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, fmt.Errorf("invalid declassify request arguments: %w", err)
	}
	srcURI := strings.TrimSpace(a.SourceURI)
	summary := strings.TrimSpace(a.Summary)
	caseID := strings.TrimSpace(a.CaseID)
	if srcURI == "" || summary == "" || caseID == "" {
		return nil, errors.New("source_uri, summary, and case_id are required")
	}
	wsScope, role, scoped := s.mcpScopedWorkspace(ctx)
	if scoped && role.IsReadOnly() {
		return nil, errors.New("viewer role cannot request declassification")
	}
	c, cErr := s.LoadCase(ctx, caseID)
	if cErr != nil || c == nil || c.Zone != zone.Secure || (scoped && c.WorkspaceID != wsScope.ID) {
		return nil, fmt.Errorf("case %q unavailable", caseID)
	}
	decID := strings.TrimSpace(a.DecisionID)
	if decID == "" {
		decID = "dec_declass_" + sha256Hex([]byte(caseID + "|" + srcURI + "|" + summary))[:8]
	}
	rec, err := s.RequestDeclassification(ctx, caseID, decID, srcURI, summary)
	if err != nil {
		return nil, err
	}
	s.notifyRuntimeChange(zone.Secure)
	recordMCPChange(ctx, srcURI, fmt.Sprintf("결정 수신함에 산출물 %s 보안 반출 승인 요청(%s)을 상정했습니다.", srcURI, decID), "/inbox")
	return map[string]any{
		"requested":   true,
		"decision_id": decID,
		"case_id":     caseID,
		"source_uri":  srcURI,
		"record":      rec,
		"inbox_path":  "/inbox",
	}, nil
}

func (s *Service) mcpHubPublishArtifact(ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error) {
	if s.Artifacts() == nil {
		return nil, errors.New("artifact hub store is not configured")
	}
	if !st.Zone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	var a struct {
		Name        string   `json:"name"`
		Content     string   `json:"content"`
		Title       string   `json:"title"`
		CaseID      string   `json:"case_id"`
		ContentType string   `json:"content_type"`
		DerivedFrom []string `json:"derived_from"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, fmt.Errorf("invalid publish artifact arguments: %w", err)
	}
	rawName := strings.TrimSpace(a.Name)
	if rawName == "" {
		return nil, errors.New("name is required")
	}
	if strings.TrimSpace(a.Content) == "" {
		return nil, errors.New("content is required")
	}

	wsScope, role, scoped := s.mcpScopedWorkspace(ctx)
	if scoped && role.IsReadOnly() {
		return nil, errors.New("viewer role cannot publish artifacts")
	}

	baseURI := rawName
	version := 0
	if idx := strings.LastIndex(rawName, "@v"); idx > 0 {
		vStr := strings.TrimSpace(rawName[idx+2:])
		parsedV, err := strconv.Atoi(vStr)
		if err != nil || parsedV <= 0 {
			return nil, fmt.Errorf("invalid artifact version suffix in %q", rawName)
		}
		baseURI = strings.TrimSpace(rawName[:idx])
		version = parsedV
	}
	if baseURI == "" || strings.HasPrefix(baseURI, "/") || strings.Contains(baseURI, "..") || strings.Contains(baseURI, "\\") {
		return nil, fmt.Errorf("invalid artifact name %q", rawName)
	}

	caseID := strings.TrimSpace(a.CaseID)
	wsID := ""
	if scoped {
		wsID = wsScope.ID
	}
	if caseID != "" {
		c, cErr := s.LoadCase(ctx, caseID)
		if cErr != nil || c == nil {
			return nil, fmt.Errorf("case %q not found", caseID)
		}
		if st.Zone == zone.Open && c.Zone == zone.Secure {
			return nil, zone.ErrZoneWriteDownDenied
		}
		if scoped && c.WorkspaceID != wsScope.ID {
			return nil, fmt.Errorf("case %q unavailable in workspace %q", caseID, wsScope.ID)
		}
		if wsID == "" && c.WorkspaceID != "" {
			wsID = c.WorkspaceID
		}
	}

	title := strings.TrimSpace(a.Title)
	if title == "" {
		title = baseURI
	}

	// Open-zone publication must pass declassification secret scanning (fail closed).
	if st.Zone == zone.Open {
		if s.declass == nil {
			return nil, fmt.Errorf("%w: open-zone secret scanner is not configured", zone.ErrZoneWriteDownDenied)
		}
		if scan := s.declass.Scan(title + "\n" + a.Content); !scan.Passed {
			return nil, fmt.Errorf("%w: open-zone artifact blocked by secret scan (%s)", zone.ErrZoneWriteDownDenied, strings.Join(scan.Findings, ", "))
		}
	}

	s.hubPublishMu.Lock()
	defer s.hubPublishMu.Unlock()
	// Auto-assign the next monotonic version when @vN is omitted.
	existing, err := s.Artifacts().ListVisible(ctx, st.Zone)
	if err != nil {
		return nil, err
	}
	isConcept := strings.HasPrefix(baseURI, "okf/")
	if isConcept && version != 0 {
		return nil, errors.New("OKF versions are assigned by the Hub")
	}
	var secrets []string
	if isConcept {
		secrets = s.collectRuntimeSecretLiterals()
	}
	maxVer := 0
	for _, rec := range existing {
		if rec.OriginZone != st.Zone || rec.ArtifactURI != baseURI {
			continue
		}
		if isConcept {
			if _, allowed := s.readConcept(ctx, rec, role, secrets); rec.WorkspaceID != wsID || !allowed {
				return nil, errors.New("OKF publication unavailable")
			}
		}
		if version == rec.Version && rec.WorkspaceID != wsID {
			return nil, fmt.Errorf("artifact version unavailable")
		}
		maxVer = max(maxVer, rec.Version)
	}
	if version == 0 {
		version = maxVer + 1
	}

	contentType := strings.TrimSpace(a.ContentType)
	if contentType == "" {
		contentType = "text/markdown"
	}
	kind := "markdown_deliverable"
	if strings.Contains(strings.ToLower(contentType), "json") {
		kind = "json_deliverable"
	} else if !strings.EqualFold(contentType, "text/markdown") {
		kind = contentType
	}

	derivedFrom := make([]string, 0, len(a.DerivedFrom))
	for _, ref := range a.DerivedFrom {
		if clean := strings.TrimSpace(ref); clean != "" {
			derivedFrom = append(derivedFrom, clean)
		}
	}

	routineRunCtx, hasRoutineCtx := routineRunContextFrom(ctx)
	sourceRoutineID := ""
	sourceRoutineRunID := ""
	if hasRoutineCtx {
		sourceRoutineID = strings.TrimSpace(routineRunCtx.RoutineID)
		sourceRoutineRunID = strings.TrimSpace(routineRunCtx.RunID)
		if wsID == "" && strings.TrimSpace(routineRunCtx.WorkspaceID) != "" {
			wsID = strings.TrimSpace(routineRunCtx.WorkspaceID)
		}
	}

	digest := sha256Hex([]byte(a.Content))
	rec := port.ArtifactRecord{
		ArtifactURI:        baseURI,
		Version:            version,
		SHA256:             digest,
		Title:              title,
		Kind:               kind,
		Canonical:          true,
		ProducerSeat:       strings.TrimSpace(st.SeatID),
		ProducerArchetype:  strings.TrimSpace(string(st.ArchetypeID)),
		SourceCaseID:       caseID,
		SourceRoutineID:    sourceRoutineID,
		SourceRoutineRunID: sourceRoutineRunID,
		WorkspaceID:        wsID,
		OriginZone:         st.Zone,
		DerivedFrom:        derivedFrom,
		Content:            a.Content,
	}
	if isConcept {
		if _, ok := s.readConcept(ctx, rec, role, secrets); !ok || contentType != "text/markdown" {
			return nil, errors.New("invalid or restricted OKF Markdown")
		}
	}
	if err := s.Artifacts().Publish(ctx, rec); err != nil {
		return nil, err
	}
	if hasRoutineCtx {
		routineRunCtx.recordArtifact(baseURI, version, title)
	} else if runID, _ := ctx.Value(caseArtifactRunKey{}).(string); runID != "" && caseID != "" {
		s.recordWorkArtifact(runID, caseID, st.SeatID, st.Zone, RoutineRunArtifactRef{URI: baseURI, Version: version, Title: title})
	}
	s.notifyRuntimeChange(st.Zone)
	artifactRef := fmt.Sprintf("%s@v%d", baseURI, version)
	recordMCPChange(ctx, artifactRef, fmt.Sprintf("산출물 %s을(를) /hub 위키에 게시했습니다.", artifactRef), "/hub")
	return map[string]any{
		"published":             true,
		"artifact_uri":          artifactRef,
		"base_uri":              baseURI,
		"version":               version,
		"sha256":                digest,
		"zone":                  string(st.Zone),
		"title":                 title,
		"content_type":          contentType,
		"case_id":               caseID,
		"source_routine_id":     sourceRoutineID,
		"source_routine_run_id": sourceRoutineRunID,
		"workspace_id":          wsID,
		"derived_from":          derivedFrom,
		"hub_path":              "/hub",
	}, nil
}
