package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// HandleExternalWebhook verifies HMAC-SHA256 webhook authenticity, enforces timestamp freshness & delivery-ID/payload
// replay deduplication, and ingests the resulting Issue / PR Thin Governance Envelopes.
func (s *Service) HandleExternalWebhook(ctx context.Context, name string, headers map[string]string, body []byte) (SyncSummary, error) {
	return s.HandleExternalWebhookWithPRNotify(ctx, name, headers, body, nil)
}

// HandleExternalWebhookWithPRNotify dispatches a display hint after verified
// ingestion commits, before unrelated issue closures or back-merge work.
func (s *Service) HandleExternalWebhookWithPRNotify(ctx context.Context, name string, headers map[string]string, body []byte, notify func(SyncSummary)) (SyncSummary, error) {
	rev := s.ConnectorRevision()
	conn, err := s.resolveConnector(name)
	if err != nil {
		return SyncSummary{}, err
	}
	if tsRaw := webhookHeaderCI(headers, "X-Nerv-Timestamp"); tsRaw != "" {
		tsSec, parseErr := strconv.ParseInt(tsRaw, 10, 64)
		if parseErr != nil {
			return SyncSummary{}, port.ErrInvalidWebhookSignature
		}
		diff := time.Now().Unix() - tsSec
		if diff < -300 || diff > 300 {
			return SyncSummary{}, port.ErrInvalidWebhookSignature
		}
	}
	issues, prs, err := conn.VerifyAndParseWebhook(headers, body)
	if err != nil {
		return SyncSummary{}, err
	}
	if err := validateWebhookEventFreshness(body, time.Now()); err != nil {
		return SyncSummary{}, err
	}
	commitReplay, abortReplay, err := s.beginWebhookReplayLease(conn, headers, body, nil)
	if err != nil {
		return SyncSummary{}, err
	}
	sum, ingestErr := s.IngestExternalItems(ctx, conn.Name(), conn.Zone(), issues, prs)
	if ingestErr != nil {
		abortReplay()
		return SyncSummary{}, ingestErr
	}
	if cErr := commitReplay(); cErr != nil {
		return SyncSummary{}, cErr
	}
	if src, ok := conn.(port.PullRequestChangeSource); ok && s.ConnectorRevision() == rev {
		sum.Changes = src.PullRequestChanges(headers, body)
		sum.Revision = rev
		if notify != nil && len(sum.Changes) != 0 {
			notify(sum)
		}
	}
	if source, ok := conn.(port.BackMergeWakeSource); ok && conn.Zone() == zone.Secure {
		if hint, valid := source.BackMergeWake(headers, body); valid && hint.Repository == conn.Target() {
			s.applyBackMergeWake(ctx, conn.Name(), hint)
		}
	}
	sum.IssuesUpdated += s.ReconcilePendingReleaseClosesForConnector(ctx, conn.Zone(), conn.Name())
	return sum, nil
}

