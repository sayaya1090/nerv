package web

import "strings"

// WorkloadBucket declares the mutually exclusive swimlane column for a companion workload item.
type WorkloadBucket string

const (
	WorkloadBucketRunning WorkloadBucket = "running"
	WorkloadBucketDone    WorkloadBucket = "done"
	WorkloadBucketQueued  WorkloadBucket = "queued"
)

// Valid reports whether b is a recognized WorkloadBucket enum value.
func (b WorkloadBucket) Valid() bool {
	switch b {
	case WorkloadBucketRunning, WorkloadBucketDone, WorkloadBucketQueued:
		return true
	default:
		return false
	}
}

// Priority enforces strict per-companion mutual exclusion ordering:
// running > done > queued.
func (b WorkloadBucket) Priority() int {
	switch b {
	case WorkloadBucketRunning:
		return 3
	case WorkloadBucketDone:
		return 2
	case WorkloadBucketQueued:
		return 1
	default:
		return 0
	}
}

// WorkloadItemKind distinguishes case items from autonomous routine items in companion workloads.
type WorkloadItemKind string

const (
	WorkloadItemKindCase    WorkloadItemKind = "case"
	WorkloadItemKindRoutine WorkloadItemKind = "routine"
)

// Valid reports whether k is a recognized WorkloadItemKind enum value.
func (k WorkloadItemKind) Valid() bool {
	switch k {
	case WorkloadItemKindCase, WorkloadItemKindRoutine:
		return true
	default:
		return false
	}
}

// WorkloadItemStatus declares the display/runtime status of a workload card.
type WorkloadItemStatus string

const (
	WorkloadItemStatusRunning   WorkloadItemStatus = "running"
	WorkloadItemStatusQueued    WorkloadItemStatus = "queued"
	WorkloadItemStatusPending   WorkloadItemStatus = "pending"
	WorkloadItemStatusOK        WorkloadItemStatus = "ok"
	WorkloadItemStatusError     WorkloadItemStatus = "error"
	WorkloadItemStatusScheduled WorkloadItemStatus = "scheduled"
)

// WorkloadSeatStatus declares the aggregate status of a companion seat row.
type WorkloadSeatStatus string

const (
	WorkloadSeatStatusRunning   WorkloadSeatStatus = "running"
	WorkloadSeatStatusScheduled WorkloadSeatStatus = "scheduled"
	WorkloadSeatStatusIdle      WorkloadSeatStatus = "idle"
)

// Valid reports whether s is a recognized WorkloadSeatStatus enum value.
func (s WorkloadSeatStatus) Valid() bool {
	switch s {
	case WorkloadSeatStatusRunning, WorkloadSeatStatusScheduled, WorkloadSeatStatusIdle:
		return true
	default:
		return false
	}
}

// classifyCaseWorkloadBucket deterministically assigns a case to at most one WorkloadBucket
// for a given companion seat, preventing a case from ever appearing in both done and queued.
// A non-final case must never be classified as done (recent_work) for another seat (e.g. a
// prior assignee before reassignment or a seat that recorded a non-final output on the parent
// case); peer collaboration completions appear via their own finalized CASE-peer-* child case.
func classifyCaseWorkloadBucket(isRunning, isFinal, isArchived, sameAssignedSeat bool) (WorkloadBucket, bool) {
	if isRunning {
		return WorkloadBucketRunning, true
	}
	if isArchived {
		return "", false
	}
	if isFinal {
		return WorkloadBucketDone, true
	}
	if sameAssignedSeat {
		return WorkloadBucketQueued, true
	}
	return "", false
}

func workloadItemKey(kind WorkloadItemKind, id string) string {
	return string(kind) + ":" + strings.TrimSpace(id)
}
