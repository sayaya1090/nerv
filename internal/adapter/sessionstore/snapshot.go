package sessionstore

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/port"
)

const transferTimeout = 5 * time.Second

// Create the snapshot in a private directory. A fixed relative name avoids
// sqlite dot-command quoting, including for parent paths containing quotes.
func snapshot(ctx context.Context, src, tmp string, legacy bool) error {
	ctx, cancel := context.WithTimeout(ctx, transferTimeout)
	defer cancel()
	path := filepath.Join(tmp, "snapshot")
	if legacy {
		in, err := os.Open(src)
		if err != nil {
			return errStorage
		}
		defer in.Close()
		out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return errStorage
		}
		_, err = io.Copy(out, in)
		if closeErr := out.Close(); err != nil || closeErr != nil {
			return errStorage
		}
		return ctx.Err()
	}
	b, err := run(ctx, src, tmp, ".timeout 1000\nPRAGMA quick_check;", true, transferTimeout)
	if err != nil {
		return err
	}
	var checks []map[string]string
	if json.Unmarshal(b, &checks) != nil || len(checks) != 1 || checks[0]["quick_check"] != "ok" {
		return errCorrupt
	}
	if _, err = run(ctx, src, tmp, ".timeout 3000\n.backup snapshot", true, transferTimeout); err != nil {
		return err
	}
	if os.Chmod(path, 0600) != nil {
		return errStorage
	}
	return nil
}

func dirOK(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir()
}

// The source is attached read-only. Only allowlisted column names enter the
// statement, including when older catalogs lack optional fields.
func importSummary(ctx context.Context, root, dst string, row port.NativeSession) error {
	cols, err := readRows[struct{ Name string }](ctx, root, summaryFile, "PRAGMA table_info(conversation_summaries);")
	if err != nil {
		return err
	}
	present := map[string]bool{}
	for _, c := range cols {
		present[c.Name] = true
	}
	names := []string{"conversation_id", "title", "preview", "last_modified_time", "workspace_uris", "parent_conversation_id", "nesting_depth", "killed", "last_user_input_time"}
	values := append([]string(nil), names...)
	if !present["last_user_input_time"] {
		values[len(values)-1] = "last_modified_time"
	}
	for _, name := range []string{"step_count", "status", "source", "project_id", "agent_name", "battle_id", "winning_conversation_id", "not_fully_idle", "last_user_input_step_index", "app_data_dir", "raw_summary", "group_id"} {
		if present[name] {
			names = append(names, name)
			values = append(values, name)
		}
	}
	uri := (&url.URL{Scheme: "file", Path: filepath.ToSlash(filepath.Join(root, summaryFile)), RawQuery: "mode=ro"}).String()
	// Check scope again inside the transaction. A changed, missing or ambiguous
	// source must roll back before the session can be bound.
	match := "conversation_id='" + row.ID + "' AND " + active + " AND workspace_uris=CAST(X'" + hex.EncodeToString([]byte(row.WorkspaceURIs)) + "' AS TEXT)"
	sql := ".timeout 3000\nATTACH DATABASE '" + strings.ReplaceAll(uri, "'", "''") + "' AS srcdb;\nBEGIN;\n" + summarySchema +
		"CREATE TEMP TABLE guard(n INTEGER CHECK(n=1));" +
		"INSERT INTO guard SELECT count(*) FROM srcdb.conversation_summaries WHERE " + match + ";" +
		"INSERT OR IGNORE INTO main.conversation_summaries (" + strings.Join(names, ",") + ") SELECT " + strings.Join(values, ",") + " FROM srcdb.conversation_summaries WHERE " + match + ";" +
		"INSERT INTO guard SELECT count(*) FROM main.conversation_summaries WHERE " + match + ";COMMIT;"
	if err := regular(dst); errors.Is(err, errMissing) {
		f, e := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil || f.Close() != nil {
			return errStorage
		}
	} else if err != nil {
		return err
	}
	_, err = run(ctx, dst, "", sql, false, transferTimeout)
	return err
}

func (Conversations) ImportSnapshot(ctx context.Context, root, home string, row port.NativeSession) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validID(row.ID) || row.WorkspaceURIs == "" || !filepath.IsAbs(root) || !filepath.IsAbs(home) {
		return errStorage
	}
	source := filepath.Join(root, "conversations")
	if !dirOK(source) {
		return errMissing
	}
	name := row.ID + ".db"
	legacy := false
	if errors.Is(regular(filepath.Join(source, name)), errMissing) {
		legacy = true
		name = row.ID + ".pb"
	}
	src := filepath.Join(source, name)
	if err := regular(src); err != nil {
		return err
	}
	local := filepath.Join(home, ".gemini", "antigravity-cli")
	if filepath.Clean(root) == local {
		return errStorage
	}
	if err := os.MkdirAll(home, 0700); err != nil || !dirOK(home) {
		return errStorage
	}
	dir := home
	for _, part := range []string{".gemini", "antigravity-cli", "conversations"} {
		dir = filepath.Join(dir, part)
		if err := os.Mkdir(dir, 0700); (err != nil && !os.IsExist(err)) || !dirOK(dir) {
			return errStorage
		}
	}
	// Reject aliases of the original store, including hard-linked files.
	for _, pair := range [][2]string{{source, dir}, {src, filepath.Join(dir, name)}, {filepath.Join(root, summaryFile), filepath.Join(local, summaryFile)}} {
		a, err := os.Stat(pair[0])
		if err != nil {
			return errStorage
		}
		if b, err := os.Stat(pair[1]); err == nil && os.SameFile(a, b) {
			return errStorage
		}
	}
	dst := filepath.Join(dir, name)
	var pending string
	if err := regular(dst); errors.Is(err, errMissing) {
		tmp, err := os.MkdirTemp(dir, ".import-")
		if err != nil {
			return errStorage
		}
		defer os.RemoveAll(tmp)
		if err = snapshot(ctx, src, tmp, legacy); err != nil {
			return err
		}
		pending = filepath.Join(tmp, "snapshot")
	} else if err != nil {
		return err
	}
	if legacy {
		current, err := (Conversations{}).Lookup(ctx, root, row.ID)
		if err != nil {
			return err
		}
		if current.WorkspaceURIs != row.WorkspaceURIs {
			return errStorage
		}
	} else {
		if err := importSummary(ctx, root, filepath.Join(local, summaryFile), row); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Publish last and never replace a concurrent continuation. The committed
	// summary is idempotent if a process stops before this link or binding.
	if pending != "" && os.Link(pending, dst) != nil {
		return errStorage
	}
	return nil
}
