package delegate

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func (c *consultOnlyDelegate) QuotaBinding() string {
	if p, ok := c.inner.(port.ProviderQuotaReader); ok {
		return p.QuotaBinding()
	}
	return ""
}
func (c *consultOnlyDelegate) ReadProviderQuota(ctx context.Context) port.QuotaReading {
	if p, ok := c.inner.(port.ProviderQuotaReader); ok {
		return p.ReadProviderQuota(ctx)
	}
	return port.QuotaReading{Status: "unsupported"}
}

// The native Codex login is the same binding staged by StageNativeHarnessCredentials.
// Only inspect file metadata on list requests. Rotations invalidate cached observations.
func (d *CLIDelegate) QuotaBinding() string {
	if d.cfg.Harness != "codex" || d.cfg.Zone == zone.Open || d.cfg.IsolateSecureNetwork || d.cfg.Endpoint.Name != "" || d.cfg.Endpoint.BaseURL != "" || len(d.cfg.Endpoint.AllowedDomains) > 0 {
		return ""
	}
	home, err := userHomeDirForCredSync()
	if err != nil || home == "" {
		return ""
	}
	key := d.binaryName()
	for _, name := range []string{"auth.json", "config.toml"} {
		info, err := os.Stat(filepath.Join(home, ".codex", name))
		if os.IsNotExist(err) {
			key += ":absent"
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return ""
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			return ""
		}
		key += fmt.Sprintf(":%d:%d:%d:%d", stat.Dev, stat.Ino, info.ModTime().UnixNano(), info.Size())
	}
	return key
}

