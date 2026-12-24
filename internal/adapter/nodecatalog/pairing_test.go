package nodecatalog

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/core/a2a"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func makePairingTestCerts(t *testing.T, dir string) (caPath, certAPath, keyAPath, certBPath, keyBPath string) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, _ := x509.ParseCertificate(caDER)
	caPath = filepath.Join(dir, "ca.pem")
	_ = os.WriteFile(caPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), 0o600)

	issue := func(name string, serial int64) (string, string) {
		k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		tmpl := &x509.Certificate{
			SerialNumber: big.NewInt(serial),
			Subject:      pkix.Name{CommonName: name},
			DNSNames:     []string{"localhost"},
			IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
			NotBefore:    time.Now().Add(-time.Hour),
			NotAfter:     time.Now().Add(24 * time.Hour),
			KeyUsage:     x509.KeyUsageDigitalSignature,
			ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, &k.PublicKey, caKey)
		if err != nil {
			t.Fatal(err)
		}
		kDER, _ := x509.MarshalECPrivateKey(k)
		cp := filepath.Join(dir, name+".pem")
		kp := filepath.Join(dir, name+".key")
		_ = os.WriteFile(cp, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
		_ = os.WriteFile(kp, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kDER}), 0o600)
		return cp, kp
	}
	certAPath, keyAPath = issue("node-a", 2)
	certBPath, keyBPath = issue("node-b", 3)
	return
}

