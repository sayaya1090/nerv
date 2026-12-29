package delivery

import (
	"errors"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/releasecontract"
)

// ReleasePolicy is copied from manager-controlled stages at planning time.
// Only historical ledger entries lack a snapshot.
type ReleasePolicy struct {
	ObservationSource   string             `json:"observation_source,omitempty"`
	ReleaseBranchPrefix string             `json:"release_branch_prefix,omitempty"`
	PostMergeVerifier   string             `json:"post_merge_verifier,omitempty"`
	Repo                string             `json:"repo,omitempty"`
	BackMerge           *BackMergeBinding  `json:"back_merge,omitempty"`
	Tag                 *TagPolicy         `json:"tag,omitempty"`
	Publication         *PublicationPolicy `json:"publication,omitempty"`
	SelfDeployID        string             `json:"self_deploy_id,omitempty"`
	SoakID              string             `json:"soak_id,omitempty"`
}

// Keep source and JSON compatibility for existing plans.
type PublicationPolicy = releasecontract.PublicationPolicy

func (p *ReleasePolicy) Validate() error {
	if p == nil {
		return nil
	}
	if v := p.ReleaseBranchPrefix; v != "" && (!strings.HasSuffix(v, "/") || !ValidReleasePair(v+"v1", "main")) {
		return errors.New("invalid release_branch_prefix: use a dedicated namespace such as rc/")
	}
	if v := p.PostMergeVerifier; v != "" && v != "hub_lineage" {
		id, ok := strings.CutPrefix(v, "ci:")
		if !ok || id == "" || strings.TrimSpace(id) != id {
			return errors.New("invalid post_merge_verifier")
		}
	}
	if (p.Repo != "" || p.Tag != nil || p.BackMerge != nil || p.Publication != nil) && !releasecontract.ValidRepository(p.Repo) {
		return errors.New("release policy requires owner/repository")
	}
	if p.BackMerge != nil {
		if err := p.BackMerge.Validate(); err != nil {
			return err
		}
		if p.BackMerge.Repo != p.Repo {
			return errors.New("back merge repository mismatch")
		}
	}
	if p.Tag != nil {
		if err := p.Tag.Validate(); err != nil {
			return err
		}
	}
	if err := releasecontract.ValidateObservation(p.ObservationSource, p.Repo, p.SoakID, p.SelfDeployID); err != nil {
		return err
	}
	return p.Publication.Validate()
}

// Historical plans used a single fixed evidence contract.
func (p *ReleasePolicy) PublicationTarget() (string, *PublicationPolicy) {
	if p != nil {
		return p.Repo, p.Publication
	}
	return releasecontract.LegacyPublication()
}
