package nodecatalog

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"github.com/sayaya1090/nerv/internal/port"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestPeerDirectory(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	var ca *x509.Certificate
	var signer *ecdsa.PrivateKey
	issue := func(name string, serial int64) string {
		t.Helper()
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		cert := &x509.Certificate{SerialNumber: big.NewInt(serial), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature}
		if ca == nil {
			cert.IsCA = true
			cert.KeyUsage |= x509.KeyUsageCertSign
			ca = cert
			signer = key
		} else {
			cert.IPAddresses = []net.IP{net.ParseIP("127.0.0.1")}
			cert.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}
		}
		der, err := x509.CreateCertificate(rand.Reader, cert, ca, &key.PublicKey, signer)
		if err != nil {
			t.Fatal(err)
		}
		write(name+".pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
		pk, err := x509.MarshalECPrivateKey(key)
		if err != nil {
			t.Fatal(err)
		}
		write(name+".key", pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: pk}))
		parsed, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		return fingerprint(parsed)
	}
	issue("ca", 1)
	aPin, bPin := issue("alpha", 2), issue("beta", 3)
	issue("unknown", 4)
	load := func(id string, p Peer) *Catalog {
		t.Helper()
		data, err := json.Marshal(config{ID: id, Listen: "127.0.0.1:0", CA: "ca.pem", Cert: id + ".pem", Key: id + ".key", Peers: []Peer{p}})
		if err != nil {
			t.Fatal(err)
		}
		write(id+".json", data)
		c, err := Load(filepath.Join(dir, id+".json"), func(_ context.Context, peer Peer) ([]Seat, error) {
			return []Seat{{ID: "tester", Role: peer.Publish[0].Role, Handoff: peer.Publish[0].Handoff}}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	b := load("beta", Peer{ID: "alpha", URL: "https://127.0.0.1", CertSHA256: aPin, Zone: zone.Secure, Project: "billing", Publish: []Publication{{Seat: "tester", Role: "review", Handoff: true}}})
	dirJobs := t.TempDir()
	var calls atomic.Int32
	run := func(context.Context, port.RemoteRequest) (string, error) { calls.Add(1); return "private draft", nil }
	if err := b.EnableHandoffs(dirJobs, run); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(b)
	srv.TLS = b.tls.Clone()
	srv.StartTLS()
	defer srv.Close()
	p := Peer{SendHandoffs: true, ID: "beta", URL: srv.URL, CertSHA256: bPin, Zone: zone.Secure, Project: "billing"}
	a := load("alpha", p)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	changed := make(chan zone.Zone, 1)
	go a.syncPeer(ctx, p, func(z zone.Zone) { changed <- z })
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Fatal("no peer update")
	}
	nodes := a.Nodes(zone.Secure)
	if len(nodes) != 1 || !nodes[0].Online || nodes[0].ID != "beta" || len(nodes[0].Seats) != 1 || nodes[0].Seats[0].Role != "review" || len(a.Nodes(zone.Open)) != 0 {
		t.Fatalf("unexpected catalogue %+v", nodes)
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: a.tls.Clone()}, Timeout: 3 * time.Second}
	defer client.CloseIdleConnections()
	check := func(client *http.Client, method, path string, status int) {
		t.Helper()
		req, err := http.NewRequest(method, srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != status {
			t.Fatalf("%s %s: %d", method, path, resp.StatusCode)
		}
	}
	check(client, "POST", route, 405)
	check(client, "DELETE", "/api/seats/tester", 404)

	request := port.RemoteRequest{Fingerprint: bPin, ID: "req-1", Parent: "CASE-A", Seat: "tester", Project: "billing", Zone: zone.Secure, Request: "check service", Expected: "summary", Expires: time.Now().UTC().Add(time.Minute)}
	post := func(task port.RemoteRequest, status int) string {
		t.Helper()
		payload, _ := json.Marshal(task)
		resp, err := client.Post(srv.URL+handoffRoute, "application/json", bytes.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != status {
			t.Fatalf("receive %d %s: %v", resp.StatusCode, raw, err)
		}
		return string(raw)
	}
	post(request, 200)
	post(request, 200)
	if calls.Load() != 0 || len(b.Inbox(zone.Secure)) != 1 || len(b.Inbox(zone.Open)) != 0 {
		t.Fatal("approval bypass or duplicate")
	}
	wrong := request
	wrong.Request = "other task"
	post(wrong, 409)
	wrong = request
	wrong.Seat = "other"
	post(wrong, 403)
	if err := b.Decide(ctx, zone.Open, "alpha", request.ID, "approve", "tester", ""); err == nil {
		t.Fatal("wrong zone")
	}
	if err := b.Decide(ctx, zone.Secure, "alpha", request.ID, "approve", "tester", ""); err != nil {
		t.Fatal(err)
	}
	if err := b.Decide(ctx, zone.Secure, "alpha", request.ID, "approve", "tester", ""); err == nil || calls.Load() != 1 {
		t.Fatal("duplicate execution")
	}
	if raw := post(request, 200); strings.Contains(raw, "private") || !strings.Contains(raw, "review") {
		t.Fatal(raw)
	}
	received := make(chan string, 1)
	waitCtx, stopWait := context.WithTimeout(ctx, 3*time.Second)
	defer stopWait()
	go func() {
		result, failed, err := a.Collect(waitCtx, "beta", request)
		if err != nil || failed {
			result = "failed"
		}
		received <- result
	}()
	for {
		b.work.mu.Lock()
		waiting := b.work.wake[jobKey("alpha", request.ID)] != nil
		b.work.mu.Unlock()
		if waiting {
			break
		}
		select {
		case <-waitCtx.Done():
			t.Fatal("collector did not subscribe")
		case <-time.After(5 * time.Millisecond):
		}
	}
	if err := b.Decide(ctx, zone.Secure, "alpha", request.ID, "release", "approver", "public report"); err != nil {
		t.Fatal(err)
	}
	if got := <-received; got != "public report" {
		t.Fatalf("waiting collector received %q", got)
	}
	result, failed, err := a.Collect(ctx, "beta", request)
	if err != nil || failed || result != "public report" {
		t.Fatalf("collect: %s %v %v", result, failed, err)
	}
	recovered := load("beta", b.config.Peers[0])
	if err := recovered.EnableHandoffs(dirJobs, run); err != nil {
		t.Fatal(err)
	}
	job := recovered.work.jobs[jobKey("alpha", request.ID)]
	if job.ApprovedBy != "tester" || job.Actor != "approver" || job.Result != result {
		t.Fatalf("lost decision after restart: %+v", job)
	}
	p.Project = "other"
	if _, err := fetch(ctx, client, p); err == nil {
		t.Fatal("accepted another project")
	}
	unpaired := load("unknown", p)
	outsider := &http.Client{Transport: &http.Transport{TLSClientConfig: unpaired.tls.Clone()}}
	defer outsider.CloseIdleConnections()
	check(outsider, "GET", route, 403)
	// A valid CA chain with the wrong server pin must withdraw the old listing.
	cancel()
	retry, stopRetry := context.WithCancel(t.Context())
	defer stopRetry()
	p.Project = "billing"
	p.CertSHA256 = aPin
	go a.syncPeer(retry, p, func(z zone.Zone) { changed <- z })
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Fatal("no offline update after pin mismatch")
	}
	nodes = a.Nodes(zone.Secure)
	if nodes[0].Online || len(nodes[0].Seats) != 0 {
		t.Fatalf("stale remote seats: %+v", nodes)
	}

}
