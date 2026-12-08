package nodecatalog

import (
	"testing"

	"github.com/sayaya1090/nerv/internal/core/a2a"
)

func TestHandoffA2AStateMapping(t *testing.T) {
	cases := map[string]a2a.TaskState{
		"pending":   a2a.StateInputRequired,
		"review":    a2a.StateInputRequired,
		"running":   a2a.StateWorking,
		"returned":  a2a.StateCompleted,
		"rejected":  a2a.StateRejected,
		"expired":   a2a.StateFailed,
		"uncertain": a2a.StateFailed,
		"failed":    a2a.StateFailed,
		"other":     a2a.StateUnknown,
	}
	for in, want := range cases {
		if got := HandoffA2AState(in); got != want {
			t.Errorf("HandoffA2AState(%q) = %q, want %q", in, got, want)
		}
	}
}
