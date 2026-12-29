package app

import (
	"context"
	"os/exec"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type enterprisePRConnector struct{ *fakeReleasePRConnector }

func (enterprisePRConnector) EndpointOrigin() string { return "https://git.example.org:8443" }
func (enterprisePRConnector) RepositoryDefaultBranch(context.Context) (string, error) {
	return "stable/integration", nil
}

func TestCasePRIdentityEnterprise(t *testing.T) {
	const repo = "acme/lib"
	const link = "https://git.example.org:8443/acme/lib/pull/9"
	conn := enterprisePRConnector{&fakeReleasePRConnector{name: "corp", target: repo, allowPush: true}}
	s := NewService(nil, nil).WithRepositoryPorts(gitrepo.Local())
	s.connectors = map[string]port.ExternalConnector{"corp": conn}
	c := &caseflow.Case{Zone: zone.Secure, ExternalPRRefs: []string{"github:acme/lib#9"}}
	check := func(want int) {
		t.Helper()
		got := s.collectCasePullRequests(c)
		if len(got) != want || want == 1 && (got[0].URL != link || got[0].Connector != "corp") {
			t.Fatalf("unexpected PRs %+v", got)
		}
	}
	check(1)
	c.PullRequests = []caseflow.CasePullRequest{{Repo: repo, Connector: "corp", Number: 9, URL: "https://unrelated.example/acme/lib/pull/9"}}
	check(1)
	c.PullRequests = nil
	c.ExternalPRURLs = map[string]string{"github:acme/lib#9": link + "0"}
	check(0)
	c.ExternalPRRefs = nil
	for _, raw := range []string{"https://github.com/acme/lib/pull/9", "https://git.example.org:8443@evil.example/acme/lib/pull/9", link + "/files", link + "%2f", "https://git.example.org/acme/lib/pull/9", "https://evil.example/?url=" + link} {
		c.ExternalPRURLs = map[string]string{"legacy": raw}
		check(0)
	}
	c.ExternalPRURLs = map[string]string{"legacy": link + "?tab=details"}
	check(1)
	s.WithProjects(map[string]delivery.Project{"lib": {RepoID: "lib", CIConnector: "corp"}})
	if got := s.ResolveDefaultBranchForRepo("lib"); got != "stable/integration" {
		t.Fatalf("provider branch %q", got)
	}
	s.WithProjects(map[string]delivery.Project{"lib": {RepoID: "lib", CIConnector: "corp", DefaultBranch: "deploy"}})
	if got := s.ResolveDefaultBranchForRepo("lib"); got != "deploy" {
		t.Fatalf("configured branch %q", got)
	}
	s.connectors["public"] = &fakeReleasePRConnector{name: "public", target: repo}
	check(1)
	c.ExternalPRURLs = nil
	c.ExternalPRRefs = []string{"github:acme/lib#9"}
	check(0)
}

func TestCaseBranchRemoteMetadata(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v", out, err)
		}
	}
	git("init", "-b", "main")
	git("-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-m", "test")
	git("remote", "add", "upstream", "https://git.example.org/acme/lib")
	s := NewService(nil, nil).WithRepositoryPorts(gitrepo.Local())
	s.repos = map[string]string{"lib": root}
	if got := s.ResolveDefaultBranchForRepo("lib"); got != "" {
		t.Fatalf("guessed %s", got)
	}
	git("update-ref", "refs/remotes/upstream/stable", "HEAD")
	git("symbolic-ref", "refs/remotes/upstream/HEAD", "refs/remotes/upstream/stable")
	if got := s.ResolveDefaultBranchForRepo("lib"); got != "stable" {
		t.Fatalf("remote HEAD %q", got)
	}
	git("update-ref", "refs/remotes/origin/main", "HEAD")
	git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	if got := s.ResolveDefaultBranchForRepo("lib"); got != "" {
		t.Fatalf("ambiguous %q", got)
	}
}

func TestConflictIdentityRejectsAmbiguity(t *testing.T) {
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(store, nil)
	s.cells = &fakeConflictSyncCellProvider{fakePRCellProvider: fakePRCellProvider{slug: "acme/lib"}}
	conn := &fakeReleasePRConnector{name: "corp", target: "acme/lib", allowPush: true, prs: map[int]port.GitHubPRDetail{}}
	s.connectors = map[string]port.ExternalConnector{"corp": conn}
	pr := caseflow.CasePullRequest{Connector: "corp", Repo: "acme/lib", Number: 1, HeadBranch: "nerv/case-a", BaseBranch: "stable"}
	c := &caseflow.Case{ID: "CASE-A", Zone: zone.Secure, TargetBranch: "stable", PullRequests: []caseflow.CasePullRequest{pr}}
	live := port.GitHubPRDetail{Number: 1, State: "open", HeadRepo: pr.Repo, HeadRef: pr.HeadBranch, BaseRef: pr.BaseBranch}
	check := func(want bool) {
		t.Helper()
		_, err := s.confirmConflictPR(t.Context(), c, "lib")
		if (err == nil) != want {
			t.Fatalf("want allowed=%v got %v", want, err)
		}
	}
	conn.prs[1] = live
	check(true)
	for _, change := range []func(*port.GitHubPRDetail){
		func(d *port.GitHubPRDetail) { d.HeadRepo = "fork/lib" },
		func(d *port.GitHubPRDetail) { d.HeadRef = "" },
		func(d *port.GitHubPRDetail) { d.HeadRef = "nerv/case-b" },
		func(d *port.GitHubPRDetail) { d.State = "unknown" },
		func(d *port.GitHubPRDetail) { d.BaseRef = "main" },
		func(d *port.GitHubPRDetail) { d.Number = 2 },
	} {
		d := live
		change(&d)
		conn.prs[1] = d
		check(false)
	}
	conn.prs[1] = live
	c.TargetBranch = "main"
	check(false)
	c.TargetBranch = "stable"
	pr.Number = 2
	live.Number = 2
	conn.prs[2] = live
	c.PullRequests = append(c.PullRequests, pr)
	check(false)
}

func TestPeerEvidenceLanguageIndependent(t *testing.T) {
	for result, want := range map[string]bool{
		"OK": false,
		`{"evidence":[{"command":"cargo test","exit_code":1}]}`: true,
		`{"evidence":[{"command":"","output":"PASS"}]}`:         false,
		"### Pruebas\n--- PASS: TestOne (0.03s)":                true,
		"### 検証\n{\"command\":\"cargo test\",\"exit_code\":0}":  true,
		`{"command":"prueba","output":"3 correctas"}`:           true,
		`{"command":" ","output":" "}`:                          false,
		"### Evidence\nなし":                                      false, "### 검증 증빙\n해당 없음": false,
	} {
		if got := hasPeerEvidenceSection(result); got != want {
			t.Errorf("%q = %v", result, got)
		}
	}
}
