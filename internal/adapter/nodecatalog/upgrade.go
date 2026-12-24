package nodecatalog

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultReleaseFeedURL  = "https://api.github.com/repos/sayaya1090/nerv/releases"
	DefaultProtocolVersion = "1.0"
	DefaultStagingTTL      = 30 * time.Minute
	maxUpgradeArtifactSize = 256 << 20 // 256 MiB safety cap
)

// NodeVersionInfo describes the NERV binary & protocol version advertised via /api/a2a/card and peer metadata.
type NodeVersionInfo struct {
	Version         string `json:"version"`
	CommitSHA       string `json:"commit_sha,omitempty"`
	ProtocolVersion string `json:"protocol_version"`
	ReleaseChannel  string `json:"release_channel,omitempty"`
	OS              string `json:"os,omitempty"`
	Arch            string `json:"arch,omitempty"`
	IsDevBuild      bool   `json:"is_dev_build"`
}

// IsDevVersion reports whether v is a local/unreleased development build that must never trigger cluster sync.
func IsDevVersion(v string) bool {
	s := strings.ToLower(strings.TrimSpace(v))
	if s == "" || s == "dev" || s == "unknown" || s == "0.0.0" {
		return true
	}
	return strings.Contains(s, "-dev") || strings.Contains(s, "-dirty") || strings.Contains(s, "+dirty")
}

// parseSemverFull parses a "vMAJOR.MINOR.PATCH[-PRERELEASE][+BUILD]" string.
// Build metadata (+...) is stripped per SemVer 2.0.0 and does not affect precedence.
func parseSemverFull(v string) (major, minor, patch int, prerelease string, ok bool) {
	s := strings.TrimPrefix(strings.TrimSpace(v), "v")
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		prerelease = s[idx+1:]
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, 0, 0, "", false
	}
	maj, err1 := strconv.Atoi(parts[0])
	min, err2 := strconv.Atoi(parts[1])
	pat := 0
	var err3 error
	if len(parts) == 3 {
		pat, err3 = strconv.Atoi(parts[2])
	}
	if err1 != nil || err2 != nil || err3 != nil || maj < 0 || min < 0 || pat < 0 {
		return 0, 0, 0, "", false
	}
	return maj, min, pat, prerelease, true
}

