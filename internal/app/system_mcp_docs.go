package app

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/sayaya1090/nerv/docs"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
)

type docHeading struct {
	Level     int    `json:"level"`
	Title     string `json:"title"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
	Bytes     int    `json:"bytes"`
}

func readEmbeddedDocRaw(name string) (string, error) {
	clean := filepath.Base(strings.TrimSpace(name))
	if clean == "" || clean == "." || !strings.HasSuffix(clean, ".md") {
		return "", fmt.Errorf("invalid doc name %q", name)
	}
	b, err := docs.FS.ReadFile(clean)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func readEmbeddedDoc(name string, maxBytes int) (string, error) {
	text, err := readEmbeddedDocRaw(name)
	if err != nil {
		return "", err
	}
	if maxBytes > 0 && len(text) > maxBytes {
		text = text[:maxBytes] + "\n\n... (truncated)"
	}
	return text, nil
}

func parseMarkdownTOC(raw string) ([]docHeading, []string) {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	var headings []docHeading
	inFence := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence || !strings.HasPrefix(trimmed, "#") {
			continue
		}
		level := 0
		for level < len(trimmed) && level < 6 && trimmed[level] == '#' {
			level++
		}
		if level == 0 || level >= len(trimmed) || (trimmed[level] != ' ' && trimmed[level] != '\t') {
			continue
		}
		title := strings.TrimSpace(strings.TrimRight(trimmed[level:], "# \t"))
		if title == "" {
			continue
		}
		headings = append(headings, docHeading{
			Level:     level,
			Title:     title,
			StartLine: i + 1,
		})
	}
	totalLines := len(lines)
	for i := range headings {
		endLine := totalLines
		for j := i + 1; j < len(headings); j++ {
			if headings[j].Level <= headings[i].Level {
				endLine = headings[j].StartLine - 1
				break
			}
		}
		if endLine < headings[i].StartLine {
			endLine = headings[i].StartLine
		}
		headings[i].EndLine = endLine
		headings[i].Bytes = len(strings.Join(lines[headings[i].StartLine-1:endLine], "\n"))
	}
	return headings, lines
}

func sliceDocLines(lines []string, startLine, endLine, maxBytes int) (string, int, int, bool) {
	total := len(lines)
	if total == 0 {
		return "", 0, 0, false
	}
	if startLine <= 0 {
		startLine = 1
	}
	if startLine > total {
		startLine = total
	}
	if endLine <= 0 {
		endLine = startLine + 199
	}
	if endLine < startLine {
		endLine = startLine
	}
	if endLine > total {
		endLine = total
	}
	text := strings.Join(lines[startLine-1:endLine], "\n")
	truncated := false
	if maxBytes > 0 && len(text) > maxBytes {
		text = text[:maxBytes] + "\n\n... (truncated)"
		truncated = true
	}
	return text, startLine, endLine, truncated
}

func extractDocSections(headings []docHeading, lines []string, query string, maxBytes int) (string, []docHeading, bool) {
	needle := strings.ToLower(strings.TrimSpace(query))
	if needle == "" {
		return "", nil, false
	}
	var matched []docHeading
	for _, h := range headings {
		if strings.Contains(strings.ToLower(h.Title), needle) {
			// Skip subsections already covered by a matched parent section.
			if len(matched) > 0 && h.StartLine <= matched[len(matched)-1].EndLine {
				continue
			}
			matched = append(matched, h)
		}
	}
	if len(matched) == 0 {
		return "", nil, false
	}
	parts := make([]string, 0, len(matched))
	for _, h := range matched {
		parts = append(parts, strings.Join(lines[h.StartLine-1:h.EndLine], "\n"))
	}
	text := strings.Join(parts, "\n\n")
	truncated := false
	if maxBytes > 0 && len(text) > maxBytes {
		text = text[:maxBytes] + "\n\n... (truncated)"
		truncated = true
	}
	return text, matched, truncated
}

func listEmbeddedDocs() []string {
	entries, err := fs.ReadDir(docs.FS, ".")
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	return names
}

func (s *Service) mcpSystemGuide(ctx context.Context, args json.RawMessage) (any, error) {
	var a struct {
		Topic     string `json:"topic"`
		Doc       string `json:"doc"`
		TOCOnly   bool   `json:"toc_only"`
		Section   string `json:"section"`
		StartLine int    `json:"start_line"`
		EndLine   int    `json:"end_line"`
	}
	if len(args) > 0 {
		_ = json.Unmarshal(args, &a)
	}
	availableDocs := listEmbeddedDocs()

	docName := strings.TrimSpace(a.Doc)
	sectionQuery := strings.TrimSpace(a.Section)
	hasLineRange := a.StartLine > 0 || a.EndLine > 0
	if docName == "" && (a.TOCOnly || sectionQuery != "" || hasLineRange) {
		docName = "AGENT_GUIDE.md"
	}

	if docName != "" {
		raw, err := readEmbeddedDocRaw(docName)
		if err != nil {
			return nil, fmt.Errorf("doc %q not found (available: %s)", docName, strings.Join(availableDocs, ", "))
		}
		cleanDoc := filepath.Base(docName)
		toc, lines := parseMarkdownTOC(raw)
		res := map[string]any{
			"doc":            cleanDoc,
			"total_lines":    len(lines),
			"total_bytes":    len(raw),
			"available_docs": availableDocs,
		}
		if a.TOCOnly {
			res["toc"] = toc
			res["hint"] = "Use section='<heading keyword>' or start_line/end_line with doc='" + cleanDoc + "' to read only the needed part."
			return res, nil
		}
		if sectionQuery != "" {
			content, matched, truncated := extractDocSections(toc, lines, sectionQuery, 24000)
			res["section"] = sectionQuery
			res["matched_sections"] = matched
			res["content"] = content
			if truncated {
				res["truncated"] = true
			}
			if len(matched) == 0 {
				res["toc"] = toc
				res["hint"] = fmt.Sprintf("No heading matched %q in %s. Pick a heading from toc or use start_line/end_line.", sectionQuery, cleanDoc)
			}
			return res, nil
		}
		if hasLineRange {
			content, sl, el, truncated := sliceDocLines(lines, a.StartLine, a.EndLine, 24000)
			res["start_line"] = sl
			res["end_line"] = el
			res["content"] = content
			if truncated {
				res["truncated"] = true
			}
			return res, nil
		}
		content := raw
		truncated := false
		if len(content) > 24000 {
			content = content[:24000] + "\n\n... (truncated)"
			truncated = true
		}
		res["content"] = content
		res["toc"] = toc
		if truncated {
			res["truncated"] = true
		}
		if len(raw) > 8192 {
			res["hint"] = "Long document: prefer toc_only=true, section='<heading>', or start_line/end_line to save context."
		}
		return res, nil
	}

	topic := strings.ToLower(strings.TrimSpace(a.Topic))
	if topic == "" {
		topic = "all"
	}

	agentGuide, _ := readEmbeddedDoc("AGENT_GUIDE.md", 32000)
	topicDocs := map[string][]string{
		"releases":     {"RELEASE_PROJECTS.md", "RELEASE_TEST_MILESTONES.md"},
		"cases":        {"AGENT_COLLABORATION.md", "USECASES.md"},
		"settings":     {"CONSOLE_ACCESS.md", "OPERATIONS.md"},
		"access":       {"CONSOLE_ACCESS.md"},
		"architecture": {"ARCHITECTURE.md", "REMOTE_NODES.md"},
		"ui":           {"WEB_UI.md", "UX_DESIGN.md"},
	}

	var extraDocs map[string]string
	if names, ok := topicDocs[topic]; ok {
		extraDocs = make(map[string]string, len(names))
		for _, n := range names {
			if txt, err := readEmbeddedDoc(n, 10000); err == nil {
				extraDocs[n] = txt
			}
		}
	}

	res := map[string]any{
		"source":         "embedded docs/*.md (single source of truth)",
		"topic":          topic,
		"guide":          agentGuide,
		"actions":        guideActions,
		"topic_docs":     extraDocs,
		"available_docs": availableDocs,
	}
	if pluginGuides := s.listPluginGuides(ctx); len(pluginGuides) > 0 {
		res["plugin_guides"] = pluginGuides
	}
	return res, nil
}