func TestPairingInviteSingleUseExpiryAndAtomicPeerPersistence(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	caPath, certA, keyA, certB, keyB := makePairingTestCerts(t, dir)

	writeCatalog := func(id, listen, cert, key string) (*Catalog, string) {
		cfgPath := filepath.Join(dir, id+".json")
		raw, _ := json.Marshal(map[string]any{
			"id": id, "listen": listen, "ca": caPath, "cert": cert, "key": key, "peers": []any{},
		})
		if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		cat, err := Load(cfgPath, nil)
		if err != nil {
			t.Fatalf("Load %s: %v", id, err)
		}
		return cat, cfgPath
	}

	catA, _ := writeCatalog("node-a", "127.0.0.1:19443", certA, keyA)
	catB, cfgPathB := writeCatalog("node-b", "127.0.0.1:19444", certB, keyB)
	_, _, pinA := catA.LocalInfo()

	// 1. Node B issues single-use invite key.
	inviteKey, bundle, err := catB.CreateInvite(zone.Secure, "ws-nerv", "https://127.0.0.1:19444", 10*time.Minute)
	if err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	if !strings.HasPrefix(inviteKey, InviteKeyPrefix) {
		t.Fatalf("expected %s prefix, got %q", InviteKeyPrefix, inviteKey)
	}
	parsed, err := ParseInviteKey(inviteKey)
	if err != nil || parsed.NodeID != "node-b" || parsed.Project != "ws-nerv" || parsed.PairingToken != bundle.PairingToken {
		t.Fatalf("ParseInviteKey mismatch: %+v err=%v", parsed, err)
	}

	// 2. Expired token is rejected.
	if _, err := catB.AcceptPairing(PairingRequest{
		PairingToken: bundle.PairingToken,
		NodeID:       "node-a",
		URL:          "https://127.0.0.1:19443",
		CertSHA256:   pinA,
		Zone:         zone.Secure,
		Project:      "ws-nerv",
	}, bundle.ExpiresAt.Add(time.Second)); !errors.Is(err, ErrPairingTokenExpired) {
		t.Fatalf("expected ErrPairingTokenExpired, got %v", err)
	}

	// 3. Re-issue fresh invite and accept once; replay must be rejected.
	_, bundle2, err := catB.CreateInvite(zone.Secure, "ws-nerv", "https://127.0.0.1:19444", 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	peerA, err := catB.AcceptPairing(PairingRequest{
		PairingToken: bundle2.PairingToken,
		NodeID:       "node-a",
		URL:          "https://127.0.0.1:19443",
		CertSHA256:   pinA,
		Zone:         zone.Secure,
		Project:      "ws-nerv",
		SendHandoffs: true,
	}, time.Now().UTC())
	if err != nil || peerA.ID != "node-a" {
		t.Fatalf("AcceptPairing: peer=%+v err=%v", peerA, err)
	}
	if _, err := catB.AcceptPairing(PairingRequest{
		PairingToken: bundle2.PairingToken,
		NodeID:       "node-a",
		URL:          "https://127.0.0.1:19443",
		CertSHA256:   pinA,
		Zone:         zone.Secure,
		Project:      "ws-nerv",
	}, time.Now().UTC()); !errors.Is(err, ErrPairingTokenInvalid) {
		t.Fatalf("expected ErrPairingTokenInvalid on token replay, got %v", err)
	}

	// 4. UpdatePeerPublish persists atomically to nodes.json and survives Load().
	send := true
	if _, err := catB.UpdatePeerPublish("node-a", &send, []Publication{{Seat: "design-agent", Role: "Architect", Handoff: true}}); err != nil {
		t.Fatalf("UpdatePeerPublish: %v", err)
	}
	reloadedB, err := Load(cfgPathB, nil)
	if err != nil {
		t.Fatalf("reload node-b: %v", err)
	}
	peers := reloadedB.ListPeers()
	if len(peers) != 1 || len(peers[0].Publish) != 1 || peers[0].Publish[0].Seat != "design-agent" {
		t.Fatalf("reloaded peers mismatch: %+v", peers)
	}

	// 5. DeletePeer removes peer and persists atomically.
	if err := reloadedB.DeletePeer("node-a"); err != nil {
		t.Fatalf("DeletePeer: %v", err)
	}
	reloadedB2, err := Load(cfgPathB, nil)
	if err != nil || len(reloadedB2.ListPeers()) != 0 {
		t.Fatalf("expected 0 peers after DeletePeer, got %+v err=%v", reloadedB2.ListPeers(), err)
	}
}

func TestCatalogDirectMTLSPairingAndCertSpoofRejection(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	caPath, certA, keyA, certB, keyB := makePairingTestCerts(t, dir)

	writeCatalog := func(id, listen, cert, key string) *Catalog {
		cfgPath := filepath.Join(dir, id+".json")
		raw, _ := json.Marshal(map[string]any{
			"id": id, "listen": listen, "ca": caPath, "cert": cert, "key": key, "peers": []any{},
		})
		if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		cat, err := Load(cfgPath, func(ctx context.Context, p Peer) ([]Seat, error) {
			return []Seat{{ID: "helper-agent", Role: "Helper"}}, nil
		})
		if err != nil {
			t.Fatalf("Load %s: %v", id, err)
		}
		return cat
	}

	catA := writeCatalog("node-a", "127.0.0.1:0", certA, keyA)
	catB := writeCatalog("node-b", "127.0.0.1:0", certB, keyB)

	srvB := httptest.NewUnstartedServer(catB)
	srvB.TLS = catB.TLSConfig()
	srvB.StartTLS()
	defer srvB.Close()

	srvA := httptest.NewUnstartedServer(catA)
	srvA.TLS = catA.TLSConfig()
	srvA.StartTLS()
	defer srvA.Close()

	// 1. Before pairing, accessing Agent Card directly on node-b mTLS server must be forbidden (403).
	_, _, pinB := catB.LocalInfo()
	clientA := catA.DialPinnedClient(pinB)
	preResp, err := clientA.Get(srvB.URL + a2a.AgentCardPath)
	if err != nil {
		t.Fatalf("pre-pairing GET failed: %v", err)
	}
	preResp.Body.Close()
	if preResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 before pairing, got %d", preResp.StatusCode)
	}

	// 2. Spoofed cert_sha256 in PairingRequest (mismatched with mTLS client cert) must be rejected with 403.
	_, badBundle, err := catB.CreateInvite(zone.Secure, "ws-nerv", srvB.URL, 10*time.Minute)
	if err != nil {
		t.Fatalf("CreateInvite spoof: %v", err)
	}
	spoofBody, _ := json.Marshal(PairingRequest{
		PairingToken: badBundle.PairingToken,
		NodeID:       "node-a",
		URL:          srvA.URL,
		CertSHA256:   strings.Repeat("f", 64),
		Zone:         zone.Secure,
		Project:      "ws-nerv",
	})
	spoofResp, err := clientA.Post(srvB.URL+pairingRoute, "application/json", bytes.NewReader(spoofBody))
	if err != nil {
		t.Fatalf("spoof POST failed: %v", err)
	}
	spoofResp.Body.Close()
	if spoofResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on mismatched client cert fingerprint, got %d", spoofResp.StatusCode)
	}

	// 3. Direct mTLS pairing via PairWithRemote (no intermediate HTTPS reverse proxy required).
	inviteKey, _, err := catB.CreateInvite(zone.Secure, "ws-nerv", srvB.URL, 10*time.Minute)
	if err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	bundle, err := ParseInviteKey(inviteKey)
	if err != nil {
		t.Fatalf("ParseInviteKey: %v", err)
	}
	peerOnA, err := catA.PairWithRemote(context.Background(), bundle, srvA.URL, true, nil)
	if err != nil {
		t.Fatalf("PairWithRemote direct mTLS failed: %v", err)
	}
	if peerOnA.ID != "node-b" || len(peerOnA.Publish) != 0 {
		t.Fatalf("unexpected peer on node-a: %+v", peerOnA)
	}

	// 4. Immediately after pairing, node-a can fetch node-b's A2A Agent Card over the same mTLS listener.
	cardResp, err := clientA.Get(srvB.URL + a2a.AgentCardPath)
	if err != nil {
		t.Fatalf("post-pairing GET agent card failed: %v", err)
	}
	cardResp.Body.Close()
	if cardResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 after direct mTLS pairing, got %d", cardResp.StatusCode)
	}

	// 5. ProbeAllPeers against the real mTLS nodecatalog listener must report online (not HTTP 404)
	// and populate remote version/version_relation from /.well-known/agent.json.
	catA.SetLocalVersionInfo(NodeVersionInfo{
		Version:         "v1.2.0",
		CommitSHA:       "loc1200",
		ProtocolVersion: "1.0",
		ReleaseChannel:  "stable",
	})
	catB.SetLocalVersionInfo(NodeVersionInfo{
		Version:         "v1.3.0",
		CommitSHA:       "rem1300",
		ProtocolVersion: "1.0",
		ReleaseChannel:  "stable",
	})
	statuses := catA.ProbeAllPeers(context.Background(), nil)
	if len(statuses) != 1 {
		t.Fatalf("expected 1 probed peer status, got %d (%+v)", len(statuses), statuses)
	}
	st := statuses[0]
	if st.Status != "online" || st.Error != "" {
		t.Fatalf("expected paired mTLS peer online with empty error, got status=%q error=%q (%+v)", st.Status, st.Error, st)
	}
	if st.Version != "v1.3.0" || st.CommitSHA != "rem1300" || st.VersionRelation != "newer" {
		t.Fatalf("expected version=v1.3.0 commit=rem1300 relation=newer, got %+v", st)
	}
}

