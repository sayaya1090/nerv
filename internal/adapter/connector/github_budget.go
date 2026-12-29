package connector

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Only identical authenticated reads may share a response. Mutable results
// leave the map before waking waiters. Full detail/merge checks bypass it.
type githubRead struct {
	done    chan struct{}
	body    json.RawMessage
	next    string
	err     error
	expires time.Time
}

func githubReadKey(req *http.Request) string {
	return fmt.Sprintf("%x %s", sha256.Sum256([]byte(req.Header.Get("Authorization"))), req.URL.String())
}

func (g *GitHubConnector) sharedPage(ctx context.Context, endpoint string, dst any, summary bool) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	g.applyHeaders(req)
	key := githubReadKey(req)
	now := g.now()
	g.cacheMu.Lock()
	if g.reads == nil {
		g.reads = make(map[string]*githubRead)
	}
	call := g.reads[key]
	if call != nil && (call.expires.IsZero() || now.Before(call.expires)) {
		g.cacheMu.Unlock()
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-call.done:
		}
	} else {
		call = &githubRead{done: make(chan struct{})}
		g.reads[key] = call
		g.cacheMu.Unlock()
		call.next, _, call.err = g.readPage(req, key, &call.body)
		var meta struct {
			Merged   bool
			MergeSHA string `json:"merge_commit_sha"`
			Number   int
		}
		immutable := summary && call.err == nil && json.Unmarshal(call.body, &meta) == nil && meta.Merged && commitSHARe.MatchString(meta.MergeSHA) && meta.Number > 0 && strings.HasSuffix(endpoint, fmt.Sprintf("/pulls/%d", meta.Number))
		g.cacheMu.Lock()
		if immutable {
			for k, v := range g.reads {
				if !v.expires.IsZero() && !now.Before(v.expires) {
					delete(g.reads, k)
				}
			}
		}
		if immutable && len(g.reads) <= 128 {
			call.expires = now.Add(5 * time.Minute)
		} else {
			delete(g.reads, key)
		}
		close(call.done)
		g.cacheMu.Unlock()
	}
	if call.err != nil {
		return "", call.err
	}
	return call.next, json.Unmarshal(call.body, dst)
}

type githubRequestBlock struct {
	permission bool
	method     string
	status     int
	reason     string
	until      time.Time
}

// A denied request requires action or a cooldown longer than the
// release close loop's immediate retry window.
func (*githubRequestBlock) NoImmediateRetry() bool { return true }

func (e *githubRequestBlock) Error() string {
	label := "github API"
	if e.status != 0 {
		label += fmt.Sprintf(" %s HTTP %d", e.method, e.status)
	}
	label += " · " + e.reason
	if !e.until.IsZero() {
		label += " · rate limit exceeded until " + e.until.UTC().Format(time.RFC3339) + " · 이후 재시도"
	}
	return label
}

// Never replay a write here. Observe the server's window across all methods,
// and expose only a fixed classification, never raw responses or credentials.
func (g *GitHubConnector) doAPI(req *http.Request) (*http.Response, error) {
	now := g.now()
	g.cacheMu.Lock()
	blocked := g.throttle
	g.cacheMu.Unlock()
	if now.Before(blocked.until) {
		blocked.status = 0
		return nil, &blocked
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return nil, sanitizeHTTPError("github", req.Method, req.URL.String(), err)
	}
	now = g.now()
	status := resp.StatusCode
	remaining := strings.TrimSpace(resp.Header.Get("X-RateLimit-Remaining"))
	retry := strings.TrimSpace(resp.Header.Get("Retry-After"))
	exhausted := remaining == "0"
	denied := status == 403 || status == 429 || status == 401
	var msg struct{ Message string }
	if denied {
		defer resp.Body.Close()
		_ = json.NewDecoder(io.LimitReader(resp.Body, 16384)).Decode(&msg)
	} else if !exhausted || status < 200 || status >= 400 {
		if status >= 200 && status < 400 {
			g.cacheMu.Lock()
			if !now.Before(g.throttle.until) {
				g.strikes = 0
			}
			g.cacheMu.Unlock()
		}
		return resp, nil
	}
	message := strings.ToLower(msg.Message)
	problem := githubRequestBlock{method: req.Method, status: status}
	switch {
	case status == 401:
		problem.reason = "인증 실패 · 커넥터 자격 증명 확인"
		return nil, &problem
	case exhausted || strings.Contains(message, "api rate limit exceeded") && !strings.Contains(message, "secondary"):
		problem.reason = "기본 호출 한도 소진"
		if !denied {
			problem.status = 0
		}
	case retry != "" || strings.Contains(message, "secondary rate limit") || strings.Contains(message, "abuse detection"):
		problem.reason = "보조 호출 제한"
	case status == 429:
		problem.reason = "호출 제한 · 유형 미확인"
	case strings.Contains(message, "resource not accessible") || strings.Contains(message, "permission") || strings.Contains(message, "must have") || strings.Contains(message, "not authorized"):
		problem.permission = true
		problem.reason = "권한 부족 · 커넥터 저장소 접근 및 작업 권한 확인"
		return nil, &problem
	default:
		problem.reason = "원인 미상 · GitHub 정책과 커넥터 권한 확인"
		return nil, &problem
	}
	if secs, err := strconv.ParseInt(retry, 10, 64); err == nil && secs > 0 {
		problem.until = now.Add(time.Duration(min(secs, int64(maxGitHubRateBackoff/time.Second))) * time.Second)
	} else if date, err := http.ParseTime(retry); err == nil {
		problem.until = date
	}
	if exhausted || problem.until.IsZero() && (remaining == "" || strings.Contains(message, "api rate limit exceeded")) {
		if sec, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil && time.Unix(sec, 0).After(problem.until) {
			problem.until = time.Unix(sec, 0)
		}
	}
	g.cacheMu.Lock()
	defer g.cacheMu.Unlock()
	if !problem.until.After(now) {
		problem.until = now.Add(defaultGitHubRateBackoff << g.strikes)
	}
	if problem.until.After(now.Add(maxGitHubRateBackoff)) {
		problem.until = now.Add(maxGitHubRateBackoff)
	}
	if problem.until.Before(now.Add(5 * time.Second)) {
		problem.until = now.Add(5 * time.Second)
	}
	if !now.Before(g.throttle.until) {
		g.strikes = min(g.strikes+1, 6)
	}
	if problem.until.After(g.throttle.until) {
		g.throttle = problem
	}
	if denied {
		saved := g.throttle
		return nil, &saved
	}
	return resp, nil
}
