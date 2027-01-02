package connector

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/delivery"
)

func (g *GitHubConnector) FetchReleaseReport(ctx context.Context, check delivery.CIWorkflowCheck, platform, job, file string) (report delivery.TestRunReport, err error) {
	id, err := strconv.ParseInt(check.RunID, 10, 64)
	if err != nil || id <= 0 || check.Attempt < 1 || check.Repo != g.Target() || !fs.ValidPath(file) {
		return report, errors.New("invalid report request")
	}
	// Artifact names include both attempt and platform because GitHub lists
	// artifacts by workflow run, across all attempts of that run.
	name := fmt.Sprintf("%s-%d", platform, check.Attempt)
	base := fmt.Sprintf("%s/repos/%s/actions", g.prof.APIBaseURL, g.Target())
	var artifacts struct {
		Total int `json:"total_count"`
		Items []struct {
			ID      int64
			Name    string
			Expired bool
		} `json:"artifacts"`
	}
	endpoint := fmt.Sprintf("%s/runs/%d/artifacts?name=%s&per_page=2", base, id, url.QueryEscape(name))
	if _, err = g.doGETPage(ctx, endpoint, &artifacts); err != nil {
		return report, err
	}
	if artifacts.Total != 1 || len(artifacts.Items) != 1 || artifacts.Items[0].Name != name || artifacts.Items[0].Expired || artifacts.Items[0].ID <= 0 {
		return report, errors.New("missing, ambiguous or expired workflow artifact")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/artifacts/%d/zip", base, artifacts.Items[0].ID), nil)
	if err != nil {
		return report, err
	}
	g.applyHeaders(req)
	raw, err := readReleaseArtifact(ctx, g.client, req)
	if err != nil {
		return report, err
	}
	archive, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return report, errors.New("invalid CI artifact archive")
	}
	var entry *zip.File
	for _, f := range archive.File {
		if f.Name != file {
			continue
		}
		if entry != nil || !f.Mode().IsRegular() {
			return report, errors.New("ambiguous artifact report")
		}
		entry = f
	}
	if entry == nil {
		return report, errors.New("report missing from workflow artifact")
	}
	content, err := entry.Open()
	if err != nil {
		return report, err
	}
	defer content.Close()
	data, err := readBoundedReport(content, maxConnectorResponseBytes)
	if err != nil {
		return report, err
	}
	err = json.Unmarshal(data, &report)
	return report, err
}

// FetchReleaseArtifact pulls a deliverable file (e.g. release-notes.md) from a passed GitHub Actions run.
// artifactSpec may be "<artifact-name>:<file-path>" or just "<file-path>" (scans non-expired run artifacts).
func (g *GitHubConnector) FetchReleaseArtifact(ctx context.Context, check delivery.CIWorkflowCheck, artifactSpec string) (string, []byte, error) {
	id, err := strconv.ParseInt(check.RunID, 10, 64)
	if err != nil || id <= 0 || check.Repo != g.Target() {
		return "", nil, errors.New("invalid artifact pull request")
	}
	spec := strings.TrimSpace(artifactSpec)
	if spec == "" {
		return "", nil, errors.New("empty publish_artifact spec")
	}
	artName, filePath, hasColon := strings.Cut(spec, ":")
	if !hasColon {
		filePath = spec
		artName = ""
	}
	filePath = strings.TrimPrefix(strings.TrimSpace(filePath), "./")
	if !fs.ValidPath(filePath) {
		return "", nil, errors.New("invalid deliverable file path")
	}
	base := fmt.Sprintf("%s/repos/%s/actions", g.prof.APIBaseURL, g.Target())
	var artifacts struct {
		Items []struct {
			ID      int64
			Name    string
			Expired bool
		} `json:"artifacts"`
	}
	endpoint := fmt.Sprintf("%s/runs/%d/artifacts?per_page=30", base, id)
	if strings.TrimSpace(artName) != "" {
		endpoint = fmt.Sprintf("%s/runs/%d/artifacts?name=%s&per_page=5", base, id, url.QueryEscape(strings.TrimSpace(artName)))
	}
	if _, err := g.doGETPage(ctx, endpoint, &artifacts); err != nil {
		return "", nil, err
	}
	for _, item := range artifacts.Items {
		if item.Expired || item.ID <= 0 {
			continue
		}
		if strings.TrimSpace(artName) != "" && item.Name != strings.TrimSpace(artName) {
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/artifacts/%d/zip", base, item.ID), nil)
		if err != nil {
			return "", nil, err
		}
		g.applyHeaders(req)
		raw, err := readReleaseArtifact(ctx, g.client, req)
		if err != nil {
			continue
		}
		if name, data, zErr := extractFileFromZip(raw, filePath); zErr == nil {
			return name, data, nil
		}
	}
	return "", nil, errors.New("deliverable file not found in workflow artifacts")
}
