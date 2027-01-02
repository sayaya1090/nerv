package app_test

import (
	"errors"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/connector"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestSignedWebhookRedelivery(t *testing.T) {
	const secret = "fixture"
	t.Setenv("TEST_SOURCE_SECRET", secret)
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	conns := map[string]port.ExternalConnector{}
	for _, name := range []string{"one", "two"} {
		c, err := connector.NewExternalConnector(config.IntegrationProfile{Name: name, Provider: "github", Repo: "owner/repo", Zone: zone.Secure, WebhookSecretEnv: "TEST_SOURCE_SECRET"}, false)
		if err != nil {
			t.Fatal(err)
		}
		conns[name] = c
	}
	open := func() *app.Service { return app.NewService(store, nil).WithConnectors(conns) }
	svc := open()
	body := []byte(`{"action":"completed","repository":{"full_name":"owner/repo"},"workflow_run":{"id":123}}`)
	h := map[string]string{"X-GitHub-Event": "workflow_run", "X-GitHub-Delivery": "initial"}
	check := func(name string, want error) {
		t.Helper()
		if _, err := svc.HandleExternalWebhook(t.Context(), name, h, body); !errors.Is(err, want) {
			t.Fatalf("connector %s got %v want %v", name, err, want)
		}
	}
	check("one", port.ErrInvalidWebhookSignature)
	h["X-Hub-Signature-256"] = connector.SignHMACSHA256(secret, body)
	check("one", nil)
	svc = open()
	check("one", app.ErrWebhookReplayDetected)
	h["X-GitHub-Delivery"] = "redelivery"
	h["X-Nerv-Signature-256"] = "unrelated"
	check("one", app.ErrWebhookReplayDetected)
	check("two", nil)
}