func TestCreateInviteRejectsWildcardListenAndWildcardAdvertiseURL(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ca, certA, keyA, _, _ := makePairingTestCerts(t, dir)

	newCat := func(listen string) *Catalog {
		cfgPath := filepath.Join(dir, "nodes-"+strings.NewReplacer(":", "_", ".", "_", "[", "", "]", "").Replace(listen)+".json")
		raw, _ := json.Marshal(config{
			ID:     "node-wild",
			Listen: listen,
			CA:     ca,
			Cert:   certA,
			Key:    keyA,
		})
		if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := Load(cfgPath, func(context.Context, Peer) ([]Seat, error) { return nil, nil })
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	// Wildcard listen addresses with empty advertiseURL must be rejected (never mint https://0.0.0.0:9444).
	for _, wildListen := range []string{"0.0.0.0:9444", "[::]:9444", ":9444"} {
		c := newCat(wildListen)
		if _, _, err := c.CreateInvite(zone.Secure, "ws-nerv", "", 5*time.Minute); err == nil {
			t.Fatalf("CreateInvite(listen=%q, advertiseURL=\"\") succeeded, want error", wildListen)
		}
	}

	// Explicit wildcard advertiseURL must also be rejected.
	cWild := newCat("0.0.0.0:9444")
	for _, badAdv := range []string{"https://0.0.0.0:9444", "https://[::]:9444"} {
		if _, _, err := cWild.CreateInvite(zone.Secure, "ws-nerv", badAdv, 5*time.Minute); err == nil {
			t.Fatalf("CreateInvite(advertiseURL=%q) succeeded, want error", badAdv)
		}
	}

	// Wildcard listen with an explicit routable advertiseURL must succeed.
	_, bundle, err := cWild.CreateInvite(zone.Secure, "ws-nerv", "https://node-a.example.com:9444", 5*time.Minute)
	if err != nil {
		t.Fatalf("CreateInvite with explicit routable URL: %v", err)
	}
	if bundle.URL != "https://node-a.example.com:9444" {
		t.Fatalf("bundle.URL = %q, want https://node-a.example.com:9444", bundle.URL)
	}

	// Concrete listen address with empty advertiseURL still falls back cleanly.
	cConcrete := newCat("10.0.0.10:9444")
	_, bundle2, err := cConcrete.CreateInvite(zone.Secure, "ws-nerv", "", 5*time.Minute)
	if err != nil {
		t.Fatalf("CreateInvite(listen=10.0.0.10:9444, empty advertiseURL): %v", err)
	}
	if bundle2.URL != "https://10.0.0.10:9444" {
		t.Fatalf("bundle2.URL = %q, want https://10.0.0.10:9444", bundle2.URL)
	}
}
