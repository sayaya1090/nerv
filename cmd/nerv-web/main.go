package main

import (
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/adapter/webcred"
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

	listener, err := listenWithCredentials(*addr, statePath, srv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "nerv-web:", err)
		os.Exit(1)
	}
	defer listener.Close()
	tokFile := filepath.Join(statePath, "web-session.token")

	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           srv,
		ReadHeaderTimeout: 5 * time.Second,
	}
	fmt.Fprintf(os.Stdout, "nerv-web listening on http://%s (credentials stored in %s [0600])\n", *addr, tokFile)
	if err := httpSrv.Serve(listener); err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "nerv-web: %v\n", err)
		os.Exit(1)
	}
}

func listenWithCredentials(addr, statePath string, srv *web.Server) (net.Listener, error) {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	if err = webcred.Publish(statePath, srv.Token(), srv.OpenToken()); err != nil {
		listener.Close()
		return nil, err
	}
	return listener, nil
}
