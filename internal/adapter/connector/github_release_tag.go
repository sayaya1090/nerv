package connector

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/port"
)

// Do not use conditional sync caches or expose GitHub response bodies to readers.
func (g *GitHubConnector) readTagJSON(ctx context.Context, path string, dst any) string {
	now := g.now()
	if now.Before(g.rateLimitResetUntil()) {
		return "rate_limited"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.prof.APIBaseURL+"/repos/"+g.prof.Repo+path, nil)
	if err != nil {
		return "unavailable"
	}
	g.applyHeaders(req)
	resp, err := g.client.Do(req)
	if err != nil {
		return "unavailable"
	}
	defer resp.Body.Close()
	g.recordRateLimit(resp, now)
	switch resp.StatusCode {
	case 401, 403:
		if resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("Retry-After") != "" {
			return "rate_limited"
		}
		return "permission_denied"
	case 429:
		return "rate_limited"
	case 404:
		return "missing_or_hidden"
	case 200:
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxConnectorResponseBytes+1))
		if err != nil || len(body) > maxConnectorResponseBytes || json.Unmarshal(body, dst) != nil {
			return "invalid_response"
		}
		return "ok"
	default:
		return "unavailable"
	}
}

type gitTagObject struct {
	SHA  string `json:"sha"`
	Type string `json:"type"`
}

var releaseTagName = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9._+-]{0,199}$")
var legacyNotesRange = regexp.MustCompile("(?m)^\\| \\*\\*비교 범위\\*\\* \\| `([A-Za-z0-9_+./-]+)\\.\\.\\.([a-fA-F0-9]{8,64})` \\|\\r?$")

const rangeMarker = "<!-- release-range:"

var machineNotesRange = regexp.MustCompile(`(?m)^<!-- release-range:v1 base=([A-Za-z0-9_+./-]+) head=([a-fA-F0-9]{40}|[a-fA-F0-9]{64}) -->\r?$`)

// A malformed, ambiguous or unknown marker must not fall back to the display table.
func observeNotes(o *port.ReleaseTagObservation, body, candidate string) {
	re := legacyNotesRange
	machine := strings.Contains(body, rangeMarker)
	if machine {
		re = machineNotesRange
	}
	matches := re.FindAllStringSubmatch(body, 2)
	if len(matches) != 1 || (machine && strings.Count(body, rangeMarker) != 1) || strings.Contains(matches[0][1], "..") {
		o.NotesStatus = "unverified"
		return
	}
	o.NotesBase, o.NotesHead = matches[0][1], matches[0][2]
	o.NotesStatus = "head_mismatch"
	if !delivery.ValidCommitRevision(candidate) {
		return
	}
	if machine {
		if strings.EqualFold(candidate, o.NotesHead) {
			o.NotesStatus = "match"
		}
	} else if strings.HasPrefix(strings.ToLower(candidate), strings.ToLower(o.NotesHead)) {
		o.NotesStatus = "head_prefix_match"
	}
}

// CheckReleaseWorkflow preserves the historical contract for legacy plans only.
// The workflow still performs its own check to guard against concurrent writers.
func (g *GitHubConnector) CheckReleaseWorkflow(ctx context.Context, workflow, candidate string, inputs map[string]string) error {
	file := strings.TrimPrefix(workflow, ".github/workflows/")
	if file != "release-tag.yml" {
		return nil
	}
	if !delivery.ValidCommitRevision(candidate) || (inputs["sha"] != "" && !strings.EqualFold(inputs["sha"], candidate)) {
		return fmt.Errorf("release-tag.yml: 태그 대상 SHA와 릴리즈 후보가 일치하지 않습니다")
	}
	tag := strings.TrimSpace(inputs["version"])
	if tag == "" {
		return fmt.Errorf("release-tag.yml: 릴리즈 버전이 필요합니다")
	}
	if !strings.HasPrefix(tag, "v") {
		tag = "v" + tag
	}
	return g.CheckReleaseTag(ctx, tag, candidate)
}

