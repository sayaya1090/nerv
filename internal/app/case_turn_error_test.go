package app

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/work"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

const quotaNotice = "⚠ Individual quota reached. Please upgrade your subscription to increase your limits. Resets in 3h16m8s."

type stoppedCaseDelegate struct {
	reportOnlyDelegate
	text         string
	err          error
	liveOnly     bool
	edit         bool
	beforeReturn func() error
}

func (d *stoppedCaseDelegate) Execute(ctx context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	if d.beforeReturn != nil {
		if err := d.beforeReturn(); err != nil {
			return port.RunOutput{}, err
		}
	}
	if d.edit {
		if err := os.WriteFile(filepath.Join(req.CellPath, "partial.txt"), []byte("pending"), 0600); err != nil {
			return port.RunOutput{}, err
		}
	}
	if d.liveOnly {
		req.OnOutput(d.text)
		return port.RunOutput{}, d.err
	}
	return port.RunOutput{Text: d.text}, d.err
}

func TestCaseTurnFailureAndRetry(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		err        error
		live, edit bool
	}{
		{"empty", "", nil, false, false},
		{"quota", quotaNotice, nil, false, false},
		{"assigned step", quotaNotice, nil, false, false},
		{"live quota", "⚠ 5-hour third-party usage limit reached. Switch to Gemini models or wait for your limit to reset. Resets in 4h59m58s.", nil, true, false},
		{"auth", "⚠ Authentication expired. Please log back in.", nil, false, false},
		{"disconnected", "partial output", io.ErrUnexpectedEOF, false, true},
		{"cancelled", "partial output", context.Canceled, false, false},
		{"deadline", "partial output", context.DeadlineExceeded, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			del := &stoppedCaseDelegate{text: tc.text, err: tc.err, liveOnly: tc.live, edit: tc.edit}
			svc, _ := setupCheckpointTestEnv(t, del, nil)
			const id = "CASE-896"
			if _, err := svc.OpenCase(ctx, id, "검토 결과 보고", zone.Secure, 30, 1); err != nil {
				t.Fatal(err)
			}
			if tc.name == "assigned step" {
				del.beforeReturn = func() error {
					steps := svc.ListCaseSteps(id, zone.Secure, zone.Secure)
					steps[0].Status = "done"
					_, err := svc.SaveCaseSteps(id, zone.Secure, steps)
					return err
				}
				if _, err := svc.SaveCaseSteps(id, zone.Secure, []CaseStep{{StepID: "review", Title: "검토", AssignedSeat: "magi", Completion: "report", Status: "pending"}}); err != nil {
					t.Fatal(err)
				}
			}
			issue := delivery.Issue{IssueID: "ISS-896", Title: "review", Kind: "bug", Severity: delivery.SeverityMedium, Status: delivery.IssueInCase, Zone: zone.Secure, ActiveCaseID: id}
			if err := svc.UpdateIssue(ctx, issue); err != nil {
				t.Fatal(err)
			}
			req := AutonomousSolveRequest{CaseID: id, SeatID: "magi", SessionID: "sess-896", TargetBranch: "main"}
			if result, err := svc.SolveCaseAutonomously(ctx, req); err == nil || result.ResultingHillState != caseflow.BlockedOnDecision {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			c, err := svc.LoadCase(ctx, id)
			if err != nil || c.State != caseflow.BlockedOnDecision {
				t.Fatalf("case=%+v err=%v", c, err)
			}
			issues, err := svc.ListIssues(ctx, zone.Secure)
			if err != nil || issues[issue.IssueID].Status != delivery.IssueInCase {
				t.Fatalf("premature sync: %+v %v", issues, err)
			}
			outputs, err := svc.ListCaseAgentOutputs(ctx, id, zone.Secure)
			if err != nil || len(outputs) != 1 || !outputs[0].Status.IsFailure() || outputs[0].RuntimeError == "" || !strings.Contains(outputs[0].Excerpt, tc.text) {
				t.Fatalf("outputs=%+v err=%v", outputs, err)
			}
			if tc.edit {
				cp, _, err := svc.pendingCaseCheckpoint(ctx, id)
				if err != nil || cp.Head == "" {
					t.Fatalf("missing checkpoint: %+v %v", cp, err)
				}
			}
			var retry string
			for _, d := range c.Decisions {
				if !d.Resolved && hasDecisionOption(d, "retry_autonomous") {
					retry = d.DecisionID
				}
			}
			if retry == "" {
				t.Fatal("no retry decision")
			}
			viewer := WithMCPCallerScope(ctx, MCPCallerScope{Role: zone.RoleViewer})
			if _, err := svc.SolveCaseAutonomously(viewer, req); !errors.Is(err, zone.ErrZoneReadDenied) {
				t.Fatal(err)
			}
			replay, err := svc.LoadCase(ctx, id)
			if err != nil || replay.Decisions[retry].Resolved {
				t.Fatal("unauthorized solve consumed decision")
			}
			if err := svc.ResolveDecision(ctx, id, retry, "retry_autonomous"); err != nil {
				t.Fatal(err)
			}
			del.text = "검토 완료. 다음은 재현한 경고입니다.\n" + quotaNotice
			del.beforeReturn = nil
			del.err, del.edit, del.liveOnly = nil, false, false
			result, err := svc.SolveCaseAutonomously(ctx, req)
			if err != nil || result.ResultingHillState != caseflow.Verified {
				t.Fatalf("retry=%+v err=%v", result, err)
			}
			history, err := svc.ListCaseAgentOutputs(ctx, id, zone.Secure)
			if err != nil || len(history) != 2 || history[1].Attempt != work.Retry || history[1].PreviousRunID != outputs[0].RunID {
				t.Fatalf("resolved retry history=%+v err=%v", history, err)
			}
			issues, err = svc.ListIssues(ctx, zone.Secure)
			if err != nil || issues[issue.IssueID].Status != delivery.IssueVerified {
				t.Fatalf("retry sync: %+v %v", issues, err)
			}
		})
	}
}

func TestCaseTurnErrorUsesExecutionSignals(t *testing.T) {
	svc := new(Service)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := svc.caseTurnError(ctx, "", port.RunOutput{Text: "partial"}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	if err := svc.caseTurnError(t.Context(), "", port.RunOutput{Text: quotaNotice}, io.ErrUnexpectedEOF); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("transport error lost: %v", err)
	}
	for _, text := range []string{"콘솔 연결 해제 후 실행 완료", "> " + quotaNotice, quotaNotice + "\n위 경고는 테스트 예시입니다.", "HTTP 401 and quota exceeded handling tested"} {
		if err := svc.caseTurnError(t.Context(), "", port.RunOutput{Text: text}, nil); err != nil {
			t.Errorf("false positive: %v", err)
		}
	}
}
