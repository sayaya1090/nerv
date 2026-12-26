package app

import (
	"errors"
	"strings"
	"testing"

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
