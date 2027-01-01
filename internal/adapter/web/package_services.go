package web

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"github.com/sayaya1090/nerv/sdk/pluginmanifest"
)

// Host-owned grants are scoped to a signed release, workspace and repository.
// Never deserialize grants or connector handles from a package or an API call.
type ServiceGrant struct {
	ManifestSHA256     string
	Operations         []string
	Publish, Subscribe []string
	Select             map[string]string
	Connector          ServiceConnector
}
type ServiceCall struct {
	Workspace, Repository, Actor, Consumer, Provider, Interface, Operation string
	Major, Number                                                          int
	Comment                                                                string
}

// ServiceConnector is a trusted host adapter. It owns credentials, destination
// and outbound policy. Execute must check live credentials and write policy
// at dispatch. Authorize returns an optional decision ID when approval is due.
type ServiceConnector interface {
	// Supports and AllowsPublicPush must be nonblocking, local policy checks.
	Supports(name string, major int, operation string) bool
	Authorize(context.Context, ServiceCall) (decisionID string, allowed bool)
	AllowsPublicPush() bool
	Execute(context.Context, ServiceCall) (ServiceResult, error)
}

// Only public normalized fields are serializable. No raw upstream response.
type ServiceResult struct {
	Number int    `json:"number,omitempty"`
	State  string `json:"state"`
}
type serviceScope struct{ workspace, repo string }
type servicePolicy struct {
	grants   map[string]ServiceGrant
	revision string
	seen     map[serviceEvent]bool
}
type serviceEvent struct{ source, topic, id string }