func webhookHeaderCI(headers map[string]string, name string) string {
	for k, v := range headers {
		if strings.EqualFold(strings.TrimSpace(k), name) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// validateWebhookEventFreshness rejects stale (>24h old) or far-future (>15m) signed webhook events
// whenever the provider payload carries an explicit event timestamp (`event_time`, `timestamp`, or
// `issue`/`pull_request`/`object_attributes` `updated_at`), preventing delayed replay of captured events.
func validateWebhookEventFreshness(body []byte, now time.Time) error {
	if len(body) == 0 {
		return nil
	}
	var probe struct {
		EventTime int64  `json:"event_time"`
		Timestamp string `json:"timestamp"`
		Issue     struct {
			UpdatedAt string `json:"updated_at"`
		} `json:"issue"`
		PullRequest struct {
			UpdatedAt string `json:"updated_at"`
		} `json:"pull_request"`
		ObjectAttributes struct {
			UpdatedAt string `json:"updated_at"`
		} `json:"object_attributes"`
	}
	if err := json.Unmarshal(body, &probe); err != nil {
		return nil
	}
	const maxPast = 24 * time.Hour
	const maxFuture = 15 * time.Minute
	checkTime := func(evTime time.Time) error {
		age := now.Sub(evTime)
		if age > maxPast || age < -maxFuture {
			return ErrWebhookReplayDetected
		}
		return nil
	}
	if probe.EventTime > 0 {
		return checkTime(time.Unix(probe.EventTime, 0))
	}
	for _, cand := range []string{probe.Timestamp, probe.Issue.UpdatedAt, probe.PullRequest.UpdatedAt, probe.ObjectAttributes.UpdatedAt} {
		raw := strings.TrimSpace(cand)
		if raw == "" {
			continue
		}
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05 MST"} {
			if parsed, err := time.Parse(layout, raw); err == nil {
				return checkTime(parsed)
			}
		}
	}
	return nil
}

const (
	webhookDeliveryIDRetentionSec = 365 * 24 * 3600 // 1-year retention for explicit delivery UUIDs
	webhookSignatureRetentionSec  = 30 * 24 * 3600  // 30-day retention for signature+body digests
	webhookInFlightLeaseSec       = 120             // 2-minute lease while ledger ingestion is in progress
	maxWebhookReplayStoreEntries  = 10000
)

type webhookReplayEntry struct {
	State     string `json:"state"` // "in_flight" | "committed"
	Token     string `json:"token,omitempty"`
	ExpiresAt int64  `json:"expires_at"`
}

func parseWebhookReplayStore(raw []byte, nowUnix int64) (map[string]webhookReplayEntry, error) {
	active := make(map[string]webhookReplayEntry)
	if len(strings.TrimSpace(string(raw))) == 0 {
		return active, nil
	}
	var structured map[string]webhookReplayEntry
	if err := json.Unmarshal(raw, &structured); err == nil {
		for k, ent := range structured {
			if ent.State == "" {
				return nil, fmt.Errorf("%w: entry %q missing state", ErrWebhookReplayStoreCorrupt, k)
			}
			if ent.ExpiresAt >= nowUnix {
				active[k] = ent
			}
		}
		return active, nil
	}
	// Backward-compatible upgrade for legacy map[string]int64 stores.
	var legacy map[string]int64
	if err := json.Unmarshal(raw, &legacy); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrWebhookReplayStoreCorrupt, err)
	}
	for k, exp := range legacy {
		if exp >= nowUnix {
			active[k] = webhookReplayEntry{State: "committed", ExpiresAt: exp}
		}
	}
	return active, nil
}

