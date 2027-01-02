package runner

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"os"
	"os/exec"
	"runtime"
)

// Only repeatable sandboxed test commands have a stable reuse identity.
// Deployment, integration and commands with arbitrary arguments always run.
func (e *AllowlistExecutor) CheckIdentity(id string) string {
	if e.cfg.DisableOSSandbox || !e.allowed[id] || (id != "go-test" && id != "cargo-test") {
		return ""
	}
	command, args, err := buildExternalArgv("", pact.VerifyCmd{RunnerID: id, Cwd: "."})
	if err != nil {
		return ""
	}
	tool, err := exec.LookPath(command)
	if err != nil {
		return ""
	}
	bin, err := os.ReadFile(tool)
	if err != nil {
		return ""
	}
	host, err := os.Hostname()
	if err != nil {
		return ""
	}
	raw, err := json.Marshal([]any{"sandbox-step-v1", runtime.GOOS, runtime.GOARCH, runtime.Version(), host, e.cfg, tool, sha256.Sum256(bin), args, os.Getenv("PATH")})
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}
