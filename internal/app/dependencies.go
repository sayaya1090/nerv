package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type DependencyEdit struct {
	Prerequisites []string `json:"prerequisite_cases"`
	Revision      string   `json:"expected_revision"`
	Preview       bool     `json:"preview"`
}
type DependencyChange struct {
	ID        string    `json:"case_id"`
	Workspace string    `json:"workspace_id"`
	Parents   []string  `json:"prerequisite_cases"`
	At        time.Time `json:"at"`
}
type DependencyEdge struct {
	Sources []string `json:"sources"`
	From    string   `json:"from"`
	To      string   `json:"to"`
}
type DependencyPath struct {
	IDs    []string `json:"case_ids"`
	Reason string   `json:"reason"`
}
type DependencyGraph struct {
	Cycle      []string           `json:"cycle,omitempty"`
	ID         string             `json:"case_id"`
	Revision   string             `json:"revision"`
	Parents    []string           `json:"prerequisite_cases"`
	Waiting    bool               `json:"waiting"`
	Remaining  int                `json:"remaining"`
	AutoResume bool               `json:"auto_resume"`
	Nodes      []DependencyNode   `json:"nodes"`
	Edges      []DependencyEdge   `json:"edges"`
	Affected   []string           `json:"affected_cases"`
	History    []DependencyChange `json:"history"`
	Paths      []DependencyPath   `json:"blocking_paths"`
}

// A single zone ledger CAS serializes edits even across different case IDs.
type dependencyCache struct {
	syncMu sync.Mutex
	mu     sync.Mutex
	zones  map[zone.Zone]dependencyLog
}
type dependencyLog struct {
	links       map[string]issueBinding
	snapshots   map[string]issueSnapshot
	externalSeq int64
	seq         int64
	changes     []DependencyChange
}

func (s *Service) dependencyLog(ctx context.Context, z zone.Zone) (dependencyLog, error) {
	cache := &s.dependencies
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.zones == nil {
		cache.zones = map[zone.Zone]dependencyLog{}
	}
	l := cache.zones[z]
	events, err := s.store.ReadGlobal(ctx, z, z, l.seq)
	if err != nil {
		return dependencyLog{}, err
	}
	if err := l.applyIssues(events); err != nil {
		return dependencyLog{}, err
	}
	for _, e := range events {
		l.seq = e.Seq
		if e.Type != ledger.CaseDependenciesUpdated {
			continue
		}
		var v DependencyChange
		if json.Unmarshal(e.Data, &v) != nil || v.ID == "" || v.ID != e.CaseID || v.Parents == nil {
			return dependencyLog{}, errors.New("invalid dependency event")
		}
		v.At = e.TS
		l.changes = append(l.changes, v)
	}
	cache.zones[z] = l
	return l, nil
}

type dependencySet map[string][]string

func (l dependencyLog) scope(ws string) (dependencySet, string) {
	d := dependencySet{}
	var rev int
	for i, e := range l.changes {
		if e.Workspace == ws {
			d[e.ID] = e.Parents
			rev = i + 1
		}
	}
	return d, fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprint(ws, "/", rev, "/", l.externalSeq))))
}

func (d dependencySet) reverse() dependencySet {
	r := dependencySet{}
	for id, ps := range d {
		for _, p := range ps {
			r[p] = append(r[p], id)
		}
	}
	return r
}

// Remember one shortest path per ancestor, bounding diamond fan-out.
func (d dependencySet) walk(roots []string) map[string]string {
	seen := map[string]string{}
	q := slices.Clone(roots)
	for _, id := range roots {
		seen[id] = ""
	}
	for len(q) > 0 {
		id := q[0]
		q = q[1:]
		for _, p := range d[id] {
			if _, ok := seen[p]; !ok {
				seen[p] = id
				q = append(q, p)
			}
		}
	}
	return seen
}