// ReadProviderQuota never starts a thread or turn and never forwards raw RPC diagnostics.
func (d *CLIDelegate) ReadProviderQuota(ctx context.Context) port.QuotaReading {
	if d.QuotaBinding() == "" {
		return port.QuotaReading{Status: "unsupported"}
	}
	fail := port.QuotaReading{Status: "error"}
	bin, err := exec.LookPath(d.binaryName())
	if err != nil {
		return fail
	}
	root, err := NervRuntimeTempRoot()
	if err != nil {
		return fail
	}
	home, err := os.MkdirTemp(root, "usage-")
	if err != nil {
		return fail
	}
	defer os.RemoveAll(home)
	tmp, work := filepath.Join(home, "tmp"), filepath.Join(home, "work")
	if os.Mkdir(tmp, 0700) != nil || os.Mkdir(work, 0700) != nil {
		return fail
	}
	StageNativeHarnessCredentials("codex", home)
	// No project or user-supplied MCP servers are needed for the account API.
	if err := os.Remove(filepath.Join(home, ".codex", "config.toml")); err != nil && !os.IsNotExist(err) {
		return fail
	}
	args := []string{"app-server", "--listen", "stdio://"}
	if !d.cfg.DisableOSSandbox {
		bin, args, err = WrapWithOSSandbox(bin, args, SandboxSpec{Zone: zone.Secure,
			Workdir: work, SandboxHome: home, SandboxTmp: tmp, ReadOnlyWorkdir: true,
			AllowedReadFiles: []string{bin}, DeniedReadPaths: d.effectiveDeniedReadPaths(work, zone.Secure)})
		if err != nil {
			return fail
		}
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = work
	cmd.Env = BuildSanitizedEnv(os.Environ(), home, tmp, zone.Secure, zone.EndpointProfile{}, "", "", nil)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	in, err := cmd.StdinPipe()
	if err != nil {
		return fail
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return fail
	}
	defer out.Close()
	if cmd.Start() != nil {
		return fail
	}
	defer func() { _ = cmd.Cancel(); _ = cmd.Wait() }()
	return readCodexUsage(in, out)
}

// Codex app-server v2, generated from codex-cli 0.180.0. Ignore notifications,
// unrelated buckets, account identifiers and provider-supplied free text.
func readCodexUsage(in io.Writer, out io.Reader) port.QuotaReading {
	fail := port.QuotaReading{Status: "error"}
	scanner := bufio.NewScanner(io.LimitReader(out, 4<<20))
	scanner.Buffer(nil, 1<<20)
	rpc := nativeRPC{input: json.NewEncoder(in)}
	for _, req := range []struct {
		method string
		params any
	}{
		{"initialize", map[string]any{"clientInfo": map[string]string{"name": "nerv", "version": "1"}}},
		{"account/rateLimits/read", map[string]bool{"excludeResetCreditDetails": true}},
	} {
		id, err := rpc.send(req.method, req.params, true)
		if err != nil {
			return fail
		}
		for {
			if !scanner.Scan() {
				return fail
			}
			var frame struct {
				ID     json.RawMessage
				Method string
				Result json.RawMessage
				Error  *struct {
					Code    int
					Message string
				}
			}
			if json.Unmarshal(scanner.Bytes(), &frame) != nil || frame.Method != "" || string(frame.ID) != id {
				continue
			}
			if e := frame.Error; e != nil {
				msg := strings.ToLower(e.Message)
				switch {
				case e.Code == -32601 || strings.Contains(msg, "not supported") || strings.Contains(msg, "unsupported"):
					fail.Status = "unsupported"
				case e.Code == 401 || strings.Contains(msg, "401") || strings.Contains(msg, "unauthorized") || strings.Contains(msg, "not logged in") || strings.Contains(msg, "authentication required") || strings.Contains(msg, "not authenticated") || strings.Contains(msg, "token expired"):
					fail.Status = "auth_expired"
				case e.Code == 429 || strings.Contains(msg, "429") || strings.Contains(msg, "rate limited") || strings.Contains(msg, "rate limit exceeded") || strings.Contains(msg, "too many requests"):
					fail.Status = "rate_limited"
				}
				return fail
			}
			if req.method == "account/rateLimits/read" {
				return parseCodexUsage(frame.Result)
			}
			if _, err := rpc.send("initialized", map[string]any{}, false); err != nil {
				return fail
			}
			break
		}
	}
	return fail
}

type codexUsageWindow struct {
	UsedPercent        *float64
	WindowDurationMins *int64
	ResetsAt           *int64
}
type codexBucket struct {
	Primary, Secondary *codexUsageWindow
	IndividualLimit    *struct {
		Unit, Used, Limit string
		RemainingPercent  *float64
		ResetsAt          *int64
	}
}

func parseCodexUsage(raw json.RawMessage) port.QuotaReading {
	var response struct {
		RateLimits          *codexBucket
		RateLimitsByLimitID map[string]*codexBucket
	}
	if json.Unmarshal(raw, &response) != nil || (response.RateLimits == nil && response.RateLimitsByLimitID == nil) {
		return port.QuotaReading{Status: "error"}
	}
	// The legacy field mirrors the main bucket. Never sum it with the per-limit view.
	bucket := response.RateLimitsByLimitID["codex"]
	if bucket == nil {
		bucket = response.RateLimits
	}
	result := port.QuotaReading{Status: "unknown"}
	if bucket == nil {
		return result
	}
	add := func(id string, w *codexUsageWindow) {
		if w == nil {
			return
		}
		win := port.ProviderWindow{ID: id, ResetAt: quotaReset(w.ResetsAt)}
		if n := w.WindowDurationMins; n != nil && *n > 0 && *n <= math.MaxInt64/60 {
			v := *n * 60
			win.DurationSeconds = &v
		}
		if used := w.UsedPercent; used != nil && *used >= 0 && *used <= 100 {
			pct := 100 - *used
			win.RemainingPct = &pct
			result.Status = "ok"
		}
		result.Windows = append(result.Windows, win)
	}
	add("primary", bucket.Primary)
	add("secondary", bucket.Secondary)
	if cap := bucket.IndividualLimit; cap != nil {
		w := port.ProviderWindow{ID: "individual", Used: quotaAmount(cap.Used), Limit: quotaAmount(cap.Limit), ResetAt: quotaReset(cap.ResetsAt)}
		unit := cap.Unit
		if unit == "credit" {
			unit = "credits"
		}
		if unit == "usd" || unit == "credits" {
			w.Unit = &unit
		}
		if p := cap.RemainingPercent; w.Limit != nil && p != nil && *p >= 0 && *p <= 100 {
			w.RemainingPct = p
		}
		if w.Used != nil || w.Limit != nil {
			result.Status = "ok"
		}
		result.Windows = append(result.Windows, w)
	}
	return result
}
func quotaAmount(s string) *float64 {
	n, err := strconv.ParseFloat(s, 64)
	if err != nil || n < 0 || math.IsNaN(n) || math.IsInf(n, 0) {
		return nil
	}
	return &n
}
func quotaReset(seconds *int64) *time.Time {
	if seconds == nil || *seconds <= 0 || *seconds > 253402300799 {
		return nil
	}
	t := time.Unix(*seconds, 0).UTC()
	return &t
}