// parseSemver parses a "vMAJOR.MINOR.PATCH" string into numeric components.
func parseSemver(v string) (major, minor, patch int, ok bool) {
	maj, min, pat, _, ok := parseSemverFull(v)
	return maj, min, pat, ok
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// compareNaturalIdent compares two non-empty alphanumeric identifiers with natural numeric ordering
// (e.g., "gauss9" < "gauss10" < "gauss91" < "gauss92", "rc2" < "rc10").
func compareNaturalIdent(a, b string) int {
	aNum, bNum := isAllDigits(a), isAllDigits(b)
	if aNum && bNum {
		ai, errA := strconv.Atoi(a)
		bi, errB := strconv.Atoi(b)
		if errA == nil && errB == nil {
			if ai < bi {
				return -1
			}
			if ai > bi {
				return 1
			}
			return 0
		}
	}
	// SemVer 2.0.0 §11.4.3: numeric identifiers always have lower precedence than non-numeric identifiers.
	if aNum != bNum {
		if aNum {
			return -1
		}
		return 1
	}

	ia, ib := 0, 0
	for ia < len(a) && ib < len(b) {
		aDig := a[ia] >= '0' && a[ia] <= '9'
		bDig := b[ib] >= '0' && b[ib] <= '9'
		if aDig && bDig {
			ja := ia
			for ja < len(a) && a[ja] >= '0' && a[ja] <= '9' {
				ja++
			}
			jb := ib
			for jb < len(b) && b[jb] >= '0' && b[jb] <= '9' {
				jb++
			}
			ai, errA := strconv.Atoi(a[ia:ja])
			bi, errB := strconv.Atoi(b[ib:jb])
			if errA == nil && errB == nil {
				if ai < bi {
					return -1
				}
				if ai > bi {
					return 1
				}
			} else if a[ia:ja] != b[ib:jb] {
				if a[ia:ja] < b[ib:jb] {
					return -1
				}
				return 1
			}
			ia, ib = ja, jb
			continue
		}
		if a[ia] != b[ib] {
			if a[ia] < b[ib] {
				return -1
			}
			return 1
		}
		ia++
		ib++
	}
	if ia < len(a) {
		return 1
	}
	if ib < len(b) {
		return -1
	}
	return 0
}

func comparePrerelease(a, b string) int {
	if a == b {
		return 0
	}
	// Per SemVer 2.0.0: a normal release version has higher precedence than a pre-release version.
	if a == "" {
		return 1
	}
	if b == "" {
		return -1
	}
	aParts := strings.Split(a, ".")
	bParts := strings.Split(b, ".")
	limit := len(aParts)
	if len(bParts) < limit {
		limit = len(bParts)
	}
	for i := 0; i < limit; i++ {
		if cmp := compareNaturalIdent(aParts[i], bParts[i]); cmp != 0 {
			return cmp
		}
	}
	if len(aParts) < len(bParts) {
		return -1
	}
	if len(aParts) > len(bParts) {
		return 1
	}
	return 0
}

// CompareSemver compares a and b; returns 1 if a > b, -1 if a < b, 0 if equal or unparseable.
// When MAJOR.MINOR.PATCH are equal, prerelease suffixes are compared (release > prerelease,
// with natural numeric ordering inside identifiers such as gauss9 < gauss10 < gauss91 < gauss92).
func CompareSemver(a, b string) int {
	aMaj, aMin, aPat, aPre, aOK := parseSemverFull(a)
	bMaj, bMin, bPat, bPre, bOK := parseSemverFull(b)
	if !aOK || !bOK {
		return 0
	}
	if aMaj != bMaj {
		if aMaj > bMaj {
			return 1
		}
		return -1
	}
	if aMin != bMin {
		if aMin > bMin {
			return 1
		}
		return -1
	}
	if aPat != bPat {
		if aPat > bPat {
			return 1
		}
		return -1
	}
	return comparePrerelease(aPre, bPre)
}

// ProtocolCompatible reports whether two peer protocol versions share the same major version.
func ProtocolCompatible(localProto, remoteProto string) bool {
	l := strings.TrimSpace(localProto)
	r := strings.TrimSpace(remoteProto)
	if l == "" || r == "" {
		return true
	}
	lMaj := strings.Split(strings.TrimPrefix(l, "v"), ".")[0]
	rMaj := strings.Split(strings.TrimPrefix(r, "v"), ".")[0]
	return lMaj == rMaj
}

// ReleaseEntry represents a single verified release returned from an official or mirror release feed.
type ReleaseEntry struct {
	Version     string `json:"version"`
	DownloadURL string `json:"download_url"`
	SHA256      string `json:"sha256"`
	Yanked      bool   `json:"yanked,omitempty"`
	Notes       string `json:"notes,omitempty"`
	PublishedAt string `json:"published_at,omitempty"`
}

// UpgradeState enumerates cluster upgrade lifecycle phases.
type UpgradeState string

const (
	UpgradeDetected        UpgradeState = "detected"
	UpgradePendingApproval UpgradeState = "pending_approval"
	UpgradeStaging         UpgradeState = "staging"
	UpgradeStaged          UpgradeState = "staged"
	UpgradeRollingOut      UpgradeState = "rolling_out"
	UpgradeCompleted       UpgradeState = "completed"
	UpgradeCancelled       UpgradeState = "cancelled"
	UpgradeFailed          UpgradeState = "failed"
)

// UpgradeManifest captures an immutable, single-source cluster upgrade plan and staging metadata.
type UpgradeManifest struct {
	UpgradeID    string            `json:"upgrade_id"`
	Version      string            `json:"version"`
	SHA256       string            `json:"sha256"`
	DownloadURL  string            `json:"download_url,omitempty"`
	FeedURL      string            `json:"feed_url"`
	Source       string            `json:"source"` // "peer_detect" | "manual"
	DetectedPeer string            `json:"detected_peer,omitempty"`
	State        UpgradeState      `json:"state"`
	CancelReason string            `json:"cancel_reason,omitempty"`
	TargetPeers    []string          `json:"target_peers,omitempty"`
	PeerStatuses   map[string]string `json:"peer_statuses,omitempty"`
	PeerErrors     map[string]string `json:"peer_errors,omitempty"`
	Platform       string            `json:"platform,omitempty"`
	DecisionID     string            `json:"decision_id,omitempty"`
	LocalApplied   bool              `json:"local_applied,omitempty"`
	LocalAppliedAt *time.Time        `json:"local_applied_at,omitempty"`
	LocalError     string            `json:"local_error,omitempty"`
	CreatedAt      time.Time         `json:"created_at"`
	ExpiresAt      time.Time         `json:"expires_at"`
	ArtifactPath   string            `json:"-"`
}

// ClusterUpgradeManager coordinates fail-closed release verification, single-download staging,
// mTLS peer artifact sharing, and automatic staging cleanup.
type ClusterUpgradeManager struct {
	mu             sync.Mutex
	stateDir       string
	localVersion   NodeVersionInfo
	feedURL        string
	httpClient     *http.Client
	upgrades       map[string]*UpgradeManifest
	order          []string
	stagingTTL     time.Duration
	localApplyOpts *PeerApplyOptions
}

// NewClusterUpgradeManager creates a ClusterUpgradeManager backed by stateDir/staging/upgrades.
func NewClusterUpgradeManager(stateDir string, local NodeVersionInfo, feedURL string, client *http.Client) *ClusterUpgradeManager {
	if strings.TrimSpace(local.ProtocolVersion) == "" {
		local.ProtocolVersion = DefaultProtocolVersion
	}
	local.IsDevBuild = local.IsDevBuild || IsDevVersion(local.Version)
	if strings.TrimSpace(feedURL) == "" {
		feedURL = DefaultReleaseFeedURL
	}
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return &ClusterUpgradeManager{
		stateDir:     strings.TrimSpace(stateDir),
		localVersion: local,
		feedURL:      strings.TrimSpace(feedURL),
		httpClient:   client,
		upgrades:     make(map[string]*UpgradeManifest),
		stagingTTL:   DefaultStagingTTL,
	}
}

func (m *ClusterUpgradeManager) LocalVersion() NodeVersionInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.localVersion
}

