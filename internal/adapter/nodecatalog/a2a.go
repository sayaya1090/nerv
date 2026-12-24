package nodecatalog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/a2a"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// HandoffA2AState maps a NERV remote handoff status to the canonical A2A TaskState.
func HandoffA2AState(status string) a2a.TaskState {
	switch status {
	case "pending", "review":
		return a2a.StateInputRequired
	case "running":
		return a2a.StateWorking
	case "returned":
		return a2a.StateCompleted
	case "rejected":
		return a2a.StateRejected
	case "expired", "uncertain", "failed":
		return a2a.StateFailed
	default:
		return a2a.StateUnknown
	}
}

func handoffToA2ATask(j Handoff) a2a.Task {
	res := j.Receipt
	if time.Now().After(j.Expires) && res.Status != "returned" && res.Status != "rejected" {
		res = Receipt{Status: "expired"}
	}
	state := HandoffA2AState(res.Status)
	task := a2a.Task{
		ID:        j.ID,
		ContextID: j.Parent,
		Status: a2a.TaskStatus{
			State:     state,
			Timestamp: time.Now().UTC().Format(time.RFC3339),
		},
		Metadata: map[string]any{
			"nerv_status": res.Status,
			"seat":        j.Seat,
			"project":     j.Project,
			"zone":        string(j.Zone),
		},
	}
	if res.Result != "" {
		msg := a2a.TextMessage("agent", res.Result)
		task.Status.Message = &msg
		task.Artifacts = []a2a.Artifact{{
			ArtifactID: "handoff-result",
			Name:       "result",
			Parts:      []a2a.Part{a2a.TextPart(res.Result)},
		}}
	}
	return task
}

func (c *Catalog) serveA2ACard(w http.ResponseWriter, r *http.Request, p Peer) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	seats, err := c.local(r.Context(), p)
	if err != nil {
		http.Error(w, "catalog unavailable", http.StatusServiceUnavailable)
		return
	}
	skills := make([]a2a.AgentSkill, 0, len(seats))
	for _, s := range seats {
		tags := []string{"nerv", string(p.Zone), p.Project}
		if s.Handoff {
			tags = append(tags, "handoff")
		}
		skills = append(skills, a2a.AgentSkill{
			ID:          s.ID,
			Name:        s.ID,
			Description: s.Role,
			Tags:        tags,
			Metadata: map[string]any{
				"environment": s.Environment,
				"handoff":     s.Handoff,
				"busy":        s.Busy,
			},
		})
	}
	vInfo := c.LocalVersionInfo()
	cardVer := strings.TrimSpace(vInfo.Version)
	if cardVer == "" {
		cardVer = "1.0.0"
	}
	card := a2a.AgentCard{
		ProtocolVersion: a2a.ProtocolVersion,
		Name:            c.config.ID,
		Description:     "NERV peer node (" + p.Project + " / " + string(p.Zone) + ")",
		URL:             "https://" + r.Host + a2a.RPCRoute,
		Version:         cardVer,
		Capabilities: a2a.AgentCapabilities{
			StateTransitionHistory: true,
		},
		DefaultInputModes:  []string{"text/plain", "application/json"},
		DefaultOutputModes: []string{"text/plain", "application/json"},
		Skills:             skills,
		Metadata: map[string]any{
			"owner":            c.config.ID,
			"project":          p.Project,
			"zone":             string(p.Zone),
			"version":          vInfo.Version,
			"commit_sha":       vInfo.CommitSHA,
			"protocol_version": vInfo.ProtocolVersion,
			"release_channel":  vInfo.ReleaseChannel,
			"os":               vInfo.OS,
			"arch":             vInfo.Arch,
			"is_dev_build":     vInfo.IsDevBuild,
		},
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(card)
}

