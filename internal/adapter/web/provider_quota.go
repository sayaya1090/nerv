package web

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/telemetry"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type providerQuota struct {
	Status     string                `json:"status"`
	Source     *string               `json:"source"`
	ObservedAt *time.Time            `json:"observed_at"`
	Stale      bool                  `json:"stale"`
	CanRefresh bool                  `json:"can_refresh"`
	RetryAt    *time.Time            `json:"retry_at"`
	Windows    []port.ProviderWindow `json:"windows"`
}
type quotaAgent struct {
	telemetry.DelegateStatus
	RuntimeID     string        `json:"runtime_id"`
	ProviderQuota providerQuota `json:"provider_quota"`
	reader        port.ProviderQuotaReader
	binding       string
}

type providerQuotaCache struct {
	mu      sync.Mutex
	entries map[string]*quotaEntry
}
type quotaEntry struct {
	quota   providerQuota
	pending chan struct{}
	updated time.Time
}

const (
	quotaTTL       = 5 * time.Minute
	quotaRetention = 24 * time.Hour
)

func (c *providerQuotaCache) snapshot(id string, now time.Time) providerQuota {
	c.mu.Lock()
	defer c.mu.Unlock()
	q := providerQuota{Status: "unknown", Windows: []port.ProviderWindow{}}
	if e := c.entries[id]; e != nil && (e.pending != nil || now.Sub(e.updated) < quotaRetention) {
		q = e.quota
	}
	if q.ObservedAt != nil && !now.Before(q.ObservedAt.Add(quotaTTL)) {
		q.Stale = true
	}
	if q.RetryAt != nil && !now.Before(*q.RetryAt) {
		q.RetryAt = nil
	}
	return q
}

// Keep quota separate from persisted health. A runtime may have provisioned
// seats but no health events yet. One delegate binding gets one row per zone.
func (s *Server) quotaAgents(z zone.Zone, ws *workspace.Workspace, seats map[string]archetype.Seat, fleet []telemetry.DelegateStatus, operate bool) []quotaAgent {
	wsID := ""
	if ws != nil {
		wsID = ws.ID
	}
	type key struct {
		zone zone.Zone
		name string
	}
	visible := map[key]archetype.Seat{}
	for _, id := range slices.Sorted(maps.Keys(seats)) {
		st := seats[id]
		if st.Delegate == "" || (z == zone.Open && st.Zone != zone.Open) || (ws != nil && !slices.Contains(ws.Seats, id)) {
			continue
		}
		k := key{st.Zone, st.Delegate}
		// Existing cards group seats by zone and delegate. If any seat uses a
		// gateway, do not attribute the host account's quota to the mixed row.
		if old, ok := visible[k]; !ok || (old.EndpointProfile == "" && st.EndpointProfile != "") ||
			(old.EndpointProfile == st.EndpointProfile && st.Model < old.Model) {
			visible[k] = st
		}
	}
	agents := make([]quotaAgent, 0, len(visible))
	appendAgent := func(st telemetry.DelegateStatus, eligible bool) {
		a := quotaAgent{DelegateStatus: st}
		if eligible && z == zone.Secure {
			a.reader = s.svc.QuotaReader(st.Zone, st.Delegate, st.Endpoint)
			if a.reader != nil {
				a.binding = a.reader.QuotaBinding()
			}
		}
		identity, _ := json.Marshal([]string{wsID, string(z), string(st.Zone), st.Delegate, st.Endpoint, st.Model, a.binding})
		sum := sha256.Sum256(identity)
		a.RuntimeID = fmt.Sprintf("rt_%x", sum[:16])
		q := s.quotas.snapshot(a.RuntimeID, time.Now())
		if a.binding == "" {
			q.Status = "unsupported"
		} else {
			q.Source = &a.Delegate
			q.CanRefresh = operate && q.Status != "unsupported"
		}
		a.ProviderQuota = q
		agents = append(agents, a)
	}
	for _, st := range fleet {
		k := key{st.Zone, st.Delegate}
		seat, ok := visible[k]
		if !ok && ws != nil {
			continue
		}
		appendAgent(st, ok && seat.EndpointProfile == "")
		delete(visible, k)
	}
	var missing []telemetry.DelegateStatus
	for _, seat := range visible {
		missing = append(missing, telemetry.DelegateStatus{
			Delegate: seat.Delegate, Zone: seat.Zone, Endpoint: seat.EndpointProfile,
			Model: seat.Model, Quota: telemetry.QuotaWindow{RemainingPct: -1},
		})
	}
	slices.SortFunc(missing, func(a, b telemetry.DelegateStatus) int {
		return strings.Compare(string(a.Zone)+":"+a.Delegate, string(b.Zone)+":"+b.Delegate)
	})
	for _, st := range missing {
		appendAgent(st, true)
	}
	return agents
}