func (m *ClusterUpgradeManager) FeedURL() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.feedURL
}

func (m *ClusterUpgradeManager) SetFeedURL(raw string) error {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		clean = DefaultReleaseFeedURL
	}
	u, err := url.Parse(clean)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return errors.New("release_feed_url must be a valid http(s) URL")
	}
	m.mu.Lock()
	m.feedURL = clean
	m.mu.Unlock()
	return nil
}

func (m *ClusterUpgradeManager) SetHTTPClient(c *http.Client) {
	if c == nil {
		return
	}
	m.mu.Lock()
	m.httpClient = c
	m.mu.Unlock()
}

// SetLocalApplyOptions configures binary replacement and restart hooks used when
// the coordinator node applies a staged upgrade to itself.
func (m *ClusterUpgradeManager) SetLocalApplyOptions(opts PeerApplyOptions) {
	m.mu.Lock()
	cp := opts
	m.localApplyOpts = &cp
	m.mu.Unlock()
}

func (m *ClusterUpgradeManager) ListUpgrades() []UpgradeManifest {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]UpgradeManifest, 0, len(m.order))
	for i := len(m.order) - 1; i >= 0; i-- {
		if u, ok := m.upgrades[m.order[i]]; ok {
			out = append(out, cloneManifest(*u))
		}
	}
	return out
}

func (m *ClusterUpgradeManager) GetUpgrade(upgradeID string) (UpgradeManifest, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.upgrades[strings.TrimSpace(upgradeID)]
	if !ok {
		return UpgradeManifest{}, false
	}
	return cloneManifest(*u), true
}

func cloneManifest(in UpgradeManifest) UpgradeManifest {
	out := in
	out.TargetPeers = slices.Clone(in.TargetPeers)
	if in.LocalAppliedAt != nil {
		ts := *in.LocalAppliedAt
		out.LocalAppliedAt = &ts
	}
	if in.PeerStatuses != nil {
		out.PeerStatuses = make(map[string]string, len(in.PeerStatuses))
		for k, v := range in.PeerStatuses {
			out.PeerStatuses[k] = v
		}
	}
	if in.PeerErrors != nil {
		out.PeerErrors = make(map[string]string, len(in.PeerErrors))
		for k, v := range in.PeerErrors {
			out.PeerErrors[k] = v
		}
	}
	return out
}

func newUpgradeID() string {
	raw := make([]byte, 6)
	_, _ = rand.Read(raw)
	return "upg_" + hex.EncodeToString(raw)
}

