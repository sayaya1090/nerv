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
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"
)

const (
	WorkerArg  = "--nerv-wasi-worker-v1"
	MaxMessage = 256 << 10
	maxModule  = 16 << 20
)

var ErrBusy = errors.New("plugin capacity exceeded")
var ErrFailed = errors.New("plugin worker failed")
var slots = make(chan struct{}, 8)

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
	started := time.Now()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	deadline, _ := ctx.Deadline()
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, WorkerArg)
	cmd.Env = []string{"GOMEMLIMIT=128MiB", "GOMAXPROCS=1", "GORACE=atexit_sleep_ms=0"}
	cmd.Dir = "/"
	header := binary.BigEndian.AppendUint32(nil, uint32(len(module)))
	cmd.Stdin = io.MultiReader(bytes.NewReader(header), bytes.NewReader(module), bytes.NewReader(input))
	out := new(bounded)
	cmd.Stdout = out
	err = cmd.Run()
	if ctx.Err() != nil {
		// Compare time on CPU with wall time without logging guest input, output
		// or paths. A request deadline can leave less than two seconds here.
		if ctx.Err() == context.DeadlineExceeded {
			var cpu time.Duration
			if state := cmd.ProcessState; state != nil {
				cpu = state.UserTime() + state.SystemTime()
			}
			log.Printf("WASI deadline exceeded: instantiate_only=%t started=%t budget=%s elapsed=%s child_cpu=%s", len(input) == 0, cmd.Process != nil, deadline.Sub(started), time.Since(started), cpu)
		}
		return nil, ctx.Err()
	}
	if err != nil || out.overflow {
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
	rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigInterpreter().WithMemoryLimitPages(1024))
	defer rt.Close(ctx)
	if _, err = wasi_snapshot_preview1.Instantiate(ctx, rt); err != nil {
		return 1
	}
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
	mod, err := rt.InstantiateModule(ctx, compiled, cfg)
	if err != nil || out.Len() != 0 || out.overflow {
		return 1
	}
	if len(input) == 0 {
		return 0
	}
	_, err = mod.ExportedFunction("_start").Call(ctx)
	var exit *sys.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 0) || out.overflow {
		return 1
	}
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
