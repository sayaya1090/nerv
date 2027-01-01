package app

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/core/delivery"
)

func TestDeployReceipt(t *testing.T) {
	for _, test := range []string{"resume", "missing", "rollback", "dry", "other", "wrong-head", "partial", "custom"} {
		t.Run(test, func(t *testing.T) {
			ctx := t.Context()
			s, c, r, d := restartMilestone(t, "post-release-retro", func(a *verificationAttempt) { a.End = "returned" })
			defer func() {
				close(d.release)
				for deadline := time.Now().Add(4 * time.Second); ; {
					ev, err := s.store.ReadCase(ctx, c.ID, 0)
					if err != nil {
						t.Fatal(err)
					}
					a, err := latestVerificationAttempt(ev)
					if err != nil || time.Now().After(deadline) {
						t.Fatal(a, err)
					}
					if a.End != "" {
						return
					}
					time.Sleep(time.Millisecond * 10)
				}
			}()
			sha := r.Deployment.CandidateSHA
			r.ReleaseBranch = "release/v0.10.95"
			deploy := delivery.TestMilestone{MilestoneID: "post-prod-self-deploy", StageID: r.TestSchedule[0].StageID, Script: "scripts/nerv-self-deploy.sh", Detached: true, Status: delivery.MilestoneRunning,
				Checklist: []delivery.ChecklistItem{{ID: "chk-1", Label: oldDeployBranch}, {ID: "chk-2", Label: deployBuild}, {ID: "chk-3", Label: deployRestart}, {ID: "chk-4", Label: deployConsole}}}
			normalizeDeployLabels(&deploy)
			if deploy.Checklist[0].Label != deployBranch {
				t.Fatal(deploy)
			}
			if test == "missing" {
				deploy.Checklist[0].Label = oldDeployBranch
			}
			if test == "custom" {
				deploy.Checklist[0].Label = "별도 승인"
			}
			soak := delivery.TestMilestone{MilestoneID: "post-prod-soak", StageID: deploy.StageID, Status: delivery.MilestonePassed, VerifiedSHA: sha}
			r.Policy = &delivery.ReleasePolicy{SelfDeployID: deploy.MilestoneID, SoakID: soak.MilestoneID}
			r.TestSchedule = append(r.TestSchedule, deploy, soak)
			retro := &r.TestSchedule[0]
			retro.Status = delivery.MilestoneBlocked
			retro.Checklist[0].Checked = true
			retro.VerificationHold = &delivery.VerificationHold{}
			if err := bindPrerequisites(r, retro, &MilestoneMetaPatch{PrerequisiteIDs: []string{deploy.MilestoneID, soak.MilestoneID}}); err != nil {
				t.Fatal(err)
			}
			retryReleaseEvent(t, s, r)
			rc := ScriptMilestoneReceipt{ReleaseID: r.ReleaseID, MilestoneID: deploy.MilestoneID, Head: sha, CandidateSHA: sha, Status: "passed", BackupDigest: strings.Repeat("f", 64), Deploy: &selfDeploySteps{Branch: r.ReleaseBranch, Fetched: true, Console: true, Restarted: true, Health: true}}
			switch test {
			case "missing":
				rc.Deploy = nil
			case "rollback":
				rc.RolledBack = true
			case "dry":
				rc.DryRun = true
			case "other":
				rc.CandidateSHA = strings.Repeat("b", 40)
			case "wrong-head":
				rc.Head = strings.Repeat("b", 40)
			case "partial":
				rc.Deploy.Console = false
				rc.BackupDigest = ""
			}
			raw, err := json.Marshal(rc)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.MkdirAll(s.scriptReceiptsDir(), 0700); err != nil {
				t.Fatal(err)
			}
			path := s.scriptReceiptPath(rc.ReleaseID, rc.MilestoneID)
			write := func() {
				if err := os.WriteFile(path, raw, 0600); err != nil {
					t.Fatal(err)
				}
			}
			write()
			var got delivery.Release
			var ok bool
			if test == "resume" {
				if err = s.RecoverAgentVerifications(ctx); err != nil {
					t.Fatal(err)
				}
				rels, readErr := s.ListReleases(ctx, c.Zone)
				if readErr != nil {
					t.Fatal(readErr)
				}
				got, ok = rels[r.ReleaseID]
			} else {
				got, ok, err = s.ReconcileScriptReceipt(ctx, rc.ReleaseID, rc.MilestoneID)
			}
			if test == "other" {
				if err == nil || ok {
					t.Fatal("accepted stale receipt")
				}
				return
			}
			if err != nil || !ok {
				t.Fatal(err)
			}
			m := got.TestSchedule[1]
			failed := test == "rollback" || test == "dry" || test == "wrong-head"
			if failed && (m.Status != delivery.MilestoneFailed || m.VerifiedSHA != "") {
				t.Fatal(m)
			}
			if !failed && (m.Status != delivery.MilestonePassed || m.VerifiedSHA != sha) {
				t.Fatal(m)
			}
			for i, it := range m.Checklist {
				want := !failed && test != "missing" && i < 3 && !(test == "partial" && i > 0) && !(test == "custom" && i == 0)
				if it.Checked != want || want && (it.CheckedBy != "release_script" || it.CheckedAt == "") {
					t.Fatal(it)
				}
				if !failed && (len(m.Evidence) <= i+1 || !strings.Contains(m.Evidence[i+1].Value, sha)) {
					t.Fatal(m.Evidence)
				}
			}
			if test == "missing" && (m.Checklist[0].Label != oldDeployBranch ||
				!strings.Contains(m.Evidence[1].Value, "수동 확인 필요 · "+deployBranch) ||
				!strings.Contains(prerequisiteReason(got, got.TestSchedule[0]), deployBranch)) {
				t.Fatal("legacy plan must retain its scope and request release branch verification", m)
			}
			write()
			if _, ok, err = s.ReconcileScriptReceipt(ctx, rc.ReleaseID, rc.MilestoneID); !errors.Is(err, ErrInvalidReleaseState) || ok {
				t.Fatal("replay", ok, err)
			}
			if len(d.requests) != 0 {
				t.Fatal("early resume")
			}
			if test != "resume" {
				return
			}
			for _, status := range []delivery.MilestoneStatus{delivery.MilestoneRunning, delivery.MilestonePassed} {
				caller := WithMCPCallerScope(ctx, MCPCallerScope{CaseID: c.ID, Role: "operator", WorkspaceID: c.WorkspaceID, VerificationTarget: c.VerificationTarget})
				_, _, err := s.UpdateReleaseMilestone(caller, r.ReleaseID, retro.MilestoneID, status, "", "", "agent:"+c.AssignedSeat)
				if !errors.Is(err, ErrInvalidReleaseState) || !strings.Contains(err.Error(), deploy.MilestoneID+"/chk-4") {
					t.Fatal(err)
				}
			}
			m.Checklist[3].Checked = true
			if _, err = s.UpdateReleaseMilestoneChecklist(ctx, r.ReleaseID, m.MilestoneID, m.Checklist, "operator"); err != nil {
				t.Fatal(err)
			}
			select {
			case req := <-d.requests:
				if req.SessionID != c.AssignedSession || req.DisableSandbox {
					t.Fatal("session changed")
				}
			case <-time.After(4 * time.Second):
				t.Fatal("no retro resume")
			}
		})
	}
}
