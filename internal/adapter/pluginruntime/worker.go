// Package pluginruntime runs a single WASI instance in a disposable child.
// Only a compiled-in host entry point may act as the worker.
package pluginruntime

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log"
	"os"
	"os/exec"
	"sync/atomic"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"
)

const (
	WorkerArg      = "--nerv-wasi-worker-v1"
	MaxMessage     = 256 << 10
	maxModule      = 16 << 20
	initLimit      = 5 * time.Second
	executionLimit = 2 * time.Second
	// TotalLimit also covers response transport and process shutdown.
	TotalLimit           = initLimit + executionLimit + time.Second
	executionTimeoutExit = 124
)

var ErrBusy = errors.New("plugin capacity exceeded")
var ErrFailed = errors.New("plugin worker failed")
var slots = make(chan struct{}, 8)

type probeKey struct{}

// WithPreflight numbers the synthetic reads of one activation in call order.
// The worker never has to inspect the JSON to identify a failing probe.
func WithPreflight(ctx context.Context) context.Context {
	return context.WithValue(ctx, probeKey{}, new(atomic.Uint32))
}

// Only the trusted worker writes phase markers. Never forward stderr or use
// it as the guest response. A deadline can kill the child mid-phase.
type phases struct {
	start    time.Time
	at       [4]time.Duration
	next     int
	boundary func(int, time.Duration)
}

func (p *phases) Write(b []byte) (int, error) {
	const markers = "CIRF"
	for _, c := range b {
		// Registration finishes immediately after instantiation. Record
		// both boundaries at the same instant so execution stays zero.
		if p.next == 2 && c == 'F' {
			p.at[2] = time.Since(p.start)
			p.at[3] = p.at[2]
			p.next = 4
			p.boundary(p.next, p.at[p.next-1])
			continue
		}
		if p.next == len(markers) || c != markers[p.next] {
			break
		}
		p.at[p.next] = time.Since(p.start)
		p.next++
		if p.next >= 3 {
			p.boundary(p.next, p.at[p.next-1])
		}
	}
	return len(b), nil
}

func (p *phases) durations(elapsed time.Duration) [5]time.Duration {
	var d [5]time.Duration
	prev := time.Duration(0)
	for i, t := range p.at[:p.next] {
		d[i] = t - prev
		prev = t
	}
	d[p.next] = elapsed - prev
	return d
}

func (trace *phases) limit(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithDeadline(ctx, trace.start.Add(TotalLimit))

	// The parent bounds startup even if the worker never reaches its entry point.
	// Only the trusted worker can emit R (run) or F (registration complete).
	ctx, stop := context.WithCancelCause(ctx)

	expire := func() { stop(context.DeadlineExceeded) }
	deadline := trace.start.Add(initLimit)
	timer := time.AfterFunc(time.Until(deadline), expire)
	// The stderr reader advances the watchdog serially. Run waits for that
	// reader before cleanup. A timer callback only cancels the child context.
	trace.boundary = func(next int, elapsed time.Duration) {
		at := trace.start.Add(elapsed)
		if !timer.Stop() || !at.Before(deadline) {
			expire()
			return
		}
		if next == 3 {
			// Keep an independent kill switch outside the single-P interpreter.
			// Registration skips this boundary, and F stops the phase timer.
			deadline = at.Add(executionLimit)
			timer = time.AfterFunc(time.Until(deadline), expire)
		}
	}
	return ctx, func() {
		timer.Stop()
		stop(nil)
		cancel()
	}
}

// Invoke sends only the verified module and scoped JSON. Empty input means
// validate and instantiate without calling the WASI command entry point.
func Invoke(ctx context.Context, module, input []byte) ([]byte, error) {
	if len(input) > MaxMessage || len(module) > maxModule || len(module) == 0 {
		return nil, ErrFailed
	}
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	default:
		return nil, ErrBusy
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	var probe uint32
	if seq, ok := ctx.Value(probeKey{}).(*atomic.Uint32); ok {
		probe = seq.Add(1)
	}
	trace := phases{start: time.Now()}
	ctx, cancel := trace.limit(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, WorkerArg)
	cmd.Env = []string{"GOMEMLIMIT=128MiB", "GOMAXPROCS=1", "GORACE=atexit_sleep_ms=0"}
	cmd.Dir = "/"
	header := binary.BigEndian.AppendUint32(nil, uint32(len(module)))
	cmd.Stdin = io.MultiReader(bytes.NewReader(header), bytes.NewReader(module), bytes.NewReader(input))
	out := new(bounded)
	cmd.Stdout = out
	cmd.Stderr = &trace
	err = cmd.Run()
	elapsed := time.Since(trace.start)
	deadline, _ := ctx.Deadline()
	ctxErr := ctx.Err()
	if ctxErr == context.Canceled && context.Cause(ctx) == context.DeadlineExceeded {
		ctxErr = context.DeadlineExceeded
	}
	initExpired := trace.next < 3 && elapsed >= initLimit
	executionExpired := cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == executionTimeoutExit
	if ctxErr == nil && (initExpired || executionExpired) {
		ctxErr = context.DeadlineExceeded
	}
	// Under load the timer goroutine may not have run yet. Never accept
	// output that arrived after the caller's or the worker's deadline.
	if ctxErr == nil && elapsed >= deadline.Sub(trace.start) {
		ctxErr = context.DeadlineExceeded
	}
	if len(input) == 0 || probe != 0 || ctxErr != nil || err != nil {
		var cpu time.Duration
		if ps := cmd.ProcessState; ps != nil {
			cpu = ps.UserTime() + ps.SystemTime()
		}
		d := trace.durations(elapsed)
		stage := [...]string{"startup", "compile", "instantiate", "execute", "finish"}[trace.next]
		log.Printf("WASI register=%t probe=%d stage=%s deadline=%t failed=%t budget=%s init_limit=%s execution_limit=%s elapsed=%s child_cpu=%s startup=%s compile=%s instantiate=%s execute=%s finish=%s",
			len(input) == 0, probe, stage, ctxErr == context.DeadlineExceeded, err != nil || ctxErr != nil || out.overflow, deadline.Sub(trace.start), initLimit, executionLimit, elapsed, cpu, d[0], d[1], d[2], d[3], d[4])
	}
	if ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil || out.overflow || trace.next != 4 {
		return nil, ErrFailed
	}
	return out.Bytes(), nil
}

