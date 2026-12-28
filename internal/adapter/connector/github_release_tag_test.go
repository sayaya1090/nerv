package connector

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestReadReleaseTag(t *testing.T) {
	sha, tagSHA := strings.Repeat("a", 40), strings.Repeat("b", 40)
	for _, tc := range []struct{ name, status string }{
		{"lightweight", "match"}, {"annotated", "match"}, {"wrong", "mismatch"}, {"wrong-annotated", "mismatch"}, {"missing", "missing"}, {"hidden", "missing_or_hidden"}, {"forbidden", "permission_denied"}, {"invalid", "invalid_response"}, {"nested", "match"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" {
					t.Errorf("unexpected method %s", r.Method)
				}
				write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
				switch r.URL.Path {
				case "/repos/acme/nerv/git/ref/tags/v2":
					obj := gitTagObject{SHA: sha, Type: "commit"}
					switch tc.name {
					case "annotated", "nested", "wrong-annotated":
						obj = gitTagObject{SHA: tagSHA, Type: "tag"}
					case "wrong":
						obj.SHA = tagSHA
					case "invalid":
						obj.Type = "blob"
					case "missing", "hidden":
						w.WriteHeader(404)
						return
					case "forbidden":
						http.Error(w, "secret", 403)
						return
					}
					write(map[string]any{"ref": "refs/tags/v2", "object": obj})
				case "/repos/acme/nerv/git/tags/" + tagSHA:
					obj := gitTagObject{SHA: sha, Type: "commit"}
					if tc.name == "wrong-annotated" {
						obj.SHA = strings.Repeat("d", 40)
					}
					if tc.name == "nested" {
						obj = gitTagObject{SHA: strings.Repeat("c", 40), Type: "tag"}
					}
					write(map[string]any{"sha": tagSHA, "object": obj})
				case "/repos/acme/nerv/git/tags/" + strings.Repeat("c", 40):
					write(map[string]any{"sha": strings.Repeat("c", 40), "object": gitTagObject{SHA: sha, Type: "commit"}})
				case "/repos/acme/nerv/git/matching-refs/tags/v2":
					if tc.name == "hidden" {
						w.WriteHeader(404)
						return
					}
					write([]map[string]string{{"ref": "refs/tags/v20"}})
				case "/repos/acme/nerv/releases/tags/v2":
					write(map[string]string{"tag_name": "v2", "body": "secret\n| **비교 범위** | `v1...aaaaaaaa` |\n"})
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
					w.WriteHeader(400)
				}
			}))
			defer srv.Close()
			g, err := NewGitHubConnector(config.IntegrationProfile{Name: "read", Provider: "github", Repo: "acme/nerv", Zone: zone.Secure, APIBaseURL: srv.URL}, true)
			if err != nil {
				t.Fatal(err)
			}
			got := g.ReadReleaseTag(t.Context(), "v2", sha)
			if ref := g.ReadReleaseTagRef(t.Context(), "v2", sha); ref.Status != tc.status || ref.CommitSHA != got.CommitSHA || ref.NotesStatus != "not_checked" {
				t.Fatal(ref)
			}
			for _, version := range []string{"2", "v2"} {
				err := g.CheckReleaseWorkflow(t.Context(), ".github/workflows/release-tag.yml", sha, map[string]string{"version": version, "sha": sha})
				if (err == nil) != (tc.status == "match" || tc.status == "missing") {
					t.Fatalf("preflight %s: %v", tc.status, err)
				}
				if tc.status == "mismatch" && (!strings.Contains(err.Error(), got.CommitSHA) || !strings.Contains(err.Error(), sha)) {
					t.Fatal(err)
				}
			}
			if err := g.CheckReleaseWorkflow(t.Context(), "release-notes.yml", sha, map[string]string{"version": "v2"}); err != nil {
				t.Fatal(err)
			}
			if err := g.CheckReleaseWorkflow(t.Context(), "release-tag.yml", sha, map[string]string{"version": "v2", "sha": tagSHA}); err == nil {
				t.Fatal("accepted different workflow input SHA")
			}
			if got.Status != tc.status {
				t.Fatalf("%+v", got)
			}
			if tc.status == "match" && (got.CommitSHA != sha || got.NotesBase != "v1" || got.NotesStatus != "head_prefix_match" || (tc.name == "lightweight") != (got.ObjectSHA == sha)) {
				t.Fatalf("%+v", got)
			}
			raw, _ := json.Marshal(got)
			if strings.Contains(string(raw), "secret") {
				t.Fatal("leaked body")
			}
			if g.ReadReleaseTag(t.Context(), "../bad", sha).Status != "invalid_tag" {
				t.Fatal("accepted unsafe ref")
			}
		})
	}
}

func TestReleaseRangeMarker(t *testing.T) {
	sha := strings.Repeat("a", 40)
	marker := "<!-- release-range:v1 base=prod/1.0 head=" + sha + " -->"
	legacy := "| **비교 범위** | `v1...aaaaaaaa` |"
	for _, tc := range []struct{ body, want string }{
		{marker + "\r\nComparison", "match"},
		{strings.Replace(marker, sha, sha[:8]+strings.Repeat("b", 32), 1) + "\n" + legacy, "head_mismatch"},
		{marker + "\n" + marker, "unverified"},
		{strings.Replace(marker, sha, sha[:8], 1) + "\n" + legacy, "unverified"},
		{strings.Replace(marker, "v1", "v9", 1) + "\n" + legacy, "unverified"},
		{legacy, "head_prefix_match"},
	} {
		var o port.ReleaseTagObservation
		observeNotes(&o, tc.body, sha)
		if o.NotesStatus != tc.want || tc.want == "match" && (o.NotesBase != "prod/1.0" || o.NotesHead != sha) {
			t.Errorf("%s: %+v", tc.body, o)
		}
	}
}
