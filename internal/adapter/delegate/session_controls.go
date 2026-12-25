package delegate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

// MagiControlStatus represents the live council & context status read from a MAGI daemon.
type MagiControlStatus struct {
	SessionID       string `json:"session_id"`
	ActiveSessionID string `json:"active_session_id,omitempty"`
	ContextPercent  int    `json:"context_percent"`
	ContextTokens   int64  `json:"context_tokens,omitempty"`
	ContextWindow   int64  `json:"context_window,omitempty"`
	CouncilEnabled  *bool  `json:"council_enabled,omitempty"`
	CouncilReadable bool   `json:"council_readable"`
}

// MagiControlClient talks to a MAGI daemon to inspect or mutate session controls.
type MagiControlClient interface {
	ReadControls(ctx context.Context, socketPath, sessionID string) (MagiControlStatus, error)
	Compact(ctx context.Context, socketPath, sessionID string) error
	SetCouncilMode(ctx context.Context, socketPath, sessionID string, enabled bool) error
}

// UnixMagiControlClient implements MagiControlClient over MAGI's Unix domain control socket.
type UnixMagiControlClient struct {
	Timeout time.Duration
}

func (c UnixMagiControlClient) timeout() time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return 5 * time.Second
}

func (c UnixMagiControlClient) roundTrip(ctx context.Context, socketPath string, req map[string]any, out any) error {
	if strings.TrimSpace(socketPath) == "" {
		return errors.New("magi daemon socket is not active for this seat")
	}
	rctx, cancel := context.WithTimeout(ctx, c.timeout())
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(rctx, "unix", socketPath)
	if err != nil {
		return fmt.Errorf("connect magi daemon: %w", err)
	}
	defer conn.Close()
	stop := context.AfterFunc(rctx, func() { _ = conn.Close() })
	defer stop()
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return fmt.Errorf("encode magi control request: %w", err)
	}
	var resp struct {
		OK              bool   `json:"ok"`
		Error           string `json:"error"`
		Session         string `json:"session"`
		ActiveSession   string `json:"active_session"`
		Enabled         *bool  `json:"enabled"`
		ContextPercent  int    `json:"context_percent"`
		ContextTokens   int64  `json:"context_tokens"`
		ContextWindow   int64  `json:"context_window"`
	}
	if err := json.NewDecoder(io.LimitReader(conn, 65536)).Decode(&resp); err != nil {
		return fmt.Errorf("decode magi control response: %w", err)
	}
	if !resp.OK {
		msg := strings.TrimSpace(resp.Error)
		if msg == "" {
			msg = "magi control request rejected"
		}
		return errors.New(msg)
	}
	if dst, ok := out.(*MagiControlStatus); ok && dst != nil {
		dst.SessionID = sessionIDOr(resp.Session, fmt.Sprint(req["session"]))
		dst.ActiveSessionID = strings.TrimSpace(resp.ActiveSession)
		if dst.ActiveSessionID == "" {
			dst.ActiveSessionID = dst.SessionID
		}
		dst.ContextPercent = resp.ContextPercent
		dst.ContextTokens = resp.ContextTokens
		dst.ContextWindow = resp.ContextWindow
		if resp.Enabled != nil {
			v := *resp.Enabled
			dst.CouncilEnabled = &v
			dst.CouncilReadable = true
		}
	}
	return nil
}

func sessionIDOr(a, b string) string {
	if s := strings.TrimSpace(a); s != "" {
		return s
	}
	return strings.TrimSpace(b)
}

func (c UnixMagiControlClient) ReadControls(ctx context.Context, socketPath, sessionID string) (MagiControlStatus, error) {
	var st MagiControlStatus
	err := c.roundTrip(ctx, socketPath, map[string]any{
		"method":  "council_mode",
		"session": strings.TrimSpace(sessionID),
	}, &st)
	if err != nil {
		return MagiControlStatus{
			SessionID:       strings.TrimSpace(sessionID),
			CouncilReadable: false,
		}, err
	}
	return st, nil
}

func (c UnixMagiControlClient) Compact(ctx context.Context, socketPath, sessionID string) error {
	return c.roundTrip(ctx, socketPath, map[string]any{
		"method":  "compact",
		"session": strings.TrimSpace(sessionID),
	}, nil)
}

func (c UnixMagiControlClient) SetCouncilMode(ctx context.Context, socketPath, sessionID string, enabled bool) error {
	return c.roundTrip(ctx, socketPath, map[string]any{
		"method":  "council_mode",
		"session": strings.TrimSpace(sessionID),
		"enabled": enabled,
	}, nil)
}

// SessionControlRegistry tracks active MAGI daemon sockets and per-(seat, session) in-flight compactions.
type SessionControlRegistry struct {
	mu         sync.Mutex
	sockets    map[string]magiSocketEntry // key: zone|seatID
	compacting map[string]struct{}        // key: zone|seatID|sessionID
}

type magiSocketEntry struct {
	SocketPath string
	SessionID  string
}

var defaultSessionControls = NewSessionControlRegistry()

func DefaultSessionControlRegistry() *SessionControlRegistry {
	return defaultSessionControls
}

func NewSessionControlRegistry() *SessionControlRegistry {
	return &SessionControlRegistry{
		sockets:    make(map[string]magiSocketEntry),
		compacting: make(map[string]struct{}),
	}
}

func seatSocketKey(zoneName, seatID string) string {
	return strings.TrimSpace(zoneName) + "|" + strings.TrimSpace(seatID)
}

func compactGuardKey(zoneName, seatID, sessionID string) string {
	return strings.TrimSpace(zoneName) + "|" + strings.TrimSpace(seatID) + "|" + strings.TrimSpace(sessionID)
}

func (r *SessionControlRegistry) RegisterMagiSocket(zoneName, seatID, socketPath, sessionID string) {
	if r == nil || strings.TrimSpace(seatID) == "" || strings.TrimSpace(socketPath) == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sockets[seatSocketKey(zoneName, seatID)] = magiSocketEntry{
		SocketPath: strings.TrimSpace(socketPath),
		SessionID:  strings.TrimSpace(sessionID),
	}
}

func (r *SessionControlRegistry) UnregisterMagiSocket(zoneName, seatID, socketPath string) {
	if r == nil || strings.TrimSpace(seatID) == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	k := seatSocketKey(zoneName, seatID)
	if cur, ok := r.sockets[k]; ok && (socketPath == "" || cur.SocketPath == strings.TrimSpace(socketPath)) {
		delete(r.sockets, k)
	}
}

func (r *SessionControlRegistry) LookupMagiSocket(zoneName, seatID string) (socketPath, activeSessionID string, ok bool) {
	if r == nil {
		return "", "", false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, exists := r.sockets[seatSocketKey(zoneName, seatID)]
	if !exists {
		return "", "", false
	}
	return entry.SocketPath, entry.SessionID, true
}

func (r *SessionControlRegistry) TryStartCompact(zoneName, seatID, sessionID string) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	k := compactGuardKey(zoneName, seatID, sessionID)
	if _, busy := r.compacting[k]; busy {
		return false
	}
	r.compacting[k] = struct{}{}
	return true
}

func (r *SessionControlRegistry) FinishCompact(zoneName, seatID, sessionID string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.compacting, compactGuardKey(zoneName, seatID, sessionID))
}

func (r *SessionControlRegistry) IsCompacting(zoneName, seatID, sessionID string) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	_, busy := r.compacting[compactGuardKey(zoneName, seatID, sessionID)]
	return busy
}
