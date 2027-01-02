package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/port"
)

type leaseSource struct{ port.ExternalConnector }

func (leaseSource) Name() string                     { return "source" }
func (leaseSource) WebhookBodyIdentifiesEvent() bool { return true }

func TestWebhookLeaseCapacity(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "webhook-deliveries.json")
	seed := func(state string) {
		t.Helper()
		entries := make(map[string]webhookReplayEntry, maxWebhookReplayStoreEntries)
		expiry := time.Now().Add(24 * time.Hour).Unix()
		for i := range maxWebhookReplayStoreEntries {
			entries[strconv.Itoa(i)] = webhookReplayEntry{State: state, ExpiresAt: expiry, Token: "existing"}
		}
		raw, err := json.Marshal(entries)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	begin := func(id string) (func() error, func(), error) {
		s := &Service{stateRoot: root}
		return s.beginWebhookReplayLease(leaseSource{}, map[string]string{"X-GitHub-Delivery": id, "X-Nerv-Signature-256": id}, []byte("same verified body"), nil)
	}
	seed("committed")
	commit, _, err := begin("first")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := begin("changed"); !errors.Is(err, ErrWebhookDeliveryInFlight) {
		t.Fatalf("concurrent redelivery: %v", err)
	}
	if err := commit(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := begin("changed"); !errors.Is(err, ErrWebhookReplayDetected) {
		t.Fatalf("committed redelivery: %v", err)
	}
	seed("in_flight")
	if _, _, err := begin("new"); !errors.Is(err, ErrWebhookLeaseUnavailable) {
		t.Fatal("admitted request without room for a lease")
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	active, err := parseWebhookReplayStore(raw, time.Now().Unix())
	if err != nil || len(active) != maxWebhookReplayStoreEntries {
		t.Fatalf("entries=%d err=%v", len(active), err)
	}
	for _, ent := range active {
		if ent.Token != "existing" {
			t.Fatal("displaced an active lease")
		}
	}
}

func TestWebhookLeaseOwnership(t *testing.T) {
	for _, root := range []string{"", t.TempDir()} {
		s := &Service{stateRoot: root}
		begin := func() (func() error, func()) {
			t.Helper()
			commit, abort, err := s.beginWebhookReplayLease(leaseSource{}, nil, []byte("retry"), nil)
			if err != nil {
				t.Fatal(err)
			}
			return commit, abort
		}
		stale, release := begin()
		release()
		current, abort := begin()
		if err := stale(); !errors.Is(err, ErrWebhookLeaseUnavailable) {
			t.Fatal("released lease committed over retry")
		}
		abort()
		if err := current(); !errors.Is(err, ErrWebhookLeaseUnavailable) {
			t.Fatal("released lease committed after abort")
		}
		retry, _ := begin()
		if err := retry(); err != nil {
			t.Fatal(err)
		}
	}
}
