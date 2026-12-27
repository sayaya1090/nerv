package app

import (
	"errors"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestRoutineInquiryFailure(t *testing.T) {
	for _, tc := range []struct {
		name string
		inq  SeatInquiry
		err  error
		code string
	}{
		{"fallback", SeatInquiry{Source: "runtime_unavailable", Answer: "fallback"}, nil, "runtime_unavailable"},
		{"partial with error", SeatInquiry{Source: "delegate_consult", Answer: "partial", Error: "private"}, nil, "runtime_error"},
		{"failed", SeatInquiry{Source: "delegate_consult", Answer: "partial", Status: "failed"}, nil, "runtime_error"},
		{"cancel", SeatInquiry{Source: "cancelled", Answer: "partial"}, nil, "cancelled"},
		{"interrupt", SeatInquiry{Status: "interrupted", Answer: "partial"}, nil, "interrupted"},
		{"blank", SeatInquiry{Source: "delegate_consult", Answer: " \n"}, nil, "empty_response"},
		{"policy", SeatInquiry{}, zone.ErrZoneWriteDownDenied, "zone_denied"},
		{"early", SeatInquiry{}, errors.New("private"), "inquiry_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := routineInquiryFailure(tc.inq, tc.err)
			if err == nil || !strings.Contains(err.Error(), tc.code) || strings.Contains(err.Error(), "private") {
				t.Fatalf("failure %v, want %s", err, tc.code)
			}
		})
	}
}

func TestWorkRoutineInterruptedRestart(t *testing.T) {
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sc := NewService(st, nil).Scheduler()
	rt := &CompanionRoutine{ID: "test", Zone: zone.Open, Enabled: true, LastStatus: RoutineStatusRunning, LastRunID: "RRUN-old", NextRunAt: time.Now().UTC().Format(time.RFC3339)}
	rt.CreatedAt = "2026-01-02T03:04:05Z"
	sc.routines[rt.ID] = rt
	sc.upsertRoutineRunLocked(RoutineRunRecord{RunID: rt.LastRunID, RoutineID: rt.ID, Zone: rt.Zone, Status: RoutineStatusRunning})
	if err := sc.persistRoutinesLocked(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		svc := NewService(st, nil)
		after := svc.Scheduler()
		if ids := after.EvaluateDueRoutines(t.Context(), time.Now().Add(time.Hour)); len(ids) != 0 {
			t.Fatal(ids)
		}
		snap := after.routines[rt.ID]
		if snap.CreatedAt != rt.CreatedAt {
			t.Fatalf("interruption recovery changed creation time to %q", snap.CreatedAt)
		}
		if snap.Enabled || !snap.AutoPaused || snap.LastStatus != RoutineStatusPaused || len(after.routineRuns) != 1 || after.routineRuns[0].Reason != "interrupted" {
			t.Fatal(snap, after.routineRuns)
		}
		snap.Enabled = true
		snap.AutoPaused = false
		if _, err := after.triggerRoutine(t.Context(), rt.ID, RoutineTriggerScheduled, routineClaim{"older", "stale"}); err != nil || snap.LastRunID != rt.LastRunID {
			t.Fatal(err, snap)
		}
	}
}
