// The WASI guest sees only the host projection. It has no token, URL or network access.
package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"unicode/utf8"
)

var version = "1.0.0"

type request struct {
	Contract  int    `json:"contract_version"`
	ID        string `json:"id"`
	Version   string `json:"version"`
	Operation string `json:"operation"`
	Workspace struct {
		ID string `json:"id"`
	} `json:"workspace"`
	Grants  []string `json:"grants"`
	Payload *struct {
		Provider     string   `json:"provider"`
		Repositories []string `json:"repositories"`
		Schema       int      `json:"schema_version"`
		Interface    string   `json:"interface"`
		Major        int      `json:"major"`
		Operation    string   `json:"operation"`
	} `json:"payload"`
}

// Accept only the two path components of a source configuration target.
func validTarget(slug string) bool {
	owner, repo, ok := strings.Cut(slug, "/")
	if !ok {
		return false
	}
	for _, part := range []string{owner, repo} {
		if len(part) == 0 || len(part) > 100 || part[0] == '.' {
			return false
		}
		for _, c := range part {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.') {
				return false
			}
		}
	}
	return true
}

func serve(in io.Reader, out io.Writer) error {
	const limit = 256 << 10
	raw, err := io.ReadAll(io.LimitReader(in, limit+1))
	var r request
	if err != nil || len(raw) > limit || !utf8.Valid(raw) || json.Unmarshal(raw, &r) != nil ||
		r.Contract != 1 || r.ID != "ext-github" || r.Version != version || r.Operation != "read" ||
		strings.TrimSpace(r.Workspace.ID) == "" || !slices.Contains(r.Grants, "workspace.read") ||
		!slices.Contains(r.Grants, "source.configuration.read") {
		return errors.New("denied")
	}
	data := map[string]any{"provider": "github", "version": version, "contract_version": "source_control_v1", "service": "SourceControl@1", "binding_state": "missing", "repositories": []string{}, "operations": []string{}}
	if p := r.Payload; p != nil {
		if p.Schema != 1 || p.Interface != "SourceControl" || p.Major != 1 {
			return errors.New("unsupported")
		}
		switch p.Operation {
		case "configuration.read":
			if p.Provider != "github" || p.Repositories == nil {
				return errors.New("denied")
			}
			type repository struct {
				FullName string `json:"full_name"`
			}
			repos := make([]repository, len(p.Repositories))
			for i, slug := range p.Repositories {
				if !validTarget(slug) {
					return errors.New("denied")
				}
				repos[i].FullName = slug
			}
			data["repositories"] = repos
		case "repository.read", "issue.read", "pr.read", "ci.read":
			data = map[string]any{"accepted": true, "delegate": p.Operation}
		default:
			return errors.New("denied")
		}
	}
	// Check the entire response including the trailing newline before writing.
	response, err := json.Marshal(map[string]any{"contract_version": 1, "data": data})
	if err != nil || len(response) >= limit {
		return errors.New("invalid response")
	}
	_, err = out.Write(append(response, '\n'))
	return err
}
func main() {
	if serve(os.Stdin, os.Stdout) != nil {
		os.Exit(1)
	}
}
