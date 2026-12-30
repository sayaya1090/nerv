package web

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// Exercise real persisted artifacts, login revocation and workspace routing together.
func TestHubOKFHTTP(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New()).WithDeploymentTier("hybrid-zones")
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"alpha": {ID: "alpha", Name: "Alpha", Repositories: []string{"demo"}},
		"beta":  {ID: "beta", Name: "Beta", Repositories: []string{"other"}},
	})
	srv, err := NewServer(svc, st, Config{UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	publish := func(t *testing.T, ws string, z zone.Zone, uri string, v int, title, content string, refs ...string) {
		t.Helper()
		err := svc.Artifacts().Publish(ctx, port.ArtifactRecord{
			ArtifactURI: uri, Version: v, Title: title, WorkspaceID: ws, OriginZone: z, Canonical: true,
			Kind: "markdown_deliverable", DerivedFrom: refs, Content: content,
			SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(content))),
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	login := func(t *testing.T, subject, role string, scope zone.Zone) string {
		t.Helper()
		g := userGrant{Issuer: localIssuer, Subject: subject, Role: "member", Scope: scope, WorkspaceRoles: map[string]string{"alpha": role}}
		if err := srv.users.update(g, false); err != nil {
			t.Fatal(err)
		}
		srv.users.mu.Lock()
		defer srv.users.mu.Unlock()
		token, err := srv.users.sessionLocked(ctx, g, time.Now().Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	query := func(t *testing.T, token string, z zone.Zone, params, tag string, want int) *httptest.ResponseRecorder {
		t.Helper()
		path := "https://localhost/api/" + string(z) + "/hub?zone=" + string(z)
		path += params
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("X-Nerv-Workspace", "alpha")
		req.AddCookie(&http.Cookie{Name: "nerv_sso", Value: token})
		if tag != "" {
			req.Header.Set("If-None-Match", tag)
		}
		res := httptest.NewRecorder()
		srv.ServeHTTP(res, req)
		if res.Code != want {
			t.Errorf("GET %s: status %d, want %d", path, res.Code, want)
		}
		return res
	}
	get := func(t *testing.T, token string, z zone.Zone, export, tag string, want int) *httptest.ResponseRecorder {
		t.Helper()
		if export != "" {
			export = "&okf_export=" + url.QueryEscape(export)
		}
		return query(t, token, z, export, tag, want)
	}
	list := func(t *testing.T, res *httptest.ResponseRecorder) map[string]app.KnowledgeItem {
		t.Helper()
		var response struct{ Knowledge []app.KnowledgeItem }
		if err := json.Unmarshal(res.Body.Bytes(), &response); err != nil {
			t.Error(err)
		}
		byURI := map[string]app.KnowledgeItem{}
		for _, row := range response.Knowledge {
			if _, ok := byURI[row.URI]; ok {
				t.Errorf("duplicate URI %q", row.URI)
			}
			byURI[row.URI] = row
		}
		return byURI
	}
	exclude := func(t *testing.T, body string, hidden ...string) {
		t.Helper()
		for _, s := range hidden {
			if strings.Contains(body, s) {
				t.Errorf("response disclosed forbidden marker %q", s)
			}
		}
	}
	doc := func(role, body string) string {
		return "---\ntype: onboarding\nx-nerv: {\"role\":\"" + role + "\",\"repository\":\"demo\"}\n---\n" + body
	}
	const plain = "# Plain Markdown\n[legacy link](https://example.org/docs)\n"
	const guide = "# CI 검증\n\n[workflow](https://example.org/ci)\n"
	publish(t, "alpha", zone.Secure, "docs/plain", 1, "Plain", plain)
	publish(t, "alpha", zone.Secure, "docs/companion", 1, "Companion", plain, "docs/plain@v1", "okf/manage@v1")
	publish(t, "alpha", zone.Secure, "okf/repo", 1, "Repository V1", doc("viewer", "Repository version one"))
	publish(t, "alpha", zone.Secure, "okf/repo", 2, "Repository V2", doc("viewer", "Repository version two"))
	publish(t, "alpha", zone.Secure, "okf/operate", 1, "Operator only", doc("operator", "Restricted operations"))
	publish(t, "alpha", zone.Secure, "okf/manage", 1, "Admin only", doc("admin", "Restricted administration"))
	publish(t, "beta", zone.Secure, "okf/foreign", 1, "Another workspace", doc("viewer", "Foreign procedures"))
	publish(t, "alpha", zone.Secure, "okf/guide", 1, "CI guide", doc("viewer", guide), "okf/repo@v1", "okf/operate@v1", "okf/manage@v1", "okf/foreign@v1", "okf/missing@v7")
	publish(t, "alpha", zone.Open, "okf/open", 1, "Open guide", doc("viewer", "Public content"), "okf/guide@v1")
	publish(t, "alpha", zone.Secure, "okf/same-name", 1, "Secure edition", doc("viewer", "Secure instructions"))
	publish(t, "alpha", zone.Open, "okf/same-name", 1, "Open edition", doc("viewer", "Open instructions"))
	publish(t, "alpha", zone.Secure, "okf/bad-role", 1, "Invalid role", doc("operatr", "Hidden by default"))
	before, err := st.ReadGlobal(ctx, zone.Secure, zone.Secure, 0)
	if err != nil {
		t.Fatal(err)
	}
	operator := login(t, "staff", "operator", zone.Secure)
	admin := login(t, "admin", "admin", zone.Secure)
	snapshot := get(t, operator, zone.Secure, "", "", 200)
	tag := snapshot.Header().Get("ETag")
	t.Run("mixed Markdown and exact bidirectional version links", func(t *testing.T) {
		rows := list(t, snapshot)
		if rows["okf/guide@v1"].Type != "onboarding" || rows["okf/repo@v2"].URI == "" || rows["okf/operate@v1"].URI == "" {
			t.Fatalf("missing visible concepts: %+v", rows)
		}
		if _, ok := rows["docs/plain@v1"]; ok {
			t.Fatal("plain Markdown became a concept")
		}
		var payload struct{ Artifacts []port.ArtifactRecord }
		if err := json.Unmarshal(snapshot.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(payload.Artifacts, func(a port.ArtifactRecord) bool { return a.ArtifactURI == "docs/plain" && a.Content == plain }) {
			t.Fatal("plain Markdown changed")
		}
		linked := func(from, to string) bool {
			return slices.ContainsFunc(rows[from].Links, func(l app.KnowledgeLink) bool { return l.URI == to && l.Relation != "" })
		}
		if !linked("okf/guide@v1", "okf/repo@v1") || !linked("okf/repo@v1", "okf/guide@v1") || linked("okf/guide@v1", "okf/repo@v2") || !linked("okf/guide@v1", "okf/operate@v1") {
			t.Errorf("wrong lineage: %+v", rows)
		}
		exclude(t, snapshot.Body.String(), "okf/foreign", "Another workspace", "okf/manage", "Admin only", "okf/missing", "okf/bad-role")
		if !slices.ContainsFunc(payload.Artifacts, func(a port.ArtifactRecord) bool {
			return a.ArtifactURI == "docs/companion" && slices.Equal(a.DerivedFrom, []string{"docs/plain@v1"})
		}) {
			t.Fatal("legacy edge removed or restricted edge exposed")
		}
		if list(t, get(t, admin, zone.Secure, "", "", 200))["okf/manage@v1"].URI == "" {
			t.Fatal("administrator document inaccessible")
		}
	})
	t.Run("same key in two zones", func(t *testing.T) {
		for _, tc := range []struct {
			z            zone.Zone
			want, reject string
		}{{zone.Secure, "Secure instructions", "Open instructions"}, {zone.Open, "Open instructions", "Secure instructions"}} {
			token := login(t, "reader-"+string(tc.z), "viewer", tc.z)
			export := get(t, token, tc.z, "okf/same-name@v1", "", 200)
			if !strings.Contains(export.Body.String(), tc.want) {
				t.Errorf("missing %s edition", tc.z)
			}
			exclude(t, export.Body.String(), tc.reject)
		}
	})
	t.Run("scoped export and revocation", func(t *testing.T) {
		get(t, operator, zone.Secure, "okf/operate@v1", "", 200)
		const search = "&knowledge=1"
		index := query(t, operator, zone.Secure, search, "", 200)
		if !strings.Contains(index.Header().Get("Cache-Control"), "no-store") || list(t, index)["okf/operate@v1"].URI == "" {
			t.Fatal("operator search must be accessible and non-cacheable")
		}
		exclude(t, index.Body.String(), `"artifacts"`, "Restricted operations", "okf/manage", "okf/foreign")
		viewer := login(t, "staff", "viewer", zone.Secure)
		query(t, operator, zone.Secure, search, "", 401)
		updated := query(t, viewer, zone.Secure, search, "", 200)
		exclude(t, updated.Body.String(), "okf/operate", "Operator only", "okf/manage", "okf/foreign")
		if list(t, updated)["okf/guide@v1"].URI == "" {
			t.Fatal("search lost viewer document")
		}
		get(t, operator, zone.Secure, "", tag, 401)
		get(t, operator, zone.Secure, "okf/operate@v1", "", 401)
		res := get(t, viewer, zone.Secure, "", tag, 200)
		exclude(t, res.Body.String(), "okf/operate", "Operator only", "Restricted operations", "okf/manage", "okf/foreign", "okf/missing")
		if list(t, res)["okf/guide@v1"].URI == "" {
			t.Fatal("role downgrade hid viewer document")
		}
		absent := get(t, viewer, zone.Secure, "okf/not-found@v1", "", 404)
		for _, uri := range []string{"okf/operate@v1", "okf/manage@v1", "okf/foreign@v1", "okf/missing@v7"} {
			hidden := get(t, viewer, zone.Secure, uri, "", 404)
			if hidden.Body.String() != absent.Body.String() {
				t.Errorf("%s distinguishable from unknown document", uri)
			}
		}
		export := get(t, viewer, zone.Secure, "okf/guide@v1", "", 200)
		var file struct{ Filename, Content string }
		if err := json.Unmarshal(export.Body.Bytes(), &file); err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(file.Filename, ".md") || !strings.HasPrefix(file.Content, "---\n") || !strings.Contains(file.Content, guide) || !strings.Contains(file.Content, "okf/repo@v1") {
			t.Errorf("export did not preserve Markdown and authorized provenance: %+v", file)
		}
		exclude(t, file.Content, "okf/repo@v2", "okf/operate", "okf/manage", "okf/foreign", "okf/missing")
	})
	t.Run("open reader cannot resolve secure provenance", func(t *testing.T) {
		viewer := login(t, "public", "viewer", zone.Open)
		res := get(t, viewer, zone.Open, "", "", 200)
		if list(t, res)["okf/open@v1"].URI == "" {
			t.Fatal("open concept missing")
		}
		exclude(t, res.Body.String(), "okf/guide", "CI guide", "okf/repo", "okf/operate")
		get(t, viewer, zone.Open, "okf/guide@v1", "", 404)
		export := get(t, viewer, zone.Open, "okf/open@v1", "", 200)
		exclude(t, export.Body.String(), "okf/guide", "CI guide")
	})
	after, err := st.ReadGlobal(ctx, zone.Secure, zone.Secure, 0)
	if err != nil || len(before) != len(after) {
		t.Fatalf("GET changed ledger: %d to %d (%v)", len(before), len(after), err)
	}
	stored, _, err := svc.Artifacts().ReadContent(ctx, zone.Secure, "okf/guide@v1")
	if err != nil || string(stored) != doc("viewer", guide) {
		t.Fatal("export changed canonical artifact")
	}
	t.Run("sensitive fields not searchable or exportable", func(t *testing.T) {
		value := "Bearer " + strings.Repeat("x", 32)
		// A preview-only scan misses the token at the end of an exported file.
		publish(t, "alpha", zone.Secure, "okf/leak", 1, "Unsafe example", doc("viewer", strings.Repeat("line\n", 2000)+value))
		publish(t, "alpha", zone.Secure, "okf/dialog", 1, "Raw example", doc("viewer", "user: raw-dialog-input\nassistant: raw-dialog-output"))
		reply := query(t, admin, zone.Secure, "&knowledge=1", "", 200)
		exclude(t, reply.Body.String(), value, "raw-dialog-input", "raw-dialog-output", "okf/leak", "okf/dialog")
		for _, uri := range []string{"okf/leak@v1", "okf/dialog@v1"} {
			get(t, admin, zone.Secure, uri, "", 404)
		}
	})
}
