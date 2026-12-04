// Package workspace defines the operating scope shared by cases and deployment targets.
package workspace

import "regexp"

type Workspace struct {
	ID           string   `json:"workspace_id"`
	Name         string   `json:"name"`
	Repositories []string `json:"repositories,omitempty"`
	Seats        []string `json:"seats,omitempty"`
	Connectors   []string `json:"connectors,omitempty"`
}

var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func ValidID(id string) bool { return idPattern.MatchString(id) }
