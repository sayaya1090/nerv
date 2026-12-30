package app

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func (s *Service) mcpHubArtifactInWorkspace(ctx context.Context, z zone.Zone, wsID string, rec port.ArtifactRecord, wsCases, wsReleases, wsSeats map[string]bool) bool {
	if rec.WorkspaceID != "" {
		return rec.WorkspaceID == wsID
	}
	if rec.SourceCaseID != "" {
		return wsCases[rec.SourceCaseID]
	}
	if strings.HasPrefix(rec.ArtifactURI, "releases/") {
		rest := strings.TrimPrefix(rec.ArtifactURI, "releases/")
		for rid := range wsReleases {
			if rest == rid || strings.HasPrefix(rest, rid+"/") || strings.HasPrefix(rest, rid+"@") {
				return true
			}
		}
		return false
	}
	return rec.ProducerSeat != "" && wsSeats[rec.ProducerSeat]
}

func (s *Service) mcpHubWorkspaceSets(ctx context.Context, z zone.Zone, wsID string) (map[string]bool, map[string]bool, map[string]bool) {
	wsCases := make(map[string]bool)
	wsReleases := make(map[string]bool)
	wsSeats := make(map[string]bool)
	if ws, ok := s.Workspace(wsID); ok {
		for _, sid := range ws.Seats {
			if clean := strings.TrimSpace(sid); clean != "" {
				wsSeats[clean] = true
			}
		}
	}
	if s.store != nil {
		if cids, err := s.store.ListCases(ctx); err == nil {
			for _, cid := range cids {
				if c, err := s.LoadCase(ctx, cid); err == nil && c != nil && c.WorkspaceID == wsID {
					wsCases[c.ID] = true
				}
			}
		}
	}
	if rels, err := s.ListReleases(ctx, z); err == nil {
		for _, rel := range rels {
			if rel.WorkspaceID == wsID {
				wsReleases[rel.ReleaseID] = true
			}
		}
	}
	return wsCases, wsReleases, wsSeats
}

