package app

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/telemetry"
	"github.com/sayaya1090/nerv/internal/port"
)

// Only match an entire provider notice. ClassifyDelegateError also matches
// ordinary prose (e.g. a report mentioning HTTP 401), so never feed it a
// successful report without first checking the envelope.
var providerNotice = regexp.MustCompile(
	`(?i)^(?:⚠️?\s*|error:\s*)?(?:` +
		`(?:individual quota reached|quota (?:exceeded|exhausted)|(?:\d+-hour )?(?:third-party )?usage limit reached)\.?` +
		`(?:\s+please upgrade your subscription to increase your limits\.|\s+switch to gemini models or wait for your limit to reset\.)?` +
		`(?:\s+resets in (?:[0-9hms :]+|…|\.\.\.)\.?)?` +
		`|authentication expired\.?(?:\s+please log back in\.?)?|oauth2: token expired` +
		`|session expired\.?(?:\s+please log in again\.?)?)$`,
)

// Check the execution context before its cleanup cancellation. A disconnected
// console is not a turn failure. Protocol errors (including EOF) always win
// over partial text, verdicts and pending questions.
func (s *Service) caseTurnError(ctx context.Context, runID string, out port.RunOutput, err error) error {
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if out.NeedsUserInput || out.AwaitingRemotePeer || out.Verdict != nil {
		return nil
	}
	text := strings.TrimSpace(out.Text)
	if text == "" {
		text = strings.TrimSpace(s.ActiveRunOutputSnapshot(runID))
	}
	return workResponseError(text)
}

var errWorkQuota = errors.New("quota_exhausted")
var errWorkEmpty = errors.New("에이전트 응답이 비어 있습니다 (empty_response)")

func workResponseError(text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return errWorkEmpty
	}
	if !providerNotice.MatchString(text) {
		return nil
	}
	failure := telemetry.ClassifyDelegateError(text)
	if failure.State == telemetry.StateQuotaExhausted {
		return fmt.Errorf("%w: %s (%s)", errWorkQuota, text, failure.RecoveryHint)
	}
	return fmt.Errorf("%s: %s (%s)", failure.State, text, failure.RecoveryHint)
}