// ConfigureServices replaces the entire policy for a repository. A nil map
// disconnects it. Empty startup policy and restart both deny all operations.
func (s *Server) ConfigureServices(ws, repo string, grants map[string]ServiceGrant) error {
	w, ok := s.svc.Workspace(ws)
	if grants != nil && (!ok || ws == "" || repo == "" || !slices.Contains(w.Repositories, repo)) {
		return errors.New("repository_unavailable")
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	key := serviceScope{ws, repo}
	if s.servicePolicies == nil {
		s.servicePolicies = map[serviceScope]*servicePolicy{}
	}
	if grants == nil {
		delete(s.servicePolicies, key)
	} else {
		p := &servicePolicy{maps.Clone(grants), rand.Text(), map[serviceEvent]bool{}}
		for id, g := range p.grants {
			g.Operations = slices.Clone(g.Operations)
			g.Publish = slices.Clone(g.Publish)
			g.Subscribe = slices.Clone(g.Subscribe)
			g.Select = maps.Clone(g.Select)
			p.grants[id] = g
		}
		s.servicePolicies[key] = p
	}
	s.notifyCapabilityUpdated(CapabilityUpdated{"capability.updated", 1, "secure", ws, ""})
	return nil
}

func supportedServiceProfile(spec *pluginmanifest.Services, hasFrame bool) bool {
	if spec == nil || spec.Version != 1 || spec.Transport != "wasi-json" ||
		(spec.Storage != "" && spec.Storage != "none") {
		return false
	}
	if hasFrame {
		return spec.UI == "iframe"
	}
	return spec.UI == "" || spec.UI == "none"
}

func (s *Server) serviceGraphLocked(key serviceScope, entries policyMap) serviceGraph {
	out := serviceGraph{}
	pol := s.servicePolicies[key]
	w, ok := s.svc.Workspace(key.workspace)
	connected := ok && pol != nil && slices.Contains(w.Repositories, key.repo)
	for id, p := range s.packages {
		if p.external == nil {
			continue
		}
		e := entries[id]
		current := p.releases[e.Versions[key.workspace]]
		if current.external == nil || current.external.manifest.Services == nil {
			continue
		}
		ext := current.external
		spec := ext.manifest.Services
		n := serviceNode{spec: spec, version: ext.manifest.Version, pkg: current, epoch: e.Requests[key.workspace]}
		if connected {
			n.grant = pol.grants[id]
		}
		switch {
		case !supportedServiceProfile(spec, len(ext.frame) > 0):
			n.reason = "unsupported"
		case !connected || n.grant.ManifestSHA256 != ext.manifestHash || !s.row(id, key.workspace, p, e).Active:
			n.reason = "denied"
		}
		out[id] = n
	}
	return out
}

type serviceView struct {
	Schema      int                      `json:"schema_version"`
	Repository  string                   `json:"repository"`
	Revision    string                   `json:"revision"`
	Declaration *pluginmanifest.Services `json:"services"`
	State       serviceState             `json:"state"`
	Impact      []serviceImpact          `json:"impact"`
}

func (s *Server) serviceMapsLocked(ws string, entries policyMap) map[string][]serviceView {
	out := map[string][]serviceView{}
	if ws == nodeScope {
		return out
	}
	w, ok := s.svc.Workspace(ws)
	if !ok {
		return out
	}
	for _, repo := range w.Repositories {
		key := serviceScope{ws, repo}
		g := s.serviceGraphLocked(key, entries)
		states := g.resolve()
		rev := ""
		if p := s.servicePolicies[key]; p != nil {
			rev = p.revision
		}
		for id, n := range g {
			out[id] = append(out[id], serviceView{1, repo, rev, n.spec, states[id], g.impact(id, states)})
		}
	}
	return out
}

var eventIdentifier = regexp.MustCompile("^[A-Za-z0-9_.-]{1,128}$")

func supportedOperation(name string, major int, op string) bool {
	if name == "SourceControl" {
		return major == 1 && slices.Contains([]string{"issue.read", "repository.read", "pr.read", "ci.read", "issue.comment"}, op)
	}
	return strings.HasSuffix(op, ".read")
}

type serviceRequest struct {
	Repository string `json:"repository"`
	Interface  string `json:"interface"`
	Operation  string `json:"operation"`
	Number     int    `json:"number"`
	Comment    string `json:"comment"`
	Topic      string `json:"topic"`
	EventID    string `json:"event_id"`
}

type serviceLease struct {
	scope    port.FeatureScope
	key      serviceScope
	policy   *servicePolicy
	graph    serviceGraph
	states   map[string]serviceState
	revision string
}

func (s *Server) lease(r *http.Request, scope port.FeatureScope, id, repo, rev string) *serviceLease {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	_, entries, err := s.readPolicy(r.Context())
	key := serviceScope{scope.Workspace, repo}
	if err != nil || scope.Zone != zone.Secure || s.servicePolicies[key] == nil {
		return nil
	}
	g := s.serviceGraphLocked(key, entries)
	states := g.resolve()
	if !states[id].Active {
		return nil
	}
	return &serviceLease{scope, key, s.servicePolicies[key], g, states, rev}
}

func (s *Server) currentLease(r *http.Request, l *serviceLease, ids ...string) bool {
	return s.leaseRevision(r, l, false, ids...) != ""
}

// An unrelated listener can lose its approval during fan-out. Refresh the
// catalog revision only for events, keeping the original policy, releases,
// approval epochs and actual bindings pinned across the entire delivery.
func (s *Server) leaseRevision(r *http.Request, l *serviceLease, event bool, ids ...string) string {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	if r.Context().Err() != nil || s.servicePolicies[l.key] != l.policy {
		return ""
	}
	_, entries, err := s.readPolicy(r.Context())
	if err != nil {
		return ""
	}
	now := s.serviceGraphLocked(l.key, entries).resolve()
	var revision string
	visited := map[string]bool{}
	ids = slices.Clone(ids)
	for len(ids) > 0 {
		id := ids[0]
		ids = ids[1:]
		if visited[id] {
			continue
		}
		visited[id] = true
		prev, cur := l.states[id], now[id]
		if !prev.Active || !cur.Active || len(prev.Bindings) != len(cur.Bindings) {
			return ""
		}
		for i, b := range prev.Bindings {
			if cur.Bindings[i].Provider != b.Provider {
				return ""
			}
			if b.Provider != "" {
				ids = append(ids, b.Provider)
			}
		}
		p, rev := s.packageAccessLocked(r, l.scope, id)
		if rev == "" || (!event && rev != l.revision) || (revision != "" && rev != revision) || p.external != l.graph[id].pkg.external || s.featureApprovals[approvalKey{l.scope, id}].epoch != l.graph[id].epoch {
			return ""
		}
		revision = rev
	}
	return revision
}

func serviceError(w http.ResponseWriter, status int, code string) {
	result := map[string]any{"schema_version": 1, "error": code, "reason_code": code, "blocked": true, "valid": false}
	if msg := serviceReasonMessages[code]; msg != "" {
		result["reason_message"] = msg
	}
	writeNoStoreJSON(w, status, result)
}

func (s *Server) serviceCommand(w http.ResponseWriter, r *http.Request, scope port.FeatureScope, id, rev string) {
	var req serviceRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	fields := map[string]any{"repository": &req.Repository, "interface": &req.Interface, "operation": &req.Operation, "number": &req.Number, "comment": &req.Comment, "topic": &req.Topic, "event_id": &req.EventID}
	actor := actorForChange(r)
	outcome := "denied"
	defer func() {
		log.Printf("service actor=%q workspace=%q consumer=%q outcome=%q", actor, scope.Workspace, id, outcome)
	}()
	fail := func(code string, status int) { outcome = code; serviceError(w, status, code) }
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		fail("invalid_request", 400)
		return
	}
	for dec.More() {
		k, err := dec.Token()
		key, ok := k.(string)
		if err != nil || !ok || fields[key] == nil || dec.Decode(fields[key]) != nil {
			fail("invalid_request", 400)
			return
		}
		delete(fields, key)
	}
	if token, err := dec.Token(); err != nil || token != json.Delim('}') || dec.Decode(new(any)) != io.EOF || req.Repository == "" {
		fail("invalid_request", 400)
		return
	}
	l := s.lease(r, scope, id, req.Repository, rev)
	if l == nil {
		fail("denied", 403)
		return
	}
	if req.Topic != "" {
		outcome = s.publishService(w, r, l, id, req)
		return
	}
	var binding serviceBinding
	for _, b := range l.states[id].Bindings {
		if b.Name == req.Interface {
			binding = b
			break
		}
	}
	provider := binding.Provider
	if binding.Reason != "" {
		fail(binding.Reason, 409)
		return
	}
	if provider == "" || !slices.Contains(binding.Operations, req.Operation) || req.EventID != "" {
		fail("denied", 403)
		return
	}
	n := l.graph[provider]
	var major int
	for _, alt := range binding.Alternatives {
		if alt.ID == provider {
			major = alt.Major
		}
	}
	write := req.Operation == "issue.comment"
	if !supportedOperation(req.Interface, major, req.Operation) {
		fail("unsupported", 422)
		return
	}
	if req.Number < 0 || (req.Operation == "repository.read") != (req.Number == 0) || write != (req.Comment != "") || write && strings.TrimSpace(req.Comment) == "" {
		fail("invalid_request", 400)
		return
	}
	call := ServiceCall{scope.Workspace, req.Repository, actor, id, provider, req.Interface, req.Operation, major, req.Number, req.Comment}
	conn := n.grant.Connector
	if conn == nil || !s.currentLease(r, l, id, provider) {
		fail("denied", 403)
		return
	}
	log.Printf("service dispatch actor=%q workspace=%q repository=%q consumer=%q provider=%q action=%q target=%d", actor, call.Workspace, call.Repository, id, provider, call.Operation, call.Number)
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	if write && !conn.AllowsPublicPush() {
		fail("denied", 403)
		return
	}
	decision, allowed := conn.Authorize(ctx, call)
	if !allowed {
		if write && decision != "" {
			outcome = "approval_required"
			writeNoStoreJSON(w, 403, map[string]any{"schema_version": 1, "code": outcome, "reason_code": outcome, "decision_id": decision})
			return
		}
		fail("denied", 403)
		return
	}
	// Guest may decline the typed request, never redirect or expand it.
	payload := map[string]any{"schema_version": 1, "interface": req.Interface, "major": major, "operation": req.Operation, "number": req.Number}
	// The consumer accepts a negotiated interface, never a provider ID.
	intent, code, _ := s.runExternal(r, scope, l.graph[id].pkg, rev, "read", payload)
	var accept struct {
		Accepted bool `json:"accepted"`
	}
	if code == 403 || !s.currentLease(r, l, id, provider) {
		fail("denied", 403)
		return
	}
	if code != 200 || json.Unmarshal(intent, &accept) != nil || !accept.Accepted {
		fail("consumer_failed", 503)
		return
	}
	data, status, _ := s.runExternal(r, scope, n.pkg, rev, "read", payload)
	var reply struct {
		Delegate string `json:"delegate"`
	}
	if status == 403 {
		fail("denied", 403)
		return
	}
	if status != 200 || json.Unmarshal(data, &reply) != nil || reply.Delegate != req.Operation {
		fail("provider_failed", 503)
		return
	}
	if !s.currentLease(r, l, id, provider) || write && !conn.AllowsPublicPush() {
		fail("denied", 403)
		return
	}
	if _, ok := conn.Authorize(ctx, call); !ok || !s.currentLease(r, l, id, provider) {
		fail("denied", 403)
		return
	}
	result, err := conn.Execute(ctx, call)
	if !s.currentLease(r, l, id, provider) {
		fail("denied", 403)
		return
	}
	if err != nil || !slices.Contains([]string{"open", "closed", "merged", "running", "passed", "failed", "pending", "created", "available", "cancelled"}, result.State) {
		fail("provider_failed", 503)
		return
	}
	if !write {
		payload["result"] = result
		response, code, _ := s.runExternal(r, scope, l.graph[id].pkg, rev, "read", payload)
		accept.Accepted = false
		if code == 403 || !s.currentLease(r, l, id, provider) {
			fail("denied", 403)
			return
		}
		if code != 200 || json.Unmarshal(response, &accept) != nil || !accept.Accepted {
			fail("consumer_failed", 503)
			return
		}
	}
	outcome = "ok"
	writeNoStoreJSON(w, 200, map[string]any{"schema_version": 1, "data": result})
}

