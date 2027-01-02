package connector

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// CI may redirect artifact downloads to object storage. Follow a signed HTTPS
// URL with a fresh unauthenticated request using the connector's guarded transport.
func readReleaseArtifact(ctx context.Context, client *http.Client, req *http.Request) ([]byte, error) {
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("artifact service unavailable")
	}
	if resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusTemporaryRedirect || resp.StatusCode == http.StatusSeeOther {
		loc, err := resp.Location()
		resp.Body.Close()
		if err != nil || loc.Scheme != "https" || loc.User != nil || loc.Hostname() == "" {
			return nil, errors.New("invalid artifact download location")
		}
		apiHost := strings.ToLower(req.URL.Hostname())
		if apiHost != "api.github.com" && apiHost != "gitlab.com" {
			return nil, errors.New("self-hosted CI must serve artifacts through its configured origin")
		}
		if err := ValidateExternalTargetURL(loc.String(), zone.Open, false); err != nil {
			return nil, errors.New("artifact download origin is not public HTTPS")
		}
		download, err := http.NewRequestWithContext(ctx, http.MethodGet, loc.String(), nil)
		if err != nil {
			return nil, errors.New("invalid artifact URL")
		}
		public := newSafeHTTPClient(zone.Open, false)
		defer public.CloseIdleConnections()
		resp, err = public.Do(download)
		if err != nil {
			return nil, errors.New("artifact download unavailable")
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("artifact download returned HTTP %d", resp.StatusCode)
	}
	return readBoundedReport(resp.Body, 8<<20)
}

func readBoundedReport(r io.Reader, limit int64) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil || len(raw) == 0 || int64(len(raw)) > limit {
		return nil, errors.New("invalid artifact size or data")
	}
	return raw, nil
}

func (g *GitLabConnector) FetchReleaseReport(ctx context.Context, check delivery.CIWorkflowCheck, platform, job, file string) (report delivery.TestRunReport, err error) {
	id, err := strconv.ParseInt(check.RunID, 10, 64)
	if err != nil || id <= 0 || check.Repo != g.Target() || !fs.ValidPath(file) || (check.Workflow != "pipeline" && check.Workflow != "gitlab-ci/pipeline") {
		return report, errors.New("invalid pipeline report request")
	}
	base := fmt.Sprintf("%s/projects/%s", g.prof.APIBaseURL, url.PathEscape(g.Target()))
	var jobID int64
	for page := 1; ; page++ {
		var jobs []struct {
			ID           int64
			Name, Status string
		}
		if _, _, err = g.doGETPage(ctx, fmt.Sprintf("%s/pipelines/%d/jobs?per_page=100&page=%d", base, id, page), &jobs); err != nil {
			return report, err
		}
		for _, j := range jobs {
			if j.Name != job {
				continue
			}
			if j.Status != "success" || j.ID <= 0 || jobID != 0 {
				return report, errors.New("ambiguous or unsuccessful report job")
			}
			jobID = j.ID
		}
		if len(jobs) < 100 {
			break
		}
		if page >= maxConnectorSyncPages {
			return report, errors.New("incomplete job list")
		}
	}
	if jobID == 0 {
		return report, errors.New("report job missing")
	}
	parts := strings.Split(file, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/jobs/%d/artifacts/%s", base, jobID, strings.Join(parts, "/")), nil)
	if err != nil {
		return report, err
	}
	if token := g.authToken(); token != "" {
		req.Header.Set("PRIVATE-TOKEN", token)
	}
	raw, err := readReleaseArtifact(ctx, g.client, req)
	if err != nil {
		return report, err
	}
	if len(raw) > maxConnectorResponseBytes {
		return report, errors.New("report too large")
	}
	if err = json.Unmarshal(raw, &report); err != nil {
		return report, err
	}
	// A retried GitLab job gets a new CI_JOB_ID under the same pipeline.
	if int64(report.Attempt) != jobID {
		return report, errors.New("report belongs to a different job attempt")
	}
	return report, nil
}

func extractFileFromZip(raw []byte, targetPath string) (string, []byte, error) {
	archive, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return "", nil, errors.New("invalid CI artifact archive")
	}
	cleanTarget := strings.TrimPrefix(strings.TrimSpace(targetPath), "./")
	var entry *zip.File
	for _, f := range archive.File {
		if !f.Mode().IsRegular() {
			continue
		}
		if f.Name == cleanTarget || path.Base(f.Name) == cleanTarget {
			if entry != nil && f.Name != cleanTarget {
				continue
			}
			entry = f
			if f.Name == cleanTarget {
				break
			}
		}
	}
	if entry == nil {
		return "", nil, errors.New("deliverable file missing from workflow artifact")
	}
	rc, err := entry.Open()
	if err != nil {
		return "", nil, err
	}
	defer rc.Close()
	data, err := readBoundedReport(rc, maxConnectorResponseBytes)
	if err != nil {
		return "", nil, err
	}
	return path.Base(entry.Name), data, nil
}

// FetchReleaseArtifact pulls a deliverable file from a passed GitLab pipeline job.
// artifactSpec may be "<job-name>:<file-path>" or "<file-path>".
func (g *GitLabConnector) FetchReleaseArtifact(ctx context.Context, check delivery.CIWorkflowCheck, artifactSpec string) (string, []byte, error) {
	id, err := strconv.ParseInt(check.RunID, 10, 64)
	if err != nil || id <= 0 || check.Repo != g.Target() {
		return "", nil, errors.New("invalid pipeline artifact request")
	}
	spec := strings.TrimSpace(artifactSpec)
	jobName, filePath, hasColon := strings.Cut(spec, ":")
	if !hasColon {
		filePath = spec
		jobName = ""
	}
	filePath = strings.TrimPrefix(strings.TrimSpace(filePath), "./")
	if !fs.ValidPath(filePath) {
		return "", nil, errors.New("invalid deliverable file path")
	}
	base := fmt.Sprintf("%s/projects/%s", g.prof.APIBaseURL, url.PathEscape(g.Target()))
	var jobs []struct {
		ID           int64
		Name, Status string
	}
	if _, _, err := g.doGETPage(ctx, fmt.Sprintf("%s/pipelines/%d/jobs?per_page=100", base, id), &jobs); err != nil {
		return "", nil, err
	}
	parts := strings.Split(filePath, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	escapedFile := strings.Join(parts, "/")
	for _, j := range jobs {
		if j.Status != "success" || j.ID <= 0 {
			continue
		}
		if strings.TrimSpace(jobName) != "" && j.Name != strings.TrimSpace(jobName) {
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/jobs/%d/artifacts/%s", base, j.ID, escapedFile), nil)
		if err != nil {
			return "", nil, err
		}
		if token := g.authToken(); token != "" {
			req.Header.Set("PRIVATE-TOKEN", token)
		}
		raw, err := readReleaseArtifact(ctx, g.client, req)
		if err == nil && len(raw) > 0 {
			return path.Base(filePath), raw, nil
		}
	}
	return "", nil, errors.New("deliverable file not found in pipeline artifacts")
}
