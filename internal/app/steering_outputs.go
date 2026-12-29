package app

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func (s *Service) caseOutputFilePath(z zone.Zone, caseID string) string {
	return filepath.Join(s.stateRoot, "case-outputs", string(z), sanitizeSeatFilename(caseID)+".jsonl")
}

func (s *Service) reportPath(entry CaseAgentOutputEntry) string {
	key := sha256.Sum256([]byte(entry.CaseID + "\x00" + entry.OutputID))
	return filepath.Join(s.stateRoot, "case-reports", string(entry.Zone), fmt.Sprintf("%x.md", key))
}

// LoadOutputReport expands the preview only after the caller has selected a visible entry.
func (s *Service) LoadOutputReport(entry CaseAgentOutputEntry, reader zone.Zone) string {
	if !zone.CanFlowDirect(entry.Zone, reader) {
		return ""
	}
	if s.stateRoot == "" {
		return entry.fullReport
	}
	raw, err := os.ReadFile(s.reportPath(entry))
	if err != nil {
		return ""
	}
	return string(raw)
}

// RecordCaseAgentOutput persists a bounded excerpt of a completed, interrupted, or failed agent turn,
// enforcing strict No-Write-Down zone storage (any secure Case or secure Seat/Task output stays in secure).
func (s *Service) RecordCaseAgentOutput(caseZone zone.Zone, entry CaseAgentOutputEntry) error {
	if strings.TrimSpace(entry.CaseID) == "" {
		return nil
	}
	secrets := s.collectRuntimeSecretLiterals()
	s.activeRunsMu.Lock()
	live, ok := s.activeRuns[entry.RunID]
	s.activeRunsMu.Unlock()
	if ok && entry.RunID != "" && live.info.CaseID == entry.CaseID && live.info.SeatID == entry.SeatID {
		// The registered run owns the routing decision, even if the seat changed mid-turn.
		if strings.TrimSpace(live.info.Delegate) != "" {
			entry.Delegate = live.info.Delegate
		}
		entry.Trigger, entry.Attempt, entry.PreviousRunID = live.info.Trigger, live.info.Attempt, live.info.PreviousRunID
		if live.info.SessionID != "" {
			entry.SessionID = live.info.SessionID
		}
		if entry.CostUSD == 0 {
			entry.CostUSD = live.info.CostUSD
		}
		if len(live.artifacts) > 0 {
			entry.Artifacts = live.artifacts
		}
		entry.ArchiveBytes = live.info.ArchiveBytes
		entry.Model = live.info.Model
		entry.StartedAt = live.info.StartedAt
		entry.QuotaAtStart, entry.QuotaObservedAt = live.info.QuotaAtStart, live.info.QuotaObservedAt
		if entry.TokensUsed == 0 {
			entry.TokensUsed = live.info.TokensUsed
		}
		if entry.CacheUsage == nil {
			entry.CacheUsage = live.info.CacheUsage
		}
	}
	entry.Status = NormalizeOutputStatus(string(entry.Status))
	rawExcerpt := strings.TrimSpace(zone.RedactSecrets(entry.Excerpt, secrets...))
	entry.RuntimeError = strings.TrimSpace(zone.RedactSecrets(entry.RuntimeError, secrets...))
	if entry.Status.IsFailure() {
		entry.UsageStatus = "unreported"
		if entry.TokensUsed > 0 || entry.CacheUsage != nil {
			entry.UsageStatus = "reported_before_stop"
		}
		if entry.RuntimeError != "" && !strings.Contains(rawExcerpt, entry.RuntimeError) {
			rawExcerpt = strings.TrimSpace(rawExcerpt + "\n" + entry.RuntimeError)
		}
	}
	if rawExcerpt == "" && entry.RunID != "" && entry.Status != OutputStatusInterrupted {
		if entry.Status == OutputStatusCompleted {
			entry.Status = OutputStatusIncomplete
		}
		if entry.RuntimeError == "" && entry.Status != OutputStatusAwaitingInput {
			entry.RuntimeError = "empty_response"
		}
		rawExcerpt = firstNonEmptyStr(entry.RuntimeError, string(entry.Status))
	}
	if rawExcerpt == "" && entry.Status != OutputStatusInterrupted {
		return nil
	}
	if rawExcerpt == "" && entry.Status == OutputStatusInterrupted {
		rawExcerpt = "(출력 생성 전 관리자 즉시 중단됨)"
	}
	entry.Zone = effectiveVisibilityZone(caseZone, entry.Zone)
	if entry.Mode != "assessment" && entry.Mode != "dispatch" && entry.Status != "interrupted" && rawExcerpt != "" {
		if entry.Status == "completed" {
			s.activeRunsMu.Lock()
			ent := s.activeRuns[entry.RunID]
			s.activeRunsMu.Unlock()
			if ent.info.CaseID == entry.CaseID && len(ent.todoLines.pending) != 0 {
				s.maybeExtractAndSaveCaseSteps(entry.RunID, entry.CaseID, entry.Zone, entry.TaskID, entry.SeatID, entry.SessionID, zone.RedactSecrets(string(ent.todoLines.pending), secrets...))
			}
		}
		s.maybeExtractAndSaveCaseSteps(entry.RunID, entry.CaseID, entry.Zone, entry.TaskID, entry.SeatID, entry.SessionID, rawExcerpt)
	}
	entry.RequestPrompt = trimUTF8Head(strings.TrimSpace(zone.RedactSecrets(entry.RequestPrompt, secrets...)), maxAgentOutputExcerptBytes)
	entry.RequestSummary = extractFirstMeaningfulLine(zone.RedactSecrets(entry.RequestSummary, secrets...), maxAgentOutputHeadlineRunes)
	if entry.RequestSummary == "" && entry.RequestPrompt != "" {
		entry.RequestSummary = extractFirstMeaningfulLine(entry.RequestPrompt, maxAgentOutputHeadlineRunes)
	}
	entry.Excerpt = trimUTF8Tail(rawExcerpt, maxAgentOutputExcerptBytes)
	entry.Headline = strings.TrimSpace(zone.RedactSecrets(entry.Headline, secrets...))
	if strings.TrimSpace(entry.Headline) == "" {
		if entry.Status == "interrupted" {
			entry.Headline = extractLastNonEmptyLine(entry.Excerpt, maxAgentOutputHeadlineRunes)
		} else {
			entry.Headline = extractFirstMeaningfulLine(entry.Excerpt, maxAgentOutputHeadlineRunes)
		}
	}
	if entry.OutputID == "" {
		entry.OutputID = fmt.Sprintf("out_%s_%x", sanitizeSeatFilename(entry.CaseID), time.Now().UTC().UnixNano())
	}
	if entry.CreatedAt == "" {
		entry.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}

	if len(rawExcerpt) > maxAgentOutputExcerptBytes {
		entry.ReportTruncated = true
		if s.stateRoot == "" {
			entry.fullReport = rawExcerpt
		} else {
			path := s.reportPath(entry)
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				return err
			}
			f, err := os.CreateTemp(filepath.Dir(path), ".report-*")
			if err != nil {
				return err
			}
			defer os.Remove(f.Name())
			_, err = io.WriteString(f, rawExcerpt)
			closeErr := f.Close()
			if err != nil {
				return err
			}
			if closeErr != nil {
				return closeErr
			}
			if err = os.Rename(f.Name(), path); err != nil {
				return err
			}
		}
	}
	s.inquiryMu.Lock()
	memKey := string(entry.Zone) + "/" + entry.CaseID
	if s.stateRoot == "" {
		list := append(s.memCaseOutputs[memKey], entry)
		if len(list) > maxRecentCaseOutputs*2 {
			list = list[len(list)-maxRecentCaseOutputs*2:]
		}
		s.memCaseOutputs[memKey] = list
		s.inquiryMu.Unlock()
		s.notifyRuntimeChange(entry.Zone)
		return nil
	}
	p := s.caseOutputFilePath(entry.Zone, entry.CaseID)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		s.inquiryMu.Unlock()
		return err
	}
	line, err := json.Marshal(entry)
	if err != nil {
		s.inquiryMu.Unlock()
		return err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		s.inquiryMu.Unlock()
		return err
	}
	_, wErr := f.Write(append(line, '\n'))
	syncErr := f.Sync()
	fi, stErr := f.Stat()
	_ = f.Close()
	if wErr == nil && syncErr == nil && stErr == nil && fi.Size() > compactCaseOutputThreshold {
		s.compactCaseOutputFileLocked(p)
	}
	s.inquiryMu.Unlock()
	if wErr != nil {
		return wErr
	}
	if syncErr != nil {
		return syncErr
	}
	s.notifyRuntimeChange(entry.Zone)
	return nil
}

