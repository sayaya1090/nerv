package delivery

import "testing"

func TestDeliveryEnumsValidationAndDefaults(t *testing.T) {
	t.Parallel()

	// MilestoneTrigger
	for _, tr := range []MilestoneTrigger{"", TriggerObserve, TriggerDispatch} {
		if !tr.Valid() {
			t.Fatalf("expected MilestoneTrigger %q to be valid", tr)
		}
	}
	if MilestoneTrigger("manual_push").Valid() {
		t.Fatalf("expected unknown MilestoneTrigger to be invalid")
	}
	if MilestoneTrigger("").Effective() != TriggerObserve || MilestoneTrigger("unknown").Effective() != TriggerObserve {
		t.Fatalf("expected unknown/empty MilestoneTrigger to fall back to observe")
	}
	if TriggerDispatch.Effective() != TriggerDispatch {
		t.Fatalf("expected TriggerDispatch.Effective() == TriggerDispatch")
	}
	if NormalizeMilestoneTrigger("  DISPATCH ") != TriggerDispatch {
		t.Fatalf("NormalizeMilestoneTrigger failed")
	}

	// DeploymentMode
	for _, dm := range []DeploymentMode{"", DeployModeRecord, DeployModeSync} {
		if !dm.Valid() {
			t.Fatalf("expected DeploymentMode %q to be valid", dm)
		}
	}
	if DeploymentMode("canary_push").Valid() {
		t.Fatalf("expected unknown DeploymentMode to be invalid")
	}
	if DeploymentMode("").Effective() != DeployModeRecord || DeploymentMode("unknown").Effective() != DeployModeRecord {
		t.Fatalf("expected unknown/empty DeploymentMode to fall back to record")
	}
	if DeployModeSync.Effective() != DeployModeSync {
		t.Fatalf("expected DeployModeSync.Effective() == DeployModeSync")
	}
	if NormalizeDeploymentMode("  SYNC ") != DeployModeSync {
		t.Fatalf("NormalizeDeploymentMode failed")
	}

	// IssueHandling
	for _, h := range []IssueHandling{
		HandlingDefect, HandlingEnvironment, HandlingEnhancement,
		HandlingQuestion, HandlingOther, HandlingUnclassified,
		HandlingAutoCase, HandlingManual, HandlingIgnore,
	} {
		if !h.Valid() {
			t.Fatalf("expected IssueHandling %q to be valid", h)
		}
	}
	if IssueHandling("").Valid() || IssueHandling("bogus").Valid() {
		t.Fatalf("expected empty/unknown IssueHandling to be invalid")
	}
	if !IssueHandling("").ValidTriageCategory() || !HandlingEnvironment.ValidTriageCategory() {
		t.Fatalf("expected empty and environment to be valid triage categories")
	}
	if IssueHandling("bogus").ValidTriageCategory() {
		t.Fatalf("expected bogus to be invalid triage category")
	}
	if NormalizeIssueHandling("  Auto_Case ") != HandlingAutoCase {
		t.Fatalf("NormalizeIssueHandling failed")
	}
}
