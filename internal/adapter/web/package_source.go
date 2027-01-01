package web

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/sayaya1090/nerv/internal/port"
)

// The stock adapter exposes reads only. Providing a write adapter requires
// an explicit, live host decision authority independent of the package.
type sourceReader struct {
	server                                  *Server
	workspace, repo, name, target, workflow string
}

// Check the local origin outside the graph lock. Dispatch checks it again.
func (s *Server) SourceReader(ctx context.Context, ws, repo, name, target, workflow string) ServiceConnector {
	if _, ok := s.svc.PluginSource(ws, repo, name, target); !ok || !s.svc.PermitPluginRead(ctx, ws, repo, target) {
		return nil
	}
	return sourceReader{s, ws, repo, name, target, workflow}
}
func (a sourceReader) AllowsPublicPush() bool { return false }
func (a sourceReader) supports(c port.ExternalConnector, op string) bool {
	_, pr := c.(port.GitHubOperations)
	_, ci := c.(port.CIStatusProvider)
	switch op {
	case "repository.read", "issue.read":
		return true
	case "pr.read":
		return pr
	case "ci.read":
		return pr && ci && a.workflow != ""
	}
	return false
}
func (a sourceReader) Supports(name string, major int, op string) bool {
	c, ok := a.server.svc.PluginSource(a.workspace, a.repo, a.name, a.target)
	return name == "SourceControl" && major == 1 && ok && a.supports(c, op)
}
func (a sourceReader) Authorize(ctx context.Context, in ServiceCall) (string, bool) {
	return "", in.Workspace == a.workspace && in.Repository == a.repo && a.Supports(in.Interface, in.Major, in.Operation) && a.server.svc.PermitPluginRead(ctx, a.workspace, a.repo, a.target)
}
func (a sourceReader) Execute(ctx context.Context, in ServiceCall) (ServiceResult, error) {
	unavailable := errors.New("source unavailable")
	if _, ok := a.Authorize(ctx, in); !ok {
		return ServiceResult{}, unavailable
	}
	c, ok := a.server.svc.PluginSource(a.workspace, a.repo, a.name, a.target)
	if !ok || !a.supports(c, in.Operation) {
		return ServiceResult{}, unavailable
	}
	switch in.Operation {
	case "repository.read":
		return ServiceResult{State: "available"}, nil
	case "issue.read":
		items, _, err := c.FetchOpenItems(ctx)
		if err == nil {
			for _, item := range items {
				if item.ExternalRef == c.Provider()+":"+a.target+"#"+strconv.Itoa(in.Number) && item.State == "open" {
					return ServiceResult{in.Number, "open"}, nil
				}
			}
		}
	case "pr.read", "ci.read":
		pr, err := c.(port.GitHubOperations).GetPullRequestDetail(ctx, in.Number)
		if err != nil || pr.Number != in.Number {
			return ServiceResult{}, unavailable
		}
		if in.Operation == "pr.read" {
			if pr.Merged {
				pr.State = "merged"
			}
			if pr.State == "opened" {
				pr.State = "open"
			}
			return ServiceResult{in.Number, pr.State}, nil
		}
		if len(pr.HeadSHA) == 40 {
			checks, err := c.(port.CIStatusProvider).FetchCommitCIStatus(ctx, pr.HeadSHA, []string{a.workflow})
			if err == nil && len(checks) == 1 && checks[0].CommitSHA == pr.HeadSHA && strings.EqualFold(checks[0].Repo, a.target) && checks[0].Workflow == a.workflow {
				return ServiceResult{in.Number, string(checks[0].Status)}, nil
			}
		}
	}
	return ServiceResult{}, unavailable
}
