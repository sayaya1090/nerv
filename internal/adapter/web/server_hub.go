package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func (s *Server) handleSecureHub(w http.ResponseWriter, r *http.Request) {
	if priv := s.authenticate(r); priv != privSecureManager && priv != privSecureViewer {
		writeJSONError(w, http.StatusForbidden, "secure hub requires secure zone access")
		return
	}
	s.serveHubForZone(w, r, zone.Secure, "", s.hubRole(r))
}

func (s *Server) handleOpenHub(w http.ResponseWriter, r *http.Request) {
	// SECURITY INVARIANT (WEB_UI.md §4.3): /api/open/hub reads ONLY ledger/open/global.jsonl!
	s.serveHubForZone(w, r, zone.Open, "", s.hubRole(r))
}

func (s *Server) handleHubSyncDocs(w http.ResponseWriter, r *http.Request) {
	if priv := s.authenticate(r); priv != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "manager privilege required to sync repository docs to hub")
		return
	}
	s.serveHubSyncDocs(w, r, zone.Secure, "", "operator")
}

func (s *Server) serveHubSyncDocs(w http.ResponseWriter, r *http.Request, defaultZone zone.Zone, workspaceID, actorID string) {
	var req struct {
		RepoID string `json:"repo_id"`
		Zone   string `json:"zone"`
	}
	if r.Body != nil {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "cannot read request body")
			return
		}
		if strings.TrimSpace(string(raw)) != "" {
			if err := json.Unmarshal(raw, &req); err != nil {
				writeJSONError(w, http.StatusBadRequest, "invalid JSON body")
				return
			}
		}
	}
	targetZone := defaultZone
	if zStr := strings.TrimSpace(req.Zone); zStr != "" {
		if zStr == string(zone.Open) {
			targetZone = zone.Open
		} else if zStr == string(zone.Secure) {
			if defaultZone != zone.Secure {
				writeJSONError(w, http.StatusForbidden, "cannot sync into secure zone from open session")
				return
			}
			targetZone = zone.Secure
		} else {
			writeJSONError(w, http.StatusBadRequest, "invalid zone")
			return
		}
	}

	var repoIDs []string
	if rid := strings.TrimSpace(req.RepoID); rid != "" {
		if workspaceID != "" {
			ws, ok := s.svc.Workspace(workspaceID)
			if !ok || !slices.Contains(ws.Repositories, rid) {
				writeJSONError(w, http.StatusForbidden, "repository outside workspace")
				return
			}
		}
		repoIDs = []string{rid}
	} else if workspaceID != "" {
		if ws, ok := s.svc.Workspace(workspaceID); ok {
			repoIDs = append(repoIDs, ws.Repositories...)
		}
	} else {
		repoIDs = s.svc.ConfiguredRepoIDs(targetZone)
	}

	merged := app.HubDocSyncResult{
		Published: []string{},
		Skipped:   []string{},
	}
	for _, rid := range repoIDs {
		repoPath := s.svc.ConfiguredRepoPath(targetZone, rid)
		if repoPath == "" {
			continue
		}
		sub, err := s.svc.SyncRepoDocsToHub(r.Context(), targetZone, workspaceID, repoPath, "", actorID, nil)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		if sub.ManifestFound {
			merged.ManifestFound = true
		}
		merged.Published = append(merged.Published, sub.Published...)
		merged.Skipped = append(merged.Skipped, sub.Skipped...)
		merged.StaleMarked += sub.StaleMarked
	}
	writeNoStoreJSON(w, http.StatusOK, merged)
}

func (s *Server) workspaceArtifactScope(ctx context.Context, readerZone zone.Zone, workspaceID string) (wsCases, wsReleases, wsSeats map[string]bool) {
	wsCases = make(map[string]bool)
	wsReleases = make(map[string]bool)
	wsSeats = make(map[string]bool)
	if workspaceID == "" {
		return
	}
	if ws, ok := s.svc.Workspace(workspaceID); ok {
		for _, seatID := range ws.Seats {
			wsSeats[seatID] = true
		}
	}
	if cids, err := s.store.ListCases(ctx); err == nil {
		for _, cid := range cids {
			if cObj, lErr := s.svc.LoadCase(ctx, cid); lErr == nil && cObj != nil && cObj.WorkspaceID == workspaceID {
				wsCases[cid] = true
			}
		}
	}
	if rels, err := s.svc.ListReleases(ctx, zone.Secure); err == nil {
		for id, rel := range rels {
			if rel.WorkspaceID == workspaceID {
				wsReleases[id] = true
				continue
			}
			if rel.WorkspaceID == "" {
				if rel.ProjectID != "" {
					if p, ok := s.svc.GetProject(rel.ProjectID, zone.Secure); ok && p.WorkspaceID == workspaceID {
						wsReleases[id] = true
						continue
					}
				}
				for _, cid := range rel.IncludedCases {
					if wsCases[cid] {
						wsReleases[id] = true
						break
					}
				}
			}
		}
	}
	return
}

