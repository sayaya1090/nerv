// Package workspace defines the operating scope shared by cases and deployment targets.
package workspace

import (
	"crypto/sha256"
	"fmt"
	"regexp"
)

// Project describes a product or body of work within a workspace.
type Project struct {
	ID           string   `json:"project_id"`
	Name         string   `json:"name"`
	Description  string   `json:"description,omitempty"`
	Repositories []string `json:"repositories,omitempty"`
	Resources    []string `json:"resources,omitempty"`
	Targets      []string `json:"deployment_targets,omitempty"`
}

type Workspace struct {
	Description string `json:"-"`
	// Projects are exposed only by authorized secure project views.
	Projects     map[string]Project `json:"-"`
	ID           string             `json:"workspace_id"`
	Name         string             `json:"name"`
	Repositories []string           `json:"repositories,omitempty"`
	Seats        []string           `json:"seats,omitempty"`
	Connectors   []string           `json:"connectors,omitempty"`
}

var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func ValidID(id string) bool { return idPattern.MatchString(id) }

// SeatSessionID identifies the shared conversation for one workspace and agent.
func SeatSessionID(ws, seat string) string {
	sum := sha256.Sum256([]byte(ws + "\x00" + seat))
	return fmt.Sprintf("ws-%x", sum[:16])
}
