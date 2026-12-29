package delivery

import (
	"errors"
	"regexp"
	"strings"
)

// TagPolicy identifies a single administrator-selected dispatch and its inputs.
// A workflow file alone is not authority to publish a version.
type TagPolicy struct {
	StageID      string `json:"stage_id"`
	MilestoneID  string `json:"milestone_id"`
	Workflow     string `json:"workflow"`
	VersionInput string `json:"version_input"`
	SHAInput     string `json:"sha_input"`
	Prefix       string `json:"prefix,omitempty"`
}

var (
	tagInput    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)
	tagWorkflow = regexp.MustCompile(`^([.]github/workflows/)?[A-Za-z0-9_.-]+[.]ya?ml$`)
	tagPrefix   = regexp.MustCompile(`^[A-Za-z0-9_+.-]*$`)
)

func (p TagPolicy) Validate() error {
	if strings.TrimSpace(p.StageID) == "" || strings.TrimSpace(p.MilestoneID) == "" ||
		!tagWorkflow.MatchString(p.Workflow) || !tagInput.MatchString(p.VersionInput) || !tagInput.MatchString(p.SHAInput) ||
		strings.EqualFold(p.VersionInput, p.SHAInput) || !tagPrefix.MatchString(p.Prefix) {
		return errors.New("invalid tag publication workflow or input mapping")
	}
	return nil
}

func (p TagPolicy) TagName(version string) string {
	if strings.HasPrefix(version, p.Prefix) {
		return version
	}
	return p.Prefix + version
}

// ValidateSchedule rejects aliases of the same dispatch endpoint, including
// the short and repository-relative spellings of a workflow file.
func (p TagPolicy) ValidateSchedule(schedule []TestMilestone) error {
	if err := p.Validate(); err != nil {
		return err
	}
	found := false
	file := strings.TrimPrefix(p.Workflow, ".github/workflows/")
	for _, m := range schedule {
		if m.MilestoneID != p.MilestoneID {
			if m.Trigger == TriggerDispatch && strings.EqualFold(strings.TrimPrefix(m.Workflow, ".github/workflows/"), file) {
				return errors.New("ambiguous tag publication workflow")
			}
			continue
		}
		if found || m.StageID != p.StageID || m.Workflow != p.Workflow || m.Mode != MilestoneModeCIAuto ||
			m.Trigger != TriggerDispatch || m.VerifyWith != "" ||
			m.WorkflowInputs[p.VersionInput] != "{version}" || m.WorkflowInputs[p.SHAInput] != "{candidate_sha}" {
			return errors.New("tag publication differs from the approved stage, workflow or inputs")
		}
		for key := range m.WorkflowInputs {
			if (strings.EqualFold(key, p.VersionInput) && key != p.VersionInput) || (strings.EqualFold(key, p.SHAInput) && key != p.SHAInput) {
				return errors.New("ambiguous tag publication inputs")
			}
		}
		found = true
	}
	if !found {
		return errors.New("tag publication milestone missing")
	}
	return nil
}
