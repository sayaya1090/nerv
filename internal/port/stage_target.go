package port

import (
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
)

func RepoMatchesTarget(repoID, target string) bool {
	r := strings.ToLower(strings.TrimSpace(repoID))
	t := strings.ToLower(strings.TrimSpace(target))
	if r == "" || t == "" {
		return false
	}
	return t == r || strings.HasSuffix(t, "/"+r)
}

func MatchesStage(p delivery.Project, ws workspace.Workspace, conn ExternalConnector) bool {
	return p.CIConnector != "" && conn != nil && conn.Zone() == p.Zone && conn.Name() == p.CIConnector && RepoMatchesTarget(p.RepoID, conn.Target()) && slices.Contains(ws.Connectors, p.CIConnector)
}
