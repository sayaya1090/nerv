package nodecatalog

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/core/a2a"
)

const defaultPeerProbeTimeout = 2500 * time.Millisecond

// PeerLiveStatus holds the real-time health and version snapshot of a single remote peer node.
type PeerLiveStatus struct {
	PeerID          string `json:"peer_id"`
	URL             string `json:"url"`
	Zone            string `json:"zone"`
	Project         string `json:"project"`
	Status          string `json:"status"` // "online" | "offline"
	LatencyMS       int64  `json:"latency_ms"`
	CheckedAt       string `json:"checked_at"`
	Error           string `json:"error,omitempty"`
	Version         string `json:"version,omitempty"`
	CommitSHA       string `json:"commit_sha,omitempty"`
	ProtocolVersion string `json:"protocol_version,omitempty"`
	ReleaseChannel  string `json:"release_channel,omitempty"`
	OS              string `json:"os,omitempty"`
	Arch            string `json:"arch,omitempty"`
	Platform        string `json:"platform,omitempty"`
	IsDevBuild      bool   `json:"is_dev_build"`
	VersionRelation string `json:"version_relation"` // "same" | "newer" | "older" | "dev" | "unknown"
}

// ComparePeerVersionRelation compares a remote peer's advertised version against the local node version.
func ComparePeerVersionRelation(local NodeVersionInfo, remoteVer string, remoteDev bool) string {
	rv := strings.TrimSpace(remoteVer)
	if rv == "" {
		return "unknown"
	}
	if remoteDev || IsDevVersion(rv) {
		return "dev"
	}
	lv := strings.TrimSpace(local.Version)
	if lv == "" || local.IsDevBuild || IsDevVersion(lv) {
		return "unknown"
	}
	_, _, _, rOK := parseSemver(rv)
	_, _, _, lOK := parseSemver(lv)
	if !rOK || !lOK {
		return "unknown"
	}
	cmp := CompareSemver(rv, lv)
	switch {
	case cmp > 0:
		return "newer"
	case cmp < 0:
		return "older"
	default:
		return "same"
	}
}

// ProbeAllPeers queries every registered peer's Agent Card endpoint (/.well-known/agent.json) in parallel with a short bounded timeout.
// Individual offline or unreachable peers never fail or block the remaining probes.
func (c *Catalog) ProbeAllPeers(ctx context.Context, overrideClient *http.Client) []PeerLiveStatus {
	if c == nil {
		return nil
	}
	peers := c.ListPeers()
	if len(peers) == 0 {
		return []PeerLiveStatus{}
	}
	localVer := c.LocalVersionInfo()
	results := make([]PeerLiveStatus, len(peers))
	var wg sync.WaitGroup
	for i, p := range peers {
		wg.Add(1)
		go func(idx int, peer Peer) {
			defer wg.Done()
			results[idx] = c.probeOnePeer(ctx, peer, localVer, overrideClient)
		}(i, p)
	}
	wg.Wait()
	return results
}

func (c *Catalog) probeOnePeer(ctx context.Context, p Peer, localVer NodeVersionInfo, overrideClient *http.Client) PeerLiveStatus {
	checkedAt := time.Now().UTC().Format(time.RFC3339)
	out := PeerLiveStatus{
		PeerID:          p.ID,
		URL:             p.URL,
		Zone:            string(p.Zone),
		Project:         p.Project,
		Status:          "offline",
		CheckedAt:       checkedAt,
		VersionRelation: "unknown",
	}
	baseURL := strings.TrimRight(strings.TrimSpace(p.URL), "/")
	if baseURL == "" {
		out.Error = "peer URL is empty"
		return out
	}

	probeCtx, cancel := context.WithTimeout(ctx, defaultPeerProbeTimeout)
	defer cancel()

	var client *http.Client
	if overrideClient != nil {
		client = overrideClient
	} else {
		var tr *http.Transport
		client, tr = c.peerClient(p)
		if tr != nil {
			defer tr.CloseIdleConnections()
		}
	}

	doProbe := func(path string) (*http.Response, []byte, int64, error) {
		req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, baseURL+path, nil)
		if err != nil {
			return nil, nil, 0, err
		}
		start := time.Now()
		resp, err := client.Do(req)
		latency := time.Since(start).Milliseconds()
		if err != nil {
			return nil, nil, latency, err
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
		return resp, body, latency, nil
	}

	resp, body, latency, err := doProbe(a2a.AgentCardPath)
	out.LatencyMS = latency
	if err != nil {
		out.Error = summarizeProbeError(err)
		return out
	}
	// Legacy fallback: if a peer only exposes /api/a2a/card (e.g. console-proxied peer), retry once.
	if resp.StatusCode == http.StatusNotFound {
		if fbResp, fbBody, fbLatency, fbErr := doProbe("/api/a2a/card"); fbErr == nil {
			resp, body = fbResp, fbBody
			out.LatencyMS = fbLatency
		}
	}
	if resp.StatusCode != http.StatusOK {
		out.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
		return out
	}

	var card struct {
		Version         string         `json:"version"`
		ProtocolVersion string         `json:"protocolVersion"`
		Metadata        map[string]any `json:"metadata"`
	}
	if err := json.Unmarshal(body, &card); err != nil {
		out.Status = "online"
		out.Error = "invalid card payload"
		return out
	}

	ver := strings.TrimSpace(card.Version)
	proto := strings.TrimSpace(card.ProtocolVersion)
	commitSHA := ""
	channel := ""
	peerOS := ""
	peerArch := ""
	isDev := false
	if card.Metadata != nil {
		if mv, ok := card.Metadata["version"].(string); ok && strings.TrimSpace(mv) != "" {
			ver = strings.TrimSpace(mv)
		}
		if mc, ok := card.Metadata["commit_sha"].(string); ok {
			commitSHA = strings.TrimSpace(mc)
		}
		if mp, ok := card.Metadata["protocol_version"].(string); ok && strings.TrimSpace(mp) != "" {
			proto = strings.TrimSpace(mp)
		}
		if mch, ok := card.Metadata["release_channel"].(string); ok {
			channel = strings.TrimSpace(mch)
		}
		if mos, ok := card.Metadata["os"].(string); ok {
			peerOS = strings.TrimSpace(mos)
		}
		if march, ok := card.Metadata["arch"].(string); ok {
			peerArch = strings.TrimSpace(march)
		}
		if md, ok := card.Metadata["is_dev_build"].(bool); ok {
			isDev = md
		}
	}
	if !isDev && IsDevVersion(ver) {
		isDev = true
	}

	out.Status = "online"
	out.Version = ver
	out.CommitSHA = commitSHA
	out.ProtocolVersion = proto
	out.ReleaseChannel = channel
	out.OS = peerOS
	out.Arch = peerArch
	if peerOS != "" && peerArch != "" {
		out.Platform = peerOS + "/" + peerArch
	}
	out.IsDevBuild = isDev
	out.VersionRelation = ComparePeerVersionRelation(localVer, ver, isDev)
	return out
}

func summarizeProbeError(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	if len(msg) > 140 {
		return msg[:140] + "…"
	}
	return msg
}
