package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type stubHelperDelegate struct {
	port.DelegateAdapter
	name   string
	family string
}

func (d stubHelperDelegate) Name() string        { return d.name }
func (d stubHelperDelegate) ModelFamily() string { return d.family }

func TestPactTaskHelpers_SchemaRunnersAccumulateAndPayloads(t *testing.T) {
	t.Parallel()
	cellDir := t.TempDir()
	customSchema := filepath.Join(cellDir, "schemas", "extract.json")
	if err := os.MkdirAll(filepath.Dir(customSchema), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(customSchema, []byte(`{"type":"object"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	task := pact.Task{
		TaskID:     "t1",
		Seat:       "dev",
		TaskClass:  "implement",
		Mode:       pact.ModeCellExecute,
		PlaybookID: "pb-1",
		Zone:       zone.Secure,
		Handoff:    pact.HandoffSpec{AnswerAs: "summary"},
		VerifyCmds: []pact.VerifyCmd{
			{RunnerID: "schema-check", Args: map[string]any{"schema": "schemas/extract.json"}},
			{RunnerID: "unit-tests"},
		},
		PublishArtifacts: []string{"report@v2"},
	}

	// 1. resolveConsultSchemaPath prefers existing cell schema over default.
	if got := resolveConsultSchemaPath(cellDir, task, "/default/schema.json"); got != customSchema {
		t.Fatalf("resolveConsultSchemaPath = %q, want %q", got, customSchema)
	}
	if got := resolveConsultSchemaPath(t.TempDir(), task, "/default/schema.json"); got != "/default/schema.json" {
		t.Fatalf("resolveConsultSchemaPath fallback = %q, want /default/schema.json", got)
	}

	// 2. evaluateTaskRunnerResults checks count + pass status.
	allOK, passed := evaluateTaskRunnerResults([]port.RunnerResult{
		{RunnerID: "schema-check", Passed: true},
		{RunnerID: "unit-tests", Passed: true},
	}, 2, nil)
	if !allOK || !slices.Equal(passed, []string{"schema-check", "unit-tests"}) {
		t.Fatalf("evaluateTaskRunnerResults(pass) = (%v, %v)", allOK, passed)
	}
	allOK2, passed2 := evaluateTaskRunnerResults([]port.RunnerResult{
		{RunnerID: "schema-check", Passed: true},
		{RunnerID: "unit-tests", Passed: false},
	}, 2, nil)
	if allOK2 || !slices.Equal(passed2, []string{"schema-check"}) {
		t.Fatalf("evaluateTaskRunnerResults(fail) = (%v, %v)", allOK2, passed2)
	}

	// 3. accumulateRunOutput sums tokens/duration and updates latest text/cache.
	var agg port.RunOutput
	accumulateRunOutput(&agg, port.RunOutput{Text: "turn1", ModelFamily: "fam-a", TokensUsed: 100, DurationMS: 500})
	accumulateRunOutput(&agg, port.RunOutput{Text: "turn2", ModelFamily: "fam-a", TokensUsed: 250, DurationMS: 700, NeedsUserInput: true, QuestionText: "confirm?"})
	if agg.Text != "turn2" || agg.TokensUsed != 350 || agg.DurationMS != 1200 || !agg.NeedsUserInput || agg.QuestionText != "confirm?" {
		t.Fatalf("unexpected accumulated RunOutput: %+v", agg)
	}

	// 4. collectTaskPublishArtifacts reads output.json and stamps GateReceipt.
	artPath := filepath.Join(cellDir, "artifacts", "report", "v2", "output.json")
	if err := os.MkdirAll(filepath.Dir(artPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(artPath, []byte(`{"ok":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	prod := stubHelperDelegate{name: "codex", family: "openai"}
	ver1 := stubHelperDelegate{name: "claude", family: "anthropic"}
	ver2 := stubHelperDelegate{name: "agy", family: "google"}
	pubs := collectTaskPublishArtifacts(
		cellDir, pact.Pact{CaseID: "CASE-128"}, task,
		archetype.Seat{SeatID: "dev", ArchetypeID: archetype.BackendDev},
		"rcpt-1", "", []string{"in@v1"}, passed, prod, ver1, false,
	)
	if len(pubs) != 1 || pubs[0].ArtifactURI != "report" || pubs[0].Version != 2 || pubs[0].Content != `{"ok":true}` || pubs[0].GateReceipt.VerifierDelegate != "claude" {
		t.Fatalf("unexpected collectTaskPublishArtifacts: %+v", pubs)
	}

	// 5. buildCellCompletedPayload & buildQuorumSplitGatePayload include optional fan_out fields only when > 0.
	cellRaw := buildCellCompletedPayload(task, prod, agg, "", 2)
	var cellMap map[string]any
	if err := json.Unmarshal(cellRaw, &cellMap); err != nil {
		t.Fatal(err)
	}
	if cellMap["fan_out_slot"] != float64(2) || cellMap["tokens_used"] != float64(350) {
		t.Fatalf("unexpected cell completed payload: %+v", cellMap)
	}

	splitRaw := buildQuorumSplitGatePayload(
		"rcpt-1", "sha-pact", "t1", port.Cell{RepoID: "nerv", BaseSHA: "b1", HeadSHA: "h1"},
		"", "dec-1", "cand-sha", nil, prod, ver1, ver2, false, nil, nil, pubs, 2,
	)
	var splitMap map[string]any
	if err := json.Unmarshal(splitRaw, &splitMap); err != nil {
		t.Fatal(err)
	}
	if splitMap["reason"] != "verify_quorum_split" || splitMap["fan_out"] != float64(2) || splitMap["second_verifier_delegate"] != "agy" {
		t.Fatalf("unexpected quorum split gate payload: %+v", splitMap)
	}
}

func TestStageTaskCellInputs_LocalBlobsAndTaintPropagation(t *testing.T) {
	t.Parallel()
	cellDir := t.TempDir()
	svc := NewService(nil, nil)
	var mu sync.Mutex
	task := pact.Task{
		TaskID:      "t1",
		Zone:        zone.Secure,
		LocalInputs: []string{"scratch/a.json"},
	}
	res, err := svc.stageTaskCellInputs(
		t.Context(), cellDir, task,
		map[string]bool{"ext@v1": true},
		&mu,
		map[string][]byte{"scratch/a.json": []byte(`{"x":1}`)},
		map[string][]string{"scratch/a.json": {"ext@v1"}},
		map[string]string{},
		true,
	)
	if err != nil {
		t.Fatalf("stageTaskCellInputs: %v", err)
	}
	if !res.sawExternal {
		t.Fatalf("expected sawExternal=true when local input has tainted provenance")
	}
	got, err := os.ReadFile(filepath.Join(cellDir, "scratch", "a.json"))
	if err != nil || string(got) != `{"x":1}` {
		t.Fatalf("expected staged local blob, got %q (err=%v)", string(got), err)
	}
}
