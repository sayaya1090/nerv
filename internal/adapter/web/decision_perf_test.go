package web

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/testutil/decisionfixture"
)

// Run alone with NERV_DECISION_PERF=1 go test ./internal/adapter/web -run '^TestDecisionReleaseHTTPPerf$' -count=1 -v.
// Allocations are process-wide per batch, including the loopback client. Buffer
// the real handler output to separate server CPU/wait from response transport.
func TestDecisionReleaseHTTPPerf(t *testing.T) {
	if os.Getenv("NERV_DECISION_PERF") != "1" {
		t.Skip("opt-in synthetic release API measurements")
	}
	root := t.TempDir()
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	decisionfixture.Seed(t, st)
	svc := app.NewService(st, nil)
	svc.WithWorkspaces(map[string]workspace.Workspace{"alpha": {ID: "alpha", Name: "Alpha"}})
	srv, err := NewServer(svc, st, Config{UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	cookie := createWorkspaceTestSession(t, srv, "test-manager", "alpha", "admin")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		start := time.Now()
		srv.ServeHTTP(rec, r)
		elapsed := time.Since(start)
		w.Header().Set("X-Server-Ns", strconv.FormatInt(elapsed.Nanoseconds(), 10))
		w.Header().Set("X-Send-Ns", strconv.FormatInt(time.Now().UnixNano(), 10))
		w.WriteHeader(rec.Code)
		_, _ = rec.Body.WriteTo(w)
	}))
	defer server.Close()
	type sample struct{ server, transfer int64 }
	query := func(path string, check bool) (sample, error) {
		req, err := http.NewRequestWithContext(t.Context(), "GET", server.URL+path, nil)
		if err != nil {
			return sample{}, err
		}
		req.AddCookie(cookie)
		req.Header.Set("X-Nerv-Workspace", "alpha")
		req.Header.Set("Accept-Encoding", "identity")
		res, err := server.Client().Do(req)
		if err != nil {
			return sample{}, err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return sample{}, fmt.Errorf("status %d", res.StatusCode)
		}
		if check {
			raw, err := io.ReadAll(res.Body)
			if err != nil {
				return sample{}, err
			}
			var body struct {
				Cases    []releaseCaseSummary
				Releases []releaseView
			}
			if err = json.Unmarshal(raw, &body); err != nil {
				return sample{}, err
			}
			if len(body.Cases) != 1235 || len(body.Releases) != 1 {
				return sample{}, fmt.Errorf("unexpected counts: %d / %d", len(body.Cases), len(body.Releases))
			}
			if !body.Releases[0].DeployApprovalApproved {
				return sample{}, fmt.Errorf("missing resolved deploy approval")
			}
			t.Logf("path=%s response_bytes=%d", path, len(raw))
		} else if _, err = io.Copy(io.Discard, res.Body); err != nil {
			return sample{}, err
		}
		end := time.Now().UnixNano()
		ns, err := strconv.ParseInt(res.Header.Get("X-Server-Ns"), 10, 64)
		if err != nil {
			return sample{}, err
		}
		sent, err := strconv.ParseInt(res.Header.Get("X-Send-Ns"), 10, 64)
		return sample{ns, end - sent}, err
	}
	quantile := func(data []int64, scale float64) string {
		slices.Sort(data)
		return fmt.Sprintf("%.3f/%.3f", float64(data[(len(data)-1)/2])/scale, float64(data[(95*len(data)+99)/100-1])/scale)
	}
	for _, extra := range []string{"", "&dashboard=1"} {
		path := "/api/releases?zone=secure&async=1" + extra
		if _, err := query(path, true); err != nil {
			t.Fatal(err)
		}
		for _, tabs := range []int{1, 4} {
			var handler, transfer, allocated, objects []int64
			for range 20 {
				var before, after runtime.MemStats
				var wg sync.WaitGroup
				samples := make([]sample, tabs)
				errs := make([]error, tabs)
				start := make(chan struct{})
				for i := range tabs {
					wg.Go(func() { <-start; samples[i], errs[i] = query(path, false) })
				}
				runtime.ReadMemStats(&before)
				close(start)
				wg.Wait()
				runtime.ReadMemStats(&after)
				for i, result := range samples {
					if errs[i] != nil {
						t.Fatal(errs[i])
					}
					handler = append(handler, result.server)
					transfer = append(transfer, result.transfer)
				}
				allocated = append(allocated, int64(after.TotalAlloc-before.TotalAlloc)/int64(tabs))
				objects = append(objects, int64(after.Mallocs-before.Mallocs)/int64(tabs))
			}
			t.Logf("path=%s tabs=%d n=%d p50/p95 handler_ms=%s transfer_ms=%s MiB/request=%s allocs/request=%s", path, tabs, len(handler), quantile(handler, 1e6), quantile(transfer, 1e6), quantile(allocated, 1<<20), quantile(objects, 1))
		}
	}
}
