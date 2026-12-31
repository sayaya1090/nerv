package pluginruntime

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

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

func TestWorkerDeadline(t *testing.T) {
	// An earlier caller deadline must still stop a non-terminating guest.
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	loop := module(nil, []byte{3, 64, 12, 0, 11})
	if _, err := Invoke(ctx, loop, []byte("{}")); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline, got %v", err)
	}
	if _, err := Invoke(t.Context(), module(nil, nil), []byte("{}")); err != nil {
		t.Fatal(err)
	}
}