func (s *Server) handleWorkspaceQuotaRefresh(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found")
	if ok {
		s.refreshQuota(w, r, &ws)
	}
}
func (s *Server) handleQuotaRefresh(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	if z != zone.Secure || s.authenticate(r) != privSecureManager {
		writeJSONError(w, 403, "operation not permitted")
		return
	}
	s.refreshQuota(w, r, nil)
}

func (s *Server) refreshQuota(w http.ResponseWriter, r *http.Request, ws *workspace.Workspace) {
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var req struct {
		ID string `json:"runtime_id"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	dec.DisallowUnknownFields()
	if media != "application/json" || dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF || strings.TrimSpace(req.ID) == "" {
		writeJSONError(w, 400, "invalid runtime_id")
		return
	}
	seats, err := s.svc.ListSeats(r.Context(), zone.Secure)
	if err != nil {
		writeJSONError(w, 500, "cannot read seats")
		return
	}
	fleet, err := s.svc.ListDelegateStatuses(r.Context(), zone.Secure)
	if err != nil {
		writeJSONError(w, 500, "cannot read runtimes")
		return
	}
	for _, a := range s.quotaAgents(zone.Secure, ws, seats, fleet, true) {
		if a.RuntimeID != req.ID {
			continue
		}
		if !a.ProviderQuota.CanRefresh {
			writeJSONError(w, 403, "refresh unavailable")
			return
		}
		q, wait := s.quotas.refresh(r.Context(), a)
		if r.Context().Err() != nil {
			return
		}
		if a.reader.QuotaBinding() != a.binding {
			writeJSONError(w, 404, "runtime not found")
			return
		}
		if wait > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
			writeJSONError(w, 429, "refresh throttled")
			return
		}
		q.CanRefresh = q.Status != "unsupported"
		q.Source = &a.Delegate
		writeNoStoreJSON(w, 200, map[string]any{"runtime_id": a.RuntimeID, "provider_quota": q})
		return
	}
	writeJSONError(w, 404, "runtime not found")
}

// A caller cancelling a request must not cancel another operator's shared read.
func (c *providerQuotaCache) refresh(ctx context.Context, a quotaAgent) (providerQuota, time.Duration) {
	c.mu.Lock()
	if c.entries == nil {
		c.entries = make(map[string]*quotaEntry)
	}
	e := c.entries[a.RuntimeID]
	if e == nil || (e.pending == nil && time.Since(e.updated) >= quotaRetention) {
		for id, old := range c.entries {
			if old.pending == nil && time.Since(old.updated) >= quotaRetention {
				delete(c.entries, id)
			}
		}
		e = &quotaEntry{quota: providerQuota{Status: "unknown", Windows: []port.ProviderWindow{}}}
		c.entries[a.RuntimeID] = e
	}
	if e.pending == nil {
		now := time.Now()
		if retry := e.quota.RetryAt; retry != nil && retry.After(now) {
			c.mu.Unlock()
			return providerQuota{}, retry.Sub(now)
		}
		e.pending = make(chan struct{})
		go func() {
			readCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			reading := a.reader.ReadProviderQuota(readCtx)
			sameBinding := a.reader.QuotaBinding() == a.binding
			if readCtx.Err() != nil {
				reading = port.QuotaReading{Status: "error"}
			}
			c.mu.Lock()
			defer c.mu.Unlock()
			if sameBinding {
				e.updated = time.Now().UTC()
				e.quota.apply(reading, e.updated)
			} else {
				delete(c.entries, a.RuntimeID)
			}
			close(e.pending)
			e.pending = nil
		}()
	}
	done := e.pending
	c.mu.Unlock()
	select {
	case <-ctx.Done():
		return providerQuota{}, 0
	case <-done:
		return c.snapshot(a.RuntimeID, time.Now()), 0
	}
}

func (q *providerQuota) apply(reading port.QuotaReading, now time.Time) {
	q.Status = reading.Status
	retry := now.Add(15 * time.Second)
	switch q.Status {
	case "ok", "unknown":
		q.Windows = reading.Windows
		if q.Windows == nil {
			q.Windows = []port.ProviderWindow{}
		}
		q.Stale = false
		q.ObservedAt = nil
		if q.Status == "ok" {
			q.ObservedAt = &now
		}
	case "unsupported":
		q.Stale = q.ObservedAt != nil
		q.RetryAt = nil
		return
	default:
		if q.Status != "auth_expired" && q.Status != "rate_limited" {
			q.Status = "error"
		}
		retry = now.Add(time.Minute)
		if q.ObservedAt == nil {
			q.Windows = []port.ProviderWindow{}
		}
		q.Stale = q.ObservedAt != nil
	}
	q.RetryAt = &retry
}