// CheckFeed fetches and normalizes releases from feedURL (supporting both GitHub Releases JSON and simple mirror feeds).
func (m *ClusterUpgradeManager) CheckFeed(ctx context.Context, overrideURL string) ([]ReleaseEntry, string, error) {
	m.mu.Lock()
	targetURL := strings.TrimSpace(overrideURL)
	if targetURL == "" {
		targetURL = m.feedURL
	}
	client := m.httpClient
	m.mu.Unlock()

	u, err := url.Parse(targetURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, targetURL, errors.New("invalid release feed URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, targetURL, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, targetURL, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, targetURL, fmt.Errorf("release feed not found (HTTP 404)")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, targetURL, fmt.Errorf("release feed returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, targetURL, err
	}
	entries, err := parseReleaseFeedJSON(body)
	return entries, targetURL, err
}

func parseReleaseFeedJSON(body []byte) ([]ReleaseEntry, error) {
	// 1. Try mirror envelope: {"releases": [...]}
	var env struct {
		Releases []ReleaseEntry `json:"releases"`
	}
	if err := json.Unmarshal(body, &env); err == nil && env.Releases != nil {
		return env.Releases, nil
	}
	// 2. Try direct array (either ReleaseEntry or GitHub Releases schema)
	var rawList []map[string]any
	if err := json.Unmarshal(body, &rawList); err != nil {
		return nil, fmt.Errorf("invalid release feed JSON: %w", err)
	}
	out := make([]ReleaseEntry, 0, len(rawList))
	osArchHint := runtime.GOOS + "_" + runtime.GOARCH
	for _, item := range rawList {
		ver, _ := item["version"].(string)
		if ver == "" {
			ver, _ = item["tag_name"].(string)
		}
		ver = strings.TrimSpace(ver)
		if ver == "" {
			continue
		}
		yanked, _ := item["yanked"].(bool)
		if draft, _ := item["draft"].(bool); draft {
			yanked = true
		}
		dlURL, _ := item["download_url"].(string)
		sha, _ := item["sha256"].(string)
		notes, _ := item["notes"].(string)
		if notes == "" {
			notes, _ = item["body"].(string)
		}
		pubAt, _ := item["published_at"].(string)

		if dlURL == "" {
			if assets, ok := item["assets"].([]any); ok {
				for _, a := range assets {
					am, ok := a.(map[string]any)
					if !ok {
						continue
					}
					nm, _ := am["name"].(string)
					burl, _ := am["browser_download_url"].(string)
					if burl == "" {
						continue
					}
					if dlURL == "" || strings.Contains(strings.ToLower(nm), osArchHint) {
						dlURL = burl
						if dg, _ := am["digest"].(string); strings.HasPrefix(dg, "sha256:") {
							sha = strings.TrimPrefix(dg, "sha256:")
						} else if s2, _ := am["sha256"].(string); s2 != "" {
							sha = s2
						}
					}
				}
			}
		}
		out = append(out, ReleaseEntry{
			Version:     ver,
			DownloadURL: strings.TrimSpace(dlURL),
			SHA256:      strings.ToLower(strings.TrimSpace(sha)),
			Yanked:      yanked,
			Notes:       notes,
			PublishedAt: pubAt,
		})
	}
	return out, nil
}

// ProposeFromPeerVersion verifies a peer-advertised newer version against the configured release feed.
// If the version is a dev build, missing from the feed, yanked, or lacks a valid checksum/URL, it records
// a fail-closed Cancelled manifest and returns it without ever downloading anything.
func (m *ClusterUpgradeManager) ProposeFromPeerVersion(ctx context.Context, peerID, peerVersion string, targetPeers []string, overrideFeedURL string) (UpgradeManifest, error) {
	now := time.Now().UTC()
	ver := strings.TrimSpace(peerVersion)
	local := m.LocalVersion()

	recordCancelled := func(reason, feedUsed string) UpgradeManifest {
		man := &UpgradeManifest{
			UpgradeID:    newUpgradeID(),
			Version:      ver,
			FeedURL:      feedUsed,
			Source:       "peer_detect",
			DetectedPeer: strings.TrimSpace(peerID),
			State:        UpgradeCancelled,
			CancelReason: reason,
			TargetPeers:  slices.Clone(targetPeers),
			CreatedAt:    now,
			ExpiresAt:    now.Add(m.stagingTTL),
		}
		m.mu.Lock()
		m.upgrades[man.UpgradeID] = man
		m.order = append(m.order, man.UpgradeID)
		m.mu.Unlock()
		return cloneManifest(*man)
	}

	if IsDevVersion(ver) {
		return recordCancelled("dev_build_excluded", m.FeedURL()), nil
	}
	if !IsDevVersion(local.Version) && CompareSemver(ver, local.Version) <= 0 {
		return UpgradeManifest{}, fmt.Errorf("peer version %q is not newer than local version %q", ver, local.Version)
	}

	entries, usedFeed, err := m.CheckFeed(ctx, overrideFeedURL)
	if err != nil {
		return recordCancelled("release_feed_error: "+err.Error(), usedFeed), nil
	}
	return m.proposeFromEntries(ver, "peer_detect", peerID, targetPeers, usedFeed, entries, now)
}

// TriggerManualUpgrade verifies a manually chosen version against the official/mirror feed and creates
// a pending_approval UpgradeManifest (or auto-cancels fail-closed if missing/yanked).
func (m *ClusterUpgradeManager) TriggerManualUpgrade(ctx context.Context, version string, targetPeers []string, overrideFeedURL string) (UpgradeManifest, error) {
	now := time.Now().UTC()
	ver := strings.TrimSpace(version)
	if ver == "" {
		return UpgradeManifest{}, errors.New("target version is required")
	}
	if IsDevVersion(ver) {
		man := &UpgradeManifest{
			UpgradeID:    newUpgradeID(),
			Version:      ver,
			FeedURL:      m.FeedURL(),
			Source:       "manual",
			State:        UpgradeCancelled,
			CancelReason: "dev_build_excluded",
			TargetPeers:  slices.Clone(targetPeers),
			CreatedAt:    now,
			ExpiresAt:    now.Add(m.stagingTTL),
		}
		m.mu.Lock()
		m.upgrades[man.UpgradeID] = man
		m.order = append(m.order, man.UpgradeID)
		m.mu.Unlock()
		return cloneManifest(*man), nil
	}
	entries, usedFeed, err := m.CheckFeed(ctx, overrideFeedURL)
	if err != nil {
		return UpgradeManifest{}, err
	}
	return m.proposeFromEntries(ver, "manual", "", targetPeers, usedFeed, entries, now)
}

func (m *ClusterUpgradeManager) proposeFromEntries(ver, source, detectedPeer string, targetPeers []string, usedFeed string, entries []ReleaseEntry, now time.Time) (UpgradeManifest, error) {
	var matched *ReleaseEntry
	for i := range entries {
		if strings.EqualFold(strings.TrimSpace(entries[i].Version), ver) {
			matched = &entries[i]
			break
		}
	}
	if matched == nil || matched.Yanked || strings.TrimSpace(matched.DownloadURL) == "" || len(strings.TrimSpace(matched.SHA256)) != 64 {
		reason := "release_not_found_in_feed"
		if matched != nil && matched.Yanked {
			reason = "release_yanked"
		} else if matched != nil {
			reason = "release_missing_checksum_or_url"
		}
		man := &UpgradeManifest{
			UpgradeID:    newUpgradeID(),
			Version:      ver,
			FeedURL:      usedFeed,
			Source:       source,
			DetectedPeer: strings.TrimSpace(detectedPeer),
			State:        UpgradeCancelled,
			CancelReason: reason,
			TargetPeers:  slices.Clone(targetPeers),
			CreatedAt:    now,
			ExpiresAt:    now.Add(m.stagingTTL),
		}
		m.mu.Lock()
		m.upgrades[man.UpgradeID] = man
		m.order = append(m.order, man.UpgradeID)
		m.mu.Unlock()
		return cloneManifest(*man), nil
	}

	statuses := make(map[string]string, len(targetPeers))
	for _, pid := range targetPeers {
		if clean := strings.TrimSpace(pid); clean != "" {
			statuses[clean] = "pending"
		}
	}
	man := &UpgradeManifest{
		UpgradeID:    newUpgradeID(),
		Version:      matched.Version,
		SHA256:       strings.ToLower(strings.TrimSpace(matched.SHA256)),
		DownloadURL:  strings.TrimSpace(matched.DownloadURL),
		FeedURL:      usedFeed,
		Source:       source,
		DetectedPeer: strings.TrimSpace(detectedPeer),
		State:        UpgradePendingApproval,
		TargetPeers:  slices.Clone(targetPeers),
		PeerStatuses: statuses,
		CreatedAt:    now,
		ExpiresAt:    now.Add(m.stagingTTL),
	}
	m.mu.Lock()
	m.upgrades[man.UpgradeID] = man
	m.order = append(m.order, man.UpgradeID)
	m.mu.Unlock()
	return cloneManifest(*man), nil
}

// ApproveAndStage downloads the release artifact ONCE from the official/mirror URL, verifies its SHA-256
// checksum, and pins it inside `<stateDir>/staging/upgrades/<upgrade_id>/` for mTLS peer fan-out.
func (m *ClusterUpgradeManager) ApproveAndStage(ctx context.Context, upgradeID string) (UpgradeManifest, error) {
	m.mu.Lock()
	man, ok := m.upgrades[strings.TrimSpace(upgradeID)]
	if !ok {
		m.mu.Unlock()
		return UpgradeManifest{}, fmt.Errorf("upgrade %q not found", upgradeID)
	}
	if man.State == UpgradeStaged || man.State == UpgradeRollingOut || man.State == UpgradeCompleted {
		out := cloneManifest(*man)
		m.mu.Unlock()
		return out, nil
	}
	if man.State != UpgradePendingApproval {
		st := man.State
		m.mu.Unlock()
		return UpgradeManifest{}, fmt.Errorf("upgrade %q cannot be approved from state %s", upgradeID, st)
	}
	man.State = UpgradeStaging
	dlURL := man.DownloadURL
	expectedSHA := man.SHA256
	client := m.httpClient
	stageRoot := filepath.Join(m.stateDir, "staging", "upgrades", man.UpgradeID)
	m.mu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		m.failStaging(upgradeID, err.Error())
		return UpgradeManifest{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		m.failStaging(upgradeID, err.Error())
		return UpgradeManifest{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		_, _ = m.CancelAndCleanup(upgradeID, "artifact_deleted_at_approval")
		return UpgradeManifest{}, errors.New("release artifact no longer exists (HTTP 404); upgrade cancelled")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		m.failStaging(upgradeID, fmt.Sprintf("artifact download HTTP %d", resp.StatusCode))
		return UpgradeManifest{}, fmt.Errorf("artifact download failed with HTTP %d", resp.StatusCode)
	}

	if err := os.MkdirAll(stageRoot, 0o700); err != nil {
		m.failStaging(upgradeID, err.Error())
		return UpgradeManifest{}, err
	}
	artPath := filepath.Join(stageRoot, "nerv.bin")
	f, err := os.OpenFile(artPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		m.failStaging(upgradeID, err.Error())
		return UpgradeManifest{}, err
	}
	h := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxUpgradeArtifactSize))
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.RemoveAll(stageRoot)
		if copyErr == nil {
			copyErr = closeErr
		}
		m.failStaging(upgradeID, copyErr.Error())
		return UpgradeManifest{}, copyErr
	}
	actualSHA := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(actualSHA, expectedSHA) {
		_ = os.RemoveAll(stageRoot)
		_, _ = m.CancelAndCleanup(upgradeID, "sha256_mismatch")
		return UpgradeManifest{}, fmt.Errorf("artifact sha256 mismatch: got %s want %s", actualSHA, expectedSHA)
	}

	m.mu.Lock()
	man.ArtifactPath = artPath
	man.Platform = runtime.GOOS + "/" + runtime.GOARCH
	man.State = UpgradeStaged
	man.ExpiresAt = time.Now().UTC().Add(m.stagingTTL)
	snap := cloneManifest(*man)
	m.mu.Unlock()

	if rawMan, mErr := json.MarshalIndent(snap, "", "  "); mErr == nil {
		_ = os.WriteFile(filepath.Join(stageRoot, "manifest.json"), rawMan, 0o600)
	}
	return snap, nil
}

