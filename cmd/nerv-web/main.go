package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:18180", "loopback listen address (127.0.0.1:<port> or [::1]:<port>)")
	allowNonLoopback := flag.Bool("allow-non-loopback", false, "explicit opt-in to bind non-loopback interfaces")
	staticRoot := flag.String("static", "", "compiled GWT console static directory")
	dataDir := flag.String("state", "", "state directory (default $NERV_DATA_DIR or .nerv/state)")
	flag.Parse()

	if !*allowNonLoopback && !web.IsLoopbackListenAddr(*addr) {
		fmt.Fprintf(os.Stderr, "nerv-web: refusing non-loopback bind address %q without -allow-non-loopback\n", *addr)
		os.Exit(1)
	}

	statePath := *dataDir
	if statePath == "" {
		statePath = os.Getenv("NERV_DATA_DIR")
	}
	if statePath == "" {
		statePath = filepath.Join(".nerv", "state")
	}

	st, err := jsonl.New(statePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv-web: open state store: %v\n", err)
		os.Exit(1)
	}
	svc := app.NewService(st, declass.New())
	if cfg, cErr := config.Load("nerv.toml"); cErr == nil {
		svc.WithEndpoints(cfg.AllEndpoints())
	}

	srv, err := web.NewServer(svc, st, web.Config{
		SessionToken: os.Getenv("NERV_WEB_TOKEN"),
		OpenToken:    os.Getenv("NERV_WEB_OPEN_TOKEN"),
		StaticRoot:   *staticRoot,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv-web: init server: %v\n", err)
		os.Exit(1)
	}

	// Persist session tokens strictly to a 0600 file inside statePath — NEVER print raw tokens to stdout!
	tokFile := filepath.Join(statePath, "web-session.token")
	tokBytes, _ := json.MarshalIndent(map[string]string{
		"secure_token": srv.Token(),
		"open_token":   srv.OpenToken(),
	}, "", "  ")
	tmpTok := tokFile + ".tmp"
	if err := os.WriteFile(tmpTok, append(tokBytes, '\n'), 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "nerv-web: write token file: %v\n", err)
		os.Exit(1)
	}
	if err := os.Rename(tmpTok, tokFile); err != nil {
		fmt.Fprintf(os.Stderr, "nerv-web: commit token file: %v\n", err)
		os.Exit(1)
	}

	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           srv,
		ReadHeaderTimeout: 5 * time.Second,
	}
	fmt.Fprintf(os.Stdout, "nerv-web listening on http://%s (credentials stored in %s [0600])\n", *addr, tokFile)
	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "nerv-web: %v\n", err)
		os.Exit(1)
	}
}