// Subscription lists are derived from live releases, never retained callbacks.
// Delivery IDs are consumed before invocation; failure of one listener does not
// cause replays or prevent the remaining listeners from being attempted.
func (s *Server) publishService(w http.ResponseWriter, r *http.Request, l *serviceLease, id string, req serviceRequest) string {
	source := l.graph[id]
	if !eventIdentifier.MatchString(req.EventID) || req.Number != 0 || req.Comment != "" || req.Operation != "" || req.Interface != "" ||
		!slices.Contains(source.spec.Publish, req.Topic) || !slices.Contains(source.grant.Publish, req.Topic) || !s.currentLease(r, l, id) {
		serviceError(w, 403, "denied")
		return "denied"
	}
	event := serviceEvent{id, req.Topic, req.EventID}
	s.settingsMu.Lock()
	seen, full := l.policy.seen[event], len(l.policy.seen) >= 4096
	if !seen && !full {
		l.policy.seen[event] = true
	}
	s.settingsMu.Unlock()
	if !seen && full {
		serviceError(w, 429, "event_capacity")
		return "event_capacity"
	}
	delivered, failed := 0, 0
	if !seen {
		for _, target := range slices.Sorted(maps.Keys(l.graph)) {
			n := l.graph[target]
			if !l.states[target].Active || !slices.Contains(n.spec.Subscribe, req.Topic) || !slices.Contains(n.grant.Subscribe, req.Topic) {
				continue
			}
			revision := s.leaseRevision(r, l, true, id, target)
			if revision == "" {
				failed++
				continue
			}
			data, status, _ := s.runExternal(r, l.scope, n.pkg, revision, "read", map[string]any{"schema_version": 1, "topic": req.Topic, "event_id": req.EventID})
			var ack struct {
				Accepted bool `json:"accepted"`
			}
			if status != 200 || json.Unmarshal(data, &ack) != nil || !ack.Accepted || s.leaseRevision(r, l, true, id, target) == "" {
				failed++
				continue
			}
			delivered++
		}
	}
	// A duplicate or an event without listeners also needs a live publisher.
	if s.leaseRevision(r, l, true, id) == "" {
		serviceError(w, 403, "denied")
		return "denied"
	}
	writeNoStoreJSON(w, 200, map[string]any{"schema_version": 1, "duplicate": seen, "delivered": delivered, "failed": failed})
	return "published"
}
