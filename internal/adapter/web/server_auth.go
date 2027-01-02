package web

import (
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const maxWebJSONBodyBytes = 1 << 20 // 1 MiB

func decodeRequiredJSONBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	if r.Body == nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebJSONBodyBytes))
	if err != nil {
		writeJSONDecodeError(w, err)
		return false
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	return true
}

func decodeOptionalJSONBody(w http.ResponseWriter, r *http.Request, dst any) error {
	if r.Body == nil {
		return nil
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebJSONBodyBytes))
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil
	}
	return json.Unmarshal(raw, dst)
}

func writeJSONDecodeError(w http.ResponseWriter, err error) {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "JSON request body exceeds 1MiB limit")
		return
	}
	writeJSONError(w, http.StatusBadRequest, "invalid JSON body")
}

func writeConnectorError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	msg := "external connector request failed"
	switch {
	case errors.Is(err, port.ErrInvalidWebhookSignature):
		status = http.StatusUnauthorized
		msg = "invalid or expired webhook signature"
	case errors.Is(err, app.ErrWebhookReplayDetected):
		status = http.StatusConflict
		msg = "duplicate webhook delivery rejected"
	case errors.Is(err, app.ErrWebhookDeliveryInFlight):
		status = http.StatusConflict
		msg = "webhook delivery is already being processed"
	case errors.Is(err, app.ErrWebhookReplayStoreCorrupt), errors.Is(err, app.ErrWebhookLeaseUnavailable):
		status = http.StatusInternalServerError
		msg = "webhook replay protection store unavailable"
	case errors.Is(err, app.ErrConnectorNotConfigured):
		status = http.StatusNotFound
		msg = "external connector is not configured"
	case errors.Is(err, zone.ErrZoneWriteDownDenied):
		status = http.StatusForbidden
		msg = "zone write-down denied"
	case errors.Is(err, app.ErrSecurePublicPushBlocked):
		status = http.StatusForbidden
		msg = "secure connector push to public external host is blocked"
	case errors.Is(err, app.ErrTierForbidsExternalConnect),
		errors.Is(err, app.ErrTierForbidsOpenZone),
		errors.Is(err, app.ErrCrossZoneIDCollision):
		status = http.StatusForbidden
		msg = "blocked by deployment_tier or zone isolation policy"
	case errors.Is(err, app.ErrWebhookWorkspaceForbidden):
		status = http.StatusForbidden
		msg = "connector is not bound to the requested workspace"
	case errors.Is(err, app.ErrWebhookZoneForbidden):
		status = http.StatusForbidden
		msg = "connector is not allowed to create cases in the requested zone"
	case errors.Is(err, app.ErrWebhookCaseInvalidPayload):
		status = http.StatusBadRequest
		msg = err.Error()
	}
	writeJSONError(w, status, msg)
}

func (s *Server) extractRequestCredential(r *http.Request) string {
	cand := strings.TrimSpace(r.Header.Get("X-Nerv-Token"))
	if cand == "" {
		if bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
			cand = strings.TrimSpace(bearer)
		}
	}
	if cand == "" {
		if c, err := r.Cookie(sessionCookieName); err == nil {
			cand = strings.TrimSpace(c.Value)
		}
	}
	return cand
}

// webActorID builds a non-secret audit actor identifier (`web:tok_<sha256[:8]>`) so ledger records
// distinguish which session token performed a web mutation without exposing the raw token.
func (s *Server) webActorID(r *http.Request) string {
	if session := requestSession(r); session != nil {
		return session.grant.actor()
	}
	cred := s.extractRequestCredential(r)
	if cred == "" {
		return "web"
	}
	sum := sha256.Sum256([]byte(cred))
	return "web:tok_" + hex.EncodeToString(sum[:])[:8]
}

func (s *Server) authenticate(r *http.Request) authPrivilege {
	if session := requestSession(r); session != nil {
		if session.grant.Role == "admin" {
			return privSecureManager
		}
		if session.grant.Scope == zone.Secure {
			return privSecureViewer
		}
		return privOpenOnly
	}
	cand := s.extractRequestCredential(r)
	if cand == "" && s.validModuleCookie(r) {
		return privSecureManager
	}
	if cand == "" {
		return privUnauthenticated
	}
	if len(cand) == len(s.secureToken) && subtle.ConstantTimeCompare([]byte(cand), []byte(s.secureToken)) == 1 {
		return privSecureManager
	}
	if len(cand) == len(s.openToken) && subtle.ConstantTimeCompare([]byte(cand), []byte(s.openToken)) == 1 {
		return privOpenOnly
	}
	return privUnauthenticated
}

