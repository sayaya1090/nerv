package web

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// countScopedMenuBadges computes active case and deployable release badge counts
// for either the node-global scope (wsID == "") or a single workspace.
func (s *Server) countScopedMenuBadges(ctx context.Context, z zone.Zone, wsID string, includeReleases bool) (visibleCases int, activeReleases int) {
	wsFilter := strings.TrimSpace(wsID)
	if caseIDs, err := s.store.ListCases(ctx); err == nil {
		for _, cid := range caseIDs {
			c, lErr := s.svc.LoadCase(ctx, cid)
			if lErr != nil || c == nil || c.IsDismissedProposal() {
				continue
			}
			if wsFilter != "" && c.WorkspaceID != wsFilter {
				continue
			}
			if (z == zone.Secure || c.Zone == zone.Open) && !s.svc.GetCaseArchive(c.ID, z, c.Zone).Archived {
				visibleCases++
			}
		}
	}
	if !includeReleases {
		return visibleCases, 0
	}
	if rels, err := s.svc.ListReleases(ctx, z); err == nil {
		for _, rel := range rels {
			if wsFilter != "" && rel.WorkspaceID != wsFilter {
				continue
			}
			if (z == zone.Secure || rel.Zone == zone.Open) && rel.State.CanDeploy() && !s.svc.GetReleaseArchive(rel.ReleaseID, z, rel.Zone).Archived {
				activeReleases++
			}
		}
	}
	return visibleCases, activeReleases
}

// Legacy hosts without a registry retain their original navigation. An
// explicit empty registry means no optional extension is linked.
func (s *Server) hasMenuExtension(id string) bool {
	if s.capabilities == nil {
		return true
	}
	for _, d := range s.capabilities.Catalog(capability.Workspace, nil) {
		if slices.Contains(d.UIExtensionIDs, id) {
			return true
		}
	}
	return false
}

// serveScopedMenus unifies node-level (`wc == nil`) and workspace-scoped (`wc != nil`)
// `GET /api/menus` responses on a single badge-counting and ETag response pipeline.
func (s *Server) serveScopedMenus(w http.ResponseWriter, r *http.Request, z zone.Zone, wc *workspaceRequestContext) {
	wsID := ""
	if wc != nil {
		wsID = wc.current.ID
	}
	releaseMenu := MenuEntry{ID: "releases", Title: "릴리즈 및 배포", Path: "/releases"}
	showReleases := s.hasMenuExtension(releaseMenu.ID)
	visibleCases, activeReleases := s.countScopedMenuBadges(r.Context(), z, wsID, showReleases)
	releaseMenu.Badge = activeReleases
	appendWork := func(menus []MenuEntry) []MenuEntry {
		menus = append(menus, MenuEntry{ID: "cases", Title: "업무", Path: "/work", Badge: visibleCases})
		if showReleases {
			menus = append(menus, releaseMenu)
		}
		return menus
	}

	dashboard := MenuEntry{ID: "dashboard", Title: "대시보드", Path: "/dashboard"}
	menus := []MenuEntry{dashboard}
	if wc != nil {
		inboxBadge := len(s.managedHandoffsForWorkspace(r, z, wsID))
		if cards, err := s.reviewInbox(r.Context()); err == nil {
			for _, card := range cards {
				if _, ok, err := s.canViewWorkspaceDecisionCard(r, *wc, card); err == nil && ok {
					inboxBadge++
				}
			}
		}
		menus = append(menus, MenuEntry{ID: "inbox", Title: "결정 수신함", Path: "/inbox", Badge: inboxBadge})
		menus = append(appendWork(menus),
			MenuEntry{ID: "seats", Title: "컴패니언", Path: "/companions"},
			MenuEntry{ID: "agents", Title: "런타임 및 활동", Path: "/agents"},
			MenuEntry{ID: "hub", Title: "산출물 저장소", Path: "/hub"},
			MenuEntry{ID: "cost", Title: "비용 및 승인 품질", Path: "/cost"},
		)
		writeETagJSON(w, r, map[string]any{
			"zone":            z,
			"can_operate":     wc.canOperate(),
			"can_manage":      (wc.nodeAdmin || wc.isAdmin()) && wc.isSecure(),
			"node_admin":      wc.nodeAdmin,
			"workspace":       wc.current,
			"workspaces":      wc.choices,
			"can_switch_zone": s.authenticate(r) != privOpenOnly,
			"onboarding":      s.buildOnboardingStatus(r.Context(), z, wsID),
			"menus":           menus,
		})
		return
	}

	remoteCount := len(s.managedHandoffs(r, z))
	if z == zone.Secure && s.authenticate(r) == privSecureManager {
		inbox, _ := s.reviewInbox(r.Context())
		menus = append(menus, MenuEntry{ID: "inbox", Title: "결정 수신함", Path: "/inbox", Badge: len(inbox) + remoteCount})
	} else if s.canManageHandoffs(r, z) {
		menus = append(menus, MenuEntry{ID: "inbox", Title: "결정 수신함", Path: "/inbox", Badge: remoteCount})
	}
	menus = append(appendWork(menus),
		MenuEntry{ID: "hub", Title: "산출물 저장소", Path: "/hub"},
		MenuEntry{ID: "seats", Title: "컴패니언", Path: "/companions"},
		MenuEntry{ID: "agents", Title: "런타임 상태", Path: "/agents"},
		MenuEntry{ID: "cost", Title: "비용 및 승인 품질", Path: "/cost"},
	)
	writeETagJSON(w, r, map[string]any{
		"zone":            z,
		"can_switch_zone": s.authenticate(r) != privOpenOnly,
		"can_operate":     canOperate(r) || s.authenticate(r) == privSecureManager,
		"user_management": s.authenticate(r) == privSecureManager,
		"node_admin":      s.authenticate(r) == privSecureManager,
		"workspaces":      s.svc.Workspaces(),
		"external_login":  s.users.externalIssuer() != "",
		"can_manage":      s.authenticate(r) == privSecureManager,
		"onboarding":      s.buildOnboardingStatus(r.Context(), z, ""),
		"menus":           menus,
	})
}