// beginWebhookReplayLease acquires an `in_flight` lease for a webhook delivery before ledger writes.
// Concurrent duplicate deliveries fail with ErrWebhookDeliveryInFlight; already-committed deliveries fail
// with ErrWebhookReplayDetected; failed ledger writes call `abort()` to release the `in_flight` lease so
// provider retries can re-ingest cleanly without losing the event.
func (s *Service) beginWebhookReplayLease(conn port.ExternalConnector, headers map[string]string, body []byte, extraKeys []string) (func() error, func(), error) {
	connectorName := conn.Name()
	nowUnix := time.Now().Unix()
	leaseToken := rand.Text()

	type replayKey struct {
		key string
		exp int64
	}
	var keys []replayKey
	for _, hName := range []string{"X-GitHub-Delivery", "X-Gitlab-Event-UUID", "X-Nerv-Delivery"} {
		if id := webhookHeaderCI(headers, hName); id != "" {
			keys = append(keys, replayKey{key: connectorName + ":id:" + id, exp: nowUnix + webhookDeliveryIDRetentionSec})
		}
	}
	for _, ek := range extraKeys {
		if clean := strings.TrimSpace(ek); clean != "" {
			keys = append(keys, replayKey{key: clean, exp: nowUnix + webhookDeliveryIDRetentionSec})
		}
	}
	// Keep the old signature key for existing stores. Reserve the additional
	// identity atomically with it, only after authentication. Never use header
	// presence alone to select a provider's deduplication policy.
	if policy, ok := conn.(port.WebhookBodyIdentity); ok && policy.WebhookBodyIdentifiesEvent() {
		digest := sha256.Sum256(body)
		keys = append(keys, replayKey{key: connectorName + ":body:" + hex.EncodeToString(digest[:]), exp: nowUnix + webhookSignatureRetentionSec})
	}
	sigCombined := webhookHeaderCI(headers, "X-Slack-Signature") + "|" +
		webhookHeaderCI(headers, "X-Slack-Request-Timestamp") + "|" +
		webhookHeaderCI(headers, "X-Hub-Signature-256") + "|" +
		webhookHeaderCI(headers, "X-Nerv-Signature-256") + "|" +
		webhookHeaderCI(headers, "Sentry-Hook-Signature")
	h := sha256.New()
	_, _ = h.Write([]byte(connectorName + "\x00" + sigCombined + "\x00"))
	_, _ = h.Write(body)
	keys = append(keys, replayKey{key: connectorName + ":sig:" + hex.EncodeToString(h.Sum(nil)), exp: nowUnix + webhookSignatureRetentionSec})

	// Check the whole reservation before changing any key. A slow ingestion
	// must not commit a replacement lease acquired by a retry.
	commitKeys := func(active map[string]webhookReplayEntry, now int64) error {
		for _, rk := range keys {
			cur := active[rk.key]
			if cur.State != "in_flight" || cur.Token != leaseToken || cur.ExpiresAt < now {
				return fmt.Errorf("%w: lease lost", ErrWebhookLeaseUnavailable)
			}
		}
		for _, rk := range keys {
			active[rk.key] = webhookReplayEntry{State: "committed", ExpiresAt: now + (rk.exp - nowUnix)}
		}
		return nil
	}

	if strings.TrimSpace(s.stateRoot) == "" {
		s.evidenceMu.Lock()
		if s.memWebhookNonces == nil {
			s.memWebhookNonces = make(map[string]webhookReplayEntry)
		}
		for k, ent := range s.memWebhookNonces {
			if ent.ExpiresAt < nowUnix {
				delete(s.memWebhookNonces, k)
			}
		}
		for _, rk := range keys {
			if ent, seen := s.memWebhookNonces[rk.key]; seen && ent.ExpiresAt >= nowUnix {
				s.evidenceMu.Unlock()
				if ent.State == "in_flight" {
					return nil, nil, ErrWebhookDeliveryInFlight
				}
				return nil, nil, ErrWebhookReplayDetected
			}
		}
		for _, rk := range keys {
			s.memWebhookNonces[rk.key] = webhookReplayEntry{
				State:     "in_flight",
				Token:     leaseToken,
				ExpiresAt: nowUnix + webhookInFlightLeaseSec,
			}
		}
		s.evidenceMu.Unlock()

		commit := func() error {
			s.evidenceMu.Lock()
			defer s.evidenceMu.Unlock()
			return commitKeys(s.memWebhookNonces, time.Now().Unix())
		}
		abort := func() {
			s.evidenceMu.Lock()
			defer s.evidenceMu.Unlock()
			for _, rk := range keys {
				if cur, ok := s.memWebhookNonces[rk.key]; ok && cur.State == "in_flight" && cur.Token == leaseToken {
					delete(s.memWebhookNonces, rk.key)
				}
			}
		}
		return commit, abort, nil
	}

	if err := os.MkdirAll(s.stateRoot, 0o700); err != nil {
		return nil, nil, err
	}
	lockPath := filepath.Join(s.stateRoot, "webhook-deliveries.json.lock")
	target := filepath.Join(s.stateRoot, "webhook-deliveries.json")

	writeStore := func(active map[string]webhookReplayEntry) error {
		if len(active) > maxWebhookReplayStoreEntries {
			if err := evictOldestReplayEntries(active, maxWebhookReplayStoreEntries); err != nil {
				return err
			}
		}
		data, err := json.Marshal(active)
		if err != nil {
			return err
		}
		tmp := target + ".tmp"
		if err := os.WriteFile(tmp, data, 0o600); err != nil {
			return err
		}
		return os.Rename(tmp, target)
	}

	s.evidenceMu.Lock()
	acquireErr := withExclusiveFileLock(lockPath, func() error {
		raw, rErr := os.ReadFile(target)
		if rErr != nil && !errors.Is(rErr, os.ErrNotExist) {
			return fmt.Errorf("%w: %v", ErrWebhookReplayStoreCorrupt, rErr)
		}
		var active map[string]webhookReplayEntry
		if rErr == nil {
			var pErr error
			active, pErr = parseWebhookReplayStore(raw, nowUnix)
			if pErr != nil {
				return pErr
			}
		} else {
			active = make(map[string]webhookReplayEntry)
		}
		for _, rk := range keys {
			if ent, seen := active[rk.key]; seen && ent.ExpiresAt >= nowUnix {
				if ent.State == "in_flight" {
					return ErrWebhookDeliveryInFlight
				}
				return ErrWebhookReplayDetected
			}
		}
		for _, rk := range keys {
			active[rk.key] = webhookReplayEntry{
				State:     "in_flight",
				Token:     leaseToken,
				ExpiresAt: nowUnix + webhookInFlightLeaseSec,
			}
		}
		return writeStore(active)
	})
	s.evidenceMu.Unlock()
	if acquireErr != nil {
		return nil, nil, acquireErr
	}

	commit := func() error {
		s.evidenceMu.Lock()
		defer s.evidenceMu.Unlock()
		return withExclusiveFileLock(lockPath, func() error {
			commitNow := time.Now().Unix()
			raw, rErr := os.ReadFile(target)
			if rErr != nil && !errors.Is(rErr, os.ErrNotExist) {
				return fmt.Errorf("%w: %v", ErrWebhookReplayStoreCorrupt, rErr)
			}
			active, pErr := parseWebhookReplayStore(raw, commitNow)
			if pErr != nil {
				return pErr
			}
			if err := commitKeys(active, commitNow); err != nil {
				return err
			}
			return writeStore(active)
		})
	}
	abort := func() {
		s.evidenceMu.Lock()
		defer s.evidenceMu.Unlock()
		_ = withExclusiveFileLock(lockPath, func() error {
			abortNow := time.Now().Unix()
			raw, rErr := os.ReadFile(target)
			if rErr != nil {
				return nil
			}
			active, pErr := parseWebhookReplayStore(raw, abortNow)
			if pErr != nil {
				return nil
			}
			changed := false
			for _, rk := range keys {
				if cur, ok := active[rk.key]; ok && cur.State == "in_flight" && cur.Token == leaseToken {
					delete(active, rk.key)
					changed = true
				}
			}
			if !changed {
				return nil
			}
			return writeStore(active)
		})
	}
	return commit, abort, nil
}

func evictOldestReplayEntries(active map[string]webhookReplayEntry, limit int) error {
	type kv struct {
		k   string
		exp int64
	}
	// Short-lived leases expire before committed records. Evicting them
	// would admit duplicate deliveries while ingestion is still running.
	excess := len(active) - limit
	all := make([]kv, 0, len(active))
	for k, ent := range active {
		if ent.State == "committed" {
			all = append(all, kv{k: k, exp: ent.ExpiresAt})
		}
	}
	if len(all) < excess {
		return fmt.Errorf("%w: no capacity for reservation", ErrWebhookLeaseUnavailable)
	}
	slices.SortFunc(all, func(a, b kv) int {
		if a.exp != b.exp {
			if a.exp < b.exp {
				return -1
			}
			return 1
		}
		return strings.Compare(a.k, b.k)
	})
	for i := 0; i < excess; i++ {
		delete(active, all[i].k)
	}
	return nil
}