func (s *Service) mcpHubOverview(ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error) {
	var a struct {
		ArtifactURI string `json:"artifact_uri"`
		WorkspaceID string `json:"workspace_id"`
		Query       string `json:"query"`
	}
	if len(args) > 0 {
		_ = json.Unmarshal(args, &a)
	}
	z := st.Zone
	wsScope, role, scoped := s.mcpScopedWorkspace(ctx)
	wsFilter := strings.TrimSpace(a.WorkspaceID)
	if scoped {
		wsFilter = wsScope.ID
	}
	if s.Artifacts() == nil {
		if strings.TrimSpace(a.ArtifactURI) != "" {
			return nil, fmt.Errorf("artifact %q not found", strings.TrimSpace(a.ArtifactURI))
		}
		return map[string]any{
			"zone":      string(z),
			"count":     0,
			"artifacts": []any{},
		}, nil
	}

	list, err := s.Artifacts().ListVisible(ctx, z)
	if err != nil {
		return nil, err
	}
	tainted, err := s.TransitiveTaintedArtifacts(ctx, z)
	if err != nil {
		return nil, err
	}
	var wsCases, wsReleases, wsSeats map[string]bool
	if wsFilter != "" {
		wsCases, wsReleases, wsSeats = s.mcpHubWorkspaceSets(ctx, z, wsFilter)
	}

	visible := make([]port.ArtifactRecord, 0, len(list))
	for _, rec := range list {
		if z == zone.Open && rec.OriginZone != zone.Open {
			continue
		}
		if wsFilter != "" && !s.mcpHubArtifactInWorkspace(ctx, z, wsFilter, rec, wsCases, wsReleases, wsSeats) {
			continue
		}
		visible = append(visible, rec)
	}

	view := s.ProjectHubKnowledge(ctx, visible, z, wsFilter, role, tainted)
	visible = view.Records
	if wantRaw := strings.TrimSpace(a.ArtifactURI); wantRaw != "" {
		wantBase := wantRaw
		wantVer := 0
		if idx := strings.LastIndex(wantRaw, "@v"); idx > 0 {
			wantBase = wantRaw[:idx]
			_, _ = fmt.Sscanf(wantRaw[idx+2:], "%d", &wantVer)
		}
		var matched *port.ArtifactRecord
		var versions []int
		for i := range visible {
			rec := visible[i]
			if rec.ArtifactURI != wantBase {
				continue
			}
			versions = append(versions, rec.Version)
			if wantVer > 0 {
				if rec.Version == wantVer {
					cp := rec
					matched = &cp
				}
			} else if matched == nil || rec.Version > matched.Version {
				cp := rec
				matched = &cp
			}
		}
		if matched == nil {
			if z == zone.Open && !strings.HasPrefix(wantBase, "okf/") {
				if secList, sErr := s.Artifacts().ListVisible(ctx, zone.Secure); sErr == nil {
					for _, rec := range secList {
						if rec.ArtifactURI == wantBase && (wantVer == 0 || rec.Version == wantVer) {
							return nil, zone.ErrZoneWriteDownDenied
						}
					}
				}
			}
			return nil, fmt.Errorf("artifact %q not found", wantRaw)
		}
		slices.Sort(versions)
		key := fmt.Sprintf("%s@v%d", matched.ArtifactURI, matched.Version)
		content := matched.Content
		if content == "" && !strings.HasPrefix(wantBase, "okf/") {
			if bodyBytes, _, cErr := s.Artifacts().ReadContent(ctx, z, key); cErr == nil && len(bodyBytes) > 0 {
				content = string(bodyBytes)
			}
		}
		const maxContentBytes = 16384
		if len(content) > maxContentBytes {
			content = content[:maxContentBytes] + "\n\n... (truncated)"
		}
		res := map[string]any{
			"artifact_ref":  key,
			"artifact_uri":  matched.ArtifactURI,
			"version":       matched.Version,
			"versions":      versions,
			"title":         matched.Title,
			"kind":          matched.Kind,
			"origin_zone":   string(matched.OriginZone),
			"workspace_id":  matched.WorkspaceID,
			"producer_seat": matched.ProducerSeat,
			"tainted":       tainted[key],
			"stale":         matched.Stale,
			"derived_from":  matched.DerivedFrom,
			"sha256":        matched.SHA256,
			"content":       content,
		}
		if item := view.byURI[key]; item != nil {
			res["knowledge"] = item
		}
		if z == zone.Secure || matched.OriginZone == zone.Open {
			res["source_case_id"] = matched.SourceCaseID
			if matched.SourceRoutineID != "" {
				res["source_routine_id"] = matched.SourceRoutineID
			}
			if matched.SourceRoutineRunID != "" {
				res["source_routine_run_id"] = matched.SourceRoutineRunID
			}
		}
		return res, nil
	}

	q := strings.ToLower(strings.TrimSpace(a.Query))
	type artifactSummary struct {
		ArtifactRef        string   `json:"artifact_ref"`
		ArtifactURI        string   `json:"artifact_uri"`
		Version            int      `json:"version"`
		Title              string   `json:"title"`
		Kind               string   `json:"kind,omitempty"`
		OriginZone         string   `json:"origin_zone"`
		WorkspaceID        string   `json:"workspace_id,omitempty"`
		SourceCaseID       string   `json:"source_case_id,omitempty"`
		SourceRoutineID    string   `json:"source_routine_id,omitempty"`
		SourceRoutineRunID string   `json:"source_routine_run_id,omitempty"`
		ProducerSeat       string   `json:"producer_seat,omitempty"`
		Tainted            bool     `json:"tainted,omitempty"`
		Stale              bool     `json:"stale,omitempty"`
		DerivedFrom        []string `json:"derived_from,omitempty"`
	}
	out := make([]artifactSummary, 0, len(visible))
	for _, rec := range visible {
		key := fmt.Sprintf("%s@v%d", rec.ArtifactURI, rec.Version)
		if q != "" {
			hay := strings.ToLower(key + " " + rec.Title + " " + rec.Kind + " " + rec.SourceCaseID + " " + rec.SourceRoutineID + " " + rec.SourceRoutineRunID + " " + rec.ProducerSeat)
			if item := view.byURI[key]; item != nil {
				hay += " " + strings.ToLower(strings.Join([]string{item.Type, item.Status, item.ReleaseID, item.Candidate, strings.Join(item.Cases, " ")}, " "))
				for _, value := range item.Fields {
					hay += " " + strings.ToLower(value)
				}
			}
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, artifactSummary{
			ArtifactRef:        key,
			ArtifactURI:        rec.ArtifactURI,
			Version:            rec.Version,
			Title:              rec.Title,
			Kind:               rec.Kind,
			OriginZone:         string(rec.OriginZone),
			WorkspaceID:        rec.WorkspaceID,
			SourceCaseID:       rec.SourceCaseID,
			SourceRoutineID:    rec.SourceRoutineID,
			SourceRoutineRunID: rec.SourceRoutineRunID,
			ProducerSeat:       rec.ProducerSeat,
			Tainted:            tainted[key],
			Stale:              rec.Stale,
			DerivedFrom:        rec.DerivedFrom,
		})
	}
	slices.SortFunc(out, func(a, b artifactSummary) int {
		if c := strings.Compare(a.ArtifactURI, b.ArtifactURI); c != 0 {
			return c
		}
		return b.Version - a.Version
	})
	if len(out) > 60 {
		out = out[:60]
	}
	return map[string]any{
		"zone":      string(z),
		"count":     len(out),
		"artifacts": out,
	}, nil
}
