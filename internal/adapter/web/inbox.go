package web

import (
	"context"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// A durable approval can precede a failed Hub write. Keep its original card
// available for retry with the same approved option until publication succeeds.
func (s *Server) reviewInbox(ctx context.Context) ([]caseflow.DecisionItem, error) {
	rows, inbox, err := s.svc.OrderedInbox(ctx)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(inbox, func(d caseflow.DecisionItem) bool { return d.Kind == caseflow.KindReleaseFailureTriage }) {
		if rels, rErr := s.svc.ListReleases(ctx, zone.Secure); rErr == nil {
			filtered := make([]caseflow.DecisionItem, 0, len(inbox))
			for _, card := range inbox {
				if card.Kind == caseflow.KindReleaseFailureTriage {
					relID, _, _ := app.ParseReleaseFailureTriageRef(card.RefID)
					var cachedCI *delivery.ReleaseCIReport
					if relID != "" {
						cachedCI = s.cachedReleaseExternalCIReport(relID)
					}
					if s.svc.IsReleaseFailureTriageStale(card, rels, cachedCI) {
						continue
					}
				}
				filtered = append(filtered, card)
			}
			inbox = filtered
		}
	}
	type publication struct{ caseID, declassID, digest string }
	var published map[publication]bool
	var retries []caseflow.DecisionItem
	for _, row := range rows {
		for _, card := range row.Case.Decisions {
			if x := row.Case.Split; card.Kind == caseflow.KindCaseSplit && card.Resolved && card.SelectedOption == "approve_split" && x != nil && x.DecisionID == card.DecisionID && x.SyncPending != "" {
				card.Split = s.svc.SplitProgress(ctx, row.Case)
				card.Options = []caseflow.DecisionOption{{OptionID: "approve_split", Label: "승인된 분할 연결 재시도"}}
				card.SystemActions = nil
				retries = append(retries, card)
				continue
			}
			if !card.Resolved || card.Declassify == nil || !slices.Contains(card.ApproveOptions, card.SelectedOption) {
				continue
			}
			if s.svc.Artifacts() == nil {
				continue
			}
			if published == nil {
				artifacts, err := s.svc.Artifacts().ListVisible(ctx, zone.Open)
				if err != nil {
					return nil, err
				}
				published = make(map[publication]bool)
				for _, artifact := range artifacts {
					published[publication{artifact.SourceCaseID, artifact.DeclassifiedFromDeclass, artifact.SHA256}] = true
				}
			}
			declassID := card.Declassify.DeclassID
			if declassID == "" {
				declassID = card.RefID
			}
			if published[publication{card.CaseID, declassID, card.Declassify.PublicPayloadSHA256}] {
				continue
			}
			card.Options = []caseflow.DecisionOption{{OptionID: card.SelectedOption, Label: "승인된 산출물 개방 구역에 게시 재시도"}}
			card.SystemActions = nil
			retries = append(retries, card)
		}
	}
	if propRetries, pErr := s.svc.IncompleteCaseProposalRetries(ctx); pErr == nil {
		retries = append(retries, propRetries...)
	}
	slices.SortFunc(retries, func(a, b caseflow.DecisionItem) int {
		if a.CaseID != b.CaseID {
			return strings.Compare(a.CaseID, b.CaseID)
		}
		return strings.Compare(a.DecisionID, b.DecisionID)
	})
	return append(inbox, retries...), nil
}