func (s *Service) compactCaseOutputFileLocked(path string) {
	items := scanCaseOutputFileBounded(path, maxCaseOutputTailReadBytes*2)
	if len(items) <= maxStoredCaseOutputsOnDisk {
		return
	}
	items = items[len(items)-maxStoredCaseOutputsOnDisk:]
	dir := filepath.Dir(path)
	tf, err := os.CreateTemp(dir, "case-out-*.tmp")
	if err != nil {
		return
	}
	tmpPath := tf.Name()
	_ = tf.Chmod(0o600)
	ok := true
	for _, it := range items {
		b, mErr := json.Marshal(it)
		if mErr != nil {
			ok = false
			break
		}
		if _, wErr := tf.Write(append(b, '\n')); wErr != nil {
			ok = false
			break
		}
	}
	if !ok || tf.Sync() != nil || tf.Close() != nil {
		_ = tf.Close()
		_ = os.Remove(tmpPath)
		return
	}
	if os.Rename(tmpPath, path) != nil {
		_ = os.Remove(tmpPath)
	}
}

func (s *Service) recordVerifierTurnOutput(
	caseZone zone.Zone,
	caseID, taskID, seatID, delegateName string,
	taskZone zone.Zone,
	runID, reqSummary, reqPrompt string,
	verOut port.RunOutput,
	verErr error,
	wasInterrupted bool,
) {
	liveTail := s.ActiveRunOutputSnapshot(runID)
	status := OutputStatusCompleted
	excerpt := strings.TrimSpace(verOut.Text)
	if excerpt == "" && verOut.Verdict != nil {
		excerpt = strings.TrimSpace(verOut.Verdict.Summary)
	}
	if excerpt == "" {
		excerpt = strings.TrimSpace(liveTail)
	}
	if wasInterrupted || errors.Is(verErr, ErrManagerInterrupted) {
		status = OutputStatusInterrupted
	} else if verErr != nil {
		status = OutputStatusFailed
		if excerpt == "" {
			excerpt = verErr.Error()
		}
	} else if verOut.Verdict != nil && !verOut.Verdict.Passed {
		status = OutputStatusFailed
	}
	_ = s.RecordCaseAgentOutput(caseZone, CaseAgentOutputEntry{
		RunID:          runID,
		CaseID:         caseID,
		TaskID:         taskID,
		SeatID:         seatID,
		Delegate:       delegateName,
		Zone:           taskZone,
		Mode:           "verify",
		Status:         status,
		RuntimeError:   errorMessage(verErr),
		RequestSummary: reqSummary,
		RequestPrompt:  reqPrompt,
		Excerpt:        excerpt,
		TokensUsed:     verOut.TokensUsed,
		DurationMS:     verOut.DurationMS,
	})
}