func (c *Catalog) serveA2ARPC(w http.ResponseWriter, r *http.Request, p Peer) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		writeNodeA2AError(w, nil, a2a.ErrCodeParseError, "invalid request")
		return
	}
	var rpcReq a2a.RPCRequest
	if err := json.Unmarshal(data, &rpcReq); err != nil {
		writeNodeA2AError(w, nil, a2a.ErrCodeParseError, "invalid JSON-RPC payload")
		return
	}
	switch rpcReq.Method {
	case a2a.MethodMessageSend:
		c.handleA2AMessageSend(w, r, p, rpcReq)
	case a2a.MethodTasksGet:
		c.handleA2ATasksGet(w, r, p, rpcReq)
	case a2a.MethodTasksCancel:
		c.handleA2ATasksCancel(w, r, p, rpcReq)
	default:
		writeNodeA2AError(w, rpcReq.ID, a2a.ErrCodeMethodNotFound, "method not found")
	}
}

func (c *Catalog) handleA2AMessageSend(w http.ResponseWriter, r *http.Request, p Peer, rpcReq a2a.RPCRequest) {
	var params a2a.MessageSendParams
	if err := json.Unmarshal(rpcReq.Params, &params); err != nil {
		writeNodeA2AError(w, rpcReq.ID, a2a.ErrCodeInvalidParams, "invalid params")
		return
	}
	var task port.RemoteRequest
	rawReq, err := json.Marshal(params.Metadata["nerv_request"])
	if err != nil || json.Unmarshal(rawReq, &task) != nil {
		writeNodeA2AError(w, rpcReq.ID, a2a.ErrCodeInvalidParams, "missing nerv_request metadata")
		return
	}
	if msg := validateRemoteRequest(task, time.Now()); msg != "" {
		writeNodeA2AError(w, rpcReq.ID, a2a.ErrCodeInvalidParams, msg)
		return
	}
	if !c.permitted(r.Context(), p, task) {
		http.Error(w, "unavailable", http.StatusForbidden)
		return
	}
	h := c.work
	h.mu.Lock()
	j, ok := h.jobs[jobKey(p.ID, task.ID)]
	if ok && (j.RemoteRequest != task || !strings.EqualFold(j.PeerPin, p.CertSHA256)) {
		h.mu.Unlock()
		http.Error(w, "request identity conflict", http.StatusConflict)
		return
	}
	if !ok {
		if !task.Expires.After(time.Now()) {
			h.mu.Unlock()
			http.Error(w, "expired", http.StatusGone)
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
			http.Error(w, "peer capacity", http.StatusTooManyRequests)
			return
		}
		j = Handoff{RemoteRequest: task, PeerPin: p.CertSHA256, Node: p.ID, Receipt: Receipt{Status: "pending"}}
		if err = h.save(j); err != nil {
			h.mu.Unlock()
			http.Error(w, "storage unavailable", http.StatusServiceUnavailable)
			return
		}
	}
	h.mu.Unlock()
	writeNodeA2AResult(w, rpcReq.ID, handoffToA2ATask(j))
}

func (c *Catalog) handleA2ATasksGet(w http.ResponseWriter, r *http.Request, p Peer, rpcReq a2a.RPCRequest) {
	var params a2a.TaskQueryParams
	if err := json.Unmarshal(rpcReq.Params, &params); err != nil || strings.TrimSpace(params.ID) == "" {
		writeNodeA2AError(w, rpcReq.ID, a2a.ErrCodeInvalidParams, "missing task id")
		return
	}
	after, _ := params.Metadata["after"].(string)
	h := c.work
	key := jobKey(p.ID, params.ID)
	h.mu.Lock()
	job, ok := h.jobs[key]
	if !ok || !strings.EqualFold(job.PeerPin, p.CertSHA256) {
		h.mu.Unlock()
		writeNodeA2AError(w, rpcReq.ID, a2a.ErrCodeTaskNotFound, "task not found")
		return
	}
	if job.Status == after && (job.Status == "pending" || job.Status == "running" || job.Status == "review") {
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
		http.Error(w, "withdrawn", http.StatusForbidden)
		return
	}
	writeNodeA2AResult(w, rpcReq.ID, handoffToA2ATask(job))
}

