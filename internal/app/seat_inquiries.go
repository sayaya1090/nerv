package app

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// ListSeatInquiries returns direct consultation transcripts keyed by SeatID for all Seats visible to readerZone.
func (s *Service) ListSeatInquiries(ctx context.Context, readerZone zone.Zone) (map[string][]SeatInquiry, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	return s.SeatInquiriesForRuns(ctx, readerZone, s.ListActiveRuns(readerZone))
}

// SeatInquiriesForRuns projects history against the same live snapshot returned to the dock.
func (s *Service) SeatInquiriesForRuns(ctx context.Context, readerZone zone.Zone, active []ActiveRunInfo) (map[string][]SeatInquiry, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	seats, err := s.ListSeats(ctx, readerZone)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]SeatInquiry)
	for seatID, st := range seats {
		if readerZone == zone.Open && st.Zone != zone.Open {
			continue
		}
		turns := s.seatHistory(st)
		if len(turns) > 0 {
			out[seatID] = turns
		}
	}
	// Case work is projected from the same run and output records used by the case view.
	ids, err := s.store.ListCases(ctx)
	if err != nil {
		return nil, err
	}
	owners := legacySessionIndex(seats)
	appendCaseTurn := func(t SeatInquiry) {
		if id := owners[t.Zone][t.SeatID]; id != "" {
			t.SeatID = id
		}
		if st, ok := seats[t.SeatID]; !ok || st.Zone != t.Zone || !sessionRecordVisible(st, t.AskedAt) {
			return
		}
		if t.SessionID == "" {
			t.SessionID = "default"
		}
		t.Source = "case_work"
		out[t.SeatID] = append(out[t.SeatID], t)
	}
	for _, id := range ids {
		c, events, e := s.LoadCaseWithEvents(ctx, id)
		if e != nil {
			return nil, e
		}
		if zone.CanFlowDirect(c.Zone, readerZone) {
			for _, p := range CasePeerWork(events) {
				source := p.To
				if p.Node != "" {
					source = p.Node + "/" + p.To
				} else {
					inq := SeatInquiry{
						WorkspaceID: c.WorkspaceID,
						CaseID:      firstNonEmptyStr(p.ChildCase, id),
						InquiryID:   p.ID,
						RunID:       p.ID,
						AskedAt:     p.UpdatedAt,
						Zone:        c.Zone,
						SeatID:      p.To,
						SessionID:   p.ToSession,
						Question:    p.Request + "\n" + p.Expected,
						Answer:      p.Result,
						Status:      p.Status,
					}
					if p.Status == "running" {
						if ar, ok := activePeerRunFor(active, p.ID); ok {
							inq.RunID = ar.RunID
							inq.Delegate = firstNonEmptyStr(ar.Delegate, inq.Delegate)
							inq.CacheUsage = ar.CacheUsage
							live := firstNonEmptyStr(ar.LatestOutput, ar.OutputHeadline)
							if note := strings.TrimSpace(ar.CompactionNote); note != "" {
								if live != "" {
									live += "\n" + note
								} else {
									live = note
								}
							}
							if live != "" {
								inq.Answer = live
							}
							if inq.AskedAt == "" {
								inq.AskedAt = ar.StartedAt
							}
						}
					}
					appendCaseTurn(inq)
				}
				if p.Status == "delivering" || p.Status == "delivered" {
					appendCaseTurn(SeatInquiry{WorkspaceID: c.WorkspaceID, CaseID: id, InquiryID: p.ID + "-reply", RunID: p.ID + "-reply", AskedAt: p.UpdatedAt, Zone: c.Zone, SeatID: p.From, SessionID: p.FromSession, Question: source + " → " + p.From, Answer: p.Result, Status: p.Status})
				}
			}
		}
		for _, note := range s.CaseSteeringForLoaded(c, readerZone) {
			if note.Action == "nudge" && note.SeatID != "" && note.SessionID != "" && zone.CanFlowDirect(note.Zone, readerZone) {
				appendCaseTurn(SeatInquiry{WorkspaceID: c.WorkspaceID, CaseID: id, InquiryID: note.SteerID,
					Zone: note.Zone, SeatID: note.SeatID, SessionID: note.SessionID, AskedAt: note.CreatedAt,
					Question: note.Directive, SteeringStatus: firstNonEmptyStr(note.DeliveryStatus, SteeringStatusRegistered)})
			}
		}
		for _, r := range s.CaseAgentOutputsForLoaded(c, readerZone, active) {
			appendCaseTurn(SeatInquiry{WorkspaceID: c.WorkspaceID, OutputID: r.OutputID, ArchiveBytes: r.ArchiveBytes, ReportTruncated: r.ReportTruncated, CacheUsage: r.CacheUsage, CaseID: c.ID, RunID: r.RunID, Status: string(r.Status), InquiryID: "case_" + firstNonEmptyStr(r.RunID, r.OutputID), Zone: r.Zone, SeatID: r.SeatID, SessionID: r.SessionID, Delegate: r.Delegate, AskedAt: r.CreatedAt, Question: firstNonEmptyStr(r.RequestSummary, r.RequestPrompt), Answer: firstNonEmptyStr(r.Excerpt, r.Headline)})
		}
	}
	for _, r := range active {
		if r.Mode == "peer" || r.CaseID == "" {
			continue
		} // Projected from the handoff ledger above.
		appendCaseTurn(SeatInquiry{WorkspaceID: r.WorkspaceID, CaseID: r.CaseID, RunID: r.RunID, Status: "running", InquiryID: "case_" + r.RunID, Zone: r.Zone, SeatID: r.SeatID, SessionID: r.SessionID, Delegate: r.Delegate, AskedAt: r.StartedAt, Question: firstNonEmptyStr(r.RequestSummary, r.RequestPrompt), Answer: firstNonEmptyStr(r.LatestOutput, r.OutputHeadline)})
	}
	for _, turns := range out {
		slices.SortStableFunc(turns, func(a, b SeatInquiry) int {
			ta, _ := time.Parse(time.RFC3339Nano, a.AskedAt)
			tb, _ := time.Parse(time.RFC3339Nano, b.AskedAt)
			return ta.Compare(tb)
		})
	}
	return out, nil
}

