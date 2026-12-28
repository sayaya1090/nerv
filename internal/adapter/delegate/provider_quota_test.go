package delegate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestProviderQuotaCodexProtocol(t *testing.T) {
	const sample = `{"accountId":"never-emit","rateLimits":{"primary":{"usedPercent":0}},"rateLimitsByLimitId":{"codex":{"primary":{"usedPercent":87.5,"windowDurationMins":300,"resetsAt":1798761600},"secondary":{"usedPercent":100,"windowDurationMins":10080,"resetsAt":1799366400},"individualLimit":{"used":"3.5","limit":"10","unit":"credit","remainingPercent":65}},"another":{"primary":{"usedPercent":99}}}}`
	var buf bytes.Buffer
	q := readCodexUsage(&buf, strings.NewReader("{\"id\":1,\"result\":{}}\n{\"method\":\"notice\"}\n"+`{"id":2,"result":`+sample+"}\n"))
	if q.Status != "ok" || len(q.Windows) != 3 {
		t.Fatalf("%+v", q)
	}
	a, b, c := q.Windows[0], q.Windows[1], q.Windows[2]
	if *a.RemainingPct != 12.5 || *b.RemainingPct != 0 || *a.DurationSeconds != 18000 || *b.DurationSeconds != 604800 || a.ResetAt.Unix() != 1798761600 || *c.Unit != "credits" || *c.Used != 3.5 || *c.Limit != 10 {
		t.Fatal(q)
	}
	raw, _ := json.Marshal(q)
	if bytes.Contains(raw, []byte("never-emit")) {
		t.Fatal("account leak")
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("unexpected request count %d", len(lines))
	}
	for i, m := range []string{"initialize", "initialized", "account/rateLimits/read"} {
		var req struct{ Method string }
		if json.Unmarshal([]byte(lines[i]), &req) != nil || req.Method != m {
			t.Fatal(lines[i])
		}
	}
	for input, want := range map[string]string{
		`{"rateLimits":{}}`: "unknown", `{"rateLimits":{"primary":{"usedPercent":null}}}`: "unknown",
		`{"rateLimits":{"primary":{"usedPercent":101}}}`:                                             "unknown",
		`{"rateLimits":{"primary":{"usedPercent":0}}}`:                                               "ok",
		`{"rateLimits":{"individualLimit":{"used":"5","limit":"unlimited","remainingPercent":100}}}`: "ok",
		`{"rateLimits":{"primary":{"usedPercent":"invalid"}}}`:                                       "error",
	} {
		got := parseCodexUsage(json.RawMessage(input))
		if got.Status != want {
			t.Fatalf("%s: %+v", input, got)
		}
		if strings.Contains(input, "unlimited") && got.Windows[0].RemainingPct != nil {
			t.Fatal("unlimited is not 100%")
		}
		if strings.Contains(input, "Percent\":0") && *got.Windows[0].RemainingPct != 100 {
			t.Fatal("reset not reflected")
		}
	}
	for msg, want := range map[string]string{"codex account authentication required to read rate limits": "auth_expired", "429 too many requests": "rate_limited", "upstream unavailable": "error"} {
		frames := fmt.Sprintf("{\"id\":1,\"result\":{}}\n"+`{"id":2,"error":{"message":%q}}`, msg)
		if got := readCodexUsage(&buf, strings.NewReader(frames)); got.Status != want {
			t.Fatal(got)
		}
	}
}

func TestProviderQuotaCodexProcess(t *testing.T) {
	// No host login is used. All subprocess input and output are synthetic.
	home := t.TempDir()
	t.Setenv("HOME", home)
	bin := filepath.Join(t.TempDir(), "fixture")
	seedMemory(t, bin, `#!/bin/sh
test "$1" = app-server || exit 2
read -r init
echo '{"id":1,"result":{}}'
read -r initialized
read -r request
case "$request" in
 *account/rateLimits/read*) echo '{"id":2,"result":{"rateLimits":{"primary":{"usedPercent":100}}}}';;
 *) exit 3;;
esac
`)
	if err := os.Chmod(bin, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Harness: "codex", BinaryOverride: bin, DisableOSSandbox: true}
	d := NewConsultOnlyDelegate(NewCLIDelegate(cfg)).(port.ProviderQuotaReader)
	before := d.QuotaBinding()
	seedMemory(t, filepath.Join(home, ".codex", "auth.json"), "synthetic")
	if before == "" || d.QuotaBinding() == before {
		t.Fatal("credential rotation ignored")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if q := d.ReadProviderQuota(ctx); q.Status != "ok" || *q.Windows[0].RemainingPct != 0 {
		t.Fatal(q)
	}
	cfg.IsolateSecureNetwork = true
	if NewCLIDelegate(cfg).QuotaBinding() != "" {
		t.Fatal("isolated network supported")
	}
	cfg.IsolateSecureNetwork = false
	cfg.Zone = zone.Open
	if NewCLIDelegate(cfg).QuotaBinding() != "" {
		t.Fatal("open credential use")
	}
	cfg.Zone = zone.Secure
	seedMemory(t, bin, "#!/bin/sh\nsleep 20\n")
	ctx2, stop := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer stop()
	start := time.Now()
	if q := d.ReadProviderQuota(ctx2); q.Status != "error" || time.Since(start) > 3*time.Second {
		t.Fatal("timeout failed")
	}
}