func isFinalizedCaseState(c *caseflow.Case) bool {
	if c == nil {
		return false
	}
	return c.Aborted || c.State == caseflow.Closed || c.State == caseflow.Verified
}

func canInterruptTransitionToCoordinating(c *caseflow.Case) bool {
	if c == nil || isFinalizedCaseState(c) || hasUnresolvedBlockingDecision(c) {
		return false
	}
	switch c.State {
	case caseflow.Triage,
		caseflow.Investigating,
		caseflow.AtRisk,
		caseflow.PactDrafted,
		caseflow.CrestReview,
		caseflow.CellRunning,
		caseflow.GateChecking,
		caseflow.Integrating:
		return true
	default:
		return false
	}
}

func (s *Service) appendCaseIfSeq(ctx context.Context, caseID string, expectedLastSeq int64, evs ...ledger.Event) error {
	if casStore, ok := s.store.(port.ConditionalLedgerStore); ok {
		_, err := casStore.AppendCaseIfSeq(ctx, caseID, expectedLastSeq, evs...)
		return err
	}
	curEvs, err := s.store.ReadCase(ctx, caseID, 0)
	if err != nil {
		return err
	}
	var curSeq int64
	if len(curEvs) > 0 {
		curSeq = curEvs[len(curEvs)-1].Seq
	}
	if curSeq != expectedLastSeq {
		return fmt.Errorf("%w: case %s got seq %d, expected %d", port.ErrLedgerSeqConflict, caseID, curSeq, expectedLastSeq)
	}
	_, err = s.store.AppendCase(ctx, caseID, evs...)
	return err
}

