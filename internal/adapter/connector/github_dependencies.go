package connector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/sayaya1090/nerv/internal/port"
)

func (g *GitHubConnector) FetchIssueDependencies(ctx context.Context, ref string) (port.IssueDependencies, error) {
	var out port.IssueDependencies
	n, err := g.parseRepoIssueNumber(ref)
	if err != nil {
		return out, err
	}
	base := fmt.Sprintf("%s/repos/%s/issues/%d/dependencies/", g.prof.APIBaseURL, g.prof.Repo, n)
	for _, side := range []string{"blocked_by", "blocking"} {
		refs, e := g.dependencyPages(ctx, base+side)
		if e != nil {
			return port.IssueDependencies{}, e
		}
		if side == "blocked_by" {
			out.BlockedBy = refs
		} else {
			out.Blocking = refs
		}
	}
	return out, nil
}

var errIncompleteDependencies = errors.New("incomplete GitHub dependency response")

func (g *GitHubConnector) dependencyPages(ctx context.Context, endpoint string) ([]string, error) {
	var refs []string
	seen := map[string]bool{}
	// Rebuild each URL locally. Never send credentials to a pagination target.
	expectRows := false
	for page := 1; page <= 100; page++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s?per_page=100&page=%d", endpoint, page), nil)
		if err != nil {
			return nil, err
		}
		g.applyHeaders(req)
		res, err := g.doAPI(req)
		if err != nil {
			return nil, err
		}
		raw, err := io.ReadAll(io.LimitReader(res.Body, maxConnectorResponseBytes+1))
		res.Body.Close()
		var rows []struct {
			Number int
			Repo   string `json:"repository_url"`
		}
		if res.StatusCode != 200 || err != nil || len(raw) > maxConnectorResponseBytes || json.Unmarshal(raw, &rows) != nil || rows == nil || len(rows) > 100 || expectRows && len(rows) == 0 {
			return nil, errIncompleteDependencies
		}
		for _, row := range rows {
			_, repo, ok := strings.Cut(row.Repo, "/repos/")
			if !ok || row.Number < 1 || strings.Count(repo, "/") != 1 || strings.ContainsAny(repo, "?# ") || strings.HasPrefix(repo, "/") || strings.HasSuffix(repo, "/") {
				return nil, errIncompleteDependencies
			}
			ref := fmt.Sprintf("github:%s#%d", repo, row.Number)
			if seen[ref] {
				return nil, errIncompleteDependencies
			}
			seen[ref] = true
			refs = append(refs, ref)
		}
		link := strings.Join(res.Header.Values("Link"), ",")
		next := parseSameOriginLinkNext(link, g.prof.APIBaseURL)
		expectRows = next != ""
		if next == "" {
			lower := strings.ToLower(link)
			if strings.Contains(lower, `rel="next"`) || strings.Contains(lower, `rel=next`) || strings.Contains(lower, `rel="last"`) || strings.Contains(lower, `rel=last`) || page == 1 && link != "" {
				return nil, errIncompleteDependencies
			}
			if len(rows) < 100 {
				return refs, nil
			}
			continue
		}
		u, e := url.Parse(next)
		if e != nil || len(rows) == 0 || u.Path != req.URL.Path || u.Query().Get("page") != strconv.Itoa(page+1) {
			return nil, errIncompleteDependencies
		}
	}
	return nil, errIncompleteDependencies
}