func activePeerRunFor(active []ActiveRunInfo, peerID string) (ActiveRunInfo, bool) {
	var best ActiveRunInfo
	found := false
	prefix := peerID + "-n"
	for _, r := range active {
		if r.Mode != "peer" {
			continue
		}
		if r.RunID != peerID && r.TaskID != peerID && !strings.HasPrefix(r.RunID, prefix) {
			continue
		}
		if !found || r.StartedAt >= best.StartedAt {
			best = r
			found = true
		}
	}
	return best, found
}

func sanitizeSeatFilename(seatID string) string {
	base := filepath.Base(strings.TrimSpace(seatID))
	base = strings.ReplaceAll(base, "..", "_")
	if base == "" || base == "." || base == string(filepath.Separator) {
		return "unknown_seat"
	}
	return base
}

func (s *Service) seatInquiryFilePath(z zone.Zone, seatID string) string {
	return filepath.Join(s.stateRoot, "seat-inquiries", string(z), sanitizeSeatFilename(seatID)+".jsonl")
}

func (s *Service) appendSeatInquiryRecord(inq SeatInquiry) error {
	inq.Question = s.redactObservabilityText(inq.Question)
	inq.Answer = s.redactObservabilityText(inq.Answer)
	inq.Error = s.redactObservabilityText(inq.Error)

	var err error
	func() {
		s.inquiryMu.Lock()
		defer s.inquiryMu.Unlock()

		memKey := string(inq.Zone) + "/" + inq.SeatID
		if s.stateRoot == "" {
			s.memSeatInquiries[memKey] = append(s.memSeatInquiries[memKey], inq)
			return
		}
		p := s.seatInquiryFilePath(inq.Zone, inq.SeatID)
		if err = os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return
		}
		var line []byte
		line, err = json.Marshal(inq)
		if err != nil {
			return
		}
		var f *os.File
		f, err = os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return
		}
		defer f.Close()
		if _, err = f.Write(append(line, '\n')); err != nil {
			return
		}
		err = f.Sync()
	}()
	if err != nil {
		return err
	}
	s.notifyRuntimeChange(inq.Zone)
	return nil
}

func (s *Service) readSeatInquiriesForSeat(z zone.Zone, seatID string) []SeatInquiry {
	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()

	memKey := string(z) + "/" + seatID
	if s.stateRoot == "" {
		return slices.Clone(s.memSeatInquiries[memKey])
	}
	p := s.seatInquiryFilePath(z, seatID)
	f, err := os.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()

	var out []SeatInquiry
	// A full answer plus its stream blocks can exceed the former 1 MiB
	// scanner limit. Keep malformed rows isolated from subsequent turns.
	reader := bufio.NewReader(f)
	for {
		line, err := reader.ReadBytes('\n')
		var item SeatInquiry
		if json.Unmarshal(line, &item) == nil && item.SeatID == seatID && item.Zone == z {
			out = append(out, item)
		}
		if err != nil {
			break
		}
	}
	return out
}

