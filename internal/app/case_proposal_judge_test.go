package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type proposalJudge struct {
	calls int
	err   error
}

func (j *proposalJudge) Judge(context.Context, string, any) (port.Judgment, error) {
	j.calls++
	return port.Judgment{IDs: []string{"CASE-OTHER"}, Reason: "matched"}, j.err
}

func TestCaseProposalJudgeReview(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		reason string
	}{
		{"normal", nil, "matched"},
		{"missing", errors.New("codex exited with error: exit status 1 (Error: No such file or directory (os error 2)) /private/hidden"), "경로"},
		{"denied", errors.New("permission denied /private/hidden"), "권한"},
		{"session", errors.New("cannot open session workspace for seat hidden"), "세션"},
		{"zone", zone.ErrZoneReadDenied, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			st, err := jsonl.New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			svc := NewService(st, declass.New())
			if _, err := svc.OpenCase(ctx, "CASE-OTHER", "existing", zone.Secure, 45, 2); err != nil {
				t.Fatal(err)
			}
			if _, err := svc.IngestExternalItems(ctx, "local", zone.Secure, []port.ExternalIssueEnvelope{{ExternalRef: "github:example/repo#123", Title: "sample", State: "open", Kind: "bug", Severity: "medium"}}, nil); err != nil {
				t.Fatal(err)
			}
			issues, err := svc.ListIssues(ctx, zone.Secure)
			if err != nil || len(issues) != 1 {
				t.Fatalf("%v %v", issues, err)
			}
			var ids []string
			for id := range issues {
				ids = append(ids, id)
			}
			j := &proposalJudge{err: tc.err}
			svc.WithJudges(map[zone.Zone]port.JudgmentProvider{zone.Secure: j})
			c, d, err := svc.ProposeCaseForIssues(ctx, ids)
			if tc.err == zone.ErrZoneReadDenied {
				if !errors.Is(err, tc.err) || c != nil || d != nil {
					t.Fatalf("zone denial did not block proposal: %v %v", c, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if c.State != caseflow.Triage || d.Resolved || c.Zone != zone.Secure {
				t.Fatal(c)
			}
			again, replay, err := svc.ProposeCaseForIssues(ctx, ids)
			if err != nil || again.ID != c.ID || replay.DecisionID != d.DecisionID || j.calls != 1 {
				t.Fatalf("retry: %v %v calls=%d", again, err, j.calls)
			}
			evidence := strings.Join(replay.TriedAndEvidence, " ")
			if !strings.Contains(evidence, tc.reason) || strings.Contains(evidence, "hidden") {
				t.Fatal(evidence)
			}
			merge := false
			for _, opt := range replay.Options {
				if strings.HasPrefix(opt.OptionID, "merge_case:") {
					merge = true
				}
			}
			if merge != (tc.err == nil) {
				t.Fatal(replay.Options)
			}
			if tc.err != nil && (!strings.Contains(replay.Headline, "중복 미확인") || replay.Recommendation == "admit_case") {
				t.Fatal(replay)
			}
		})
	}
}
