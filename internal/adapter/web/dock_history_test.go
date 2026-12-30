package web

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestDockHistoryPages(t *testing.T) {
	history := map[string][]app.SeatInquiry{}
	for i := range 25 {
		t := app.SeatInquiry{SeatID: "one", Zone: zone.Secure, SessionID: "main", InquiryID: fmt.Sprint(i), Question: "question", Answer: strings.Repeat("answer", 200)}
		history["one"] = append(history["one"], t, t)
	}
	for _, x := range []app.SeatInquiry{{SessionID: "foreign"}, {SessionID: "main", WorkspaceID: "other"}, {SessionID: "main", Zone: zone.Open}, {SessionID: "main", SeatID: "two"}} {
		if x.Zone == "" {
			x.Zone = zone.Secure
		}
		if x.SeatID == "" {
			x.SeatID = "one"
		}
		x.Answer = "forbidden"
		x.InquiryID = "other"
		history["one"] = append(history["one"], x)
	}
	type page struct {
		Messages []struct {
			Key     string          `json:"k"`
			Role    string          `json:"role"`
			Inquiry app.SeatInquiry `json:"inquiry"`
		} `json:"messages"`
		Before string                 `json:"next_before"`
		Index  map[string][]dockEntry `json:"dock_index"`
	}
	query := func(query string, status int) page {
		r := httptest.NewRequest("GET", "/api/seats?dock="+query, nil)
		w := httptest.NewRecorder()
		serveDockHistory(w, r, zone.Secure, "", map[string]archetype.Seat{"one": {}}, map[string]string{"one": "main"}, history, nil, nil)
		if w.Code != status || strings.Contains(w.Body.String(), "forbidden") {
			t.Fatal(w.Code, query)
		}
		var p page
		if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if p := query("summary", 200); len(p.Index["one"]) != 50 || len(p.Messages) > 0 {
		t.Fatal("bad boundary")
	}
	const base = "history&seat_id=one&session_id=main"
	latest := query(base, 200)
	implicit := query("history&seat_id=one", 200)
	if len(implicit.Messages) != 10 || implicit.Before != latest.Before || implicit.Messages[0].Role != "user" || implicit.Messages[1].Role != "assistant" {
		t.Fatal("default session or message roles")
	}
	if len(latest.Messages) != 10 || latest.Messages[0].Inquiry.InquiryID != "20" || latest.Messages[0].Inquiry.Answer != "" || latest.Messages[1].Inquiry.Question != "" {
		t.Fatal("latest")
	}
	history["one"] = append(history["one"], app.SeatInquiry{SeatID: "one", Zone: zone.Secure, SessionID: "main", InquiryID: "new", Answer: "new"})
	older := query(base+"&before="+latest.Before, 200)
	if len(older.Messages) != 20 || older.Messages[0].Inquiry.InquiryID != "10" {
		t.Fatal("cursor shifted")
	}
	oldest := query(base+"&before="+older.Before, 200)
	if len(oldest.Messages) != 20 || oldest.Before != "" {
		t.Fatal("oldest")
	}
	if len(query(base+"&keys="+latest.Messages[0].Key, 200).Messages) != 1 {
		t.Fatal("delta")
	}
	query(base+"&before=unknown", 409)
	query(base+"&keys="+strings.Repeat("a,", 20)+"b", 400)
	query(base+"&keys=a&before=b", 400)
	query("history&seat_id=one&session_id=", 404)
	query("history&seat_id=one&session_id=foreign", 404)
	query("history&seat_id=two&session_id=main", 404)
}

func TestDockHistoryCompletionAndMetadata(t *testing.T) {
	turns := []app.SeatInquiry{{Zone: zone.Secure, SeatID: "one", InquiryID: "id", SessionID: "main", RequestID: "req", Question: "question", Answer: "answer", Status: "running"}}
	entries := func() []dockEntry { return dockEntries(turns, zone.Secure, "", "private", "one", "main") }
	if got := entries(); len(got) != 1 || got[0].Key[0] != 'q' {
		t.Fatal("live output counted as completed")
	}
	turns[0].Status = "completed"
	before := entries()
	turns[0].UICommands = []app.UICommand{{Type: "navigate", Path: "/dashboard"}}
	after := entries()
	if len(after) != 2 || after[1].Request != "req" || after[1].Key != before[1].Key || after[1].Version == before[1].Version || after[0].Version != before[0].Version {
		t.Fatal("command change must update only the answer version")
	}
	if len(after[0].inquiry().UICommands) != 0 || len(after[1].inquiry().UICommands) != 1 {
		t.Fatal("commands must stay on answer")
	}
}
