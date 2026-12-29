package app

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/port"
)

func githubWebOrigin(conn port.ExternalConnector) string {
	if ep, ok := conn.(interface{ EndpointOrigin() string }); ok {
		u, err := url.Parse(ep.EndpointOrigin())
		if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
			return ""
		}
		if strings.EqualFold(u.Host, "api.github.com") {
			return "https://github.com"
		}
		return u.Scheme + "://" + strings.ToLower(u.Host)
	}
	return "https://github.com"
}

func (s *Service) caseConnectorAllowed(c *caseflow.Case, conn port.ExternalConnector) bool {
	if c.Zone != "" && conn.Zone() != c.Zone {
		return false
	}
	if c.WorkspaceID == "" {
		return true
	}
	ws, ok := s.Workspace(c.WorkspaceID)
	if !ok {
		return false
	}
	for _, entry := range s.WorkspaceConnectors(ws, c.Zone) {
		if entry.Name == conn.Name() {
			return true
		}
	}
	return false
}

// Resolve the host before accepting a legacy URL. A bare ref needs a unique connector.
func (s *Service) githubCasePR(c *caseflow.Case, repo string, num int, raw string) (caseflow.CasePullRequest, bool) {
	var zero caseflow.CasePullRequest
	origin := ""
	if raw != "" {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || u.User != nil || u.Host == "" || u.RawPath != "" {
			return zero, false
		}
		m := githubPRPathRe.FindStringSubmatch(u.Path)
		if m == nil {
			return zero, false
		}
		n, err := strconv.Atoi(m[2])
		if err != nil || repo != "" && (!strings.EqualFold(repo, m[1]) || num != n) {
			return zero, false
		}
		repo, num = m[1], n
		origin = u.Scheme + "://" + strings.ToLower(u.Host)
	}
	if num <= 0 || repo == "" {
		return zero, false
	}
	for _, part := range strings.Split(repo, "/") {
		if part == "." || part == ".." {
			return zero, false
		}
	}
	snap := s.connectorsSnapshot()
	var name, web string
	for _, conn := range snap {
		if conn.Provider() != "github" || !strings.EqualFold(conn.Target(), repo) || !s.caseConnectorAllowed(c, conn) {
			continue
		}
		host := githubWebOrigin(conn)
		if host == "" || origin != "" && host != origin {
			continue
		}
		if name != "" {
			return zero, false
		}
		name, web = conn.Name(), host
	}
	if name == "" {
		if len(snap) != 0 || origin != "" && origin != "https://github.com" {
			return zero, false
		}
		web = "https://github.com"
	}
	return caseflow.CasePullRequest{Repo: repo, Number: num, Connector: name, URL: fmt.Sprintf("%s/%s/pull/%d", web, repo, num)}, true
}