func (m *ClusterUpgradeManager) failStaging(upgradeID, reason string) {
	m.mu.Lock()
	if man, ok := m.upgrades[strings.TrimSpace(upgradeID)]; ok {
		man.State = UpgradeFailed
		man.CancelReason = reason
	}
	m.mu.Unlock()
}

// OpenStagedArtifact returns the local file path and manifest for a staged upgrade, recording peer download.
func (m *ClusterUpgradeManager) OpenStagedArtifact(upgradeID, peerID string) (string, UpgradeManifest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	man, ok := m.upgrades[strings.TrimSpace(upgradeID)]
	if !ok {
		return "", UpgradeManifest{}, fmt.Errorf("upgrade %q not found", upgradeID)
	}
	if man.State != UpgradeStaged && man.State != UpgradeRollingOut {
		return "", UpgradeManifest{}, fmt.Errorf("upgrade %q is not staged (state=%s)", upgradeID, man.State)
	}
	if time.Now().UTC().After(man.ExpiresAt) {
		_ = os.RemoveAll(filepath.Join(m.stateDir, "staging", "upgrades", man.UpgradeID))
		man.State = UpgradeCancelled
		man.CancelReason = "staging_expired"
		return "", UpgradeManifest{}, errors.New("staged upgrade has expired")
	}
	if pid := strings.TrimSpace(peerID); pid != "" {
		if man.PeerStatuses == nil {
			man.PeerStatuses = make(map[string]string)
		}
		man.PeerStatuses[pid] = "downloaded"
		man.State = UpgradeRollingOut
	}
	return man.ArtifactPath, cloneManifest(*man), nil
}

