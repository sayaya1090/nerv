package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func writeVerificationFixture(t *testing.T, p, value string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestVerificationProtectedSnapshot(t *testing.T) {
	const workflow = ".github/workflows/test.yml"
	const module = "mod/golang.org/x/sys@v0.50.0/.gitattributes"
	for _, path := range []string{"dist/1582/base", "dist/fix121/ref", "dist/fix123/ref", "dist/1580", "services/submission"} {
		t.Run(path, func(t *testing.T) {
			cell := t.TempDir()
			writeVerificationFixture(t, filepath.Join(cell, workflow), "same")
			before := snapshotProtectedCellPaths(cell)
			target, protected := workflow, ".github"
			if path == "dist/1580" {
				target, protected = module, module
			}
			writeVerificationFixture(t, filepath.Join(cell, path, target), "same")
			if changes := diffProtectedCellPaths(cell, before); !slices.Contains(changes, path+"/"+protected) {
				t.Fatal(changes)
			}
		})
	}
	for _, mode := range []string{"base", "mod", "both", "create", "modify", "delete", "symlink"} {
		t.Run(mode, func(t *testing.T) {
			cell, external := t.TempDir(), t.TempDir()
			original := filepath.Join(cell, workflow)
			if mode != "create" {
				writeVerificationFixture(t, original, "same")
			}
			before := snapshotProtectedCellPaths(cell)
			if mode != "mod" {
				writeVerificationFixture(t, filepath.Join(external, "base", workflow), "same")
			}
			if mode != "base" {
				writeVerificationFixture(t, filepath.Join(external, module), "module")
			}
			if changes := diffProtectedCellPaths(cell, before); len(changes) != 0 {
				t.Fatal(changes)
			}
			switch mode {
			case "create", "modify":
				writeVerificationFixture(t, original, "changed")
			case "delete":
				if err := os.Remove(original); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				alias := filepath.Join(external, "alias")
				if err := os.Symlink(original, alias); err != nil {
					t.Fatal(err)
				}
				writeVerificationFixture(t, alias, "changed")
			default:
				return
			}
			if changes := diffProtectedCellPaths(cell, before); !slices.Contains(changes, ".github") {
				t.Fatal(changes)
			}
		})
	}
}

type verificationFixtureDelegate struct {
	reportOnlyDelegate
	dir  string
	fail bool
}

func (d *verificationFixtureDelegate) Execute(_ context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	if req.Task.AllowProtectedPaths || !strings.Contains(req.DirectPrompt, "NERV_VERIFY_DIR") || !strings.Contains(req.DirectPrompt, "NERV_VERIFY_GOMODCACHE") {
		return port.RunOutput{}, errors.New("missing verification instructions or unexpected grant")
	}
	for _, name := range []string{"base/.github", "mod/github.com/coreos/go-oidc/v3@v3.21.0/.github"} {
		if err := os.MkdirAll(filepath.Join(d.dir, name), 0700); err != nil {
			return port.RunOutput{}, err
		}
	}
	if d.fail {
		return port.RunOutput{}, errors.New("TestExample: expected 42, got 41")
	}
	return port.RunOutput{Text: "모든 작업을 완료했습니다."}, nil
}

func TestVerificationTurn(t *testing.T) {
	for _, fail := range []bool{false, true} {
		ctx := t.Context()
		d := &verificationFixtureDelegate{dir: t.TempDir(), fail: fail}
		svc, _ := setupCheckpointTestEnv(t, d, nil)
		const id = "CASE-VERIFY-TEMP"
		if _, err := svc.OpenCase(ctx, id, "검증 공간", zone.Secure, 30, 1); err != nil {
			t.Fatal(err)
		}
		_, err := svc.SolveCaseAutonomously(ctx, AutonomousSolveRequest{CaseID: id, SeatID: "magi", SessionID: "verify", TargetBranch: "main"})
		if fail {
			if err == nil || !strings.Contains(err.Error(), "TestExample: expected 42, got 41") {
				t.Fatalf("lost original failure: %v", err)
			}
		} else if err != nil {
			t.Fatal(err)
		}
		c, _, err := svc.LoadCaseWithEvents(ctx, id)
		if err != nil || (!fail && hasUnresolvedBlockingDecision(c)) {
			t.Fatalf("unexpected decision: %v", err)
		}
		cp, _, err := svc.pendingCaseCheckpoint(ctx, id)
		if err != nil || cp.Head != "" {
			t.Fatalf("unexpected checkpoint %v: %v", cp, err)
		}
	}
}
