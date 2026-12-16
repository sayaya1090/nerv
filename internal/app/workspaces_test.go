package app

import (
	"testing"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
)

func TestWorkspaceIssueResolution(t *testing.T) {
	t.Parallel()
	svc := &Service{}
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"commerce": {
			ID:           "commerce",
			Name:         "커머스팀",
			Repositories: []string{"payments-api", "orders-web"},
			Seats:        []string{"payments-dev"},
		},
		"platform": {
			ID:           "platform",
			Name:         "플랫폼팀",
			Repositories: []string{"nerv", "shared-lib"},
			Seats:        []string{"magi"},
		},
	})

	wsCommerce, _ := svc.Workspace("commerce")
	wsPlatform, _ := svc.Workspace("platform")

	bySourceRepo := delivery.Issue{IssueID: "ISS-1", SourceRepo: "acme/payments-api"}
	if !svc.IssueBelongsToWorkspace(bySourceRepo, wsCommerce) {
		t.Fatalf("expected source_repo suffix match for commerce workspace")
	}
	if svc.IssueBelongsToWorkspace(bySourceRepo, wsPlatform) {
		t.Fatalf("did not expect payments-api issue to belong to platform workspace")
	}
	if got := svc.ResolveIssueWorkspaceID(bySourceRepo); got != "commerce" {
		t.Fatalf("expected unique workspace commerce, got %q", got)
	}

	byTargetTag := delivery.Issue{IssueID: "ISS-2", Tags: delivery.IssueTags{TargetRepos: []string{"nerv"}}}
	if got := svc.ResolveIssueWorkspaceID(byTargetTag); got != "platform" {
		t.Fatalf("expected target_repos match platform, got %q", got)
	}

	bySeat := delivery.Issue{IssueID: "ISS-3", OwnerSeat: "payments-dev"}
	if got := svc.ResolveIssueWorkspaceID(bySeat); got != "commerce" {
		t.Fatalf("expected owner_seat match commerce, got %q", got)
	}

	ambiguous := delivery.Issue{IssueID: "ISS-4", SourceRepo: "acme/payments-api", OwnerSeat: "magi"}
	if got := svc.ResolveIssueWorkspaceID(ambiguous); got != "" {
		t.Fatalf("expected ambiguous issue to return empty workspace id, got %q", got)
	}
}
