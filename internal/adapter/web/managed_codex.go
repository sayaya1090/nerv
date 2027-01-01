package web

import (
	"net/http"

	"github.com/sayaya1090/nerv/internal/port"
)

func (s *Server) handleManagedCodex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, 403, "secure manager required")
		return
	}
	var req struct {
		port.ManagedBinding
		Action string `json:"action"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	result, err := s.svc.ManageOpenCodex(r.Context(), req.ManagedBinding, req.Action)
	if err != nil {
		writeJSONError(w, 400, err.Error())
		return
	}
	writeNoStoreJSON(w, 200, result)
}
