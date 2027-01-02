package delivery

import (
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"net/url"
	"slices"
	"strings"
)

// FeedbackChannel identifies where a user or operational observation originated.
type FeedbackChannel string

const (
	ChannelCustomerPortal FeedbackChannel = "customer_portal"
	ChannelSupportTicket  FeedbackChannel = "support_ticket"
	ChannelAppReview      FeedbackChannel = "app_review"
	ChannelQATesting      FeedbackChannel = "qa_testing"
	ChannelCanarySLO      FeedbackChannel = "canary_slo"
	ChannelPostmortem     FeedbackChannel = "postmortem"
)

// IsExternal reports whether ch originates from untrusted external inputs (open zone).
func (ch FeedbackChannel) IsExternal() bool {
	switch ch {
	case ChannelCustomerPortal, ChannelSupportTicket, ChannelAppReview:
		return true
	default:
		return false
	}
}

// Feedback represents an inbound user or operational signal prior to or linked with an Issue.
// FeedbackStatus tracks an inbound Feedback signal across Issue triage, Case execution, and completion.
type FeedbackStatus string

const (
	FeedbackOpen      FeedbackStatus = "open"
	FeedbackTriaged   FeedbackStatus = "triaged"
	FeedbackInCase    FeedbackStatus = "in_case"
	FeedbackVerified  FeedbackStatus = "verified"
	FeedbackScheduled FeedbackStatus = "scheduled"
	FeedbackReleased  FeedbackStatus = "released"
	FeedbackClosed    FeedbackStatus = "closed"
	FeedbackWontFix   FeedbackStatus = "wontfix"
)

type Feedback struct {
	FeedbackID      string          `json:"feedback_id"`
	Channel         FeedbackChannel `json:"channel"`
	OriginZone      zone.Zone       `json:"origin_zone"`
	ExternalSourced bool            `json:"external_sourced"`
	ExternalRef     string          `json:"external_ref,omitempty"`
	ExternalURL     string          `json:"external_url,omitempty"`
	UntaintedVia    string          `json:"untainted_via,omitempty"`
	Reporter        string          `json:"reporter"`
	Summary         string          `json:"summary"`
	LinkedIssueID   string          `json:"linked_issue_id,omitempty"`
	Status          FeedbackStatus  `json:"status,omitempty"`
	Archived        bool            `json:"archived,omitempty"`
	ArchivedAt      string          `json:"archived_at,omitempty"`
	CreatedAt       string          `json:"created_at"`
}

// DeriveFeedbackStatus computes the live FeedbackStatus synchronized with its linked Issue (when present).
func DeriveFeedbackStatus(fb Feedback, linked *Issue) FeedbackStatus {
	if linked != nil {
		switch linked.Status {
		case IssueTriaged:
			return FeedbackTriaged
		case IssueInCase:
			return FeedbackInCase
		case IssueVerified:
			return FeedbackVerified
		case IssueScheduled:
			return FeedbackScheduled
		case IssueReleased:
			return FeedbackReleased
		case IssueClosed:
			return FeedbackClosed
		case IssueWontFix:
			return FeedbackWontFix
		case IssueOpen:
			return FeedbackOpen
		}
	}
	if fb.Status != "" {
		return fb.Status
	}
	return FeedbackOpen
}

// IsTainted evaluates whether this feedback carries untrusted external prose that must pass
// Extractor Quarantine before entering a secure cell_execute prompt.
func (f Feedback) IsTainted() bool {
	return zone.IsTainted(f.ExternalSourced || f.Channel.IsExternal(), false, f.UntaintedVia)
}

// Severity ranks operational urgency for human triage.
type Severity string

const (
	SeverityCritical Severity = "critical"
	SeverityHigh     Severity = "high"
	SeverityMedium   Severity = "medium"
	SeverityLow      Severity = "low"
)

func (s Severity) Valid() bool {
	return s == SeverityCritical || s == SeverityHigh || s == SeverityMedium || s == SeverityLow
}

// IssueStatus tracks an Issue from initial report through Case resolution and Release shipment.
type IssueStatus string

const (
	IssueOpen      IssueStatus = "open"
	IssueTriaged   IssueStatus = "triaged"
	IssueInCase    IssueStatus = "in_case"
	IssueVerified  IssueStatus = "verified"
	IssueScheduled IssueStatus = "scheduled"
	IssueReleased  IssueStatus = "released"
	IssueClosed    IssueStatus = "closed"
	IssueWontFix   IssueStatus = "wontfix"
)