func (s *Server) authorizeZoneParam(w http.ResponseWriter, r *http.Request) (zone.Zone, bool) {
	priv := s.authenticate(r)
	raw := strings.TrimSpace(r.URL.Query().Get("zone"))
	if raw == "" {
		if priv == privOpenOnly {
			return zone.Open, true
		}
		return zone.Secure, true
	}
	z := zone.Zone(raw)
	if !z.Valid() {
		writeJSONError(w, http.StatusBadRequest, "invalid zone parameter")
		return "", false
	}
	if priv == privOpenOnly && z != zone.Open {
		writeJSONError(w, http.StatusForbidden, "open-scoped token cannot read secure zone")
		return "", false
	}
	return z, true
}

func (s *Server) isAllowedHost(hostHeader string) bool {
	h := normalizeHostOnly(hostHeader)
	return h != "" && s.allowedHosts[h]
}

func normalizeHostOnly(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if h, _, err := net.SplitHostPort(trimmed); err == nil {
		return strings.ToLower(strings.Trim(h, "[]"))
	}
	return strings.ToLower(strings.Trim(trimmed, "[]"))
}

func (s *Server) matchesOriginHost(r *http.Request, u *url.URL) bool {
	if u == nil || u.Host == "" {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	// Support loopback HTTPS terminators (e.g. Tailscale Serve) that rewrite r.Host to 127.0.0.1:<port>
	// while forwarding the browser's `Origin: https://<allowed-host>` header, strictly when the operator
	// explicitly allowlisted `<allowed-host>` via Config.AllowedHosts (`-allow-hosts`).
	if u.Scheme == "https" && s.explicitAllowedHosts[normalizeHostOnly(u.Host)] {
		return true
	}
	return false
}

func (s *Server) checkOrigin(r *http.Request) bool {
	if sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); sfs != "" && sfs != "same-origin" && sfs != "none" {
		return false
	}
	orig := strings.TrimSpace(r.Header.Get("Origin"))
	hasExplicitHeaderAuth := strings.TrimSpace(r.Header.Get("X-Nerv-Token")) != "" ||
		strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ")
	if orig == "" {
		// Cookie-authenticated browser mutations MUST supply a matching Origin header (CSRF guard)!
		return hasExplicitHeaderAuth
	}
	u, err := url.Parse(orig)
	if err != nil || u.Host == "" {
		return false
	}
	return s.matchesOriginHost(r, u)
}

func isMutatingMethod(m string) bool {
	return m == http.MethodPost || m == http.MethodPut || m == http.MethodDelete || m == http.MethodPatch
}

func randomHexToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

func writeNoStoreJSON(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

// writeETagJSON serializes body as JSON, computes a content-hash ETag, and
// responds with 304 Not Modified when the request's If-None-Match matches.
func writeETagJSON(w http.ResponseWriter, r *http.Request, body any) {
	writeEncodedETagJSON(w, r, body, false)
}

func writeReleaseJSON(w http.ResponseWriter, r *http.Request, body any) {
	w.Header().Add("Vary", "Accept-Encoding")
	writeEncodedETagJSON(w, r, body, acceptsReleaseGzip(r.Header.Values("Accept-Encoding")))
}

func acceptsReleaseGzip(values []string) bool {
	for _, value := range values {
		for _, coding := range strings.Split(value, ",") {
			name, param, hasParam := strings.Cut(coding, ";")
			if !strings.EqualFold(strings.TrimSpace(name), "gzip") {
				continue
			}
			if !hasParam {
				return true
			}
			key, val, ok := strings.Cut(param, "=")
			q, err := strconv.ParseFloat(strings.TrimSpace(val), 64)
			return ok && strings.EqualFold(strings.TrimSpace(key), "q") && err == nil && q > 0 && q <= 1
		}
	}
	return false
}

func writeEncodedETagJSON(w http.ResponseWriter, r *http.Request, body any, compress bool) {
	raw, err := json.Marshal(body)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	sum := sha256.Sum256(raw)
	etag := `W/"` + hex.EncodeToString(sum[:16]) + `"`
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("ETag", etag)
	if r != nil && etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if compress && len(raw) >= 4096 {
		w.Header().Set("Content-Encoding", "gzip")
		zw, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
		_, _ = zw.Write(append(raw, '\n'))
		_ = zw.Close()
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
	_, _ = w.Write([]byte{'\n'})
}

func etagMatches(ifNoneMatch, etag string) bool {
	ifNoneMatch = strings.TrimSpace(ifNoneMatch)
	if ifNoneMatch == "" || etag == "" {
		return false
	}
	if ifNoneMatch == "*" {
		return true
	}
	norm := func(s string) string {
		s = strings.TrimSpace(s)
		if strings.HasPrefix(s, "W/") || strings.HasPrefix(s, "w/") {
			s = strings.TrimSpace(s[2:])
		}
		return s
	}
	target := norm(etag)
	for _, part := range strings.Split(ifNoneMatch, ",") {
		if norm(part) == target {
			return true
		}
	}
	return false
}

func writeJSONError(w http.ResponseWriter, code int, msg string) {
	writeNoStoreJSON(w, code, map[string]any{"error": msg})
}
