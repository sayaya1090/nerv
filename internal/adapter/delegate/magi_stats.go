package delegate

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// MagiStats reads only the versioned projection in a NERV-managed workspace
// session. Never discover sessions from a user's MAGI home or open transcripts.
type MagiStats struct{ StateRoot string }

var workspaceSessionName = regexp.MustCompile(`^ws-[a-f0-9]{32}(-r[a-f0-9]{1,8})?$`)
var statID = regexp.MustCompile(`^[a-f0-9]{24}$`)

type magiObservation struct {
	Version               int
	Run, Key, Topic, Area string
	At                    time.Time
	Reused                bool
	Tokens                *int
	EstimatedUSD          *float64 `json:"estimated_usd"`
	Areas, Evidence       []string
	Interrupted           bool
}

func readObservation(dir *os.Root, name string) (magiObservation, bool) {
	var r magiObservation
	if !strings.HasSuffix(name, ".json") || !statID.MatchString(strings.TrimSuffix(name, ".json")) {
		return r, false
	}
	info, err := dir.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return r, false
	}
	f, err := dir.Open(name)
	if err != nil {
		return r, false
	}
	defer f.Close()
	body, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(body) > 4096 || json.Unmarshal(body, &r) != nil || r.Version != 1 || r.Run+".json" != name || !statID.MatchString(r.Key) || !statID.MatchString(r.Topic) || r.Area != "" && !statID.MatchString(r.Area) || len(r.Evidence) > 8 || len(r.Areas) > 16 {
		return r, false
	}
	if r.Tokens != nil && (*r.Tokens < 0 || int64(*r.Tokens) > 1e10) || r.At.IsZero() || r.EstimatedUSD != nil && (r.Tokens == nil || *r.EstimatedUSD < 0 || *r.EstimatedUSD > 1e6) {
		return r, false
	}
	for _, id := range slices.Concat(r.Areas, r.Evidence) {
		if !statID.MatchString(id) {
			return r, false
		}
	}
	return r, true
}

type magiTotal struct {
	row                        port.SpecializedSessionStat
	first                      time.Time
	unknownTokens, unknownCost bool
	cost                       float64
}

func (t *magiTotal) add(r magiObservation) {
	if t.first.IsZero() || r.At.Before(t.first) {
		t.first = r.At
		t.row.Topic = "MAGI " + r.Topic[:12]
	}
	t.row.RunCount++
	if r.Interrupted {
		t.row.InterruptedCount++
	}
	if r.Reused {
		t.row.ReuseCount++
	} else {
		t.row.CreationCount++
	}
	if r.Tokens == nil {
		t.unknownTokens = true
	} else {
		t.row.TokensUsed += *r.Tokens
	}
	if r.EstimatedUSD == nil {
		t.unknownCost = true
	} else {
		t.cost += *r.EstimatedUSD
	}
	if r.Area != "" {
		r.Areas = append(r.Areas, r.Area)
	}
	if len(r.Areas) > 0 {
		t.row.AreaRuns = append(t.row.AreaRuns, port.SpecializedAreaRun{Areas: r.Areas, Reused: r.Reused, Interrupted: r.Interrupted})
	}
	for _, id := range r.Areas {
		if len(t.row.Areas) < 64 && !slices.Contains(t.row.Areas, id) {
			t.row.Areas = append(t.row.Areas, id)
		}
	}
	for _, id := range r.Evidence {
		if len(t.row.EvidenceRefs) >= 8 {
			break
		}
		t.row.EvidenceRefs = append(t.row.EvidenceRefs, "magi://evidence/"+id)
	}
}

// Reject directory links between seats even when both are under StateRoot.
func statDir(parent *os.Root, parts ...string) (*os.Root, error) {
	cur := parent
	for _, part := range parts {
		info, err := cur.Lstat(part)
		if err == nil && !info.IsDir() {
			err = os.ErrInvalid
		}
		var next *os.Root
		if err == nil {
			next, err = cur.OpenRoot(part)
		}
		if cur != parent {
			cur.Close()
		}
		if err != nil {
			return nil, err
		}
		cur = next
	}
	return cur, nil
}

func (m MagiStats) ListSpecializedSessionStats(ctx context.Context, z zone.Zone, ws string, seats []string, since, until time.Time) ([]port.SpecializedSessionStat, error) {
	if !z.Valid() || ws == "" || m.StateRoot == "" || len(seats) == 0 || !since.Before(until) {
		return nil, errors.New("missing MAGI statistics scope")
	}
	root, err := os.OpenRoot(m.StateRoot)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	totals := map[string]*magiTotal{}
	seen := map[string]bool{}
	supported := false
	for _, seat := range seats {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if safeSessionPathSegment(seat) == "" {
			continue
		}
		home, err := statDir(root, "session-homes", string(z), "magi-"+safeSessionPathSegment(seat))
		if err != nil {
			continue
		}
		sessions, err := fs.ReadDir(home.FS(), ".")
		if err != nil {
			home.Close()
			continue
		}
		primary := workspace.SeatSessionID(ws, seat)
		for _, s := range sessions {
			if !s.IsDir() || !strings.HasPrefix(s.Name(), primary) || !workspaceSessionName.MatchString(s.Name()) {
				continue
			}
			dir, err := statDir(home, s.Name(), ".magi-data", "reader-stats-v1")
			if err != nil {
				continue
			}
			files, err := fs.ReadDir(dir.FS(), ".")
			if err == nil {
				supported = true
			}
			for _, file := range files {
				if err := ctx.Err(); err != nil {
					dir.Close()
					home.Close()
					return nil, err
				}
				r, ok := readObservation(dir, file.Name())
				if !ok || r.At.Before(since) || !r.At.Before(until) || seen[seat+":"+r.Run] {
					continue
				}
				seen[seat+":"+r.Run] = true
				key := seat + ":" + r.Key
				if totals[key] == nil {
					totals[key] = &magiTotal{row: port.SpecializedSessionStat{Harness: "magi", SeatID: seat, SessionKey: r.Key}}
				}
				totals[key].add(r)
			}
			dir.Close()
		}
		home.Close()
	}
	if !supported {
		return nil, errors.New("MAGI statistics unavailable")
	}
	out := make([]port.SpecializedSessionStat, 0, len(totals))
	for _, t := range totals {
		if t.unknownTokens {
			t.row.TokensUsed = 0
		}
		if !t.unknownCost {
			t.row.CostUSD = &t.cost
		}
		slices.Sort(t.row.Areas)
		labels := []string{}
		for _, id := range t.row.Areas[:min(3, len(t.row.Areas))] {
			labels = append(labels, "area-"+id[:12])
		}
		if extra := len(t.row.Areas) - len(labels); extra > 0 {
			labels = append(labels, "+"+strconv.Itoa(extra))
		}
		t.row.Scope = strings.Join(labels, ", ")
		out = append(out, t.row)
	}
	slices.SortFunc(out, func(a, b port.SpecializedSessionStat) int {
		return strings.Compare(a.SeatID+":"+a.SessionKey, b.SeatID+":"+b.SessionKey)
	})
	return out, nil
}
