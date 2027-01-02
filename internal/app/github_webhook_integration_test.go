package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/connector"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// Only the readback of the pending PR and the actor preflight are fixtures.
// Exercise the real signature check, event decoder and HTTP dispatch.
type actionProvider interface {
	port.ExternalConnector
	port.WebhookBodyIdentity
	port.BackMergeWakeSource
	DispatchBackMerge(context.Context, string, delivery.BackMergeMilestone) (int64, error)
}

type signedActionFixture struct {
	*observedPR
	client actionProvider
}

func (f *signedActionFixture) VerifyAndParseWebhook(h map[string]string, b []byte) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return f.client.VerifyAndParseWebhook(h, b)
}
func (f *signedActionFixture) WebhookBodyIdentifiesEvent() bool {
	return f.client.WebhookBodyIdentifiesEvent()
}
func (f *signedActionFixture) BackMergeWake(h map[string]string, b []byte) (port.BackMergeWake, bool) {
	return f.client.BackMergeWake(h, b)
}
func (f *signedActionFixture) DispatchBackMerge(ctx context.Context, id string, m delivery.BackMergeMilestone) (int64, error) {
	return f.client.DispatchBackMerge(ctx, id, m)
}

func TestSignedActionRedelivery(t *testing.T) {
	s, f, r := observeFixture(t, "ci_running", false)
	f.status = "ready"
	const secret = "test-webhook"
	t.Setenv("TEST_ACTION_SECRET", secret)
	var posts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != "POST" || req.URL.Path != "/repos/"+backRepo+"/actions/workflows/"+r.BackMerge.ActionFile()+"/dispatches" {
			t.Errorf("unexpected %s %s", req.Method, req.URL.Path)
			http.Error(w, "unexpected", 400)
			return
		}
		posts.Add(1)
		fmt.Fprint(w, `{"workflow_run_id":777}`)
	}))
	defer server.Close()
	connect := func(svc *Service) {
		t.Helper()
		g, err := connector.NewExternalConnector(config.IntegrationProfile{Name: "gh", Provider: "github", Repo: backRepo, Zone: zone.Secure, APIBaseURL: server.URL, WebhookSecretEnv: "TEST_ACTION_SECRET", AllowOutboundPush: true}, true)
		if err != nil {
			t.Fatal(err)
		}
		svc.WithConnectors(map[string]port.ExternalConnector{"gh": &signedActionFixture{f, g.(actionProvider)}})
	}
	connect(s)
	h := map[string]string{"X-GitHub-Event": "pull_request_review", "X-GitHub-Delivery": "one"}
	send := func(repo string, want error) {
		t.Helper()
		body := []byte(fmt.Sprintf(`{"repository":{"full_name":%q},"pull_request":{"number":1058,"base":{"ref":"main"},"head":{"ref":"release/v1","sha":%q}}}`, repo, f.head))
		if !errors.Is(want, port.ErrInvalidWebhookSignature) {
			h["X-Hub-Signature-256"] = connector.SignHMACSHA256(secret, body)
		}
		if _, e := s.HandleExternalWebhook(t.Context(), "gh", h, body); !errors.Is(e, want) {
			t.Fatalf("got %v want %v", e, want)
		}
	}
	send(backRepo, port.ErrInvalidWebhookSignature)
	send("other/repo", connector.ErrWebhookRepository)
	if posts.Load() != 0 || f.reads != 0 {
		t.Fatal("unauthorized wake")
	}
	send(backRepo, nil)
	send(backRepo, ErrWebhookReplayDetected)
	// Discard both the service and HTTP client. Only the ledger should
	// identify the signed body when the delivery headers change.
	s = NewService(s.store, nil).WithDeploymentTier("hybrid-zones")
	connect(s)
	h["X-GitHub-Delivery"] = "two"
	h["X-Nerv-Signature-256"] = "different"
	send(backRepo, ErrWebhookReplayDetected)
	m := readBackMergeRelease(t, s, r).BackMerge
	if posts.Load() != 1 || f.reads != 1 || m.RunID != 777 || !m.Pending {
		t.Fatalf("posts=%d reads=%d state=%+v", posts.Load(), f.reads, m)
	}
	t.Log("PASS signed delivery, one dispatch POST, two replays denied including after restart")
}
