package app

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type scmContractConnector struct {
	*fakeGitHubOpsConnector
	provider string
	update   port.GitHubIssueUpdateRequest
	teams    []string
}

func (c *scmContractConnector) Provider() string { return c.provider }
func (c *scmContractConnector) UpdateIssue(_ context.Context, number int, req port.GitHubIssueUpdateRequest) (port.GitHubIssueResult, error) {
	c.update = req
	return port.GitHubIssueResult{Number: number}, nil
}
func (c *scmContractConnector) RequestPRReviewers(_ context.Context, _ int, _, teams []string) error {
	c.teams = teams
	return nil
}

func TestSystemMCPRegistrySCMContracts(t *testing.T) {
	for _, tc := range []struct {
		provider, key, ref, summary string
		github                      bool
	}{
		{"github", "pr", "#7", "GitHub PR #7 리뷰어 요청", true},
		{"gitlab", "mr", "!7", "GitLab MR !7 리뷰어 요청", false},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			c := &scmContractConnector{fakeGitHubOpsConnector: &fakeGitHubOpsConnector{name: "scm", target: "org/repo", z: zone.Secure, allowPush: true}, provider: tc.provider}
			svc := &Service{connectorState: connectorState{connectors: map[string]port.ExternalConnector{"scm": c}}}
			var changes mcpChangeCollector
			ctx := withMCPChangeCollector(t.Context(), &changes)
			call := func(tool, args string) (map[string]any, error) {
				t.Helper()
				result, handled, err := svc.handleSystemMCP(ctx, archetype.Seat{Zone: zone.Secure}, "nerv_"+tc.provider+"_"+tool, json.RawMessage(args))
				if !handled {
					t.Fatalf("unregistered tool %s", tool)
				}
				if err != nil {
					return nil, err
				}
				return result.(map[string]any), nil
			}
			if _, err := call("issue_update", `{"number":7,"labels":[],"assignees":null,"state_reason":"completed"}`); err != nil {
				t.Fatal(err)
			}
			if !c.update.HasLabels || !c.update.HasAssign || (c.update.StateReason != nil) != tc.github {
				t.Fatalf("update = %+v", c.update)
			}
			if _, err := call("issue_update", `{"number":7}`); err != nil || c.update.HasLabels || c.update.HasAssign {
				t.Fatalf("omitted fields: %+v, %v", c.update, err)
			}
			for _, tool := range []string{tc.key + "_inspect", tc.key + "_review"} {
				result, err := call(tool, `{"action":"update","number":7}`)
				if err != nil || result[tc.key] == nil || result["pr"] != nil && result["mr"] != nil {
					t.Fatalf("%s: %+v, %v", tool, result, err)
				}
			}
			review, err := call(tc.key+"_review", `{"number":7,"action":"request_reviewers","team_reviewers":["dev"]}`)
			if err != nil {
				t.Fatal(err)
			}
			_, hasTeams := review["team_reviewers"]
			if hasTeams != tc.github || tc.github && !slices.Equal(c.teams, []string{"dev"}) || !tc.github && c.teams != nil {
				t.Fatalf("teams=%v response=%v", c.teams, review)
			}
			if got := changes.snapshot(); got == nil || got.Target != "org/repo"+tc.ref || got.Summary != tc.summary || got.Path != "/cases" {
				t.Fatalf("change: %+v", got)
			}
			for tool, args := range map[string]string{"issue_update": `{"number":7,"state_reason":42}`, tc.key + "_review": `{"number":7,"team_reviewers":42}`} {
				if _, err := call(tool, args); (err != nil) != tc.github {
					t.Fatalf("%s: unexpected validation: %v", tool, err)
				}
			}
			for _, action := range []string{"pin", "unpin"} {
				_, err := call("issue_update", `{"number":7,"action":"`+action+`"}`)
				if tc.github {
					if err != nil || c.pinned == nil || *c.pinned != (action == "pin") {
						t.Fatalf("%s: %v", action, err)
					}
				} else if err == nil || !strings.Contains(err.Error(), "unsupported action") || c.pinned != nil {
					t.Fatalf("GitLab %s: %v", action, err)
				}
			}
		})
	}
}