func matchesWorkspaceReleaseURI(uri string, wsReleases map[string]bool) bool {
	rest, ok := strings.CutPrefix(strings.TrimSpace(uri), "releases/")
	if !ok || rest == "" {
		return false
	}
	if idx := strings.IndexByte(rest, '@'); idx >= 0 {
		rest = rest[:idx]
	}
	if wsReleases[rest] {
		return true
	}
	for relID := range wsReleases {
		if relID != "" && strings.HasPrefix(rest, relID+"/") {
			return true
		}
	}
	return false
}

func artifactBelongsToWorkspace(rec port.ArtifactRecord, workspaceID string, wsCases, wsReleases, wsSeats map[string]bool) bool {
	if rec.WorkspaceID != "" {
		return rec.WorkspaceID == workspaceID
	}
	if rec.SourceCaseID != "" {
		return wsCases[rec.SourceCaseID]
	}
	if matchesWorkspaceReleaseURI(rec.ArtifactURI, wsReleases) {
		return true
	}
	for _, ref := range rec.DerivedFrom {
		if matchesWorkspaceReleaseURI(ref, wsReleases) {
			return true
		}
	}
	if strings.HasPrefix(rec.ArtifactURI, "releases/") {
		return false
	}
	return rec.ProducerSeat != "" && wsSeats[rec.ProducerSeat]
}

func (s *Server) hubRole(r *http.Request) zone.CallerRole {
	if s.authenticate(r) == privSecureManager {
		return zone.RoleNodeAdmin
	}
	return zone.RoleViewer
}

