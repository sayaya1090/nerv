// Package sessionstore reads native CLI session stores. SQL, file layout and
// process errors stay here. No error returned to the caller contains native data.
package sessionstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/port"
)

type Conversations struct{}
type OpenCode struct{}

func Local() map[string]port.SessionCatalog {
	return map[string]port.SessionCatalog{"agy": Conversations{}, "opencode": OpenCode{}}
}

var (
	errUnavailable = errors.New("session tool unavailable")
	errMissing     = errors.New("session not found")
	errStorage     = errors.New("session storage failure")
	errBusy        = errors.New("session storage busy")
	errCorrupt     = errors.New("invalid session storage")
	sessionID      = regexp.MustCompile("^[A-Za-z0-9._-]{1,64}$")
)

const summaryFile = "conversation_summaries.db"

func validID(id string) bool { return sessionID.MatchString(id) && id != "." && id != ".." }

func regular(path string) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return errMissing
	}
	if err != nil || !info.Mode().IsRegular() {
		return errStorage
	}
	return nil
}

// Input goes through stdin so session identifiers and SQL do not appear in argv.
func run(ctx context.Context, path, cwd, input string, readonly bool, timeout time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := regular(path); err != nil {
		return nil, err
	}
	bin, err := exec.LookPath("sqlite3")
	if err != nil {
		return nil, errUnavailable
	}
	args := []string{"-batch", "-bail", "-init", os.DevNull, "-json"}
	if readonly {
		args = append(args, "-readonly")
	}
	cmd := exec.CommandContext(ctx, bin, append(args, path)...)
	cmd.Dir = cwd
	cmd.Stdin = strings.NewReader(input + "\n")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		switch {
		case bytes.Contains(stderr.Bytes(), []byte("locked")), bytes.Contains(stderr.Bytes(), []byte("busy")):
			return nil, errBusy
		case bytes.Contains(stderr.Bytes(), []byte("malformed")), bytes.Contains(stderr.Bytes(), []byte("not a database")):
			return nil, errCorrupt
		}
		return nil, errStorage
	}
	return out, nil
}

func readRows[T any](ctx context.Context, root, file, query string) ([]T, error) {
	if !filepath.IsAbs(root) {
		return nil, errStorage
	}
	b, err := run(ctx, filepath.Join(root, file), "", query, true, 1500*time.Millisecond)
	if err != nil {
		return nil, err
	}
	var rows []T
	if len(bytes.TrimSpace(b)) != 0 && json.Unmarshal(b, &rows) != nil {
		return nil, errCorrupt
	}
	return rows, nil
}

type conversation struct {
	ID             string `json:"conversation_id"`
	Title, Preview string
	Updated        string `json:"last_modified_time"`
	URIs           string `json:"workspace_uris"`
}

func (r conversation) session() port.NativeSession {
	title := strings.TrimSpace(r.Title)
	if title == "" {
		title = strings.TrimSpace(r.Preview)
	}
	return port.NativeSession{ID: strings.TrimSpace(r.ID), Title: title, UpdatedAt: strings.TrimSpace(r.Updated), WorkspaceURIs: r.URIs}
}

const active = "parent_conversation_id = '' AND nesting_depth = 0 AND killed = 0"

func (Conversations) List(ctx context.Context, root string) ([]port.NativeSession, error) {
	rows, err := readRows[conversation](ctx, root, summaryFile, "SELECT conversation_id,title,preview,CAST(last_modified_time AS TEXT) AS last_modified_time,workspace_uris FROM conversation_summaries WHERE "+active+" ORDER BY last_modified_time DESC LIMIT 500;")
	if err != nil {
		return nil, err
	}
	out := make([]port.NativeSession, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.session())
	}
	return out, nil
}

func (Conversations) Lookup(ctx context.Context, root, id string) (port.NativeSession, error) {
	if !validID(id) {
		return port.NativeSession{}, errMissing
	}
	rows, err := readRows[conversation](ctx, root, summaryFile, "SELECT conversation_id,CAST(last_modified_time AS TEXT) AS last_modified_time,workspace_uris FROM conversation_summaries WHERE "+active+" AND conversation_id='"+id+"' LIMIT 2;")
	if err != nil {
		return port.NativeSession{}, err
	}
	if len(rows) != 1 || rows[0].ID != id {
		return port.NativeSession{}, errMissing
	}
	return rows[0].session(), nil
}

func (OpenCode) List(ctx context.Context, root string) ([]port.NativeSession, error) {
	type row struct {
		ID, Directory, Title string
		Updated              int64 `json:"time_updated"`
	}
	rows, err := readRows[row](ctx, root, "opencode.db", "SELECT id,directory,title,time_updated FROM session WHERE (parent_id IS NULL OR parent_id = '') AND time_archived IS NULL ORDER BY time_updated DESC LIMIT 500;")
	if err != nil {
		return nil, err
	}
	out := make([]port.NativeSession, 0, len(rows))
	for _, r := range rows {
		var updated string
		if r.Updated > 1_000_000_000_000 {
			updated = time.UnixMilli(r.Updated).UTC().Format(time.RFC3339)
		} else if r.Updated > 0 {
			updated = time.Unix(r.Updated, 0).UTC().Format(time.RFC3339)
		}
		out = append(out, port.NativeSession{ID: strings.TrimSpace(r.ID), Title: strings.TrimSpace(r.Title), Directory: r.Directory, UpdatedAt: updated})
	}
	return out, nil
}