func (c *Catalog) handleA2ATasksCancel(w http.ResponseWriter, r *http.Request, p Peer, rpcReq a2a.RPCRequest) {
	var params a2a.TaskIDParams
	if err := json.Unmarshal(rpcReq.Params, &params); err != nil || strings.TrimSpace(params.ID) == "" {
		writeNodeA2AError(w, rpcReq.ID, a2a.ErrCodeInvalidParams, "missing task id")
		return
	}
	h := c.work
	key := jobKey(p.ID, params.ID)
	h.mu.Lock()
	job, ok := h.jobs[key]
	if !ok || !strings.EqualFold(job.PeerPin, p.CertSHA256) {
		h.mu.Unlock()
		writeNodeA2AError(w, rpcReq.ID, a2a.ErrCodeTaskNotFound, "task not found")
		return
	}
	if job.Status == "pending" || job.Status == "review" {
		job.Status = "rejected"
		if err := h.save(job); err != nil {
			h.mu.Unlock()
			http.Error(w, "storage unavailable", http.StatusServiceUnavailable)
			return
		}
	}
	h.mu.Unlock()
	writeNodeA2AResult(w, rpcReq.ID, handoffToA2ATask(job))
}

func fetchA2A(ctx context.Context, client *http.Client, p Peer) ([]Seat, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.URL+a2a.AgentCardPath, nil)
	if err != nil {
		return nil, false, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, true, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("a2a card response %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil || len(b) > maxBody {
		return nil, false, errors.New("invalid a2a card response")
	}
	var card a2a.AgentCard
	if err := json.Unmarshal(b, &card); err != nil {
		return nil, false, err
	}
	owner, _ := card.Metadata["owner"].(string)
	proj, _ := card.Metadata["project"].(string)
	zStr, _ := card.Metadata["zone"].(string)
	if owner == "" {
		owner = card.Name
	}
	if owner != p.ID || proj != p.Project || zone.Zone(zStr) != p.Zone || len(card.Skills) > 128 {
		return nil, false, errors.New("a2a card scope mismatch")
	}
	seen := map[string]bool{}
	seats := make([]Seat, 0, len(card.Skills))
	for _, sk := range card.Skills {
		env, _ := sk.Metadata["environment"].(string)
		handoff, _ := sk.Metadata["handoff"].(bool)
		busy, _ := sk.Metadata["busy"].(bool)
		if !identifier.MatchString(sk.ID) || seen[sk.ID] || len(sk.Description) > 256 || len(env) > 128 {
			return nil, false, errors.New("invalid seat skill")
		}
		seen[sk.ID] = true
		seats = append(seats, Seat{
			Handoff:     handoff,
			ID:          sk.ID,
			Role:        sk.Description,
			Environment: env,
			Busy:        busy,
		})
	}
	sort.Slice(seats, func(i, j int) bool { return seats[i].ID < seats[j].ID })
	return seats, false, nil
}