// ListCaseAgentOutputs returns up to maxRecentCaseOutputs recent agent turn outputs for caseID
// strictly filtered to readerZone (open viewers never read secure Case or secure Task outputs),
// excluding any `run_id` that is still live in `active_runs` so completion handoffs never double-render.
func (s *Service) ListCaseAgentOutputs(ctx context.Context, caseID string, readerZone zone.Zone) ([]CaseAgentOutputEntry, error) {
	cleanID := strings.TrimSpace(caseID)
	if cleanID == "" {
		return nil, nil
	}
	c, err := s.LoadCase(ctx, cleanID)
	if err != nil {
		return nil, err
	}
	return s.CaseAgentOutputsForLoaded(c, readerZone, s.ListActiveRuns(readerZone)), nil
}

// CaseAgentOutputsForLoaded returns recent completed/interrupted agent turn outputs for an already-loaded Case
// without re-reading the case ledger, deduplicating any `run_id` still present in `activeRuns`.
func (s *Service) CaseAgentOutputsForLoaded(c *caseflow.Case, readerZone zone.Zone, activeRuns []ActiveRunInfo) []CaseAgentOutputEntry {
	return s.caseOutputHistory(c, readerZone, activeRuns, false)
}

func (s *Service) caseOutputHistory(c *caseflow.Case, readerZone zone.Zone, activeRuns []ActiveRunInfo, full bool) []CaseAgentOutputEntry {
	if c == nil || !readerZone.Valid() || (readerZone == zone.Open && c.Zone != zone.Open) {
		return nil
	}
	activeRunIDs := make(map[string]bool, len(activeRuns))
	for _, ar := range activeRuns {
		if ar.RunID != "" {
			activeRunIDs[ar.RunID] = true
		}
	}

	read := func(z zone.Zone, id string) []CaseAgentOutputEntry {
		if !full || s.stateRoot == "" {
			return s.readCaseOutputEntries(z, id)
		}
		s.inquiryMu.Lock()
		defer s.inquiryMu.Unlock()
		return scanCaseOutputFileBounded(s.caseOutputFilePath(z, id), 0)
	}
	var raw []CaseAgentOutputEntry
	if readerZone == zone.Secure {
		raw = append(raw, read(zone.Secure, c.ID)...)
		if c.Zone == zone.Open {
			raw = append(raw, read(zone.Open, c.ID)...)
		}
	} else {
		raw = read(zone.Open, c.ID)
	}
	combined := make([]CaseAgentOutputEntry, 0, len(raw))
	for _, item := range raw {
		if item.RunID != "" && activeRunIDs[item.RunID] {
			continue
		}
		if !zone.CanReaderSeeCaseItem(readerZone, c.Zone, item.Zone) {
			continue
		}
		combined = append(combined, item)
	}
	restoreRunDelegates(combined)
	slices.SortFunc(combined, func(a, b CaseAgentOutputEntry) int {
		return strings.Compare(a.CreatedAt, b.CreatedAt)
	})
	if !full && len(combined) > maxRecentCaseOutputs {
		combined = combined[len(combined)-maxRecentCaseOutputs:]
	}
	return combined
}

