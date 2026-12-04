package delivery

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
)

type TestRequirement struct {
	ID          string   `json:"test_id" toml:"test_id"`
	Platforms   []string `json:"platforms" toml:"platforms"`
	Requirement string   `json:"requirement,omitempty" toml:"requirement"`
	PR          int      `json:"pr,omitempty" toml:"pr"`
}

// TestRunReport is produced by the project's test runner and published by its CI job.
type TestRunReport struct {
	Version   int    `json:"version"`
	Repo      string `json:"repository"`
	Revision  string `json:"candidate_sha"`
	Workflow  string `json:"workflow"`
	RunID     string `json:"run_id"`
	Job       string `json:"job_id"`
	Platform  string `json:"platform"`
	Attempt   int    `json:"attempt"`
	JobStatus string `json:"job_status"`
	Complete  bool   `json:"report_complete"`
	Tests     []struct {
		ID      string `json:"id"`
		Outcome string `json:"outcome"`
	} `json:"tests"`
}

func (m ProjectMilestoneSpec) validateReport() error {
	if m.Report == "" && len(m.Required) == 0 {
		return nil
	}
	if m.Mode != "ci_auto" || !fs.ValidPath(m.Report) || m.Report == "." || strings.ContainsAny(m.Report, "\\:") || len(m.Platforms) == 0 {
		return errors.New("automatic test reports require a relative artifact path and platform jobs")
	}
	seen := make(map[[2]string]bool)
	for _, rule := range m.Required {
		if strings.TrimSpace(rule.ID) == "" || len(rule.Platforms) == 0 {
			return errors.New("each required test needs an ID and platforms")
		}
		for _, platform := range rule.Platforms {
			key := [2]string{platform, rule.ID}
			if m.Platforms[platform] == "" || seen[key] {
				return fmt.Errorf("unknown platform or duplicate test %q on %q", rule.ID, platform)
			}
			seen[key] = true
		}
	}
	return nil
}

func (r TestRunReport) Verify(check CIWorkflowCheck, job, platform string, required []TestRequirement) error {
	if r.Version != 1 || !r.Complete || r.JobStatus != "passed" || r.Repo != check.Repo || r.Workflow != check.Workflow || r.Revision != check.CommitSHA || r.RunID != check.RunID || r.Job != job || r.Platform != platform || r.Attempt < 1 || (check.Attempt > 0 && r.Attempt != check.Attempt) {
		return errors.New("report is incomplete or belongs to a different CI execution")
	}
	if len(r.Tests) == 0 {
		return errors.New("report contains no test results")
	}
	outcomes := make(map[string]string, len(r.Tests))
	for _, test := range r.Tests {
		if test.ID == "" || test.Outcome == "" || outcomes[test.ID] != "" {
			return errors.New("missing or duplicate test result")
		}
		outcomes[test.ID] = test.Outcome
	}
	for _, rule := range required {
		if slices.Contains(rule.Platforms, platform) && outcomes[rule.ID] != "passed" {
			return fmt.Errorf("required test %s: %s", rule.ID, firstTestOutcome(outcomes[rule.ID]))
		}
	}
	// With no explicit subset, every result in the report is required.
	if len(required) == 0 {
		for _, test := range r.Tests {
			if test.Outcome != "passed" {
				return fmt.Errorf("test %s: %s", test.ID, test.Outcome)
			}
		}
	}
	return nil
}

func firstTestOutcome(outcome string) string {
	if outcome == "" {
		return "missing"
	}
	return outcome
}