// PullAndVerifyFromCoordinator downloads a staged upgrade artifact from the coordinator over mTLS/HTTP,
// verifies its SHA-256 matches expectedSHA256, and writes it atomically to destPath.
func PullAndVerifyFromCoordinator(ctx context.Context, artifactURL, expectedSHA256, destPath string, client *http.Client) (string, error) {
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, artifactURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("staging artifact fetch returned HTTP %d", resp.StatusCode)
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o700); err != nil {
		return "", err
	}
	tmpPath := destPath + ".tmp"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o700)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxUpgradeArtifactSize))
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tmpPath)
		if copyErr == nil {
			copyErr = closeErr
		}
		return "", copyErr
	}
	gotSHA := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(gotSHA, strings.TrimSpace(expectedSHA256)) {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("peer sha256 verification failed: got %s want %s", gotSHA, expectedSHA256)
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return gotSHA, nil
}

// MarkPeerApplied records a peer's verified apply status. Once all target peers converge, the upgrade
// transitions to UpgradeCompleted and the temporary staging directory is automatically cleaned up.
func (m *ClusterUpgradeManager) MarkPeerApplied(upgradeID, peerID string) (UpgradeManifest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	man, ok := m.upgrades[strings.TrimSpace(upgradeID)]
	if !ok {
		return UpgradeManifest{}, fmt.Errorf("upgrade %q not found", upgradeID)
	}
	pid := strings.TrimSpace(peerID)
	if pid != "" {
		if man.PeerStatuses == nil {
			man.PeerStatuses = make(map[string]string)
		}
		man.PeerStatuses[pid] = "applied"
		delete(man.PeerErrors, pid)
	}
	allDone := true
	for _, tp := range man.TargetPeers {
		if man.PeerStatuses[tp] != "applied" {
			allDone = false
			break
		}
	}
	if allDone {
		man.State = UpgradeCompleted
		m.cleanupStagingLocked(man)
	}
	return cloneManifest(*man), nil
}