// Issue connects inbound Feedback signals to problem-solving Cases and outbound Releases.
// IssueTags separates observed source metadata from optional model classifications.
type IssueTags struct {
	Labels      []string      `json:"labels,omitempty"`
	ErrorCodes  []string      `json:"error_codes,omitempty"`
	Attachments []string      `json:"attachments,omitempty"`
	Handling    IssueHandling `json:"handling,omitempty"`
	Features    []string      `json:"features,omitempty"`
	TargetRepos []string      `json:"target_repos,omitempty"`
}

// IssueComment records a discussion comment synchronized from an external tracker issue
// so operators and agents can inspect symptom details added in follow-up replies.
type IssueComment struct {
	ID        string `json:"id,omitempty"`
	Author    string `json:"author,omitempty"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at,omitempty"`
	URL       string `json:"url,omitempty"`
}

type Issue struct {
	OriginalBody       string            `json:"-"` // First ledger body, for immutable review context.
	HandlingOverride   IssueHandling     `json:"handling_override,omitempty"`
	SourceConnector    string            `json:"source_connector,omitempty"`
	SourceRepo         string            `json:"source_repo,omitempty"`
	SourceCreatedAt    string            `json:"source_created_at,omitempty"`
	Tags               IssueTags         `json:"tags,omitempty"`
	ClassificationKey  string            `json:"classification_key,omitempty"`
	IssueID            string            `json:"issue_id"`
	Title              string            `json:"title"`
	Body               string            `json:"body,omitempty"`
	Comments           []IssueComment    `json:"comments,omitempty"`
	Kind               string            `json:"kind"` // bug | regression | perf | security | feature | stale_artifact
	Severity           Severity          `json:"severity"`
	Status             IssueStatus       `json:"status"`
	ExternallyVerified bool              `json:"externally_verified,omitempty"`
	Zone               zone.Zone         `json:"zone"`
	WorkspaceID        string            `json:"workspace_id,omitempty"`
	OwnerSeat          string            `json:"owner_seat,omitempty"`
	FeedbackIDs        []string          `json:"feedback_ids,omitempty"`
	UntaintedVia       string            `json:"untainted_via,omitempty"`
	ActiveCaseID       string            `json:"active_case_id,omitempty"`
	ExternalRef        string            `json:"external_ref,omitempty"`
	ExternalURL        string            `json:"external_url,omitempty"`
	ExternalPRRefs     []string          `json:"external_pr_refs,omitempty"`
	ExternalPRURLs     map[string]string `json:"external_pr_urls,omitempty"`
	TargetReleaseID    string            `json:"target_release_id,omitempty"`
	ResolutionKind     string            `json:"resolution_kind,omitempty"`
	ResolutionNote     string            `json:"resolution_note,omitempty"`
	ClosedBySeat       string            `json:"closed_by_seat,omitempty"`
	Archived           bool              `json:"archived,omitempty"`
	ArchivedAt         string            `json:"archived_at,omitempty"`
	CreatedAt          string            `json:"created_at"`
}

// IsTainted propagates taint from any linked external Feedback onto this Issue unless cleared
// by a verified strict_extract or human_approval receipt (ARCHITECTURE.md §3.3).
func (iss Issue) IsTainted(feedbackByID map[string]Feedback) bool {
	hasTaintedFB := false
	for _, fid := range iss.FeedbackIDs {
		if fb, ok := feedbackByID[fid]; ok && fb.IsTainted() {
			hasTaintedFB = true
			break
		}
	}
	return zone.IsTainted(iss.Zone == zone.Open, hasTaintedFB, iss.UntaintedVia)
}

// ValidateIssue checks required human-facing fields on an Issue.
func ValidateIssue(iss Issue) error {
	if strings.TrimSpace(iss.IssueID) == "" || strings.TrimSpace(iss.Title) == "" {
		return errors.New("issue_id and title are required")
	}
	if !iss.Severity.Valid() {
		return fmt.Errorf("invalid severity %q", iss.Severity)
	}
	if !iss.Zone.Valid() {
		return zone.ErrInvalidZone
	}
	return nil
}

// StripHiddenCaseLink removes a non-visible `ActiveCaseID` from an Issue copy and downgrades
// `in_case` back to `triaged` while preserving terminal states (`verified`, `closed`, `released`, `wontfix`).
func StripHiddenCaseLink(iss Issue) Issue {
	iss.ActiveCaseID = ""
	if iss.Status == IssueInCase {
		iss.Status = IssueTriaged
	}
	return iss
}

