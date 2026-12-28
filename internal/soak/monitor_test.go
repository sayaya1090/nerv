package soak

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const testSHA = "0123456789abcdef0123456789abcdef01234567"

func TestRestartGapAndCandidate(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Unix(100, 0).UTC()
	recordStart(dir, t0)
	since := t0.Add(time.Second)
	start := since.Add(Interval)
	m := Monitor{sha: testSHA, started: start, starts: recordStart(dir, start)}
	m.sample(start, 100)
	if r := m.Snapshot(testSHA, since, start); r.WS != nil || r.SSE != nil || r.TLS != nil || !slices.Contains(r.Gaps, "await_samples") {
		t.Fatal(r)
	}
	end := start.Add(4 * Interval)
	m.sample(start.Add(Interval), 0)
	m.sample(end, 200)
	r := m.Snapshot(testSHA, since, end)
	if r.Restarts == nil || *r.Restarts != 1 || r.Missing != 1 || r.Samples != 2 || r.RSSFirst != 100 || r.RSSLast != 200 || r.RSSPeak != 200 || !slices.Equal(r.Gaps, []string{"process_changed", "rss_unavailable", "interval_gap"}) {
		t.Fatal(r)
	}
	if r = m.Snapshot(strings.Repeat("f", 40), since, end); r.WS != nil || r.SSE != nil || r.TLS != nil || r.Samples != 0 || !slices.Contains(r.Gaps, "sha_mismatch") {
		t.Fatal(r)
	}
	for i := range capacity + 1 {
		m.sample(end.Add(time.Duration(i)*Interval), 300)
	}
	if r = m.Snapshot(testSHA, start, end.Add(capacity*Interval)); r.Samples != capacity || !slices.Contains(r.Gaps, "interval_gap") {
		t.Fatal(r)
	}
}

type badFlush struct{ *httptest.ResponseRecorder }

func (b badFlush) FlushError() error { return io.ErrClosedPipe }

func TestConnectionsAndTLS(t *testing.T) {
	t0 := time.Now().UTC()
	m := Monitor{tlsEnabled: true, sha: testSHA, started: t0, starts: []time.Time{t0}}
	m.WebSocket().Close()
	existing := m.WebSocket()
	m.sample(t0, 100)
	existing.Close()
	c := m.WebSocket()
	c.WriteError()
	c.Close()
	var logs strings.Builder
	log := TLSLog{&m, &logs}
	for _, reason := range []string{"remote error: tls: unknown certificate", "EOF", "read tcp private: i/o timeout", "client sent an HTTP request to an HTTPS server", "other"} {
		io.WriteString(log, "http: TLS handshake error from private:123: "+reason+"\n")
	}
	if strings.Contains(logs.String(), "private") || strings.Count(logs.String(), "TLS handshake error") != 5 {
		t.Fatal("unsafe TLS diagnostics")
	}
	t1 := t0.Add(Interval)
	m.sample(t1, 90)
	r := m.Snapshot(testSHA, t0, t1)
	if len(r.Gaps) > 0 || r.SSE.Observed != 0 || *r.WS != (Traffic{0, 1, 1, 1, 1, 2}) || *r.TLS != (TLS{1, 1, 1, 1, 1}) || *r.Restarts != 0 {
		t.Fatal(r)
	}
	raw, _ := json.Marshal(r)
	if strings.Contains(string(raw), "private") || !strings.Contains(string(raw), "\"observed\":0") {
		t.Fatal(string(raw))
	}
	good := m.SSEWriter(httptest.NewRecorder())
	io.WriteString(good, "secret")
	good.Flush()
	good.Close()
	bad := m.SSEWriter(badFlush{httptest.NewRecorder()})
	bad.Flush()
	bad.Flush()
	bad.Close()
	t2 := t1.Add(Interval)
	m.sample(t2, 80)
	r = m.Snapshot(testSHA, t1, t2)
	if r.WS.Observed != 0 || *r.SSE != (Traffic{0, 2, 1, 1, 1, 2}) || *r.TLS != (TLS{}) {
		t.Fatal(r)
	}
}

func TestConcurrentTraffic(t *testing.T) {
	var m Monitor
	var wg sync.WaitGroup
	for i := range 512 {
		wg.Go(func() {
			c := m.WebSocket()
			if i%2 == 0 {
				c.Abnormal()
			}
			c.Close()
		})
	}
	wg.Wait()
	if m.WS.Opened != 512 || m.WS.Normal != 256 || m.WS.Abnormal != 256 || m.WS.Active != 0 {
		t.Fatal(m.WS)
	}
}

func BenchmarkConnection(b *testing.B) {
	var m Monitor
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			m.WebSocket().Close()
		}
	})
}

func BenchmarkSnapshotJSON(b *testing.B) {
	now := time.Now().UTC()
	m := Monitor{sha: testSHA, started: now, starts: []time.Time{now}}
	for i := range capacity {
		m.sample(now.Add(time.Duration(i)*Interval), 100)
	}
	b.ReportAllocs()
	for b.Loop() {
		raw, _ := json.Marshal(m.Snapshot(testSHA, now, now.Add(time.Hour)))
		b.ReportMetric(float64(len(raw)), "bytes/report")
	}
}

func TestPartialObservationsAreNotZeroErrors(t *testing.T) {
	t0 := time.Now().UTC()
	m := Monitor{sha: testSHA, started: t0, starts: []time.Time{t0}}
	m.sample(t0, 2048)
	r := m.Snapshot(testSHA, t0, t0)
	if r.Samples != 1 || r.From != t0 || r.To != t0 || r.WS != nil || r.SSE != nil || r.TLS != nil {
		t.Fatal(r)
	}
	m.sample(t0.Add(Interval), 0)
	r = m.Snapshot(testSHA, t0, t0.Add(Interval))
	raw, _ := json.Marshal(r)
	if r.WS == nil || r.SSE == nil || r.TLS != nil || strings.Contains(string(raw), `"tls":`) || r.Missing != 1 {
		t.Fatal(string(raw))
	}
}

func TestFutureAndStaleReadings(t *testing.T) {
	t0 := time.Unix(100, 0).UTC()
	m := Monitor{sha: testSHA, started: t0, starts: []time.Time{t0}}
	m.sample(t0, 100)
	m.WebSocket().Close()
	m.sample(t0.Add(time.Hour), 200)
	r := m.Snapshot(testSHA, t0, t0.Add(time.Minute))
	if r.Samples != 1 || r.RSSLast != 100 || r.WS != nil || !slices.Contains(r.Gaps, "interval_gap") || !slices.Contains(r.Gaps, "await_samples") {
		t.Fatal(r)
	}
}
