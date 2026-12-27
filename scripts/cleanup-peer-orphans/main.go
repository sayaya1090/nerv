// Run from the repository root with go run ./scripts/cleanup-peer-orphans --help.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
)

var targets = map[string]string{
	"CASE-peer-0ff1fbc5311ddd04945a95eca007c650":    "CASE-373",
	"CASE-peer-267032617233d2966075ef29187002a5":    "CASE-374",
	"CASE-peer-267032617233d2966075ef29187002a5-r2": "CASE-374",
	"CASE-peer-2cec02aefa67a95f0ff82f724887a058":    "CASE-378",
	"CASE-peer-7d533adae2e599b2d3be9d217cef0c8d":    "CASE-NERV-969",
}

type result struct {
	Before, After app.PeerCleanupRow
	Action        string
	Error         string `json:",omitempty"`
}
type report struct {
	Apply                                                bool
	BeforeEligible, AfterEligible, Changed, Held, Errors int
	Results                                              []result
}

func run(ctx context.Context, root string, apply, extra bool, out io.Writer) error {
	st, err := jsonl.OpenExisting(root)
	if err != nil {
		return err
	}
	ids, err := st.ListCases(ctx)
	if err != nil {
		return err
	}
	for id := range targets {
		if i := sort.SearchStrings(ids, id); i == len(ids) || ids[i] != id {
			ids = append(ids, id)
			sort.Strings(ids)
		}
	}
	svc := app.NewService(st, nil)
	r := report{Apply: apply}
	for _, id := range ids {
		if !strings.HasPrefix(id, "CASE-peer-") {
			continue
		}
		parent, known := targets[id]
		before, err := svc.OfflinePeerCleanup(ctx, "nerv", id, parent, false)
		if !known && err == nil && (before.Archived || before.Reason == "outside scope" || before.Reason == "parent not finalized and archived") {
			continue
		}
		row := result{Before: before, After: before, Action: "held"}
		if err != nil {
			row.Error = err.Error()
		} else if before.Archived {
			row.Action = "unchanged"
		} else if before.Eligible {
			r.BeforeEligible++
			row.Action = "preview"
			if !known && !extra {
				row.Action = "additional: review only"
			} else if apply {
				// Re-read the ledgers and metadata inside the writer lock, then verify
				// with a new store and service so cached state cannot mask a failed write.
				attempt, writeErr := svc.OfflinePeerCleanup(ctx, "nerv", id, before.Parent, true)
				fresh, readErr := jsonl.OpenExisting(root)
				if readErr == nil {
					row.After, readErr = app.NewService(fresh, nil).OfflinePeerCleanup(ctx, "nerv", id, before.Parent, false)
				}
				switch {
				case writeErr != nil:
					row.Error = writeErr.Error()
				case readErr != nil:
					row.Error = readErr.Error()
				case !attempt.Eligible:
					row.Action = "held"
				case !row.After.Archived || before.State == "at_risk" && row.After.State != "closed":
					row.Error = "postcondition failed"
				default:
					row.Action = "archived"
					r.Changed++
				}
			}
		}
		if row.Error != "" {
			row.Action = "error"
			r.Errors++
		}
		if row.Action == "held" {
			r.Held++
		}
		if row.After.Eligible {
			r.AfterEligible++
		}
		r.Results = append(r.Results, row)
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	if err := enc.Encode(r); err != nil {
		return err
	}
	if r.Errors > 0 || apply && (r.AfterEligible > 0 || r.Held > 0) {
		return fmt.Errorf("review report: errors=%d held=%d eligible=%d", r.Errors, r.Held, r.AfterEligible)
	}
	return nil
}

func main() {
	root := flag.String("state", os.Getenv("NERV_DATA_DIR"), "existing coordinator state directory (defaults to NERV_DATA_DIR)")
	apply := flag.Bool("apply", false, "close failed attempts as discarded and archive eligible children")
	offline := flag.Bool("offline", false, "confirm all writers using this state directory have been stopped")
	extra := flag.Bool("include-additional", false, "also apply to additional eligible nerv/secure handoffs")
	flag.Parse()
	if *root == "" || flag.NArg() != 0 || *apply && !*offline {
		fmt.Fprintln(os.Stderr, "Set --state. Before --apply, stop NERV writers and confirm with --offline.")
		flag.Usage()
		os.Exit(2)
	}
	if err := run(context.Background(), *root, *apply, *extra, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
