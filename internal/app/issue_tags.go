package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var httpIssueCode = regexp.MustCompile(`(?i)\bHTTP(?:/[0-9.]+)?(?:[ \t]+status(?:[ \t]+code)?)?[ \t:=]+([45][0-9]{2})\b`)
var systemIssueCode = regexp.MustCompile(`\b(?:EACCES|ENOENT|EEXIST|ECONNREFUSED|ECONNRESET|EPERM|ENOSPC|EPIPE|ETIMEDOUT|ENOTFOUND|EADDRINUSE|EHOSTUNREACH|ERR_[A-Z0-9_]+)\b`)
var issueLinks = regexp.MustCompile(`(!?)\[[^\]\n]*\]\(([^\s)]+)\)|https?://[^\s<>)\]]+`)

func taggedFile(name string, image bool) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif":
		return "image"
	case ".log", ".jsonl":
		return "log"
	}
	if image {
		return "image"
	}
	return ""
}

func observedIssueTags(text string, ei port.ExternalIssueEnvelope) delivery.IssueTags {
	tags := delivery.IssueTags{Labels: mergeUniqueStrings(nil, ei.Labels)}
	var codes, attachments []string
	for _, m := range httpIssueCode.FindAllStringSubmatch(text, -1) {
		codes = append(codes, "HTTP "+m[1])
	}
	codes = append(codes, systemIssueCode.FindAllString(text, -1)...)
	for _, name := range ei.Attachments {
		if tag := taggedFile(name, false); tag != "" {
			attachments = append(attachments, tag)
		}
	}
	for _, m := range issueLinks.FindAllStringSubmatch(text, -1) {
		raw := m[2]
		if raw == "" {
			raw = strings.TrimRight(m[0], ".,;")
		}
		u, err := url.Parse(raw)
		if err != nil {
			continue
		}
		if tag := taggedFile(u.Path, m[1] == "!"); tag != "" {
			attachments = append(attachments, tag)
		}
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if (u.Hostname() == "github.com" || u.Hostname() == "gitlab.com") && len(parts) == 2 && parts[0] != "user-attachments" {
			attachments = append(attachments, "repository_link")
		}
	}
	tags.ErrorCodes = mergeUniqueStrings(nil, codes)
	tags.Attachments = mergeUniqueStrings(nil, attachments)
	return tags
}

func sourceIssueTime(raw string) string {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999-0700", "2006-01-02 15:04:05 MST"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC().Format(time.RFC3339Nano)
		}
	}
	return ""
}

func setIssueSource(iss *delivery.Issue, connectorName string) {
	iss.SourceConnector = connectorName
	provider, ref, _ := strings.Cut(iss.ExternalRef, ":")
	if provider == "github" || provider == "gitlab" {
		if cut := strings.LastIndexAny(ref, "#!"); cut > 0 {
			iss.SourceRepo = ref[:cut]
		}
	}
}

func issueCommentsText(comments []delivery.IssueComment) string {
	if len(comments) == 0 {
		return ""
	}
	var b strings.Builder
	for _, c := range comments {
		if body := strings.TrimSpace(c.Body); body != "" {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			if c.Author != "" {
				b.WriteString(c.Author)
				b.WriteString(": ")
			}
			b.WriteString(body)
		}
	}
	return b.String()
}

