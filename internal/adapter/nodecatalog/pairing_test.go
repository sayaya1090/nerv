package nodecatalog

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