// CancelAndCleanup cancels an upgrade and deletes its temporary staging directory immediately.
func (m *ClusterUpgradeManager) CancelAndCleanup(upgradeID, reason string) (UpgradeManifest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	man, ok := m.upgrades[strings.TrimSpace(upgradeID)]
	if !ok {
		return UpgradeManifest{}, fmt.Errorf("upgrade %q not found", upgradeID)
	}
	man.State = UpgradeCancelled
	if strings.TrimSpace(reason) != "" {
		man.CancelReason = strings.TrimSpace(reason)
	}
	m.cleanupStagingLocked(man)
	return cloneManifest(*man), nil
}

func (m *ClusterUpgradeManager) cleanupStagingLocked(man *UpgradeManifest) {
	if man == nil || m.stateDir == "" || man.UpgradeID == "" {
		return
	}
	_ = os.RemoveAll(filepath.Join(m.stateDir, "staging", "upgrades", man.UpgradeID))
	man.ArtifactPath = ""
}

func allPeersAppliedLocked(man *UpgradeManifest) bool {
	if man == nil {
		return true
	}
	for _, tp := range man.TargetPeers {
		if man.PeerStatuses[tp] != "applied" {
			return false
		}
	}
	return true
}

func fileSHA256Hex(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, maxUpgradeArtifactSize)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ApplyLocalUpgrade verifies the staged artifact's SHA-256 checksum, replaces the local
// coordinator binary atomically (with .prev backup), records local_applied status,
// completes and cleans up staging if no unapplied target peers remain, and invokes
// any configured RestartFunc.
func (m *ClusterUpgradeManager) ApplyLocalUpgrade(ctx context.Context, upgradeID string) (UpgradeManifest, error) {
	m.mu.Lock()
	var opts PeerApplyOptions
	if m.localApplyOpts != nil {
		opts = *m.localApplyOpts
	}
	m.mu.Unlock()
	return m.ApplyLocalUpgradeWithOptions(ctx, upgradeID, opts, true)
}