// ProjectIssueForZone returns a zone-projected copy of `iss` for `readerZone`, enforcing a single
// canonical visibility rule across `ListIssues`, `loadConsistentDeliverySnapshot`, Release Markdowns,
// and Web BFF responses:
//   - `open` readers cannot see `secure` issues, have any non-open `ActiveCaseID` stripped (converting
//     `in_case` -> `triaged`), and have any non-open `TargetReleaseID` cleared when `openReleaseIDs != nil`.
//   - `secure` readers see `open -> secure` cross-zone Case bindings restored from `secureCrossZoneCases`.
func ProjectIssueForZone(
	iss Issue,
	readerZone zone.Zone,
	openCaseIDs map[string]bool,
	openReleaseIDs map[string]bool,
	secureCrossZoneCases map[string]string,
) (Issue, bool) {
	if !readerZone.Valid() {
		return Issue{}, false
	}
	if readerZone == zone.Open {
		if iss.Zone != zone.Open {
			return Issue{}, false
		}
		if iss.ActiveCaseID != "" && !openCaseIDs[iss.ActiveCaseID] {
			iss = StripHiddenCaseLink(iss)
		}
		if openReleaseIDs != nil && iss.TargetReleaseID != "" && !openReleaseIDs[iss.TargetReleaseID] {
			iss.TargetReleaseID = ""
		}
		return iss, true
	}
	if iss.Zone == zone.Open && iss.ActiveCaseID == "" && len(secureCrossZoneCases) > 0 {
		if secCaseID := strings.TrimSpace(secureCrossZoneCases[iss.IssueID]); secCaseID != "" {
			iss.ActiveCaseID = secCaseID
			if iss.Status == IssueOpen || iss.Status == IssueTriaged {
				iss.Status = IssueInCase
			}
		}
	}
	return iss, true
}

// ProjectIssuesForZone projects an entire Issue map for `readerZone` via `ProjectIssueForZone`.
func ProjectIssuesForZone(
	raw map[string]Issue,
	readerZone zone.Zone,
	openCaseIDs map[string]bool,
	openReleaseIDs map[string]bool,
	secureCrossZoneCases map[string]string,
) map[string]Issue {
	out := make(map[string]Issue, len(raw))
	for id, iss := range raw {
		if projected, ok := ProjectIssueForZone(iss, readerZone, openCaseIDs, openReleaseIDs, secureCrossZoneCases); ok {
			out[id] = projected
		}
	}
	return out
}

// ExternalLink represents a zone-filtered, scheme-validated external tracker/PR/incident reference for Web UI rendering.
type ExternalLink struct {
	Provider string `json:"provider"`
	Kind     string `json:"kind"` // "issue" | "pr" | "incident" | "tracker"
	Ref      string `json:"ref"`
	Label    string `json:"label"`
	URL      string `json:"url,omitempty"`
}

// SanitizeExternalHTTPURL accepts only valid absolute http/https URLs without embedded credentials.
func SanitizeExternalHTTPURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User != nil {
		return ""
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return ""
	}
	return u.String()
}

// ResolveExternalLinks converts canonical external_ref and external_pr_refs (plus stored or connector-derived URLs)
// into deduplicated ExternalLink items for UI display.
func ResolveExternalLinks(extRef, extURL string, prRefs []string, prURLs map[string]string, providerOrigins map[string]string) []ExternalLink {
	var out []ExternalLink
	seen := make(map[string]bool)
	addLink := func(ref, explicitURL string, isPR bool) {
		r := strings.TrimSpace(ref)
		if r == "" || seen[r] {
			return
		}
		seen[r] = true
		link := buildExternalLink(r, explicitURL, isPR, providerOrigins)
		out = append(out, link)
	}
	if strings.TrimSpace(extRef) != "" {
		isPR := slices.Contains(prRefs, strings.TrimSpace(extRef)) || strings.Contains(extRef, "!")
		u := extURL
		if u == "" && prURLs != nil {
			u = prURLs[strings.TrimSpace(extRef)]
		}
		addLink(extRef, u, isPR)
	}
	for _, pr := range prRefs {
		u := ""
		if prURLs != nil {
			u = prURLs[strings.TrimSpace(pr)]
		}
		addLink(pr, u, true)
	}
	return out
}

