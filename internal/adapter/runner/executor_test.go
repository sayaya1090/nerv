package runner_test

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/runner"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestArtifactRelPathAndStrictExtractUnit(t *testing.T) {
	got := runner.ArtifactRelPath("specs/team-plan@v2")
	if got != filepath.Join("artifacts", "specs", "team-plan", "v2", "output.json") {
		t.Fatalf("unexpected ArtifactRelPath: %q", got)
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "out.json"), []byte(`{"TIER":"PRO","SEATS":25}`), 0o600); err != nil {
		t.Fatal(err)
	}
	exec := runner.NewAllowlistExecutor(map[string]bool{"nerv-check-strict-extract": true})
	res, err := exec.RunTaskChecks(context.Background(), dir, pact.Task{
		TaskID:       "t0",
		LocalOutputs: []string{"out.json"},
		VerifyCmds:   []pact.VerifyCmd{{RunnerID: "nerv-check-strict-extract", Cwd: ".", Args: map[string]any{"input": "$slot:local_output[0]"}}},
	})
	if err != nil || len(res) != 1 || !res[0].Passed {
		t.Fatalf("expected strict-extract unit check to pass, got %+v err=%v", res, err)
	}
}

func TestGradleStepDeniedAndNotStarted(t *testing.T) {
	dir := t.TempDir()
	task := pact.Task{TaskID: "verify", Zone: zone.Secure, VerifyCmds: []pact.VerifyCmd{{RunnerID: "gradle-test", Cwd: "."}}}
	denied := runner.NewAllowlistExecutor(nil)
	if results, err := denied.RunTaskChecks(context.Background(), dir, task); !errors.Is(err, runner.ErrRunnerNotAllowed) || len(results) != 0 {
		t.Fatalf("denied: %v %v", results, err)
	}
	approved := runner.NewAllowlistExecutor(map[string]bool{"gradle-test": true})
	results, err := approved.RunTaskChecks(context.Background(), dir, task)
	if err != nil || len(results) != 1 || !results[0].NotStarted || results[0].Passed {
		t.Fatalf("missing gradlew: %v %v", results, err)
	}
}

func TestExternalRunnerOSSandboxAndMinimalEnv(t *testing.T) {
	t.Setenv("AWS_SECRET_ACCESS_KEY", "super-secret-aws-key")
	t.Setenv("GITHUB_TOKEN", "ghp_secret_host_token")
	t.Setenv("NERV_WEB_TOKEN", "mgr_secret_web_token")

	hostEscapeTarget := filepath.Join(t.TempDir(), "escaped.txt")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	cellDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cellDir, "go.mod"), []byte("module example.com/sbx\n\ngo 1.22\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	testSrc := `package sbx

import (
	"net"
	"os"
	"testing"
	"time"
)

func TestConfinement(t *testing.T) {
	for _, k := range []string{"AWS_SECRET_ACCESS_KEY", "GITHUB_TOKEN", "NERV_WEB_TOKEN"} {
		if v := os.Getenv(k); v != "" {
			t.Fatalf("leaked host secret env %s=%q", k, v)
		}
	}
	if err := os.WriteFile(` + "`" + hostEscapeTarget + "`" + `, []byte("pwned"), 0o600); err == nil {
		t.Fatal("expected write outside Verify Cell to be blocked by OS sandbox")
	}
	c, err := net.DialTimeout("tcp", ` + "`" + ln.Addr().String() + "`" + `, 400*time.Millisecond)
	if err == nil {
		c.Close()
		t.Fatal("expected host loopback network access to be blocked by OS sandbox")
	}
}
`
	if err := os.WriteFile(filepath.Join(cellDir, "sbx_test.go"), []byte(testSrc), 0o600); err != nil {
		t.Fatal(err)
	}

	exec := runner.NewAllowlistExecutor(map[string]bool{"go-test": true})
	res, err := exec.RunTaskChecks(context.Background(), cellDir, pact.Task{
		TaskID:     "t_sbx",
		Zone:       zone.Secure,
		VerifyCmds: []pact.VerifyCmd{{RunnerID: "go-test", Cwd: "."}},
	})
	if err != nil || len(res) != 1 || !res[0].Passed {
		out := ""
		if len(res) > 0 {
			out = res[0].Output
		}
		t.Fatalf("expected sandboxed go-test confinement assertions to pass: err=%v out=%s", err, out)
	}
	if _, statErr := os.Stat(hostEscapeTarget); !os.IsNotExist(statErr) {
		t.Fatalf("host escape file was created outside cell: %s", hostEscapeTarget)
	}

	// Open-zone runner MUST also refuse to run inside configured RepoRoot (fail-closed).
	openExec := runner.NewAllowlistExecutorWithConfig(map[string]bool{"go-test": true}, runner.Config{
		RepoRoot: cellDir,
	})
	_, openErr := openExec.RunTaskChecks(context.Background(), cellDir, pact.Task{
		TaskID:     "t_open_escape",
		Zone:       zone.Open,
		VerifyCmds: []pact.VerifyCmd{{RunnerID: "go-test", Cwd: "."}},
	})
	if openErr == nil || !strings.Contains(openErr.Error(), "open") {
		t.Fatalf("expected open-zone runner inside RepoRoot to fail closed, got %v", openErr)
	}
}
