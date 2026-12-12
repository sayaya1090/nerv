package delegate

import (
	"bufio"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/port"
)

// MAGI's Claude Code children can flush their own accounting even when the
// enclosing daemon emits an empty turn.finished after a provider error. The
// caller holds the exclusive session-home lock for the duration of the turn.
type claudeTranscriptWindow struct {
	home    *os.Root
	offsets map[string]int64
	started time.Time
}

func startClaudeTranscriptWindow(home string) *claudeTranscriptWindow {
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil
	}
	w := &claudeTranscriptWindow{home: root, offsets: map[string]int64{}, started: time.Now().UTC().Truncate(time.Millisecond)}
	w.files(func(path string, size int64) { w.offsets[path] = size })
	return w
}

func (w *claudeTranscriptWindow) files(visit func(string, int64)) {
	_ = fs.WalkDir(w.home.FS(), ".claude/projects", func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() && strings.HasSuffix(path, ".jsonl") {
			if info, e := d.Info(); e == nil {
				visit(path, info.Size())
			}
		}
		return nil
	})
}

func (w *claudeTranscriptWindow) usage() (int, *port.CacheUsage) {
	type sample struct {
		at                  time.Time
		input, output, read int
		cacheKnown          bool
	}
	requests := map[string]sample{}
	w.files(func(path string, size int64) {
		offset := w.offsets[path]
		if size <= offset {
			return
		}
		f, err := w.home.Open(filepath.FromSlash(path))
		if err != nil {
			return
		}
		defer f.Close()
		sc := bufio.NewScanner(io.NewSectionReader(f, offset, size-offset))
		sc.Buffer(make([]byte, 4096), maxDelegateCaptureBytes)
		for sc.Scan() {
			var row struct {
				Type, RequestID string
				Timestamp       time.Time
				Message         struct {
					ID    string
					Usage struct {
						Input    int  `json:"input_tokens"`
						Output   int  `json:"output_tokens"`
						Creation int  `json:"cache_creation_input_tokens"`
						Read     *int `json:"cache_read_input_tokens"`
					}
				}
			}
			if json.Unmarshal(sc.Bytes(), &row) != nil || row.Type != "assistant" || row.Timestamp.Before(w.started) {
				continue
			}
			id := row.RequestID
			if id == "" {
				id = row.Message.ID
			}
			u := row.Message.Usage
			s := sample{at: row.Timestamp, input: u.Input + u.Creation, output: u.Output}
			if u.Read != nil {
				s.cacheKnown = true
				s.read = *u.Read
				s.input += s.read
			}
			if id != "" && s.input+s.output > 0 && !s.at.Before(requests[id].at) {
				requests[id] = s
			}
		}
	})
	var total port.CacheUsage
	var last time.Time
	cacheKnown := true
	for _, s := range requests {
		total.InputTokens += s.input
		total.OutputTokens += s.output
		total.ReadTokens += s.read
		cacheKnown = cacheKnown && s.cacheKnown
		if s.at.After(last) || (s.at.Equal(last) && s.input > total.LastInputTokens) {
			last = s.at
			total.LastInputTokens = s.input
		}
	}
	tokens := total.InputTokens + total.OutputTokens
	if tokens == 0 || !cacheKnown {
		return tokens, nil
	}
	return tokens, &total
}
