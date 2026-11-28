package main

import (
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
	addr := flag.String("addr", "127.0.0.1:18180", "loopback listen address")
	staticRoot := flag.String("static", "", "compiled GWT console static directory")
	dataDir := flag.String("state", "", "state directory (default $NERV_DATA_DIR or .nerv/state)")
	flag.Parse()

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
		StaticRoot:   *staticRoot,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "nerv-web: init server: %v\n", err)
		os.Exit(1)
	}

	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           srv,
		ReadHeaderTimeout: 5 * time.Second,
	}
	fmt.Fprintf(os.Stdout, "nerv-web listening on http://%s (X-Nerv-Token: %s)\n", *addr, srv.Token())
	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "nerv-web: %v\n", err)
		os.Exit(1)
	}
}
