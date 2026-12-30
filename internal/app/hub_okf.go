package app

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"go.yaml.in/yaml/v3"
)

// OKF 0.3 concept profile. Only the opt-in namespace is parsed. Never
// serialize the input frontmatter or index arbitrary Markdown as metadata.
const maxConceptBytes = 256 << 10

type KnowledgeLink struct {
	Relation string `json:"relation"`
	URI      string `json:"uri"`
	Title    string `json:"title"`
}
type KnowledgeIssue struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	PRURL string `json:"pr_url,omitempty"`
	PR    string `json:"pr,omitempty"`
}
type KnowledgeItem struct {
	URI       string            `json:"uri"`
	Title     string            `json:"title"`
	Type      string            `json:"type"`
	Status    string            `json:"status"`
	Fields    map[string]string `json:"fields"`
	Links     []KnowledgeLink   `json:"links"`
	Cases     []string          `json:"cases"`
	Issues    []KnowledgeIssue  `json:"issues"`
	ReleaseID string            `json:"release_id,omitempty"`
	Candidate string            `json:"candidate_sha,omitempty"`
}
type concept struct {
	Type   string            `yaml:"type"`
	Fields map[string]string `yaml:"x-nerv"`
	body   string
}

var unsafeKnowledge = regexp.MustCompile(strings.Join([]string{
	`(?im)["']?role["']?\s*:\s*["']?(?:user|assistant|system)\b`,
	`\b(?:bearer|basic)\s+\S+`,
	`(?:token|password|passwd|authorization|cookie|api[_-]?key|secret|credential|access[_-]?key|private[_-]?key|transcript|conversation|messages|prompt|session_id|raw_chat)["']?\s*[:=]`,
	`(?:^|[{"',])\s*["']?(?:user|assistant|system|사용자|에이전트|운영자)["']?\s*[:>]`,
	`AKIA[0-9A-Z]{16}|-----BEGIN .*PRIVATE KEY|://[^/\s]+:[^/\s]+@`,
}, "|"))
var githubPR = regexp.MustCompile(`^https://github\.com/[A-Za-z0-9_-]+/[A-Za-z0-9_.-]+/pull/[1-9][0-9]*$`)
var conceptName = regexp.MustCompile(`^okf/[A-Za-z0-9_-][A-Za-z0-9_./-]*$`)
var exposedFields = strings.Fields("role symptom component environment error_code cause solution verification rationale contract remaining impact repository stage ci operations milestone")

func safeKnowledge(value string, secrets []string) bool {
	return utf8.ValidString(value) && !strings.ContainsRune(value, 0) && !unsafeKnowledge.MatchString(value) && !isSensitiveFillValue(value, secrets)
}

func parseConcept(raw string, role zone.CallerRole) (concept, bool) {
	var c concept
	if len(raw) > maxConceptBytes {
		return c, false
	}
	first, rest, ok := strings.Cut(raw, "\n")
	if !ok || strings.TrimSuffix(first, "\r") != "---" {
		return c, false
	}
	for n := 0; n < 16384 && n < len(rest); {
		line, tail, more := strings.Cut(rest[n:], "\n")
		if strings.TrimSuffix(line, "\r") == "---" {
			var header yaml.Node
			if yaml.Unmarshal([]byte(rest[:n]), &header) != nil || len(header.Content) != 1 || !validConceptHeader(header.Content[0]) || header.Decode(&c) != nil || strings.TrimSpace(c.Type) == "" || len(c.Type) > 64 {
				return c, false
			}
			switch c.Fields["role"] {
			case "", "viewer":
			case "operator":
				if !role.CanOperate() {
					return c, false
				}
			case "admin":
				if role != zone.RoleAdmin && role != zone.RoleNodeAdmin {
					return c, false
				}
			default:
				return c, false
			}
			c.body = tail
			return c, true
		}
		if !more {
			break
		}
		n += len(line) + 1
	}
	return c, false
}

// Avoid implicit conversions, aliases and merges for access-control metadata.
func validConceptHeader(root *yaml.Node) bool {
	if root.Kind != yaml.MappingNode {
		return false
	}
	for i := 0; i < len(root.Content); i += 2 {
		key, v := root.Content[i], root.Content[i+1]
		if key.Tag != "!!str" {
			return false
		}
		switch key.Value {
		case "type":
			if v.Tag != "!!str" || v.Kind != yaml.ScalarNode {
				return false
			}
		case "x-nerv":
			if v.Kind != yaml.MappingNode {
				return false
			}
			for _, child := range v.Content {
				if child.Kind != yaml.ScalarNode || child.Tag != "!!str" {
					return false
				}
			}
		}
	}
	return true
}

var inlineHubLink = regexp.MustCompile(`(?:nerv://hub/|/hub/)([a-zA-Z0-9_./@-]+)(?:[?]v=([0-9]+))?`)

