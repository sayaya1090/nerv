// Package soak keeps bounded process-wide evidence without request data.
package soak

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"sync"
	"time"
)

const Interval = 10 * time.Second
const capacity = 361 // one hour plus baseline

type Traffic struct {
	Active      int64 `json:"active"`
	Opened      int64 `json:"opened"`
	Normal      int64 `json:"normal"`
	Abnormal    int64 `json:"abnormal"`
	WriteErrors int64 `json:"write_errors"`
	Observed    int64 `json:"observed"`
}

type TLS struct {
	Certificate int64 `json:"certificate"`
	PlainHTTP   int64 `json:"plain_http"`
	Timeout     int64 `json:"timeout"`
	EOF         int64 `json:"eof"`
	Other       int64 `json:"other"`
}

type counters struct {
	WS  Traffic `json:"ws"`
	SSE Traffic `json:"sse"`
	TLS TLS     `json:"tls"`
}

type sample struct {
	at  time.Time
	rss int64
	counters
}

type Report struct {
	Instance string    `json:"instance"`
	SHA      string    `json:"sha"`
	Started  time.Time `json:"started,omitzero"`
	Since    time.Time `json:"since,omitzero"`
	From     time.Time `json:"from,omitzero"`
	To       time.Time `json:"to,omitzero"`
	Samples  int       `json:"samples"`
	RSSFirst int64     `json:"rss_first_bytes,omitzero"`
	RSSLast  int64     `json:"rss_last_bytes,omitzero"`
	RSSPeak  int64     `json:"rss_peak_bytes,omitzero"`
	Missing  int       `json:"rss_missing"`
	Restarts *int      `json:"restarts"`
	Gaps     []string  `json:"gaps,omitempty"`
	WS       *Traffic  `json:"ws,omitempty"`
	SSE      *Traffic  `json:"sse,omitempty"`
	TLS      *TLS      `json:"tls,omitempty"`
}

type Monitor struct {
	mu sync.Mutex
	counters
	ring          [capacity]sample
	next, size    int
	tlsEnabled    bool
	instance, sha string
	started       time.Time
	starts        []time.Time
}

// Process is shared by the HTTP server and in-process delegate transports.
var Process Monitor

func (m *Monitor) Start(ctx context.Context, sha, dir string, rss func() int64, tlsEnabled bool) {
	var id [16]byte
	rand.Read(id[:])
	now := time.Now().UTC()
	starts := recordStart(dir, now)
	m.mu.Lock()
	m.tlsEnabled = tlsEnabled
	m.instance, m.sha, m.started, m.starts = hex.EncodeToString(id[:]), sha, now, starts
	m.mu.Unlock()
	m.sample(now, rss())
	go func() {
		t := time.NewTicker(Interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				m.sample(time.Now().UTC(), rss())
			}
		}
	}()
}

func (m *Monitor) sample(at time.Time, rss int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ring[m.next] = sample{at, rss, m.counters}
	m.next = (m.next + 1) % capacity
	m.size = min(capacity, m.size+1)
}

// Snapshot uses the first reading on or after deployment as a baseline.
// It never splices measurements across process restarts.
func (m *Monitor) Snapshot(sha string, since, now time.Time) Report {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := Report{Instance: m.instance, SHA: m.sha, Started: m.started, Since: since.UTC()}
	if m.size == 0 {
		r.Gaps = []string{"not_started"}
		return r
	}
	if !strings.EqualFold(m.sha, sha) || (len(sha) != 40 && len(sha) != 64) {
		r.Gaps = []string{"sha_mismatch"}
		return r
	}
	if _, err := hex.DecodeString(sha); err != nil {
		r.Gaps = []string{"sha_mismatch"}
		return r
	}
	if since.IsZero() || since.After(now) {
		r.Gaps = []string{"deployment_time"}
		return r
	}
	// Release receipts have second precision. A launch in the receipt's
	// second could precede or follow it; report uncertainty, not a restart.
	if m.started.After(since) && m.started.Truncate(time.Second).Equal(since) {
		r.Gaps = append(r.Gaps, "restart_history")
	} else if len(m.starts) > 0 && !since.Before(m.starts[0]) {
		n := 0
		for _, at := range m.starts {
			if at.After(since) {
				n++
			}
		}
		r.Restarts = &n
	} else {
		r.Gaps = append(r.Gaps, "restart_history")
	}
	if m.started.Truncate(time.Second).After(since) {
		r.Gaps = append(r.Gaps, "process_changed")
	}
	var first, last sample
	gap := false
	for i := 0; i < m.size; i++ {
		s := m.ring[(m.next-m.size+capacity+i)%capacity]
		if s.at.After(now) {
			gap = true
			continue
		}
		if s.at.Before(since) {
			continue
		}
		if first.at.IsZero() {
			first = s
		} else if !s.at.After(last.at) || s.at.Sub(last.at) > 2*Interval {
			gap = true
		}
		last = s
		if s.rss <= 0 {
			r.Missing++
			continue
		}
		if r.Samples == 0 {
			r.RSSFirst = s.rss
		}
		r.Samples++
		r.RSSLast = s.rss
		r.RSSPeak = max(r.RSSPeak, s.rss)
	}
	if r.Missing > 0 {
		r.Gaps = append(r.Gaps, "rss_unavailable")
	}
	r.From, r.To = first.at, last.at
	if gap || !first.at.IsZero() && (first.at.Sub(since) > 2*Interval || now.Sub(last.at) > 2*Interval) {
		r.Gaps = append(r.Gaps, "interval_gap")
	}
	if first.at.IsZero() || !last.at.After(first.at) {
		r.Gaps = append(r.Gaps, "await_samples")
		return r
	}

	ws, sse := delta(first.WS, last.WS), delta(first.SSE, last.SSE)
	r.WS, r.SSE = &ws, &sse
	// A plain HTTP/Unix listener cannot observe TLS at an upstream proxy.
	if m.tlsEnabled {
		a, b := first.TLS, last.TLS
		r.TLS = &TLS{Certificate: b.Certificate - a.Certificate, PlainHTTP: b.PlainHTTP - a.PlainHTTP,
			Timeout: b.Timeout - a.Timeout, EOF: b.EOF - a.EOF, Other: b.Other - a.Other}
	}
	return r
}

// Include connections already open at the left boundary.
func delta(a, b Traffic) Traffic {
	return Traffic{b.Active, b.Opened - a.Opened, b.Normal - a.Normal, b.Abnormal - a.Abnormal, b.WriteErrors - a.WriteErrors, a.Active + b.Opened - a.Opened}
}
