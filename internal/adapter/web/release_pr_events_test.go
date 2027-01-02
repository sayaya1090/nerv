package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/connector"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestReleasePRChange(t *testing.T) {
	for _, n := range []int{1, 26} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			ctx := t.Context()
			st, err := jsonl.New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			var calls, stage atomic.Int32
			slow := make(chan struct{})
			unblock := make(chan struct{})
			tip := strings.Repeat("b", 40)
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				phase := stage.Load()
				time.Sleep(4 * time.Millisecond)
				w.Header().Set("Content-Type", "application/json")
				switch {
				case strings.Contains(r.URL.Path, "/pulls/"):
					var id int
					fmt.Sscanf(r.URL.Path, "/repos/acme/app/pulls/%d", &id)
					if id == 1 && phase == 2 {
						close(slow)
						select {
						case <-unblock:
						case <-r.Context().Done():
							return
						}
					}
					if id == 1 && phase == 4 {
						w.WriteHeader(503)
						return
					}
					merged := id == 1 && phase == 3
					state := "open"
					if merged {
						state = "closed"
					}
					fmt.Fprintf(w, `{"number":%d,"title":"phase-%d","state":"%s","mergeable":true,"merged":%t,"merge_commit_sha":"%s","head":{"ref":"nerv/%d","sha":"%040x"},"base":{"ref":"release/v1.2.0"}}`, id, phase, state, merged, tip, id, id)
				case strings.Contains(r.URL.Path, "/actions/runs"):
					if phase == 1 && r.URL.Query().Get("head_sha") == fmt.Sprintf("%040x", 1) {
						fmt.Fprintf(w, `{"workflow_runs":[{"id":1,"name":"ci","path":".github/workflows/ci.yml","status":"in_progress","head_sha":"%s"}]}`, r.URL.Query().Get("head_sha"))
						return
					}
					fmt.Fprintf(w, `{"workflow_runs":[{"id":1,"name":"ci","path":".github/workflows/ci.yml","status":"completed","conclusion":"success","head_sha":"%s"}]}`, r.URL.Query().Get("head_sha"))
				case strings.Contains(r.URL.Path, "/branches/"):
					fmt.Fprintf(w, `{"commit":{"sha":"%s"}}`, tip)
				default:
					t.Errorf("unexpected %s", r.URL.Path)
					w.WriteHeader(404)
				}
			}))
			defer api.Close()
			t.Setenv("TEST_1443", "fixture")
			gh, err := connector.NewExternalConnector(config.IntegrationProfile{Name: "gh", Provider: "github", Zone: zone.Secure, APIBaseURL: api.URL, Repo: "acme/app", AuthEnv: "TEST_1443", WebhookSecretEnv: "TEST_1443"}, true)
			if err != nil {
				t.Fatal(err)
			}
			svc := app.NewService(st, nil)
			rel := delivery.Release{ReleaseID: "REL-1443", Version: "v1.2.0", ReleaseBranch: "release/v1.2.0", Title: "events", State: delivery.ReleasePlanning, Zone: zone.Secure, Deployment: delivery.DeploymentPlan{Connector: "gh", Environment: "staging", Strategy: "rolling", RollbackRef: "old", CandidateSHA: tip}, TestSchedule: []delivery.TestMilestone{{MilestoneID: "ci", Title: "CI", Status: delivery.MilestonePending}}}
			for i := 1; i <= n; i++ {
				id := fmt.Sprintf("CASE-%d", i)
				if _, err := svc.OpenCase(ctx, id, "test", zone.Secure, 30, 5); err != nil {
					t.Fatal(err)
				}
				b, _ := json.Marshal(caseflow.CasePullRequest{Connector: "gh", Repo: "acme/app", Number: i})
				if _, err := st.AppendCase(ctx, id, ledger.Event{Type: ledger.CasePRLinked, CaseID: id, Zone: zone.Secure, Data: b}); err != nil {
					t.Fatal(err)
				}
				rel.IncludedCases = append(rel.IncludedCases, id)
			}
			bg, cancel := context.WithCancel(ctx)
			srv := &Server{svc: svc, caseExecManager: newCaseExecManager(bg, cancel), releaseWatcher: newReleaseWatcher(45 * time.Second), sseHub: newSSEHub(1, time.Minute)}
			defer func() { cancel(); srv.bgWG.Wait() }()
			frames := make(chan any, 16)
			srv.stream.feeds[zone.Secure] = &zoneFeed{listeners: map[chan any]struct{}{frames: {}}}
			target := []releaseExternalTarget{{Release: rel}}
			read := func(force bool) *delivery.ReleasePRReport {
				entries, _ := srv.resolveReleaseExternalSnapshots(ctx, zone.Secure, target, nil, !force, force)
				return entries[rel.ReleaseID].PRReport
			}
			if read(true).AllMerged || calls.Load() != 0 {
				t.Fatal("missing connector")
			}
			svc.WithConnectors(map[string]port.ExternalConnector{"gh": gh})
			raw, _ := json.Marshal(rel)
			if _, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.ReleasePlanned, Zone: zone.Secure, Data: raw}); err != nil {
				t.Fatal(err)
			}
			rels, err := svc.ListReleases(ctx, zone.Secure)
			if err != nil {
				t.Fatal(err)
			}
			rel = rels[rel.ReleaseID]
			target[0].Release = rel
			initial := read(true)
			if initial == nil || initial.OpenCount != n {
				t.Fatalf("initial %+v", initial)
			}
			stage.Store(1)
			calls.Store(0)
			start := time.Now()
			baseline := read(true)
			elapsed, full := time.Since(start), calls.Swap(0)
			if baseline.OpenCount != n || baseline.PullRequests[0].CIStatus == delivery.CIStatusPassed || full < int32(2*n) {
				t.Fatalf("full %d %+v", full, baseline)
			}
			send := func(id string, number int, at time.Time) int {
				body := fmt.Sprintf(`{"repository":{"full_name":"acme/app"},"workflow_run":{"id":"%s","updated_at":"%s","pull_requests":[{"number":%d}]}}`, id, at.Format(time.RFC3339Nano), number)
				r := httptest.NewRequest("POST", "/webhooks/gh", strings.NewReader(body))
				r.SetPathValue("name", "gh")
				r.Header.Set("X-GitHub-Event", "workflow_run")
				r.Header.Set("X-GitHub-Delivery", id)
				r.Header.Set("X-Hub-Signature-256", connector.SignHMACSHA256("fixture", []byte(body)))
				w := httptest.NewRecorder()
				srv.handleExternalWebhook(w, r)
				return w.Code
			}
			wait := func() map[string]any {
				select {
				case v := <-frames:
					return v.(map[string]any)
				case <-time.After(4 * time.Second):
					t.Fatal("no event")
					return nil
				}
			}
			stage.Store(5)
			at := time.Now().UTC()
			if got := send("first", 1, at); got != 200 {
				t.Fatal(got)
			}
			frame := wait()
			if frame["type"] != "release.pr.changed" || frame["provider_at"] != at || read(false).PullRequests[0].CIStatus != delivery.CIStatusPassed || calls.Load() != 2 {
				t.Fatalf("%+v calls=%d", frame, calls.Load())
			}
			t.Logf("PRs=%d baseline_full=%v requests=%d provider=%s received=%s applied=%s targeted=%v requests=%d", n, elapsed, full, at.Format(time.RFC3339Nano), frame["received_at"].(time.Time).Format(time.RFC3339Nano), frame["applied_at"].(time.Time).Format(time.RFC3339Nano), frame["applied_at"].(time.Time).Sub(at), calls.Load())
			for i, pr := range read(false).PullRequests {
				if i == 0 && pr.Title != "phase-5" || i > 0 && pr.Title != "phase-1" {
					t.Fatalf("unexpected row update %+v", pr)
				}
			}
			if send("first", 1, at) == 200 {
				t.Fatal("duplicate")
			}
			if send("unrelated", 99, at) != 200 {
				t.Fatal("unrelated")
			}
			srv.bgWG.Wait()
			if calls.Load() != 2 || len(frames) != 0 {
				t.Fatal("unrelated lookup")
			}
			if srv.workspaceStreamFrame(ctx, streamTicket{workspace: "elsewhere", zone: zone.Secure}, frame) != nil {
				t.Fatal("foreign scope")
			}
			stage.Store(2)
			done := make(chan *delivery.ReleasePRReport, 1)
			go func() { done <- read(true) }()
			select {
			case <-slow:
			case <-time.After(3 * time.Second):
				t.Fatal("no overlapping read")
			}
			stage.Store(3)
			send("older", 1, at.Add(-time.Minute))
			wait()
			close(unblock)
			if !((<-done).PullRequests[0].Merged) {
				t.Fatal("late read won")
			}
			latest := read(false)
			if latest.BranchHeadSHA != tip || latest.MergedCount != 1 || latest.OpenCount != n-1 || latest.PullRequests[0].MergeSHA != tip {
				t.Fatalf("branch mismatch %+v", latest)
			}
			before := calls.Load()
			if send("redundant", 1, at) != 200 {
				t.Fatal("late CI")
			}
			srv.bgWG.Wait()
			if calls.Load() != before || len(frames) != 0 {
				t.Fatal("immutable merge queried again")
			}
			stage.Store(4)
			srv.enqueuePRChanges(app.SyncSummary{Connector: "gh", Revision: svc.ConnectorRevision(), Zone: zone.Secure, Changes: []port.PullRequestChange{{Number: 1}}}, at)
			wait()
			if read(false).PullRequests[0].Error == "" {
				t.Fatal("API failure hidden")
			}
			stage.Store(3)
			// Simulate webhook loss and normal TTL reconciliation.
			cache := srv.releaseExtCache
			key := releaseExternalCacheKey(zone.Secure, rel.ReleaseID)
			cache.mu.Lock()
			entry := cache.entries[key]
			entry.FetchedAt = time.Now().Add(-time.Minute)
			cache.entries[key] = entry
			cache.mu.Unlock()
			read(false)
			srv.bgWG.Wait()
			if recovered := read(false); recovered.MergedCount != 1 || recovered.PullRequests[0].Error != "" {
				t.Fatal("missed event recovery")
			}
			svc.WithConnectors(nil)
			if read(false) != nil {
				t.Fatal("removed connector served cached rows")
			}
			srv.bgWG.Wait()
			if read(false).AllMerged {
				t.Fatal("uninstalled connector")
			}
		})
	}
}
