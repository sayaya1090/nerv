package pluginruntime

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"strings"
	"testing"
	"time"
)

func TestWorkerProbeDeadline(t *testing.T) {
	old := log.Writer()
	var trace bytes.Buffer
	log.SetOutput(&trace)
	defer log.SetOutput(old)
	ctx := WithPreflight(t.Context())
	input := []byte("private-canary")
	if _, err := Invoke(ctx, module(nil, nil), input); err != nil {
		t.Fatal(err)
	}
	limited, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	loop := module(nil, []byte{3, 64, 12, 0, 11})
	if _, err := Invoke(limited, loop, input); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline, got %v", err)
	}
	if _, err := Invoke(WithPreflight(t.Context()), module(nil, nil), input); err != nil {
		t.Fatal(err)
	}
	got := trace.String()
	if bytes.Contains(trace.Bytes(), input) || strings.Count(got, "probe=1 stage=finish deadline=false failed=false budget=2s") != 2 ||
		!strings.Contains(got, "probe=2 stage=execute deadline=true failed=true") ||
		!strings.Contains(got, "child_cpu=") {
		t.Fatal("missing, unsafe or incorrectly scoped worker diagnostics")
	}
}

func TestWorkerRegistrationPhases(t *testing.T) {
	old := log.Writer()
	var trace bytes.Buffer
	log.SetOutput(&trace)
	defer log.SetOutput(old)
	// _start traps if called. Registration must never execute it.
	if _, err := Invoke(t.Context(), module(nil, []byte{0}), nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(trace.String(), "register=true probe=0 stage=finish deadline=false failed=false") ||
		!strings.Contains(trace.String(), " execute=0s finish=") {
		t.Fatal("registration did not skip execution or record completion")
	}
	trace.Reset()
	if _, err := Invoke(t.Context(), module([]byte{5, 4, 1, 0, 129, 8}, nil), nil); !errors.Is(err, ErrFailed) {
		t.Fatal("invalid memory size accepted")
	}
	if !strings.Contains(trace.String(), "register=true probe=0 stage=compile deadline=false failed=true") {
		t.Fatal("missing registration compile failure")
	}
}

func TestWorkerBoundedOutput(t *testing.T) {
	var out bounded
	if n, err := out.Write(make([]byte, MaxMessage)); n != 256<<10 || err != nil {
		t.Fatal(n, err)
	}
	if n, err := out.Write([]byte{1}); n != 0 || err == nil || !out.overflow || out.Len() != MaxMessage {
		t.Fatal("overflow accepted")
	}
}

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == WorkerArg {
		os.Exit(Worker())
	}
	os.Exit(m.Run())
}

// Minimal WASM module with one exported _start function.
func module(extra, body []byte) []byte {
	wasm := []byte("\x00asm\x01\x00\x00\x00\x01\x04\x01\x60\x00\x00\x03\x02\x01\x00")
	wasm = append(wasm, extra...)
	wasm = append(wasm, []byte("\x07\x0a\x01\x06_start\x00\x00")...)
	wasm = append(wasm, 10, byte(4+len(body)), 1, byte(2+len(body)), 0)
	return append(append(wasm, body...), 11)
}

func TestWorkerIsolation(t *testing.T) {
	if explicitStart([]byte("\x00asm\x01\x00\x00\x00\x08\x01\x00")) {
		t.Fatal("implicit guest start")
	}
	if _, err := Invoke(t.Context(), module([]byte{5, 4, 1, 0, 129, 8}, nil), nil); err == nil {
		t.Fatal("1025 pages accepted")
	}
	if _, err := Invoke(t.Context(), module(nil, []byte{0}), []byte("{}")); !errors.Is(err, ErrFailed) {
		t.Fatal("expected trap", err)
	}
	if _, err := Invoke(t.Context(), module(nil, nil), make([]byte, MaxMessage+1)); err == nil {
		t.Fatal("oversize accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := Invoke(ctx, module(nil, []byte{3, 64, 12, 0, 11}), []byte("{}"))
		done <- err
	}()
	time.Sleep(50 * time.Millisecond)
	if _, err := Invoke(t.Context(), module(nil, nil), []byte("{}")); err != nil {
		t.Fatal("unrelated instance failed", err)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("worker did not stop")
	}
}