// ApplyLocalUpgradeWithOptions performs local self-upgrade with explicit PeerApplyOptions.
// Callers serving an HTTP response can set invokeRestart=false and trigger opts.RestartFunc
// asynchronously after flushing the response.
func (m *ClusterUpgradeManager) ApplyLocalUpgradeWithOptions(ctx context.Context, upgradeID string, opts PeerApplyOptions, invokeRestart bool) (UpgradeManifest, error) {
	cleanID := strings.TrimSpace(upgradeID)
	m.mu.Lock()
	man, ok := m.upgrades[cleanID]
	if !ok {
		m.mu.Unlock()
		return UpgradeManifest{}, fmt.Errorf("upgrade %q not found", upgradeID)
	}
	if man.LocalApplied && man.State == UpgradeCompleted {
		out := cloneManifest(*man)
		m.mu.Unlock()
		return out, nil
	}
	if man.State != UpgradeStaged && man.State != UpgradeRollingOut {
		st := man.State
		m.mu.Unlock()
		return UpgradeManifest{}, fmt.Errorf("upgrade %q is not staged (state=%s)", upgradeID, st)
	}
	if !man.ExpiresAt.IsZero() && time.Now().UTC().After(man.ExpiresAt) {
		m.cleanupStagingLocked(man)
		man.State = UpgradeCancelled
		man.CancelReason = "staging_expired"
		m.mu.Unlock()
		return UpgradeManifest{}, errors.New("staged upgrade has expired")
	}
	artPath := strings.TrimSpace(man.ArtifactPath)
	if artPath == "" && m.stateDir != "" {
		artPath = filepath.Join(m.stateDir, "staging", "upgrades", man.UpgradeID, "nerv.bin")
	}
	expectedSHA := strings.TrimSpace(man.SHA256)
	snapBefore := cloneManifest(*man)
	m.mu.Unlock()

	if artPath == "" {
		return UpgradeManifest{}, errors.New("staged artifact path is unavailable")
	}
	actualSHA, err := fileSHA256Hex(artPath)
	if err != nil {
		m.recordLocalError(cleanID, err.Error())
		return UpgradeManifest{}, fmt.Errorf("read staged artifact: %w", err)
	}
	if expectedSHA != "" && !strings.EqualFold(actualSHA, expectedSHA) {
		msg := fmt.Sprintf("staged artifact sha256 mismatch: got %s want %s", actualSHA, expectedSHA)
		m.recordLocalError(cleanID, msg)
		return UpgradeManifest{}, errors.New(msg)
	}

	var applyErr error
	if opts.ApplyFunc != nil {
		applyErr = opts.ApplyFunc(ctx, artPath, snapBefore)
	} else {
		targetBin := strings.TrimSpace(opts.BinaryPath)
		if targetBin == "" {
			if exe, eErr := os.Executable(); eErr == nil {
				targetBin = exe
			}
		}
		applyErr = AtomicReplaceBinary(artPath, targetBin)
	}
	if applyErr != nil {
		m.recordLocalError(cleanID, applyErr.Error())
		return UpgradeManifest{}, applyErr
	}

	now := time.Now().UTC()
	m.mu.Lock()
	man, ok = m.upgrades[cleanID]
	if !ok {
		m.mu.Unlock()
		return UpgradeManifest{}, fmt.Errorf("upgrade %q not found", upgradeID)
	}
	man.LocalApplied = true
	man.LocalAppliedAt = &now
	man.LocalError = ""
	if allPeersAppliedLocked(man) {
		man.State = UpgradeCompleted
		m.cleanupStagingLocked(man)
	}
	snapAfter := cloneManifest(*man)
	m.mu.Unlock()

	if invokeRestart && opts.RestartFunc != nil {
		if rErr := opts.RestartFunc(ctx, snapAfter); rErr != nil {
			m.recordLocalError(cleanID, fmt.Sprintf("applied locally but restart hook failed: %v", rErr))
			return snapAfter, fmt.Errorf("applied locally but restart hook failed: %w", rErr)
		}
	}
	return snapAfter, nil
}

func (m *ClusterUpgradeManager) recordLocalError(upgradeID, msg string) {
	m.mu.Lock()
	if man, ok := m.upgrades[strings.TrimSpace(upgradeID)]; ok {
		man.LocalError = strings.TrimSpace(msg)
	}
	m.mu.Unlock()
}

// RecordPeerError records the latest apply/sync failure detail for a specific target peer.
func (m *ClusterUpgradeManager) RecordPeerError(upgradeID, peerID, msg string) {
	if m == nil {
		return
	}
	pid := strings.TrimSpace(peerID)
	if pid == "" {
		return
	}
	m.mu.Lock()
	if man, ok := m.upgrades[strings.TrimSpace(upgradeID)]; ok {
		if man.PeerErrors == nil {
			man.PeerErrors = make(map[string]string)
		}
		clean := strings.TrimSpace(msg)
		if clean == "" {
			delete(man.PeerErrors, pid)
		} else {
			man.PeerErrors[pid] = clean
		}
	}
	m.mu.Unlock()
}

// PruneTargetPeer removes a deleted peer from target_peers and peer_statuses of all active
// upgrade sessions so deleted peers never leave staged sessions permanently stuck at 0/N.
// If a staged or rolling-out session has already been applied locally and no unapplied target
// peers remain, it transitions to UpgradeCompleted and cleans up its staging directory.
func (m *ClusterUpgradeManager) PruneTargetPeer(peerID string) []UpgradeManifest {
	if m == nil {
		return nil
	}
	pid := strings.TrimSpace(peerID)
	if pid == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var updated []UpgradeManifest
	for _, man := range m.upgrades {
		switch man.State {
		case UpgradeDetected, UpgradePendingApproval, UpgradeStaging, UpgradeStaged, UpgradeRollingOut:
		default:
			continue
		}
		changed := false
		if slices.Contains(man.TargetPeers, pid) {
			man.TargetPeers = slices.DeleteFunc(man.TargetPeers, func(id string) bool {
				return id == pid
			})
			changed = true
		}
		if man.PeerStatuses != nil {
			if _, exists := man.PeerStatuses[pid]; exists {
				delete(man.PeerStatuses, pid)
				changed = true
			}
		}
		if !changed {
			continue
		}
		if (man.State == UpgradeStaged || man.State == UpgradeRollingOut) && man.LocalApplied && allPeersAppliedLocked(man) {
			man.State = UpgradeCompleted
			m.cleanupStagingLocked(man)
		}
		updated = append(updated, cloneManifest(*man))
	}
	return updated
}