// restoreRunDelegates only trusts unambiguous evidence from the same visible run.
// Never infer a historical backend from today's seat, session, or another turn.
func restoreRunDelegates(outputs []CaseAgentOutputEntry) {
	type runKey struct {
		zone                  zone.Zone
		caseID, seatID, runID string
	}
	missing := make(map[runKey]string)
	for _, o := range outputs {
		if o.RunID != "" && o.SeatID != "" && strings.TrimSpace(o.Delegate) == "" {
			missing[runKey{o.Zone, o.CaseID, o.SeatID, o.RunID}] = ""
		}
	}
	if len(missing) == 0 {
		return
	}
	for _, o := range outputs {
		key := runKey{o.Zone, o.CaseID, o.SeatID, o.RunID}
		prev, needed := missing[key]
		name := strings.TrimSpace(o.Delegate)
		if !needed || name == "" {
			continue
		}
		if prev != "" && prev != name {
			delete(missing, key)
			continue
		}
		missing[key] = name
	}
	for i, o := range outputs {
		if strings.TrimSpace(o.Delegate) == "" {
			outputs[i].Delegate = missing[runKey{o.Zone, o.CaseID, o.SeatID, o.RunID}]
		}
	}
}

// MergeCaseActiveRuns combines active runs directly on caseID with active runs on any
// linked handoff child cases, preserving order and deduplicating by RunID.
func MergeCaseActiveRuns(caseID string, childCaseIDs []string, runsByCase map[string][]ActiveRunInfo) []ActiveRunInfo {
	own := runsByCase[caseID]
	if len(childCaseIDs) == 0 {
		return own
	}
	var merged []ActiveRunInfo
	seen := make(map[string]bool, len(own)+len(childCaseIDs))
	appendRuns := func(runs []ActiveRunInfo) {
		for _, r := range runs {
			if r.RunID != "" {
				if seen[r.RunID] {
					continue
				}
				seen[r.RunID] = true
			}
			merged = append(merged, r)
		}
	}
	appendRuns(own)
	for _, childID := range childCaseIDs {
		if childID == "" || childID == caseID {
			continue
		}
		appendRuns(runsByCase[childID])
	}
	return merged
}

// CaseAgentOutputsWithPeers returns recent agent turn outputs for case c merged with
// outputs from its linked handoff child cases, deduplicated and ordered by CreatedAt.
func (s *Service) CaseAgentOutputsWithPeers(c *caseflow.Case, children []*caseflow.Case, readerZone zone.Zone, activeRuns []ActiveRunInfo) []CaseAgentOutputEntry {
	own := s.CaseAgentOutputsForLoaded(c, readerZone, activeRuns)
	if len(children) == 0 {
		return own
	}
	combined := make([]CaseAgentOutputEntry, 0, len(own)+len(children)*2)
	seen := make(map[string]bool, len(own)+len(children)*2)
	appendEntry := func(item CaseAgentOutputEntry) {
		key := item.OutputID
		if key == "" {
			key = item.CaseID + ":" + item.RunID + ":" + item.CreatedAt
		}
		if seen[key] {
			return
		}
		seen[key] = true
		combined = append(combined, item)
	}
	for _, item := range own {
		appendEntry(item)
	}
	for _, child := range children {
		if child == nil || (c != nil && child.ID == c.ID) {
			continue
		}
		for _, item := range s.CaseAgentOutputsForLoaded(child, readerZone, activeRuns) {
			appendEntry(item)
		}
	}
	slices.SortFunc(combined, func(a, b CaseAgentOutputEntry) int {
		return strings.Compare(a.CreatedAt, b.CreatedAt)
	})
	if len(combined) > maxRecentCaseOutputs {
		combined = combined[len(combined)-maxRecentCaseOutputs:]
	}
	return combined
}

// LatestDelegateOutputs returns the most recent completed/interrupted output entry per "<zone>:<delegate>"
// visible to readerZone, loading each Case ledger at most once.
func (s *Service) LatestDelegateOutputs(ctx context.Context, readerZone zone.Zone) map[string]CaseAgentOutputEntry {
	if s.store == nil {
		return make(map[string]CaseAgentOutputEntry)
	}
	ids, err := s.store.ListCases(ctx)
	if err != nil {
		return make(map[string]CaseAgentOutputEntry)
	}
	loaded := make([]*caseflow.Case, 0, len(ids))
	openCases := make(map[string]bool)
	for _, cid := range ids {
		c, lErr := s.LoadCase(ctx, cid)
		if lErr != nil || c == nil {
			continue
		}
		if c.Zone == zone.Open {
			openCases[c.ID] = true
		}
		if readerZone == zone.Open && c.Zone != zone.Open {
			continue
		}
		loaded = append(loaded, c)
	}
	active := s.ListActiveRunsWithOpenCases(readerZone, openCases)
	return s.LatestDelegateOutputsForCases(loaded, readerZone, active)
}