func buildExternalLink(ref, explicitURL string, isPR bool, origins map[string]string) ExternalLink {
	safeURL := SanitizeExternalHTTPURL(explicitURL)
	provider, rest, hasColon := strings.Cut(ref, ":")
	if !hasColon {
		return ExternalLink{Provider: "external", Kind: "tracker", Ref: ref, Label: ref, URL: safeURL}
	}
	prov := strings.ToLower(strings.TrimSpace(provider))
	origin := ""
	if origins != nil {
		origin = strings.TrimRight(SanitizeExternalHTTPURL(origins[prov]), "/")
	}
	switch prov {
	case "github":
		repo, num, ok := strings.Cut(rest, "#")
		label := "GitHub " + rest
		if ok {
			if isPR {
				label = "GitHub PR #" + num
			} else {
				label = "GitHub #" + num
			}
			if safeURL == "" {
				webBase := "https://github.com"
				if origin != "" && origin != "https://api.github.com" {
					webBase = strings.TrimSuffix(origin, "/api/v3")
				}
				seg := "issues"
				if isPR {
					seg = "pull"
				}
				safeURL = SanitizeExternalHTTPURL(fmt.Sprintf("%s/%s/%s/%s", webBase, repo, seg, num))
			}
		}
		kind := "issue"
		if isPR {
			kind = "pr"
		}
		return ExternalLink{Provider: "github", Kind: kind, Ref: ref, Label: label, URL: safeURL}

	case "gitlab":
		if idx := strings.LastIndex(rest, "!"); idx > 0 {
			repo, iid := rest[:idx], rest[idx+1:]
			if safeURL == "" {
				webBase := "https://gitlab.com"
				if origin != "" {
					webBase = strings.TrimSuffix(origin, "/api/v4")
				}
				safeURL = SanitizeExternalHTTPURL(fmt.Sprintf("%s/%s/-/merge_requests/%s", webBase, repo, iid))
			}
			return ExternalLink{Provider: "gitlab", Kind: "pr", Ref: ref, Label: "GitLab MR !" + iid, URL: safeURL}
		}
		if idx := strings.LastIndex(rest, "#"); idx > 0 {
			repo, iid := rest[:idx], rest[idx+1:]
			if safeURL == "" {
				webBase := "https://gitlab.com"
				if origin != "" {
					webBase = strings.TrimSuffix(origin, "/api/v4")
				}
				safeURL = SanitizeExternalHTTPURL(fmt.Sprintf("%s/%s/-/issues/%s", webBase, repo, iid))
			}
			return ExternalLink{Provider: "gitlab", Kind: "issue", Ref: ref, Label: "GitLab #" + iid, URL: safeURL}
		}
		return ExternalLink{Provider: "gitlab", Kind: "issue", Ref: ref, Label: "GitLab " + rest, URL: safeURL}

	case "jira":
		if safeURL == "" && origin != "" {
			safeURL = SanitizeExternalHTTPURL(origin + "/browse/" + url.PathEscape(rest))
		}
		return ExternalLink{Provider: "jira", Kind: "issue", Ref: ref, Label: "Jira " + rest, URL: safeURL}

	case "linear":
		return ExternalLink{Provider: "linear", Kind: "issue", Ref: ref, Label: "Linear " + rest, URL: safeURL}

	case "sentry":
		short := rest
		if idx := strings.LastIndex(rest, "#"); idx >= 0 {
			short = "#" + rest[idx+1:]
		}
		return ExternalLink{Provider: "sentry", Kind: "incident", Ref: ref, Label: "Sentry " + short, URL: safeURL}

	case "alertmanager":
		short := rest
		if idx := strings.LastIndex(rest, "#"); idx >= 0 {
			short = "#" + rest[idx+1:]
		}
		return ExternalLink{Provider: "alertmanager", Kind: "incident", Ref: ref, Label: "Alert " + short, URL: safeURL}

	case "slack":
		return ExternalLink{Provider: "slack", Kind: "tracker", Ref: ref, Label: "Slack " + rest, URL: safeURL}

	case "confluence":
		return ExternalLink{Provider: "confluence", Kind: "doc", Ref: ref, Label: "Confluence " + rest, URL: safeURL}

	case "obsidian":
		return ExternalLink{Provider: "obsidian", Kind: "doc", Ref: ref, Label: "Obsidian " + rest, URL: safeURL}

	case "argocd":
		return ExternalLink{Provider: "argocd", Kind: "gitops", Ref: ref, Label: "Argo CD " + rest, URL: safeURL}

	case "prometheus":
		return ExternalLink{Provider: "prometheus", Kind: "canary", Ref: ref, Label: "Prometheus " + rest, URL: safeURL}

	default:
		return ExternalLink{Provider: prov, Kind: "tracker", Ref: ref, Label: prov + ":" + rest, URL: safeURL}
	}
}
