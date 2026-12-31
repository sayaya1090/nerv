package web

import "testing"

func TestWorkloadEnumsAndBucketPriority(t *testing.T) {
	t.Parallel()
	for _, b := range []WorkloadBucket{WorkloadBucketRunning, WorkloadBucketDone, WorkloadBucketQueued} {
		if !b.Valid() {
			t.Errorf("expected %q to be valid WorkloadBucket", b)
		}
	}
	if WorkloadBucket("").Valid() || WorkloadBucket("other").Valid() {
		t.Errorf("expected invalid WorkloadBucket to return false")
	}
	if !(WorkloadBucketRunning.Priority() > WorkloadBucketDone.Priority() && WorkloadBucketDone.Priority() > WorkloadBucketQueued.Priority() && WorkloadBucketQueued.Priority() > WorkloadBucket("unknown").Priority()) {
		t.Fatalf("bucket priority invariant violated: running=%d done=%d queued=%d unknown=%d",
			WorkloadBucketRunning.Priority(), WorkloadBucketDone.Priority(), WorkloadBucketQueued.Priority(), WorkloadBucket("unknown").Priority())
	}

	if !WorkloadItemKindCase.Valid() || !WorkloadItemKindRoutine.Valid() || WorkloadItemKind("other").Valid() {
		t.Errorf("WorkloadItemKind validation mismatch")
	}
	if !WorkloadSeatStatusRunning.Valid() || !WorkloadSeatStatusScheduled.Valid() || !WorkloadSeatStatusIdle.Valid() || WorkloadSeatStatus("other").Valid() {
		t.Errorf("WorkloadSeatStatus validation mismatch")
	}
}

func TestClassifyCaseWorkloadBucket(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name             string
		isRunning        bool
		isFinal          bool
		isArchived       bool
		sameAssignedSeat bool
		wantBucket       WorkloadBucket
		wantOK           bool
	}{
		{"running wins over final", true, true, false, true, WorkloadBucketRunning, true},
		{"archived excluded when not running", false, true, true, true, "", false},
		{"final case goes to done even if assigned to seat", false, true, false, true, WorkloadBucketDone, true},
		{"non-final assigned to same seat goes to queued", false, false, false, true, WorkloadBucketQueued, true},
		{"non-final output from another seat goes to done", false, false, false, false, WorkloadBucketDone, true},
	}
	for _, tc := range cases {
		got, ok := classifyCaseWorkloadBucket(tc.isRunning, tc.isFinal, tc.isArchived, tc.sameAssignedSeat)
		if got != tc.wantBucket || ok != tc.wantOK {
			t.Errorf("%s: classifyCaseWorkloadBucket = (%q, %v), want (%q, %v)", tc.name, got, ok, tc.wantBucket, tc.wantOK)
		}
	}
}
