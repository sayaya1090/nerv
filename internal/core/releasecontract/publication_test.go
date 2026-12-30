package releasecontract_test

import (
	"encoding/json"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/delivery"
)

func TestPublicationSnapshotCompatibility(t *testing.T) {
	repo, legacy := (*delivery.ReleasePolicy)(nil).PublicationTarget()
	if repo != "sayaya1090/nerv" || legacy.Target != "sayaya1090/nerv-demo" || legacy.PublicationMethod() != "pages" || legacy.Host() != "github.com" {
		t.Fatal(repo, legacy)
	}
	// An explicitly empty snapshot must not acquire historical publication defaults.
	if _, target := (&delivery.ReleasePolicy{}).PublicationTarget(); target != nil {
		t.Fatal(target)
	}
	const wire = `{"repo":"acme/docs","publication":{"target":"acme/pages","branch":"gh-pages","labels":["linux"],"workflow":"publish","publish_step":"publish","commit_format":"deploy {sha}","ssh_host":"github.com"}}`
	var snapshot delivery.ReleasePolicy
	if err := json.Unmarshal([]byte(wire), &snapshot); err != nil {
		t.Fatal(err)
	}
	if err := snapshot.Validate(); err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(snapshot)
	if err != nil || string(got) != wire {
		t.Fatalf("%s %v", got, err)
	}
	snapshot.Publication.Method = "git_push"
	if snapshot.Validate() == nil {
		t.Fatal("publication without verifier accepted")
	}
}
