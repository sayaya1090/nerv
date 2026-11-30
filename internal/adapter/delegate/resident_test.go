package delegate

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestResidentConsultReusesChildAndReapsOnClose(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	d := NewCLIDelegate(Config{Harness: "claude", WorkerContext: ctx})
	defer d.CloseWorkers()
	home := t.TempDir()
	start := func(w *consultWorker) error {
		cmd := exec.Command("sh", "-c", `n=0
while IFS= read -r turn; do
 n=$((n+1))
 printf '{"type":"result","result":"%s/%s","usage":{"input_tokens":2,"cache_read_input_tokens":3}}\n' "$$" "$n"
done`)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		return d.serveResident(w, cmd, "", home, nil)
	}
	var pid string
	for _, n := range []string{"1", "2"} {
		out, err := d.consultResident(ctx, home, [32]byte{}, "run", "hello", nil, start)
		if err != nil {
			t.Fatal(err)
		}
		child, turn, ok := strings.Cut(out.Text, "/")
		if !ok || turn != n || (pid != "" && pid != child) {
			t.Fatalf("unexpected child response %q", out.Text)
		}
		if out.CacheUsage == nil || out.CacheUsage.InputTokens != 5 || out.CacheUsage.ReadTokens != 3 {
			t.Fatalf("usage = %+v", out.CacheUsage)
		}
		pid = child
	}
	d.CloseWorkers()
	if len(d.workers) != 0 {
		t.Fatal("worker still registered after shutdown")
	}
}

func TestAgyUsageStartsAtTurnOffset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "transcript.jsonl")
	old := "{\"step_index\":1,\"input_tokens\":1000,\"cache_read_tokens\":0}\n"
	step := "{\"step_index\":2,\"input_tokens\":20,\"cache_read_tokens\":80}\n"
	if err := os.WriteFile(path, []byte(old+step+step), 0600); err != nil {
		t.Fatal(err)
	}
	usage := agyTranscriptUsage(path, int64(len(old)))
	if usage == nil || usage.InputTokens != 100 || usage.ReadTokens != 80 {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestMagiOSSandboxedConsultAllowsReadCommandsWhileDenyingWriteTools(t *testing.T) {
	sbHome := t.TempDir()
	baseArgv, err := BuildConsultArgsWithModel("magi", "/repo", "", "")
	if err != nil {
		t.Fatal(err)
	}
	adjArgv, _, _, err := PrepareMagiRuntimeWithOptions(sbHome, "", Config{}.Endpoint, true, false, "", "", baseArgv, nil)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(adjArgv, " ")
	if !strings.Contains(joined, "-profile yolo") || !strings.Contains(joined, "-permission allow") {
		t.Fatalf("expected OS-sandboxed magi consult to allow read/bash commands (-profile yolo -permission allow), got %v", adjArgv)
	}
	cfgRaw, err := os.ReadFile(filepath.Join(sbHome, ".magi-cfg", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cfgRaw), `deny = ["Write(*)", "Edit(*)", "MultiEdit(*)", "CodingTask(*)"]`) {
		t.Fatalf("expected config.toml to deny write/edit tools while allowing read/bash inspection, got:\n%s", string(cfgRaw))
	}
}
