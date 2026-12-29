package app

import (
	"context"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type dockStreamDelegate struct {
	blockingCancelTestDelegate
	output string
	check  func()
}

func (d *dockStreamDelegate) Consult(_ context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	req.OnOutput(d.output[:maxLiveRunOutputBytes-1])
	req.OnOutput(d.output[maxLiveRunOutputBytes-1:])
	d.check()
	req.OnOutput("end\n")
	return port.RunOutput{Text: "final"}, nil
}

func TestDockOutputLiveAndRestart(t *testing.T) {
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d := &dockStreamDelegate{output: strings.Repeat("x", maxLiveRunOutputBytes-1) + strings.Repeat("한글🙂\n", 9000)}
	svc := NewService(store, nil).WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"claude": d}).WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })
	ep := zone.EndpointProfile{Name: "test", BaseURL: "https://api.example.com", Zone: zone.Secure, ApprovedForSecure: true, Harnesses: []string{"claude"}, Capabilities: []string{"file_edit", "shell_exec", "test_run", "git_ops"}}
	svc.WithEndpoints([]zone.EndpointProfile{ep})
	if err := svc.ProvisionSeat(t.Context(), archetype.Seat{SeatID: "dev", ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure, Delegate: "claude", EndpointProfile: ep.Name, AllowedNamespaces: []string{"nerv"}}, ep); err != nil {
		t.Fatal(err)
	}
	var run ActiveRunInfo
	read := func(s *Service, run ActiveRunInfo) string {
		var out strings.Builder
		for offset := int64(0); offset < run.ArchiveBytes; {
			page, err := s.ReadDockOutput(run, zone.Secure, offset, run.ArchiveBytes)
			if err != nil || page.Next <= offset || !utf8.ValidString(page.Text) || len(page.Text) > maxLiveRunOutputBytes {
				t.Fatalf("offset %d: %v", offset, err)
			}
			out.WriteString(page.Text)
			offset = page.Next
		}
		return out.String()
	}
	d.check = func() {
		run = svc.ListActiveRuns(zone.Secure)[0]
		if len(run.LatestOutput) > maxLiveRunOutputBytes || !strings.HasSuffix(d.output, run.LatestOutput) || read(svc, run) != d.output {
			t.Fatalf("live mismatch size=%d tail=%d", run.ArchiveBytes, len(run.LatestOutput))
		}
	}
	inq, err := svc.AskSeatDirectly(t.Context(), zone.Secure, "dev", "private", "question")
	if err != nil || inq.ArchiveBytes != int64(len(d.output)+4) {
		t.Fatalf("archive %d err=%v source=%s", inq.ArchiveBytes, err, inq.Source)
	}
	restarted := NewService(store, nil)
	hist := restarted.readSeatInquiriesForSeat(zone.Secure, "dev")
	if len(hist) != 1 || hist[0].ArchiveBytes != inq.ArchiveBytes || hist[0].Answer != "final" {
		t.Fatal("missing persisted turn")
	}
	if read(restarted, run) != d.output {
		t.Fatal("snapshot changed")
	}
	run.ArchiveBytes = hist[0].ArchiveBytes
	if read(restarted, run) != d.output+"end\n" {
		t.Fatal("restart mismatch")
	}
	if _, err := restarted.ReadDockOutput(run, zone.Open, 0, 0); err == nil {
		t.Fatal("open read secure archive")
	}
	if _, err := restarted.ReadDockOutput(run, zone.Secure, maxLiveRunOutputBytes, 0); err == nil {
		t.Fatal("accepted split rune")
	}
	run.SessionID = "other"
	if _, err := restarted.ReadDockOutput(run, zone.Secure, 0, 0); err == nil {
		t.Fatal("cross-session read")
	}
}

func TestDockOutputRolloverAndFailure(t *testing.T) {
	s := &Service{stateRoot: t.TempDir()}
	run := ActiveRunInfo{RunID: "r", Zone: zone.Secure}
	head := strings.Repeat("a", maxLiveRunOutputBytes)
	s.updateDockOutput(&run, head)
	if run.ArchiveBytes != 0 {
		t.Fatal("early spill")
	}
	s.updateDockOutput(&run, head+"\n[compaction:start] lengthy message\n")
	s.updateDockOutput(&run, mergeCompactionProgressOutput(run.LatestOutput, "[compaction:start] ok\n"))
	data, err := os.ReadFile(s.dockOutputPath(run))
	if err != nil || string(data) != head+"\n[compaction:start] ok\n" {
		t.Fatalf("rewrite failed: %v %d", err, len(data))
	}
	s.stateRoot = s.dockOutputPath(run)
	s.updateDockOutput(&run, run.LatestOutput+"more")
	if run.ArchiveBytes != -1 || !strings.HasSuffix(run.LatestOutput, "more") {
		t.Fatal("storage failure not signalled")
	}
}

func TestDockOutputLargeInquiryHistory(t *testing.T) {
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(store, nil)
	for _, v := range []string{strings.Repeat("한", 400000), "next"} {
		if err := s.appendSeatInquiryRecord(SeatInquiry{SeatID: "dev", Zone: zone.Secure, Answer: v}); err != nil {
			t.Fatal(err)
		}
	}
	rows := s.readSeatInquiriesForSeat(zone.Secure, "dev")
	if len(rows) != 2 || len(rows[0].Answer) != 1200000 || rows[1].Answer != "next" {
		t.Fatal("large record hid history")
	}
}

func TestDockOutputCaseReportAndRedaction(t *testing.T) {
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(store, nil)
	run := ActiveRunInfo{RunID: "case-stream", Zone: zone.Secure, SeatID: "dev", SessionID: "session", CaseID: "CASE-1214", Delegate: "agy"}
	_, finish := s.registerActiveRun(t.Context(), run)
	defer finish()
	s.UpdateActiveRunOutput(run.RunID, "BEGIN Bearer abcdefghijklmnop\n"+strings.Repeat("x", 70000))
	s.UpdateActiveRunUsage(run.RunID, 100000, &port.CacheUsage{LastInputTokens: 100000})
	s.UpdateActiveRunUsage(run.RunID, 130000, &port.CacheUsage{LastInputTokens: 30000})
	report := strings.Repeat("final report\n", 1600)
	if err := s.RecordCaseAgentOutput(zone.Secure, CaseAgentOutputEntry{RunID: run.RunID, CaseID: run.CaseID, SeatID: run.SeatID, Zone: zone.Secure, Status: OutputStatusCompleted, Excerpt: report}); err != nil {
		t.Fatal(err)
	}
	finish()
	rows := s.readCaseOutputEntries(zone.Secure, run.CaseID)
	if len(rows) != 1 || !rows[0].ReportTruncated || s.LoadOutputReport(rows[0], zone.Secure) != strings.TrimSpace(report) {
		t.Fatal("full report missing")
	}
	run.ArchiveBytes = rows[0].ArchiveBytes
	first, err := s.ReadDockOutput(run, zone.Secure, 0, 0)
	if err != nil || !strings.HasPrefix(first.Text, "BEGIN Bearer [REDACTED]") || strings.Contains(first.Text, "abcdefghijklmnop") {
		t.Fatal("unredacted or missing prefix")
	}
	last, err := s.ReadDockOutput(run, zone.Secure, first.Next, first.Total)
	if err != nil || !strings.Contains(last.Text, "[compaction:done]") {
		t.Fatal("missing usage update")
	}
}
