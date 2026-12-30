package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/port"
)

// Never put inaccessible repository names, issue numbers or API errors into the event.
type issueSnapshot struct {
	Key      string   `json:"key"`
	Parents  []string `json:"blocked_by"`
	Children []string `json:"blocking"`
	Unknown  bool     `json:"unknown"`
}
type issueBinding struct{ Key, Connector, Repo, Workspace, Case, Ref string }

func issueKey(connector, ref string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(connector+"\x00"+strings.ToLower(ref))))
}
func issueKeys(connector string, refs []string) []string {
	keys := make([]string, 0, len(refs))
	for _, ref := range refs {
		keys = append(keys, issueKey(connector, ref))
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

// Project bindings from the same zone ledger as manual edits. New case links
// change the graph even if GitHub has not changed since the last poll.
func (l *dependencyLog) applyIssues(events []ledger.Event) error {
	copied := false
	for _, e := range events {
		switch e.Type {
		case ledger.IssueOpened, ledger.IssueUpdated, ledger.IssueDependenciesUpdated:
		default:
			continue
		}
		if !copied {
			l.links = maps.Clone(l.links)
			l.snapshots = maps.Clone(l.snapshots)
			if l.links == nil {
				l.links = map[string]issueBinding{}
				l.snapshots = map[string]issueSnapshot{}
			}
			copied = true
		}
		if e.Type == ledger.IssueDependenciesUpdated {
			var v issueSnapshot
			if err := json.Unmarshal(e.Data, &v); err != nil {
				return err
			}
			l.snapshots[v.Key] = v
			l.externalSeq = e.Seq
			continue
		}
		var i delivery.Issue
		if err := json.Unmarshal(e.Data, &i); err != nil {
			return err
		}
		b := issueBinding{}
		if i.SourceConnector != "" && strings.HasPrefix(i.ExternalRef, "github:") && !slices.Contains(i.ExternalPRRefs, i.ExternalRef) {
			if i.SourceRepo == "" {
				setIssueSource(&i, i.SourceConnector)
			}
			b = issueBinding{Key: issueKey(i.SourceConnector, i.ExternalRef), Connector: i.SourceConnector, Repo: i.SourceRepo, Workspace: i.WorkspaceID, Case: i.ActiveCaseID, Ref: i.ExternalRef}
		}
		if l.links[i.IssueID] != b {
			l.externalSeq = e.Seq
			if b.Key == "" {
				delete(l.links, i.IssueID)
			} else {
				l.links[i.IssueID] = b
			}
		}
	}
	return nil
}

func (s *Service) syncIssueDependencies(ctx context.Context, conn port.ExternalConnector, incoming []port.ExternalIssueEnvelope, fetchFailed bool) error {
	reader, ok := conn.(port.IssueDependencyReader)
	if !ok || conn.Provider() != "github" {
		return nil
	}
	s.dependencies.syncMu.Lock()
	defer s.dependencies.syncMu.Unlock()
	// Record an unavailable result even when the provider exhausted the request deadline.
	readCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	l, err := s.dependencyLog(readCtx, conn.Zone())
	if err != nil {
		return err
	}
	// Rotate even on empty incremental pulls. New issues have no trusted
	// snapshot until both endpoints have been read.
	refs := map[string]bool{}
	for _, b := range l.links {
		if b.Connector == conn.Name() && strings.EqualFold(b.Repo, conn.Target()) {
			refs[b.Ref] = true
		}
	}
	pending := map[string]bool{}
	for _, i := range incoming {
		if refs[i.ExternalRef] {
			pending[i.ExternalRef] = true
		}
	}
	if fetchFailed {
		pending = refs
	} else {
		for _, ref := range s.nextIssueBackfill("dependencies:"+conn.Name(), slices.Collect(maps.Keys(refs))) {
			pending[ref] = true
		}
	}
	var changes []ledger.Event
	for _, ref := range slices.Sorted(maps.Keys(pending)) {
		key := issueKey(conn.Name(), ref)
		prev := l.snapshots[key]
		v := prev
		v.Key = key
		v.Unknown = true
		if !fetchFailed && ctx.Err() == nil {
			deps, readErr := reader.FetchIssueDependencies(ctx, ref)
			if readErr == nil {
				v.Unknown = false
				v.Parents = issueKeys(conn.Name(), deps.BlockedBy)
				v.Children = issueKeys(conn.Name(), deps.Blocking)
			}
		}
		if prev.Key != "" && v.Unknown == prev.Unknown && slices.Equal(v.Parents, prev.Parents) && slices.Equal(v.Children, prev.Children) {
			continue
		}
		data, _ := json.Marshal(v)
		changes = append(changes, ledger.Event{Type: ledger.IssueDependenciesUpdated, Zone: conn.Zone(), TS: time.Now().UTC(), Actor: ledger.Actor{Kind: "connector", ID: conn.Name()}, Data: data})
	}
	if len(changes) == 0 {
		return ctx.Err()
	}
	// Publish both directions together, never expose a half-refreshed batch.
	s.proposalMu.Lock()
	defer s.proposalMu.Unlock()
	persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, err = s.store.AppendGlobal(persist, conn.Zone(), changes...); err != nil {
		return err
	}
	return ctx.Err()
}