// LatestDelegateOutputsForCases aggregates the latest completed/interrupted output per "<zone>:<delegate>"
// across already-loaded Cases without touching the Case ledger store, skipping any `run_id` still in `activeRuns`.
func (s *Service) LatestDelegateOutputsForCases(loaded []*caseflow.Case, readerZone zone.Zone, activeRuns []ActiveRunInfo) map[string]CaseAgentOutputEntry {
	res := make(map[string]CaseAgentOutputEntry)
	for _, c := range loaded {
		outs := s.CaseAgentOutputsForLoaded(c, readerZone, activeRuns)
		for _, item := range outs {
			if item.Delegate == "" {
				continue
			}
			key := string(item.Zone) + ":" + item.Delegate
			if prev, exists := res[key]; !exists || item.CreatedAt >= prev.CreatedAt {
				res[key] = item
			}
			if readerZone == zone.Secure {
				if prevAny, existsAny := res[item.Delegate]; !existsAny || item.CreatedAt >= prevAny.CreatedAt {
					res[item.Delegate] = item
				}
			}
		}
	}
	return res
}

func (s *Service) readCaseOutputEntries(z zone.Zone, caseID string) []CaseAgentOutputEntry {
	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()

	memKey := string(z) + "/" + caseID
	if s.stateRoot == "" {
		return slices.Clone(s.memCaseOutputs[memKey])
	}
	return scanCaseOutputFileBounded(s.caseOutputFilePath(z, caseID), maxCaseOutputTailReadBytes)
}

func (s *Service) readAllZoneCaseOutputs(z zone.Zone) []CaseAgentOutputEntry {
	if !z.Valid() {
		return nil
	}
	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()

	var out []CaseAgentOutputEntry
	prefix := string(z) + "/"
	if s.stateRoot == "" {
		keys := make([]string, 0, len(s.memCaseOutputs))
		for k := range s.memCaseOutputs {
			if strings.HasPrefix(k, prefix) {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		for _, k := range keys {
			out = append(out, s.memCaseOutputs[k]...)
		}
		return out
	}
	dir := filepath.Join(s.stateRoot, "case-outputs", string(z))
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		out = append(out, scanCaseOutputFileBounded(filepath.Join(dir, e.Name()), maxCaseOutputTailReadBytes)...)
	}
	return out
}

func scanCaseOutputFileBounded(path string, maxTailBytes int64) []CaseAgentOutputEntry {
	items, _ := readCaseOutputTail(path, maxTailBytes)
	return items
}

// Dashboard callers tolerate partial history. Recovery must distinguish
// an absent file (no output yet) from unavailable or incomplete evidence.
func readCaseOutputTail(path string, maxTailBytes int64) ([]CaseAgentOutputEntry, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()

	skipPartialFirstLine := false
	if maxTailBytes > 0 {
		if fi, err := f.Stat(); err != nil {
			return nil, err
		} else if fi.Size() > maxTailBytes {
			if _, err := f.Seek(fi.Size()-maxTailBytes, io.SeekStart); err != nil {
				return nil, err
			}
			skipPartialFirstLine = true
		}
	}

	var out []CaseAgentOutputEntry
	var malformed error
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	first := true
	for sc.Scan() {
		if first && skipPartialFirstLine {
			first = false
			continue
		}
		first = false
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var item CaseAgentOutputEntry
		if json.Unmarshal([]byte(line), &item) == nil && item.CaseID != "" {
			out = append(out, item)
		} else {
			malformed = errors.New("incomplete case output history")
		}
	}
	return out, errors.Join(malformed, sc.Err())
}