func buildInquiryStreamBlocks(timeline []string, finalAnswer string) []InquiryStreamBlock {
	if len(timeline) == 0 {
		return nil
	}
	var blocks []InquiryStreamBlock
	curKind := ""
	var curBuf []string
	flush := func() {
		if curKind == "" || len(curBuf) == 0 {
			curKind = ""
			curBuf = nil
			return
		}
		switch curKind {
		case "tool":
			blocks = append(blocks, InquiryStreamBlock{Kind: "tool", Lines: slices.Clone(curBuf)})
		case "thinking":
			if joined := strings.TrimSpace(strings.Join(curBuf, "\n")); joined != "" {
				blocks = append(blocks, InquiryStreamBlock{Kind: "thinking", Text: joined})
			}
		case "text":
			if joined := strings.TrimSpace(strings.Join(curBuf, "\n")); joined != "" {
				blocks = append(blocks, InquiryStreamBlock{Kind: "text", Text: joined})
			}
		}
		curKind = ""
		curBuf = nil
	}
	for _, rawLine := range timeline {
		trimmed := strings.TrimSpace(rawLine)
		switch {
		case strings.HasPrefix(trimmed, "[tool] "), strings.HasPrefix(trimmed, "[tool:start] "), strings.HasPrefix(trimmed, "[tool:done] "), strings.HasPrefix(trimmed, "[tool:fail] "), strings.HasPrefix(trimmed, "[cmd] "):
			if curKind != "tool" {
				flush()
				curKind = "tool"
			}
			if len(curBuf) == 0 || curBuf[len(curBuf)-1] != trimmed {
				curBuf = append(curBuf, trimmed)
			}
		case strings.HasPrefix(trimmed, "[harness] "), strings.HasPrefix(trimmed, "[council] "), strings.HasPrefix(trimmed, "[council/"), strings.HasPrefix(trimmed, "[permission] "), strings.HasPrefix(trimmed, "[warning] "), strings.HasPrefix(trimmed, "[note] "):
			flush()
			tag := "harness"
			text := trimmed
			if closeIdx := strings.IndexByte(trimmed, ']'); closeIdx > 1 {
				tag = trimmed[1:closeIdx]
				text = strings.TrimSpace(trimmed[closeIdx+1:])
			}
			if text != "" {
				blocks = append(blocks, InquiryStreamBlock{Kind: "harness", Tag: tag, Text: text})
			}
		case strings.HasPrefix(trimmed, "[thinking] "):
			tLine := strings.TrimPrefix(trimmed, "[thinking] ")
			if curKind != "thinking" {
				flush()
				curKind = "thinking"
			}
			curBuf = append(curBuf, tLine)
		default:
			if trimmed == "" && curKind != "text" {
				continue
			}
			if curKind != "text" {
				flush()
				curKind = "text"
			}
			curBuf = append(curBuf, rawLine)
		}
	}
	flush()

	hasStructured := false
	hasText := false
	lastTextIdx := -1
	for i, b := range blocks {
		if b.Kind == "tool" || b.Kind == "harness" {
			hasStructured = true
		} else if b.Kind == "text" {
			hasText = true
			lastTextIdx = i
		}
	}
	// Only persist stream_blocks when tools/harness interventions and text are interleaved (or multiple blocks exist),
	// keeping simple text-only inquiries compact.
	if !hasStructured {
		return nil
	}
	cleanAnswer := strings.TrimSpace(finalAnswer)
	if cleanAnswer != "" {
		if !hasText {
			blocks = append(blocks, InquiryStreamBlock{Kind: "text", Text: cleanAnswer})
		} else if lastTextIdx >= 0 {
			lastTxt := strings.TrimSpace(blocks[lastTextIdx].Text)
			// If the final answer wasn't streamed at the end (e.g. only intermediate text before last tool),
			// append it as the final text block.
			if lastTextIdx < len(blocks)-1 && !strings.HasSuffix(lastTxt, cleanAnswer) && !strings.Contains(cleanAnswer, lastTxt) {
				blocks = append(blocks, InquiryStreamBlock{Kind: "text", Text: cleanAnswer})
			}
		}
	}
	return blocks
}

func legacySessionIndex(seats map[string]archetype.Seat) map[zone.Zone]map[string]string {
	owners := map[zone.Zone]map[string]string{}
	for id, st := range seats {
		if owners[st.Zone] == nil {
			owners[st.Zone] = map[string]string{}
		}
		for _, old := range st.PreviousSeatIDs {
			owners[st.Zone][old] = id
		}
	}
	return owners
}

func (s *Service) seatHistory(st archetype.Seat) []SeatInquiry {
	var turns []SeatInquiry
	for _, old := range st.PreviousSeatIDs {
		for _, t := range s.readSeatInquiriesForSeat(st.Zone, old) {
			t.SeatID = st.SeatID
			turns = append(turns, t)
		}
	}
	for _, t := range s.readSeatInquiriesForSeat(st.Zone, st.SeatID) {
		if sessionRecordVisible(st, t.AskedAt) {
			turns = append(turns, t)
		}
	}
	return turns
}