func (g *GitHubConnector) CheckReleaseTag(ctx context.Context, tag, candidate string) error {
	if !delivery.ValidCommitRevision(candidate) {
		return fmt.Errorf("invalid tag candidate")
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	o := g.observeTagRef(ctx, tag, candidate)
	switch o.Status {
	case "missing", "match":
		return nil
	case "mismatch":
		return fmt.Errorf("태그 %s 충돌: 원격 커밋 %s, 후보 %s. 기존 태그를 보존하고 새 버전으로 계획하세요", tag, o.CommitSHA, candidate)
	default:
		return fmt.Errorf("릴리즈 태그 확인 실패 (%s): 원격 조회 권한과 태그를 확인한 후 다시 시도하세요", o.Status)
	}
}

func (g *GitHubConnector) observeTagRef(ctx context.Context, tag, candidate string) port.ReleaseTagObservation {
	o := port.ReleaseTagObservation{Status: "invalid_tag", NotesStatus: "not_checked"}
	if !releaseTagName.MatchString(tag) || strings.Contains(tag, "..") || strings.HasSuffix(tag, ".") || strings.HasSuffix(tag, ".lock") {
		return o
	}
	if env := strings.TrimSpace(g.prof.AuthEnv); env != "" && strings.TrimSpace(os.Getenv(env)) == "" {
		o.Status = "permission_denied"
		return o
	}
	name := url.PathEscape(tag)
	o.Status = g.readTagRef(ctx, name, &o)
	if o.Status == "ok" {
		if !delivery.ValidCommitRevision(candidate) {
			o.Status = "candidate_unknown"
		} else if !strings.EqualFold(o.CommitSHA, candidate) {
			o.Status = "mismatch"
		} else {
			o.Status = "match"
		}
	}
	return o
}

func (g *GitHubConnector) ReadReleaseTagRef(ctx context.Context, tag, candidate string) port.ReleaseTagObservation {
	return g.observeTagRef(ctx, tag, candidate)
}

func (g *GitHubConnector) ReadReleaseTag(ctx context.Context, tag, candidate string) port.ReleaseTagObservation {
	o := g.observeTagRef(ctx, tag, candidate)
	if o.Status == "invalid_tag" || o.Status == "permission_denied" || o.Status == "rate_limited" {
		return o
	}
	name := url.PathEscape(tag)
	var notes struct {
		Tag  string `json:"tag_name"`
		Body string `json:"body"`
	}
	o.NotesStatus = g.readTagJSON(ctx, "/releases/tags/"+name, &notes)
	if o.NotesStatus == "ok" {
		if notes.Tag != tag {
			o.NotesStatus = "unverified"
		} else {
			observeNotes(&o, notes.Body, candidate)
		}
	}
	return o
}

func (g *GitHubConnector) readTagRef(ctx context.Context, name string, o *port.ReleaseTagObservation) string {
	var ref struct {
		Ref    string
		Object gitTagObject
	}
	status := g.readTagJSON(ctx, "/git/ref/tags/"+name, &ref)
	if status == "missing_or_hidden" {
		// GitHub masks private repositories with 404. Confirm Contents read access
		// with the matching-refs endpoint before reporting a missing tag.
		var refs []struct{ Ref string }
		probe := g.readTagJSON(ctx, "/git/matching-refs/tags/"+name, &refs)
		if probe != "ok" {
			return probe
		}
		if refs == nil {
			return "invalid_response"
		}
		for _, r := range refs {
			if r.Ref == "refs/tags/"+name {
				return "inconsistent"
			}
		}
		return "missing"
	}
	if status != "ok" {
		return status
	}
	if ref.Ref != "refs/tags/"+name {
		return "invalid_response"
	}
	obj := ref.Object
	for depth := 0; depth <= 8; depth++ {
		if !delivery.ValidCommitRevision(obj.SHA) || (obj.Type != "commit" && obj.Type != "tag") {
			return "invalid_response"
		}
		if depth == 0 {
			o.ObjectType, o.ObjectSHA = obj.Type, obj.SHA
		}
		if obj.Type == "commit" {
			o.CommitSHA = obj.SHA
			return "ok"
		}
		if depth == 8 {
			break
		}
		var tag struct {
			SHA    string
			Object gitTagObject
		}
		status = g.readTagJSON(ctx, "/git/tags/"+obj.SHA, &tag)
		if status != "ok" {
			return status
		}
		if tag.SHA != obj.SHA {
			return "invalid_response"
		}
		obj = tag.Object
	}
	return "peel_limit"
}
