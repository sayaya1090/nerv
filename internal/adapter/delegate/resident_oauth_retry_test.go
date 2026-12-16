package delegate

import (
	"context"
	"crypto/sha256"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/port"
)

func TestIsAntigravityAuthFailure_MatchesAuthenticationExpired(t *testing.T) {
	t.Parallel()
	positives := []string{
		"magi turn: provider stream: agy turn ERROR: Authentication expired. Please log back in.",
		"Authentication expired",
		"Please log back in.",
		"oauth2: token expired",
		"Not logged in · Please run /login",
		"authentication required",
	}
	for _, msg := range positives {
		if !isAntigravityAuthFailure(errors.New(msg)) {
			t.Fatalf("expected isAntigravityAuthFailure(%q) == true", msg)
		}
	}
	negatives := []string{
		"5-hour limit",
		"context deadline exceeded",
		"network timeout",
	}
	for _, msg := range negatives {
		if isAntigravityAuthFailure(errors.New(msg)) {
			t.Fatalf("expected isAntigravityAuthFailure(%q) == false", msg)
		}
	}
}

func TestConsultResident_RetriesOnceAfterAntigravityAuthExpired(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	d := NewCLIDelegate(Config{
		Harness:        "magi",
		WorkerContext:  ctx,
		InterruptGrace: time.Second,
	})
	defer d.CloseWorkers()

	var starts atomic.Int32
	sig := sha256.Sum256([]byte("sig-1"))
	home := t.TempDir()

	out, err := d.consultResident(ctx, home, sig, residentTurn{id: "t1", prompt: "hello"}, true, func(w *consultWorker) error {
		n := starts.Add(1)
		for {
			select {
			case <-w.ctx.Done():
				return w.ctx.Err()
			case <-w.retire:
				return nil
			case tr := <-w.turns:
				if n == 1 {
					tr.reply <- turnResult{err: errors.New("magi turn: provider stream: agy turn ERROR: Authentication expired. Please log back in.")}
				} else {
					tr.reply <- turnResult{out: port.RunOutput{Text: "recovered after refresh"}}
				}
			}
		}
	})
	if err != nil {
		t.Fatalf("expected automatic retry to succeed, got err=%v", err)
	}
	if out.Text != "recovered after refresh" {
		t.Fatalf("out.Text = %q, want %q", out.Text, "recovered after refresh")
	}
	if got := starts.Load(); got != 2 {
		t.Fatalf("expected 2 worker starts (initial + 1 retry), got %d", got)
	}
}

func TestConsultResident_StopsAfterSingleAuthRetry(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	d := NewCLIDelegate(Config{
		Harness:        "agy",
		WorkerContext:  ctx,
		InterruptGrace: time.Second,
	})
	defer d.CloseWorkers()

	var starts atomic.Int32
	sig := sha256.Sum256([]byte("sig-2"))
	home := t.TempDir()

	_, err := d.consultResident(ctx, home, sig, residentTurn{id: "t2", prompt: "hello"}, true, func(w *consultWorker) error {
		starts.Add(1)
		for {
			select {
			case <-w.ctx.Done():
				return w.ctx.Err()
			case <-w.retire:
				return nil
			case tr := <-w.turns:
				tr.reply <- turnResult{err: errors.New("Authentication expired. Please log back in.")}
			}
		}
	})
	if err == nil || !isAntigravityAuthFailure(err) {
		t.Fatalf("expected auth failure after single retry, got %v", err)
	}
	if got := starts.Load(); got != 2 {
		t.Fatalf("expected exactly 2 starts (no infinite loop), got %d", got)
	}
}

func TestNativeTurns_CallsRefreshOAuthBeforeEachTurn(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	d := NewCLIDelegate(Config{
		Harness:        "magi",
		WorkerContext:  ctx,
		InterruptGrace: time.Second,
	})

	var refreshes atomic.Int32
	w := &consultWorker{
		ctx:    ctx,
		stop:   cancel,
		retire: make(chan struct{}),
		turns:  make(chan residentTurn),
		done:   make(chan struct{}),
		refreshOAuth: func(context.Context) {
			refreshes.Add(1)
		},
	}

	exited := make(chan struct{})
	go func() {
		defer close(w.done)
		_ = d.nativeTurns(w, exited, func(tctx context.Context, tr residentTurn) (port.RunOutput, error) {
			return port.RunOutput{Text: "ok"}, nil
		})
	}()

	for _, id := range []string{"t1", "t2"} {
		tr := residentTurn{ctx: ctx, id: id, prompt: "ping", reply: make(chan turnResult, 1)}
		w.turns <- tr
		if res := <-tr.reply; res.err != nil {
			t.Fatalf("turn %s failed: %v", id, res.err)
		}
	}
	close(w.retire)
	<-w.done

	if got := refreshes.Load(); got != 2 {
		t.Fatalf("expected refreshOAuth called before each turn (2), got %d", got)
	}
}
