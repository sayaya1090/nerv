package delegate

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"github.com/sayaya1090/nerv/sdk/agentruntime"
)

// RuntimeSlot belongs to one host workspace. StateRoot must be private to
// that workspace. The installer controls approvals, never the profile.
type RuntimeSlot struct {
	cfg      Config
	change   sync.Mutex
	mu       sync.Mutex
	current  *CLIDelegate
	digest   [32]byte
	active   map[string]context.CancelFunc
	sessions map[string]bool
	wg       sync.WaitGroup
}

func NewRuntimeSlot(cfg Config) *RuntimeSlot {
	cfg.WorkerContext = nil // one-shot calls only; no detached workers
	return &RuntimeSlot{cfg: cfg, active: map[string]context.CancelFunc{}, sessions: map[string]bool{}}
}
func (s *RuntimeSlot) Name() string        { return s.cfg.Harness }
func (s *RuntimeSlot) ModelFamily() string { return NewCLIDelegate(s.cfg).ModelFamily() }
func (s *RuntimeSlot) Install(pin agentruntime.Pin, data, sig []byte) error {
	p, err := pin.Verify(data, sig)
	if err != nil {
		return err
	}
	if s.Name() != p.Runtime() || s.cfg.DisableOSSandbox || !filepath.IsAbs(s.cfg.StateRoot) {
		return ErrRuntimeUnavailable
	}
	for _, write := range []bool{false, true} {
		argv := p.Args(write, "cwd", "schema", "model", 1)
		if err := AssertSafeArgs(argv); err != nil {
			return err
		}
		if a, ok := p.Resume(argv, "id"); ok {
			if err := AssertSafeArgs(a); err != nil {
				return err
			}
		}
	}
	cfg := s.cfg
	cfg.profile = p
	s.replace(NewCLIDelegate(cfg), sha256.Sum256(append(pin.Digest[:], pin.Publisher...)))
	return nil
}
func (s *RuntimeSlot) Remove()       { s.replace(nil, [32]byte{}) }
func (s *RuntimeSlot) CloseWorkers() { s.Remove() }
func (s *RuntimeSlot) replace(next *CLIDelegate, digest [32]byte) {
	s.change.Lock()
	defer s.change.Unlock()
	s.mu.Lock()
	s.current = nil
	for _, cancel := range s.active {
		cancel()
	}
	s.mu.Unlock()
	s.wg.Wait()
	s.mu.Lock()
	s.current, s.digest = next, digest
	s.mu.Unlock()
}
func (s *RuntimeSlot) RuntimePlugin() (port.RuntimePlugin, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	status := port.RuntimePlugin{Features: []string{}}
	if d := s.current; d != nil {
		_, err := exec.LookPath(d.binaryName())
		status.Available = err == nil
		status.Version = d.cfg.profile.Version()
		status.Features = append(status.Features, d.cfg.profile.Features()...)
	}
	return status, true
}
func (c *consultOnlyDelegate) RuntimePlugin() (port.RuntimePlugin, bool) {
	if p, ok := c.inner.(port.RuntimeReporter); ok {
		return p.RuntimePlugin()
	}
	return port.RuntimePlugin{}, false
}
func (s *RuntimeSlot) Probe(ctx context.Context) (port.ProbeResult, error) {
	s.mu.Lock()
	d := s.current
	if d == nil {
		s.mu.Unlock()
		return port.ProbeResult{}, ErrRuntimeUnavailable
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	key := fmt.Sprintf("\x00%p", &ctx)
	s.active[key] = cancel
	s.wg.Add(1)
	s.mu.Unlock()
	defer s.wg.Done()
	out, err := d.Probe(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.active, key)
	if s.current != d {
		return port.ProbeResult{}, ErrRuntimeUnavailable
	}
	return out, err
}
func (s *RuntimeSlot) Interrupt(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cancel := s.active[id]; cancel != nil && !strings.ContainsRune(id, 0) {
		cancel()
		return nil
	}
	return ErrRunNotFound
}

// Exclusive creation leaves ambiguous runs reserved after crashes. Never
// infer permission to retry from an absent result or a retired generation.
func (s *RuntimeSlot) reserve(kind, key string, reuse bool) error {
	dir := filepath.Join(s.cfg.StateRoot, "runtime-bindings", kind)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	path := filepath.Join(dir, fmt.Sprintf("%x", sha256.Sum256([]byte(key))))
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if os.IsExist(err) && reuse {
		b, e := os.ReadFile(path)
		if e == nil && string(b) == string(s.digest[:]) {
			return nil
		}
	}
	if err != nil {
		return ErrRuntimeUnavailable
	}
	_, err = f.Write(s.digest[:])
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func (s *RuntimeSlot) run(ctx context.Context, id string, z zone.Zone, seat, session string, call func(context.Context, *CLIDelegate) (port.RunOutput, error)) (port.RunOutput, error) {
	var empty port.RunOutput
	if !z.Valid() || s.cfg.Zone != "" && z != s.cfg.Zone || strings.TrimSpace(id) == "" || strings.ContainsRune(id, 0) || ctx.Err() != nil {
		return empty, ErrRuntimeUnavailable
	}
	key := ""
	if session != "" {
		if seat == "" || safeSessionPathSegment(seat) != seat || safeSessionPathSegment(session) != session || strings.TrimSpace(session) == "" {
			return empty, ErrRuntimeUnavailable
		}
		key = string(z) + "/" + seat + "/" + session
	}
	s.mu.Lock()
	d := s.current
	if d == nil || s.active[id] != nil || s.sessions[key] {
		s.mu.Unlock()
		return empty, ErrRuntimeUnavailable
	}
	if _, err := exec.LookPath(d.binaryName()); err != nil {
		s.mu.Unlock()
		return empty, ErrRuntimeUnavailable
	}
	if key != "" {
		if err := s.reserve("sessions", key, true); err != nil {
			s.mu.Unlock()
			return empty, err
		}
		s.sessions[key] = true
	}
	if err := s.reserve("runs", id, false); err != nil {
		delete(s.sessions, key)
		s.mu.Unlock()
		return empty, err
	}
	ctx, cancel := context.WithCancel(ctx)
	s.active[id] = cancel
	s.wg.Add(1)
	s.mu.Unlock()
	defer s.wg.Done()
	defer cancel()
	out, err := call(ctx, d)
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.active, id)
	delete(s.sessions, key)
	if s.current != d || ctx.Err() != nil {
		return empty, ErrRuntimeUnavailable
	}
	return out, err
}
func liveOutput(ctx context.Context, fn func(string)) func(string) {
	if fn == nil {
		return nil
	}
	return func(v string) {
		if ctx.Err() == nil {
			fn(v)
		}
	}
}

func (s *RuntimeSlot) Consult(ctx context.Context, r port.ConsultRequest) (port.RunOutput, error) {
	r.OnQuestion = nil
	if r.DisableSandbox {
		return port.RunOutput{}, ErrRuntimeUnavailable
	}
	return s.run(ctx, r.RunID, r.Zone, r.SeatID, r.SessionID, func(ctx context.Context, d *CLIDelegate) (port.RunOutput, error) {
		r.OnOutput = liveOutput(ctx, r.OnOutput)
		return d.Consult(ctx, r)
	})
}
func (s *RuntimeSlot) Execute(ctx context.Context, r port.ExecuteRequest) (port.RunOutput, error) {
	r.OnQuestion = nil
	if r.Zone == zone.Open && r.ProjectedSpec == nil {
		return port.RunOutput{}, ErrMissingOpenProjection
	}
	return s.run(ctx, r.RunID, r.Zone, r.Task.Seat, r.Task.SessionID, func(ctx context.Context, d *CLIDelegate) (port.RunOutput, error) {
		r.OnOutput = liveOutput(ctx, r.OnOutput)
		return d.Execute(ctx, r)
	})
}
func (s *RuntimeSlot) Verify(ctx context.Context, r port.VerifyRequest) (port.RunOutput, error) {
	return s.run(ctx, r.RunID, r.Zone, "", "", func(ctx context.Context, d *CLIDelegate) (port.RunOutput, error) {
		r.OnOutput = liveOutput(ctx, r.OnOutput)
		return d.Verify(ctx, r)
	})
}
