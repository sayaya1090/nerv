package nodecatalog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

const handoffRoute = "/node/v1/handoffs"

type Receipt struct {
	Status string `json:"status"`
	Result string `json:"result,omitempty"`
}
type Handoff struct {
	ApprovedBy string `json:"approved_by,omitempty"`
	PeerPin    string `json:"peer_pin,omitempty"`

	port.RemoteRequest
	Node     string `json:"node"`
	Receipt
	A2AState string `json:"a2a_state,omitempty"`
	Protocol string `json:"protocol,omitempty"`
	Actor    string `json:"actor,omitempty"`
	Draft    string `json:"draft,omitempty"`
}
type handoffs struct {
	notify func(zone.Zone)
	mu     sync.Mutex
	dir    string
	wake   map[string]chan struct{}
	jobs   map[string]Handoff
	run    func(context.Context, port.RemoteRequest) (string, error)
}

func (c *Catalog) EnableHandoffs(dir string, run func(context.Context, port.RemoteRequest) (string, error)) error {
	h := &handoffs{dir: dir, jobs: map[string]Handoff{}, wake: map[string]chan struct{}{}, run: run}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err != nil {
			return err
		}
		var j Handoff
		if err = decode(raw, &j); err != nil {
			return err
		}
		if !identifier.MatchString(j.Node) || !identifier.MatchString(j.ID) || f.Name() != jobKey(j.Node, j.ID)+".json" {
			return errors.New("invalid handoff identity")
		}
		if j.Status == "running" {
			j.Status = "uncertain"
			if err = h.save(j); err != nil {
				return err
			}
		}
		h.jobs[jobKey(j.Node, j.ID)] = j
	}
	c.work = h
	return nil
}
func jobKey(node, id string) string { return node + "~" + id }
func (h *handoffs) save(j Handoff) error {
	key := jobKey(j.Node, j.ID)
	f, err := os.CreateTemp(h.dir, ".pending-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(j)
	if err == nil {
		err = f.Sync()
	}
	ce := f.Close()
	if err != nil {
		return err
	}
	if ce != nil {
		return ce
	}
	if err = os.Rename(f.Name(), filepath.Join(h.dir, key+".json")); err != nil {
		return err
	}
	h.jobs[key] = j
	if ch := h.wake[key]; ch != nil {
		close(ch)
		delete(h.wake, key)
	}
	if h.notify != nil {
		h.notify(j.Zone)
	}
	return nil
}
func (c *Catalog) RemoteSeats(z zone.Zone, project string) []port.RemoteSeat {
	var out []port.RemoteSeat
	for _, n := range c.Nodes(z) {
		peer := slices.IndexFunc(c.config.Peers, func(p Peer) bool { return p.ID == n.ID && p.SendHandoffs })
		if n.Online && n.Project == project && peer >= 0 {
			for _, s := range n.Seats {
				if s.Handoff {
					out = append(out, port.RemoteSeat{Fingerprint: c.config.Peers[peer].CertSHA256, Node: n.ID, Seat: s.ID, Role: s.Role, Environment: s.Environment})
				}
			}
		}
	}
	return out
}
func (c *Catalog) permitted(ctx context.Context, p Peer, task port.RemoteRequest) bool {
	if p.Zone != task.Zone || p.Project != task.Project {
		return false
	}
	seats, err := c.local(ctx, p)
	return err == nil && slices.ContainsFunc(seats, func(s Seat) bool { return s.ID == task.Seat && s.Handoff })
}
func (c *Catalog) receive(w http.ResponseWriter, r *http.Request, p Peer) {
	if r.Method == "GET" {
		c.watchReceipt(w, r, p)
		return
	}
	if r.Method != "POST" {
		w.WriteHeader(405)
		return
	}
	var task port.RemoteRequest
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil || decode(data, &task) != nil || !identifier.MatchString(task.ID) || !identifier.MatchString(task.Seat) || strings.TrimSpace(task.Request) == "" || strings.TrimSpace(task.Expected) == "" || len(task.Request)+len(task.Expected) > 32768 || task.Parent == "" || len(task.Parent) > 256 || task.Expires.After(time.Now().Add(24*time.Hour)) {
		http.Error(w, "invalid request", 400)
		return
	}
	if !c.permitted(r.Context(), p, task) {
		http.Error(w, "unavailable", 403)
		return
	}
	h := c.work
	h.mu.Lock()
	j, ok := h.jobs[jobKey(p.ID, task.ID)]
	if ok && (j.RemoteRequest != task || !strings.EqualFold(j.PeerPin, p.CertSHA256)) {
		h.mu.Unlock()
		http.Error(w, "request identity conflict", 409)
		return
	}
	if !ok {
		if !task.Expires.After(time.Now()) {
			h.mu.Unlock()
			http.Error(w, "expired", 410)
			return
		}
		count := 0
		for k, old := range h.jobs {
			if time.Since(old.Expires) > 7*24*time.Hour {
				if os.Remove(filepath.Join(h.dir, k+".json")) == nil {
					delete(h.jobs, k)
				}
				continue
			}
			if old.Node == p.ID {
				count++
			}
		}
		if count >= 512 {
			h.mu.Unlock()
			http.Error(w, "peer capacity", 429)
			return
		}
		j = Handoff{RemoteRequest: task, PeerPin: p.CertSHA256, Node: p.ID, Receipt: Receipt{Status: "pending"}}
		if err = h.save(j); err != nil {
			h.mu.Unlock()
			http.Error(w, "storage unavailable", 503)
			return
		}
	}
	h.mu.Unlock()
	writeReceipt(w, j)
}

func writeReceipt(w http.ResponseWriter, j Handoff) {
	res := j.Receipt
	if time.Now().After(j.Expires) && res.Status != "returned" && res.Status != "rejected" {
		res = Receipt{Status: "expired"}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(res)
}

// A status request sleeps until the next durable transition or its bounded heartbeat.
func (c *Catalog) watchReceipt(w http.ResponseWriter, r *http.Request, p Peer) {
	h := c.work
	key := jobKey(p.ID, r.URL.Query().Get("id"))
	h.mu.Lock()
	job, ok := h.jobs[key]
	if !ok || !strings.EqualFold(job.PeerPin, p.CertSHA256) {
		h.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	if job.Status == r.URL.Query().Get("after") && (job.Status == "pending" || job.Status == "running" || job.Status == "review") {
		if h.wake[key] == nil {
			h.wake[key] = make(chan struct{})
		}
		ch := h.wake[key]
		h.mu.Unlock()
		timer := time.NewTimer(min(time.Until(job.Expires), 20*time.Second))
		defer timer.Stop()
		select {
		case <-r.Context().Done():
			return
		case <-ch:
		case <-timer.C:
		}
		h.mu.Lock()
		job = h.jobs[key]
	}
	h.mu.Unlock()
	if !c.permitted(r.Context(), p, job.RemoteRequest) {
		http.Error(w, "withdrawn", 403)
		return
	}
	writeReceipt(w, job)
}

func (c *Catalog) Collect(ctx context.Context, node string, task port.RemoteRequest) (string, bool, error) {
	var p Peer
	for _, peer := range c.config.Peers {
		if peer.SendHandoffs && strings.EqualFold(peer.CertSHA256, task.Fingerprint) && peer.ID == node && peer.Zone == task.Zone && peer.Project == task.Project {
			p = peer
			break
		}
	}
	if p.ID == "" {
		return "", false, errors.New("remote peer is no longer paired for this scope")
	}
	client, tr := c.peerClient(p)
	defer tr.CloseIdleConnections()
	data, err := json.Marshal(task)
	if err != nil {
		return "", false, err
	}
	client.Timeout = 25 * time.Second
	if res, failed, fallback, err := c.collectA2A(ctx, client, p, task); !fallback {
		return res, failed, err
	}
	var after string
	for {
		method, address := "POST", p.URL+handoffRoute
		var body io.Reader = bytes.NewReader(data)
		if after != "" {
			method = "GET"
			address += "?id=" + url.QueryEscape(task.ID) + "&after=" + url.QueryEscape(after)
			body = nil
		}
		req, err := http.NewRequestWithContext(ctx, method, address, body)
		if err != nil {
			return "", false, err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err == nil {
			b, e := io.ReadAll(io.LimitReader(resp.Body, 2*maxBody+1))
			resp.Body.Close()
			if resp.StatusCode == 200 {
				var reply Receipt
				if e != nil || len(b) > 2*maxBody || decode(b, &reply) != nil {
					return "", false, errors.New("invalid remote receipt")
				}
				switch reply.Status {
				case "returned":
					return reply.Result, false, nil
				case "rejected", "expired", "uncertain", "failed":
					return "Remote handoff: " + reply.Status, true, nil
				case "pending", "running", "review":
					after = reply.Status
					continue
				default:
					return "", false, errors.New("unknown remote state")
				}
			} else if resp.StatusCode < 500 {
				return "", false, fmt.Errorf("remote node refused handoff (%d)", resp.StatusCode)
			}
		}
		if !time.Now().Before(task.Expires) {
			return "", true, errors.New("remote handoff expired")
		}
		select {
		case <-ctx.Done():
			return "", false, ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}
func (c *Catalog) Inbox(z zone.Zone) []Handoff {
	if c.work == nil {
		return nil
	}
	c.work.mu.Lock()
	defer c.work.mu.Unlock()
	var out []Handoff
	for _, j := range c.work.jobs {
		if j.visible(z, time.Now()) {
			j.PeerPin = ""
			j.A2AState = string(HandoffA2AState(j.Status))
			j.Protocol = "a2a"
			out = append(out, j)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Expires.Before(out[j].Expires) })
	return out
}
func (c *Catalog) Decide(ctx context.Context, z zone.Zone, node, id, action, actor, result string) error {
	if c.work == nil {
		return errors.New("remote work unavailable")
	}
	h := c.work
	key := jobKey(node, id)
	h.mu.Lock()
	j, ok := h.jobs[key]
	if !ok || j.Zone != z || !j.Expires.After(time.Now()) {
		h.mu.Unlock()
		return errors.New("request unavailable")
	}
	var p Peer
	for _, peer := range c.config.Peers {
		if peer.ID == node {
			p = peer
			break
		}
	}
	if !strings.EqualFold(j.PeerPin, p.CertSHA256) || !c.permitted(ctx, p, j.RemoteRequest) {
		h.mu.Unlock()
		return errors.New("seat publication withdrawn")
	}
	switch {
	case action == "reject" && (j.Status == "pending" || j.Status == "review"):
		j.Status = "rejected"
	case action == "release" && j.Status == "review" && strings.TrimSpace(result) != "" && len(result) <= 32768:
		j.Status = "returned"
		j.Result = result
	case action == "approve" && j.Status == "pending":
		j.Status = "running"
		j.ApprovedBy = actor
	default:
		h.mu.Unlock()
		return errors.New("invalid handoff transition")
	}
	j.Actor = actor
	err := h.save(j)
	h.mu.Unlock()
	if err != nil || action != "approve" {
		return err
	}
	runCtx, cancel := context.WithDeadline(ctx, j.Expires)
	defer cancel()
	answer, runErr := h.run(runCtx, j.RemoteRequest)
	h.mu.Lock()
	defer h.mu.Unlock()
	j.Status = "review"
	j.Draft = answer
	if runErr != nil {
		j.Status = "failed"
		j.Draft = runErr.Error()
	}
	return h.save(j)
}

// SetHandoffNotify is installed before the peer listener starts.
func (c *Catalog) SetHandoffNotify(f func(zone.Zone)) {
	if c.work != nil {
		c.work.notify = f
	}
}

func (j Handoff) visible(z zone.Zone, now time.Time) bool {
	return j.Zone == z && j.Expires.After(now) && (j.Status == "pending" || j.Status == "review" || j.Status == "running")
}
func (c *Catalog) PendingHandoffs(z zone.Zone) int {
	if c.work == nil {
		return 0
	}
	c.work.mu.Lock()
	defer c.work.mu.Unlock()
	count := 0
	now := time.Now()
	for _, j := range c.work.jobs {
		if j.visible(z, now) {
			count++
		}
	}
	return count
}