func (c *Catalog) submitA2A(ctx context.Context, client *http.Client, p Peer, task port.RemoteRequest) (port.RemoteSubmitResult, bool, error) {
	params, err := json.Marshal(a2a.MessageSendParams{
		Message: a2a.Message{
			Role:      "user",
			Parts:     []a2a.Part{a2a.TextPart(task.Request)},
			TaskID:    task.ID,
			ContextID: task.Parent,
		},
		Metadata: map[string]any{"nerv_request": task},
	})
	if err != nil {
		return port.RemoteSubmitResult{}, false, err
	}
	rpcReq := a2a.RPCRequest{JSONRPC: "2.0", ID: task.ID, Method: a2a.MethodMessageSend, Params: params}
	body, _ := json.Marshal(rpcReq)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.URL+a2a.RPCRoute, bytes.NewReader(body))
	if err != nil {
		return port.RemoteSubmitResult{}, false, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return port.RemoteSubmitResult{}, false, fmt.Errorf("failed to reach remote node %s (%s): %w", p.ID, p.URL, err)
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, 2*maxBody+1))
	resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return port.RemoteSubmitResult{}, true, nil
	}
	if resp.StatusCode != http.StatusOK {
		detail := strings.TrimSpace(string(b))
		if len(detail) > 256 {
			detail = detail[:256]
		}
		if detail != "" {
			return port.RemoteSubmitResult{}, false, fmt.Errorf("remote node %s refused handoff (HTTP %d: %s)", p.ID, resp.StatusCode, detail)
		}
		return port.RemoteSubmitResult{}, false, fmt.Errorf("remote node %s refused handoff (HTTP %d)", p.ID, resp.StatusCode)
	}
	var rpcResp a2a.RPCResponse
	if e != nil || len(b) > 2*maxBody || json.Unmarshal(b, &rpcResp) != nil {
		return port.RemoteSubmitResult{}, false, errors.New("invalid a2a receipt")
	}
	if rpcResp.Error != nil {
		return port.RemoteSubmitResult{}, false, fmt.Errorf("remote node %s rejected handoff: %s", p.ID, rpcResp.Error.Message)
	}
	var t a2a.Task
	if err := json.Unmarshal(rpcResp.Result, &t); err != nil {
		return port.RemoteSubmitResult{}, false, errors.New("invalid a2a task")
	}
	nervStatus, _ := t.Metadata["nerv_status"].(string)
	switch t.Status.State {
	case a2a.StateCompleted:
		return port.RemoteSubmitResult{Status: "returned", Result: a2a.ExtractTaskText(t)}, false, nil
	case a2a.StateRejected, a2a.StateCanceled, a2a.StateFailed:
		if nervStatus == "" {
			nervStatus = string(t.Status.State)
		}
		return port.RemoteSubmitResult{Status: nervStatus, Failed: true}, false, fmt.Errorf("remote node %s handoff %s", p.ID, nervStatus)
	case a2a.StateSubmitted, a2a.StateWorking, a2a.StateInputRequired:
		if nervStatus == "" {
			nervStatus = "pending"
		}
		return port.RemoteSubmitResult{Status: nervStatus}, false, nil
	default:
		return port.RemoteSubmitResult{}, false, errors.New("unknown remote a2a state")
	}
}

func (c *Catalog) pollA2A(ctx context.Context, client *http.Client, p Peer, task port.RemoteRequest) (port.RemoteReply, bool, bool, error) {
	params, err := json.Marshal(a2a.TaskQueryParams{
		ID:       task.ID,
		Metadata: map[string]any{},
	})
	if err != nil {
		return port.RemoteReply{}, false, false, err
	}
	rpcReq := a2a.RPCRequest{JSONRPC: "2.0", ID: task.ID, Method: a2a.MethodTasksGet, Params: params}
	body, _ := json.Marshal(rpcReq)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.URL+a2a.RPCRoute, bytes.NewReader(body))
	if err != nil {
		return port.RemoteReply{}, false, false, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return port.RemoteReply{}, false, false, err
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, 2*maxBody+1))
	resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return port.RemoteReply{}, false, true, nil
	}
	if resp.StatusCode != http.StatusOK {
		return port.RemoteReply{}, false, false, fmt.Errorf("remote node poll refused (%d)", resp.StatusCode)
	}
	var rpcResp a2a.RPCResponse
	if e != nil || len(b) > 2*maxBody || json.Unmarshal(b, &rpcResp) != nil {
		return port.RemoteReply{}, false, false, errors.New("invalid a2a receipt")
	}
	if rpcResp.Error != nil {
		return port.RemoteReply{}, false, false, rpcResp.Error
	}
	var t a2a.Task
	if err := json.Unmarshal(rpcResp.Result, &t); err != nil {
		return port.RemoteReply{}, false, false, errors.New("invalid a2a task")
	}
	nervStatus, _ := t.Metadata["nerv_status"].(string)
	base := port.RemoteReply{
		Node:    p.ID,
		ID:      task.ID,
		Parent:  task.Parent,
		Seat:    task.Seat,
		Project: task.Project,
		Zone:    task.Zone,
	}
	switch t.Status.State {
	case a2a.StateCompleted:
		base.Status = "returned"
		base.Result = a2a.ExtractTaskText(t)
		return base, true, false, nil
	case a2a.StateRejected, a2a.StateCanceled, a2a.StateFailed:
		if nervStatus == "" {
			nervStatus = string(t.Status.State)
		}
		base.Status = nervStatus
		base.Result = "Remote handoff: " + nervStatus
		base.Failed = true
		return base, true, false, nil
	case a2a.StateSubmitted, a2a.StateWorking, a2a.StateInputRequired:
		return port.RemoteReply{}, false, false, nil
	default:
		return port.RemoteReply{}, false, false, errors.New("unknown remote a2a state")
	}
}

