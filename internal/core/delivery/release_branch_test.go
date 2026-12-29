package delivery

import "testing"

func TestReleaseBranchBinding(t *testing.T) {
	for _, bad := range []string{"rc", "refs/heads/", "nerv/", "rc//", "-bad/", "rc/.x/", "./"} {
		if (&ReleasePolicy{ReleaseBranchPrefix: bad}).Validate() == nil {
			t.Fatal(bad)
		}
	}
	r := Release{ReleaseBranch: "release/v1", BaseBranch: "main", TargetRepoID: "widget"}
	if err := r.CheckBranchBinding("widget"); err != nil {
		t.Fatal(err)
	}
	r.ReleaseBranch = "rc/1.2"
	if r.CheckBranchBinding("widget") == nil {
		t.Fatal("prefix not approved")
	}
	r.BackMergePolicy = &BackMergePolicy{Branch: r.ReleaseBranch, Base: "main"}
	if err := r.CheckBranchBinding("widget"); err != nil {
		t.Fatal(err)
	}
	r.ReleaseBranch = "rc/1.3"
	if r.CheckBranchBinding("widget") == nil {
		t.Fatal("legacy binding widened")
	}
	r.Policy = &ReleasePolicy{ReleaseBranchPrefix: "rc/"}
	if r.CheckBranchBinding("other") == nil {
		t.Fatal("wrong repo")
	}
	r.BaseBranch = r.ReleaseBranch
	if r.CheckBranchBinding("widget") == nil {
		t.Fatal("base overwrite")
	}
}
