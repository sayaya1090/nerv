package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/app"
)

func TestWebhookLeaseUnavailable(t *testing.T) {
	w := httptest.NewRecorder()
	writeConnectorError(w, fmt.Errorf("%w: private detail", app.ErrWebhookLeaseUnavailable))
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "webhook replay protection store unavailable") || strings.Contains(w.Body.String(), "private detail") {
		t.Fatalf("status %d body %s", w.Code, w.Body)
	}
}