func (s *Server) serveHubForZone(w http.ResponseWriter, r *http.Request, readerZone zone.Zone, workspaceID string, role zone.CallerRole) {
	q := r.URL.Query()
	if s.svc.Artifacts() == nil {
		if q.Has("okf_export") {
			writeJSONError(w, 404, "document not found")
			return
		}
		writeETagJSON(w, r, map[string]any{"zone": readerZone, "artifacts": []any{}, "knowledge": []any{}})
		return
	}
	list, err := s.svc.Artifacts().ListVisible(r.Context(), readerZone)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tainted, scanErr := s.svc.TransitiveTaintedArtifacts(r.Context(), readerZone)
	if scanErr != nil {
		writeJSONError(w, 500, "cannot read artifact lineage")
		return
	}
	if workspaceID != "" {
		wsCases, wsReleases, wsSeats := s.workspaceArtifactScope(r.Context(), readerZone, workspaceID)
		list = slices.DeleteFunc(list, func(rec port.ArtifactRecord) bool {
			return !artifactBelongsToWorkspace(rec, workspaceID, wsCases, wsReleases, wsSeats)
		})
	}
	view := s.svc.ProjectHubKnowledge(r.Context(), list, readerZone, workspaceID, role, tainted)
	if q.Has("okf_export") {
		filename, content, ok := view.Export(q.Get("okf_export"))
		if !ok {
			writeJSONError(w, 404, "document not found")
			return
		}
		writeNoStoreJSON(w, 200, map[string]string{"filename": filename, "content": content})
		return
	}
	if q.Get("knowledge") == "1" {
		writeNoStoreJSON(w, 200, map[string]any{"zone": readerZone, "knowledge": view.Items})
		return
	}
	list = view.Records
	visible := map[string]bool{}
	for _, rec := range list {
		visible[fmt.Sprintf("%s@v%d", rec.ArtifactURI, rec.Version)] = true
	}
	declassSourceByID := make(map[string]string)
	if readerZone == zone.Secure {
		if evs, rErr := s.store.ReadGlobal(r.Context(), zone.Secure, zone.Secure, 0); rErr == nil {
			for _, ev := range evs {
				if ev.Type != ledger.ArtifactDeclassified {
					continue
				}
				var rec struct {
					DeclassID string `json:"declass_id"`
					SourceURI string `json:"source_uri"`
				}
				if json.Unmarshal(ev.Data, &rec) == nil && rec.DeclassID != "" && rec.SourceURI != "" {
					declassSourceByID[rec.DeclassID] = rec.SourceURI
				}
			}
		}
	}
	type hubItem struct {
		port.ArtifactRecord
		Tainted             bool   `json:"tainted"`
		DeclassifiedFromURI string `json:"declassified_from_uri,omitempty"`
	}
	var openHiddenCaseIDs []string
	openHiddenCaseSet := make(map[string]bool)
	if readerZone == zone.Open {
		if cids, cErr := s.store.ListCases(r.Context()); cErr == nil {
			for _, cid := range cids {
				if cObj, lErr := s.svc.LoadCase(r.Context(), cid); lErr != nil || cObj.Zone != zone.Open {
					openHiddenCaseIDs = append(openHiddenCaseIDs, cid)
					openHiddenCaseSet[cid] = true
				}
			}
			slices.SortFunc(openHiddenCaseIDs, func(a, b string) int {
				if len(a) != len(b) {
					return len(b) - len(a)
				}
				return strings.Compare(a, b)
			})
		}
	}
	previewReader, hasFastPreview := s.svc.Artifacts().(interface {
		ReadRecordPreview(rec port.ArtifactRecord, maxBytes int) (string, error)
	})
	const maxPreviewBytes = 8192
	out := make([]hubItem, 0, len(list))
	for _, rec := range list {
		key := fmt.Sprintf("%s@v%d", rec.ArtifactURI, rec.Version)
		if rec.Content == "" && !strings.HasPrefix(rec.ArtifactURI, "okf/") {
			if hasFastPreview {
				if preview, pErr := previewReader.ReadRecordPreview(rec, maxPreviewBytes); pErr == nil && preview != "" {
					rec.Content = preview
				}
			} else if bodyBytes, _, cErr := s.svc.Artifacts().ReadContent(r.Context(), readerZone, key); cErr == nil && len(bodyBytes) > 0 {
				if len(bodyBytes) > maxPreviewBytes {
					rec.Content = string(bodyBytes[:maxPreviewBytes]) + "\n… (생략)"
				} else {
					rec.Content = string(bodyBytes)
				}
			}
		}
		if readerZone == zone.Open {
			if rec.SourceCaseID != "" && openHiddenCaseSet[rec.SourceCaseID] {
				rec.SourceCaseID = ""
			}
			if strings.HasPrefix(rec.ArtifactURI, "releases/") && rec.Content != "" && len(openHiddenCaseIDs) > 0 {
				for _, hiddenCID := range openHiddenCaseIDs {
					rec.Content = strings.ReplaceAll(rec.Content, hiddenCID, "—")
				}
			}
		}
		var declassSrc string
		if readerZone == zone.Secure && rec.DeclassifiedFromDeclass != "" {
			declassSrc = declassSourceByID[rec.DeclassifiedFromDeclass]
			if !visible[declassSrc] && (workspaceID != "" || strings.HasPrefix(declassSrc, "okf/")) {
				declassSrc = ""
			}
		}
		out = append(out, hubItem{
			ArtifactRecord:      rec,
			Tainted:             tainted[key],
			DeclassifiedFromURI: declassSrc,
		})
	}
	slices.SortStableFunc(out, func(a, b hubItem) int {
		if !a.PublishedAt.Equal(b.PublishedAt) {
			if a.PublishedAt.After(b.PublishedAt) {
				return -1
			}
			return 1
		}
		if a.Version != b.Version {
			return b.Version - a.Version
		}
		return strings.Compare(b.ArtifactURI, a.ArtifactURI)
	})
	resp := map[string]any{"zone": readerZone, "artifacts": out, "knowledge": view.Items}
	if readerZone == zone.Secure {
		var secCases []string
		if cids, cErr := s.store.ListCases(r.Context()); cErr == nil {
			for _, cid := range cids {
				if cObj, lErr := s.svc.LoadCase(r.Context(), cid); lErr == nil && cObj.Zone == zone.Secure && cObj.State != caseflow.Closed && (workspaceID == "" || cObj.WorkspaceID == workspaceID) {
					secCases = append(secCases, cObj.ID)
				}
			}
			slices.Sort(secCases)
		}
		resp["cases"] = secCases
		resp["deployment_tier"] = s.svc.DeploymentTier()
	}
	writeETagJSON(w, r, resp)
}
