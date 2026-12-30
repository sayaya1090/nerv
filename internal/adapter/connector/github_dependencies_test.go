package connector

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestGitHubDependencies(t *testing.T) {
	for _, mode := range []string{"ok", "403", "429", "503", "missing", "foreign", "null", "broken", "empty"} {
		t.Run(mode, func(t *testing.T) {
			g := budgetFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Query().Get("per_page") != "100" {
					t.Error(r.Method, r.URL)
				}
				switch r.URL.Path {
				case "/repos/org/repo/issues/1314/dependencies/blocked_by":
					if r.URL.Query().Get("page") == "1" {
						next := "http://" + r.Host + r.URL.Path + "?per_page=100&page=2"
						if mode == "missing" {
							next = strings.TrimSuffix(next, "2") + "3"
						}
						if mode == "foreign" {
							next = "https://invalid.example/?page=2"
						}
						w.Header().Set("Link", "<"+next+">; rel=\"next\"")
						fmt.Fprint(w, `[{"number":1312,"repository_url":"https://api.github.com/repos/org/repo"}]`)
						return
					}
					switch mode {
					case "403":
						w.WriteHeader(403)
					case "429":
						w.WriteHeader(429)
					case "503":
						w.WriteHeader(503)
					case "empty":
						fmt.Fprint(w, "[]")
					case "null":
						fmt.Fprint(w, "null")
					case "broken":
						fmt.Fprint(w, "[{}]")
					default:
						fmt.Fprint(w, `[{"number":1313,"repository_url":"https://api.github.com/repos/org/repo"}]`)
					}
				case "/repos/org/repo/issues/1314/dependencies/blocking":
					fmt.Fprint(w, `[{"number":12,"repository_url":"https://api.github.com/repos/other/repo"}]`)
				default:
					t.Error(r.URL)
					w.WriteHeader(404)
				}
			})
			d, err := g.FetchIssueDependencies(t.Context(), "github:org/repo#1314")
			if mode == "ok" {
				if err != nil || strings.Join(d.BlockedBy, ",") != "github:org/repo#1312,github:org/repo#1313" || strings.Join(d.Blocking, ",") != "github:other/repo#12" {
					t.Fatal(d, err)
				}
			} else if err == nil || len(d.BlockedBy)+len(d.Blocking) != 0 {
				t.Fatal(d, err)
			}
		})
	}
}
