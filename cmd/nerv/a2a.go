package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/core/a2a"
)

func cmdA2A(dataDir string, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "사용법: nerv a2a <serve|card> [옵션]")
		return 2
	}
	switch args[0] {
	case "serve":
		return cmdA2AServe(dataDir, args[1:])
	case "card":
		return cmdA2ACard(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "nerv a2a: 알 수 없는 하위 명령 %q (serve|card)\n", args[0])
		return 2
	}
}

func cmdA2AServe(dataDir string, args []string) int {
	fs := flag.NewFlagSet("a2a serve", flag.ContinueOnError)
	harness := fs.String("harness", "agy", "브리지할 CLI 하네스 (agy|codex|claude|opencode|magi)")
	listen := fs.String("listen", "127.0.0.1:9500", "바인딩 주소 (기본 127.0.0.1:9500)")
	tokenEnv := fs.String("token-env", "", "선택적 Bearer 토큰 환경변수 이름")
	desc := fs.String("description", "", "Agent Card 설명")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	del := delegate.NewCLIDelegate(delegate.Config{
		Harness:   strings.TrimSpace(*harness),
		StateRoot: dataDir,
	})
	var token string
	if env := strings.TrimSpace(*tokenEnv); env != "" {
		token = strings.TrimSpace(os.Getenv(env))
		if token == "" {
			fmt.Fprintf(os.Stderr, "nerv a2a serve: 환경변수 %s가 비어 있습니다\n", env)
			return 1
		}
	}
	ln, err := net.Listen("tcp", strings.TrimSpace(*listen))
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv a2a serve: listen %s 실패: %v\n", *listen, err)
		return 1
	}
	baseURL := "http://" + ln.Addr().String()
	bridge := delegate.NewA2ABridgeServer(del, baseURL, token, strings.TrimSpace(*desc))
	srv := &http.Server{
		Handler:           bridge,
		ReadHeaderTimeout: 10 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		shCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shCtx)
	}()

	fmt.Printf("NERV A2A bridge listening on %s\n", baseURL)
	fmt.Printf("  Agent Card: %s%s\n", baseURL, a2a.AgentCardPath)
	fmt.Printf("  JSON-RPC  : %s%s\n", baseURL, a2a.RPCRoute)
	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "nerv a2a serve: %v\n", err)
		return 1
	}
	return 0
}

func cmdA2ACard(args []string) int {
	fs := flag.NewFlagSet("a2a card", flag.ContinueOnError)
	targetURL := fs.String("url", "", "A2A 에이전트 기본 URL (예: http://127.0.0.1:9500)")
	tokenEnv := fs.String("token-env", "", "선택적 Bearer 토큰 환경변수 이름")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*targetURL) == "" {
		fmt.Fprintln(os.Stderr, "사용법: nerv a2a card -url <http(s)://...> [-token-env ENV]")
		return 2
	}
	del := delegate.NewA2ADelegate(delegate.A2AConfig{
		Name:    "probe",
		BaseURL: strings.TrimSpace(*targetURL),
		AuthEnv: strings.TrimSpace(*tokenEnv),
		Timeout: 10 * time.Second,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	card, err := del.FetchAgentCard(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv a2a card: %v\n", err)
		return 1
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(card)
	return 0
}
