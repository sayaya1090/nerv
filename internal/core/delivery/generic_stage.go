package delivery

import (
	"errors"
	"regexp"
	"strings"
)

// GenericStage has no release, deployment, repository or connector fields.
type GenericStage struct {
	ContractVersion int    `json:"contract_version"`
	StageKind       string `json:"stage_kind"`
	ID              string `json:"id"`
	WorkspaceID     string `json:"workspace_id"`
	DocumentRef     string `json:"document_ref"`
	State           string `json:"state"`
	Evidence        string `json:"evidence,omitempty"`
	Revision        int    `json:"revision"`
}

type GenericCommand struct {
	ContractVersion  int    `json:"contract_version"`
	StageKind        string `json:"stage_kind"`
	ID               string `json:"id"`
	Action           string `json:"action"`
	DocumentRef      string `json:"document_ref,omitempty"`
	Evidence         string `json:"evidence,omitempty"`
	ExpectedRevision int    `json:"expected_revision"`
}

var ErrStageRevision = errors.New("stage revision conflict")
var ErrStageConflict = errors.New("stage gate conflict")
var ErrStageInvalid = errors.New("invalid generic stage command")
var stageID = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,95}$")

func (s GenericStage) Transition(ws string, cmd GenericCommand) (GenericStage, error) {
	if ws == "" || cmd.ContractVersion != 1 || cmd.StageKind != "generic" || !stageID.MatchString(cmd.ID) ||
		(cmd.Action != "create" && cmd.DocumentRef != "") || (cmd.Action != "review" && cmd.Evidence != "") {
		return s, ErrStageInvalid
	}
	if cmd.Action != "create" && cmd.ExpectedRevision <= 0 {
		return s, ErrStageInvalid
	}
	if cmd.ExpectedRevision != s.Revision {
		return s, ErrStageRevision
	}
	if s.Revision > 0 && (s.WorkspaceID != ws || s.ID != cmd.ID) {
		return s, ErrStageConflict
	}
	switch cmd.Action {
	case "create":
		if s.Revision != 0 {
			return s, ErrStageConflict
		}
		if strings.TrimSpace(cmd.DocumentRef) == "" || len(cmd.DocumentRef) > 256 {
			return s, ErrStageInvalid
		}
		s = GenericStage{ContractVersion: 1, StageKind: "generic", ID: cmd.ID, WorkspaceID: ws, DocumentRef: cmd.DocumentRef, State: "review"}
	case "review":
		if s.State != "review" {
			return s, ErrStageConflict
		}
		if strings.TrimSpace(cmd.Evidence) == "" || len(cmd.Evidence) > 512 {
			return s, ErrStageInvalid
		}
		s.Evidence = cmd.Evidence
		s.State = "awaiting_approval"
	case "approve":
		if s.State != "awaiting_approval" || s.Evidence == "" {
			return s, ErrStageConflict
		}
		s.State = "approved"
	case "promote":
		if s.State != "approved" || s.Evidence == "" {
			return s, ErrStageConflict
		}
		s.State = "promoted"
	default:
		return s, ErrStageInvalid
	}
	s.Revision++
	return s, nil
}
