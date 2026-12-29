package app

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

// Keep streams under the same sandbox and zone boundary as inquiry history.
// No caller-supplied identifier becomes a path component.
func (s *Service) dockOutputPath(run ActiveRunInfo) string {
	session := run.SessionID
	// Case history normalizes an unspecified session to "default".
	if run.CaseID != "" && session == "" {
		session = "default"
	}
	key, _ := json.Marshal([]string{run.WorkspaceID, run.SeatID, session, run.CaseID, run.RunID})
	return filepath.Join(s.stateRoot, "seat-inquiries", string(run.Zone), "streams", sha256Hex(key)+".log")
}

// Called under activeRunsMu with the redacted, normalized old window + new text.
// ArchiveBytes is zero before rollover and negative on a storage failure.
// Usually only the new chunk is written. Compaction or cross-chunk redaction
// can replace part of the previous window, never the already evicted prefix.
func (s *Service) updateDockOutput(run *ActiveRunInfo, combined string) {
	old := run.LatestOutput
	run.LatestOutput = trimUTF8TailOnLineBoundary(combined, maxLiveRunOutputBytes)
	if run.ArchiveBytes < 0 || (run.ArchiveBytes == 0 && len(combined) <= maxLiveRunOutputBytes) {
		return
	}
	previous := run.ArchiveBytes
	run.ArchiveBytes = -1
	if s.stateRoot == "" || !run.Zone.Valid() || run.RunID == "" {
		return
	}
	path := s.dockOutputPath(*run)
	flags := os.O_WRONLY
	var offset int64
	if previous == 0 {
		if os.MkdirAll(filepath.Dir(path), 0700) != nil {
			return
		}
		flags |= os.O_CREATE | os.O_EXCL
	} else if strings.HasPrefix(combined, old) {
		offset = previous
		combined = combined[len(old):]
	} else {
		offset = previous - int64(len(old))
	}
	f, err := os.OpenFile(path, flags, 0600)
	if err != nil {
		return
	}
	n, err := f.WriteAt([]byte(combined), offset)
	size := offset + int64(n)
	if err == nil && size < previous {
		err = f.Truncate(size)
	}
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return
	}
	run.ArchiveBytes = size
}

type DockOutputPage struct {
	Text  string `json:"text"`
	Next  int64  `json:"next"`
	Total int64  `json:"total"`
}

// ReadDockOutput reads only a server-projected, visible turn. The client may
// cap subsequent reads at the initial snapshot size while the stream grows.
func (s *Service) ReadDockOutput(run ActiveRunInfo, reader zone.Zone, offset, total int64) (DockOutputPage, error) {
	var page DockOutputPage
	if total == 0 {
		total = run.ArchiveBytes
	}
	if s.stateRoot == "" || !run.Zone.Valid() || !zone.CanFlowDirect(run.Zone, reader) || offset < 0 || offset >= total || total > run.ArchiveBytes {
		return page, os.ErrNotExist
	}
	f, err := os.Open(s.dockOutputPath(run))
	if err != nil {
		return page, err
	}
	defer f.Close()
	buf := make([]byte, min(total-offset, maxLiveRunOutputBytes))
	if _, err = io.ReadFull(io.NewSectionReader(f, offset, int64(len(buf))), buf); err != nil {
		return page, err
	}
	if offset+int64(len(buf)) < total {
		start := len(buf) - 1
		for start > 0 && !utf8.RuneStart(buf[start]) {
			start--
		}
		if !utf8.FullRune(buf[start:]) {
			buf = buf[:start]
		}
	}
	if len(buf) == 0 || !utf8.Valid(buf) {
		return page, errors.New("invalid output boundary")
	}
	return DockOutputPage{Text: string(buf), Next: offset + int64(len(buf)), Total: total}, nil
}
