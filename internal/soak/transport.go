package soak

import (
	"bytes"
	"io"
	"net/http"
	"sync/atomic"
)

type Connection struct {
	monitor  *Monitor
	traffic  *Traffic
	abnormal atomic.Bool
}

func (m *Monitor) connect(t *Traffic) *Connection {
	m.mu.Lock()
	t.Opened++
	t.Active++
	m.mu.Unlock()
	return &Connection{monitor: m, traffic: t}
}

func (m *Monitor) WebSocket() *Connection { return m.connect(&m.WS) }

func (c *Connection) Abnormal() { c.abnormal.Store(true) }

func (c *Connection) WriteError() {
	c.Abnormal()
	c.monitor.mu.Lock()
	c.traffic.WriteErrors++
	c.monitor.mu.Unlock()
}

// Close is called exactly once by the transport handler.
func (c *Connection) Close() {
	c.monitor.mu.Lock()
	defer c.monitor.mu.Unlock()
	c.traffic.Active--
	if c.abnormal.Load() {
		c.traffic.Abnormal++
	} else {
		c.traffic.Normal++
	}
}

// SSEWriter observes both write and flush failures. A failed stream cannot
// recover; reject remaining chunks without counting the same failure again.
type SSEWriter struct {
	http.ResponseWriter
	*Connection
	err error
}

func (m *Monitor) SSEWriter(w http.ResponseWriter) *SSEWriter {
	return &SSEWriter{ResponseWriter: w, Connection: m.connect(&m.SSE)}
}

func (w *SSEWriter) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	n, err := w.ResponseWriter.Write(p)
	if err == nil && n < len(p) {
		err = io.ErrShortWrite
	}
	if err != nil {
		w.WriteError()
		w.err = err
	}
	return n, err
}

func (w *SSEWriter) Flush() {
	if w.err != nil {
		return
	}
	if err := http.NewResponseController(w.ResponseWriter).Flush(); err != nil {
		w.WriteError()
		w.err = err
	}
}

// TLSLog strips peer data from net/http handshake diagnostics.
// Only the fixed class enters the report. TLS is prior to HTTP routing.
type TLSLog struct {
	Monitor *Monitor
	Output  io.Writer
}

func (w TLSLog) Write(p []byte) (int, error) {
	if prefix, reason, ok := bytes.Cut(p, []byte("http: TLS handshake error from ")); ok {
		class := "other"
		m := w.Monitor
		m.mu.Lock()
		switch {
		case bytes.Contains(reason, []byte("certificate")):
			m.TLS.Certificate++
			class = "certificate"
		case bytes.Contains(reason, []byte("HTTP request to an HTTPS server")):
			m.TLS.PlainHTTP++
			class = "plain_http"
		case bytes.Contains(reason, []byte("timeout")):
			m.TLS.Timeout++
			class = "timeout"
		case bytes.HasSuffix(bytes.TrimSpace(reason), []byte(": EOF")):
			m.TLS.EOF++
			class = "eof"
		default:
			m.TLS.Other++
		}
		m.mu.Unlock()
		line := append(bytes.Clone(prefix), "http: TLS handshake error: "+class+"\n"...)
		if _, err := w.Output.Write(line); err != nil {
			return 0, err
		}
		return len(p), nil
	}
	return w.Output.Write(p)
}
