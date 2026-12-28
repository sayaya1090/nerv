package work

import (
	"net/url"
	"slices"
	"strings"
)

type ItemPage struct {
	Items      []WorkItem `json:"items"`
	Total      int        `json:"total"`
	NextCursor string     `json:"next_cursor,omitempty"`
}

// Item IDs are only unique within their kind. An unqualified collision
// is unresolved even if a search or status filter hides one of the items.
func FindItem(items []WorkItem, kind Kind, id string) (WorkItem, bool) {
	var found WorkItem
	for _, item := range items {
		if item.ID != id || (kind != "" && item.Kind != kind) {
			continue
		}
		if found.ID != "" {
			return WorkItem{}, false
		}
		found = item
	}
	return found, found.ID != ""
}

func PageItems(items []WorkItem, q Query) ItemPage {
	rows := make([]WorkItem, 0, len(items))
	needle := strings.ToLower(strings.TrimSpace(q.Search))
	for _, it := range items {
		if q.Kind != "" && it.Kind != q.Kind || q.SeatID != "" && it.SeatID != q.SeatID || q.Status != "" && it.Status != q.Status {
			continue
		}
		if needle != "" && !slices.ContainsFunc([]string{it.ID, it.Title, it.SeatID, q.SeatNames[it.SeatID], it.SourceRoutineID, it.SourceRoutineRunID}, func(v string) bool { return strings.Contains(strings.ToLower(v), needle) }) {
			continue
		}
		rows = append(rows, it)
	}
	key := func(it WorkItem) string { return string(it.Kind) + "/" + url.PathEscape(it.ID) }
	slices.SortFunc(rows, func(a, b WorkItem) int { return strings.Compare(key(a), key(b)) })
	page := ItemPage{Total: len(rows)}
	if q.Cursor != "" {
		i := slices.IndexFunc(rows, func(it WorkItem) bool { return key(it) == q.Cursor })
		if i < 0 {
			rows = rows[:0]
		} else {
			rows = rows[i+1:]
		}
	}
	if q.Limit <= 0 {
		q.Limit = 50
	}
	if limit := min(q.Limit, 200); len(rows) > limit {
		rows = rows[:limit]
		page.NextCursor = key(rows[limit-1])
	}
	page.Items = rows
	return page
}
