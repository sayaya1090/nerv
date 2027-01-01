package app

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/port"
)

type staleVerificationPeer struct {
	peer  PeerWork
	child *caseflow.Case
	seq   int64
}

// Outputs are evidence of activity, never a reply. Do not copy free-form
// reports or errors into the recovery notice or logs.
func (s *Service) verificationPeerOutput(child *caseflow.Case, p PeerWork) (string, error) {
	var entries []CaseAgentOutputEntry
	if s.stateRoot == "" {
		entries = s.readCaseOutputEntries(child.Zone, child.ID)
	} else {
		s.inquiryMu.Lock()
		var err error
		entries, err = readCaseOutputTail(s.caseOutputFilePath(child.Zone, child.ID), maxCaseOutputTailReadBytes)
		s.inquiryMu.Unlock()
		if err != nil {
			return "", err
		}
	}
	last := ""
	for _, e := range entries {
		if e.CaseID != child.ID || e.TaskID != p.ID {
			continue
		}
		if e.SeatID != p.To || e.SessionID != p.ToSession || e.Zone != child.Zone || e.Mode != "peer" {
			return "출력 소유권 불일치", nil
		}
		if len(e.Artifacts) > 0 {
			return "산출물 발행 기록 있음", nil
		}
		last = "마지막 출력 이후 회신 미확인"
		if e.Status == OutputStatusCompleted {
			return "완료 출력 이후 회신 미확인", nil
		}
		if e.Status == OutputStatusInterrupted || e.Status == OutputStatusFailed && strings.TrimSpace(e.RuntimeError) == context.Canceled.Error() {
			last = peerCancelled
		}
	}
	return last, nil
}

const peerCancelled = "마지막 출력 context canceled 또는 중단"

// Commit the child first. If interrupted between streams, AtRisk is still
// ineligible for replay and the next scan can finish the parent CAS.
func (s *Service) stopVerificationPeers(ctx context.Context, c *caseflow.Case, events []ledger.Event, plan verificationPeers) error {
	if _, ok := s.store.(port.ConditionalLedgerStore); !ok {
		return ErrInvalidReleaseState
	}
	fresh, err := s.store.ReadCase(ctx, c.ID, 0)
	if err != nil {
		return err
	}
	if len(fresh) != len(events) || fresh[len(fresh)-1].Seq != events[len(events)-1].Seq {
		return port.ErrLedgerSeqConflict
	}
	var updates []ledger.Event
	actor := ledger.Actor{Kind: "coordinator", ID: "verification"}
	for _, item := range plan.stale {
		p, child := item.peer, item.child
		for _, id := range []string{c.ID, child.ID} {
			busy, err := s.verificationBusy(id, p.ID)
			if err != nil {
				return err
			}
			if busy {
				return port.ErrLedgerSeqConflict
			}
		}
		if child.State == caseflow.CellRunning && child.HandoffResult == nil {
			data, err := json.Marshal(hillMovedPayload{From: child.State, To: caseflow.AtRisk})
			if err != nil {
				return err
			}
			if err = s.appendCaseIfSeq(ctx, child.ID, item.seq, ledger.Event{CaseID: child.ID, Zone: c.Zone, Actor: actor, Type: ledger.HillMoved, Data: data}); err != nil {
				return err
			}
		}
		p.Status, p.Failed = "uncertain", true
		p.A2AState = peerWorkA2AState(p.Status, p.Failed)
		p.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		raw, err := json.Marshal(p)
		if err != nil {
			return err
		}
		updates = append(updates, ledger.Event{CaseID: c.ID, Zone: c.Zone, Actor: actor, Type: ledger.PeerWorkUpdated, Data: raw})
	}
	if err := s.appendCaseIfSeq(ctx, c.ID, events[len(events)-1].Seq, updates...); err != nil {
		return err
	}
	log.Printf("verification recovery case=%q peers=%d decision=uncertain reason=%q", c.ID, len(updates), plan.reason)
	s.notifyRuntimeChange(c.Zone)
	return nil
}