// Suppress the entire line (including the label) for unavailable Hub links.
// Only the response changes. Never rewrite a stored Markdown version.
func filterInlineHubLinks(body string, visible map[string]port.ArtifactRecord, from port.ArtifactRecord) string {
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		if decoded, err := url.PathUnescape(line); err == nil {
			line = decoded
		}
		for _, match := range inlineHubLink.FindAllStringSubmatch(line, -1) {
			ref := match[1]
			if match[2] != "" {
				ref += "@v" + match[2]
			}
			if target, ok := visible[ref]; !ok || target.OriginZone != from.OriginZone || target.WorkspaceID != from.WorkspaceID {
				lines[i] = ""
				break
			}
		}
	}
	return strings.Join(lines, "\n")
}

func hubKey(r port.ArtifactRecord) string { return fmt.Sprintf("%s@v%d", r.ArtifactURI, r.Version) }

// Read by the already authorized record, never by a possibly ambiguous base
// name shared by two zones. Truncated previews are rejected.
func (s *Service) readConcept(ctx context.Context, r port.ArtifactRecord, role zone.CallerRole, secrets []string) (concept, bool) {
	var empty concept
	if !conceptName.MatchString(r.ArtifactURI) || strings.Contains(r.ArtifactURI, "..") || r.Version < 1 {
		return empty, false
	}
	raw := r.Content
	if raw == "" {
		if reader, ok := s.Artifacts().(interface {
			ReadRecordPreview(port.ArtifactRecord, int) (string, error)
		}); ok {
			v, err := reader.ReadRecordPreview(r, maxConceptBytes)
			if err != nil {
				return empty, false
			}
			raw = v
		} else {
			b, actual, err := s.Artifacts().ReadContent(ctx, r.OriginZone, hubKey(r))
			if err != nil || actual.OriginZone != r.OriginZone || actual.WorkspaceID != r.WorkspaceID || actual.Path != r.Path || actual.SHA256 != r.SHA256 {
				return empty, false
			}
			raw = string(b)
		}
	}
	if len(raw) > maxConceptBytes || r.SHA256 != "" && sha256Hex([]byte(raw)) != r.SHA256 || !safeKnowledge(r.ArtifactURI+"\n"+r.Title+"\n"+raw, secrets) {
		return empty, false
	}
	c, ok := parseConcept(raw, role)
	if !ok || !safeKnowledge(c.Type, secrets) {
		return empty, false
	}
	for key, v := range c.Fields {
		if !safeKnowledge(key+"="+v, secrets) || len(v) > 1024 {
			return empty, false
		}
	}
	return c, true
}

type KnowledgeView struct {
	Records []port.ArtifactRecord
	Items   []*KnowledgeItem
	byURI   map[string]*KnowledgeItem
}

func (v KnowledgeView) Export(uri string) (string, string, bool) {
	item := v.byURI[uri]
	if item == nil {
		return "", "", false
	}
	for _, r := range v.Records {
		if hubKey(r) != uri {
			continue
		}
		// A fresh single-concept projection. Existing bytes and unknown extensions
		// remain untouched in the immutable Hub version.
		header := map[string]any{"type": item.Type, "title": item.Title, "resource": "nerv://hub/" + uri, "x-nerv-okf-version": "0.3", "x-nerv-status": item.Status, "x-nerv": item.Fields, "x-nerv-version": r.Version}
		if item.ReleaseID != "" {
			header["x-nerv-release"] = item.ReleaseID
		}
		if item.Candidate != "" {
			header["x-nerv-candidate"] = item.Candidate
		}
		if len(item.Cases) > 0 {
			header["x-nerv-cases"] = item.Cases
		}
		if len(item.Issues) > 0 {
			header["x-nerv-issues"] = item.Issues
		}
		var sources []map[string]string
		for _, link := range item.Links {
			if link.Relation == "derived_from" || link.Relation == "supersedes" || link.Relation == "source" {
				sources = append(sources, map[string]string{"resource": "nerv://hub/" + link.URI, "title": link.Title})
			}
		}
		if len(sources) > 0 {
			header["sources"] = sources
		}
		if len(item.Links) > 0 {
			header["x-nerv-links"] = item.Links
		}
		if item.Status == "superseded" || item.Status == "historical" || item.Status == "stale" {
			header["status"] = "deprecated"
		}
		b, err := yaml.Marshal(header)
		if err != nil {
			break
		}
		return strings.ReplaceAll(uri, "/", "_") + ".md", "---\n" + string(b) + "---\n" + r.Content, true
	}
	return "", "", false
}

func addKnowledgeLink(from *KnowledgeItem, to KnowledgeLink) {
	if from == nil || from.URI == to.URI || slices.Contains(from.Links, to) {
		return
	}
	from.Links = append(from.Links, to)
}
