package web

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/port"
)

const genericStagesPath = "/api/generic-stages"

func genericStageWithoutWorkspace(*Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { writeJSONError(w, 400, "workspace required") }
}

func (s *Server) genericStage(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	ws := wc.current.ID
	if err != nil || ws == "" || !wc.isSecure() || len(r.Header.Values("X-Nerv-Workspace")) > 1 || q.Has("workspace_id") && q.Get("workspace_id") != ws || q.Has("zone") && q.Get("zone") != "secure" {
		writeJSONError(w, 400, "invalid stage scope")
		return
	}
	for k, v := range q {
		if len(v) != 1 || k != "zone" && k != "workspace_id" && !(r.Method == "GET" && k == "id") {
			writeJSONError(w, 400, "invalid stage query")
			return
		}
	}
	var cmd delivery.GenericCommand
	if r.Method != "GET" {
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
		dec.DisallowUnknownFields()
		if dec.Decode(&cmd) != nil || dec.Decode(new(any)) != io.EOF {
			writeNoStoreJSON(w, 400, map[string]string{"error": "invalid generic command", "code": "invalid_generic_command"})
			return
		}
	}
	// Serialize grant checks and ledger writes with disable/unregister.
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	scope := port.FeatureScope{Node: s.settingsNode(), Zone: wc.zone, Workspace: ws}
	owner := s.packageOwners[genericStagesPath]
	authorized := func() bool {
		_, rev := s.packageAccessLocked(r, scope, owner)
		return rev != "" && wc.isAdmin()
	}
	if owner != "" {
		if r.Method == "GET" && !authorized() {
			writeJSONError(w, 403, "package unavailable")
			return
		}
	} else if store, ok := s.store.(port.FeatureSettingsStore); ok {
		_, policy, policyErr := s.readPolicy(r.Context())
		if policyErr != nil {
			settingsError(w, policyErr)
			return
		}
		for _, entry := range policy {
			if entry.CommandPath == genericStagesPath {
				writeJSONError(w, 403, "package unavailable")
				return
			}
		}
		// A restart without the module must not expose managed records through v1.
		saved, err := store.ReadFeatures(r.Context(), scope)
		if err != nil {
			writeJSONError(w, 503, "settings unavailable")
			return
		}
		for _, feature := range saved.Features {
			if feature.CommandPath == genericStagesPath {
				writeJSONError(w, 403, "package unavailable")
				return
			}
		}
	}
	var state delivery.GenericStage
	if r.Method == "GET" {
		if !q.Has("id") {
			stages, loadErr := s.svc.ListGenericStages(r.Context(), ws)
			if loadErr != nil {
				writeJSONError(w, 500, "stage storage unavailable")
				return
			}
			writeNoStoreJSON(w, 200, map[string]any{"contract_version": 1, "workspace_id": ws, "stages": stages})
			return
		}
		if q.Get("id") == "" {
			writeJSONError(w, 400, "id required")
			return
		}
		state, _, err = s.svc.GenericStage(r.Context(), ws, q.Get("id"))
		if err == nil && state.Revision == 0 {
			writeNoStoreJSON(w, 404, map[string]string{"error": "stage not found", "code": "generic_stage_not_found"})
			return
		}
	} else {
		if owner != "" {
			state, err = s.svc.ChangePackageStage(r.Context(), ws, s.webActorID(r), cmd, authorized)
		} else {
			state, err = s.svc.ChangeGenericStage(r.Context(), ws, s.webActorID(r), cmd)
		}
	}
	switch {
	case err == nil:
		writeNoStoreJSON(w, 200, state)
	case errors.Is(err, delivery.ErrStageInvalid):
		writeNoStoreJSON(w, 400, map[string]string{"error": "invalid generic command", "code": "invalid_generic_command"})
	case errors.Is(err, delivery.ErrStageRevision):
		writeNoStoreJSON(w, 409, map[string]any{"error": "stage revision changed", "code": "revision_conflict", "current_revision": state.Revision})
	case errors.Is(err, port.ErrLedgerSeqConflict):
		writeNoStoreJSON(w, 409, map[string]string{"error": "ledger changed", "code": "revision_conflict"})
	case errors.Is(err, delivery.ErrStageConflict):
		writeNoStoreJSON(w, 409, map[string]string{"error": "stage gate conflict", "code": "stage_conflict"})
	case errors.Is(err, app.ErrCapabilityDenied):
		writeJSONError(w, 403, "stage unavailable")
	default:
		writeJSONError(w, 500, "stage storage unavailable")
	}
}
