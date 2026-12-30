package delegate

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Names and digests stay in memory. Two snapshots cannot identify the writer.
type treeEntry struct {
	mode   fs.FileMode
	digest [sha256.Size]byte
}

type readOnlyGuard struct {
	dir     string
	skips   []string
	scope   string
	subdir  string
	started time.Time
	root    fs.FileInfo
	before  map[string]treeEntry
}

func (d *CLIDelegate) watchTree(turn, dir, cwd string, skips []string) (*readOnlyGuard, error) {
	target := "workdir"
	canonical := evalOrAbs(dir)
	for _, repo := range append([]string{d.cfg.RepoRoot}, d.cfg.ExtraRepoRoots...) {
		if repo != "" && evalOrAbs(repo) == canonical {
			target = "configured-repo"
			break
		}
	}
	g := &readOnlyGuard{dir: dir, skips: skips, started: time.Now()}
	if rel, e := filepath.Rel(canonical, evalOrAbs(cwd)); e == nil && rel != "." && filepath.IsLocal(rel) {
		g.subdir = filepath.ToSlash(rel) + "/"
	}
	g.scope = fmt.Sprintf("turn=%s target=%s subdir=%t exclusions=%d", turn, target, g.subdir != "", len(skips))
	var err error
	g.before, g.root, err = g.snapshot()
	if err != nil {
		return nil, g.scanError("pre", err)
	}
	return g, nil
}

// Raw filesystem errors contain potentially sensitive paths.
func (g *readOnlyGuard) scanError(phase string, err error) error {
	reason := "unreadable"
	switch {
	case errors.Is(err, fs.ErrNotExist):
		reason = "missing"
	case errors.Is(err, fs.ErrPermission):
		reason = "permission"
	case errors.Is(err, fs.ErrInvalid):
		reason = "unsupported"
	}
	return fmt.Errorf("read-only tree scan failed: %s phase=%s reason=%s writer=unknown", g.scope, phase, reason)
}

func (g *readOnlyGuard) check(phase string) error {
	if g == nil {
		return nil
	}
	after, root, err := g.snapshot()
	if err != nil {
		return g.scanError(phase, err)
	}
	var added, removed, modified, git, outside int
	// Includes a linked worktree's .git pointer, never the external common dir.
	count := func(name string) {
		if !strings.HasPrefix(name, g.subdir) {
			outside++
		}
		if name == ".git" || strings.HasPrefix(name, ".git/") {
			git++
		}
	}
	for name, old := range g.before {
		if now, ok := after[name]; !ok {
			removed++
		} else if now != old {
			modified++
		} else {
			continue
		}
		count(name)
	}
	for name := range after {
		if _, ok := g.before[name]; !ok {
			added++
			count(name)
		}
	}
	replaced := !os.SameFile(g.root, root)
	if added+removed+modified == 0 && !replaced {
		return nil
	}
	return fmt.Errorf("%w: %s phase=pre..%s root_replaced=%t added=%d removed=%d modified=%d git=%d outside_start=%d writer=unknown scan_start_ms=%d scan_end_ms=%d",
		ErrConsultMutatedTree, g.scope, phase, replaced, added, removed, modified, git, outside, g.started.UnixMilli(), time.Now().UnixMilli())
}

func (g *readOnlyGuard) snapshot() (map[string]treeEntry, fs.FileInfo, error) {
	root, err := os.OpenRoot(g.dir)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	info, err := root.Stat(".")
	if err != nil {
		return nil, nil, err
	}
	files := make(map[string]treeEntry)
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		for _, skip := range g.skips {
			if name == filepath.ToSlash(skip) {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
		}
		if d.IsDir() {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		entry := treeEntry{mode: fi.Mode()}
		path := filepath.FromSlash(name)
		switch {
		case fi.Mode()&fs.ModeSymlink != 0:
			dest, err := root.Readlink(path)
			if err != nil {
				return err
			}
			entry.digest = sha256.Sum256([]byte(dest))
		case fi.Mode().IsRegular():
			f, err := root.Open(path)
			if err != nil {
				return err
			}
			defer f.Close()
			h := sha256.New()
			if _, err = io.Copy(h, f); err != nil {
				return err
			}
			h.Sum(entry.digest[:0])
		default:
			return fs.ErrInvalid
		}
		files[name] = entry
		return nil
	})
	return files, info, err
}