func (c *Catalog) collectA2A(ctx context.Context, client *http.Client, p Peer, task port.RemoteRequest) (string, bool, bool, error) {
	var after string
	for {
		var rpcReq a2a.RPCRequest
		if after == "" {
			params, err := json.Marshal(a2a.MessageSendParams{
				Message: a2a.Message{
					Role:      "user",
					Parts:     []a2a.Part{a2a.TextPart(task.Request)},
					TaskID:    task.ID,
					ContextID: task.Parent,
				},
				Metadata: map[string]any{"nerv_request": task},
			})
			if err != nil {
				return "", false, false, err
			}
			rpcReq = a2a.RPCRequest{JSONRPC: "2.0", ID: task.ID, Method: a2a.MethodMessageSend, Params: params}
		} else {
			params, err := json.Marshal(a2a.TaskQueryParams{
				ID:       task.ID,
				Metadata: map[string]any{"after": after},
			})
			if err != nil {
				return "", false, false, err
			}
			rpcReq = a2a.RPCRequest{JSONRPC: "2.0", ID: task.ID, Method: a2a.MethodTasksGet, Params: params}
		}
		body, _ := json.Marshal(rpcReq)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.URL+a2a.RPCRoute, bytes.NewReader(body))
		if err != nil {
			return "", false, false, err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err == nil {
			b, e := io.ReadAll(io.LimitReader(resp.Body, 2*maxBody+1))
			resp.Body.Close()
			if resp.StatusCode == http.StatusNotFound && after == "" {
				return "", false, true, nil
			}
			if resp.StatusCode == http.StatusOK {
				var rpcResp a2a.RPCResponse
				if e != nil || len(b) > 2*maxBody || json.Unmarshal(b, &rpcResp) != nil {
					return "", false, false, errors.New("invalid a2a receipt")
				}
				if rpcResp.Error != nil {
					return "", false, false, rpcResp.Error
				}
				var t a2a.Task
				if err := json.Unmarshal(rpcResp.Result, &t); err != nil {
					return "", false, false, errors.New("invalid a2a task")
				}
				nervStatus, _ := t.Metadata["nerv_status"].(string)
				switch t.Status.State {
				case a2a.StateCompleted:
					return a2a.ExtractTaskText(t), false, false, nil
				case a2a.StateRejected, a2a.StateCanceled, a2a.StateFailed:
					if nervStatus == "" {
						nervStatus = string(t.Status.State)
					}
					return "Remote handoff: " + nervStatus, true, false, nil
				case a2a.StateSubmitted, a2a.StateWorking, a2a.StateInputRequired:
					if nervStatus != "" {
						after = nervStatus
					} else {
						after = string(t.Status.State)
					}
					continue
				default:
					return "", false, false, errors.New("unknown remote a2a state")
				}
			} else if resp.StatusCode < 500 {
				return "", false, false, fmt.Errorf("remote node refused handoff (%d)", resp.StatusCode)
			}
		}
		if !time.Now().Before(task.Expires) {
			return "", true, false, errors.New("remote handoff expired")
		}
		select {
		case <-ctx.Done():
			return "", false, false, ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

func writeNodeA2AResult(w http.ResponseWriter, id any, result any) {
	raw, _ := json.Marshal(result)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(a2a.RPCResponse{JSONRPC: "2.0", ID: id, Result: raw})
}

func writeNodeA2AError(w http.ResponseWriter, id any, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(a2a.RPCResponse{JSONRPC: "2.0", ID: id, Error: &a2a.RPCError{Code: code, Message: msg}})
}
