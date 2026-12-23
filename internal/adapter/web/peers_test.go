package web

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/nodecatalog"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/workspace"
)

func makeWebPeerCerts(t *testing.T, dir string) (caPath, certA, keyA, certB, keyB string) {
	t.Helper()
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "web-peer-ca"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	caDER, _ := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	caCert, _ := x509.ParseCertificate(caDER)
	caPath = filepath.Join(dir, "ca.pem")
	_ = os.WriteFile(caPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), 0o600)
	issue := func(name string, serial int64) (string, string) {
		k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		tmpl := &x509.Certificate{
			SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: name},
			DNSNames: []string{"localhost"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
			KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		}
		der, _ := x509.CreateCertificate(rand.Reader, tmpl, caCert, &k.PublicKey, caKey)
		kDER, _ := x509.MarshalECPrivateKey(k)
		cp, kp := filepath.Join(dir, name+".pem"), filepath.Join(dir, name+".key")
		_ = os.WriteFile(cp, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
		_ = os.WriteFile(kp, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kDER}), 0o600)
		return cp, kp
	}
	certA, keyA = issue("node-a", 2)
	certB, keyB = issue("node-b", 3)
	return
}

func TestPeerPairingHTTP_BidirectionalAutoPairWorkspaceGuardAndPublishToggle(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	caPath, certA, keyA, certB, keyB := makeWebPeerCerts(t, dir)

	newNodeServer := func(id, cert, key string, ws map[string]workspace.Workspace) (*Server, *nodecatalog.Catalog) {
		cfgPath := filepath.Join(dir, id+".json")
		raw, _ := json.Marshal(map[string]any{
			"id": id, "listen": "127.0.0.1:0", "ca": caPath, "cert": cert, "key": key, "peers": []any{},
		})
		_ = os.WriteFile(cfgPath, raw, 0o600)
		cat, err := nodecatalog.Load(cfgPath, nil)
		if err != nil {
			t.Fatalf("Load %s: %v", id, err)
		}
		st, _ := jsonl.New(t.TempDir())
		svc := app.NewService(st, declass.New())
		if len(ws) > 0 {
			svc.WithWorkspaces(ws)
		}
		srv, err := NewServer(svc, st, Config{
			SessionToken: "sec-" + id,
			OpenToken:    "open-" + id,
			NodeCatalog:  cat,
			StaticRoot:   t.TempDir(),
		})
		if err != nil {
			t.Fatalf("NewServer %s: %v", id, err)
		}
		t.Cleanup(srv.Close)
		return srv, cat
	}

	srvA, catA := newNodeServer("node-a", certA, keyA, nil) // Node A does NOT have ws-collab yet!
	srvB, catB := newNodeServer("node-b", certB, keyB, map[string]workspace.Workspace{
		"ws-collab": {ID: "ws-collab", Name: "ws-collab"},
	})

	// Host Node B on a real httptest TLS server so Node A's PairWithRemote reaches POST /api/peers/pair!
	tsB := httptest.NewTLSServer(srvB)
	t.Cleanup(tsB.Close)
	srvA.peerPairClient = tsB.Client()

	doReq := func(srv *Server, method, path, tok, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "https://127.0.0.1:18180"+path, bytes.NewBufferString(body))
		req.Header.Set("Origin", "https://127.0.0.1:18180")
		req.Header.Set("X-Nerv-Token", tok)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	// 1. Non-admin cannot issue invite (403).
	if rec := doReq(srvB, http.MethodPost, "/api/peers/invite", "open-node-b", `{"zone":"secure","project":"ws-collab"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin invite: got %d, want 403", rec.Code)
	}

	// 2. Node B admin issues one-time invite key pointing to tsB.URL.
	invBody, _ := json.Marshal(map[string]any{
		"zone": "secure", "project": "ws-collab", "advertise_url": tsB.URL,
	})
	recInv := doReq(srvB, http.MethodPost, "/api/peers/invite", "sec-node-b", string(invBody))
	if recInv.Code != http.StatusOK {
		t.Fatalf("invite failed: %d (%s)", recInv.Code, recInv.Body.String())
	}
	var invResp struct {
		InviteKey string `json:"invite_key"`
	}
	if err := json.Unmarshal(recInv.Body.Bytes(), &invResp); err != nil || !strings.HasPrefix(invResp.InviteKey, nodecatalog.InviteKeyPrefix) {
		t.Fatalf("unexpected invite resp: %s", recInv.Body.String())
	}

	// 3. Node A tries to register without create_workspace -> 409 fail-closed (missing_workspace)!
	regNoWS, _ := json.Marshal(map[string]any{
		"invite_key": invResp.InviteKey, "local_url": "https://127.0.0.1:19443", "send_handoffs": true, "create_workspace": false,
	})
	recConflict := doReq(srvA, http.MethodPost, "/api/peers/register", "sec-node-a", string(regNoWS))
	if recConflict.Code != http.StatusConflict || !strings.Contains(recConflict.Body.String(), `"missing_workspace":"ws-collab"`) {
		t.Fatalf("expected 409 missing_workspace fail-closed, got %d (%s)", recConflict.Code, recConflict.Body.String())
	}

	// 4. Node A explicitly opts in to create_workspace=true -> succeeds AND pairs BOTH nodes!
	regOK, _ := json.Marshal(map[string]any{
		"invite_key": invResp.InviteKey, "local_url": "https://127.0.0.1:19443", "send_handoffs": true, "create_workspace": true,
	})
	recReg := doReq(srvA, http.MethodPost, "/api/peers/register", "sec-node-a", string(regOK))
	if recReg.Code != http.StatusOK {
		t.Fatalf("register failed: %d (%s)", recReg.Code, recReg.Body.String())
	}
	if len(catA.ListPeers()) != 1 || catA.ListPeers()[0].ID != "node-b" {
		t.Fatalf("expected node-a to have peer node-b, got %+v", catA.ListPeers())
	}
	if len(catB.ListPeers()) != 1 || catB.ListPeers()[0].ID != "node-a" {
		t.Fatalf("expected node-b to automatically have peer node-a (bidirectional!), got %+v", catB.ListPeers())
	}

	// 5. Reusing the same invite key fails (single-use token already consumed on Node B).
	recReplay := doReq(srvA, http.MethodPost, "/api/peers/register", "sec-node-a", string(regOK))
	if recReplay.Code == http.StatusOK {
		t.Fatalf("expected replayed invite key to fail, got 200")
	}

	// 6. Toggle seat remote publication on Node B via PUT /api/peers/node-a/publish.
	recPub := doReq(srvB, http.MethodPut, "/api/peers/node-a/publish", "sec-node-b", `{"toggle_seat":{"seat":"arch-seat","enabled":true,"role":"Architect","handoff":true}}`)
	if recPub.Code != http.StatusOK {
		t.Fatalf("toggle publish failed: %d (%s)", recPub.Code, recPub.Body.String())
	}
	if len(catB.ListPeers()[0].Publish) != 1 || catB.ListPeers()[0].Publish[0].Seat != "arch-seat" {
		t.Fatalf("expected arch-seat published to node-a, got %+v", catB.ListPeers()[0].Publish)
	}

	// 7. Disconnect peer via DELETE /api/peers/node-a.
	recDel := doReq(srvB, http.MethodDelete, "/api/peers/node-a", "sec-node-b", "")
	if recDel.Code != http.StatusOK || len(catB.ListPeers()) != 0 {
		t.Fatalf("delete peer failed: %d len=%d", recDel.Code, len(catB.ListPeers()))
	}
}

func TestDerivePeerAdvertiseURL(t *testing.T) {
	t.Parallel()
	// Wildcard listen + routable Host -> derives https://<host>:<catalog-port>.
	reqHost := httptest.NewRequest(http.MethodPost, "https://nerv-node.example.com:8570/api/peers/invite", nil)
	if got := derivePeerAdvertiseURL(reqHost, "0.0.0.0:9444"); got != "https://nerv-node.example.com:9444" {
		t.Fatalf("derivePeerAdvertiseURL(Host, 0.0.0.0:9444) = %q, want https://nerv-node.example.com:9444", got)
	}

	// Wildcard listen + X-Forwarded-Host -> prefers X-Forwarded-Host.
	reqFwd := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8570/api/peers/invite", nil)
	reqFwd.Header.Set("X-Forwarded-Host", "edge.company.internal:443, proxy.local")
	if got := derivePeerAdvertiseURL(reqFwd, "[::]:9444"); got != "https://edge.company.internal:9444" {
		t.Fatalf("derivePeerAdvertiseURL(X-Forwarded-Host, [::]:9444) = %q, want https://edge.company.internal:9444", got)
	}

	// Wildcard listen + loopback Host -> returns "" so CreateInvite fails closed with 400.
	reqLoop := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8570/api/peers/invite", nil)
	if got := derivePeerAdvertiseURL(reqLoop, "0.0.0.0:9444"); got != "" {
		t.Fatalf("derivePeerAdvertiseURL(127.0.0.1, 0.0.0.0:9444) = %q, want empty", got)
	}
	reqLocal := httptest.NewRequest(http.MethodPost, "http://localhost:8570/api/peers/invite", nil)
	if got := derivePeerAdvertiseURL(reqLocal, ":9444"); got != "" {
		t.Fatalf("derivePeerAdvertiseURL(localhost, :9444) = %q, want empty", got)
	}

	// Concrete listen address -> returns "" so CreateInvite uses the concrete listen address directly.
	if got := derivePeerAdvertiseURL(reqHost, "10.0.0.10:9444"); got != "" {
		t.Fatalf("derivePeerAdvertiseURL(concrete listen) = %q, want empty", got)
	}
}
