package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestServeHubForZone_SortsByPublishedAtDescending(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New())

	tOld := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	tMid := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	tNew := time.Date(2026, 12, 13, 15, 30, 0, 0, time.UTC)

	if err := svc.Artifacts().Publish(ctx, port.ArtifactRecord{
		ArtifactURI: "docs/older-guide",
		Version:     1,
		OriginZone:  zone.Secure,
		Title:       "Older Guide",
		PublishedAt: tOld,
		Content:     "old",
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Artifacts().Publish(ctx, port.ArtifactRecord{
		ArtifactURI: "releases/REL-2026.12.13-v0.10.27/release-notes-generate",
		Version:     1,
		OriginZone:  zone.Secure,
		Title:       "v0.10.27 Release Notes",
		PublishedAt: tNew,
		Content:     "newest",
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Artifacts().Publish(ctx, port.ArtifactRecord{
		ArtifactURI: "docs/middle-guide",
		Version:     1,
		OriginZone:  zone.Secure,
		Title:       "Middle Guide",
		PublishedAt: tMid,
		Content:     "mid",
	}); err != nil {
		t.Fatal(err)
	}
	// Also publish an artifact without explicit PublishedAt so ListVisible fills it from ev.TS.
	if err := svc.Artifacts().Publish(ctx, port.ArtifactRecord{
		ArtifactURI: "docs/auto-stamped",
		Version:     1,
		OriginZone:  zone.Secure,
		Title:       "Auto Stamped",
		Content:     "auto",
	}); err != nil {
		t.Fatal(err)
	}

	srv, err := web.NewServer(svc, st, web.Config{
		SessionToken: "tok-sec-hub-order",
		OpenToken:    "tok-open-hub-order",
	})
	if err != nil {
		t.Fatal(err)
	}

	r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18181/api/secure/hub", nil)
	r.Header.Set("X-Nerv-Token", srv.Token())
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Artifacts []struct {
			ArtifactURI string    `json:"artifact_uri"`
			PublishedAt time.Time `json:"published_at"`
		} `json:"artifacts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal hub response: %v", err)
	}
	if len(resp.Artifacts) != 4 {
		t.Fatalf("expected 4 artifacts, got %d", len(resp.Artifacts))
	}
	for _, a := range resp.Artifacts {
		if a.PublishedAt.IsZero() {
			t.Fatalf("expected non-zero published_at for %s", a.ArtifactURI)
		}
	}
	for i := 1; i < len(resp.Artifacts); i++ {
		if resp.Artifacts[i-1].PublishedAt.Before(resp.Artifacts[i].PublishedAt) {
			t.Fatalf("artifacts not sorted newest-first at index %d: %s (%s) before %s (%s)",
				i,
				resp.Artifacts[i-1].ArtifactURI, resp.Artifacts[i-1].PublishedAt,
				resp.Artifacts[i].ArtifactURI, resp.Artifacts[i].PublishedAt,
			)
		}
	}
	// Among explicit timestamps (tNew > tMid > tOld), order must be newest -> mid -> older.
	pos := make(map[string]int, len(resp.Artifacts))
	for i, a := range resp.Artifacts {
		pos[a.ArtifactURI] = i
	}
	if !(pos["releases/REL-2026.12.13-v0.10.27/release-notes-generate"] < pos["docs/middle-guide"] &&
		pos["docs/middle-guide"] < pos["docs/older-guide"]) {
		t.Fatalf("unexpected relative ordering: %+v", pos)
	}
}