type bounded struct {
	bytes.Buffer
	overflow bool
}

func (b *bounded) Write(data []byte) (int, error) {
	if b.overflow || len(data) > MaxMessage-b.Len() {
		b.overflow = true
		return 0, io.ErrShortWrite
	}
	return b.Buffer.Write(data)
}

// Avoid io.Copy bypassing Write via bytes.Buffer.ReadFrom.
func (b *bounded) ReadFrom(r io.Reader) (int64, error) {
	return io.Copy(struct{ io.Writer }{b}, r)
}

// Worker runs before the web host reads any secrets or initializes services.
func Worker() int {
	var size uint32
	if binary.Read(os.Stdin, binary.BigEndian, &size) != nil || size == 0 || size > maxModule {
		return 1
	}
	module := make([]byte, size)
	if _, err := io.ReadFull(os.Stdin, module); err != nil || !explicitStart(module) {
		return 1
	}
	input, err := io.ReadAll(io.LimitReader(os.Stdin, MaxMessage+1))
	if err != nil || len(input) > MaxMessage {
		return 1
	}
	ctx := context.Background()
	rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigInterpreter().WithMemoryLimitPages(1024).WithDebugInfoEnabled(false))
	defer rt.Close(ctx)
	if _, err = wasi_snapshot_preview1.Instantiate(ctx, rt); err != nil {
		return 1
	}
	_, _ = os.Stderr.WriteString("C")
	compiled, err := rt.CompileModule(ctx, module)
	if err != nil {
		return 1
	}
	start := compiled.ExportedFunctions()["_start"]
	if start == nil || len(start.ParamTypes()) != 0 || len(start.ResultTypes()) != 0 {
		return 1
	}
	// WASI defaults have no preopened filesystem, sockets, arguments or environment.
	out := new(bounded)
	cfg := wazero.NewModuleConfig().WithStartFunctions().WithStdin(bytes.NewReader(input)).WithStdout(out)
	_, _ = os.Stderr.WriteString("I")
	mod, err := rt.InstantiateModule(ctx, compiled, cfg)
	if err != nil || out.Len() != 0 || out.overflow {
		return 1
	}
	if len(input) == 0 {
		_, _ = os.Stderr.WriteString("F")
		return 0
	}
	entry := mod.ExportedFunction("_start")
	if _, err = os.Stderr.WriteString("R"); err != nil {
		return 1
	}
	// Start the watchdog here, independent of when the parent drains stderr.
	// A looping guest cannot prevent termination by ignoring cancellation.
	started := time.Now()
	watchdog := time.AfterFunc(executionLimit, func() { os.Exit(executionTimeoutExit) })
	_, err = entry.Call(ctx)
	if !watchdog.Stop() || time.Since(started) >= executionLimit {
		return executionTimeoutExit
	}
	var exit *sys.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 0) || out.overflow {
		return 1
	}
	_, _ = os.Stderr.WriteString("F")
	if _, err = os.Stdout.Write(out.Bytes()); err != nil {
		return 1
	}
	return 0
}

// WithStartFunctions controls exported functions, but WASM section 8 runs
// implicitly during instantiation. Never execute guest code in preflight.
func explicitStart(wasm []byte) bool {
	if len(wasm) < 8 {
		return false
	}
	for sections := wasm[8:]; len(sections) > 0; {
		size, n := binary.Uvarint(sections[1:])
		if sections[0] == 8 || n <= 0 || n > 5 || size > uint64(len(sections)-1-n) {
			return false
		}
		sections = sections[1+n+int(size):]
	}
	return true
}