func (s *Service) scopedDependency(ctx context.Context, z zone.Zone, ws, id string) *caseflow.Case {
	c, err := s.LoadCase(ctx, id)
	if err != nil || c == nil || c.Zone != z || c.WorkspaceID != ws || c.ParentCase != "" || c.RemoteHandoff != nil {
		return nil
	}
	return c
}

var ErrDependencyScope = errors.New("case_unavailable")
var ErrDependencyConflict = errors.New("revision_conflict")

func (s *Service) Dependencies(ctx context.Context, z zone.Zone, ws, id string, roots []string, edit *DependencyEdit) (DependencyGraph, error) {
	return s.caseDependencies(ctx, false, z, ws, id, roots, edit)
}
func (s *Service) caseDependencies(ctx context.Context, approvedSplit bool, z zone.Zone, ws, id string, roots []string, edit *DependencyEdit) (DependencyGraph, error) {
	g := DependencyGraph{ID: id, Parents: []string{}, Nodes: []DependencyNode{}, Edges: []DependencyEdge{}, Affected: []string{}, History: []DependencyChange{}, Paths: []DependencyPath{}}
	l, err := s.dependencyLog(ctx, z)
	if err != nil {
		return g, err
	}
	manual, rev := l.scope(ws)
	projection := s.projectDependencies(ctx, l, z, ws, manual)
	d := projection.all
	g.Revision = rev
	lookup := func(k string) *caseflow.Case {
		if authorizeWork(ctx, ws, k) != nil {
			return nil
		}
		return s.scopedDependency(ctx, z, ws, k)
	}
	if id != "" {
		c := lookup(id)
		if c == nil {
			return g, ErrDependencyScope
		}
		roots = []string{id}
		if edit != nil {
			for _, old := range manual[id] {
				if lookup(old) == nil {
					return g, ErrDependencyScope
				}
			}
			if edit.Revision != rev {
				return g, ErrDependencyConflict
			}
			if part := c.SplitPart(); part != nil {
				for _, required := range part.DependsOn {
					if !slices.Contains(edit.Prerequisites, required) {
						return g, errors.New("approved split dependency required")
					}
				}
			}
			if !approvedSplit {
				switch c.State {
				case caseflow.Investigating, caseflow.Coordinating, caseflow.Triage, caseflow.AtRisk, caseflow.PactDrafted, caseflow.BlockedOnDecision:
				default:
					return g, errors.New("case_not_editable")
				}
			}
			if edit.Prerequisites == nil {
				return g, errors.New("missing_prerequisites")
			}
			seen := map[string]bool{}
			for _, p := range edit.Prerequisites {
				if seen[p] {
					return g, errors.New("duplicate")
				}

				if lookup(p) == nil {
					return g, ErrDependencyScope
				}
				seen[p] = true
			}
			paths := d.walk(edit.Prerequisites)
			if _, cycle := paths[id]; cycle {
				for k := id; k != ""; k = paths[k] {
					if lookup(k) == nil {
						return DependencyGraph{}, ErrDependencyScope
					}
					g.Cycle = append(g.Cycle, k)
				}
				g.Cycle = append(g.Cycle, id)
				return g, errors.New("cycle")
			}
			manual[id] = edit.Prerequisites
			projection = s.projectDependencies(ctx, l, z, ws, manual)
			d = projection.all
		}
		_, events, err := s.LoadCaseWithEvents(ctx, id)
		if err != nil {
			return g, err
		}
		g.AutoResume = dependencyWait(events) != 0 && s.resumableDependency(ctx, c, events)
		for _, h := range l.changes {
			if h.Workspace != ws || h.ID != id {
				continue
			}
			h.Parents = slices.DeleteFunc(slices.Clone(h.Parents), func(p string) bool { return lookup(p) == nil })
			g.History = append(g.History, h)
		}
	}
	up := d.walk(roots)
	var down map[string]string
	if id != "" {
		down = d.reverse().walk(roots)
	}
	visible := map[string]bool{}
	// Show the other inputs at joins reached through a successor.
	allRoots := slices.Clone(roots)
	for k := range down {
		allRoots = append(allRoots, k)
	}
	var ids []string
	for k := range d.walk(allRoots) {
		ids = append(ids, k)
	}
	slices.Sort(ids)
	for _, k := range ids {
		c := lookup(k)
		if c == nil {
			if _, ok := up[k]; ok {
				g.Waiting = true
			}
			continue
		}
		visible[k] = true
		node := s.dependencyNode(ctx, c)
		node.DependencyStatus = projection.status[k]
		node.InRelease = id == "" && slices.Contains(roots, k)
		g.Nodes = append(g.Nodes, node)
		if _, ok := down[k]; ok && k != id {
			g.Affected = append(g.Affected, k)
		}
	}
	for _, n := range g.Nodes {
		for _, p := range d[n.ID] {
			if visible[p] {
				g.Edges = append(g.Edges, DependencyEdge{From: p, To: n.ID, Sources: projection.sources(n.ID, p)})
				if n.ID == id && slices.Contains(manual[id], p) {
					g.Parents = append(g.Parents, p)
				}
			}
		}
	}
	for _, root := range roots {
		paths := d.walk([]string{root})
		for _, n := range g.Nodes {
			if _, ok := paths[n.ID]; !ok {
				continue
			}
			if n.pending() > 0 {
				path := DependencyPath{Reason: n.Block}
				for k := n.ID; k != ""; k = paths[k] {
					if !visible[k] {
						path.IDs = nil
						break
					}
					path.IDs = append(path.IDs, k)
				}
				if len(path.IDs) > 0 {
					g.Paths = append(g.Paths, path)
					g.Remaining += n.pending() - 1
				}
			}
			if n.ID == root || n.Satisfied {
				continue
			}
			path := DependencyPath{Reason: n.Reason}
			for k := n.ID; k != ""; k = paths[k] {
				if !visible[k] {
					path.IDs = nil
					break
				}
				path.IDs = append(path.IDs, k)
			}
			if len(path.IDs) > 0 {
				g.Paths = append(g.Paths, path)
			}
		}
	}
	g.Remaining += len(g.Paths)
	if g.Waiting {
		g.Remaining++
	}
	g.Waiting = g.Remaining > 0
	if id != "" && edit != nil && !edit.Preview {
		// Keep network reads outside the workspace assignment lock.
		s.proposalMu.Lock()
		defer s.proposalMu.Unlock()
		fresh := lookup(id)
		if fresh == nil {
			return g, ErrDependencyScope
		}
		for _, n := range g.Nodes {
			if n.ID == id && fresh.State != n.State {
				return g, ErrDependencyConflict
			}
		}
		for _, p := range edit.Prerequisites {
			if lookup(p) == nil {
				return g, ErrDependencyScope
			}
		}
		v := DependencyChange{ID: id, Workspace: ws, Parents: slices.Clone(edit.Prerequisites), At: time.Now().UTC()}
		data, _ := json.Marshal(v)
		cas, ok := s.store.(port.ConditionalLedgerStore)
		if !ok {
			return DependencyGraph{}, errors.New("conditional ledger unavailable")
		}
		_, err = cas.AppendGlobalIfSeq(ctx, z, l.seq, ledger.Event{Type: ledger.CaseDependenciesUpdated, CaseID: id, Zone: z, TS: v.At, Actor: ledger.Actor{Kind: "manager", ID: "dependencies"}, Data: data})
		if errors.Is(err, port.ErrLedgerSeqConflict) {
			return DependencyGraph{}, ErrDependencyConflict
		}
		if err != nil {
			return DependencyGraph{}, err
		}
		g.History = append(g.History, v)
		l.changes = append(slices.Clone(l.changes), v)
		_, g.Revision = l.scope(ws)
	}
	return g, nil
}