func (s *Service) tagImportedIssue(ctx context.Context, iss *delivery.Issue, ei port.ExternalIssueEnvelope, connectorName string) {
	setIssueSource(iss, connectorName)
	if created := sourceIssueTime(ei.CreatedAt); created != "" {
		iss.SourceCreatedAt = created
	}
	old := iss.Tags
	commentsText := issueCommentsText(iss.Comments)
	fullText := iss.Title + "\n" + iss.Body
	if commentsText != "" {
		fullText += "\n" + commentsText
	}
	iss.Tags = observedIssueTags(fullText, ei)
	j := s.judgeFor(iss.Zone)
	if j == nil {
		// Keep the last successful semantic assessment when the connector is disabled.
		iss.Tags.Handling, iss.Tags.Features, iss.Tags.TargetRepos = old.Handling, old.Features, old.TargetRepos
		return
	}
	var features []string
	model := ""
	if catalog, ok := j.(interface{ IssueClassificationCatalog() (string, []string) }); ok {
		model, features = catalog.IssueClassificationCatalog()
	}
	if c, ok := s.connectorByName(connectorName); ok {
		if project, ok := c.(interface{ IssueFeatures() []string }); ok && len(project.IssueFeatures()) > 0 {
			features = project.IssueFeatures()
		}
	}
	repos := s.ConfiguredRepoIDs(iss.Zone)
	data := map[string]any{"title": iss.Title, "body": iss.Body, "labels": iss.Tags.Labels, "source_repository": iss.SourceRepo, "features": features, "target_repositories": repos}
	if commentsText != "" {
		data["comments"] = commentsText
	}
	keyBytes, _ := json.Marshal([]any{"issue-tags-v1", model, data})
	key := fmt.Sprintf("%x", sha256.Sum256(keyBytes))
	prevKey := iss.ClassificationKey
	if prevKey == key {
		iss.Tags.Handling, iss.Tags.Features, iss.Tags.TargetRepos = old.Handling, old.Features, old.TargetRepos
		return
	}
	restorePrevious := func() {
		iss.ClassificationKey = prevKey
		iss.Tags.Handling, iss.Tags.Features, iss.Tags.TargetRepos = old.Handling, old.Features, old.TargetRepos
	}
	r, err := j.Judge(ctx, "Classify this issue. verdict must be defect (broken expected behavior), environment (installation or configuration problem), enhancement (requested improvement), question (usage inquiry), other (understood, outside these types), or unclassified (insufficient evidence). In ids return only relevant catalog entries, prefixed feature: or repo:. Leave unsupported assignments empty.", data)
	if err != nil {
		restorePrevious()
		return
	}
	verdictHandling := delivery.NormalizeIssueHandling(r.Verdict)
	if !verdictHandling.ValidTriageCategory() || verdictHandling == "" {
		restorePrevious()
		return
	}
	var chosenFeatures, chosenRepos []string
	for _, id := range r.IDs {
		kind, name, _ := strings.Cut(id, ":")
		switch {
		case kind == "feature" && slices.Contains(features, name):
			chosenFeatures = append(chosenFeatures, name)
		case kind == "repo" && slices.Contains(repos, name):
			chosenRepos = append(chosenRepos, name)
		default:
			restorePrevious()
			return
		}
	}
	iss.Tags.Handling = verdictHandling
	iss.Tags.Features = mergeUniqueStrings(nil, chosenFeatures)
	iss.Tags.TargetRepos = mergeUniqueStrings(nil, chosenRepos)
	iss.ClassificationKey = key
}

type issueHandlingChange struct {
	IssueID  string                 `json:"issue_id"`
	Handling delivery.IssueHandling `json:"handling"`
}

func (s *Service) SetIssueHandling(ctx context.Context, id, handling string) (zone.Zone, error) {
	norm := delivery.NormalizeIssueHandling(handling)
	if !norm.ValidTriageCategory() {
		return "", fmt.Errorf("unknown handling type %q", handling)
	}
	issues, err := s.ListIssues(ctx, zone.Secure)
	if err != nil {
		return "", err
	}
	iss, ok := issues[id]
	if !ok {
		return "", ErrIssueNotFound
	}
	data, _ := json.Marshal(issueHandlingChange{id, norm})
	_, err = s.store.AppendGlobal(ctx, iss.Zone, ledger.Event{Type: ledger.IssueHandlingSet, Zone: iss.Zone, Actor: ledger.Actor{Kind: "manager", ID: "local"}, Data: data})
	return iss.Zone, err
}
